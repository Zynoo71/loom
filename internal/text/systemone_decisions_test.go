package text

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
)

func newSystemOneDecisions(t *testing.T, reply http.HandlerFunc) (*Passthrough, *rig) {
	t.Helper()
	rig := newRig(t, reply)
	cfg := fmt.Sprintf(`{"providers": [
	  {"id": "oa", "decisions": %q, "key_env": "UP_KEY", "models": [{"id": "luna", "upstream": "gpt-6-luna", "kind": "decision"}]},
	  {"id": "ts", "preset": "typesafe", "systemone": %q, "key_env": "UP_KEY", "models": ["jev-latest"]}
	], "aliases": {"jev": {"models": ["oa/luna", "ts/jev-latest"]}}}`, rig.upstreamServer.URL+"/v1", rig.upstreamServer.URL)
	cat, err := provider.Parse([]byte(cfg), func(string) (string, bool) { return "k-up", true })
	if err != nil {
		t.Fatal(err)
	}
	rig.catalog = cat
	return &Passthrough{Protocol: provider.SystemOne, Catalog: func() *provider.Catalog { return cat }, Store: rig.db,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), RecordBodies: func() bool { return true }}, rig
}

func TestSystemOneViaDecisionsTranslatesQuestionsAndAnswers(t *testing.T) {
	handler, rig := newSystemOneDecisions(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"gpt-6-luna","answers":[
		  {"type":"predicate","name":"billing","probability":0.9},
		  {"type":"choice","name":"mood","choice":"angry","probabilities":[{"value":"calm","probability":0.3},{"value":"angry","probability":0.7}],"confidence":0.4},
		  {"type":"score","name":"urgency","score":0.8,"probabilities":[{"value":0,"label":"low","probability":0.2},{"value":1,"label":"high","probability":0.8}],"confidence":0.6}],
		  "usage":{"input_tokens":400,"input_tokens_details":{"cached_tokens":100,"cache_write_tokens":0},"output_tokens":0}}`)
	})
	answer := callSystemOne(handler, []byte(`{"model":"oa/luna","state":{"msg":"charged twice"},"questions":{
	  "billing":{"type":"noul","instructions":"About billing?","criteria":{"true":"money","false":null}},
	  "mood":{"type":"choice","instructions":"Mood?","criteria":{"calm":null,"angry":"upset"}},
	  "urgency":{"type":"score","instructions":"Urgent?","criteria":["low",{"level":"high"}]}}}`), nil)
	if answer.Code != 200 {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	want := `{"answers":{"billing":{"noul":0.9,"type":"noul"},` +
		`"mood":{"choice":"angry","confidence":0.4,"probabilities":{"angry":0.7,"calm":0.3},"type":"choice"},` +
		`"urgency":{"confidence":0.6,"legend":{"0":"low","1":"{\"level\":\"high\"}"},"probabilities":{"0":0.2,"1":0.8},"score":0.8,"type":"score"}},` +
		`"model":"gpt-6-luna","usage":{"input_tokens":400,"output_tokens":0}}`
	if got := answer.Body.String(); got != want {
		t.Errorf("answer\n%s\nwant\n%s", got, want)
	}
	sent, _ := json.Marshal(map[string]any{"input": rig.lastUpstreamBody["input"], "questions": rig.lastUpstreamBody["questions"]})
	wantSent := `{"input":[{"content":[{"data":{"msg":"charged twice"},"type":"input_json"}],"role":"user"}],"questions":[` +
		`{"instructions":"About billing?\n\nTrue means: money","name":"billing","type":"predicate"},` +
		`{"choices":[{"value":"calm"},{"description":"upset","value":"angry"}],"instructions":"Mood?","name":"mood","type":"choice"},` +
		`{"instructions":"Urgent?","levels":[{"label":"low"},{"label":"{\"level\":\"high\"}"}],"name":"urgency","type":"score"}]}`
	if rig.lastUpstreamRequest.URL.Path != "/v1/decisions" || rig.lastUpstreamBody["model"] != "gpt-6-luna" || string(sent) != wantSent {
		t.Errorf("upstream got %s %v\n%s", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody["model"], sent)
	}
	if c := rig.latestCall(); c.Model != "oa/luna" || c.CallerProtocol != "systemone" || c.UpstreamProtocol != "decisions" || c.Usage.In != 300 || c.Usage.CacheRead != 100 {
		t.Errorf("record: %+v", c)
	}
}

func TestSystemOneViaDecisionsRefusesWhatHasNoCounterpart(t *testing.T) {
	h, _ := newSystemOneDecisions(t, func(w http.ResponseWriter, req *http.Request) { t.Error("sent upstream") })
	for body, param := range map[string]string{
		`{"model":"oa/luna","state":"s","questions":{"where":{"type":"box","instructions":"The cat"}}}`:                                                                                  "questions.where.type",
		`{"model":"oa/luna","state":"<img>","assets":{"<img>":{"type":"image","part":"p1"}},"questions":{"q":{"type":"noul"}}}`:                                                          "assets.<img>",
		`{"model":"oa/luna","state":"s","assets":{"<a>":{"type":"image","format":"png","data_base64":"AA=="}},"questions":{"q":{"type":"choice","criteria":{"x":"like <a>","y":null}}}}`: "questions.q.criteria",
		`{"model":"oa/luna","state":"s","questions":{"rate":{"type":"score","instructions":"Rate","criteria":["only one"]}}}`:                                                            "questions.rate.criteria",
	} {
		w := callSystemOne(h, []byte(body), nil)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"param":"`+param+`"`) {
			t.Errorf("%s: %d %s", param, w.Code, w.Body)
		}
	}
}

