package text

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// routeRig is two upstreams, a and b, and the alias "both" naming a/m then b/m. Each test has its own provider ids,
// as a model that failed rests for the whole package.
type routeRig struct {
	t                 *testing.T
	a, b              http.HandlerFunc
	askedUpstreams    []string // in the order asked
	db                *store.Store
	chat              *Passthrough
	messages          *Passthrough
	ids               [2]string
	closedUpstreamURL string
}

func newRouteRig(t *testing.T, a, b string) *routeRig {
	r := &routeRig{t: t, ids: [2]string{a, b}}
	serve := func(name string, h *http.HandlerFunc) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			r.askedUpstreams = append(r.askedUpstreams, name)
			(*h)(w, req)
		}))
		t.Cleanup(s.Close)
		return s
	}
	upstreamA, upstreamB := serve(a, &r.a), serve(b, &r.b)
	gone := httptest.NewServer(http.NotFoundHandler())
	r.closedUpstreamURL = gone.URL
	gone.Close()
	catalog, err := provider.Parse([]byte(`{"providers": [
	  {"id": "`+a+`", "chat": "`+upstreamA.URL+`", "models": ["m"]},
	  {"id": "`+b+`", "chat": "`+upstreamB.URL+`", "anthropic": "`+upstreamB.URL+`", "models": ["m"]},
	  {"id": "`+a+`-gone", "chat": "`+r.closedUpstreamURL+`", "models": ["m"]}],
	  "aliases": {"both": {"models": ["`+a+`/m", "`+b+`/m"]}, "gone": {"models": ["`+a+`-gone/m", "`+b+`/m"]}}}`), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r.db, _ = store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	t.Cleanup(func() { r.db.Close() })
	r.chat = &Passthrough{Protocol: provider.Chat, Catalog: func() *provider.Catalog { return catalog }, Store: r.db, Log: log}
	r.messages = &Passthrough{Protocol: provider.Anthropic, Catalog: r.chat.Catalog, Store: r.db, Log: log}
	return r
}

func (r *routeRig) call(h *Passthrough, path, body string) *httptest.ResponseRecorder {
	r.askedUpstreams = nil
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
	r.db.Flush()
	return w
}

// The latest call comes first.
func (r *routeRig) latestCalls(n int) []store.Call {
	calls, err := r.db.Recent(context.Background(), n)
	if err != nil {
		r.t.Fatal(err)
	}
	return calls
}

func status(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, body)
	}
}

func TestAliasFallsBackToNextModelAndRecordsTheFailure(t *testing.T) {
	rig := newRouteRig(t, "fa", "fb")
	rig.a, rig.b = status(503, `{"error":{"message":"overloaded"}}`), status(200, nonStreamReply)
	answer := rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","messages":[]}`)
	if answer.Code != 200 || strings.Join(rig.askedUpstreams, ",") != "fa,fb" || answer.Header().Get("X-Loom-Route") != "fa/m (answered 503), fb/m" {
		t.Fatalf("fb should answer: %d %v %q", answer.Code, rig.askedUpstreams, answer.Header().Get("X-Loom-Route"))
	}
	calls := rig.latestCalls(2)
	if c := calls[0]; c.Provider != "fb" || c.Status != 200 || c.Notice != "fa/m answered 503; used fb/m" || c.Usage.In == 0 {
		t.Errorf("the call is fb's, saying why: %+v", c)
	}
	if c := calls[1]; c.Provider != "fa" || c.Status != 503 || c.Error != "fa: overloaded" || c.Notice != "both: fb/m took over" {
		t.Errorf("fa's failure is a call of its own: %+v", c)
	}

	answer = rig.call(rig.chat, "/v1/chat/completions", `{"model":"gone","messages":[]}`)
	if answer.Code != 200 || strings.Join(rig.askedUpstreams, ",") != "fb" || rig.latestCalls(1)[0].Notice != "fa-gone/m is unreachable; used fb/m" {
		t.Errorf("an upstream that cannot be reached is passed over: %d %v %+v", answer.Code, rig.askedUpstreams, rig.latestCalls(1)[0])
	}
}

