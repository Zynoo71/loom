package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// Outputs are links on the upstream's own storage: Loom keeps no media.
type Backend interface {
	SubmitVideo(ctx context.Context, p *provider.Provider, model string, request *Request) (Submitted, error)
	QueryVideo(ctx context.Context, p *provider.Provider, taskID string) (Task, error)
	GenerateImages(ctx context.Context, p *provider.Provider, model string, request *Request) (Images, error)
}

// Shaper is a Backend whose image edits take one of a few ratios, and come out in one of them whatever the image's
// shape when none is given (the Dreamina CLI's, 16:9): an edit given no ratio and no size is given its image's.
type Shaper interface {
	EditRatios() []string
}

type Submitted struct {
	ID      string   // upstream task id
	Credits *float64 // cost, when the upstream reports it
}

const (
	TaskQueued    = "queued"
	TaskRunning   = "running"
	TaskSucceeded = "succeeded"
	TaskFailed    = "failed"
)

type Task struct {
	Status string   // TaskQueued | TaskRunning | TaskSucceeded | TaskFailed
	URLs   []string // outputs, once succeeded
	Error  string
}

type Images struct {
	ID      string
	URLs    []string
	B64     []string // the images themselves, when the caller asked for b64_json
	Credits *float64
}

type UpstreamError struct {
	Status  int
	Code    string
	Message string
	// NoRetry: the upstream took, or may have taken, the work and charged for it; a retry would pay again.
	NoRetry bool
}

func (e *UpstreamError) Error() string { return e.Message }

type Handler struct {
	Catalog      func() *provider.Catalog
	Store        *store.Store
	Backends     map[provider.Protocol]Backend
	Log          *slog.Logger
	RecordBodies func() bool // nil for never
}

// TaskSeparator joins the provider id and the upstream task id in the task ids callers see.
const TaskSeparator = "~"

const (
	imageGenerationsPath = "/images/generations"
	videoTasksPath       = "/contents/generations/tasks"
)

type upstreamRoute struct {
	entry    provider.Entry
	backend  Backend // nil for Ark and OpenAI images upstreams, which are relayed
	protocol provider.Protocol
}

func (h *Handler) routeBody(call *store.Call, body []byte, kind provider.Kind) (upstreamRoute, error) {
	model, err := peekModel(body)
	if err != nil {
		return upstreamRoute{}, err
	}
	call.Model = model
	return h.routeCall(call, kind)
}

func (h *Handler) routeCall(call *store.Call, kind provider.Kind) (upstreamRoute, error) {
	route, err := h.routeTo(call.Model, kind)
	if err != nil {
		return route, err
	}
	call.Model, call.Provider, call.UpstreamModel, call.UpstreamProtocol = route.entry.Name, route.entry.Provider.ID, route.entry.Model.Upstream, string(route.protocol)
	return route, nil
}

func (h *Handler) routeTo(model string, kind provider.Kind) (upstreamRoute, error) {
	if model == "" {
		return upstreamRoute{}, badRequestf("model", "model is missing: write it as provider/model")
	}
	entry, err := h.Catalog().Resolve(model)
	if err != nil {
		var notFound *provider.NotFoundError
		if errors.As(err, &notFound) {
			return upstreamRoute{}, &UpstreamError{Status: http.StatusNotFound, Message: err.Error()}
		}
		return upstreamRoute{}, badRequestf("model", "%s", err)
	}
	if entry.Model.Kind != kind {
		return upstreamRoute{}, badRequestf("model", "%s is of kind %s, not %s", entry.Name, entry.Model.Kind, kind)
	}
	for _, protocol := range provider.Protocols {
		if !protocol.IsMedia() || !entry.Provider.Speaks(protocol) {
			continue
		}
		if protocol == provider.Ark || protocol == provider.Images {
			return upstreamRoute{entry: entry, protocol: protocol}, nil
		}
		if backend, ok := h.Backends[protocol]; ok {
			return upstreamRoute{entry: entry, backend: backend, protocol: protocol}, nil
		}
		return upstreamRoute{}, &UpstreamError{Status: http.StatusNotImplemented,
			Message: fmt.Sprintf("%s speaks %s, which Loom does not serve yet", entry.Provider.ID, protocol)}
	}
	return upstreamRoute{}, badRequestf("model", "%s does not generate media", entry.Provider.ID)
}

func (h *Handler) SubmitVideo(ctx context.Context, userAgent string, body []byte) (taskID string, err error) {
	call := h.newCall(userAgent, body)
	defer h.recordCall(&call)
	taskID, err = h.submitVideo(ctx, &call, body)
	answer, _ := json.Marshal(map[string]string{"id": taskID})
	h.settleCall(&call, answer, err)
	return taskID, err
}

func (h *Handler) submitVideo(ctx context.Context, call *store.Call, body []byte) (string, error) {
	route, err := h.routeBody(call, body, provider.KindVideo)
	if err != nil {
		return "", err
	}
	if route.protocol == provider.Ark {
		return h.relayVideoSubmit(ctx, call, route, body)
	}
	videoRequest, err := ParseVideo(body)
	if err != nil {
		return "", err
	}
	submitted, err := route.backend.SubmitVideo(ctx, route.entry.Provider, route.entry.Model.Upstream, videoRequest)
	if err != nil {
		return "", err
	}
	chargeCredits(call, submitted.Credits)
	taskID := route.entry.Provider.ID + TaskSeparator + submitted.ID
	call.TaskID = taskID
	h.Log.Info("video task submitted", "id", taskID, "model", route.entry.Name)
	return taskID, nil
}

