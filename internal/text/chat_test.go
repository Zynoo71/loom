package text

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

type rig struct {
	t                   *testing.T
	upstreamServer      *httptest.Server
	chat                *Passthrough
	responses           *Passthrough
	messages            *Passthrough
	db                  *store.Store
	catalog             *provider.Catalog
	lastUpstreamRequest *http.Request
	lastUpstreamBody    map[string]any // "_raw" holds the raw text
	reply               http.HandlerFunc
}

func newRig(t *testing.T, reply http.HandlerFunc) *rig {
	t.Helper()
	r := &rig{t: t, reply: reply}
	r.upstreamServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.lastUpstreamRequest = req
		r.lastUpstreamBody = nil
		_ = json.Unmarshal(b, &r.lastUpstreamBody)
		r.lastUpstreamBody["_raw"] = string(b)
		r.reply(w, req)
	}))
	t.Cleanup(r.upstreamServer.Close)

	providersJSON := fmt.Sprintf(`{
	  "providers": [
	    {"id": "up", "chat": %q, "responses": %q, "anthropic": %q, "key_env": "UP_KEY", "rejects": ["seed_ignored", "text.format"],
	     "models": [{"id": "fast", "upstream": "gpt-real"}, {"id": "vid", "kind": "video"}], "ark": %q},
	    {"id": "claude", "preset": "anthropic", "chat": %q, "anthropic": %q, "key_env": "UP_KEY", "models": ["sonnet"]},
	    {"id": "chatonly", "chat": %q, "models": ["plain"]},
	    {"id": "resonly", "responses": %q, "models": ["r"]},
	    {"id": "az", "preset": "azure", "chat": %q, "responses": %q, "key_env": "UP_KEY", "models": ["gpt-5.6-terra"]}
	  ],
	  "prices": {"up/fast": {"unit": "mtok", "in": 2, "out": 8, "cache_read": 0.5, "currency": "CNY"}}
	}`, r.upstreamServer.URL+"/v1", r.upstreamServer.URL+"/v1", r.upstreamServer.URL+"/anthropic", r.upstreamServer.URL, r.upstreamServer.URL+"/v1", r.upstreamServer.URL+"/anthropic", r.upstreamServer.URL+"/v1", r.upstreamServer.URL+"/v1", r.upstreamServer.URL+"/v1", r.upstreamServer.URL+"/v1")
	catalog, err := provider.Parse([]byte(providersJSON), func(k string) (string, bool) {
		if k == "UP_KEY" {
			return "k-up", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	r.catalog = catalog
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r.db, err = store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.db.Close() })
	r.chat = &Passthrough{Protocol: provider.Chat, Catalog: func() *provider.Catalog { return r.catalog }, Store: r.db, Log: log, RecordBodies: func() bool { return true }}
	r.responses = &Passthrough{Protocol: provider.Responses, Catalog: r.chat.Catalog, Store: r.db, Log: log, RecordBodies: func() bool { return true }}
	r.messages = &Passthrough{Protocol: provider.Anthropic, Catalog: r.chat.Catalog, Store: r.db, Log: log, RecordBodies: func() bool { return true }}
	return r
}

func (r *rig) call(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("User-Agent", "pi (darwin 27.0.0; arm64)")
	w := httptest.NewRecorder()
	r.chat.ServeHTTP(w, req)
	return w
}

func (r *rig) latestCall() store.Call {
	r.t.Helper()
	r.db.Flush()
	calls, err := r.db.Recent(context.Background(), 1)
	if err != nil || len(calls) != 1 {
		r.t.Fatalf("no call record: %v", err)
	}
	return calls[0]
}

func errorOf(t *testing.T, w *httptest.ResponseRecorder) oai.ErrorBody {
	t.Helper()
	var e map[string]oai.ErrorBody
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("not an OpenAI error: %s", w.Body)
	}
	return e["error"]
}

const nonStreamReply = `{"id":"c1","object":"chat.completion","model":"gpt-real","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":30},"completion_tokens_details":{"reasoning_tokens":5}}}`