func TestSystemOneViaDecisionsSendsImagesAtTheirPlaceholders(t *testing.T) {
	assets := `"assets":{"<a>":{"type":"image","format":"jpg","data_base64":"QQ=="},"<b>":{"type":"image","format":"png","data_base64":"Qg=="}}`
	got := func(body string) string {
		var req map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatal(err)
		}
		out, _, err := systemOneToDecisions(req, "m")
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(map[string]any{"input": out["input"], "q": out["questions"].([]any)[0].(map[string]any)["instructions"]})
		return strings.TrimSpace(b.String())
	}
	a, b := `{"image_url":"data:image/jpeg;base64,QQ==","type":"input_image"}`, `{"image_url":"data:image/png;base64,Qg==","type":"input_image"}`
	if s := got(`{"state":"Before <a> after <b>",` + assets + `,"questions":{"q":{"type":"noul","instructions":"Same as <b>?"}}}`); s !=
		`{"input":[{"content":[{"text":"Before ","type":"input_text"},`+a+`,{"text":" after ","type":"input_text"},`+b+`],"role":"user"}],`+
			`"q":[{"text":"Same as ","type":"input_text"},`+b+`,{"text":"?","type":"input_text"}]}` {
		t.Errorf("string state: %s", s)
	}
	if s := got(`{"state":{"photo":"<a>"},` + assets + `,"questions":{"q":{"type":"noul","instructions":"Damaged?"}}}`); s !=
		`{"input":[{"content":[{"data":{"photo":"<a>"},"type":"input_json"},{"text":"<a> is this image:","type":"input_text"},`+a+`],"role":"user"}],"q":"Damaged?"}` {
		t.Errorf("object state: %s", s)
	}
}

func TestSystemOneViaDecisionsLeavesUntranslatableToNextModel(t *testing.T) {
	handler, rig := newSystemOneDecisions(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/decisions" {
			t.Error("sent to OpenAI")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, decisionReply)
	})
	answer := callSystemOne(handler, []byte(`{"model":"jev","state":"s","questions":{"cat":{"type":"box","instructions":"The cat"}}}`), nil)
	if answer.Code != 200 || answer.Body.String() != strings.Replace(decisionReply, `"jev-1.13.0"`, `"jev"`, 1) {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if c := rig.latestCall(); c.Model != "ts/jev-latest" || !strings.Contains(c.Notice, "oa/luna cannot take questions.cat.type; used ts/jev-latest") {
		t.Errorf("record: %+v", c)
	}
}

func TestSystemOneViaDecisionsRefusedQuestionGoesToNextModel(t *testing.T) {
	handler, rig := newSystemOneDecisions(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.URL.Path == "/v1/decisions" {
			io.WriteString(w, `{"model":"gpt-6-luna","answers":[{"type":"refusal","name":"urgent"}],"usage":{"input_tokens":50,"output_tokens":0}}`)
			return
		}
		io.WriteString(w, decisionReply)
	})
	answer := callSystemOne(handler, []byte(`{"model":"jev","state":"s","questions":{"urgent":{"type":"noul","instructions":"Urgent?"}}}`), nil)
	if answer.Code != 200 || answer.Body.String() != strings.Replace(decisionReply, `"jev-1.13.0"`, `"jev"`, 1) {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if c := rig.latestCall(); c.Model != "ts/jev-latest" || !strings.Contains(c.Notice, "oa/luna refused question urgent; used ts/jev-latest") {
		t.Errorf("record: %+v", c)
	}
}
