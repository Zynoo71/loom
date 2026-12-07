package text

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Chat served over another protocol, for a vendor whose chat endpoint falls short of it
// (vendors.Vendor.ChatProtocol): the request is translated to it, the upstream always streams, and its events are
// encoded back as chat chunks, or gathered into one completion for a caller that did not ask to stream.

type chatReplyReader func(h *Passthrough, ex *exchange, p *provider.Provider, response *http.Response, encoder *chatEncoder) (json.RawMessage, string)

type chatTranslator struct {
	translateRequest func(request map[string]json.RawMessage, model string) (map[string]any, []string, error)
	readReply        chatReplyReader
}

var chatTranslatorByProtocol = map[provider.Protocol]chatTranslator{
	provider.Anthropic: {chatToMessages, (*Passthrough).readMessages},
	provider.Responses: {chatToResponses, (*Passthrough).readResponses},
}

func (h *Passthrough) chatVia(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage, protocol provider.Protocol) {
	translator := chatTranslatorByProtocol[protocol]
	translated, notices, err := translator.translateRequest(request, entry.Model.Upstream)
	var refusal *untranslatable
	if errors.As(err, &refusal) {
		message := fmt.Sprintf("%s: %s", refusal.param, refusal.why)
		if !ex.leaveToNextModel(http.StatusBadRequest, message, "cannot take "+refusal.param) {
			ex.failParam(http.StatusBadRequest, "untranslatable", refusal.param, message)
		}
		return
	}
	h.sendChatVia(ex, catalog, entry, request, protocol, translator.readReply, translated, notices)
}

func (h *Passthrough) chatViaPreparedResponses(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage, translated map[string]any, notices []string) {
	h.sendChatVia(ex, catalog, entry, request, provider.Responses, (*Passthrough).readResponses, translated, notices)
}

func (h *Passthrough) chatViaFallbackResponses(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage) {
	translated, notices, err := chatToResponses(request, entry.Model.Upstream)
	var refusal *untranslatable
	if errors.As(err, &refusal) {
		message := fmt.Sprintf("%s: %s (chat refused: %s)", refusal.param, refusal.why, ex.chatRefusal.message)
		if !ex.leaveToNextModel(http.StatusBadRequest, message, "cannot take "+refusal.param) {
			ex.failParam(http.StatusBadRequest, "untranslatable", refusal.param, message)
		}
		return
	}
	if h.sendChatVia(ex, catalog, entry, request, provider.Responses, (*Passthrough).readResponses, translated, notices) {
		upstream.RecordChatNeedsResponses(entry.Provider, entry.Model.Upstream, hasTools(request))
	}
}

func (h *Passthrough) sendChatVia(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage, protocol provider.Protocol, readReply chatReplyReader, translated map[string]any, notices []string) bool {
	p := entry.Provider
	ex.call.UpstreamProtocol = string(protocol)
	isStreaming := isTrue(request["stream"])
	ex.call.Stream = isStreaming

	body, err := json.Marshal(translated)
	if err != nil {
		ex.fail(http.StatusInternalServerError, "server_error", "rewrite_failed", "translate request: "+err.Error())
		return false
	}
	response := h.sendTranslated(ex, p, protocol, body, notices)
	if response == nil {
		return false
	}
	defer response.Body.Close()

	var sendEvent func([]byte) bool // nil unless the caller streams
	if isStreaming {
		sendEvent = ex.startSSE(http.StatusOK)
	}
	encoder := newChatEncoder(ex.responseModel(entry.Name), sendEvent)
	encoder.afterFinishReason = func() { ex.hasEnded.Store(true) }

	rawUsage, breakReason := readReply(h, ex, p, response, encoder)
	if h.endIfBrokenOff(ex, sendEvent, breakReason) {
		return false
	}
	var chatUsage map[string]any
	if usage, wasReported := h.recordUsageAndPrice(ex, p, catalog, rawUsage); wasReported {
		chatUsage = chatUsageOf(usage)
	}
	ex.hasEnded.Store(true)
	if isStreaming {
		var streamOptions struct {
			IncludeUsage bool `json:"include_usage"`
		}
		_ = json.Unmarshal(request["stream_options"], &streamOptions)
		if chatUsage != nil && streamOptions.IncludeUsage {
			encoder.sendChunk([]any{}, chatUsage)
		}
		sendEvent([]byte("data: [DONE]\n\n"))
		return true
	}
	ex.replyJSON(encoder.buildCompletion(chatUsage))
	return true
}

