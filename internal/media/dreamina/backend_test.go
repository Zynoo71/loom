package dreamina

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

// fakeCLI stands in for dreamina. It logs each invocation's arguments to calls.log and prints <subcommand>.out
// (or, once, <subcommand>.once).
const fakeCLI = `#!/bin/bash
dir="$(dirname "$0")"
echo "$@" >> "$dir/calls.log"
cmd="$1"; shift
if [ -f "$dir/$cmd.once" ]; then cat "$dir/$cmd.once"; rm "$dir/$cmd.once"; exit 0; fi
cat "$dir/$cmd.out"
`

type rig struct {
	t       *testing.T
	dir     string
	backend *Backend
	handler *media.Handler
	db      *store.Store
}

func newRig(t *testing.T, outputs map[string]string) *rig {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "dreamina")
	write := func(name, content string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("dreamina", fakeCLI, 0o755)
	for name, out := range outputs {
		if !strings.Contains(name, ".") {
			name += ".out"
		}
		write(name, out, 0o644)
	}
	catalog, err := provider.Parse([]byte(fmt.Sprintf(`{"providers": [{"id": "dm", "cli": %q,
	  "models": [{"id": "fast", "upstream": "seedance2.0fast", "kind": "video"}, {"id": "5.0", "kind": "image"}]}]}`, cli)), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(dir, "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	backend := New(log)
	backend.imagePollInterval = time.Millisecond
	return &rig{t: t, dir: dir, backend: backend, db: db, handler: &media.Handler{
		Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log,
		Backends: map[provider.Protocol]media.Backend{provider.Dreamina: backend},
	}}
}

// reply is what a call came to: a status, the answer or {"error": {"message"}}, and whether it may have been paid.
type reply struct {
	Code           int
	Body           *bytes.Buffer
	MayHaveCharged bool
}

func replyTo(answer any, err error) (reply, map[string]any) {
	code := http.StatusOK
	if err != nil {
		code, answer = media.StatusOf(err), map[string]any{"error": map[string]any{"message": err.Error()}}
	}
	encoded, _ := json.Marshal(answer)
	var out map[string]any
	_ = json.Unmarshal(encoded, &out)
	return reply{Code: code, Body: bytes.NewBuffer(encoded), MayHaveCharged: media.MayHaveCharged(err)}, out
}

func (r *rig) submit(body string) (reply, map[string]any) {
	taskID, err := r.handler.SubmitVideo(r.t.Context(), "", []byte(body))
	return replyTo(map[string]string{"id": taskID}, err)
}

func (r *rig) generate(body string) (reply, map[string]any) {
	answer, err := r.handler.GenerateImages(r.t.Context(), "", []byte(body))
	return replyTo(json.RawMessage(answer), err)
}

func (r *rig) query(taskID string) (reply, map[string]any) {
	task, err := r.handler.QueryVideo(r.t.Context(), taskID)
	return replyTo(task, err)
}

// calls returns the CLI invocations so far, one line of arguments each.
func (r *rig) calls() []string {
	log, _ := os.ReadFile(filepath.Join(r.dir, "calls.log"))
	return strings.Split(strings.TrimSpace(string(log)), "\n")
}

func TestPickVideoModeFollowsRequestShape(t *testing.T) {
	img := func(role string) media.Reference {
		return media.Reference{URL: "data:image/png;base64,AA==", Role: role}
	}
	cases := []struct {
		req  media.Request
		want string
	}{
		{media.Request{}, text2video},
		{media.Request{Images: []media.Reference{img("")}}, image2video},
		{media.Request{Images: []media.Reference{img("first_frame"), img("last_frame")}}, frames2video},
		{media.Request{Images: []media.Reference{img(""), img("")}}, multimodal2video},
		{media.Request{Images: []media.Reference{img("")}, Audios: []media.Reference{{URL: "x"}}}, multimodal2video},
		{media.Request{Images: []media.Reference{img(""), img("")}, Transitions: []media.Transition{{Prompt: "p"}}}, multiframe2video},
		{media.Request{Mode: "multiframe2video"}, multiframe2video},
	}
	for i, tc := range cases {
		if got, err := pickVideoMode(&tc.req); err != nil || got != tc.want {
			t.Errorf("case %d: %s, %v; want %s", i, got, err, tc.want)
		}
	}
}

func TestVideoSubmitAndQuery(t *testing.T) {
	r := newRig(t, map[string]string{
		"text2video":   `{"submit_id": "sub-1", "gen_status": "querying"}`,
		"list_task":    `[{"submit_id": "sub-1", "commerce_info": {"credit_count": 30}}]`,
		"query_result": `{"submit_id": "sub-1", "gen_status": "success", "result_json": {"videos": [{"video_url": "https://cdn.example/v.mp4?x-signature=s"}]}}`,
	})
	w, out := r.submit(`{"model": "dm/fast", "content": [{"type": "text", "text": "a cat"}], "resolution": "720p", "ratio": "adaptive", "duration": 5}`)
	if w.Code != 200 || out["id"] != "dm~sub-1" {
		t.Fatalf("submit: %d %s", w.Code, w.Body)
	}
	if got := r.calls()[0]; got != "text2video --poll=0 --video_resolution=720p --model_version=seedance2.0fast --prompt=a cat --duration=5" {
		t.Errorf("CLI arguments (adaptive ratio omitted, upstream model name): %s", got)
	}

	w, out = r.query("dm~sub-1")
	if w.Code != 200 || out["Status"] != "succeeded" || asJSON(out["URLs"]) != `["https://cdn.example/v.mp4?x-signature=s"]` {
		t.Fatalf("query: %d %s", w.Code, w.Body)
	}

	r.db.Flush()
	calls, _ := r.db.Recent(t.Context(), 1)
	if c := calls[0]; c.Status != 200 || c.Cost != 30 || c.Currency != "credits" || c.UpstreamProtocol != "dreamina" {
		t.Errorf("the submission should be recorded with its credits: %+v", c)
	}
}

func TestSubmitRejectedByCLI(t *testing.T) {
	r := newRig(t, map[string]string{
		"text2video": `{"submit_id": "sub-2", "gen_status": "fail", "fail_reason": "api error: ret=10001, message=invalid param:duration, duration should >=4 && <=15"}`,
	})
	w, out := r.submit(`{"model": "dm/fast", "content": [{"type": "text", "text": "x"}], "resolution": "720p", "duration": 99}`)
	msg, _ := out["error"].(map[string]any)["message"].(string)
	if w.Code != 400 || !strings.Contains(msg, "duration should >=4") {
		t.Errorf("a value the CLI rejects should be a 400 with its reason: %d %s", w.Code, w.Body)
	}
}

func TestImages(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "png:"+r.URL.Path) }))
	defer cdn.Close()
	r := newRig(t, map[string]string{
		"text2image":   `{"submit_id": "img-1", "gen_status": "querying"}`,
		"list_task":    `[{"submit_id": "img-1", "commerce_info": {"credit_count": 0}}]`,
		"query_result": `{"submit_id": "img-1", "gen_status": "success", "result_json": {"images": [{"image_url": "` + cdn.URL + `/a"}, {"image_url": "` + cdn.URL + `/b"}]}}`,
		// a transient server error while polling must not abort (seen for real: ret=1015)
		"query_result.once": "get_history_by_ids failed: ret=1015, msg=",
	})
	w, out := r.generate(`{"model": "dm/5.0", "prompt": "a cat", "size": "1024x1024", "n": 2}`)
	if w.Code != 200 || asJSON(out["data"]) != `[{"url":"`+cdn.URL+`/a"},{"url":"`+cdn.URL+`/b"}]` {
		t.Fatalf("images: %d %s", w.Code, w.Body)
	}
	if got := r.calls()[0]; got != "text2image --poll=0 --prompt=a cat --model_version=5.0 --resolution_type=2k --width=1024 --height=1024 --generate_num=2" {
		t.Errorf("CLI arguments (1024x1024 goes into the 2k tier): %s", got)
	}

	// b64_json: Loom fetches the images from the CDN.
	r.backend.fetchClient = cdn.Client()
	w, out = r.generate(`{"model": "dm/5.0", "prompt": "a cat", "response_format": "b64_json"}`)
	a, b := base64.StdEncoding.EncodeToString([]byte("png:/a")), base64.StdEncoding.EncodeToString([]byte("png:/b"))
	if w.Code != 200 || asJSON(out["data"]) != `[{"b64_json":"`+a+`"},{"b64_json":"`+b+`"}]` {
		t.Errorf("b64_json: %d %s", w.Code, w.Body)
	}
}

