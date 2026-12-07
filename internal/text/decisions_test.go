package text

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
)

// What OpenAI's decisions answered (2026-10-29), cut to one question.
const openAIDecision = `{"model":"gpt-6-luna","answers":[{"type":"predicate","name":"refund","probability":1.0}],"usage":{"input_tokens":408,"input_tokens_details":{"cached_tokens":100,"cache_write_tokens":0},"output_tokens":0,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":408}}`

func newDecisions(t *testing.T, reply http.HandlerFunc) (*Passthrough, *rig) {
	t.Helper()
	rig := newRig(t, reply)
	cfg := fmt.Sprintf(`{"providers": [
	  {"id": "oa", "chat": %q, "decisions": %q, "key_env": "UP_KEY", "models": ["gpt-6-luna", {"id": "luna", "upstream": "gpt-6-luna", "kind": "decision"}]},
	  {"id": "oi", "images": %q, "key_env": "UP_KEY", "models": [{"id": "img", "kind": "image"}]},
	  {"id": "ts", "preset": "typesafe", "systemone": %q, "key_env": "UP_KEY", "models": ["jev-latest"]}
	]}`, rig.upstreamServer.URL+"/v1", rig.upstreamServer.URL+"/v1", rig.upstreamServer.URL+"/v1", rig.upstreamServer.URL)
	cat, err := provider.Parse([]byte(cfg), func(string) (string, bool) { return "k-up", true })
	if err != nil {
		t.Fatal(err)
	}
	rig.catalog = cat
	return &Passthrough{Protocol: provider.Decisions, Catalog: func() *provider.Catalog { return cat }, Store: rig.db,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), RecordBodies: func() bool { return true }}, rig
}

func callDecisions(h *Passthrough, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/decisions", strings.NewReader(body)))
	return w
}

func TestDecisionsPassesThroughAndReadsUsageAsResponses(t *testing.T) {
	handler, rig := newDecisions(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, openAIDecision)
	})
	answer := callDecisions(handler, `{"model":"oa/luna","input":"Charged twice.","questions":[{"type":"predicate","name":"refund","instructions":"Refund asked?"}]}`)
	if answer.Code != 200 || answer.Body.String() != openAIDecision {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if rig.lastUpstreamRequest.URL.Path != "/v1/decisions" || rig.lastUpstreamBody["model"] != "gpt-6-luna" || rig.lastUpstreamBody["questions"] == nil ||
		rig.lastUpstreamRequest.Header.Get("Authorization") != "Bearer k-up" {
		t.Errorf("upstream got %s %v %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody["model"], rig.lastUpstreamRequest.Header)
	}
	if c := rig.latestCall(); c.Model != "oa/luna" || c.CallerProtocol != "decisions" || c.Usage.In != 308 || c.Usage.CacheRead != 100 || c.Usage.Out != 0 {
		t.Errorf("record: %+v", c)
	}

	// A text model of OpenAI's decides under the name it chats under.
	if w := callDecisions(handler, `{"model":"oa/gpt-6-luna","input":"s","questions":[]}`); w.Code != 200 || rig.lastUpstreamBody["model"] != "gpt-6-luna" {
		t.Errorf("text model: %d %s", w.Code, w.Body)
	}
}

func TestDecisionsServesOnlyDecisionAndTextModelsOfProvidersSpeakingIt(t *testing.T) {
	handler, rig := newDecisions(t, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("nothing should reach the upstream: %s", req.URL)
	})
	rig.chat.Catalog = handler.Catalog
	for _, tc := range []struct {
		w    *httptest.ResponseRecorder
		code string
	}{
		{callDecisions(handler, `{"model":"oi/img","input":"s","questions":[]}`), "wrong_endpoint"},
		{callDecisions(handler, `{"model":"ts/jev-latest","input":"s","questions":[]}`), "protocol_unsupported"},
		{rig.call(`{"model":"oa/luna","messages":[]}`), "wrong_endpoint"},
	} {
		if e := errorOf(t, tc.w); tc.w.Code != 400 || e.Code != tc.code {
			t.Errorf("%d %+v", tc.w.Code, e)
		}
	}
}