// A request the upstream refuses (400) would fare no better elsewhere.
func TestAliasRefusalIsTheAnswer(t *testing.T) {
	rig := newRouteRig(t, "ra", "rb")
	rig.a, rig.b = status(400, `{"error":{"message":"bad messages"}}`), status(200, nonStreamReply)
	answer := rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","messages":[]}`)
	if answer.Code != 400 || strings.Join(rig.askedUpstreams, ",") != "ra" || errorOf(t, answer).Message != "ra: bad messages" {
		t.Errorf("ra's refusal answers: %d %v %s", answer.Code, rig.askedUpstreams, answer.Body)
	}
}

func TestAliasAnswersWithTheLastFailureWhenAllFail(t *testing.T) {
	rig := newRouteRig(t, "xa", "xb")
	rig.a, rig.b = status(502, `{"error":{"message":"bad gateway"}}`), status(500, `{"error":{"message":"broken"}}`)
	answer := rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","messages":[]}`)
	if answer.Code != 500 || errorOf(t, answer).Message != "xb: broken" || answer.Header().Get("X-Loom-Route") != "xa/m (answered 502), xb/m" {
		t.Errorf("xb's failure answers: %d %s %q", answer.Code, answer.Body, answer.Header().Get("X-Loom-Route"))
	}
	if c := rig.latestCalls(1)[0]; c.Provider != "xb" || c.Status != 500 || c.Notice != "xa/m answered 502; used xb/m" {
		t.Errorf("the call: %+v", c)
	}
}

// A model rests after failing three times in a row.
func TestAliasSkipsARestingModelAndTriesItLast(t *testing.T) {
	rig := newRouteRig(t, "sa", "sb")
	rig.a, rig.b = status(503, `{"error":{"message":"down"}}`), status(200, nonStreamReply)
	for range 3 {
		rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","messages":[]}`)
	}
	answer := rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","messages":[]}`)
	if answer.Code != 200 || strings.Join(rig.askedUpstreams, ",") != "sb" || answer.Header().Get("X-Loom-Route") != "sa/m (is resting), sb/m" {
		t.Errorf("sa rests: %d %v %q", answer.Code, rig.askedUpstreams, answer.Header().Get("X-Loom-Route"))
	}
	if c := rig.latestCalls(1)[0]; c.Notice != "sa/m is resting; used sb/m" {
		t.Errorf("the call says so: %+v", c)
	}
	rig.b = status(503, `{"error":{"message":"down too"}}`)
	answer = rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","messages":[]}`)
	if answer.Code != 503 || strings.Join(rig.askedUpstreams, ",") != "sb,sa" || errorOf(t, answer).Message != "sa: down" {
		t.Errorf("sb fails, so sa after all: %d %v %s", answer.Code, rig.askedUpstreams, answer.Body)
	}
}

func TestAliasDoesNotFallBackOnceTheStreamHasBegun(t *testing.T) {
	rig := newRouteRig(t, "ta", "tb")
	rig.a = func(w http.ResponseWriter, _ *http.Request) {
		sse(w, `{"id":"c1","choices":[{"index":0,"delta":{"content":"he"}}]}`)
	}
	rig.b = status(200, nonStreamReply)
	answer := rig.call(rig.chat, "/v1/chat/completions", `{"model":"both","stream":true,"messages":[]}`)
	if strings.Join(rig.askedUpstreams, ",") != "ta" || !strings.Contains(answer.Body.String(), `"he"`) {
		t.Errorf("ta's stream is the answer, broken as it is: %v %s", rig.askedUpstreams, answer.Body)
	}
}

