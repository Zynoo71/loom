package text

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Anthropic Messages is relayed like the other two protocols, with what Claude Code asks of a gateway
// (its gateway compatibility guide): every anthropic-* header goes upstream unchanged, and an upstream error
// that is already in Anthropic's shape reaches the caller unchanged, since Claude Code reads its wording to
// decide whether to retry without a feature.

// Anthropic's own status for an overloaded API; net/http has no name for it.
const statusAnthropicOverloaded = 529

var anthropicErrorTypeByStatus = map[int]string{
	http.StatusBadRequest:            "invalid_request_error",
	http.StatusUnauthorized:          "authentication_error",
	http.StatusForbidden:             "permission_error",
	http.StatusNotFound:              "not_found_error",
	http.StatusRequestEntityTooLarge: "request_too_large",
	http.StatusTooManyRequests:       "rate_limit_error",
	statusAnthropicOverloaded:        "overloaded_error",
}

func anthropicErrorBody(status int, message string) []byte {
	errorType, ok := anthropicErrorTypeByStatus[status]
	switch {
	case ok:
	case status >= http.StatusInternalServerError:
		errorType = "api_error"
	default:
		errorType = "invalid_request_error"
	}
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": errorType, "message": message}})
	return b
}

func writeAnthropicError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(anthropicErrorBody(status, message))
}

func isAnthropicError(body []byte) bool {
	var e struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &e) == nil && e.Type == "error" && e.Error.Type != ""
}

// A beta feature pairs a header with body fields, so dropping the header while passing the body breaks it.
func copyAnthropicHeaders(dst, src http.Header) {
	for name, values := range src {
		if strings.HasPrefix(strings.ToLower(name), "anthropic-") {
			dst[name] = values
		}
	}
}

type anthropicUsage struct {
	InputTokens              int64 `json:"input_tokens,omitempty"`
	OutputTokens             int64 `json:"output_tokens,omitempty"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens,omitempty"`
}

// message_start gives the input and message_delta the final output, but some upstreams (MiniMax, DashScope) report
// the input only in message_delta, or zero in message_start. The counts are cumulative, so the last non-zero one wins.
func mergeAnthropicUsage(prev, next json.RawMessage) json.RawMessage {
	var merged, update anthropicUsage
	_ = json.Unmarshal(prev, &merged)
	if json.Unmarshal(next, &update) != nil {
		return prev
	}
	for _, field := range []struct{ dst, src *int64 }{
		{&merged.InputTokens, &update.InputTokens}, {&merged.OutputTokens, &update.OutputTokens},
		{&merged.CacheReadInputTokens, &update.CacheReadInputTokens}, {&merged.CacheCreationInputTokens, &update.CacheCreationInputTokens},
	} {
		if *field.src != 0 {
			*field.dst = *field.src
		}
	}
	out, _ := json.Marshal(merged)
	return out
}

// The upstream's answer is passed on as is, 404 included: Claude Code then estimates the count itself. Counting
// costs nothing, so it is not recorded.
func (h *Passthrough) CountTokens(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "read request body: "+err.Error())
		return
	}
	var request map[string]json.RawMessage
	var modelName string
	if json.Unmarshal(body, &request) != nil || json.Unmarshal(request["model"], &modelName) != nil || modelName == "" {
		writeAnthropicError(w, http.StatusBadRequest, "the body must be a JSON object with model, written as provider/model")
		return
	}
	entry, err := h.Catalog().Resolve(modelName)
	if err != nil {
		status := http.StatusBadRequest
		var notFound *provider.NotFoundError
		if errors.As(err, &notFound) {
			status = http.StatusNotFound
		}
		writeAnthropicError(w, status, err.Error())
		return
	}
	p := entry.Provider
	if !p.Speaks(provider.Anthropic) {
		writeAnthropicError(w, http.StatusBadRequest, fmt.Sprintf("%s does not speak anthropic (it speaks %s)", p.ID, protocolsOf(p)))
		return
	}
	request["model"], _ = json.Marshal(entry.Model.Upstream)
	upstreamBody, _ := json.Marshal(request)
	upstreamRequest, err := upstream.NewRequest(r.Context(), p, provider.Anthropic, http.MethodPost, "/v1/messages/count_tokens", bytes.NewReader(upstreamBody))
	if err != nil {
		writeAnthropicError(w, http.StatusBadGateway, err.Error())
		return
	}
	copyAnthropicHeaders(upstreamRequest.Header, r.Header)
	response, err := upstream.Client.Do(upstreamRequest)
	if err != nil {
		writeAnthropicError(w, http.StatusBadGateway, fmt.Sprintf("%s: cannot reach upstream: %v", p.ID, err))
		return
	}
	defer response.Body.Close()
	copyResponseHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(response.Body, maxErrorBodyBytes))
}