// Reasoning left out of chat's completion tokens is in the total: Gemini tells it there alone, Grok in
// reasoning_tokens too (their replies on 2026-10-12); where the completion counts it, the total adds nothing.
func TestUsageCountsReasoningHiddenInTheTotal(t *testing.T) {
	for _, c := range []struct {
		usage          string
		out, reasoning int64
	}{
		{`{"prompt_tokens":13,"completion_tokens":1,"total_tokens":327}`, 314, 313},                                                        // Gemini
		{`{"prompt_tokens":14,"completion_tokens":10,"total_tokens":367,"completion_tokens_details":{"reasoning_tokens":343}}`, 353, 343},  // Grok
		{`{"prompt_tokens":23,"completion_tokens":216,"total_tokens":239,"completion_tokens_details":{"reasoning_tokens":196}}`, 216, 196}, // GLM
		{`{"input_tokens":16,"output_tokens":29,"total_tokens":45,"output_tokens_details":{"reasoning_tokens":21}}`, 29, 21},               // Responses
	} {
		if u, ok := parseUsage(json.RawMessage(c.usage)); !ok || u.Out != c.out || u.Reasoning != c.reasoning {
			t.Errorf("%s: out %d reasoning %d", c.usage, u.Out, u.Reasoning)
		}
	}
}

func TestNonStreamPassthrough(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "req-1")
		w.Header().Set("Set-Cookie", "tracking=1")
		io.WriteString(w, nonStreamReply)
	})
	answer := rig.call(`{"model":"up/fast","messages":[{"role":"developer","content":"rules"},{"role":"user","content":"hi"}],"seed":12345678901234567890,"temperature":0.7}`)

	if answer.Code != 200 || answer.Body.String() != nonStreamReply {
		t.Fatalf("the response should reach the caller unchanged: %d %s", answer.Code, answer.Body)
	}
	if answer.Header().Get("X-Request-Id") != "req-1" || answer.Header().Get("Set-Cookie") != "" {
		t.Errorf("only request-id headers should be forwarded: %v", answer.Header())
	}
	if rig.lastUpstreamRequest.URL.Path != "/v1/chat/completions" || rig.lastUpstreamRequest.Header.Get("Authorization") != "Bearer k-up" ||
		!strings.HasPrefix(rig.lastUpstreamRequest.Header.Get("User-Agent"), "loom/") {
		t.Errorf("wrong upstream request: %s %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamRequest.Header)
	}
	if rig.lastUpstreamBody["model"] != "gpt-real" {
		t.Errorf("model should become the upstream name: %v", rig.lastUpstreamBody["model"])
	}
	raw := rig.lastUpstreamBody["_raw"].(string)
	if !strings.Contains(raw, `"seed":12345678901234567890`) || !strings.Contains(raw, `"temperature":0.7`) {
		t.Errorf("numbers should pass through unchanged: %s", raw)
	}
	if !strings.Contains(raw, `"role":"system","content":"rules"`) && !strings.Contains(raw, `"content":"rules","role":"system"`) {
		t.Errorf("developer should become system: %s", raw)
	}
	if _, ok := rig.lastUpstreamBody["stream_options"]; ok {
		t.Error("non-streaming requests should not get stream_options")
	}

	call := rig.latestCall()
	if call.Status != 200 || call.Model != "up/fast" || call.UpstreamModel != "gpt-real" || call.Provider != "up" || call.KeyEnv != "UP_KEY" ||
		call.UserAgent != "pi (darwin 27.0.0; arm64)" {
		t.Errorf("record: %+v", call)
	}
	if call.Usage != (store.Usage{In: 70, Out: 20, CacheRead: 30, Reasoning: 5}) {
		t.Errorf("usage should exclude cache hits from input: %+v", call.Usage)
	}
	// 70×2 + 20×8 + 30×0.5 = 315 per million
	if !call.Priced || call.Currency != "CNY" || call.Cost < 0.000314 || call.Cost > 0.000316 {
		t.Errorf("cost: %v %s %v", call.Cost, call.Currency, call.Priced)
	}
	if !strings.Contains(string(call.RequestBody), "developer") || string(call.ResponseBody) != nonStreamReply {
		t.Errorf("the request body should be the caller's original, the response what was forwarded: %s | %s", call.RequestBody, call.ResponseBody)
	}
}