func TestAliasPassesOverAModelNotSpeakingTheProtocol(t *testing.T) {
	rig := newRouteRig(t, "pa", "pb")
	rig.b = status(200, `{"id":"msg_1","type":"message","role":"assistant","content":[],"usage":{"input_tokens":3,"output_tokens":1}}`)
	answer := rig.call(rig.messages, "/v1/messages", `{"model":"both","max_tokens":1,"messages":[]}`)
	if answer.Code != 200 || strings.Join(rig.askedUpstreams, ",") != "pb" {
		t.Fatalf("pb serves the Anthropic request: %d %v %s", answer.Code, rig.askedUpstreams, answer.Body)
	}
	calls := rig.latestCalls(2)
	if calls[0].Notice != "pa/m does not speak anthropic; used pb/m" || len(calls) != 1 {
		t.Errorf("one call, saying why: %+v", calls)
	}
}

func TestAliasResponsesReturnRequestedAliasAsModel(t *testing.T) {
	var handler http.HandlerFunc
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		handler(w, req)
	}))
	t.Cleanup(server.Close)

	catalog, err := provider.Parse([]byte(`{"providers": [
	  {"id": "up", "chat": "`+server.URL+`/v1", "responses": "`+server.URL+`/v1", "anthropic": "`+server.URL+`/anthropic", "models": [{"id": "fast", "upstream": "gpt-real"}]},
	  {"id": "chatonly", "chat": "`+server.URL+`/v1", "models": ["plain"]},
	  {"id": "resonly", "responses": "`+server.URL+`/v1", "models": ["r"]},
	  {"id": "oa", "decisions": "`+server.URL+`/v1", "models": [{"id": "luna", "upstream": "gpt-6-luna", "kind": "decision"}]}
	], "aliases": {
	  "smart": "up/fast",
	  "chat-via-res": "resonly/r",
	  "res-via-chat": "chatonly/plain",
	  "decide": "oa/luna"
	}}`), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	getCatalog := func() *provider.Catalog { return catalog }
	chat := &Passthrough{Protocol: provider.Chat, Catalog: getCatalog, Store: db, Log: log}
	responses := &Passthrough{Protocol: provider.Responses, Catalog: getCatalog, Store: db, Log: log}
	messages := &Passthrough{Protocol: provider.Anthropic, Catalog: getCatalog, Store: db, Log: log}
	systemOne := &Passthrough{Protocol: provider.SystemOne, Catalog: getCatalog, Store: db, Log: log}

	call := func(h *Passthrough, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
		db.Flush()
		return w
	}

	t.Run("chat passthrough JSON and SSE", func(t *testing.T) {
		handler = status(200, `{"id":"c1","object":"chat.completion","model":"gpt-real","choices":[{"index":0,"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		w := call(chat, "/v1/chat/completions", `{"model":"smart","messages":[{"role":"user","content":"hi"}]}`)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"model":"smart"`) || strings.Contains(w.Body.String(), `"gpt-real"`) {
			t.Fatalf("chat JSON: %d %s", w.Code, w.Body)
		}
		calls, _ := db.Recent(context.Background(), 1)
		if calls[0].Model != "up/fast" {
			t.Errorf("calls.model = %q, want up/fast", calls[0].Model)
		}
		// Direct provider/model call keeps upstream's model unchanged.
		direct := call(chat, "/v1/chat/completions", `{"model":"up/fast","messages":[{"role":"user","content":"hi"}]}`)
		if direct.Code != 200 || !strings.Contains(direct.Body.String(), `"model":"gpt-real"`) {
			t.Errorf("direct call should keep upstream model: %d %s", direct.Code, direct.Body)
		}

		handler = func(w http.ResponseWriter, _ *http.Request) {
			sse(w, `{"id":"c1","model":"gpt-real","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`, `[DONE]`)
		}
		sw := call(chat, "/v1/chat/completions", `{"model":"smart","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		if sw.Code != 200 || !strings.Contains(sw.Body.String(), `"model":"smart"`) || strings.Contains(sw.Body.String(), `"gpt-real"`) {
			t.Errorf("chat SSE: %d %s", sw.Code, sw.Body)
		}
	})

	t.Run("responses passthrough JSON and SSE", func(t *testing.T) {
		handler = status(200, `{"id":"resp_1","object":"response","model":"gpt-real","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
		w := call(responses, "/v1/responses", `{"model":"smart","input":"hi"}`)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"model":"smart"`) || strings.Contains(w.Body.String(), `"gpt-real"`) {
			t.Errorf("responses JSON: %d %s", w.Code, w.Body)
		}
		handler = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-real\"}}\n\n"+
				"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-real\",\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		}
		sw := call(responses, "/v1/responses", `{"model":"smart","stream":true,"input":"hi"}`)
		if sw.Code != 200 || strings.Count(sw.Body.String(), `"model":"smart"`) != 2 || strings.Contains(sw.Body.String(), `"gpt-real"`) {
			t.Errorf("responses SSE: %d %s", sw.Code, sw.Body)
		}
	})

	t.Run("anthropic passthrough JSON and SSE", func(t *testing.T) {
		handler = status(200, `{"id":"msg_1","type":"message","role":"assistant","model":"gpt-real","content":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
		w := call(messages, "/v1/messages", `{"model":"smart","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"model":"smart"`) || strings.Contains(w.Body.String(), `"gpt-real"`) {
			t.Errorf("messages JSON: %d %s", w.Code, w.Body)
		}
		handler = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"gpt-real\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n"+
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}
		sw := call(messages, "/v1/messages", `{"model":"smart","max_tokens":8,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		if sw.Code != 200 || !strings.Contains(sw.Body.String(), `"model":"smart"`) || strings.Contains(sw.Body.String(), `"gpt-real"`) {
			t.Errorf("messages SSE: %d %s", sw.Code, sw.Body)
		}
	})

	t.Run("translated paths chatVia, responsesViaChat, systemOneViaDecisions", func(t *testing.T) {
		handler = func(w http.ResponseWriter, _ *http.Request) {
			sse(w, `{"type":"response.created","response":{}}`,
				`{"type":"response.output_text.delta","output_index":0,"delta":"hi"}`,
				`{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`)
		}
		wChatVia := call(chat, "/v1/chat/completions", `{"model":"chat-via-res","messages":[{"role":"user","content":"hi"}]}`)
		if wChatVia.Code != 200 || !strings.Contains(wChatVia.Body.String(), `"model":"chat-via-res"`) || strings.Contains(wChatVia.Body.String(), `"resonly/r"`) {
			t.Errorf("chatVia: %d %s", wChatVia.Code, wChatVia.Body)
		}

		handler = func(w http.ResponseWriter, _ *http.Request) {
			sse(w, `{"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`, `[DONE]`)
		}
		wResVia := call(responses, "/v1/responses", `{"model":"res-via-chat","input":"hi"}`)
		var respObj map[string]any
		if err := json.Unmarshal(wResVia.Body.Bytes(), &respObj); err != nil || respObj["model"] != "res-via-chat" {
			t.Errorf("responsesViaChat: %d %s", wResVia.Code, wResVia.Body)
		}

		handler = status(200, `{"model":"gpt-6-luna","answers":[{"type":"predicate","name":"q","probability":0.9}],"usage":{"input_tokens":1,"output_tokens":0}}`)
		wDec := call(systemOne, "/v1/systemone", `{"model":"decide","state":"s","questions":{"q":{"type":"noul"}}}`)
		if wDec.Code != 200 || !strings.Contains(wDec.Body.String(), `"model":"decide"`) || strings.Contains(wDec.Body.String(), `"gpt-6-luna"`) {
			t.Errorf("systemOneViaDecisions: %d %s", wDec.Code, wDec.Body)
		}
	})
}
