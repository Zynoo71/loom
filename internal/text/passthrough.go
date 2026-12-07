// Package text is the text line: chat/completions, responses and Anthropic messages, passed through to upstreams that
// speak the caller's protocol, or translated where one falls short (responses_chat.go, chat_via.go). Decision models'
// requests (the TypeSafe format, OpenAI's decisions) take the same way: one JSON request, one JSON answer with its usage.
package text

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
	"github.com/Zynoo71/loom/internal/vendors"
)

const (
	maxRequestBodyBytes   = 64 << 20 // requests may carry base64 images
	maxBufferedReplyBytes = 8 << 20  // a larger non-streaming reply streams straight through, its usage unread
	maxErrorBodyBytes     = 64 << 10
	streamBufferBytes     = 64 << 10
	sseSniffBytes         = 16

	// nginx's status for a caller that hung up before the answer; net/http has no name for it.
	statusCallerGone = 499
)

type Passthrough struct {
	Protocol     provider.Protocol
	Catalog      func() *provider.Catalog
	ListPrices   *listprice.Book // nil for none
	Store        *store.Store
	Log          *slog.Logger
	RecordBodies func() bool // nil for never
}

type exchange struct {
	writer         http.ResponseWriter
	request        *http.Request
	startedAt      time.Time
	call           store.Call
	sentBody       cappedBuffer
	callerProtocol provider.Protocol
	// A caller hanging up once the reply is whole (chat: at finish_reason, before usage and [DONE]) is not a disconnect.
	hasEnded     atomic.Bool
	stopUpstream []context.CancelFunc
	alias        string

	// An alias's models are tried in turn (Catalog.Route). These describe the attempt on the current one.
	hasNextModel         bool
	leftToNextModel      bool
	failureReason        string
	reachedUpstream      bool
	fallbackProtocol     provider.Protocol
	chatRefusal          *upstreamRefusal
	skipResponsesForChat bool
	noticesToCaller      []string
}

type upstreamRefusal struct {
	status                   int
	errorType, code, message string
	headers                  http.Header
}

// Every field that belongs to one model's attempt must be reset here.
func (ex *exchange) resetForNextModel(callBeforeRouting store.Call) {
	ex.call, ex.noticesToCaller, ex.leftToNextModel, ex.reachedUpstream = callBeforeRouting, nil, false, false
	ex.fallbackProtocol, ex.chatRefusal, ex.skipResponsesForChat = "", nil, false
}

func (ex *exchange) fail(status int, errorType, code, message string) {
	ex.failOn(status, errorType, code, nil, message)
}

func (ex *exchange) failParam(status int, code, param, message string) {
	ex.failOn(status, "invalid_request_error", code, &param, message)
}

func (ex *exchange) failOn(status int, errorType, code string, param *string, message string) {
	ex.call.Status, ex.call.Error = status, message
	if ex.callerProtocol == provider.Anthropic {
		writeAnthropicError(ex.writer, status, message)
		return
	}
	oai.WriteJSON(ex.writer, status, map[string]oai.ErrorBody{"error": {Message: message, Type: errorType, Code: code, Param: param}})
}

func (ex *exchange) addNotice(notice string) {
	if ex.call.Notice != "" {
		ex.call.Notice += ", "
	}
	ex.call.Notice += notice
}

// The notices travel in a header, so this must run before the response is written.
func (ex *exchange) tellCaller(notice string) {
	ex.addNotice(notice)
	ex.noticesToCaller = append(ex.noticesToCaller, notice)
	ex.writer.Header().Set("X-Loom-Notice", strings.Join(ex.noticesToCaller, ", "))
}

func (ex *exchange) leaveToNextModel(status int, message, reason string) bool {
	if !ex.hasNextModel {
		return false
	}
	ex.call.Status, ex.call.Error, ex.leftToNextModel, ex.failureReason = status, message, true, reason
	return true
}

func (ex *exchange) markCallerGone() {
	ex.call.Status, ex.call.Error = statusCallerGone, "caller disconnected"
}

func (ex *exchange) responseModel(fallback string) string {
	if ex.alias != "" {
		return ex.alias
	}
	return fallback
}

const usageGraceAfterCallerLeft = 10 * time.Second

