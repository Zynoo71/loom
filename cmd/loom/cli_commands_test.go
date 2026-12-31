package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/api"
	"github.com/Zynoo71/loom/internal/client"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/store"
)

type fullCLIRig struct {
	t           *testing.T
	dir         string
	fakeBin     string
	dbPath      string
	gatewayAddr string
	upstreamURL string
	store       *store.Store
	upstream    atomic.Value
}

func newFullCLIRig(t *testing.T) *fullCLIRig {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("NO_COLOR", "1")
	t.Setenv("LOOM_API_KEY", "")
	for _, envVar := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(envVar, t.TempDir())
	}

	dir := t.TempDir()
	fakeBin := t.TempDir()
	fakeClaude := filepath.Join(fakeBin, "claude")
	if err := os.WriteFile(fakeClaude, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin)

	rig := &fullCLIRig{t: t, dir: dir, fakeBin: fakeBin}
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if custom, ok := rig.upstream.Load().(func(http.ResponseWriter, *http.Request)); ok && custom != nil {
			custom(w, r)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			_, _ = io.WriteString(w, `{"data": [{"id": "a"}, {"id": "b"}]}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"stream":true`) || strings.Contains(string(body), `"stream": true`) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think\"}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello \"}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"world\"}}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fakeUpstream.Close)
	rig.upstreamURL = fakeUpstream.URL

	providersPath := filepath.Join(dir, "providers.json")
	if err := os.WriteFile(providersPath, []byte(`{
  "providers": [
    {"id": "ds", "chat": "`+fakeUpstream.URL+`", "anthropic": "`+fakeUpstream.URL+`", "key_env": ["DS_KEY"], "models": ["flash"]},
    {"id": "or", "chat": "`+fakeUpstream.URL+`", "key_env": ["OR_KEY"], "models": ["gpt"]}
  ],
  "aliases": {"fast": "ds/flash"}
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("DS_KEY=sk-ds-1234567890123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	configStore := config.NewStore(providersPath, os.LookupEnv, log)
	if err := configStore.Load(); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "loom.db")
	db, err := store.Open(dbPath, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	gateway := httptest.NewServer(api.New(api.Options{
		APIKey:       configStore.APIKey,
		Catalog:      configStore.Catalog,
		Config:       configStore,
		Store:        db,
		RecordBodies: func() bool { return configStore.Recording().On },
		Version:      "test",
		Log:          log,
	}))
	t.Cleanup(gateway.Close)

	addr := gateway.Listener.Addr().String()
	// Drain any background /limits reader goroutine before gateway.Close and TempDir RemoveAll run (LIFO order).
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _, _ = client.New(addr).Limits(ctx, client.LimitsWait)
	})

	t.Setenv("LOOM_ADDR", addr)
	t.Setenv("LOOM_PROVIDERS", providersPath)
	t.Setenv("LOOM_DB", dbPath)

	rig.dbPath = dbPath
	rig.gatewayAddr = addr
	rig.store = db
	return rig
}

func (r *fullCLIRig) run(args ...string) (int, string) {
	return r.runWith(context.Background(), "", args...)
}

func (r *fullCLIRig) runWith(ctx context.Context, stdinText string, args ...string) (int, string) {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code := runWithIO(ctx, args, strings.NewReader(stdinText), &stdout, &stderr)
	return code, stdout.String() + stderr.String()
}

func (r *fullCLIRig) file(name string) string {
	content, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(content)
}

func TestCLIGlobalFlagsHelpColorAndValidation(t *testing.T) {
	rig := newFullCLIRig(t)
	if code, out := rig.run("--json", "providers"); code != 0 || !strings.Contains(out, `"providers"`) {
		t.Errorf("run(--json providers) = (%d, %q), want (0, JSON with providers)", code, out)
	}
	if code, out := rig.run("--addr", rig.gatewayAddr, "status"); code != 0 || !strings.Contains(out, "Loom test") {
		t.Errorf("run(--addr status) = (%d, %q), want (0, Loom test)", code, out)
	}
	for _, command := range []string{"provider", "limits", "agents", "alias", "price", "calls", "recording", "connect", "env", "run", "ask", "config", "doctor", "watch", "completion", "autostart", "serve"} {
		if code, out := rig.run(command, "--help"); code != 0 || !strings.Contains(out, "usage:") {
			t.Errorf("run(%s --help) = (%d, %q), want (0, usage:)", command, code, out)
		}
	}

	t.Setenv("LOOM_ADDR", "not-host-port")
	if code, out := rig.run("status", "--help"); code != 0 || !strings.Contains(out, "usage:") {
		t.Errorf("run(status --help with bad LOOM_ADDR) = (%d, %q), want (0, usage:)", code, out)
	}
	if code, out := rig.run("--addr", rig.gatewayAddr, "status"); code != 0 || !strings.Contains(out, "Loom test") {
		t.Errorf("run(--addr valid with bad LOOM_ADDR) = (%d, %q), want (0, Loom test)", code, out)
	}
	if code, out := rig.run("--addr", "bad", "status"); code != exitUsage {
		t.Errorf("run(--addr bad) = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("--addr", "127.0.0.1:0", "--json", "serve"); code != exitUsage {
		t.Errorf("run(--json serve) = (%d, %q), want %d", code, out, exitUsage)
	}

	t.Setenv("LOOM_ADDR", rig.gatewayAddr)
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "1")
	if code, out := rig.run("--no-color", "status"); code != 0 || strings.Contains(out, "\x1b") {
		t.Errorf("run(--no-color status with CLICOLOR_FORCE=1) = (%d, %q), want no ANSI escapes", code, out)
	}
	if code, out := rig.run("--no-color", "autostart"); code != 0 || strings.Contains(out, "\x1b") {
		t.Errorf("run(--no-color autostart with CLICOLOR_FORCE=1) = (%d, %q), want no ANSI escapes", code, out)
	}
}

func TestCLILimitsPushAndDisplay(t *testing.T) {
	rig := newFullCLIRig(t)
	if code, out := rig.runWith(context.Background(), "", "limits", "push", "claude-code"); code != exitUsage {
		t.Errorf("limits push empty = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("limits", "--wait", "--fresh"); code != exitUsage {
		t.Errorf("limits --wait --fresh = (%d, %q), want %d", code, out, exitUsage)
	}

	future5h := time.Now().Add(2 * time.Hour).Unix()
	future7d := time.Now().Add(48 * time.Hour).Unix()
	statusline := fmt.Sprintf(`{"model":{"id":"claude-opus"},"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":%d},"seven_day":{"used_percentage":60,"resets_at":%d}}}`, future5h, future7d)
	if code, out := rig.runWith(context.Background(), statusline, "limits", "push", "claude-code"); code != 0 || out != "" {
		t.Fatalf("limits push = (%d, %q), want (0, \"\")", code, out)
	}
	if code, out := rig.run("limits"); code != 0 || !strings.Contains(out, "Claude Code") || !strings.Contains(out, "25%") || !strings.Contains(out, "60%") {
		t.Errorf("limits = (%d, %q), want Claude Code 25%% 60%%", code, out)
	}
	if code, out := rig.run("limits", "--json"); code != 0 || !strings.Contains(out, `"claude-code"`) {
		t.Errorf("limits --json = (%d, %q), want claude-code", code, out)
	}
}

func TestCLIAgentsLifecycleAndValidation(t *testing.T) {
	rig := newFullCLIRig(t)
	if code, out := rig.run("agents"); code != 0 || !strings.Contains(out, "claude-code") || !strings.Contains(out, "pi") {
		t.Fatalf("agents = (%d, %q), want claude-code and pi", code, out)
	}
	if code, out := rig.run("agents", "--json"); code != 0 || !strings.Contains(out, `"installed"`) {
		t.Errorf("agents --json = (%d, %q), want installed list", code, out)
	}
	if code, out := rig.run("agents", "use", "claude-code", "ds/flash", "haiku=ds/flash"); code != 0 || !strings.Contains(out, "ds/flash") {
		t.Fatalf("agents use = (%d, %q), want ds/flash", code, out)
	}
	if code, out := rig.run("agents", "use", "claude-code", "ds/flash", "typo=ds/flash"); code != exitFailure || !strings.Contains(out, "no alias slot") {
		t.Errorf("agents use bad slot = (%d, %q), want (%d, no alias slot)", code, out, exitFailure)
	}
	if code, out := rig.run("agents", "restore", "claude-code"); code != 0 || !strings.Contains(out, "restored") {
		t.Errorf("agents restore = (%d, %q), want restored", code, out)
	}
	if code, out := rig.run("agents", "list", "pi", "on"); code != 0 || !strings.Contains(out, "Loom model") {
		t.Errorf("agents list on = (%d, %q), want Loom model", code, out)
	}
	if code, out := rig.run("agents", "list", "pi", "bad"); code != exitUsage {
		t.Errorf("agents list bad = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("agents", "list", "pi", "off"); code != 0 || !strings.Contains(out, "only its own") {
		t.Errorf("agents list off = (%d, %q), want only its own", code, out)
	}
	if code, out := rig.run("agents", "hide", "grok"); code != 0 || !strings.Contains(out, "hidden: grok") {
		t.Errorf("agents hide = (%d, %q), want hidden: grok", code, out)
	}
	if code, out := rig.run("agents", "show", "unknown-agent"); code != exitFailure || !strings.Contains(out, "unknown coding agent") {
		t.Errorf("agents show unknown = (%d, %q), want (%d, unknown coding agent)", code, out, exitFailure)
	}
	if code, out := rig.run("agents", "show", "--bad"); code != exitUsage {
		t.Errorf("agents show --bad = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("agents", "show", "grok"); code != 0 || !strings.Contains(out, "shown: grok") {
		t.Errorf("agents show = (%d, %q), want shown: grok", code, out)
	}
}

func TestCLIAliasesPricesModelsAndPresets(t *testing.T) {
	rig := newFullCLIRig(t)
	if code, out := rig.run("alias", "--bad"); code != exitUsage {
		t.Errorf("alias --bad = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("alias", "set", "smart", "ds/flash", "or/gpt", "--json"); code != 0 || !strings.Contains(out, `"smart"`) {
		t.Fatalf("alias set --json = (%d, %q), want JSON alias", code, out)
	}
	if code, out := rig.run("alias", "smart"); code != 0 || !strings.Contains(out, "ds/flash") {
		t.Errorf("alias smart = (%d, %q), want ds/flash", code, out)
	}
	if code, out := rig.run("aliases"); code != 0 || !strings.Contains(out, "smart") || !strings.Contains(out, "or/gpt") {
		t.Errorf("aliases = (%d, %q), want smart and or/gpt", code, out)
	}
	if code, out := rig.run("models", "--provider", "ds"); code != 0 || !strings.Contains(out, "  ds/flash") || !strings.Contains(out, "aliases") || !strings.Contains(out, "smart → ds/flash → or/gpt") || strings.Contains(out, "\n  or/gpt") {
		t.Errorf("models --provider ds = (%d, %q), want ds/flash and alias", code, out)
	}
	if code, out := rig.run("models", "video"); code != 0 || !strings.Contains(out, "no matching models") {
		t.Errorf("models video = (%d, %q), want no matching models", code, out)
	}
	if code, out := rig.run("price", "set", "ds/flash", "in=NaN", "out=8"); code != exitUsage {
		t.Errorf("price set NaN = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("price", "set", "ds/flash", "in=2", "out=8", "cache_read=0.5", "currency=CNY", "--json"); code != 0 || !strings.Contains(out, `"CNY"`) {
		t.Fatalf("price set --json = (%d, %q), want JSON price", code, out)
	}
	if code, out := rig.run("price", "ds/flash"); code != 0 || !strings.Contains(out, "¥8.00") {
		t.Errorf("price ds/flash = (%d, %q), want ¥8.00", code, out)
	}
	if code, out := rig.run("prices"); code != 0 || !strings.Contains(out, "ds/flash") || !strings.Contains(out, "¥8.00") {
		t.Errorf("prices = (%d, %q), want ds/flash and ¥8.00", code, out)
	}
	if code, out := rig.run("price", "rm", "ds/flash", "--json"); code != 0 || !strings.Contains(out, `"removed"`) {
		t.Errorf("price rm --json = (%d, %q), want removed", code, out)
	}
	if code, out := rig.run("alias", "rm", "smart", "--json"); code != 0 || !strings.Contains(out, `"removed"`) {
		t.Errorf("alias rm --json = (%d, %q), want removed", code, out)
	}
	if code, out := rig.run("presets"); code != 0 || !strings.Contains(out, "Official") || !strings.Contains(out, "Relays") {
		t.Errorf("presets = (%d, %q), want Official and Relays", code, out)
	}
}

type blockingWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	ready     chan struct{}
	once      sync.Once
	watch     string
	matched   chan struct{}
	matchOnce sync.Once
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	text := w.buf.String()
	if strings.Contains(text, "ds/flash") {
		w.once.Do(func() { close(w.ready) })
	}
	if w.watch != "" && strings.Contains(text, w.watch) {
		w.matchOnce.Do(func() { close(w.matched) })
	}
	return n, err
}

func (w *blockingWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestCLICallsPaginationFilteringUsageAndFollow(t *testing.T) {
	rig := newFullCLIRig(t)
	now := time.Now()
	if err := rig.store.Insert(context.Background(), store.Call{
		Time: now.Add(-2 * time.Minute), Model: "ds/flash", Provider: "ds", UpstreamModel: "flash",
		CallerProtocol: "chat", UpstreamProtocol: "chat", Stream: true, Status: 200,
		Duration: 800 * time.Millisecond, TTFB: 200 * time.Millisecond,
		Usage: store.Usage{In: 100, Out: 40, CacheRead: 20, CacheWrite: 15, Reasoning: 10},
		Cost:  0.01, Currency: "CNY", Priced: true, KeyEnv: "DS_KEY", UserAgent: "claude-cli/2.1.0",
		RequestBody: []byte(`{"model":"ds/flash"}`), ResponseBody: []byte("data: [DONE]\n"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.Insert(context.Background(), store.Call{
		Time: now.Add(-time.Minute), Model: "or/gpt", Provider: "or", UpstreamModel: "gpt",
		CallerProtocol: "chat", UpstreamProtocol: "chat", Status: 502,
		Duration: time.Second, Error: "or: bad gateway", UserAgent: "curl/8.0",
	}); err != nil {
		t.Fatal(err)
	}

	if code, out := rig.run("calls", "--before", "2"); code != 0 || !strings.Contains(out, "ds/flash") || strings.Contains(out, "older:") {
		t.Errorf("calls --before 2 (last page) = (%d, %q), want ds/flash and no bogus older footer", code, out)
	}
	if code, out := rig.run("calls", "--provider", "ds", "-n", "1"); code != 0 || !strings.Contains(out, "ds/flash") || strings.Contains(out, "or/gpt") {
		t.Errorf("calls --provider ds -n 1 = (%d, %q), want ds/flash", code, out)
	}
	if code, out := rig.run("calls", "--errors", "--client", "curl", "--model", "gpt"); code != 0 || !strings.Contains(out, "or/gpt") {
		t.Errorf("calls --errors --client --model = (%d, %q), want or/gpt", code, out)
	}
	if code, out := rig.run("calls", "0"); code != exitUsage {
		t.Errorf("calls 0 = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("calls", "-f", "--before", "2"); code != exitUsage {
		t.Errorf("calls -f --before 2 = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("calls", "1", "--req", "--json"); code != 0 || !strings.Contains(out, `"model": "ds/flash"`) {
		t.Errorf("calls 1 --req --json = (%d, %q), want valid JSON", code, out)
	}
	if code, out := rig.run("calls", "1", "--resp", "--json"); code != 0 {
		t.Errorf("calls 1 --resp --json = (%d, %q), want exit 0 valid JSON", code, out)
	} else {
		var bodyEnvelope struct {
			Body string `json:"body"`
		}
		if json.Unmarshal([]byte(out), &bodyEnvelope) != nil || !strings.Contains(bodyEnvelope.Body, "[DONE]") {
			t.Errorf("calls 1 --resp --json = %q, want JSON envelope", out)
		}
	}
	if code, out := rig.run("calls", "2", "--req"); code != exitFailure {
		t.Errorf("calls 2 --req (unrecorded) = (%d, %q), want %d", code, out, exitFailure)
	}

	if code, out := rig.run("usage", "--cache", "--provider", "ds"); code != 0 || !strings.Contains(out, "Cache") || !strings.Contains(out, "ds/flash") {
		t.Errorf("usage --cache --provider ds = (%d, %q), want Cache and ds/flash", code, out)
	}
	if code, out := rig.run("usage", "--provider", "none"); code != 0 || !strings.Contains(out, "no matching calls") || strings.Contains(out, "tokens by") {
		t.Errorf("usage --provider none = (%d, %q), want no matching calls and no chart", code, out)
	}
	if code, out := rig.run("usage", "--provider", "ds", "--json"); code != 0 || strings.Contains(out, `"or/gpt"`) {
		t.Errorf("usage --provider ds --json = (%d, %q), want filtered JSON", code, out)
	}
	if code, out := rig.run("usage", "--direct", "--provider", "ds"); code != exitUsage {
		t.Errorf("usage --direct --provider = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("usage", "--provider", "ds", "--agent", "claude"); code != exitUsage {
		t.Errorf("usage --provider --agent = (%d, %q), want %d", code, out, exitUsage)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outWriter := &blockingWriter{ready: make(chan struct{}), watch: "Codex", matched: make(chan struct{})}
	var errBuf bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runWithIO(ctx, []string{"calls", "-f", "--provider", "ds"}, strings.NewReader(""), outWriter, &errBuf)
	}()

	select {
	case <-outWriter.ready:
	case code := <-done:
		t.Fatalf("calls -f exited early = (%d, %q)", code, errBuf.String())
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatalf("calls -f initial output timeout: %q", outWriter.String())
	}
	if err := rig.store.Insert(context.Background(), store.Call{
		Time: time.Now(), Model: "ds/flash", Provider: "ds", UpstreamModel: "flash",
		CallerProtocol: "chat", UpstreamProtocol: "chat", Status: 200,
		Duration: 100 * time.Millisecond, UserAgent: "codex_cli/1.0",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-outWriter.matched:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatalf("calls -f did not receive new call; got %q", outWriter.String())
	}
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("calls -f exit code = %d (%s), want 0", code, errBuf.String())
	}
}

func TestCLIHealthTestAllRecordingAPIKeyAndProviderEdits(t *testing.T) {
	rig := newFullCLIRig(t)
	if code, out := rig.run("health"); code != 0 || !strings.Contains(out, "provider") || !strings.Contains(out, "success") {
		t.Errorf("health = (%d, %q), want provider and success columns", code, out)
	}
	if code, out := rig.run("test", "--all"); code != exitFailure || !strings.Contains(out, "ds") || !strings.Contains(out, "or") {
		t.Errorf("test --all = (%d, %q), want (%d, ds and or)", code, out, exitFailure)
	}
	if code, out := rig.run("test", "--all", "--json"); code != exitFailure || !json.Valid([]byte(out)) {
		t.Errorf("test --all --json = (%d, %q), want (%d, valid JSON)", code, out, exitFailure)
	}
	if code, out := rig.run("test", "ds", "--json"); code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, "\n  ") {
		t.Errorf("test ds --json = (%d, %q), want (0, indented valid JSON)", code, out)
	}
	if code, out := rig.run("recording", "on", "14"); code != 0 || !strings.Contains(out, "14 days") {
		t.Errorf("recording on = (%d, %q), want 14 days", code, out)
	}
	if code, out := rig.run("recording", "days", "0"); code != exitUsage {
		t.Errorf("recording days 0 = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("recording", "off"); code != 0 || !strings.Contains(out, "off") {
		t.Errorf("recording off = (%d, %q), want off", code, out)
	}

	if code, out := rig.runWith(context.Background(), "sk-custom-api-key\n", "api-key", "set", "-", "--json"); code != 0 || !strings.Contains(out, `"sk-custom-api-key"`) {
		t.Errorf("api-key set - --json = (%d, %q), want JSON key", code, out)
	}
	if code, out := rig.run("api-key", "off", "--json"); code != 0 || !strings.Contains(out, `"key": ""`) {
		t.Errorf("api-key off --json = (%d, %q), want empty JSON key", code, out)
	}

	if code, out := rig.run("provider", "add", "Invalid ID", "chat=http://127.0.0.1:1", "key=sk-bad", "models=m1"); code != exitFailure {
		t.Errorf("provider add bad id = (%d, %q), want %d", code, out, exitFailure)
	}
	if strings.Contains(rig.file(".env"), "sk-bad") {
		t.Errorf(".env leaked key on invalid custom ID: %s", rig.file(".env"))
	}

	if code, out := rig.runWith(context.Background(), "sk-kimi-1234567890123456\n", "provider", "add", "kimi-code", "key=-"); code != 0 || !strings.Contains(out, "1 model") {
		t.Fatalf("provider add kimi-code = (%d, %q), want 1 model", code, out)
	}
	if code, out := rig.run("provider", "set", "ds", "name=DeepSeek Main", "headers=HTTP-Referer=https://example.com", "headers=X-Custom:abc"); code != 0 {
		t.Fatalf("provider set = (%d, %q), want 0", code, out)
	}
	if conf := rig.file("providers.json"); !strings.Contains(conf, `"HTTP-Referer": "https://example.com"`) || !strings.Contains(conf, `"X-Custom": "abc"`) {
		t.Errorf("providers.json headers = %s, want both headers with intact URL", conf)
	}

	if code, out := rig.runWith(context.Background(), "sk-k1\nsk-k2\nsk-k3\n", "provider", "key", "ds", "-", "-", "-"); code != 0 {
		t.Fatalf("provider key multi stdin = (%d, %q), want 0", code, out)
	}
	if code, out := rig.run("provider", "key", "rm", "ds", "2"); code != 0 {
		t.Fatalf("provider key rm middle slot = (%d, %q), want 0", code, out)
	}
	if code, out := rig.run("provider", "key", "ds", "sk-a", "sk-b", "sk-c"); code != 0 {
		t.Fatalf("provider key re-add after middle rm = (%d, %q), want 0", code, out)
	}
	if code, out := rig.run("provider", "add", "shared", "chat="+rig.upstreamURL, "key_env=DS_KEY", "models=m"); code != 0 {
		t.Fatalf("provider add shared key_env = (%d, %q), want 0", code, out)
	}
	if code, out := rig.run("provider", "key", "rm", "shared", "DS_KEY"); code != 0 {
		t.Fatalf("provider key rm shared = (%d, %q), want 0", code, out)
	}
	if !strings.Contains(rig.file(".env"), "DS_KEY=") {
		t.Errorf(".env deleted shared DS_KEY: %s", rig.file(".env"))
	}
	if code, out := rig.run("provider", "rm", "ds"); code != exitFailure {
		t.Errorf("provider rm referenced by alias without --force = (%d, %q), want %d", code, out, exitFailure)
	}
	if code, out := rig.run("provider", "rename", "ds", "ds"); code != exitFailure {
		t.Errorf("provider rename same = (%d, %q), want %d", code, out, exitFailure)
	}
	if code, out := rig.run("provider", "rename", "ds", "deepseek"); code != 0 {
		t.Fatalf("provider rename = (%d, %q), want 0", code, out)
	}
	if code, out := rig.run("provider", "move", "deepseek", "bottom"); code != 0 {
		t.Fatalf("provider move = (%d, %q), want 0", code, out)
	}
	if code, out := rig.run("provider", "rm", "deepseek", "--force"); code != 0 {
		t.Fatalf("provider rm --force = (%d, %q), want 0", code, out)
	}
	if conf := rig.file("providers.json"); strings.Contains(conf, `"deepseek"`) || strings.Contains(conf, `"fast"`) {
		t.Errorf("providers.json after rm --force = %s, want deepseek and fast removed", conf)
	}
}

func TestCLIConnectEnvRunAskConfigDoctorWatchAndCompletion(t *testing.T) {
	rig := newFullCLIRig(t)
	if code, out := rig.run("connect", "fast", "--format", "anthropic"); code != 0 || !strings.Contains(out, "from anthropic import Anthropic") || !strings.Contains(out, `model="fast"`) {
		t.Errorf("connect fast = (%d, %q), want anthropic snippet", code, out)
	}
	if code, out := rig.run("connect", "fast", "--all", "--format", "curl"); code != exitUsage {
		t.Errorf("connect --all --format = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("env", "ds/flash", "--fish"); code != 0 || !strings.Contains(out, "set -gx -- OPENAI_MODEL ds/flash") {
		t.Errorf("env --fish = (%d, %q), want set -gx -- OPENAI_MODEL ds/flash", code, out)
	}
	if code, out := rig.run("run", "ds/flash", "--", "/bin/sh", "-c", `printf "%s" "$OPENAI_MODEL"`); code != 0 || out != "ds/flash" {
		t.Errorf("run ds/flash = (%d, %q), want (0, ds/flash)", code, out)
	}
	if code, out := rig.run("run", "ds/flash", "--", "/bin/sh", "-c", "exit 7"); code != 7 {
		t.Errorf("run child exit 7 = (%d, %q), want 7", code, out)
	}
	if code, out := rig.run("run", "or/gpt", "--", "claude"); code != exitFailure || !strings.Contains(out, "does not speak anthropic") {
		t.Errorf("run chat-only -- claude = (%d, %q), want (%d, does not speak anthropic)", code, out, exitFailure)
	}

	if code, out := rig.run("ask", "ds/flash", "--reasoning", "--stats", "hi"); code != 0 || !strings.Contains(out, "think") || !strings.Contains(out, "hello world") || !strings.Contains(out, "in 10") {
		t.Errorf("ask stream = (%d, %q), want think, hello world, stats", code, out)
	}
	if code, out := rig.run("ask", "ds/flash", "--no-stream", "hi"); code != 0 || strings.TrimSpace(out) != "ok" {
		t.Errorf("ask --no-stream = (%d, %q), want (0, ok)", code, out)
	}
	if code, out := rig.run("ask", "ds/flash", "--json", "hi"); code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, `"ok"`) {
		t.Errorf("ask --json = (%d, %q), want valid JSON response", code, out)
	}
	rig.upstream.Store(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"error":{"message":"stream unsupported"},"choices":[]}`)
	})
	if code, out := rig.run("ask", "ds/flash", "explain", "--json", "flags"); code != exitFailure || !strings.Contains(out, "stream unsupported") {
		t.Errorf("ask non-SSE error payload = (%d, %q), want (%d, stream unsupported)", code, out, exitFailure)
	}
	rig.upstream.Store((func(http.ResponseWriter, *http.Request))(nil))

	if code, out := rig.run("config", "path"); code != 0 || !strings.Contains(out, "providers.json") {
		t.Errorf("config path = (%d, %q), want providers.json", code, out)
	}
	if code, out := rig.run("config", "show"); code != 0 || !strings.Contains(out, `"providers"`) {
		t.Errorf("config show = (%d, %q), want providers JSON", code, out)
	}
	if code, out := rig.run("config", "warnings"); code != 0 || !strings.Contains(out, "OR_KEY") {
		t.Errorf("config warnings = (%d, %q), want OR_KEY", code, out)
	}
	if code, out := rig.run("config", "validate"); code != 0 || !strings.Contains(out, "is valid") {
		t.Errorf("config validate = (%d, %q), want is valid", code, out)
	}
	if code, out := rig.run("config", "validate", "--bad"); code != exitUsage {
		t.Errorf("config validate --bad = (%d, %q), want %d", code, out, exitUsage)
	}
	badPath := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"providers": [{"id": "x"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := rig.run("config", "validate", badPath); code != exitFailure || !strings.Contains(out, "is invalid") {
		t.Errorf("config validate bad = (%d, %q), want (%d, is invalid)", code, out, exitFailure)
	}
	editorScript := filepath.Join(t.TempDir(), "edit.sh")
	if err := os.WriteFile(editorScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", editorScript+" --ignored-flag")
	if code, out := rig.run("config", "edit"); code != 0 || !strings.Contains(out, "no changes") {
		t.Errorf("config edit = (%d, %q), want (0, no changes)", code, out)
	}

	saveEditor := filepath.Join(t.TempDir(), "save-edit.sh")
	editedConfig := `{\n  "providers": [\n    {"id": "ds", "name": "DS Edited", "chat": "` + rig.upstreamURL + `", "anthropic": "` + rig.upstreamURL + `", "key_env": ["DS_KEY"], "models": ["flash"]}\n  ],\n  "aliases": {"fast": "ds/flash"}\n}\n`
	if err := os.WriteFile(saveEditor, []byte("#!/bin/sh\nprintf '%b' '"+editedConfig+"' > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", saveEditor)
	if code, out := rig.run("config", "edit"); code != 0 || !strings.Contains(out, "configuration saved") {
		t.Errorf("config edit save = (%d, %q), want (0, configuration saved)", code, out)
	}
	if !strings.Contains(rig.file("providers.json"), `"DS Edited"`) {
		t.Errorf("providers.json after config edit = %s, want DS Edited", rig.file("providers.json"))
	}
	if code, out := rig.run("provider", "or"); code != exitFailure {
		t.Errorf("provider or after config edit removal = (%d, %q), want %d", code, out, exitFailure)
	}

	badEditor := filepath.Join(t.TempDir(), "bad-edit.sh")
	if err := os.WriteFile(badEditor, []byte("#!/bin/sh\nprintf '{broken' > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", badEditor)
	if code, out := rig.run("config", "edit"); code != exitFailure || !strings.Contains(out, "draft kept at") {
		t.Errorf("config edit invalid JSON = (%d, %q), want (%d, draft kept at)", code, out, exitFailure)
	} else if _, after, ok := strings.Cut(out, "draft kept at "); ok {
		draftPath := strings.TrimSuffix(strings.TrimSpace(after), ")")
		_ = os.Remove(draftPath)
	}

	// Preserve broken JSON on disk instead of wiping with empty {"providers": []}.
	savedProviders := rig.file("providers.json")
	if err := os.WriteFile(filepath.Join(rig.dir, "providers.json"), []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", editorScript)
	if code, out := rig.run("config", "edit"); code != 0 || !strings.Contains(out, "no changes") {
		t.Errorf("config edit with broken JSON on disk = (%d, %q), want (0, no changes)", code, out)
	}
	if onDisk := rig.file("providers.json"); onDisk != "{not valid json" {
		t.Errorf("providers.json on disk after no-op edit = %q, want original broken text preserved", onDisk)
	}
	if code, out := rig.run("provider", "ds"); code != exitFailure {
		t.Errorf("provider ds with broken JSON on disk = (%d, %q), want clean exit 1 no panic", code, out)
	}
	if code, out := rig.run("doctor", "--json"); code != exitFailure {
		t.Errorf("doctor with broken providers.json = (%d, %q), want %d", code, out, exitFailure)
	}
	if err := os.WriteFile(filepath.Join(rig.dir, "providers.json"), []byte(savedProviders), 0o644); err != nil {
		t.Fatal(err)
	}

	if code, out := rig.run("doctor", "--json"); code != 0 {
		t.Errorf("doctor --json = (%d, %q), want 0", code, out)
	} else {
		var doctorOut struct {
			Checks []doctorCheck `json:"checks"`
		}
		if json.Unmarshal([]byte(out), &doctorOut) != nil || len(doctorOut.Checks) < 4 {
			t.Errorf("doctor --json decode = %q, want >= 4 checks", out)
		}
	}
	if code, out := rig.run("doctor"); code != 0 || !strings.Contains(out, "gateway") || !strings.Contains(out, "database") {
		t.Errorf("doctor = (%d, %q), want gateway and database", code, out)
	}
	if _, ok := unpricedDirectCheck(store.Report{}); ok {
		t.Error("empty report should produce no pricing warning")
	}
	if check, ok := unpricedDirectCheck(store.Report{Direct: []store.Group{{
		Agent:  "antigravity",
		Models: []store.Group{{Name: "gemini-mystery", Totals: store.Totals{Unpriced: 12}}},
	}}}); !ok || check.Status != "warn" || !strings.Contains(check.Detail, "antigravity/gemini-mystery (12)") {
		t.Errorf("unpricedDirectCheck = (%+v, %v), want warn with model", check, ok)
	}

	if code, out := rig.run("watch", "--json"); code != exitUsage {
		t.Errorf("watch --json = (%d, %q), want %d", code, out, exitUsage)
	}
	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	watchOut := &blockingWriter{ready: make(chan struct{}), watch: "Loom test", matched: make(chan struct{})}
	var watchErr bytes.Buffer
	watchDone := make(chan int, 1)
	go func() {
		watchDone <- runWithIO(watchCtx, []string{"watch", "--no-clear", "--interval=1"}, strings.NewReader(""), watchOut, &watchErr)
	}()
	select {
	case <-watchOut.matched:
		cancelWatch()
	case <-time.After(3 * time.Second):
		cancelWatch()
		t.Fatalf("watch initial frame timeout: %q", watchOut.String())
	}
	if code := <-watchDone; code != 0 {
		t.Errorf("watch exit code = %d (%s), want 0", code, watchErr.String())
	}

	for _, shell := range []string{"zsh", "bash", "fish"} {
		code, out := rig.run("completion", shell)
		if code != 0 || !strings.Contains(out, "__complete") {
			t.Errorf("completion %s = (%d, %q), want __complete script", shell, code, out)
			continue
		}
		if shell == "zsh" || shell == "bash" {
			if syntaxErr := exec.Command("/bin/"+shell, "-n", "-c", out).Run(); syntaxErr != nil {
				t.Errorf("%s -n failed: %v", shell, syntaxErr)
			}
		}
	}
	if code, out := rig.run("completion", "pwsh"); code != exitUsage {
		t.Errorf("completion pwsh = (%d, %q), want %d", code, out, exitUsage)
	}
	if code, out := rig.run("__complete", "--addr", ""); code != 0 || out != "" {
		t.Errorf("__complete --addr '' = (%d, %q), want (0, empty)", code, out)
	}
	if code, out := rig.run("__complete", "--addr", rig.gatewayAddr, "provider", "set", ""); code != 0 || !strings.Contains(out, "ds") {
		t.Errorf("__complete provider set = (%d, %q), want ds", code, out)
	}
	if code, out := rig.run("__complete", "models", ""); code != 0 || strings.Contains(out, "or\n") || !strings.Contains(out, "--provider") {
		t.Errorf("__complete models '' = (%d, %q), want kinds/--provider without raw provider IDs", code, out)
	}
	if code, out := rig.run("__complete", "models", "--provider", ""); code != 0 || !strings.Contains(out, "ds") {
		t.Errorf("__complete models --provider '' = (%d, %q), want ds", code, out)
	}
	if code, out := rig.run("__complete", "connect", ""); code != 0 || !strings.Contains(out, "ds/flash") || !strings.Contains(out, "fast") {
		t.Errorf("__complete connect = (%d, %q), want ds/flash and fast", code, out)
	}
}