// Chat counts cache hits and writes inside the prompt tokens; Loom's usage keeps them beside the input.
func chatUsageOf(usage store.Usage) map[string]any {
	promptTokens := usage.In + usage.CacheRead + usage.CacheWrite
	return map[string]any{"prompt_tokens": promptTokens, "completion_tokens": usage.Out, "total_tokens": promptTokens + usage.Out,
		"prompt_tokens_details": map[string]int64{"cached_tokens": usage.CacheRead, "cache_write_tokens": usage.CacheWrite}}
}

// chatEncoder sends a chunk for each piece of the reply to a streaming caller, and keeps the whole reply for one that
// does not stream.
type chatEncoder struct {
	sendEvent         func([]byte) bool // nil when the caller does not stream
	afterFinishReason func()
	id, model         string
	createdUnix       int64
	hasStarted        bool
	content           strings.Builder
	reasoningText     strings.Builder
	calls             []*chatCall
	callByBlockIndex  map[int]*chatCall
	finishReason      string
}

type chatCall struct {
	index     int
	id, name  string
	arguments strings.Builder
}

func newChatEncoder(model string, sendEvent func([]byte) bool) *chatEncoder {
	return &chatEncoder{sendEvent: sendEvent, id: newID("chatcmpl-"), model: model, createdUnix: time.Now().Unix(), callByBlockIndex: map[int]*chatCall{}}
}

func (e *chatEncoder) sendChunk(choices []any, usage map[string]any) {
	if e.sendEvent == nil {
		return
	}
	chunk := map[string]any{"id": e.id, "object": "chat.completion.chunk", "created": e.createdUnix, "model": e.model, "choices": choices}
	if usage != nil {
		chunk["usage"] = usage
	}
	b, _ := json.Marshal(chunk)
	e.sendEvent(append(append([]byte("data: "), b...), "\n\n"...))
}

func (e *chatEncoder) sendDelta(delta map[string]any) {
	if !e.hasStarted {
		e.hasStarted = true
		delta["role"] = "assistant"
	}
	e.sendChunk([]any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}, nil)
}

func (e *chatEncoder) text(delta string) {
	if delta != "" {
		e.content.WriteString(delta)
		e.sendDelta(map[string]any{"content": delta})
	}
}

func (e *chatEncoder) reasoning(delta string) {
	if delta != "" {
		e.reasoningText.WriteString(delta)
		e.sendDelta(map[string]any{"reasoning_content": delta})
	}
}

// A call's id and name come once, when the call starts; later events carry only arguments.
func (e *chatEncoder) toolCall(blockIndex int, id, name, argumentsDelta string) {
	call, ok := e.callByBlockIndex[blockIndex]
	if !ok {
		call = &chatCall{index: len(e.calls), id: id, name: name}
		e.calls = append(e.calls, call)
		e.callByBlockIndex[blockIndex] = call
		e.sendDelta(map[string]any{"tool_calls": []any{map[string]any{"index": call.index, "id": id, "type": "function",
			"function": map[string]string{"name": name, "arguments": ""}}}})
	}
	if argumentsDelta != "" {
		call.arguments.WriteString(argumentsDelta)
		e.sendDelta(map[string]any{"tool_calls": []any{map[string]any{"index": call.index, "function": map[string]string{"arguments": argumentsDelta}}}})
	}
}

func (e *chatEncoder) finish(finishReason string) {
	e.finishReason = finishReason
	if e.afterFinishReason != nil {
		e.afterFinishReason()
	}
	e.sendChunk([]any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finishReason}}, nil)
}

func (e *chatEncoder) buildCompletion(usage map[string]any) map[string]any {
	message := map[string]any{"role": "assistant", "content": nil}
	if e.content.Len() > 0 {
		message["content"] = e.content.String()
	}
	if e.reasoningText.Len() > 0 {
		message["reasoning_content"] = e.reasoningText.String()
	}
	if len(e.calls) > 0 {
		calls := make([]any, len(e.calls))
		for i, call := range e.calls {
			calls[i] = map[string]any{"id": call.id, "type": "function", "function": map[string]string{"name": call.name, "arguments": call.arguments.String()}}
		}
		message["tool_calls"] = calls
	}
	completion := map[string]any{"id": e.id, "object": "chat.completion", "created": e.createdUnix, "model": e.model,
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": e.finishReason}}}
	if usage != nil {
		completion["usage"] = usage
	}
	return completion
}