// The upstream request ends with the caller; once the reply is whole it gets a moment more, to report the usage.
func (ex *exchange) upstreamContext() context.Context {
	callerContext := ex.request.Context()
	ctx, stop := context.WithCancel(context.WithoutCancel(callerContext))
	ex.stopUpstream = append(ex.stopUpstream, stop)
	context.AfterFunc(callerContext, func() {
		if ex.hasEnded.Load() {
			time.AfterFunc(usageGraceAfterCallerLeft, stop)
			return
		}
		stop()
	})
	return ctx
}

func (ex *exchange) isCallerGone() bool { return ex.call.Status == statusCallerGone }

func (h *Passthrough) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ex := &exchange{writer: w, request: r, startedAt: time.Now(), sentBody: cappedBuffer{limitBytes: store.MaxBodyBytes}, callerProtocol: h.Protocol}
	ex.call = store.Call{Time: ex.startedAt, CallerProtocol: string(h.Protocol), UpstreamProtocol: string(h.Protocol), UserAgent: r.UserAgent()}
	defer func() {
		for _, stop := range ex.stopUpstream {
			stop()
		}
		ex.call.Duration = time.Since(ex.startedAt)
		h.record(ex.call, ex.sentBody.buf.Bytes())
	}()
	h.serve(ex)
}

func (h *Passthrough) record(call store.Call, sentBody []byte) {
	if h.RecordBodies != nil && h.RecordBodies() {
		call.ResponseBody = sentBody
	} else {
		call.RequestBody = nil
	}
	h.Store.Record(call)
}

func (h *Passthrough) serve(ex *exchange) {
	body, err := readBody(ex.writer, ex.request)
	if err != nil {
		var tooBig *http.MaxBytesError
		var unsupported unsupportedEncoding
		switch {
		case errors.As(err, &tooBig):
			ex.fail(http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body exceeds 64 MiB")
		case errors.As(err, &unsupported):
			ex.fail(http.StatusUnsupportedMediaType, "invalid_request_error", "unsupported_encoding", err.Error())
		default:
			ex.fail(http.StatusBadRequest, "invalid_request_error", "bad_body", "read request body: "+err.Error())
		}
		return
	}
	ex.call.RequestBody = body

	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		ex.fail(http.StatusBadRequest, "invalid_request_error", "bad_json", "request body is not a JSON object: "+err.Error())
		return
	}
	var modelName string
	if err := json.Unmarshal(request["model"], &modelName); err != nil || modelName == "" {
		ex.failParam(http.StatusBadRequest, "missing_model", "model", "model is missing: write it as provider/model; see GET /v1/models")
		return
	}
	ex.call.Model = modelName

	catalog := h.Catalog()
	route, err := catalog.Route(modelName)
	if err != nil {
		var notFound *provider.NotFoundError
		if errors.As(err, &notFound) {
			ex.failParam(http.StatusNotFound, "model_not_found", "model", err.Error())
		} else {
			ex.failParam(http.StatusBadRequest, "model_ambiguous", "model", err.Error())
		}
		return
	}
	if _, isAlias := catalog.Aliases[modelName]; isAlias {
		ex.alias = modelName
	}

	var routeTrail, routeNotices []string
	restingLast := upstream.RestingModelsLast(route)
	for _, resting := range route {
		if resting.Name == restingLast[0].Name {
			break
		}
		routeTrail = append(routeTrail, resting.Name+" (is resting)")
		routeNotices = append(routeNotices, resting.Name+" is resting; used "+restingLast[0].Name)
	}
	route = restingLast
	callBeforeRouting := ex.call
	ex.call.Notice = strings.Join(routeNotices, ", ")
	for i, entry := range route {
		attemptStartedAt := time.Now()
		ex.hasNextModel = i < len(route)-1
		if len(route) > 1 {
			ex.writer.Header().Set("X-Loom-Route", strings.Join(append(routeTrail, entry.Name), ", "))
		}
		request = nil
		_ = json.Unmarshal(body, &request) // each model rewrites the request as the caller sent it
		h.serveFromModel(ex, catalog, entry, request)
		if !ex.leftToNextModel {
			return
		}
		nextEntry := route[i+1]
		if ex.reachedUpstream {
			failedCall := ex.call
			failedCall.Duration = time.Since(attemptStartedAt)
			failedCall.Notice = strings.Trim(failedCall.Notice+", "+modelName+": "+nextEntry.Name+" took over", ", ")
			h.record(failedCall, nil)
		}
		routeTrail = append(routeTrail, entry.Name+" ("+ex.failureReason+")")
		routeNotices = append(routeNotices, entry.Name+" "+ex.failureReason+"; used "+nextEntry.Name)
		ex.resetForNextModel(callBeforeRouting)
		ex.call.Notice = strings.Join(routeNotices, ", ")
		ex.writer.Header().Del("X-Loom-Notice")
	}
}

