package provider

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func envFrom(valueByName map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { value, ok := valueByName[name]; return value, ok }
}

const sampleProvidersJSON = `{
  "providers": [
    { "id": "deepseek", "chat": "https://api.deepseek.com", "key_env": "DEEPSEEK_API_KEY", "models": ["deepseek-chat"] },
    { "id": "local", "chat": "http://127.0.0.1:11434/v1/", "models": ["deepseek-chat", {"id": "fast", "upstream": "qwen3:32b"}] },
    { "id": "dreamina", "ark": "http://127.0.0.1:8399", "key_env": "LOOM_SHIM_KEY", "models": [{"id": "5.0", "kind": "image"}] },
    { "id": "router", "icon": "openrouter", "chat": "https://openrouter.ai/api/v1", "models": ["z-ai/glm-5"] }
  ],
  "aliases": { "ds": "deepseek/deepseek-chat" },
  "prices":  { "deepseek/deepseek-chat": { "unit": "mtok", "in": 2, "out": 8, "cache_read": 0.5, "currency": "CNY" } }
}`

func TestParse(t *testing.T) {
	c, err := Parse([]byte(sampleProvidersJSON), envFrom(map[string]string{"DEEPSEEK_API_KEY": "sk-1"}))
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := c.Provider("deepseek")
	if len(ds.Keys) != 1 || ds.Keys[0] != (Key{Env: "DEEPSEEK_API_KEY", Value: "sk-1"}) || ds.Bases[Chat] != "https://api.deepseek.com" {
		t.Errorf("deepseek = %+v", ds)
	}
	if local, _ := c.Provider("local"); local.Bases[Chat] != "http://127.0.0.1:11434/v1" {
		t.Errorf("the trailing / should be dropped: %q", local.Bases[Chat])
	}
	if r, _ := c.Provider("router"); r.Icon != "openrouter" {
		t.Errorf("router = %+v; want its icon", r)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "LOOM_SHIM_KEY") {
		t.Errorf("an unset key should be a warning, not an error: %v", c.Warnings)
	}
	// 1M in ¥2 + 0.5M out ¥4 + 0.2M cache hits ¥0.1 + 0.1M cache writes at the input price ¥0.2
	if got := c.Prices["deepseek/deepseek-chat"].Cost(1_000_000, 500_000, 200_000, 100_000); got < 6.2999 || got > 6.3001 {
		t.Errorf("Cost = %v, want 6.3", got)
	}
}

func init() {
	RegisterPreset("acme", Preset{Vendor: "acme", GlobalHost: "api.acme.ai", Rejects: []string{"seed"},
		Bases: map[Protocol]string{Chat: "https://api.acme.cn/v1", Anthropic: "https://api.acme.cn/anthropic"}})
	RegisterKindWords(KindImage, "acme-pic")
	RegisterKindWords(KindVideo, "acme-reel")
	RegisterKindWords(KindDecision, "acme-judge")
}

