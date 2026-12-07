package text

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/Zynoo71/loom/internal/provider"
)

const decisionReply = `{"model":"jev-1.13.0","answers":{"urgent":{"type":"noul","noul":0.93}},"usage":{"input_tokens":1000,"output_tokens":3}}`

func newSystemOne(t *testing.T, reply http.HandlerFunc) (*Passthrough, *rig) {
	t.Helper()
	rig := newRig(t, reply)
	cfg := fmt.Sprintf(`{"providers": [
	  {"id": "ts", "preset": "typesafe", "systemone": %q, "key_env": "UP_KEY", "models": ["jev-latest"]},
	  {"id": "cf", "preset": "cloudflare", "systemone": %q, "key_env": "UP_KEY", "models": ["clef", "@cf/cloudflare/clef-flash"]},
	  {"id": "or", "chat": %q, "systemone": %q, "models": ["gpt", {"id": "jev", "upstream": "typesafe/jev-1.13", "kind": "decision"}]}
	]}`, rig.upstreamServer.URL, rig.upstreamServer.URL+"/client/v4/accounts/acc/ai", rig.upstreamServer.URL+"/v1", rig.upstreamServer.URL)
	cat, err := provider.Parse([]byte(cfg), func(string) (string, bool) { return "k-up", true })
	if err != nil {
		t.Fatal(err)
	}
	rig.catalog = cat
	return &Passthrough{Protocol: provider.SystemOne, Catalog: func() *provider.Catalog { return cat }, Store: rig.db,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), RecordBodies: func() bool { return true }}, rig
}

func callSystemOne(h *Passthrough, body []byte, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/systemone", bytes.NewReader(body))
	for k, vs := range header {
		req.Header[k] = vs
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// TypeSafe's SDKs send bodies of 1 KiB or more in zstd.
func TestSystemOnePassesThroughCompressedRequests(t *testing.T) {
	handler, rig := newSystemOne(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, decisionReply)
	})
	body := `{"model":"ts/jev-latest","state":"` + strings.Repeat("Checkout fails. ", 100) + `","questions":{"urgent":{"type":"noul","instructions":"Is it urgent?"}}}`
	enc, _ := zstd.NewWriter(nil)
	answer := callSystemOne(handler, enc.EncodeAll([]byte(body), nil), http.Header{
		"Content-Encoding": {"zstd"}, "Typesafe-Danger-Zone-Long-Context": {"true"}})
	if answer.Code != 200 || answer.Body.String() != decisionReply {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if rig.lastUpstreamRequest.URL.Path != "/v1/systemone" || rig.lastUpstreamBody["model"] != "jev-latest" || rig.lastUpstreamBody["questions"] == nil ||
		rig.lastUpstreamRequest.Header.Get("Typesafe-Danger-Zone-Long-Context") != "true" || rig.lastUpstreamRequest.Header.Get("Authorization") != "Bearer k-up" {
		t.Errorf("upstream got %s %v %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody["model"], rig.lastUpstreamRequest.Header)
	}
	call := rig.latestCall()
	if call.Model != "ts/jev-latest" || call.CallerProtocol != "systemone" || call.Usage.In != 1000 || call.Usage.Out != 3 ||
		!call.Priced || math.Abs(call.Cost-0.000042) > 1e-12 || call.Currency != "USD" {
		t.Errorf("record: %+v", call)
	}
}

// Cloudflare takes the model in the path, its own models under @cf/cloudflare/, and by its short name alone in the
// body; it wraps answers and errors in its envelope.
func TestSystemOneCloudflare(t *testing.T) {
	handler, rig := newSystemOne(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(req.URL.Path, "/clef-flash") {
			w.WriteHeader(400)
			io.WriteString(w, `{"result":null,"success":false,"errors":[{"code":5006,"message":"Type mismatch of '/questions/a/type'"}],"messages":[]}`)
			return
		}
		io.WriteString(w, `{"result":`+decisionReply+`,"success":true,"errors":[],"messages":[]}`)
	})
	answer := callSystemOne(handler, []byte(`{"model":"cf/clef","state":"s","questions":{}}`), nil)
	if answer.Code != 200 || answer.Body.String() != decisionReply {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if rig.lastUpstreamRequest.URL.Path != "/client/v4/accounts/acc/ai/run/@cf/cloudflare/clef" || rig.lastUpstreamBody["model"] != "clef" {
		t.Errorf("upstream got %s %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody["model"])
	}
	if c := rig.latestCall(); !c.Priced || math.Abs(c.Cost-0.00024) > 1e-12 {
		t.Errorf("record: %+v", c)
	}

	answer = callSystemOne(handler, []byte(`{"model":"cf/@cf/cloudflare/clef-flash","state":"s","questions":{}}`), nil)
	if e := errorOf(t, answer); answer.Code != 400 || e.Message != "cf: Type mismatch of '/questions/a/type'" || e.Code != "5006" {
		t.Errorf("%d %+v", answer.Code, e)
	}
	if rig.lastUpstreamRequest.URL.Path != "/client/v4/accounts/acc/ai/run/@cf/cloudflare/clef-flash" || rig.lastUpstreamBody["model"] != "clef-flash" {
		t.Errorf("upstream got %s %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody["model"])
	}
}

func TestSystemOneServesOnlyDecisionModelsAndReadableBodies(t *testing.T) {
	handler, rig := newSystemOne(t, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("nothing should reach the upstream: %s", req.URL)
	})
	rig.chat.Catalog = handler.Catalog
	for _, tc := range []struct {
		w      *httptest.ResponseRecorder
		status int
		code   string
	}{
		{callSystemOne(handler, []byte(`{"model":"or/gpt","state":"s","questions":{}}`), nil), 400, "wrong_endpoint"},
		{rig.call(`{"model":"or/jev","messages":[]}`), 400, "wrong_endpoint"},
		{callSystemOne(handler, []byte(`{"model":"or/jev"}`), http.Header{"Content-Encoding": {"br"}}), 415, "unsupported_encoding"},
	} {
		if e := errorOf(t, tc.w); tc.w.Code != tc.status || e.Code != tc.code {
			t.Errorf("%d %+v", tc.w.Code, e)
		}
	}
}

// OpenRouter's TypeSafe-format endpoint reports the cost in usage.
func TestSystemOneReportedCostWinsOverListPrices(t *testing.T) {
	handler, rig := newSystemOne(t, func(w http.ResponseWriter, req *http.Request) {
		io.WriteString(w, `{"id":"gen-1","model":"typesafe/jev-1.13","answers":{},"usage":{"input_tokens":700,"output_tokens":0,"cost":0.00003}}`)
	})
	p, _ := rig.catalog.Provider("or")
	p.Vendor = "openrouter"
	answer := callSystemOne(handler, []byte(`{"model":"or/jev","state":"s","questions":{}}`), nil)
	var got map[string]any
	_ = json.Unmarshal(answer.Body.Bytes(), &got)
	if c := rig.latestCall(); answer.Code != 200 || got["id"] != "gen-1" || rig.lastUpstreamBody["model"] != "typesafe/jev-1.13" || c.Cost != 0.00003 || c.Usage.In != 700 {
		t.Errorf("%d %s %+v", answer.Code, answer.Body, c)
	}
}