func (h *Passthrough) serveFromModel(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage) {
	p, model := entry.Provider, entry.Model
	ex.call.Model, ex.call.Provider, ex.call.UpstreamModel = entry.Name, p.ID, model.Upstream

	if !slices.Contains(h.Protocol.Kinds(), model.Kind) {
		message := fmt.Sprintf("%s is of kind %s and cannot use %s; images and videos are made with the tools at /mcp, decisions with …/systemone or …/decisions", entry.Name, model.Kind, h.Protocol.Endpoint()[1:])
		if h.Protocol.IsDecision() {
			message = fmt.Sprintf("%s is of kind %s, which …/%s does not serve", entry.Name, model.Kind, h.Protocol.BaseURLField())
		}
		ex.failParam(http.StatusBadRequest, "wrong_endpoint", "model", message)
		return
	}
	h.fitReasoning(ex, p, model.Upstream, request)
	if !p.Speaks(h.Protocol) {
		if h.Protocol == provider.Responses && p.Speaks(provider.Chat) {
			h.responsesViaChat(ex, catalog, entry, request)
			return
		}
		if h.Protocol == provider.Chat && p.Speaks(provider.Responses) {
			h.chatVia(ex, catalog, entry, request, provider.Responses)
			return
		}
		if h.Protocol == provider.SystemOne && p.Speaks(provider.Decisions) {
			h.systemOneViaDecisions(ex, catalog, entry, request)
			return
		}
		message := fmt.Sprintf("%s does not speak %s (it speaks %s); Loom translates only between chat and Responses, and TypeSafe-format requests to decisions", p.ID, h.Protocol, protocolsOf(p))
		if !ex.leaveToNextModel(http.StatusBadRequest, message, "does not speak "+string(h.Protocol)) {
			ex.failParam(http.StatusBadRequest, "protocol_unsupported", "model", message)
		}
		return
	}
	if rejectedField := p.FirstRejectedField(request); rejectedField != "" {
		ex.failParam(http.StatusBadRequest, "unsupported_field", rejectedField,
			fmt.Sprintf("field %s: %s silently ignores it, so Loom rejects it instead. Remove it, or use a provider that supports it", rejectedField, p.ID))
		return
	}
	if h.Protocol == provider.Chat {
		viaProtocol := vendors.Of(p).ChatProtocol(model.Upstream, request)
		if _, ok := chatTranslatorByProtocol[viaProtocol]; ok && p.Speaks(viaProtocol) {
			h.chatVia(ex, catalog, entry, request, viaProtocol)
			return
		}
		if !ex.skipResponsesForChat && p.Speaks(provider.Responses) && upstream.PrefersResponsesForChat(p, model.Upstream, hasToolsForResponses(request)) {
			if translated, notices, err := chatToResponses(request, model.Upstream); err == nil {
				h.chatViaPreparedResponses(ex, catalog, entry, request, translated, notices)
				if ex.fallbackProtocol != provider.Chat {
					return
				}
				ex.fallbackProtocol = ""
				ex.call.UpstreamProtocol = string(provider.Chat)
			}
		}
	}

	preRewriteRequest := maps.Clone(request)
	upstreamPath := h.Protocol.Endpoint()
	isStreaming := isTrue(request["stream"])
	ex.call.Stream = isStreaming
	var addedIncludeUsage bool
	var err error
	if h.Protocol == provider.Chat {
		vendors.Of(p).AdaptChatRequest(model.Upstream, request)
		addedIncludeUsage, err = rewriteChat(request, model.Upstream, isStreaming)
	} else if h.Protocol == provider.SystemOne {
		var refusal *vendors.Untranslatable
		if errors.As(vendors.Of(p).SystemOneRequest(request), &refusal) { // the alias's next model may take it
			message := fmt.Sprintf("%s: %s", refusal.Param, refusal.Why)
			if !ex.leaveToNextModel(http.StatusBadRequest, message, "cannot take "+refusal.Param) {
				ex.failParam(http.StatusBadRequest, "untranslatable", refusal.Param, message)
			}
			return
		}
		var upstreamModelName string
		upstreamPath, upstreamModelName = vendors.Of(p).SystemOne(model.Upstream)
		request["model"], err = json.Marshal(upstreamModelName)
	} else {
		request["model"], err = json.Marshal(model.Upstream) // model is the only change: these streams always carry usage
	}
	if err != nil {
		ex.fail(http.StatusInternalServerError, "server_error", "rewrite_failed", "rewrite request: "+err.Error())
		return
	}
	upstreamBody, err := json.Marshal(request)
	if err != nil {
		ex.fail(http.StatusInternalServerError, "server_error", "rewrite_failed", "rewrite request: "+err.Error())
		return
	}

	accept := "application/json"
	if isStreaming {
		accept = "text/event-stream"
	}
	response := h.dispatch(ex, p, h.Protocol, upstreamPath, upstreamBody, accept)
	if response == nil {
		switch ex.fallbackProtocol {
		case provider.Chat:
			ex.fallbackProtocol = ""
			ex.addNotice(p.ID + " has no /responses; translated to chat")
			h.responsesViaChat(ex, catalog, entry, request)
		case provider.Responses:
			ex.fallbackProtocol = ""
			ex.addNotice(fmt.Sprintf("%s chat refers %s to /responses; sent there", p.ID, model.Upstream))
			h.chatViaFallbackResponses(ex, catalog, entry, preRewriteRequest)
		}
		return
	}
	defer response.Body.Close()
	copyResponseHeaders(ex.writer.Header(), response.Header)
	bodyReader := bufio.NewReaderSize(response.Body, streamBufferBytes)
	firstBytes, _ := bodyReader.Peek(sseSniffBytes)
	isSSE := strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") || (isStreaming && looksLikeSSE(firstBytes))

	var rawUsage json.RawMessage
	if isSSE {
		rawUsage = h.forwardSSE(ex, p, response.StatusCode, bodyReader, addedIncludeUsage)
	} else {
		ex.call.TTFB = time.Since(ex.startedAt)
		rawUsage = h.forwardJSON(ex, p, response, bodyReader)
	}
	h.recordUsageAndPrice(ex, p, catalog, rawUsage)
}

