package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Ark upstreams are relayed, not translated: the caller's body goes out with model swapped for the upstream
// name, and the answer comes back as is, except that task ids carry the provider prefix. Ark silently ignores
// fields it does not know, so Loom checks the body against Ark's documented fields and rejects the rest.

var (
	arkImageFields = []string{"model", "prompt", "image", "size", "response_format", "output_format", "watermark",
		"sequential_image_generation", "sequential_image_generation_options", "optimize_prompt_options", "tools", "stream"}
	arkVideoFields = []string{"model", "content", "resolution", "ratio", "duration", "frames", "seed", "camera_fixed",
		"watermark", "generate_audio", "return_last_frame", "draft", "service_tier", "execution_expires_after",
		"priority", "safety_identifier", "tools", "callback_url"}

	// Dreamina extensions Loom accepts on the same endpoints; Ark has no counterpart for them. (n is OpenAI's too:
	// see dropArkDefaults.)
	arkImageExtensions = []string{"ratio"}
	arkVideoExtensions = []string{"mode", "transitions"}
)

// Ark's other statuses (cancelled, expired) end a task as failed does.
var arkStatusesLoomShares = []string{TaskQueued, TaskRunning, TaskSucceeded, TaskFailed}

// b64_json image sets can be large.
const maxResponseBytes = 256 << 20

const sizeAuto = "auto"

func asksToStream(fields map[string]json.RawMessage) bool {
	return string(fields["stream"]) == "true"
}

