package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/api"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// cliRig is a real gateway on a temporary providers.json, with LOOM_ADDR pointing the CLI at it.
type cliRig struct {
	t        *testing.T
	dir      string
	upstream string // a fake OpenAI-compatible upstream listing models a and b
}

func newCLIRig(t *testing.T) *cliRig {
	dir := t.TempDir()
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data": [{"id": "a"}, {"id": "b"}]}`)
	}))
	t.Cleanup(fakeUpstream.Close)
	providersPath := filepath.Join(dir, "providers.json")
	os.WriteFile(providersPath, []byte(`{
  "providers": [
    {"id": "ds", "chat": "`+fakeUpstream.URL+`", "key_env": "DS_KEY", "models": ["flash"]},
    {"id": "old", "chat": "`+fakeUpstream.URL+`", "models": ["x"]}
  ],
  "aliases": {"fast": "ds/flash"}
}
`), 0o644)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	configStore := config.NewStore(providersPath, func(string) (string, bool) { return "", false }, log)
	if err := configStore.Load(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	gateway := httptest.NewServer(api.New(api.Options{APIKey: configStore.APIKey, Catalog: configStore.Catalog, Config: configStore, Store: db, Version: "test", Log: log}))
	t.Cleanup(gateway.Close)
	t.Setenv("LOOM_ADDR", gateway.Listener.Addr().String())
	return &cliRig{t: t, dir: dir, upstream: fakeUpstream.URL}
}

func (r *cliRig) run(args ...string) (int, string) {
	var stdout, stderr bytes.Buffer
	exitCode := run(args, &stdout, &stderr)
	return exitCode, stdout.String() + stderr.String()
}

func (r *cliRig) file(name string) string {
	content, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(content)
}

func TestCLIEditsProvidersAndKeepsTheRestOfTheFileAsWritten(t *testing.T) {
	rig := newCLIRig(t)
	if code, out := rig.run("provider", "add", "relay", "chat="+rig.upstream, "key=sk-relay-1"); code != 1 || !strings.Contains(out, "models=a,b") {
		t.Fatalf("without models=, add lists the upstream's and says how to pick: %d %s", code, out)
	}
	if !strings.Contains(rig.file(".env"), "RELAY_API_KEY=sk-relay-1") {
		t.Errorf("the key is saved at once: %s", rig.file(".env"))
	}
	for _, args := range [][]string{
		{"provider", "add", "relay", "chat=" + rig.upstream, "models=a,b"},
		{"provider", "models", "relay", "add", "c"},
		{"provider", "models", "relay", "rm", "a"},
		{"provider", "rm", "old"},
	} {
		if code, out := rig.run(args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, out)
		}
	}
	var written struct {
		Providers []struct {
			ID     string           `json:"id"`
			KeyEnv provider.KeyVars `json:"key_env"` // the CLI writes a list; the hand-written ds has the older string
			Models []string         `json:"models"`
		} `json:"providers"`
		Aliases map[string]string `json:"aliases"`
	}
	text := rig.file("providers.json")
	if err := json.Unmarshal([]byte(text), &written); err != nil {
		t.Fatal(err)
	}
	if len(written.Providers) != 2 || written.Providers[1].ID != "relay" || strings.Join(written.Providers[1].KeyEnv.Names(), ",") != "RELAY_API_KEY" ||
		strings.Join(written.Providers[1].Models, ",") != "b,c" || written.Aliases["fast"] != "ds/flash" {
		t.Errorf("providers.json: %s", text)
	}
	if strings.Index(text, `"providers"`) > strings.Index(text, `"aliases"`) || strings.Index(text, `"id"`) > strings.Index(text, `"chat"`) {
		t.Errorf("members keep their order: %s", text)
	}
	if code, out := rig.run("provider", "models", "relay", "rm", "b", "c"); code != 1 || !strings.Contains(out, "models is empty") {
		t.Errorf("a configuration the gateway refuses is reported with its problems: %d %s", code, out)
	}
}

func TestCLIOneProviderPerPreset(t *testing.T) {
	rig := newCLIRig(t)
	if code, out := rig.run("provider", "add", "xai", "chat="+rig.upstream, "models=a"); code != 0 {
		t.Fatalf("from a preset: %d %s", code, out)
	}
	if code, out := rig.run("provider", "add", "xai", "models=b"); code != 1 || !strings.Contains(out, "already added as xai") {
		t.Errorf("twice: %d %s", code, out)
	}
}

func TestCLIReadsAndPrintsTheAdminAPIsAnswerAsJSON(t *testing.T) {
	rig := newCLIRig(t)
	if code, out := rig.run("models"); code != 0 || !strings.Contains(out, "ds/flash") {
		t.Errorf("models: %d %s", code, out)
	}
	code, out := rig.run("providers", "--json")
	var answer struct {
		Providers []struct{ ID string } `json:"providers"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &answer) != nil || len(answer.Providers) != 2 || answer.Providers[0].ID != "ds" {
		t.Errorf("--json prints the admin API's answer: %d %s", code, out)
	}
	t.Setenv("LOOM_ADDR", "127.0.0.1:1")
	if code, out := rig.run("status"); code != 1 || !strings.Contains(out, "start it with `loom` or `loom serve`") {
		t.Errorf("no Loom running: %d %s", code, out)
	}
}

func TestCLIProviderTestFailsWithTheGatewaysReason(t *testing.T) {
	rig := newCLIRig(t)
	if code, out := rig.run("test", "old"); code != 0 || !strings.Contains(out, "✓ chat") || !strings.Contains(out, "old/x") {
		t.Errorf("old: %d %s", code, out)
	}
	if code, out := rig.run("provider", "test", "ds"); code != 1 || !strings.Contains(out, "✗ chat") || !strings.Contains(out, "DS_KEY") {
		t.Errorf("ds: %d %s", code, out)
	}
	if code, out := rig.run("test", "nope"); code != 1 || !strings.Contains(out, "nope is not configured") {
		t.Errorf("nope: %d %s", code, out)
	}
}

func TestCLISetsKeysInOrderAddingVariablesNamedAfterTheFirst(t *testing.T) {
	rig := newCLIRig(t)
	if code, out := rig.run("provider", "key", "ds", "sk-one-111", "sk-two-222"); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if env := rig.file(".env"); !strings.Contains(env, "DS_KEY=sk-one-111") || !strings.Contains(env, "DS_KEY_2=sk-two-222") {
		t.Errorf(".env: %s", env)
	}
	if conf := rig.file("providers.json"); !strings.Contains(conf, `"key_env": [`) || !strings.Contains(conf, `"DS_KEY_2"`) {
		t.Errorf("key_env becomes a list: %s", conf)
	}
	if code, out := rig.run("provider", "ds"); code != 0 || !strings.Contains(out, "key 1") || !strings.Contains(out, "DS_KEY_2") {
		t.Errorf("both keys are listed: %d %s", code, out)
	}
}