// A preset brings its vendor, its bases and the fields its upstream silently ignores, which the provider's own
// rejects add to; its global site is the same on the other host. A provider given by base URL gets the vendor
// of the preset on its host.
func TestPresets(t *testing.T) {
	c, err := Parse([]byte(`{"providers": [
	  {"id": "a", "preset": "acme", "models": ["m"], "rejects": ["metadata"]},
	  {"id": "b", "preset": "acme-global", "models": ["m"]},
	  {"id": "c", "chat": "https://api.acme.ai/v2", "models": ["m"]},
	  {"id": "d", "chat": "https://relay.example.com/v1", "models": ["m"]}]}`), envFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Provider("a")
	b, _ := c.Provider("b")
	if a.Vendor != "acme" || a.OnGlobalSite || a.Bases[Chat] != "https://api.acme.cn/v1" || strings.Join(a.Rejects, ",") != "seed,metadata" {
		t.Errorf("a = %+v", a)
	}
	if b.Vendor != "acme" || !b.OnGlobalSite || b.Bases[Anthropic] != "https://api.acme.ai/anthropic" || strings.Join(b.Rejects, ",") != "seed" {
		t.Errorf("b = %+v", b)
	}
	if p, _ := c.Provider("c"); p.Vendor != "acme" || !p.OnGlobalSite || len(p.Rejects) != 0 {
		t.Errorf("c = %+v; a base URL on the host is the vendor's, without the preset's rejects", p)
	}
	if p, _ := c.Provider("d"); p.Vendor != "" {
		t.Errorf("d = %+v", p)
	}
	if _, err := Parse([]byte(`{"providers": [{"id": "a", "preset": "nope", "models": ["m"]}]}`), envFrom(nil)); err == nil || !strings.Contains(err.Error(), "acme, acme-global") {
		t.Errorf("an unknown preset lists the others: %v", err)
	}
}

// key_env is a list, tried in order; one name as a string, the older form, still reads.
func TestKeyEnvs(t *testing.T) {
	c, err := Parse([]byte(`{"providers": [
	  {"id": "a", "chat": "http://x", "key_env": ["A_KEY", {"env": "A_KEY_2", "note": "公司"}, "A_KEY_3"], "models": ["m"]},
	  {"id": "b", "chat": "http://x", "key_env": "B_KEY", "models": ["m"]}]}`), envFrom(map[string]string{"A_KEY": "k1", "A_KEY_3": "k3", "B_KEY": "kb"}))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Provider("a")
	b, _ := c.Provider("b")
	if len(a.Keys) != 3 || a.Keys[0].Value != "k1" || a.Keys[1] != (Key{Env: "A_KEY_2", Note: "公司"}) || a.Keys[2].Value != "k3" || len(b.Keys) != 1 || b.Keys[0].Value != "kb" {
		t.Errorf("a = %+v, b = %+v", a.Keys, b.Keys)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "A_KEY_2") {
		t.Errorf("an unset key is a warning: %v", c.Warnings)
	}
	for _, bad := range []string{`["A", "A"]`, `["sk-123"]`, `{"a": 1}`, `[{"env": "A", "label": "x"}]`} {
		if _, err := Parse([]byte(`{"providers": [{"id": "a", "chat": "http://x", "key_env": `+bad+`, "models": ["m"]}]}`), envFrom(nil)); err == nil {
			t.Errorf("key_env %s should be refused", bad)
		}
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct{ name, json, want string }{
		{"unknown field", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"], "moodels": []}]}`, "moodels"},
		{"id takes the group prefix", `{"providers": [{"id": "group", "chat": "http://x", "models": ["m"]}]}`, "routing groups"},
		{"key_env holds the key", `{"providers": [{"id": "a", "chat": "http://x", "key_env": "sk-123", "models": ["m"]}]}`, "environment variable name"},
		{"ark-only without kind", `{"providers": [{"id": "d", "ark": "http://x", "models": ["5.0"]}]}`, "set kind"},
		{"alias target missing", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "aliases": {"s": "a/n"}}`, "points to"},
		{"alias member missing", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "aliases": {"s": {"models": ["a/m", "a/n"]}}}`, "points to"},
		{"alias without models", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "aliases": {"s": {"models": []}}}`, "names no model"},
		{"alias listing one twice", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "aliases": {"s": {"models": ["a/m", "a/m"]}}}`, "twice"},
		{"alias mixing kinds", `{"providers": [{"id": "a", "chat": "http://x", "systemone": "http://x", "models": ["m", "acme-judge"]}], "aliases": {"s": {"models": ["a/m", "a/acme-judge"]}}}`, "mixes kinds"},
		{"alias trying images in turn", `{"providers": [{"id": "a", "images": "http://x", "models": [{"id": "p", "kind": "image"}, {"id": "q", "kind": "image"}]}], "aliases": {"s": {"models": ["a/p", "a/q"]}}}`, "never tried in turn"},
		{"alias naming an alias", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "aliases": {"s": "a/m", "t": {"models": ["s"]}}}`, "points to"},
		{"alias with an unknown field", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "aliases": {"s": {"models": ["a/m"], "weights": [1]}}}`, "weights"},
		{"unknown icon", `{"providers": [{"id": "a", "icon": "acme", "chat": "http://x", "models": ["m"]}]}`, "an http(s) URL"},
		{"icon outside icons/", `{"providers": [{"id": "a", "icon": "icons/../x.png", "chat": "http://x", "models": ["m"]}]}`, "an http(s) URL"},
		{"icon not an image", `{"providers": [{"id": "a", "icon": "icons/x.exe", "chat": "http://x", "models": ["m"]}]}`, "an http(s) URL"},
		{"icon URL without host", `{"providers": [{"id": "a", "icon": "https:///x.png", "chat": "http://x", "models": ["m"]}]}`, "an http(s) URL"},
		{"two media upstreams", `{"providers": [{"id": "a", "ark": "http://x", "cli": "dreamina", "models": [{"id": "m", "kind": "image"}]}]}`, "only one of ark, cli"},
		{"image from chat", `{"providers": [{"id": "a", "chat": "http://x", "models": [{"id": "m", "kind": "image"}]}]}`, "does not speak ark, images or cli"},
		{"video from images", `{"providers": [{"id": "a", "images": "http://x", "models": [{"id": "m", "kind": "video"}]}]}`, "does not speak ark or cli"},
		{"decision without systemone", `{"providers": [{"id": "a", "chat": "http://x", "models": [{"id": "m", "kind": "decision"}]}]}`, "does not speak systemone"},
		{"forwarding the caller's key", `{"providers": [{"id": "a", "chat": "http://x", "forward_headers": ["authorization"], "models": ["m"]}]}`, "never sent upstream"},
		{"public name twice", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m", {"id": "m", "kind": "text"}]}]}`, "models[1] (m): models[0] has this public name already; give this one another (its upstream name can stay m)"},
		{"price without currency", `{"providers": [{"id": "a", "chat": "http://x", "models": ["m"]}], "prices": {"a/m": {"unit": "mtok", "in": 1, "out": 1}}}`, "currency"},
	}
	for _, tc := range cases {
		if _, err := Parse([]byte(tc.json), envFrom(nil)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", tc.name, err, tc.want)
		}
	}

	// Every problem is reported at once.
	_, err := Parse([]byte(`{"providers": [{"id": "a", "models": []}, {"id": "B", "chat": "http://x", "models": ["m"]}]}`), envFrom(nil))
	for _, want := range []string{"at least one protocol", "models is empty", `id "B"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

// GuessKind knows the generic words, and those a vendor registers (here the test's acme; the vendors' own are
// tested in package vendors), in the order of the kinds: an image-video model is an image one.
func TestGuessKind(t *testing.T) {
	for id, want := range map[string]Kind{
		"gpt-image-2.5-flare": KindImage, "grok-imagine-image-quality": KindImage, "acme-pic-2": KindImage,
		"grok-imagine-video": KindVideo, "acme-reel-1": KindVideo, "acme-pic-video": KindImage, "ACME-JUDGE": KindDecision,
		"grok-4.7": "", "gpt-6-luna": "", "deepseek-flash": "", "acme-chat": "",
	} {
		if got := GuessKind(id); got != want {
			t.Errorf("GuessKind(%q) = %q, want %q", id, got, want)
		}
	}
	var kinds []Kind
	for _, kindWords := range GuessWords() {
		kinds = append(kinds, kindWords.Kind)
	}
	if !slices.Equal(kinds, []Kind{KindImage, KindVideo, KindDecision}) || !slices.Contains(GuessWords()[2].Words, "acme-judge") {
		t.Errorf("GuessWords = %v", GuessWords())
	}
}

func TestIcons(t *testing.T) {
	for _, icon := range []string{"openai", "https://example.com/logo.png", "http://127.0.0.1:9000/a.svg", "icons/0a1b2c3d4e5f6a7b.png", "icons/my-relay.JPG"} {
		isValid := isValidIcon(icon)
		if want := icon != "icons/my-relay.JPG"; isValid != want { // extensions are lowercase, as the UI writes them
			t.Errorf("isValidIcon(%q) = %v, want %v", icon, isValid, want)
		}
	}
}

func TestResolve(t *testing.T) {
	c, err := Parse([]byte(sampleProvidersJSON), envFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"deepseek/deepseek-chat": "deepseek/deepseek-chat",
		"ds":                     "deepseek/deepseek-chat",
		"fast":                   "local/fast",
		"z-ai/glm-5":             "router/z-ai/glm-5", // the name contains /, and "z-ai" is not a provider
	} {
		if e, err := c.Resolve(in); err != nil || e.Name != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", in, e.Name, err, want)
		}
	}
	if e, _ := c.Resolve("local/fast"); e.Model.Upstream != "qwen3:32b" {
		t.Errorf("a renamed model should carry its upstream name: %+v", e.Model)
	}

	var ambiguous *AmbiguousError
	if _, err := c.Resolve("deepseek-chat"); !errors.As(err, &ambiguous) {
		t.Errorf("a bare name under two providers should be ambiguous: %v", err)
	}
	var notFound *NotFoundError
	if _, err := c.Resolve("qwen3:32b"); !errors.As(err, &notFound) || !strings.Contains(err.Error(), "local/fast") {
		t.Errorf("upstream names are not public, and not found lists every model: %v", err)
	}
}

// A provider that speaks the TypeSafe format alone serves decision models without being told; beside a text
// protocol, so do models named as decision models are (GuessKind: jev, clef; here the test's acme-judge).
func TestDecisionKind(t *testing.T) {
	c, err := Parse([]byte(`{"providers": [
	  {"id": "ts", "systemone": "https://api.typesafe.ai/", "models": ["jev-latest"]},
	  {"id": "or", "chat": "http://x", "systemone": "http://x", "models": ["m", {"id": "j", "upstream": "acme/acme-judge-1"}]}
	]}`), envFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := c.Provider("ts")
	or, _ := c.Provider("or")
	if ts.Bases[SystemOne] != "https://api.typesafe.ai" || ts.Models[0].Kind != KindDecision || or.Models[0].Kind != KindText || or.Models[1].Kind != KindDecision {
		t.Errorf("ts = %+v, or = %+v", ts, or)
	}
}

// An alias names one model, or several of one kind to try in turn; Resolve takes its first, Route all of them.
func TestAliases(t *testing.T) {
	c, err := Parse([]byte(`{"providers": [
	  {"id": "a", "chat": "http://x", "models": ["m", "n"]},
	  {"id": "b", "chat": "http://x", "models": ["m"]},
	  {"id": "i", "images": "http://x", "models": [{"id": "p", "kind": "image"}]}],
	  "aliases": {"one": "a/m", "two": {"models": ["b/m", "a/n"]}, "pic": {"models": ["i/p"]}}}`), envFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	joinedNames := func(entries []Entry) string {
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name)
		}
		return strings.Join(names, ",")
	}
	for name, want := range map[string]string{"one": "a/m", "two": "b/m,a/n", "pic": "i/p", "a/n": "a/n", "n": "a/n"} {
		if route, err := c.Route(name); err != nil || joinedNames(route) != want {
			t.Errorf("Route(%s) = %s, %v; want %s", name, joinedNames(route), err, want)
		}
	}
	if e, err := c.Resolve("two"); err != nil || e.Name != "b/m" {
		t.Errorf("Resolve(two) = %s, %v; want its first model", e.Name, err)
	}
	if _, err := c.Route("m"); err == nil {
		t.Error("a bare name under two providers is ambiguous")
	}
	var listed []string
	for _, e := range c.AliasEntries() {
		listed = append(listed, e.Name+"="+e.Provider.ID+"/"+e.Model.ID)
	}
	if got := strings.Join(listed, ","); got != "one=a/m,pic=i/p,two=b/m" {
		t.Errorf("AliasEntries = %s; want each alias as its first model, by alias", got)
	}
}
