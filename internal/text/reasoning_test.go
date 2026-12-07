package text

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zynoo71/loom/internal/listprice"
)

// Efforts as models.dev lists them (2026-10-12), with Zhipu's none.
func TestFitEffort(t *testing.T) {
	var (
		geminiFlash = []string{"low", "medium", "high"}                                    // OpenRouter refuses none
		grok        = []string{"low", "medium", "high", "xhigh"}                           // no none: it always reasons
		glm         = []string{"none", "low", "high", "max"}                               // none from Zhipu, tried
		doubao      = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} // every one
	)
	for _, c := range []struct {
		effort string
		takes  []string
		want   string
	}{
		{"none", geminiFlash, "low"}, // reasoning cannot be off: its lowest
		{"minimal", geminiFlash, "low"},
		{"xhigh", geminiFlash, "high"}, // nothing above: the nearest below
		{"max", grok, "xhigh"},
		{"none", grok, "low"},
		{"none", glm, "none"},
		{"medium", glm, "high"}, // the nearest above
		{"minimal", glm, "low"},
		{"minimal", doubao, "minimal"},
		{"none", nil, "none"},               // a model models.dev knows not: as asked
		{"default", geminiFlash, "default"}, // an effort Loom knows not: as asked
	} {
		if got := fitEffort(c.effort, c.takes); got != c.want {
			t.Errorf("%s on %v: %s, want %s", c.effort, c.takes, got, c.want)
		}
	}
}

func bookKnowingPlainAsGeminiFlash(t *testing.T) *listprice.Book {
	dir := t.TempDir()
	listPricesJSON := `{"fetched": "2026-10-12T00:00:00Z", "vendors": {}, "reasoning": {"google": {"plain": ["low", "medium", "high"]}}}`
	if err := os.WriteFile(filepath.Join(dir, "list-prices.json"), []byte(listPricesJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	return listprice.Open(dir)
}

func TestEffortIsFittedToTheModelAndTheCallerTold(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":"stop"}]}`, `[DONE]`)
	})
	rig.chat.ListPrices, rig.responses.ListPrices = bookKnowingPlainAsGeminiFlash(t), bookKnowingPlainAsGeminiFlash(t)

	answer := rig.call(`{"model":"chatonly/plain","stream":true,"reasoning_effort":"none","messages":[{"role":"user","content":"Hi"}]}`)
	if rig.lastUpstreamBody["reasoning_effort"] != "low" || answer.Header().Get("X-Loom-Notice") != "reasoning_effort:none->low" || rig.latestCall().Notice != "reasoning_effort:none->low" {
		t.Errorf("chat: sent %v, notice %q, recorded %q", rig.lastUpstreamBody["reasoning_effort"], answer.Header().Get("X-Loom-Notice"), rig.latestCall().Notice)
	}

	answer = rig.callResponses(`{"model":"chatonly/plain","stream":true,"store":true,"reasoning":{"effort":"xhigh"},"input":"Hi"}`)
	if rig.lastUpstreamBody["reasoning_effort"] != "high" || answer.Header().Get("X-Loom-Notice") != "reasoning.effort:xhigh->high, dropped:store" {
		t.Errorf("responses: sent %v, notice %q", rig.lastUpstreamBody["reasoning_effort"], answer.Header().Get("X-Loom-Notice"))
	}

	answer = rig.call(`{"model":"up/fast","stream":true,"reasoning_effort":"none","messages":[{"role":"user","content":"Hi"}]}`)
	if rig.lastUpstreamBody["reasoning_effort"] != "none" || answer.Header().Get("X-Loom-Notice") != "" {
		t.Errorf("unknown model: sent %v, notice %q", rig.lastUpstreamBody["reasoning_effort"], answer.Header().Get("X-Loom-Notice"))
	}
}

// Claude thinks only when thinking asks it to.
func TestChatToMessagesSendsNoEffortForReasoningNone(t *testing.T) {
	out, _, err := chatToMessages(map[string]json.RawMessage{"reasoning_effort": json.RawMessage(`"none"`),
		"messages": json.RawMessage(`[{"role":"user","content":"Hi"}]`)}, "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out["output_config"]; ok {
		t.Errorf("output_config: %v", out["output_config"])
	}
}
