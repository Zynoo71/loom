package dreamina

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// fakeJimeng stands in for jimeng-novel as fakeCLI does for dreamina: a command of two words (canvas list)
// prints <first>-<second>.out; a missing file is an error envelope and a non-zero exit, as the CLI's are.
const fakeJimeng = `#!/bin/bash
dir="$(dirname "$0")"
echo "$@" >> "$dir/calls.log"
cmd="$1"
case "$cmd" in canvas|credit|model) cmd="$1-$2";; esac
echo "space notice" >&2
if [ -f "$dir/$cmd.once" ]; then cat "$dir/$cmd.once"; rm "$dir/$cmd.once"; exit 0; fi
if [ -f "$dir/$cmd.fail" ]; then cat "$dir/$cmd.fail"; exit 2; fi
cat "$dir/$cmd.out"
`

// jimengRig is a rig whose provider's cli is a fake jimeng-novel, with Loom's canvas there already.
func jimengRig(t *testing.T, outputs map[string]string) *rig {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, JimengCommand)
	files := map[string]string{"canvas-list.out": `{"status":"success","data":{"items":[{"name":"Other","projectId":"1"},{"name":"Loom","projectId":"77"}]}}`}
	for name, out := range outputs {
		if !strings.Contains(name, ".") {
			name += ".out"
		}
		files[name] = out
	}
	if err := os.WriteFile(cli, []byte(fakeJimeng), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, out := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := provider.Parse([]byte(fmt.Sprintf(`{"providers": [{"id": "dm", "cli": %q,
	  "models": [{"id": "fast", "upstream": "seedance2.0fast_vip", "kind": "video"}, {"id": "5.0", "kind": "image"}]}]}`, cli)), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(dir, "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); jimengCLI(cli).forgetCanvas() })
	backend := New(log)
	backend.imagePollInterval = time.Millisecond
	return &rig{t: t, dir: dir, backend: backend, db: db, handler: &media.Handler{
		Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log,
		Backends: map[provider.Protocol]media.Backend{provider.Dreamina: backend},
	}}
}

const jimengSubmitted = `{"status":"success","data":{"thread_id":"canvas_thread_9","run_id":"run-1","submissionStatus":"submitted"},"error":null}`

func TestJimengVideo(t *testing.T) {
	r := jimengRig(t, map[string]string{
		"generate-video":    jimengSubmitted,
		"query-result.once": `{"status":"running","data":{"status":"running","completed":false,"credits":{"deducted":0,"preDeducted":20},"videos":[]}}`,
		"query-result":      `{"status":"success","data":{"status":"succeeded","completed":true,"credits":{"deducted":20},"videos":[{"download_url":"https://cdn.example/v.mp4"}]}}`,
	})
	w, out := r.submit(`{"model": "dm/fast", "content": [{"type": "text", "text": "a cat"}], "resolution": "480p", "ratio": "adaptive", "duration": 4}`)
	if w.Code != 200 || out["id"] != "dm~jn.canvas_thread_9.run-1" {
		t.Fatalf("submit: %d %s", w.Code, w.Body)
	}
	calls := r.calls()
	if calls[0] != "canvas list --limit 100 -j --full" {
		t.Errorf("first, the canvas is looked for: %s", calls[0])
	}
	// On Loom's canvas, the model by jimeng-novel's key for it, the adaptive ratio left out.
	if want := "generate-video --project-id 77 --model seedance2.0_fast_vision --prompt a cat --duration 4 --resolution 480p -j --full"; calls[1] != want {
		t.Errorf("submit:\n got %s\nwant %s", calls[1], want)
	}
	r.db.Flush()
	if c, _ := r.db.Recent(t.Context(), 1); len(c) != 1 || c[0].Cost != 20 {
		t.Errorf("the call costs what is held for the task: %+v", c)
	}

	w, out = r.query("dm~jn.canvas_thread_9.run-1")
	if w.Code != 200 || out["Status"] != "succeeded" || asJSON(out["URLs"]) != `["https://cdn.example/v.mp4"]` {
		t.Fatalf("query: %d %s", w.Code, w.Body)
	}
	if got := r.calls(); got[len(got)-1] != "query-result --thread-id canvas_thread_9 --run-id run-1 -j --full" {
		t.Errorf("query: %s", got[len(got)-1])
	}
}

// A first frame is set on a canvas node, which the one-off command cannot do: refused, not sent as a reference.
func TestJimengVideoRefuses(t *testing.T) {
	r := jimengRig(t, nil)
	for name, body := range map[string]string{
		"one image, the first frame": `{"model": "dm/fast", "content": [{"type": "image_url", "image_url": {"url": "data:image/png;base64,AA=="}}]}`,
		"first_frame":                `{"model": "dm/fast", "content": [{"type": "image_url", "role": "first_frame", "image_url": {"url": "data:image/png;base64,AA=="}}]}`,
		"mode":                       `{"model": "dm/fast", "mode": "frames2video", "content": [{"type": "text", "text": "x"}]}`,
	} {
		w, _ := r.submit(body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "jimeng-novel") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if _, err := os.Stat(filepath.Join(r.dir, "calls.log")); err == nil {
		t.Errorf("nothing is run for a request refused: %v", r.calls())
	}
}

func TestJimengImages(t *testing.T) {
	r := jimengRig(t, map[string]string{
		"generate-image":    jimengSubmitted,
		"query-result.once": `{"status":"running","data":{"status":"running","completed":false,"images":[]}}`,
		"query-result":      `{"status":"success","data":{"status":"succeeded","completed":true,"credits":{"deducted":3},"images":[{"download_url":"https://cdn.example/a.png"}]}}`,
	})
	w, out := r.generate(`{"model": "dm/5.0", "prompt": "a boat", "size": "2k", "n": 2}`)
	data, _ := out["data"].([]any)
	if w.Code != 200 || len(data) != 1 || data[0].(map[string]any)["url"] != "https://cdn.example/a.png" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if want := "generate-image --project-id 77 --model seedream_5.0 --prompt a boat --resolution 2K --generate-image-count 2 -j --full"; r.calls()[1] != want {
		t.Errorf("submit:\n got %s\nwant %s", r.calls()[1], want)
	}
	r.db.Flush()
	if c, _ := r.db.Recent(t.Context(), 1); len(c) != 1 || c[0].Cost != 3 {
		t.Errorf("the call costs what was taken: %+v", c)
	}

	w, _ = r.generate(`{"model": "dm/5.0", "prompt": "a boat", "size": "1024x1024"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "width x height") {
		t.Errorf("a width x height: %d %s", w.Code, w.Body)
	}
}

// What the CLI refuses is the caller's to fix; a canvas gone is made again; anything else must not be retried
// unless the CLI says nothing was submitted.
func TestJimengSubmitFailures(t *testing.T) {
	r := jimengRig(t, map[string]string{
		"generate-image.fail": `{"status":"error","error":{"code":"INVALID_ARGUMENT","message":"unknown or disabled model \"4.7\"; use model list","submitted":false}}`,
	})
	w, _ := r.generate(`{"model": "dm/5.0", "prompt": "x"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "unknown or disabled model") {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}

	r = jimengRig(t, map[string]string{
		"generate-image.once": `{"status":"error","error":{"code":"TARGET_NOT_FOUND","message":"project not found or inaccessible","submitted":null}}`,
		"generate-image":      jimengSubmitted,
		"canvas-create":       `{"status":"success","data":{"name":"Loom","projectId":"88"}}`,
		"query-result":        `{"status":"success","data":{"status":"succeeded","completed":true,"images":[{"download_url":"https://cdn.example/a.png"}]}}`,
	})
	os.WriteFile(filepath.Join(r.dir, "canvas-list.once"), []byte(`{"status":"success","data":{"items":[{"name":"Loom","projectId":"77"}]}}`), 0o644)
	os.WriteFile(filepath.Join(r.dir, "canvas-list.out"), []byte(`{"status":"success","data":{"items":[]}}`), 0o644)
	if w, _ := r.generate(`{"model": "dm/5.0", "prompt": "x"}`); w.Code != 200 {
		t.Fatalf("a canvas gone: %d %s", w.Code, w.Body)
	}
	calls := strings.Join(r.calls(), "\n")
	if !strings.Contains(calls, "canvas create --name Loom") || !strings.Contains(calls, "generate-image --project-id 88") {
		t.Errorf("the canvas is made again and used:\n%s", calls)
	}
}

func TestJimengModelsAndStatus(t *testing.T) {
	r := jimengRig(t, map[string]string{
		"model-list": `{"status":"success","data":{"models":[{"modelId":"seedream_5.0_pro","kind":"image"},{"modelId":"Seedance_2.0_mini","kind":"video"},{"modelId":"seed_audio","kind":"audio"}]}}`,
		"status":     `{"logged_in":true,"expires_at":"2026-11-18T16:26:50+08:00"}`,
		"credit-get": `{"status":"success","data":{"balance":15024,"unit":"credit"}}`,
		"version":    `jimeng-novel 1.0.7 (a5bfaba)`,
	})
	cli := filepath.Join(r.dir, JimengCommand)
	models, err := Models(context.Background(), cli)
	if err != nil || len(models) != 2 {
		t.Fatalf("%v %v", models, err)
	}
	// One both CLIs have keeps the Dreamina CLI's names; the other its own key.
	if m := models[0]; m.ID != "seedream-5.0-pro" || m.Upstream != "5.0Pro" || m.Kind != "image" {
		t.Errorf("shared: %+v", m)
	}
	if m := models[1]; m.ID != "seedance-2.0-mini" || m.Upstream != "Seedance_2.0_mini" || m.Kind != "video" {
		t.Errorf("its own: %+v", m)
	}
	if s := CheckStatus(context.Background(), cli); !s.LoggedIn || s.Credits != 15024 || s.Version != "1.0.7" || s.Tool != JimengCommand {
		t.Errorf("%+v", s)
	}
}

// The preset's command stands for whichever CLI this machine has: the one installed; of two, the one logged in.
func TestPickCLIPrefersInstalledThenLoggedIn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	put := func(name, script string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	t.Cleanup(func() { presetCLI = detection{} })
	look := func() bool {
		presetCLI = detection{}
		_, jimeng := pickCLI(ctx, provider.DreaminaCommand).(jimengCLI)
		return jimeng
	}

	if look() {
		t.Errorf("neither: the Dreamina CLI, whose error says so")
	}
	put(JimengCommand, `echo '{"logged_in":true}'`)
	if !look() {
		t.Errorf("jimeng-novel alone")
	}
	put("dreamina", `echo '请先登录'`)
	if !look() {
		t.Errorf("both, the Dreamina CLI logged out")
	}
	put("dreamina", `echo '{"total_credit": 5}'`)
	if look() {
		t.Errorf("both logged in: the Dreamina CLI first")
	}
	presetCLI = detection{cli: jimengCLI(JimengCommand)} // used last, looked at again
	if _, ok := pickCLI(ctx, provider.DreaminaCommand).(jimengCLI); !ok {
		t.Errorf("both logged in: the one used last stays")
	}
	if got := pickCLI(ctx, "/opt/dreamina"); got != dreaminaCLI("/opt/dreamina") {
		t.Errorf("a command of its user's own is used as written: %+v", got)
	}
	if got := pickCLI(ctx, "/opt/jimeng-novel"); got != jimengCLI("/opt/jimeng-novel") {
		t.Errorf("jimeng-novel by its name: %+v", got)
	}
	// A task is asked after where it was submitted, whichever is in use now.
	if got := cliThatSubmitted(ctx, "/opt/dreamina", "jn.t.r"); got != jimengCLI(JimengCommand) {
		t.Errorf("a jimeng-novel task: %+v", got)
	}
	if got := cliThatSubmitted(ctx, "/opt/jimeng-novel", "6ad63992"); got != dreaminaCLI(provider.DreaminaCommand) {
		t.Errorf("a Dreamina task: %+v", got)
	}
}
