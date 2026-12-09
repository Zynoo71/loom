package vendors

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/logos"
	"github.com/Zynoo71/loom/internal/provider"
)

func parse(t *testing.T, providersJSON string) *provider.Catalog {
	t.Helper()
	c, err := provider.Parse([]byte(`{"providers": [`+providersJSON+`]}`), func(string) (string, bool) { return "k", true })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The presets bring the fields their upstreams silently ignore; the provider's own rejects add to them.
func TestPresetRejects(t *testing.T) {
	p, _ := parse(t, `{"id": "claude", "preset": "anthropic", "models": ["m"], "rejects": ["metadata"]}`).Provider("claude")
	if got := strings.Join(p.Rejects, ","); got != "seed,logprobs,top_logprobs,metadata" {
		t.Errorf("rejects = %s", got)
	}
	// Vendors that speak Responses natively get it from their preset, with what they would silently drop.
	for preset, want := range map[string]string{
		"deepseek":  "previous_response_id,conversation,prompt,mcp_servers,container,output_config.format",
		"moonshot":  "previous_response_id,conversation,prompt",
		"ollama":    "previous_response_id,conversation,prompt",
		"qwen":      "prompt",
		"qwen-plan": "prompt",
		"xai":       "",
		"ark":       "",
	} {
		p, _ := parse(t, `{"id": "p", "preset": "`+preset+`", "models": ["m"]}`).Provider("p")
		if !p.Speaks(provider.Responses) || strings.Join(p.Rejects, ",") != want {
			t.Errorf("%s: responses %v, rejects %v", preset, p.Speaks(provider.Responses), p.Rejects)
		}
	}
}

// A vendor's global site is the China preset on its other host: the same protocols and paths.
func TestGlobalPresets(t *testing.T) {
	presets := provider.Presets()
	var globals []string
	for name, global := range presets {
		china, ok := strings.CutSuffix(name, provider.GlobalSuffix)
		if !ok {
			continue
		}
		globals = append(globals, china)
		if len(global) != len(presets[china]) {
			t.Errorf("%s: %v and %v", name, presets[china], global)
		}
		for proto, base := range presets[china] {
			if global[proto] == base || strings.SplitN(global[proto], "/", 4)[3] != strings.SplitN(base, "/", 4)[3] {
				t.Errorf("%s %s: %s and %s", name, proto, base, global[proto])
			}
		}
	}
	slices.Sort(globals)
	if strings.Join(globals, ",") != "kimi-code,minimax,minimax-plan,moonshot,qwen,qwen-plan,siliconflow,zhipu,zhipu-coding" {
		t.Error(globals)
	}
	p, _ := parse(t, `{"id": "kc", "preset": "kimi-code-global", "models": ["kimi-for-coding"]}`).Provider("kc")
	if p.Bases[provider.Anthropic] != "https://api.kimi.ai/coding" || p.Bases[provider.Chat] != "https://api.kimi.ai/coding/v1" || p.Vendor != "kimi-code" || !p.OnGlobalSite {
		t.Errorf("kimi-code-global: %+v", p)
	}
}

// A provider's vendor is its preset's, else that of the preset its base URLs are under, else the one on its host.
// Zhipu's API and Coding Plan, on one host and one key, are told apart by their paths, on either site; so are Ark's
// pay-as-you-go, Agent Plan and Coding Plan.
func TestVendorOf(t *testing.T) {
	c := parse(t, `{"id": "plan", "preset": "ark-plan", "models": ["m"]},
		{"id": "kimi", "chat": "https://api.kimi.ai/coding/v1", "models": ["m"]},
		{"id": "glm", "chat": "https://open.bigmodel.cn/api/coding/paas/v4", "models": ["m"]},
		{"id": "glm-claude", "anthropic": "https://api.z.ai/api/anthropic", "models": ["m"]},
		{"id": "glm-api", "chat": "https://api.z.ai/api/paas/v4", "models": ["m"]},
		{"id": "glm-other", "chat": "https://open.bigmodel.cn/api/v1", "models": ["m"]},
		{"id": "ark-code", "chat": "https://ark.cn-beijing.volces.com/api/coding/v3", "models": ["m"]},
		{"id": "ark-api", "chat": "https://ark.cn-beijing.volces.com/api/v3", "models": ["m"]},
		{"id": "dm", "cli": "/usr/local/bin/dreamina", "models": [{"id": "5.0", "kind": "image"}]},
		{"id": "relay", "chat": "https://relay.example.com/v1", "models": ["m"]}`)
	for id, want := range map[string]string{"plan": "ark-plan", "ark-code": "ark-coding", "ark-api": "ark", "kimi": "kimi-code", "glm": "zhipu-coding", "glm-claude": "zhipu-coding",
		"glm-api": "zhipu", "glm-other": "zhipu", "dm": "dreamina", "relay": ""} {
		if p, _ := c.Provider(id); p.Vendor != want {
			t.Errorf("%s: vendor %q, want %q", id, p.Vendor, want)
		}
	}
	if p, _ := c.Provider("relay"); Of(p) != (openAICompatible{}) {
		t.Errorf("a relay is plain OpenAI-compatible: %T", Of(p))
	}
}

// An upstream's model list comes back as its ids, sorted and each once; a failure says what the upstream said.
// Anthropic's is its own list, asked with x-api-key alone; Gemini's ids lose their models/.
func TestModels(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("X-Api-Key") == "k" && r.Header.Get("Authorization") == "" &&
			r.Header.Get("Anthropic-Version") != "" && r.URL.Query().Get("limit") == "1000":
			io.WriteString(w, `{"data": [{"type": "model", "id": "claude-opus-5-5"}], "has_more": false}`)
		case r.Header.Get("Authorization") != "Bearer k":
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error": {"message": "bad key"}}`)
		case r.URL.Path == "/v1/models":
			io.WriteString(w, `{"data": [{"id": "b"}, {"id": "a"}, {"id": ""}, {"id": "b"}, {"id": "gpt-image-2"}]}`)
		case r.URL.Path == "/v1beta/openai/models":
			io.WriteString(w, `{"data": [{"id": "models/gemini-flash-latest"}]}`)
		default:
			io.WriteString(w, `<html>not a list</html>`)
		}
	}))
	defer fakeUpstream.Close()
	providerWith := func(vendor string, bases map[provider.Protocol]string, key string) *provider.Provider {
		return &provider.Provider{ID: "up", Vendor: vendor, Bases: bases, Keys: []provider.Key{{Env: "K", Value: key}}}
	}
	ctx := context.Background()
	chatAt := func(path string) map[provider.Protocol]string {
		return map[provider.Protocol]string{provider.Chat: fakeUpstream.URL + path}
	}
	want := []Model{{ID: "a"}, {ID: "b"}, {ID: "gpt-image-2", Kind: "image"}}
	if got, err := Of(providerWith("", chatAt("/v1"), "k")).Models(ctx, providerWith("", chatAt("/v1"), "k")); err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	if _, err := (openAICompatible{}).Models(ctx, providerWith("", chatAt("/v1"), "wrong")); err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "bad key") {
		t.Errorf("refused: %v", err)
	}
	if _, err := (openAICompatible{}).Models(ctx, providerWith("", chatAt(""), "k")); err == nil || !strings.Contains(err.Error(), "did not return a model list") {
		t.Errorf("not a list: %v", err)
	}
	if _, err := (openAICompatible{}).Models(ctx, providerWith("", map[provider.Protocol]string{provider.Anthropic: fakeUpstream.URL}, "k")); !errors.Is(err, ErrNoModels) {
		t.Errorf("no OpenAI protocol: %v", err)
	}
	claude := providerWith("anthropic", map[provider.Protocol]string{provider.Chat: fakeUpstream.URL + "/v1", provider.Anthropic: fakeUpstream.URL}, "k")
	if got, err := Of(claude).Models(ctx, claude); err != nil || !slices.Equal(got, []Model{{ID: "claude-opus-5-5"}}) {
		t.Errorf("anthropic: %v %v", got, err)
	}
	// Gemini's list names models as its native API does; Loom takes the bare name its chat takes too.
	geminiProvider := providerWith("gemini", chatAt("/v1beta/openai"), "k")
	if got, err := Of(geminiProvider).Models(ctx, geminiProvider); err != nil || !slices.Equal(got, []Model{{ID: "gemini-flash-latest"}}) {
		t.Errorf("gemini: %v %v", got, err)
	}
}