func (h *Passthrough) recordUsageAndPrice(ex *exchange, p *provider.Provider, catalog *provider.Catalog, rawUsage json.RawMessage) (usage store.Usage, wasReported bool) {
	if usage, wasReported = parseUsage(rawUsage); wasReported {
		ex.call.Usage = usage
		priceCall(&ex.call, p, catalog, h.ListPrices, rawUsage)
	}
	return usage, wasReported
}

// A nil return means the exchange is over, or left to the alias's next model: the caller was answered or has left.
//
// Nothing has reached the caller while this runs, so a key the upstream blames can be swapped for the provider's next
// one, and a failure the alias's next model may not share (no key, unreachable, 5xx, every key blamed, a web page) can
// be left to that model. A request the upstream refuses for itself would fare no better there.
func (h *Passthrough) dispatch(ex *exchange, p *provider.Provider, protocol provider.Protocol, upstreamPath string, body []byte, accept string) *http.Response {
	triedKeyEnvs := map[string]bool{}
	key, ok := upstream.PickKey(p, triedKeyEnvs)
	if !ok {
		message := (&upstream.KeyMissingError{Provider: p.ID, KeyEnv: strings.Join(p.KeyEnvs(), ", ")}).Error()
		if !ex.leaveToNextModel(http.StatusBadGateway, message, "has no key set") {
			ex.fail(http.StatusBadGateway, "upstream_error", "key_missing", message)
		}
		return nil
	}
	for {
		upstreamRequest, err := upstream.NewRequestWithKey(ex.upstreamContext(), p, key, protocol, http.MethodPost, upstreamPath, bytes.NewReader(body))
		if err != nil {
			ex.fail(http.StatusBadGateway, "upstream_error", "bad_provider", err.Error())
			return nil
		}
		upstreamRequest.Header.Set("Accept", accept)
		if protocol == provider.Anthropic {
			copyAnthropicHeaders(upstreamRequest.Header, ex.request.Header)
			upstreamRequest.URL.RawQuery = ex.request.URL.RawQuery // Claude Code sends ?beta=true
		}
		if protocol == provider.SystemOne {
			copyTypeSafeHeaders(upstreamRequest.Header, ex.request.Header)
			if key.Value != "" {
				vendors.Of(p).SystemOneAuth(upstreamRequest.Header, key.Value)
			}
		}
		for _, name := range p.ForwardHeaders {
			if v := ex.request.Header.Get(name); v != "" {
				upstreamRequest.Header.Set(name, v)
			}
		}
		ex.call.KeyEnv = key.Env
		ex.reachedUpstream = true
		response, err := upstream.Client.Do(upstreamRequest)
		if err != nil {
			if ex.request.Context().Err() != nil {
				ex.markCallerGone()
				return nil
			}
			upstream.RecordModelFailure(ex.call.Model)
			message := fmt.Sprintf("%s: cannot reach upstream: %v", p.ID, err)
			if !ex.leaveToNextModel(http.StatusBadGateway, message, "is unreachable") {
				ex.fail(http.StatusBadGateway, "upstream_error", "upstream_unreachable", message)
			}
			return nil
		}
		if response.StatusCode >= http.StatusBadRequest {
			upstream.CoolDownKey(p, key, response)
			triedKeyEnvs[key.Env] = true
			if nextKey, ok := upstream.PickKey(p, triedKeyEnvs); ok && key.Env != "" && upstream.IsBlamedOnKey(response.StatusCode) {
				ex.addNotice(fmt.Sprintf("key %s answered %d; used %s", key.Label(), response.StatusCode, nextKey.Label()))
				discardBody(response)
				key = nextKey
				continue
			}
			if response.StatusCode == http.StatusNotFound && protocol == provider.Responses {
				switch {
				case ex.callerProtocol == provider.Responses && p.Speaks(provider.Chat):
					// Nothing was done upstream and nothing has reached the caller: translating to chat is safe.
					discardBody(response)
					ex.fallbackProtocol = provider.Chat
					return nil
				case ex.callerProtocol == provider.Chat && ex.chatRefusal == nil && p.Speaks(provider.Chat):
					discardBody(response)
					upstream.ForgetChatNeedsResponses(p, ex.call.UpstreamModel)
					ex.skipResponsesForChat = true
					ex.fallbackProtocol = provider.Chat
					return nil
				case ex.callerProtocol == provider.Chat && ex.chatRefusal != nil:
					discardBody(response)
					copyRetryHeaders(ex.writer.Header(), ex.chatRefusal.headers)
					ex.fail(ex.chatRefusal.status, ex.chatRefusal.errorType, ex.chatRefusal.code,
						fmt.Sprintf("%s: %s (%s /responses returned 404)", p.ID, ex.chatRefusal.message, p.ID))
					return nil
				}
			}
			defer response.Body.Close()
			if (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusNotFound) &&
				protocol == provider.Chat && ex.callerProtocol == provider.Chat && p.Speaks(provider.Responses) && !ex.skipResponsesForChat {
				errorBody, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
				message, errorType, code := upstream.ErrorMessage(response.StatusCode, errorBody)
				if strings.Contains(strings.ToLower(message), provider.Responses.Endpoint()) {
					if errorType == "" {
						errorType = oai.ErrorTypeFor(response.StatusCode)
					}
					ex.chatRefusal = &upstreamRefusal{
						status:    response.StatusCode,
						errorType: errorType,
						code:      code,
						message:   message,
						headers:   response.Header.Clone(),
					}
					ex.fallbackProtocol = provider.Responses
					return nil
				}
				h.upstreamErrorBody(ex, p, response, errorBody)
				return nil
			}
			isUpstreamFault := response.StatusCode >= http.StatusInternalServerError
			if isUpstreamFault {
				upstream.RecordModelFailure(ex.call.Model)
			}
			if ex.hasNextModel && (isUpstreamFault || upstream.IsBlamedOnKey(response.StatusCode)) {
				errorBody, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
				message, _, _ := upstream.ErrorMessage(response.StatusCode, errorBody)
				ex.leaveToNextModel(response.StatusCode, p.ID+": "+message, fmt.Sprintf("answered %d", response.StatusCode))
				return nil
			}
			h.upstreamError(ex, p, response)
			return nil
		}
		upstream.RecordModelAnswer(ex.call.Model)
		return h.rejectWebPage(ex, p, protocol, upstreamRequest, response)
	}
}