func (h *Handler) QueryVideo(ctx context.Context, taskID string) (Task, error) {
	task, err := h.queryVideo(ctx, taskID)
	if err != nil && !isKnownFailure(err) {
		h.Log.Error("video task query failed", "task", taskID, "err", err)
	}
	return task, err
}

func (h *Handler) queryVideo(ctx context.Context, taskID string) (Task, error) {
	providerID, upstreamTaskID, ok := strings.Cut(taskID, TaskSeparator)
	if !ok || providerID == "" || upstreamTaskID == "" {
		return Task{}, &UpstreamError{Status: http.StatusNotFound,
			Message: fmt.Sprintf("task id %q is not a Loom task id (<provider>%s<upstream id>)", taskID, TaskSeparator)}
	}
	p, ok := h.Catalog().Provider(providerID)
	if !ok {
		return Task{}, &UpstreamError{Status: http.StatusNotFound,
			Message: fmt.Sprintf("task %s names provider %q, which is not configured", taskID, providerID)}
	}
	if p.Speaks(provider.Ark) {
		return h.relayVideoQuery(ctx, p, taskID, upstreamTaskID)
	}
	backend := h.backendOf(p)
	if backend == nil {
		return Task{}, &UpstreamError{Status: http.StatusNotImplemented, Message: providerID + " has no media backend in Loom yet"}
	}
	return backend.QueryVideo(ctx, p, upstreamTaskID)
}

func (h *Handler) backendOf(p *provider.Provider) Backend {
	for protocol, backend := range h.Backends {
		if p.Speaks(protocol) {
			return backend
		}
	}
	return nil
}

// GenerateImages takes OpenAI's request with Ark's additions, and returns OpenAI's answer once the images exist.
func (h *Handler) GenerateImages(ctx context.Context, userAgent string, body []byte) ([]byte, error) {
	call := h.newCall(userAgent, body)
	defer h.recordCall(&call)
	answer, err := h.generateImages(ctx, &call, body)
	h.settleCall(&call, answer, err)
	return answer, err
}

func (h *Handler) generateImages(ctx context.Context, call *store.Call, body []byte) ([]byte, error) {
	route, err := h.routeBody(call, body, provider.KindImage)
	if err != nil {
		return nil, err
	}
	return h.serveImages(ctx, call, route, body, imageGenerationsPath)
}

// serveImages serves a generation, or an edit made into one. openAIPath is where an OpenAI images upstream
// takes it.
func (h *Handler) serveImages(ctx context.Context, call *store.Call, route upstreamRoute, body []byte, openAIPath string) ([]byte, error) {
	switch route.protocol {
	case provider.Ark:
		return h.relayArkImages(ctx, call, route, body)
	case provider.Images:
		return h.relayOpenAIImages(ctx, call, route, body, openAIPath)
	}
	imageRequest, err := ParseImage(body)
	if err != nil {
		return nil, err
	}
	images, err := route.backend.GenerateImages(ctx, route.entry.Provider, route.entry.Model.Upstream, imageRequest)
	if err != nil {
		return nil, err
	}
	chargeCredits(call, images.Credits)
	var data []map[string]string
	if imageRequest.ResponseFormat == ResponseFormatB64JSON {
		for _, b64 := range images.B64 {
			data = append(data, map[string]string{"b64_json": b64})
		}
	} else {
		for _, imageURL := range images.URLs {
			data = append(data, map[string]string{"url": imageURL})
		}
	}
	return json.Marshal(map[string]any{"model": route.entry.Name, "created": time.Now().Unix(), "data": data})
}

const CallerProtocol = "mcp"

func (h *Handler) newCall(userAgent string, requestBody []byte) store.Call {
	return store.Call{Time: time.Now(), CallerProtocol: CallerProtocol, Status: http.StatusInternalServerError, UserAgent: userAgent, RequestBody: requestBody}
}

func (h *Handler) settleCall(call *store.Call, answer []byte, err error) {
	if err != nil {
		call.Status, call.Error = StatusOf(err), err.Error()
		if !isKnownFailure(err) {
			h.Log.Error("media request failed", "err", err)
		}
		return
	}
	call.Status = http.StatusOK
	call.ResponseBody = answer[:min(len(answer), store.MaxBodyBytes)]
}

func (h *Handler) recordCall(call *store.Call) {
	call.Duration = time.Since(call.Time)
	call.TTFB = call.Duration
	if h.RecordBodies == nil || !h.RecordBodies() {
		call.RequestBody, call.ResponseBody = nil, nil
	}
	h.Store.Record(*call)
}

func chargeCredits(call *store.Call, credits *float64) {
	if credits != nil {
		call.Cost, call.Currency, call.Priced = *credits, provider.Credits, true
	}
}

func isKnownFailure(err error) bool {
	var badRequest *BadRequestError
	var upstreamError *UpstreamError
	return errors.As(err, &badRequest) || errors.As(err, &upstreamError)
}

func StatusOf(err error) int {
	var badRequest *BadRequestError
	var upstreamError *UpstreamError
	switch {
	case errors.As(err, &badRequest):
		return http.StatusBadRequest
	case errors.As(err, &upstreamError):
		return upstreamError.Status
	}
	return http.StatusBadGateway
}

func MayHaveCharged(err error) bool {
	var upstreamError *UpstreamError
	return errors.As(err, &upstreamError) && upstreamError.NoRetry
}