// OpenRouter reports usage.cost in dollars, xAI usage.cost_in_usd_ticks in ten-billionths of a dollar; others none.
func TestCost(t *testing.T) {
	for _, tc := range []struct {
		vendor, usage string
		wantUSD       float64
	}{{"xai", `{"cost_in_usd_ticks": 500000000}`, 0.05}, {"openrouter", `{"cost": 0.0012}`, 0.0012}} {
		if got := vendorByName[tc.vendor].ReportedCostUSD([]byte(tc.usage)); got == nil || *got != tc.wantUSD {
			t.Errorf("%s: %v", tc.usage, got)
		}
	}
	for _, name := range []string{"xai", "openrouter", "deepseek"} {
		if vendorByName[name].ReportedCostUSD([]byte(`{"input_tokens": 3}`)) != nil {
			t.Errorf("%s: no cost reported should read as none", name)
		}
	}
	if vendorByName["deepseek"].ReportedCostUSD([]byte(`{"cost": 1}`)) != nil {
		t.Error("a vendor that reports no cost has none read")
	}
}

// Kimi K3 has its sampling fixed: the fields a client sends anyway come out, for it alone.
func TestAdaptChatRequest(t *testing.T) {
	newRequest := func() map[string]json.RawMessage {
		return map[string]json.RawMessage{"model": json.RawMessage(`"x"`), "temperature": json.RawMessage(`0.2`), "top_p": json.RawMessage(`1`), "max_tokens": json.RawMessage(`10`)}
	}
	p := &provider.Provider{Vendor: "moonshot"}
	k3 := newRequest()
	Of(p).AdaptChatRequest("kimi-k3", k3)
	if _, ok := k3["temperature"]; ok || k3["top_p"] != nil || k3["max_tokens"] == nil {
		t.Errorf("kimi-k3: %v", k3)
	}
	other := newRequest()
	Of(p).AdaptChatRequest("moonshot-v1-8k", other)
	if other["temperature"] == nil {
		t.Errorf("another model keeps its temperature: %v", other)
	}
	relay := newRequest()
	Of(&provider.Provider{}).AdaptChatRequest("kimi-k3", relay)
	if relay["temperature"] == nil {
		t.Errorf("a relay's request is its own: %v", relay)
	}
}