func discardBody(response *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxErrorBodyBytes))
	response.Body.Close()
}

// A wrong base URL often lands on the site's own pages, which answer 200.
func (h *Passthrough) rejectWebPage(ex *exchange, p *provider.Provider, protocol provider.Protocol, upstreamRequest *http.Request, response *http.Response) *http.Response {
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") {
		response.Body.Close()
		message := fmt.Sprintf("%s: POST %s returned a web page, not an API response; check its %s base URL (it often ends in /v1)", p.ID, upstreamRequest.URL, protocol)
		if !ex.leaveToNextModel(http.StatusBadGateway, message, "answered a web page") {
			ex.fail(http.StatusBadGateway, "upstream_error", "not_an_api", message)
		}
		return nil
	}
	return response
}

// The returned write reports whether the caller is still there.
func (ex *exchange) startSSE(status int) func([]byte) bool {
	header := ex.writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	ex.writer.WriteHeader(status)
	ex.call.Status = status
	controller := http.NewResponseController(ex.writer)
	_ = controller.Flush()
	return func(chunk []byte) bool {
		if _, err := ex.writer.Write(chunk); err != nil {
			if !ex.hasEnded.Load() {
				ex.markCallerGone()
			}
			return false
		}
		ex.sentBody.Write(chunk)
		_ = controller.Flush()
		return true
	}
}