func (h *Handler) relayArkImages(ctx context.Context, call *store.Call, route upstreamRoute, body []byte) ([]byte, error) {
	p := route.entry.Provider
	body, err := dropArkDefaults(body, p.ID)
	if err != nil {
		return nil, err
	}
	fields, err := checkedArkFields(body, arkImageFields, arkImageExtensions, p.ID, route.entry.Model.Upstream)
	if err != nil {
		return nil, err
	}
	if asksToStream(fields) {
		return nil, badRequestf("stream", "stream is not supported for image generation yet; omit it")
	}
	answer, err := relayJSON(ctx, p, provider.Ark, http.MethodPost, imageGenerationsPath, fields)
	if err != nil {
		return nil, err
	}
	var answered struct {
		Usage struct {
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(answer, &answered)
	call.Usage.Out = answered.Usage.OutputTokens
	h.priceByTokens(call)
	return answer, nil
}

func (h *Handler) relayVideoSubmit(ctx context.Context, call *store.Call, route upstreamRoute, body []byte) (string, error) {
	p := route.entry.Provider
	fields, err := checkedArkFields(body, arkVideoFields, arkVideoExtensions, p.ID, route.entry.Model.Upstream)
	if err != nil {
		return "", err
	}
	if _, hasCallback := fields["callback_url"]; hasCallback {
		return "", badRequestf("callback_url", "%s", callbackUnsupported)
	}
	answer, err := relayJSON(ctx, p, provider.Ark, http.MethodPost, videoTasksPath, fields)
	if err != nil {
		return "", err
	}
	var submitted struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(answer, &submitted) != nil || submitted.ID == "" {
		// The task may exist, and be paid for, without Loom knowing its id.
		return "", &UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": the answer has no task id", NoRetry: true}
	}
	taskID := p.ID + TaskSeparator + submitted.ID
	call.TaskID = taskID
	h.Log.Info("video task submitted", "id", taskID, "model", route.entry.Name)
	return taskID, nil
}

func (h *Handler) relayVideoQuery(ctx context.Context, p *provider.Provider, taskID, upstreamTaskID string) (Task, error) {
	answer, err := relayJSON(ctx, p, provider.Ark, http.MethodGet, videoTasksPath+"/"+url.PathEscape(upstreamTaskID), nil)
	if err != nil {
		return Task{}, err
	}
	var arkTask struct {
		Status  string `json:"status"`
		Content struct {
			VideoURL string `json:"video_url"`
		} `json:"content"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(answer, &arkTask); err != nil || arkTask.Status == "" {
		return Task{}, &UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": the answer has no task status"}
	}
	h.settleFinishedVideoTask(ctx, taskID, answer)
	task := Task{Status: arkTask.Status, Error: arkTask.Error.Message}
	if isEndedWithoutVideo := !slices.Contains(arkStatusesLoomShares, arkTask.Status); isEndedWithoutVideo {
		task.Status = TaskFailed
		task.Error = strings.TrimSpace("the task is " + arkTask.Status + " " + arkTask.Error.Message)
	}
	if arkTask.Content.VideoURL != "" {
		task.URLs = []string{arkTask.Content.VideoURL}
	}
	return task, nil
}

// settleFinishedVideoTask records a task's tokens (and cost, when priced) on its submission record. Ark
// reports usage only once the task is done, so this happens on the first query that sees it done.
func (h *Handler) settleFinishedVideoTask(ctx context.Context, taskID string, answer []byte) {
	var task struct {
		Status string `json:"status"`
		Usage  *struct {
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(answer, &task) != nil || task.Usage == nil || (task.Status != TaskSucceeded && task.Status != TaskFailed) {
		return
	}
	model, ok := h.Store.TaskModel(ctx, taskID)
	if !ok {
		return // submitted before Loom recorded task ids, or pruned
	}
	call := store.Call{Model: model, Usage: store.Usage{Out: task.Usage.CompletionTokens}}
	h.priceByTokens(&call)
	if err := h.Store.Settle(ctx, taskID, call.Usage, call.Cost, call.Currency, call.Priced); err != nil {
		h.Log.Error("failed to settle a video task", "id", taskID, "err", err)
	}
}

// dropArkDefaults drops what an OpenAI request says that is Ark's default anyway: n: 1 (Ark makes one image) and
// size: auto (Ark picks its size, and refuses "auto"). Several images are Ark's sequential generation, a set of
// related images rather than n tries, so a larger n is refused.
func dropArkDefaults(body []byte, providerID string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return body, nil // checkedArkFields says what is wrong
	}
	hasDropped := false
	if rawCount, ok := fields["n"]; ok {
		var imageCount int
		if json.Unmarshal(rawCount, &imageCount) != nil || imageCount != 1 {
			return nil, badRequestf("n", "%s makes one image per request; for several related images use sequential_image_generation: \"auto\" with sequential_image_generation_options.max_images", providerID)
		}
		delete(fields, "n")
		hasDropped = true
	}
	var size string
	if json.Unmarshal(fields["size"], &size) == nil && size == sizeAuto {
		delete(fields, "size")
		hasDropped = true
	}
	if !hasDropped {
		return body, nil
	}
	return json.Marshal(fields)
}

// checkedArkFields are the body's fields, all of them Ark's, with model swapped for the upstream name.
func checkedArkFields(body []byte, arkFields, dreaminaExtensions []string, providerID, upstreamModel string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, badRequestf("", "request body is not a JSON object: %v", err)
	}
	for field := range fields {
		if slices.Contains(dreaminaExtensions, field) {
			return nil, badRequestf(field, "%s is a Dreamina extension; %s speaks Ark, which does not support it", field, providerID)
		}
	}
	if err := rejectUnknownFields(fields, arkFields); err != nil {
		return nil, err
	}
	fields["model"], _ = json.Marshal(upstreamModel)
	return fields, nil
}

// relayJSON is relay with fields as the JSON body; nil fields send no body.
func relayJSON(ctx context.Context, p *provider.Provider, protocol provider.Protocol, method, path string, fields map[string]json.RawMessage) ([]byte, error) {
	var body []byte
	if fields != nil {
		marshalled, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		body = marshalled
	}
	return relay(ctx, p, protocol, method, path, body, "application/json")
}

// relay returns the body of a 2xx answer; anything else becomes an UpstreamError that keeps the upstream's
// status and says "provider: message".
func relay(ctx context.Context, p *provider.Provider, protocol provider.Protocol, method, path string, body []byte, contentType string) ([]byte, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	key, ok := upstream.PickKey(p, nil)
	if !ok {
		return nil, &UpstreamError{Status: http.StatusBadGateway, Message: (&upstream.KeyMissingError{Provider: p.ID, KeyEnv: strings.Join(p.KeyEnvs(), ", ")}).Error()}
	}
	request, err := upstream.NewRequestWithKey(ctx, p, key, protocol, method, path, bodyReader)
	if err != nil {
		return nil, &UpstreamError{Status: http.StatusBadGateway, Message: err.Error()}
	}
	if body != nil {
		request.Header.Set("Content-Type", contentType)
	}
	// A POST submits paid work: when the exchange breaks, whether the upstream took it is unknown, so the
	// caller is told not to retry. Queries are GETs and safe to retry.
	submitsPaidWork := method == http.MethodPost
	response, err := upstream.Client.Do(request)
	if err != nil {
		return nil, &UpstreamError{Status: http.StatusBadGateway, Message: fmt.Sprintf("%s: %v", p.ID, err), NoRetry: submitsPaidWork}
	}
	defer response.Body.Close()
	// A key the upstream blames rests, so the next request uses another; this one is not sent again, as
	// media work may already be paid for.
	upstream.CoolDownKey(p, key, response)
	// A wrong base URL often lands on the site's own pages, which answer 200.
	if isSuccess(response.StatusCode) && strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") {
		return nil, &UpstreamError{Status: http.StatusBadGateway, Message: fmt.Sprintf(
			"%s: %s %s returned a web page, not an API response; check its %s base URL (it often ends in /v1)", p.ID, method, request.URL, protocol)}
	}
	answer, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return nil, &UpstreamError{Status: http.StatusBadGateway, Message: fmt.Sprintf("%s: reading the response: %v", p.ID, err), NoRetry: submitsPaidWork}
	}
	if isSuccess(response.StatusCode) {
		return answer, nil
	}
	message, _, code := upstream.ErrorMessage(response.StatusCode, answer)
	return nil, &UpstreamError{Status: response.StatusCode, Code: code, Message: p.ID + ": " + message}
}

func isSuccess(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

// priceByTokens settles a call's cost from the configured per-token prices, when there are any.
func (h *Handler) priceByTokens(call *store.Call) {
	price, ok := h.Catalog().Prices[call.Model]
	if !ok {
		return
	}
	usage := call.Usage
	call.Cost, call.Currency, call.Priced = price.Cost(usage.In, usage.Out, usage.CacheRead, usage.CacheWrite), price.Currency, true
}