func sse(w http.ResponseWriter, lines ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, l := range lines {
		fmt.Fprintf(w, "data: %s\n\n", l)
		w.(http.Flusher).Flush()
	}
}

var streamChunks = []string{
	`{"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","content":"o"}}]}`,
	`{"id":"c1","choices":[{"index":0,"delta":{"content":"k"},"finish_reason":"stop"}]}`,
	`{"id":"c1","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":24}}`,
	`[DONE]`,
}

func TestStreamStripsInjectedUsage(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) { sse(w, streamChunks...) })
	answer := rig.call(`{"model":"up/fast","stream":true,"messages":[{"role":"user","content":"hi"}]}`)

	opts, _ := rig.lastUpstreamBody["stream_options"].(map[string]any)
	if opts["include_usage"] != true {
		t.Fatalf("Loom should ask for usage on the caller's behalf: %v", rig.lastUpstreamBody["stream_options"])
	}
	out := answer.Body.String()
	if strings.Contains(out, `"choices":[]`) || strings.Contains(out, "usage") {
		t.Errorf("the usage chunk Loom asked for should not reach the caller:\n%s", out)
	}
	if strings.Count(out, "data: ") != 3 || !strings.HasSuffix(out, "data: [DONE]\n\n") || strings.Contains(out, "\n\n\n") {
		t.Errorf("everything else should pass through unchanged, without extra blank lines:\n%q", out)
	}
	if answer.Header().Get("Content-Type") != "text/event-stream" || answer.Header().Get("Cache-Control") != "no-cache" || answer.Header().Get("X-Accel-Buffering") != "no" {
		t.Errorf("SSE headers: %v", answer.Header())
	}
	if c := rig.latestCall(); c.Usage.In != 9 || c.Usage.Out != 24 || !c.Stream {
		t.Errorf("usage should be read from the stream: %+v", c)
	}
}

func TestStreamUsageInLastContentChunk(t *testing.T) {
	// How DeepSeek and OpenRouter do it: usage rides on the last content chunk instead of its own chunk.
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`, `[DONE]`)
	})
	answer := rig.call(`{"model":"up/fast","stream":true,"messages":[]}`)
	if !strings.Contains(answer.Body.String(), `"usage"`) {
		t.Errorf("a chunk with content must be forwarded even if it carries usage:\n%s", answer.Body)
	}
	if c := rig.latestCall(); c.Usage.In != 3 {
		t.Errorf("usage: %+v", c.Usage)
	}
}

func TestStreamEndsAtDone(t *testing.T) {
	// The upstream keeps the connection open after [DONE]. Loom must finish right away, and a caller
	// hanging up after [DONE] is not a disconnect.
	release := make(chan struct{})
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, streamChunks[0], `[DONE]`)
		select { // bounded, so a regression fails the test instead of hanging it
		case <-release:
		case <-time.After(3 * time.Second):
		}
	})
	defer close(release)
	start := time.Now()
	answer := rig.call(`{"model":"up/fast","stream":true,"messages":[]}`)
	if time.Since(start) > time.Second {
		t.Fatal("Loom waited for the upstream to close after [DONE]")
	}
	if !strings.HasSuffix(answer.Body.String(), "data: [DONE]\n\n") {
		t.Errorf("the [DONE] event should be complete:\n%q", answer.Body)
	}
	if c := rig.latestCall(); c.Status != 200 || c.Error != "" {
		t.Errorf("a completed stream should be recorded as 200: %d %q", c.Status, c.Error)
	}
}

type callerLeavingAtFinishReason struct {
	*httptest.ResponseRecorder
	leave   context.CancelFunc
	hasLeft chan struct{}
}

func (w *callerLeavingAtFinishReason) Write(chunk []byte) (int, error) {
	select {
	case <-w.hasLeft:
		return 0, errors.New("broken pipe")
	default:
	}
	if bytes.Contains(chunk, []byte(`"finish_reason":"stop"`)) {
		defer close(w.hasLeft)
		defer w.leave()
	}
	return w.ResponseRecorder.Write(chunk)
}

// Callers hang up at finish_reason, before the usage chunk and [DONE]: the reply was whole, and its usage is still read.
func TestCallerLeavingAtFinishReasonIsNotADisconnect(t *testing.T) {
	hasLeft := make(chan struct{})
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, streamChunks[:2]...)
		select {
		case <-hasLeft:
		case <-time.After(3 * time.Second):
		}
		sse(w, streamChunks[2:]...)
	})
	callerContext, leave := context.WithCancel(t.Context())
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"up/fast","stream":true,"messages":[]}`)).WithContext(callerContext)
	rig.chat.ServeHTTP(&callerLeavingAtFinishReason{ResponseRecorder: httptest.NewRecorder(), leave: leave, hasLeft: hasLeft}, req)
	if c := rig.latestCall(); c.Status != 200 || c.Error != "" || c.Usage.Out != 24 {
		t.Errorf("%d %q, usage %+v", c.Status, c.Error, c.Usage)
	}
}