// These are the only changes passthrough makes to a chat request.
func rewriteChat(request map[string]json.RawMessage, upstreamModel string, isStreaming bool) (addedIncludeUsage bool, err error) {
	if request["model"], err = json.Marshal(upstreamModel); err != nil {
		return false, err
	}
	if err := developerRoleToSystem(request); err != nil {
		return false, err
	}
	if !isStreaming {
		return false, nil
	}
	return includeStreamUsage(request)
}

// Many chat-compatible upstreams reject the developer role.
func developerRoleToSystem(request map[string]json.RawMessage) error {
	var messages []map[string]json.RawMessage
	if json.Unmarshal(request["messages"], &messages) != nil {
		return nil
	}
	hasDeveloperRole := false
	for _, message := range messages {
		if string(message["role"]) == `"developer"` {
			message["role"] = json.RawMessage(`"system"`)
			hasDeveloperRole = true
		}
	}
	if !hasDeveloperRole {
		return nil
	}
	rewritten, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	request["messages"] = rewritten
	return nil
}

// A stream reports usage only when asked to. The upstream sends an extra chunk for it, which the caller that did not
// ask must not see: addedIncludeUsage says that Loom did the asking.
func includeStreamUsage(request map[string]json.RawMessage) (addedIncludeUsage bool, err error) {
	streamOptions := map[string]json.RawMessage{}
	if raw, ok := request["stream_options"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &streamOptions) != nil {
			return false, nil // not an object: pass it on and let the upstream reject it
		}
	}
	if isTrue(streamOptions["include_usage"]) {
		return false, nil
	}
	streamOptions["include_usage"] = json.RawMessage("true")
	request["stream_options"], err = json.Marshal(streamOptions)
	return true, err
}

func (h *Passthrough) forwardSSE(ex *exchange, p *provider.Provider, status int, bodyReader *bufio.Reader, stripAddedUsageChunk bool) json.RawMessage {
	write := ex.startSSE(status)

	var usage json.RawMessage
	skipNextBlankLine := false
	isCallerListening := true
	for isFirstLine := true; ; isFirstLine = false {
		line, err := readLine(bodyReader)
		if len(line) > 0 {
			if isFirstLine {
				ex.call.TTFB = time.Since(ex.startedAt)
			}
			trimmed := bytes.TrimRight(line, "\r\n")
			isDropped := skipNextBlankLine && len(trimmed) == 0
			skipNextBlankLine = false
			if data, ok := sseData(trimmed); ok {
				if bytes.Equal(data, doneMarker) {
					// Nothing follows [DONE]. Finish the event and stop here rather than wait for the upstream
					// to close: callers hang up right after [DONE], which is not a disconnect mid-stream.
					write(line)
					write([]byte("\n"))
					return usage
				}
				var chunk struct {
					Usage    json.RawMessage    `json:"usage"`
					Choices  *[]json.RawMessage `json:"choices"`
					Type     string             `json:"type"`
					Response struct {
						Usage json.RawMessage `json:"usage"`
					} `json:"response"`
					Message struct {
						Usage json.RawMessage `json:"usage"`
					} `json:"message"` // anthropic's message_start
				}
				isParsed := json.Unmarshal(data, &chunk) == nil
				switch {
				case isParsed && h.Protocol == provider.Anthropic:
					switch chunk.Type {
					case "message_start":
						usage = mergeAnthropicUsage(usage, chunk.Message.Usage)
					case "message_delta":
						usage = mergeAnthropicUsage(usage, chunk.Usage)
					case "message_stop":
						ex.hasEnded.Store(true)
					}
				case isParsed && h.Protocol == provider.Responses && endsResponsesStream[chunk.Type]:
					// Responses has no [DONE]: this event carries the usage and is the last one that matters.
					// Some upstreams (OpenRouter) still send [DONE] after it, which is forwarded as well.
					usage = chunk.Response.Usage
					ex.hasEnded.Store(true)
				}
				if isParsed && h.Protocol == provider.Chat && chunk.Choices != nil && hasFinishReason(*chunk.Choices) {
					ex.hasEnded.Store(true)
				}
				if isParsed && h.Protocol == provider.Chat && isPresent(chunk.Usage) {
					usage = chunk.Usage
					// The chunk an upstream sends for include_usage has empty choices; a blank line ends it.
					isUsageOnlyChunk := chunk.Choices != nil && len(*chunk.Choices) == 0
					if stripAddedUsageChunk && isUsageOnlyChunk {
						isDropped, skipNextBlankLine = true, true
					}
				}
				if !isDropped && ex.alias != "" && len(data) > 0 {
					if rewritten := rewriteResponseModel(data, ex.alias); !bytes.Equal(rewritten, data) {
						line = rewriteSSEDataLine(line, trimmed, data, rewritten)
					}
				}
			}
			if !isDropped && isCallerListening && !write(line) {
				if !ex.hasEnded.Load() {
					return usage
				}
				isCallerListening = false
			}
		}
		if err == io.EOF {
			return usage
		}
		if err != nil {
			if ex.hasEnded.Load() {
				return usage // the upstream broke off after its last event: nothing is missing
			}
			if ex.request.Context().Err() != nil {
				ex.markCallerGone()
				return usage
			}
			// The stream has started, so the error can only go into the stream, and it ends the stream
			// (no [DONE] or response.completed after it).
			message := fmt.Sprintf("%s: upstream stream broke: %v", p.ID, err)
			write(h.streamErrorEvent(message))
			ex.call.Error = message
			return usage
		}
	}
}

