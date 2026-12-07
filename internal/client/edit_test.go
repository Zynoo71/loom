package client

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

func TestEditAliasesPricesRenameMoveAndResolve(t *testing.T) {
	cfg := Config{
		Version: "v1",
		Config: json.RawMessage(`{
  "providers": [
    {
      "id": "ds",
      "chat": "https://api.deepseek.com",
      "key_env": [{"env": "DS_KEY", "note": "main"}],
      "models": ["flash"]
    },
    {
      "id": "or",
      "chat": "https://openrouter.ai/api/v1",
      "key_env": ["OR_KEY"],
      "models": ["gpt"]
    }
  ],
  "aliases": {
    "fast": "ds/flash",
    "fallback": {"models": ["ds/flash", "or/gpt"]}
  },
  "prices": {
    "ds/flash": {"unit": "mtok", "in": 1, "out": 2, "currency": "CNY"}
  }
}`),
		Tiles: []vendors.Tile{
			{
				ID: "moonshot",
				Plans: []vendors.Plan{
					{Preset: "kimi-code", Name: "Kimi Code", Models: []string{"kimi-for-coding"}},
				},
			},
		},
	}

	plan, _, ok := cfg.PlanForPreset("kimi-code-global")
	if !ok || len(plan.Models) != 1 || plan.Models[0] != "kimi-for-coding" {
		t.Fatalf("PlanForPreset(\"kimi-code-global\") = (%+v, %v), want kimi-for-coding", plan, ok)
	}

	edit, err := cfg.Edit()
	if err != nil {
		t.Fatal(err)
	}

	aliases, err := edit.Aliases()
	if err != nil || len(aliases) != 2 || aliases[0].Name != "fast" || len(aliases[1].Models) != 2 {
		t.Fatalf("Aliases() = (%+v, %v), want 2 aliases", aliases, err)
	}
	if err := edit.SetAlias("smart", []string{"or/gpt", "ds/flash"}); err != nil {
		t.Fatal(err)
	}
	if removed, err := edit.RemoveAlias("fast"); err != nil || !removed {
		t.Fatalf("RemoveAlias(\"fast\") = (%v, %v), want (true, nil)", removed, err)
	}

	inPrice := 2.0
	if err := edit.SetPrice("or/gpt", provider.Price{Unit: "mtok", In: 1, Out: 4, CacheRead: &inPrice, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	prices, err := edit.Prices()
	if err != nil || len(prices) != 2 {
		t.Fatalf("Prices() = (%+v, %v), want 2 entries", prices, err)
	}

	if err := edit.RenameProvider("ds", "deepseek"); err != nil {
		t.Fatal(err)
	}
	if err := edit.MoveProvider("or", "top"); err != nil {
		t.Fatal(err)
	}
	edit.root.Set("providers", edit.Providers)
	encoded, _ := json.Marshal(edit.root)
	text := string(encoded)
	if !strings.Contains(text, `"deepseek/flash"`) || strings.Index(text, `"or"`) > strings.Index(text, `"deepseek"`) {
		t.Errorf("Marshal(edit.root) = %s, want renamed deepseek/flash and or first", text)
	}

	if vars := KeyVars(edit.Providers[1]); len(vars) != 1 || vars[0].Note != "main" {
		t.Errorf("KeyVars() = %+v, want preserved note \"main\"", vars)
	}

	resolved := Resolve([]string{"short=long:image", "renamed=upstream-v2"}, []Model{{ID: "upstream-v2", Upstream: "real-v2", Kind: "text"}})
	if len(resolved) != 2 || resolved[0].ID != "short" || resolved[0].Upstream != "long" || resolved[0].Kind != "image" ||
		resolved[1].ID != "renamed" || resolved[1].Upstream != "real-v2" || resolved[1].Kind != "text" {
		t.Errorf("Resolve(...) = %+v, want resolved alias and offered metadata", resolved)
	}

	if err := edit.RemoveProviderAndReferences("deepseek"); err != nil {
		t.Fatal(err)
	}
	aliasesAfter, _ := edit.Aliases()
	if len(aliasesAfter) != 2 || len(aliasesAfter[0].Models) != 1 || aliasesAfter[0].Models[0] != "or/gpt" {
		t.Errorf("Aliases() after remove = %+v, want [or/gpt]", aliasesAfter)
	}
}

func TestEditEdgeCasesAndResolveRules(t *testing.T) {
	configWithNulls := Config{
		Version: "v1",
		Config: json.RawMessage(`{
  "providers": [
    {"id": "ollama", "chat": "http://127.0.0.1:11434/v1", "models": [null, "qwen3:32b"]}
  ],
  "aliases": null,
  "prices": null
}`),
		Presets: map[string]map[string]string{},
	}
	edit, err := configWithNulls.Edit()
	if err != nil {
		t.Fatal(err)
	}
	if models := Models(edit.Providers[0]); len(models) != 1 || models[0].ID != "qwen3:32b" {
		t.Errorf("Models() = %+v, want [qwen3:32b] skipping null", models)
	}
	if aliases, err := edit.Aliases(); err != nil || len(aliases) != 0 {
		t.Errorf("Aliases() with null = (%+v, %v), want empty slice", aliases, err)
	}
	if prices, err := edit.Prices(); err != nil || len(prices) != 0 {
		t.Errorf("Prices() with null = (%+v, %v), want empty slice", prices, err)
	}
	if err := edit.SetPrice("ollama/qwen3:32b", provider.Price{Unit: "mtok", In: 1, Out: 2, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	edit.root.Set("providers", edit.Providers)
	rawRoot, _ := json.Marshal(edit.root)
	if strings.Contains(string(rawRoot), `"cache_read":null`) || strings.Contains(string(rawRoot), `"cache_write":null`) {
		t.Errorf("SetPrice() encoded null cache fields in %s, want them omitted", rawRoot)
	}

	if err := edit.MoveProvider("ollama", "bogus"); err == nil {
		t.Error("MoveProvider(only, bogus) = nil, want error")
	}
	if err := edit.MoveProvider("ollama", "2"); err == nil {
		t.Error("MoveProvider(only, 2) = nil, want error")
	}
	if err := edit.MoveProvider("ollama", "top"); err != nil {
		t.Errorf("MoveProvider(only, top) = %v, want nil", err)
	}
	if err := edit.RenameProvider("ollama", "ollama"); err == nil {
		t.Error("RenameProvider(same, same) = nil, want error")
	}

	if got := KeyEnvFor("01ai"); !provider.IsEnvVarName(got) || got != "P_01AI_API_KEY" {
		t.Errorf("KeyEnvFor(\"01ai\") = %q, want \"P_01AI_API_KEY\"", got)
	}
	if _, err := edit.Draft("ollama", map[string]string{"chat": "http://127.0.0.1:1"}); err == nil {
		t.Error("Draft(duplicate) = nil, want error")
	}
	if _, err := edit.Draft("Bad ID", map[string]string{"chat": "http://127.0.0.1:1"}); err == nil {
		t.Error("Draft(invalid id) = nil, want error")
	}

	offered := []Model{{ID: "fast", Upstream: "seedance2.0fast", Kind: "video"}}
	resolved := Resolve([]string{"", "qwen3:32b:image", ":image", "fast:video"}, offered)
	if len(resolved) != 3 {
		t.Fatalf("Resolve() len = %d (%+v), want 3", len(resolved), resolved)
	}
	if resolved[0].ID != "qwen3:32b" || resolved[0].Kind != "image" {
		t.Errorf("Resolve(qwen3:32b:image) = %+v, want {ID: qwen3:32b, Kind: image}", resolved[0])
	}
	if resolved[1].ID != ":image" || resolved[1].Kind != "" {
		t.Errorf("Resolve(:image) = %+v, want literal {:image}", resolved[1])
	}
	if resolved[2].ID != "fast" || resolved[2].Upstream != "seedance2.0fast" || resolved[2].Kind != "video" {
		t.Errorf("Resolve(fast:video) = %+v, want preserved upstream seedance2.0fast", resolved[2])
	}
}
