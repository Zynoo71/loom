package media

import (
	"encoding/json"
	"errors"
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
	"github.com/Zynoo71/loom/internal/upstream"
	"github.com/Zynoo71/loom/internal/vendors"
)

func TestOpenAIImagesRelay(t *testing.T) {
	var got map[string]any
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		json.NewDecoder(r.Body).Decode(&got)
		switch {
		case r.URL.Path == "/site/v1/images/generations" || r.URL.Path == "/site/images/generations":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!doctype html><title>Relay</title>")
		case r.URL.Path != "/v1/images/generations" || r.Header.Get("Authorization") != "Bearer k":
			t.Errorf("unexpected upstream call %s %q", r.URL.Path, r.Header.Get("Authorization"))
		case got["made_up"] != nil:
			w.WriteHeader(400)
			io.WriteString(w, `{"error": {"message": "Unknown parameter: 'made_up'.", "type": "invalid_request_error", "code": "unknown_parameter"}}`)
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"created": 1, "data": [{"b64_json": "aGk="}], "usage": {"input_tokens": 20, "output_tokens": 196}}`)
		}
	}))
	defer fakeUpstream.Close()

	catalog, err := provider.Parse([]byte(fmt.Sprintf(`{"providers": [
	  {"id": "relay", "chat": "%[1]s/v1", "images": "%[1]s/v1", "key_env": "K",
	   "models": ["gpt", {"id": "flare", "upstream": "gpt-image-2.5-flare", "kind": "image"}]},
	  {"id": "wrong", "images": "%[1]s/site", "key_env": "K", "models": [{"id": "flare", "kind": "image"}]},
	  {"id": "picky", "images": "%[1]s/v1", "key_env": "K", "rejects": ["style"], "models": [{"id": "img", "kind": "image"}]}],
	  "prices": {"relay/flare": {"unit": "mtok", "in": 5, "out": 30, "currency": "USD"}}}`, fakeUpstream.URL)),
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
	do := func(body string) (int, map[string]any) {
		return outcome(handler.GenerateImages(t.Context(), "", []byte(body)))
	}
	message := func(out map[string]any) string { m, _ := out["error"].(map[string]any)["message"].(string); return m }

	// Only model changes; OpenAI's own fields go out as the caller wrote them.
	code, out := do(`{"model": "relay/flare", "prompt": "a teacup", "quality": "low", "background": "transparent"}`)
	if code != 200 || got["model"] != "gpt-image-2.5-flare" || got["quality"] != "low" || got["background"] != "transparent" || out["data"] == nil {
		t.Fatalf("images: %d %v, upstream got %v", code, out, got)
	}
	// The upstream judges fields: its 400 comes back with the provider's name.
	if code, out := do(`{"model": "relay/flare", "prompt": "x", "made_up": 1}`); code != 400 || message(out) != "relay: Unknown parameter: 'made_up'." {
		t.Errorf("unknown field: %d %v", code, out)
	}
	if code, out := do(`{"model": "relay/flare", "prompt": "x", "stream": true}`); code != 400 || !strings.Contains(message(out), "stream") {
		t.Errorf("stream: %d %v", code, out)
	}
	// An upstream that ignores a field instead (xAI) lists it in rejects: Loom answers 400 and sends nothing.
	got = map[string]any{"untouched": true}
	if code, out := do(`{"model": "picky/img", "prompt": "x", "style": "vivid"}`); code != 400 || !strings.Contains(message(out), "picky silently ignores it") || got["untouched"] != true {
		t.Errorf("rejects: %d %v, upstream got %v", code, out, got)
	}
	// A base URL that lands on the site's pages is an error, not a success.
	if code, out := do(`{"model": "wrong/flare", "prompt": "x"}`); code != 502 || !strings.Contains(message(out), "returned a web page") {
		t.Errorf("web page: %d %v", code, out)
	}

	db.Flush()
	calls, _ := db.Recent(t.Context(), 10)
	var c *store.Call
	for i := range calls {
		if calls[i].Status == 200 {
			c = &calls[i]
		}
	}
	// 20 in at $5/M + 196 out at $30/M
	if c == nil || c.CallerProtocol != CallerProtocol || c.UpstreamProtocol != "images" || c.Usage.In != 20 || c.Usage.Out != 196 || c.Cost < 0.00597 || c.Cost > 0.00599 {
		t.Errorf("the image call should be recorded with its tokens and cost: %+v", c)
	}
}

// xAI reports what each image cost (usage.cost_in_usd_ticks, ten-billionths of a dollar): that is the call's cost.
func TestImagesReportedCost(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data": [{"url": "https://imgen.example/1.jpg", "mime_type": "image/jpeg"}], "usage": {"cost_in_usd_ticks": 500000000}}`)
	}))
	defer fakeUpstream.Close()
	catalog, err := provider.Parse([]byte(`{"providers": [{"id": "x", "images": "`+fakeUpstream.URL+`/v1", "models": [{"id": "img", "kind": "image"}]}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := catalog.Provider("x")
	p.Vendor = "xai"
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log}
	answer, err := handler.GenerateImages(t.Context(), "", []byte(`{"model": "x/img", "prompt": "an apple"}`))
	db.Flush()
	calls, _ := db.Recent(t.Context(), 1)
	if err != nil || len(calls) != 1 || calls[0].Cost != 0.05 || calls[0].Currency != "USD" || !calls[0].Priced {
		t.Errorf("%s %v %+v", answer, err, calls)
	}
}

// Media work may already be paid for, so a refused key is not retried within the request: it rests, and the
// next request uses the next key.
func TestMediaKeyRests(t *testing.T) {
	hits := 0
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer bad" {
			w.WriteHeader(401)
			io.WriteString(w, `{"error": {"message": "invalid key"}}`)
			return
		}
		io.WriteString(w, `{"data": [{"b64_json": "aGk="}], "usage": {"input_tokens": 1, "output_tokens": 2}}`)
	}))
	defer fakeUpstream.Close()
	catalog, err := provider.Parse([]byte(`{"providers": [{"id": "mediakeys", "images": "`+fakeUpstream.URL+`/v1", "key_env": ["K1", "K2"],
	  "models": [{"id": "img", "kind": "image"}]}]}`), func(k string) (string, bool) { return map[string]string{"K1": "bad", "K2": "good"}[k], true })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, _ := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	defer db.Close()
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log}
	call := func() int {
		code, _ := outcome(handler.GenerateImages(t.Context(), "", []byte(`{"model": "mediakeys/img", "prompt": "x"}`)))
		return code
	}
	if code := call(); code != 401 || hits != 1 {
		t.Errorf("no retry within the request: %d after %d upstream calls", code, hits)
	}
	if code := call(); code != 200 || hits != 2 {
		t.Errorf("the next request uses the next key: %d after %d upstream calls", code, hits)
	}
}

// Callers write OpenAI's request; each dialect gets what its upstream does with it, and what it would drop is
// refused.
func TestImageDialects(t *testing.T) {
	for _, tc := range []struct {
		vendor string
		body   string
		want   string // the fields sent, or the refused field after "refused:"
	}{
		{"xai", `{"size": "1536x1024", "n": 1}`, `{"aspect_ratio":"3:2","n":1}`},
		{"xai", `{"size": "1024x1024", "quality": "low"}`, `{"aspect_ratio":"1:1","quality":"low"}`},
		{"xai", `{"size": "1792x1024"}`, `{"aspect_ratio":"16:9","resolution":"2k"}`},
		{"xai", `{"size": "auto", "aspect_ratio": "4:3"}`, `{"aspect_ratio":"4:3"}`},
		{"xai", `{"size": "1000x300"}`, "refused:size"},
		{"xai", `{"size": "4096x4096"}`, "refused:size"},
		{"xai", `{"style": "vivid"}`, "refused:style"},
		{"xai", `{"ratio": "1:1"}`, "refused:ratio"},
		{"openrouter", `{"size": "2048x2048", "background": "transparent"}`, `{"aspect_ratio":"1:1","background":"transparent","resolution":"2K"}`},
		{"openrouter", `{"response_format": "url"}`, "refused:response_format"},
		{"openrouter", `{"style": "vivid"}`, "refused:style"},
		{"siliconflow", `{"size": "1024x768", "n": 2, "seed": 7}`, `{"n":2,"seed":7,"size":"1024x768"}`},
		{"siliconflow", `{"quality": "high"}`, "refused:quality"},
	} {
		var fields map[string]json.RawMessage
		json.Unmarshal([]byte(tc.body), &fields)
		var format string
		json.Unmarshal(fields["response_format"], &format)
		err := rewriteForDialect(vendors.Of(&provider.Provider{Vendor: tc.vendor}).ImageDialect(), "p", fields, format)
		got, _ := json.Marshal(fields)
		var bad *BadRequestError
		switch {
		case strings.HasPrefix(tc.want, "refused:"):
			if !errors.As(err, &bad) || bad.Param != strings.TrimPrefix(tc.want, "refused:") {
				t.Errorf("%s %s: %v", tc.vendor, tc.body, err)
			}
		case err != nil || string(got) != tc.want:
			t.Errorf("%s %s: %s %v", tc.vendor, tc.body, got, err)
		}
	}
}

// SiliconFlow answers with links only: asked for b64_json, Loom fetches them. An answer without created
// (xAI's) gets one.
func TestImagesLinksToB64(t *testing.T) {
	var sent map[string]any
	var fakeUpstream *httptest.Server
	fakeUpstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/img.png" {
			io.WriteString(w, "PNGDATA")
			return
		}
		sent = nil
		json.NewDecoder(r.Body).Decode(&sent)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"images": [{"url": "`+fakeUpstream.URL+`/img.png"}], "data": [{"url": "`+fakeUpstream.URL+`/img.png"}], "seed": 1}`)
	}))
	defer fakeUpstream.Close()
	imageFetchClient = upstream.Client // the test's upstream is on this machine
	defer func() { imageFetchClient = upstream.PublicFetchClient }()

	catalog, err := provider.Parse([]byte(`{"providers": [{"id": "sf", "images": "`+fakeUpstream.URL+`/v1", "models": [{"id": "kolors", "upstream": "Kwai-Kolors/Kolors", "kind": "image"}]}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	sf, _ := catalog.Provider("sf")
	sf.Vendor = "siliconflow"
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log}
	do := func(body string) map[string]any {
		code, out := outcome(handler.GenerateImages(t.Context(), "", []byte(body)))
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		return out
	}
	out := do(`{"model": "sf/kolors", "prompt": "an apple", "size": "1024x1024", "response_format": "b64_json"}`)
	item := out["data"].([]any)[0].(map[string]any)
	if item["b64_json"] != "UE5HREFUQQ==" || item["url"] != nil || out["created"] == nil || sent["size"] != "1024x1024" || sent["model"] != "Kwai-Kolors/Kolors" {
		t.Errorf("b64_json: %v, sent %v", out, sent)
	}
	out = do(`{"model": "sf/kolors", "prompt": "an apple"}`)
	if item := out["data"].([]any)[0].(map[string]any); item["url"] == nil || item["b64_json"] != nil {
		t.Errorf("links stay links unless b64_json is asked for: %v", out)
	}
}
