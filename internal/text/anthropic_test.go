package text

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/store"
)

// Claude Code sends its own key, version and beta headers.
func (r *rig) callMessages(path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("X-Api-Key", "the-callers-loom-key")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	req.Header.Set("Anthropic-Beta", "interleaved-thinking-2025-05-14,context-management-2025-06-27")
	w := httptest.NewRecorder()
	if strings.HasSuffix(req.URL.Path, "/count_tokens") {
		r.messages.CountTokens(w, req)
	} else {
		r.messages.ServeHTTP(w, req)
	}
	return w
}

func anthropicErrorOf(t *testing.T, w *httptest.ResponseRecorder) (typ, msg string) {
	t.Helper()
	var e struct {
		Type  string `json:"type"`
		Error struct{ Type, Message string }
	}
	if json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Type != "error" || e.Error.Type == "" {
		t.Fatalf("not an Anthropic error: %s", w.Body)
	}
	return e.Error.Type, e.Error.Message
}

const messagesReply = `{"id":"msg_1","type":"message","role":"assistant","model":"gpt-real","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":30,"cache_creation_input_tokens":10}}`

func TestMessagesPassthrough(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Anthropic-Ratelimit-Unified-Status", "allowed")
		io.WriteString(w, messagesReply)
	})
	answer := rig.callMessages("/v1/messages?beta=true", `{"model":"up/fast","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"context_management":{"edits":[]}}`)
	if answer.Code != 200 || answer.Body.String() != messagesReply || answer.Header().Get("Anthropic-Ratelimit-Unified-Status") != "allowed" {
		t.Fatalf("the reply and its rate-limit headers should reach the caller unchanged: %d %v %s", answer.Code, answer.Header(), answer.Body)
	}
	up := rig.lastUpstreamRequest
	if up.URL.Path != "/anthropic/v1/messages" || up.URL.RawQuery != "beta=true" || rig.lastUpstreamBody["model"] != "gpt-real" || rig.lastUpstreamBody["context_management"] == nil {
		t.Errorf("wrong upstream request: %s?%s %v", up.URL.Path, up.URL.RawQuery, rig.lastUpstreamBody)
	}
	if up.Header.Get("X-Api-Key") != "k-up" || up.Header.Get("Authorization") != "Bearer k-up" ||
		up.Header.Get("Anthropic-Version") != "2023-06-01" || up.Header.Get("Anthropic-Beta") != "interleaved-thinking-2025-05-14,context-management-2025-06-27" {
		t.Errorf("the provider's key, and the caller's anthropic-* headers, should go upstream: %v", up.Header)
	}
	// input_tokens already leaves out the cache counts.
	if c := rig.latestCall(); c.CallerProtocol != "anthropic" || c.UpstreamProtocol != "anthropic" || c.Usage != (store.Usage{In: 100, Out: 20, CacheRead: 30, CacheWrite: 10}) {
		t.Errorf("record: %+v", c)
	}
}

func TestMessagesStream(t *testing.T) {
	// MiniMax-style: message_start reports no input; message_delta carries the real counts.
	const stream = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":0,\"output_tokens\":1,\"cache_read_input_tokens\":30}}}\n\n" +
		"event: ping\ndata: {\"type\":\"ping\"}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":100,\"output_tokens\":20}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, stream)
	})
	answer := rig.callMessages("/v1/messages", `{"model":"up/fast","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if answer.Code != 200 || answer.Body.String() != stream {
		t.Fatalf("the stream should reach the caller unchanged:\n%s", answer.Body)
	}
	if c := rig.latestCall(); c.Status != 200 || c.Error != "" || c.Usage != (store.Usage{In: 100, Out: 20, CacheRead: 30}) {
		t.Errorf("usage is merged from message_start and message_delta: %+v", c)
	}
}

func TestMessagesErrors(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.Header.Get("Anthropic-Beta"), "zhipu") {
			w.WriteHeader(403)
			io.WriteString(w, `{"code":1001,"msg":"no access","success":false}`)
			return
		}
		w.WriteHeader(400)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"thinking: unknown field"}}`)
	})
	// An Anthropic-shaped upstream error reaches the caller word for word: Claude Code reads it to decide retries.
	answer := rig.callMessages("/v1/messages", `{"model":"up/fast","max_tokens":64,"messages":[]}`)
	if answer.Code != 400 || answer.Body.String() != `{"type":"error","error":{"type":"invalid_request_error","message":"thinking: unknown field"}}` {
		t.Errorf("upstream error: %d %s", answer.Code, answer.Body)
	}
	if c := rig.latestCall(); c.Status != 400 || c.Error != "up: thinking: unknown field" {
		t.Errorf("the record still names the provider: %+v", c)
	}
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"up/fast","max_tokens":64,"messages":[]}`))
	req.Header.Set("Anthropic-Beta", "zhipu")
	answer = httptest.NewRecorder()
	rig.messages.ServeHTTP(answer, req)
	if typ, msg := anthropicErrorOf(t, answer); answer.Code != 403 || typ != "permission_error" || !strings.HasPrefix(msg, "up: ") {
		t.Errorf("an error in any other shape should be rewritten into Anthropic's: %d %s %s", answer.Code, typ, msg)
	}
	for body, want := range map[string]string{
		`{"model":"nope","max_tokens":8,"messages":[]}`:           "not_found_error",
		`{"model":"chatonly/plain","max_tokens":8,"messages":[]}`: "invalid_request_error",
	} {
		w := rig.callMessages("/v1/messages", body)
		if typ, _ := anthropicErrorOf(t, w); typ != want {
			t.Errorf("Loom's own errors should be Anthropic-shaped too: %s → %d %s", body, w.Code, w.Body)
		}
	}
}

func TestCountTokens(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/anthropic/v1/messages/count_tokens" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"input_tokens":42}`)
	})
	answer := rig.callMessages("/v1/messages/count_tokens", `{"model":"up/fast","messages":[{"role":"user","content":"hi"}]}`)
	if answer.Code != 200 || answer.Body.String() != `{"input_tokens":42}` || rig.lastUpstreamBody["model"] != "gpt-real" || rig.lastUpstreamRequest.Header.Get("Anthropic-Beta") == "" {
		t.Errorf("count_tokens: %d %s, upstream got %v", answer.Code, answer.Body, rig.lastUpstreamBody)
	}
	if w := rig.callMessages("/v1/messages/count_tokens", `{"model":"nope"}`); w.Code != 404 {
		t.Errorf("unknown model: %d %s", w.Code, w.Body)
	}
}
