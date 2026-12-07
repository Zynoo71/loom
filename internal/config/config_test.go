package config

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func getenvFrom(valueByName map[string]string) func(string) string {
	return func(name string) string { return valueByName[name] }
}

func TestLoadEnvDefaultsToXDGPathsUnderHome(t *testing.T) {
	e, err := LoadEnv(getenvFrom(map[string]string{"HOME": "/home/u"}))
	if err != nil {
		t.Fatal(err)
	}
	if e.ListenAddr != DefaultListenAddr || e.ProvidersPath != "/home/u/.config/loom/providers.json" ||
		e.DBPath != "/home/u/.local/share/loom/loom.db" || e.MediaDir != "/home/u/.local/share/loom/media" {
		t.Errorf("wrong defaults: %+v", e)
	}
}

func TestCheckExposureRefusesNonLoopbackAddressWithoutKey(t *testing.T) {
	for addr, isAllowedWithoutKey := range map[string]bool{
		"127.0.0.1:8488":   true,
		"localhost:8488":   true,
		"[::1]:8488":       true,
		"0.0.0.0:8488":     false,
		":8488":            false,
		"192.168.1.5:8488": false,
	} {
		if err := (Env{ListenAddr: addr}).CheckExposure("", ".env"); (err == nil) != isAllowedWithoutKey {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
	if err := (Env{ListenAddr: "0.0.0.0:8488"}).CheckExposure("k", ".env"); err != nil {
		t.Errorf("a key allows a non-loopback address: %v", err)
	}
}

func TestParseDotenv(t *testing.T) {
	got, err := ParseDotenv([]byte("# comment\n\nA=1\nexport B = two \nC=\"q # not comment\"\nE=v # comment\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"A": "1", "B": "two", "C": "q # not comment", "E": "v"} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
	if _, err := ParseDotenv([]byte("NOEQUALS")); err == nil {
		t.Error("a line without = should be an error")
	}
}

const validProvidersJSON = `{"providers": [{"id": "a", "chat": "http://x", "key_env": "A_KEY", "models": ["m"]}]}`

// The mtime moves forward by hand, so reloads do not depend on filesystem time resolution.
func writeFileAtTick(t *testing.T, path, content string, tick int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	mtime := time.Unix(1_700_000_000+int64(tick), 0)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestStoreReloadsChangedFilesAndKeepsOldConfigurationOnBadOne(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	var logs bytes.Buffer
	processEnv := map[string]string{}
	store := NewStore(path, func(name string) (string, bool) { value, isSet := processEnv[name]; return value, isSet }, slog.New(slog.NewTextHandler(&logs, nil)))

	if err := store.Load(); err != nil || len(store.Catalog().Providers) != 0 {
		t.Fatalf("a missing file should start empty: %v", err)
	}

	writeFileAtTick(t, path, validProvidersJSON, 1)
	writeFileAtTick(t, filepath.Join(dir, ".env"), "A_KEY=from-dotenv\n", 1)
	if !store.Reload() {
		t.Fatal("should load once the file appears")
	}
	if p, _ := store.Catalog().Provider("a"); len(p.Keys) != 1 || p.Keys[0].Value != "from-dotenv" {
		t.Errorf("the key should come from .env, got %+v", p.Keys)
	}

	writeFileAtTick(t, path, `{"providers": [`, 2)
	if store.Reload() {
		t.Error("a bad file should not take effect")
	}
	if _, ok := store.Catalog().Provider("a"); !ok || !strings.Contains(logs.String(), "keeping the old one") {
		t.Errorf("a bad file should keep the old configuration and log it: %s", logs.String())
	}

	processEnv["A_KEY"] = "from-process"
	writeFileAtTick(t, path, validProvidersJSON, 3)
	if !store.Reload() {
		t.Fatal("should reload once fixed")
	}
	if p, _ := store.Catalog().Provider("a"); len(p.Keys) != 1 || p.Keys[0].Value != "from-process" {
		t.Errorf("the process environment should win, got %+v", p.Keys)
	}
}

func TestFirstSaveMakesThePrivateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".config", "loom")
	store := NewStore(filepath.Join(dir, "providers.json"), func(string) (string, bool) { return "", false }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.SetKey("A_KEY", "k"); err != nil {
		t.Fatalf("saving a key: %v", err)
	}
	if _, err := store.Write("none", []byte(validProvidersJSON)); err != nil {
		t.Fatalf("saving providers.json: %v", err)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the directory should be made private: %v %v", fi.Mode(), err)
	}
	if p, ok := store.Catalog().Provider("a"); !ok || p.Keys[0].Value != "k" {
		t.Errorf("both saves should take effect: %+v", p)
	}
}

func TestRecordingAppliesAtOnceAndDefaultsLeaveNoLinesInDotenv(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env"), []byte("# keys\n"), 0o600)
	store := NewStore(filepath.Join(dir, "providers.json"), func(string) (string, bool) { return "", false }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := store.Load(); err != nil || store.Recording() != (Recording{Days: 7}) {
		t.Fatalf("off, 7 days by default: %+v, %v", store.Recording(), err)
	}
	if err := store.SetRecording(Recording{On: true, Days: 3}); err != nil || store.Recording() != (Recording{On: true, Days: 3}) {
		t.Errorf("should apply at once: %+v, %v", store.Recording(), err)
	}
	if dotenv, _ := os.ReadFile(filepath.Join(dir, ".env")); string(dotenv) != "# keys\nLOOM_RECORD_BODIES=1\nLOOM_BODY_DAYS=3\n" {
		t.Errorf(".env: %q", dotenv)
	}
	if err := store.SetRecording(Recording{Days: 0}); err == nil {
		t.Error("0 days should be refused")
	}
	if err := store.SetRecording(Recording{Days: 7}); err != nil || store.Recording() != (Recording{Days: 7}) {
		t.Errorf("back to the defaults: %+v, %v", store.Recording(), err)
	}
	if dotenv, _ := os.ReadFile(filepath.Join(dir, ".env")); string(dotenv) != "# keys\n" {
		t.Errorf("the defaults leave no lines: %q", dotenv)
	}
}

func TestHiddenAgentsAreOneSortedDotenvLineAppliedAtOnce(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env"), []byte("# keys\n"), 0o600)
	store := NewStore(filepath.Join(dir, "providers.json"), func(string) (string, bool) { return "", false }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := store.Load(); err != nil || len(store.HiddenAgents()) != 0 {
		t.Fatalf("none by default: %v, %v", store.HiddenAgents(), err)
	}
	if err := store.SetHiddenAgents([]string{"grok", "codex", "grok"}); err != nil || !store.IsAgentHidden("codex") || !store.IsAgentHidden("grok") || store.IsAgentHidden("pi") {
		t.Errorf("should apply at once: %v, %v", store.HiddenAgents(), err)
	}
	if dotenv, _ := os.ReadFile(filepath.Join(dir, ".env")); string(dotenv) != "# keys\nLOOM_HIDDEN_AGENTS=codex,grok\n" {
		t.Errorf(".env: %q", dotenv)
	}
	if err := store.SetHiddenAgents([]string{"a,b"}); err == nil {
		t.Error("a name with a comma should be refused")
	}
	if err := store.SetHiddenAgents(nil); err != nil || len(store.HiddenAgents()) != 0 {
		t.Errorf("none again: %v, %v", store.HiddenAgents(), err)
	}
	if dotenv, _ := os.ReadFile(filepath.Join(dir, ".env")); string(dotenv) != "# keys\n" {
		t.Errorf("none leaves no line: %q", dotenv)
	}
}

func TestAPIKeyComesFromDotenvNotProcessEnvironment(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env"), []byte("# keys\nLOOM_API_KEY=from-dotenv\n"), 0o600)
	processEnv := func(name string) (string, bool) { return "from-process", name == APIKeyVar }
	store := NewStore(filepath.Join(dir, "providers.json"), processEnv, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := store.Load(); err != nil || store.APIKey() != "from-dotenv" {
		t.Fatalf("the key should come from .env even without providers.json: %q, %v", store.APIKey(), err)
	}
	if err := store.SetAPIKey("sk-loom-new"); err != nil || store.APIKey() != "sk-loom-new" {
		t.Errorf("a new key should apply at once: %q, %v", store.APIKey(), err)
	}
	if err := store.SetAPIKey("has space"); err == nil {
		t.Error("a key with a space should be refused")
	}
	if err := store.SetAPIKey(""); err != nil || store.APIKey() != "" {
		t.Errorf("an empty key should turn authentication off: %q, %v", store.APIKey(), err)
	}
	if dotenv, _ := os.ReadFile(filepath.Join(dir, ".env")); string(dotenv) != "# keys\n" {
		t.Errorf(".env should keep its other lines: %q", dotenv)
	}
}
