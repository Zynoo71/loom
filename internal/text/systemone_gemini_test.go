package text

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
)

const geminiReply = `{"answers":{"billing":{"confidence":0.98,"noul":0.98,"type":"noul"}},"usage":{"total_tokens":1000,"total_input_tokens":1000,"input_tokens_by_modality":[{"modality":"text","tokens":1000}],"total_output_tokens":0}}`

func newSystemOneGemini(t *testing.T, reply http.HandlerFunc) (*Passthrough, *rig) {
	t.Helper()
	rig := newRig(t, reply)
	cfg := fmt.Sprintf(`{"providers": [
	  {"id": "g", "preset": "gemini", "chat": %q, "systemone": %q, "key_env": "UP_KEY", "models": ["gemini-flash-latest", "gemini-decision-1"]},
	  {"id": "ts", "preset": "typesafe", "systemone": %q, "key_env": "UP_KEY", "models": ["jev-latest"]}
	], "aliases": {"decide": {"models": ["g/gemini-decision-1", "ts/jev-latest"]}}}`, rig.upstreamServer.URL+"/v1beta/openai", rig.upstreamServer.URL, rig.upstreamServer.URL)
	cat, err := provider.Parse([]byte(cfg), func(string) (string, bool) { return "k-up", true })
	if err != nil {
		t.Fatal(err)
	}
	rig.catalog = cat
	return &Passthrough{Protocol: provider.SystemOne, Catalog: func() *provider.Catalog { return cat }, Store: rig.db,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), RecordBodies: func() bool { return true }}, rig
}