func hasFinishReason(choices []json.RawMessage) bool {
	for _, rawChoice := range choices {
		var choice struct {
			FinishReason string `json:"finish_reason"`
		}
		if json.Unmarshal(rawChoice, &choice) == nil && choice.FinishReason != "" {
			return true
		}
	}
	return false
}

var endsResponsesStream = map[string]bool{"response.completed": true, "response.failed": true, "response.incomplete": true}

func (h *Passthrough) streamErrorEvent(message string) []byte {
	if h.Protocol == provider.Anthropic {
		return append(append([]byte("event: error\ndata: "), anthropicErrorBody(http.StatusBadGateway, message)...), "\n\n"...)
	}
	if h.Protocol == provider.Responses {
		b, _ := json.Marshal(map[string]any{"type": "error", "code": "stream_broken", "message": message, "param": nil})
		return append(append([]byte("event: error\ndata: "), b...), "\n\n"...)
	}
	b, _ := json.Marshal(map[string]oai.ErrorBody{"error": {Message: message, Type: "upstream_error", Code: "stream_broken"}})
	return append(append([]byte("data: "), b...), "\n\n"...)
}

func (h *Passthrough) forwardJSON(ex *exchange, p *provider.Provider, response *http.Response, bodyReader *bufio.Reader) json.RawMessage {
	if ex.writer.Header().Get("Content-Type") == "" {
		ex.writer.Header().Set("Content-Type", "application/json")
	}
	replyBody, err := io.ReadAll(io.LimitReader(bodyReader, maxBufferedReplyBytes+1))
	if h.Protocol == provider.SystemOne && err == nil && len(replyBody) <= maxBufferedReplyBytes {
		replyBody = vendors.Of(p).SystemOneResult(ex.call.UpstreamModel, replyBody)
	}
	if ex.alias != "" && err == nil && len(replyBody) <= maxBufferedReplyBytes {
		replyBody = rewriteResponseModel(replyBody, ex.alias)
	}
	ex.writer.WriteHeader(response.StatusCode)
	ex.call.Status = response.StatusCode
	if _, writeErr := ex.writer.Write(replyBody); writeErr != nil {
		ex.markCallerGone()
		return nil
	}
	ex.sentBody.Write(replyBody)
	if err != nil {
		ex.call.Error = "read upstream response body: " + err.Error()
		return nil
	}
	if len(replyBody) > maxBufferedReplyBytes {
		_, _ = io.Copy(ex.writer, bodyReader)
		return nil
	}
	var reply struct {
		Usage json.RawMessage `json:"usage"`
	}
	_ = json.Unmarshal(replyBody, &reply)
	return reply.Usage
}