func asJSON(v any) string {
	encoded, _ := json.Marshal(v)
	return string(encoded)
}

func TestInputGates(t *testing.T) {
	r := newRig(t, nil)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("a local address was fetched") }))
	defer local.Close()
	for body, want := range map[string]string{
		`{"model": "dm/fast", "resolution": "720p", "content": [{"type": "image_url", "image_url": {"url": "` + local.URL + `/a.png"}}]}`: "non-public address",
		`{"model": "dm/fast", "resolution": "720p", "watermark": false}`:                                                                  "unsupported field(s): watermark",
		`{"model": "dm/fast", "content": [{"type": "text", "text": "x"}]}`:                                                                "resolution is required",
	} {
		w, out := r.submit(body)
		msg, _ := out["error"].(map[string]any)["message"].(string)
		if w.Code != 400 || !strings.Contains(msg, want) {
			t.Errorf("%s → %d %s, want %q", body, w.Code, w.Body, want)
		}
	}
}

// When the CLI answers a submission with something other than a verdict, the task may already exist and be
// paid for: the caller must not retry.
func TestSubmitWithUnknownOutcomeIsNotRetried(t *testing.T) {
	r := newRig(t, map[string]string{"text2video": "get_history_by_ids failed: ret=1015"})
	w, _ := r.submit(`{"model": "dm/fast", "content": [{"type": "text", "text": "x"}], "resolution": "720p"}`)
	if w.Code != 502 || !w.MayHaveCharged {
		t.Errorf("an unknown submission outcome must tell the caller not to retry: %+v", w)
	}
}