// Gemini refuses store and wants each tool call's thought signature back: a call that has none gets the stand-in,
// one that has its own keeps it.
func TestGeminiAdaptChatRequest(t *testing.T) {
	request := map[string]json.RawMessage{"store": json.RawMessage(`false`), "messages": json.RawMessage(`[
		{"role": "user", "content": "hi"},
		{"role": "assistant", "content": null, "tool_calls": [
			{"id": "a", "type": "function", "function": {"name": "read", "arguments": "{}"}},
			{"id": "b", "type": "function", "function": {"name": "read", "arguments": "{}"}, "extra_content": {"google": {"thought_signature": "real"}}}]},
		{"role": "tool", "tool_call_id": "a", "content": "x"}]`)}
	Of(&provider.Provider{Vendor: "gemini"}).AdaptChatRequest("gemini-flash-latest", request)
	if _, ok := request["store"]; ok {
		t.Error("store is sent")
	}
	var messages []struct {
		ToolCalls []struct {
			Extra struct {
				Google struct {
					ThoughtSignature string `json:"thought_signature"`
				} `json:"google"`
			} `json:"extra_content"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal(request["messages"], &messages); err != nil || len(messages) != 3 || len(messages[1].ToolCalls) != 2 {
		t.Fatalf("messages: %s", request["messages"])
	}
	if got := messages[1].ToolCalls[0].Extra.Google.ThoughtSignature; got != "skip_thought_signature_validator" {
		t.Errorf("unsigned call: %q", got)
	}
	if got := messages[1].ToolCalls[1].Extra.Google.ThoughtSignature; got != "real" {
		t.Errorf("signed call: %q", got)
	}
}

// Azure's OpenAI models take max_completion_tokens, not max_tokens; its other models keep theirs.
func TestAzureAdaptChatRequest(t *testing.T) {
	azure := Of(&provider.Provider{Vendor: "azure"})
	gpt := map[string]json.RawMessage{"max_tokens": json.RawMessage(`10`)}
	azure.AdaptChatRequest("gpt-5.6-terra", gpt)
	if gpt["max_tokens"] != nil || string(gpt["max_completion_tokens"]) != "10" {
		t.Errorf("gpt: %v", gpt)
	}
	both := map[string]json.RawMessage{"max_tokens": json.RawMessage(`10`), "max_completion_tokens": json.RawMessage(`20`)}
	azure.AdaptChatRequest("gpt-5.6-terra", both)
	if both["max_tokens"] != nil || string(both["max_completion_tokens"]) != "20" {
		t.Errorf("both: %v", both)
	}
	grok := map[string]json.RawMessage{"max_tokens": json.RawMessage(`10`)}
	azure.AdaptChatRequest("grok-4.7", grok)
	if string(grok["max_tokens"]) != "10" {
		t.Errorf("grok: %v", grok)
	}
}

// Azure's preset is a template: a provider speaks the protocols it gives a URL of its own, and one that gives none
// is refused rather than sent to <resource>.
func TestAzureTemplate(t *testing.T) {
	c := parse(t, `{"id": "gpt", "preset": "azure", "chat": "https://acme.openai.azure.com/openai/v1", "responses": "https://acme.openai.azure.com/openai/v1", "models": ["m"]},
		{"id": "claude", "preset": "azure", "anthropic": "https://acme.services.ai.azure.com/anthropic", "models": ["m"]}`)
	gpt, _ := c.Provider("gpt")
	if gpt.Vendor != "azure" || len(gpt.Bases) != 2 || gpt.Bases[provider.Responses] != "https://acme.openai.azure.com/openai/v1" {
		t.Errorf("gpt = %+v", gpt)
	}
	if _, err := Of(gpt).Models(context.Background(), gpt); !errors.Is(err, ErrNoModels) {
		t.Errorf("Azure lists models, not deployments: %v", err)
	}
	if name, _ := Of(gpt).Catalog(gpt); name != "azure" {
		t.Errorf("catalog %q", name)
	}
	if claude, _ := c.Provider("claude"); claude.Vendor != "azure" || len(claude.Bases) != 1 || !claude.Speaks(provider.Anthropic) {
		t.Errorf("claude = %+v", claude)
	}
	_, err := provider.Parse([]byte(`{"providers": [{"id": "a", "preset": "azure", "models": ["m"]}]}`), func(string) (string, bool) { return "", false })
	if err == nil || !strings.Contains(err.Error(), "needs resource") {
		t.Errorf("no URL of its own: %v", err)
	}
}

// resource fills in every template of the preset, and a URL of the provider's own still wins; it is refused where
// the preset has no templates.
func TestResource(t *testing.T) {
	c := parse(t, `{"id": "cf", "preset": "cloudflare", "resource": "0123abcd", "models": ["clef"]},
		{"id": "az", "preset": "azure", "resource": "acme", "chat": "https://acme.services.ai.azure.com/openai/v1", "models": ["m"]}`)
	cf, _ := c.Provider("cf")
	if cf.Bases[provider.Chat] != "https://api.cloudflare.com/client/v4/accounts/0123abcd/ai/v1" ||
		cf.Bases[provider.SystemOne] != "https://api.cloudflare.com/client/v4/accounts/0123abcd/ai" || cf.Models[0].Kind != provider.KindDecision {
		t.Errorf("cf = %+v", cf)
	}
	az, _ := c.Provider("az")
	if az.Bases[provider.Chat] != "https://acme.services.ai.azure.com/openai/v1" || az.Bases[provider.Responses] != "https://acme.openai.azure.com/openai/v1" ||
		az.Bases[provider.Anthropic] != "https://acme.services.ai.azure.com/anthropic" {
		t.Errorf("az = %+v", az)
	}
	for _, bad := range []string{`"preset": "deepseek", "resource": "x"`, `"chat": "http://x", "resource": "x"`, `"preset": "azure", "resource": "a/b"`} {
		if _, err := provider.Parse([]byte(`{"providers": [{"id": "a", `+bad+`, "models": ["m"]}]}`), func(string) (string, bool) { return "", false }); err == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}

// Cloudflare lists its text generation models from its account's model search, in OpenRouter's format, and its
// decision models by name; a provider without chat lists only those.
func TestCloudflareModels(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != "/accounts/acc/ai/models/search" || query.Get("task") != "Text Generation" || query.Get("format") != "openrouter" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("asked %s", r.URL)
		}
		io.WriteString(w, `{"data": [{"id": "@cf/openai/gpt-oss-120b"}, {"id": "@cf/meta/llama-4-scout-17b-16e-instruct"}]}`)
	}))
	defer fakeUpstream.Close()
	ctx := context.Background()
	p := &provider.Provider{ID: "cf", Vendor: "cloudflare", Keys: []provider.Key{{Env: "K", Value: "k"}}, Bases: map[provider.Protocol]string{
		provider.Chat: fakeUpstream.URL + "/accounts/acc/ai/v1", provider.SystemOne: fakeUpstream.URL + "/accounts/acc/ai"}}
	want := []Model{{ID: "@cf/meta/llama-4-scout-17b-16e-instruct"}, {ID: "@cf/openai/gpt-oss-120b"}, {ID: "clef", Kind: "decision"}, {ID: "clef-flash", Kind: "decision"}}
	if got, err := Of(p).Models(ctx, p); err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	delete(p.Bases, provider.Chat)
	if got, err := Of(p).Models(ctx, p); err != nil || !slices.Equal(got, want[2:]) {
		t.Errorf("decisions only: %v %v", got, err)
	}
}

// The makers' catalogs are those listprice falls back on: every vendor that makes its models, on its global site.
func TestMakerCatalogs(t *testing.T) {
	want := []string{"alibaba", "anthropic", "deepseek", "google", "minimax", "mistral", "moonshotai", "openai", "volcengine", "xai", "zai"}
	if got := MakerCatalogs(); !slices.Equal(got, want) {
		t.Errorf("Makers() = %v, want %v", got, want)
	}
	for name, v := range vendorByName {
		if v.ResellsOtherMakers() != (name == "azure") {
			t.Errorf("%s resells: %v", name, v.ResellsOtherMakers())
		}
	}
}

// The tiles are tileOrder's, each once; every plan is a registered preset, every preset (but the global sites) on
// one tile; every logo is bundled.
func TestTiles(t *testing.T) {
	if len(tileByID) != len(tileOrder) {
		t.Errorf("%d tiles registered, %d in tileOrder", len(tileByID), len(tileOrder))
	}
	tileCountByPreset := map[string]int{}
	for _, tile := range Tiles() {
		if tile.ID == "" || !slices.Contains(logos.Names, tile.Logo) || !slices.Contains([]Group{Official, Relay, Local}, tile.Group) {
			t.Errorf("tile %+v", tile)
		}
		for _, plan := range tile.Plans {
			tileCountByPreset[plan.Preset]++
		}
	}
	for name := range provider.Presets() {
		if count := tileCountByPreset[name]; count != 1 && !strings.HasSuffix(name, provider.GlobalSuffix) {
			t.Errorf("preset %s is on %d tiles", name, count)
		}
		delete(tileCountByPreset, name)
	}
	if len(tileCountByPreset) > 0 {
		t.Errorf("plans of no preset: %v", tileCountByPreset)
	}
}

// A provider without a name of its own is shown by its preset's, or its id's when it has none; its logo is its
// vendor's tile's, a vendor known by its host too.
func TestTitleLogo(t *testing.T) {
	c := parse(t, `{"id": "k", "preset": "moonshot-global", "models": ["m"]},
		{"id": "kc", "name": "kc", "preset": "kimi-code", "models": ["m"]},
		{"id": "mine", "name": "Mine", "preset": "openai", "models": ["m"]},
		{"id": "deepseek", "chat": "https://api.deepseek.com", "models": ["m"]},
		{"id": "glm", "chat": "https://open.bigmodel.cn/api/coding/paas/v4", "models": ["m"]},
		{"id": "relay", "chat": "https://relay.example.com/v1", "models": ["m"]}`)
	for id, want := range map[string][2]string{"k": {"Kimi Global", "kimi"}, "kc": {"Kimi Code", "kimi"}, "mine": {"Mine", "openai"},
		"deepseek": {"DeepSeek", "deepseek"}, "glm": {"glm", "zhipu"}, "relay": {"relay", ""}} {
		if p, _ := c.Provider(id); Title(p) != want[0] || Logo(p) != want[1] {
			t.Errorf("%s: %q %q, want %q", id, Title(p), Logo(p), want)
		}
	}
}

// The vendors' own model names are the kind GuessKind gives, after the generic words.
func TestKindWords(t *testing.T) {
	for id, want := range map[string]provider.Kind{
		"doubao-seedream-5-0-pro": provider.KindImage, "dall-e-3": provider.KindImage, "imagen-4.0-generate-001": provider.KindImage,
		"doubao-seedance-2-0": provider.KindVideo, "sora-2-pro": provider.KindVideo, "veo-3.0-generate-001": provider.KindVideo,
		"jev-preview": provider.KindDecision, "gemini-decision-1": provider.KindDecision, "@cf/cloudflare/clef-flash": provider.KindDecision, "doubao-seed-evolving": "",
	} {
		if got := provider.GuessKind(id); got != want {
			t.Errorf("GuessKind(%q) = %q, want %q", id, got, want)
		}
	}
	want := []provider.KindWords{{Kind: provider.KindImage, Words: []string{"image", "seedream", "imagen", "dall-e"}},
		{Kind: provider.KindVideo, Words: []string{"video", "seedance", "veo-", "sora"}}, {Kind: provider.KindDecision, Words: []string{"clef", "gemini-decision", "jev-"}}}
	if got := provider.GuessWords(); !reflect.DeepEqual(got, want) {
		t.Errorf("GuessWords = %v", got)
	}
}

// A provider of your own over the TypeSafe format alone lists GET {base}/v1/models with a bearer key, its models
// decision ones; an upstream without the list says to enter them by hand.
func TestSystemOneModels(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/list/v1/models" && r.Header.Get("Authorization") == "Bearer k":
			io.WriteString(w, `{"models": [{"name": "jev-latest"}, {"name": "my-decider"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeUpstream.Close()
	providerAt := func(path string) *provider.Provider {
		return &provider.Provider{ID: "own", Bases: map[provider.Protocol]string{provider.SystemOne: fakeUpstream.URL + path},
			Keys: []provider.Key{{Env: "K", Value: "k"}}}
	}
	want := []Model{{ID: "jev-latest", Kind: "decision"}, {ID: "my-decider", Kind: "decision"}}
	if got, err := Of(providerAt("/list")).Models(context.Background(), providerAt("/list")); err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	if _, err := Of(providerAt("/none")).Models(context.Background(), providerAt("/none")); !errors.Is(err, ErrNoModels) {
		t.Errorf("no list: %v", err)
	}
}