// The upstream's raw error body is not forwarded: it could be in any shape, so it is rewritten in the caller's
// protocol. The one exception: an Anthropic caller gets an Anthropic-shaped error as is, since Claude Code matches
// its wording to decide whether to retry without a feature.
func (h *Passthrough) upstreamError(ex *exchange, p *provider.Provider, response *http.Response) {
	errorBody, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	h.upstreamErrorBody(ex, p, response, errorBody)
}

func (h *Passthrough) upstreamErrorBody(ex *exchange, p *provider.Provider, response *http.Response, errorBody []byte) {
	ex.sentBody.Write(errorBody)
	message, errorType, code := upstream.ErrorMessage(response.StatusCode, errorBody)
	if errorType == "" {
		errorType = oai.ErrorTypeFor(response.StatusCode)
	}
	copyRetryHeaders(ex.writer.Header(), response.Header)
	if ex.callerProtocol == provider.Anthropic && isAnthropicError(errorBody) {
		ex.call.Status, ex.call.Error = response.StatusCode, p.ID+": "+message
		ex.writer.Header().Set("Content-Type", "application/json")
		ex.writer.WriteHeader(response.StatusCode)
		ex.writer.Write(errorBody)
		return
	}
	ex.fail(response.StatusCode, errorType, code, p.ID+": "+message)
}

func copyRetryHeaders(dst, src http.Header) {
	for name, values := range src {
		if isRetryHeader(name) {
			dst[name] = values
		}
	}
}

func isRetryHeader(name string) bool {
	lowerName := strings.ToLower(name)
	return lowerName == "retry-after" || lowerName == "x-should-retry" || strings.HasPrefix(lowerName, "x-ratelimit-") ||
		strings.HasPrefix(lowerName, "ratelimit") || strings.HasPrefix(lowerName, "anthropic-ratelimit-")
}

// Claude Code shows the Anthropic rate-limit headers. The rest (the upstream's cookies, server details and so on)
// stays behind.
func copyResponseHeaders(dst, src http.Header) {
	for name, values := range src {
		lowerName := strings.ToLower(name)
		if lowerName == "content-type" || strings.HasSuffix(lowerName, "request-id") || strings.HasPrefix(lowerName, "anthropic-ratelimit-") {
			dst[name] = values
		}
	}
}

func rewriteResponseModel(body []byte, model string) []byte {
	if model == "" || !bytes.Contains(body, []byte(`"model"`)) {
		return body
	}
	obj, err := jsonobj.Parse(body)
	if err != nil {
		return body
	}
	changed := false
	if obj.Get("model") != nil {
		obj.Set("model", model)
		changed = true
	}
	for _, nestedKey := range []string{"response", "message"} {
		raw := obj.Get(nestedKey)
		if len(raw) == 0 {
			continue
		}
		nested, err := jsonobj.Parse(raw)
		if err != nil || nested.Get("model") == nil {
			continue
		}
		nested.Set("model", model)
		if encoded, err := nested.MarshalJSON(); err == nil {
			obj.Set(nestedKey, json.RawMessage(encoded))
			changed = true
		}
	}
	if !changed {
		return body
	}
	rewritten, err := obj.MarshalJSON()
	if err != nil {
		return body
	}
	return rewritten
}

func rewriteSSEDataLine(line, trimmed, oldData, newData []byte) []byte {
	prefixLen := len(trimmed) - len(oldData)
	suffix := line[len(trimmed):]
	out := make([]byte, 0, prefixLen+len(newData)+len(suffix))
	out = append(out, line[:prefixLen]...)
	out = append(out, newData...)
	out = append(out, suffix...)
	return out
}

func hasTools(request map[string]json.RawMessage) bool {
	var tools []json.RawMessage
	return json.Unmarshal(request["tools"], &tools) == nil && len(tools) > 0
}

func hasToolsForResponses(request map[string]json.RawMessage) bool {
	if !hasTools(request) {
		return false
	}
	var effort string
	_ = json.Unmarshal(request["reasoning_effort"], &effort)
	return effort != "none"
}

func isTrue(raw json.RawMessage) bool { return string(raw) == "true" }

func protocolsOf(p *provider.Provider) string {
	var spoken []string
	for _, protocol := range provider.Protocols {
		if p.Speaks(protocol) {
			spoken = append(spoken, string(protocol))
		}
	}
	return strings.Join(spoken, ", ")
}