func TestImageFailureAfterSubmitIsNotRetried(t *testing.T) {
	r := newRig(t, map[string]string{
		"text2image":   `{"submit_id": "img-2", "gen_status": "querying"}`,
		"list_task":    `[]`,
		"query_result": `{"submit_id": "img-2", "gen_status": "fail", "fail_reason": "final generation failed"}`,
	})
	w, _ := r.generate(`{"model": "dm/5.0", "prompt": "x"}`)
	if w.Code != 502 || !w.MayHaveCharged {
		t.Errorf("a failure after submit must tell the caller not to retry (it would pay again): %+v", w)
	}
}

func TestModels(t *testing.T) {
	r := newRig(t, map[string]string{
		"text2image":  "Flags:\n      --model_version string     supported values: 4.7, 5.0, 5.0Pro; default: 5.0\n",
		"text2video":  "Flags:\n      --model_version string      supported values: seedance2.0, seedance2.0fast_vip, seedance2.5; default: seedance2.0fast\n",
		"image2video": "Flags:\n      --model_version string      supported values: seedance1.5pro, seedance2.0, seedance2.5\n",
	})
	got, err := Models(t.Context(), filepath.Join(r.dir, "dreamina"))
	want := []vendors.Model{
		{ID: "seedream-4.7", Upstream: "4.7", Kind: "image"}, {ID: "seedream-5.0", Upstream: "5.0", Kind: "image"}, {ID: "seedream-5.0-pro", Upstream: "5.0Pro", Kind: "image"},
		{ID: "seedance-2.0", Upstream: "seedance2.0", Kind: "video"}, {ID: "seedance-2.0-fast-vip", Upstream: "seedance2.0fast_vip", Kind: "video"}, {ID: "seedance-2.5", Upstream: "seedance2.5", Kind: "video"},
		{ID: "seedance-1.5-pro", Upstream: "seedance1.5pro", Kind: "video"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v\n%v", err, got)
	}
}

// OpenAI's size auto is the default, as no size is; the CLI would refuse it as a resolution.
func TestSizeAutoIsTheDefaultTier(t *testing.T) {
	for _, size := range []string{"", "auto"} {
		if args, err := sizeArgs(size, ""); err != nil || !slices.Equal(args, []string{"--resolution_type=2k"}) {
			t.Errorf("%q: %v %v", size, args, err)
		}
	}
}