func TestStreamBroken(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, streamChunks[0])
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	})
	answer := rig.call(`{"model":"up/fast","stream":true,"messages":[]}`)
	out := answer.Body.String()
	if !strings.Contains(out, `"code":"stream_broken"`) || !strings.Contains(out, "up: upstream stream broke") || strings.Contains(out, "[DONE]") {
		t.Errorf("an upstream break mid-stream should end the stream with an error:\n%s", out)
	}
	if c := rig.latestCall(); c.Error == "" {
		t.Error("the error should be recorded")
	}
}

func TestUpstreamError(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.Header().Set("X-Ratelimit-Remaining-Requests", "0")
		w.Header().Set("Set-Cookie", "x=1")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"slow down","type":"rate_limit_exceeded","code":"rl"}}`)
	})
	answer := rig.call(`{"model":"fast","messages":[]}`)
	e := errorOf(t, answer)
	if answer.Code != 429 || e.Message != "up: slow down" || e.Type != "rate_limit_exceeded" || e.Code != "rl" {
		t.Errorf("upstream errors should become \"provider: message\": %d %+v", answer.Code, e)
	}
	if answer.Header().Get("Retry-After") != "7" || answer.Header().Get("X-Ratelimit-Remaining-Requests") != "0" || answer.Header().Get("Set-Cookie") != "" {
		t.Errorf("only rate-limit headers should be kept: %v", answer.Header())
	}
	if c := rig.latestCall(); c.Status != 429 || c.Error != "up: slow down" {
		t.Errorf("record: %+v", c)
	}
}

// A wrong base URL often lands on the site's web pages, which answer 200.
func TestWebPageIsAnError(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><title>Relay</title>")
	})
	for _, w := range []*httptest.ResponseRecorder{
		rig.call(`{"model":"fast","messages":[]}`),
		rig.callResponses(`{"model":"chatonly/plain","input":"hi"}`), // translated to chat
	} {
		e := errorOf(t, w)
		if w.Code != 502 || e.Code != "not_an_api" || !strings.Contains(e.Message, "/v1/chat/completions returned a web page") {
			t.Errorf("%d %+v", w.Code, e)
		}
		if c := rig.latestCall(); c.Status != 502 {
			t.Errorf("recorded as %d", c.Status)
		}
	}
}

func TestRequestErrors(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		t.Error("these requests should not reach the upstream")
	})
	cases := []struct {
		body        string
		status      int
		code, param string
		want        string
	}{
		{`{"messages":[]}`, 400, "missing_model", "model", "model is missing"},
		{`{"model":"nope"}`, 404, "model_not_found", "model", "up/fast"},
		{`{"model":"up/vid"}`, 400, "wrong_endpoint", "model", "video"},
		{`{"model":"up/fast","seed_ignored":1}`, 400, "unsupported_field", "seed_ignored", "silently ignores"},
	}
	for _, tc := range cases {
		w := rig.call(tc.body)
		e := errorOf(t, w)
		param := ""
		if e.Param != nil {
			param = *e.Param
		}
		if w.Code != tc.status || e.Code != tc.code || param != tc.param || !strings.Contains(e.Message, tc.want) {
			t.Errorf("%s → %d %+v (param=%q)", tc.body, w.Code, e, param)
		}
		if c := rig.latestCall(); c.Status != tc.status {
			t.Errorf("%s: failed requests should be recorded too, with status %d", tc.body, c.Status)
		}
	}
}

// OpenRouter reports usage.cost in USD, xAI usage.cost_in_usd_ticks in ten-billionths of a dollar.
func TestReportedCostWinsOverConfiguredPrices(t *testing.T) {
	usage := `"cost":0.0012`
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		io.WriteString(w, `{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,`+usage+`}}`)
	})
	p, _ := rig.catalog.Provider("up")
	for _, tc := range []struct {
		vendor, usage string
		cost          float64
	}{{"openrouter", `"cost":0.0012`, 0.0012}, {"xai", `"cost_in_usd_ticks":11500000`, 0.00115}} {
		p.Vendor, usage = tc.vendor, tc.usage
		rig.call(`{"model":"up/fast","messages":[]}`)
		if c := rig.latestCall(); c.Cost != tc.cost || c.Currency != "USD" || !c.Priced {
			t.Errorf("%s: the upstream's reported cost should win over configured prices: %v %s", tc.usage, c.Cost, c.Currency)
		}
	}
}

func TestBlamedKeyRestsAndTheNextKeyAnswers(t *testing.T) {
	var auths []string
	refuseAll := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		a := req.Header.Get("Authorization")
		auths = append(auths, a)
		w.Header().Set("Content-Type", "application/json")
		if a != "Bearer k2" || refuseAll {
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"message":"slow down"}}`)
			return
		}
		io.WriteString(w, nonStreamReply)
	}))
	defer up.Close()
	cat, err := provider.Parse([]byte(`{"providers": [{"id": "failover", "chat": "`+up.URL+`", "key_env": ["K1", "K2"], "models": ["m"]}]}`),
		func(k string) (string, bool) { return map[string]string{"K1": "k1", "K2": "k2"}[k], true })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, _ := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	defer db.Close()
	h := &Passthrough{Protocol: provider.Chat, Catalog: func() *provider.Catalog { return cat }, Store: db, Log: log}
	call := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"failover/m","messages":[]}`)))
		db.Flush()
		return w
	}
	last := func() store.Call { calls, _ := db.Recent(context.Background(), 1); return calls[0] }

	if w := call(); w.Code != 200 || strings.Join(auths, ",") != "Bearer k1,Bearer k2" {
		t.Fatalf("the second key should answer: %d %v", w.Code, auths)
	}
	if c := last(); c.KeyEnv != "K2" || c.Notice != "key K1 answered 429; used K2" {
		t.Errorf("the record names the key used and the switch: %+v", c)
	}
	auths = nil
	if w := call(); w.Code != 200 || strings.Join(auths, ",") != "Bearer k2" {
		t.Errorf("K1 rests, so the next request goes to K2 at once: %d %v", w.Code, auths)
	}
	auths, refuseAll = nil, true
	if w := call(); w.Code != 429 || errorOf(t, w).Message != "failover: slow down" || strings.Join(auths, ",") != "Bearer k2,Bearer k1" {
		t.Errorf("every key refused: each tried once, the last refusal answers: %d %v", w.Code, auths)
	}
}

func compact(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad JSON in the test: %v", err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