// Gemini's decision model is one by its name alone, and its Decisions API takes the key in x-goog-api-key.
func TestSystemOneIsTranslatedToGeminiAndBack(t *testing.T) {
	handler, rig := newSystemOneGemini(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, geminiReply)
	})
	answer := callSystemOne(handler, []byte(`{"model":"g/gemini-decision-1","state":{"msg":"charged twice"},"seed":1,"questions":{
	  "billing":{"type":"noul","instructions":"About billing?","criteria":{"true":"money","false":null}},
	  "mood":{"type":"choice","instructions":"Mood?","criteria":{"calm":null,"angry":"upset"}},
	  "urgency":{"type":"score","instructions":"Urgent?","criteria":["low",{"level":"high"}]}}}`), http.Header{"Typesafe-Danger-Zone-Images": {"true"}})
	want := `{"model":"gemini-decision-1","answers":{"billing":{"confidence":0.98,"noul":0.98,"type":"noul"}},"usage":{"input_tokens":1000,"output_tokens":0}}`
	if answer.Code != 200 || answer.Body.String() != want {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if rig.lastUpstreamRequest.URL.Path != "/v1beta/decisions" || rig.lastUpstreamRequest.Header.Get("X-Goog-Api-Key") != "k-up" || rig.lastUpstreamRequest.Header.Get("Authorization") != "" {
		t.Errorf("upstream got %s %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamRequest.Header)
	}
	sent := `{"input":"{\"msg\":\"charged twice\"}","model":"gemini-decision-1","questions":{` +
		`"billing":{"type":"noul","instructions":"About billing?","criteria":{"true_description":"money"}},` +
		`"mood":{"type":"choice","instructions":"Mood?","criteria":{"calm":"","angry":"upset"}},` +
		`"urgency":{"type":"score","instructions":"Urgent?","criteria":["low","{\"level\":\"high\"}"]}}}`
	if raw := rig.lastUpstreamBody["_raw"]; raw != sent {
		t.Errorf("sent %s\nwant %s", raw, sent)
	}
	call := rig.latestCall()
	if call.Model != "g/gemini-decision-1" || call.CallerProtocol != "systemone" || call.UpstreamProtocol != "systemone" || call.Usage.In != 1000 || call.Usage.Out != 0 ||
		!call.Priced || math.Abs(call.Cost-0.0001) > 1e-12 || call.Currency != "USD" {
		t.Errorf("record: %+v", call)
	}

	// Its chat models are not decision models.
	if w := callSystemOne(handler, []byte(`{"model":"g/gemini-flash-latest","state":"s","questions":{}}`), nil); errorOf(t, w).Code != "wrong_endpoint" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestSystemOneGeminiSendsImagesAtTheirPlaceholders(t *testing.T) {
	handler, rig := newSystemOneGemini(t, func(w http.ResponseWriter, req *http.Request) { io.WriteString(w, geminiReply) })
	assets := `"assets":{"[a]":{"type":"image","format":"jpg","data_base64":"QQ=="},"[ab]":{"type":"image","format":"png","data_base64":"Qg=="}}`
	q := `,"questions":{"q":{"type":"noul","instructions":"Damaged?"}}}`
	a, ab := `{"data":"QQ==","mime_type":"image/jpeg","type":"image"}`, `{"data":"Qg==","mime_type":"image/png","type":"image"}`
	for body, want := range map[string]string{
		`{"model":"decide","state":"Before [ab] after [a]",` + assets + q: `[{"text":"Before ","type":"text"},` + ab + `,{"text":" after ","type":"text"},` + a + `]`,
		`{"model":"decide","state":{"photo":"[a]"},` + assets + q:         `[{"text":"{\"photo\":\"[a]\"}","type":"text"},{"text":"[a] is this image:","type":"text"},` + a + `]`,
	} {
		w := callSystemOne(handler, []byte(body), nil)
		var sent struct{ Input json.RawMessage }
		_ = json.Unmarshal([]byte(rig.lastUpstreamBody["_raw"].(string)), &sent)
		if w.Code != 200 || string(sent.Input) != want {
			t.Errorf("%d %s\nsent %s\nwant %s", w.Code, w.Body, sent.Input, want)
		}
	}
}

func TestSystemOneGeminiRefusesOrLeavesToNextModelWhatItCannotSay(t *testing.T) {
	var paths []string
	handler, rig := newSystemOneGemini(t, func(w http.ResponseWriter, req *http.Request) {
		paths = append(paths, req.URL.Path)
		io.WriteString(w, decisionReply)
	})
	for body, param := range map[string]string{
		`{"model":"g/gemini-decision-1","questions":{"q":{"type":"noul"}}}`:                                                                                                         "state",
		`{"model":"g/gemini-decision-1","state":"s","questions":{}}`:                                                                                                                "questions",
		`{"model":"g/gemini-decision-1","state":"s","questions":{"cat":{"type":"box","instructions":"The cat"}}}`:                                                                   "questions.cat.type",
		`{"model":"g/gemini-decision-1","state":"s","questions":{"rate":{"type":"score","criteria":["only one"]}}}`:                                                                 "questions.rate.criteria",
		`{"model":"g/gemini-decision-1","state":"<i>","assets":{"<i>":{"type":"image","part":"p1"}},"questions":{"q":{"type":"noul"}}}`:                                             "assets.<i>",
		`{"model":"g/gemini-decision-1","state":"s","assets":{"<i>":{"type":"image","format":"png","data_base64":"AA=="}},"questions":{"q":{"type":"noul","instructions":"<i>?"}}}`: "questions.q",
	} {
		w := callSystemOne(handler, []byte(body), nil)
		if e := errorOf(t, w); w.Code != 400 || e.Code != "untranslatable" || e.Param == nil || *e.Param != param {
			t.Errorf("%s: %d %+v", body, w.Code, e)
		}
	}
	if len(paths) != 0 {
		t.Fatalf("sent upstream: %v", paths)
	}
	answer := callSystemOne(handler, []byte(`{"model":"decide","state":"s","questions":{"cat":{"type":"box","instructions":"The cat"}}}`), nil)
	if answer.Code != 200 || answer.Body.String() != strings.Replace(decisionReply, `"jev-1.13.0"`, `"decide"`, 1) || strings.Join(paths, " ") != "/v1/systemone" || rig.lastUpstreamBody["state"] != "s" {
		t.Errorf("%d %s %v %v", answer.Code, answer.Body, paths, rig.lastUpstreamBody)
	}
}
