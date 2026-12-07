package text

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/store"
)

func (r *rig) callResponses(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	w := httptest.NewRecorder()
	r.responses.ServeHTTP(w, req)
	return w
}

const responsesReply = `{"id":"resp_1","object":"response","model":"gpt-real","status":"completed","output":[],"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":30},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":5}}}`

func TestResponsesPassthrough(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, responsesReply)
	})
	answer := rig.callResponses(`{"model":"up/fast","input":[{"role":"developer","content":"rules"},{"role":"user","content":"hi"}]}`)
	if answer.Code != 200 || answer.Body.String() != responsesReply {
		t.Fatalf("the response should reach the caller unchanged: %d %s", answer.Code, answer.Body)
	}
	if rig.lastUpstreamRequest.URL.Path != "/v1/responses" || rig.lastUpstreamBody["model"] != "gpt-real" {
		t.Errorf("wrong upstream request: %s model=%v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody["model"])
	}
	if raw := rig.lastUpstreamBody["_raw"].(string); !strings.Contains(raw, `"role":"developer"`) || strings.Contains(raw, "stream_options") {
		t.Errorf("only model should change (Responses takes the developer role): %s", raw)
	}
	call := rig.latestCall()
	if call.CallerProtocol != "responses" || call.UpstreamProtocol != "responses" || call.Usage != (store.Usage{In: 70, Out: 20, CacheRead: 30, Reasoning: 5}) || !call.Priced {
		t.Errorf("record: %+v", call)
	}
}

const completedEvent = `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":9,"output_tokens":24}}}`

// Upstreams end a Responses stream in two ways: after response.completed (OpenAI) or with a [DONE] after it
// (OpenRouter).
func TestResponsesStreamPassesThroughHoweverItEnds(t *testing.T) {
	for name, upstream := range map[string]string{
		"events, no [DONE]": "event: response.created\ndata: {\"type\":\"response.created\"}\n\n" +
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n" +
			"event: response.completed\ndata: " + completedEvent + "\n\n",
		"data only, then [DONE]": "data: {\"type\":\"response.created\"}\n\n" +
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n" +
			"data: " + completedEvent + "\n\ndata: [DONE]\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, upstream)
			})
			w := r.callResponses(`{"model":"up/fast","stream":true,"input":"hi"}`)
			if w.Body.String() != upstream {
				t.Errorf("the stream should pass through unchanged:\n%q", w.Body)
			}
			if c := r.latestCall(); c.Status != 200 || c.Error != "" || c.Usage.In != 9 || c.Usage.Out != 24 || !c.Stream {
				t.Errorf("usage should come from response.completed: %+v", c)
			}
		})
	}
}

func TestResponsesStreamBroken(t *testing.T) {
	breakAfter := func(events ...string) *rig {
		return newRig(t, func(w http.ResponseWriter, req *http.Request) {
			sse(w, events...)
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
		})
	}
	rig := breakAfter(`{"type":"response.created"}`)
	out := rig.callResponses(`{"model":"up/fast","stream":true,"input":"hi"}`).Body.String()
	if !strings.Contains(out, "event: error\ndata: ") || !strings.Contains(out, `"code":"stream_broken"`) {
		t.Errorf("a break before response.completed should end the stream with an error event:\n%s", out)
	}
	if c := rig.latestCall(); c.Error == "" {
		t.Error("the break should be recorded")
	}

	rig = breakAfter(completedEvent)
	out = rig.callResponses(`{"model":"up/fast","stream":true,"input":"hi"}`).Body.String()
	if strings.Contains(out, "error") {
		t.Errorf("a break after response.completed loses nothing and should not be reported:\n%s", out)
	}
	if c := rig.latestCall(); c.Status != 200 || c.Error != "" || c.Usage.Out != 24 {
		t.Errorf("record: %+v", c)
	}
}

func TestNestedRejectStopsOnlyTheNamedSubfield(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, responsesReply)
	})
	answer := rig.callResponses(`{"model":"up/fast","input":"hi","text":{"format":{"type":"json_object"}}}`)
	if e := errorOf(t, answer); answer.Code != 400 || e.Code != "unsupported_field" || e.Param == nil || *e.Param != "text.format" {
		t.Errorf("text.format: %d %+v", answer.Code, e)
	}
	if w := rig.callResponses(`{"model":"up/fast","input":"hi","text":{"verbosity":"low"}}`); w.Code != 200 {
		t.Errorf("text without format should pass: %d %s", w.Code, w.Body)
	}
}
