package media

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

func TestArkRelay(t *testing.T) {
	var got map[string]any
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("auth header: %q", r.Header.Get("Authorization"))
		}
		got = nil
		json.NewDecoder(r.Body).Decode(&got)
		switch {
		case r.URL.Path == "/v3/images/generations" && got["size"] == "1x1":
			w.WriteHeader(400)
			io.WriteString(w, `{"error": {"code": "InvalidParameter", "message": "size is not valid"}}`)
		case r.URL.Path == "/v3/images/generations":
			io.WriteString(w, `{"model": "up-img", "data": [{"url": "https://cdn/x.jpeg"}], "usage": {"generated_images": 1, "output_tokens": 16384}}`)
		case r.URL.Path == "/v3/contents/generations/tasks":
			io.WriteString(w, `{"id": "cgt-1"}`)
		case r.URL.Path == "/v3/contents/generations/tasks/cgt-1":
			io.WriteString(w, `{"id": "cgt-1", "status": "succeeded", "content": {"video_url": "https://cdn/v.mp4"}, "usage": {"completion_tokens": 100000}}`)
		default:
			t.Errorf("unexpected upstream call %s", r.URL.Path)
		}
	}))
	defer fakeUpstream.Close()

	catalog, err := provider.Parse([]byte(fmt.Sprintf(`{"providers": [{"id": "ark", "ark": "%s/v3", "key_env": "K",
	  "models": [{"id": "img", "upstream": "up-img", "kind": "image"}, {"id": "vid", "upstream": "up-vid", "kind": "video"}]}],
	  "prices": {"ark/vid": {"unit": "mtok", "in": 0, "out": 46, "currency": "CNY"}}}`, fakeUpstream.URL)),
		func(string) (string, bool) { return "k", true })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log, RecordBodies: func() bool { return true }}
	generate := func(body string) (int, map[string]any) {
		return outcome(handler.GenerateImages(t.Context(), "", []byte(body)))
	}
	message := func(out map[string]any) string { m, _ := out["error"].(map[string]any)["message"].(string); return m }

	code, out := generate(`{"model": "ark/img", "prompt": "a cat", "watermark": false}`)
	if code != 200 || got["model"] != "up-img" || got["watermark"] != false || out["data"] == nil {
		t.Fatalf("images: %d %v, upstream got %v", code, out, got)
	}

	// What OpenAI's requests say that is Ark's default goes: n: 1, and size: auto, which Ark refuses.
	code, out = generate(`{"model": "ark/img", "prompt": "a cat", "n": 1, "size": "auto"}`)
	if _, n := got["n"]; code != 200 || n || got["size"] != nil {
		t.Errorf("n: 1 and size: auto: %d %v, upstream got %v", code, out, got)
	}

	// Ark silently ignores unknown fields, so Loom must reject them, and name Dreamina extensions as such.
	for body, want := range map[string]string{
		`{"model": "ark/img", "prompt": "x", "bogus": 1}`:     "unsupported field(s): bogus",
		`{"model": "ark/img", "prompt": "x", "ratio": "1:1"}`: "ratio is a Dreamina extension",
		`{"model": "ark/img", "prompt": "x", "n": 2}`:         "sequential_image_generation",
	} {
		if code, out := generate(body); code != 400 || !strings.Contains(message(out), want) {
			t.Errorf("%s → %d %v, want %q", body, code, out, want)
		}
	}
	code, out = generate(`{"model": "ark/img", "prompt": "x", "size": "1x1"}`)
	if code != 400 || message(out) != "ark: size is not valid" {
		t.Errorf("an upstream error keeps its status and names the provider: %d %v", code, out)
	}

	code, out = taskOutcome(handler.SubmitVideo(t.Context(), "", []byte(`{"model": "ark/vid", "content": [{"type": "text", "text": "x"}], "ratio": "16:9"}`)))
	if code != 200 || out["id"] != "ark~cgt-1" || got["model"] != "up-vid" {
		t.Fatalf("submit: %d %v, upstream got %v", code, out, got)
	}
	db.Flush() // the submission record is written asynchronously
	task, err := handler.QueryVideo(t.Context(), "ark~cgt-1")
	if err != nil || task.Status != TaskSucceeded || len(task.URLs) != 1 || task.URLs[0] != "https://cdn/v.mp4" {
		t.Errorf("query: %+v %v", task, err)
	}

	db.Flush()
	calls, _ := db.Recent(t.Context(), 10)
	find := func(model string) *store.Call {
		for i := range calls {
			if calls[i].Status == 200 && calls[i].Model == model {
				return &calls[i]
			}
		}
		return nil
	}
	if c := find("ark/img"); c == nil || c.Usage.Out != 16384 || c.UpstreamProtocol != "ark" || c.UpstreamModel != "up-img" ||
		!strings.Contains(string(c.ResponseBody), "https://cdn/x.jpeg") {
		t.Errorf("the image call should be recorded with its tokens and the answer: %+v", c)
	}
	// Ark reports a video's usage only when it is done; the query settles it onto the submission record.
	if c := find("ark/vid"); c == nil || c.TaskID != "ark~cgt-1" || c.Usage.Out != 100000 || c.Cost != 4.6 || c.Currency != "CNY" {
		t.Errorf("the finished video should be settled on its submission record: %+v", c)
	}
}

// A submission whose exchange breaks may have been taken (and charged) by Ark: the caller must not retry it.
func TestArkSubmitWithUnknownOutcomeIsNotRetried(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close() // the connection drops before any answer
		}
	}))
	defer fakeUpstream.Close()
	catalog, err := provider.Parse([]byte(fmt.Sprintf(`{"providers": [{"id": "ark", "ark": "%s/v3",
	  "models": [{"id": "vid", "kind": "video"}]}]}`, fakeUpstream.URL)), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log}
	_, err = handler.SubmitVideo(t.Context(), "", []byte(`{"model": "ark/vid", "content": []}`))
	if StatusOf(err) != 502 || !MayHaveCharged(err) {
		t.Errorf("%v", err)
	}
}

func TestArkTaskEndedWithoutVideoIsFailed(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id": "cgt-1", "status": "expired"}`)
	}))
	defer fakeUpstream.Close()
	catalog, err := provider.Parse([]byte(fmt.Sprintf(`{"providers": [{"id": "ark", "ark": "%s/v3",
	  "models": [{"id": "vid", "kind": "video"}]}]}`, fakeUpstream.URL)), nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	task, err := handler.QueryVideo(t.Context(), "ark~cgt-1")
	if err != nil || task.Status != TaskFailed || task.Error != "the task is expired" {
		t.Errorf("a caller polling for succeeded or failed must not poll for ever: %+v %v", task, err)
	}
}
