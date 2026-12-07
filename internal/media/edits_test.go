package media

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// edit builds an image edit: fields as JSON values, the images and mask as PNG files.
func edit(fields map[string]any, images []string, mask string) Edit {
	built := Edit{Fields: map[string]json.RawMessage{}}
	for name, value := range fields {
		built.Fields[name], _ = json.Marshal(value)
	}
	for _, img := range images {
		built.Images = append(built.Images, EditImage{Name: "in.png", ContentType: "image/png", Data: []byte(img)})
	}
	if mask != "" {
		built.Mask = &EditImage{Name: "mask.png", ContentType: "image/png", Data: []byte(mask)}
	}
	return built
}

// fakeDreamina records the request a CLI backend is given.
type fakeDreamina struct{ got *Request }

func (*fakeDreamina) EditRatios() []string { return []string{"16:9", "3:2", "1:1"} }

func (f *fakeDreamina) SubmitVideo(context.Context, *provider.Provider, string, *Request) (Submitted, error) {
	return Submitted{}, nil
}
func (f *fakeDreamina) QueryVideo(context.Context, *provider.Provider, string) (Task, error) {
	return Task{}, nil
}
func (f *fakeDreamina) GenerateImages(_ context.Context, _ *provider.Provider, _ string, r *Request) (Images, error) {
	f.got = r
	return Images{URLs: []string{"https://cdn.example/out.png"}}, nil
}

// An edit is the same for every provider; each upstream gets the images its own way.
func TestEditImages(t *testing.T) {
	type sent struct {
		path, contentType string
		json              map[string]any
		form              *multipart.Form
	}
	var got sent
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = sent{path: r.URL.Path, contentType: r.Header.Get("Content-Type")}
		if mt, params, _ := mime.ParseMediaType(got.contentType); mt == "multipart/form-data" {
			got.form, _ = multipart.NewReader(r.Body, params["boundary"]).ReadForm(1 << 20)
		} else {
			json.NewDecoder(r.Body).Decode(&got.json)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"created": 1, "data": [{"b64_json": "aGk="}]}`)
	}))
	defer fakeUpstream.Close()
	catalog, err := provider.Parse([]byte(`{"providers": [
	  {"id": "relay", "images": "`+fakeUpstream.URL+`/v1", "models": [{"id": "gi", "upstream": "gpt-image-2.5-flare", "kind": "image"}]},
	  {"id": "ark", "ark": "`+fakeUpstream.URL+`/api/v3", "models": [{"id": "sd", "upstream": "doubao-seedream-5-0", "kind": "image"}]},
	  {"id": "dm", "cli": "dreamina", "models": [{"id": "5.0", "kind": "image"}]}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dreaminaBackend := &fakeDreamina{}
	handler := &Handler{Catalog: func() *provider.Catalog { return catalog }, Store: db, Log: log, RecordBodies: func() bool { return true },
		Backends: map[provider.Protocol]Backend{provider.Dreamina: dreaminaBackend}}
	do := func(e Edit) (int, string) {
		got = sent{}
		code, out := outcome(handler.EditImages(t.Context(), "", e))
		body, _ := json.Marshal(out)
		return code, string(body)
	}
	fields := func(model string, more ...any) map[string]any {
		f := map[string]any{"model": model, "prompt": "make it green"}
		for i := 0; i+1 < len(more); i += 2 {
			f[more[i].(string)] = more[i+1]
		}
		return f
	}

	// OpenAI and its relays: the form as it came, with model changed.
	code, body := do(edit(fields("relay/gi", "quality", "high"), []string{"PNG1", "PNG2"}, "MASK"))
	if code != 200 || got.path != "/v1/images/edits" || got.form == nil || got.form.Value["model"][0] != "gpt-image-2.5-flare" ||
		got.form.Value["quality"][0] != "high" || len(got.form.File["image[]"]) != 2 || len(got.form.File["mask"]) != 1 {
		t.Fatalf("openai: %d %s, sent %+v", code, body, got)
	}
	db.Flush()
	if calls, _ := db.Recent(t.Context(), 1); !strings.Contains(string(calls[0].RequestBody), `"image":["image/png, 4 bytes"`) {
		t.Errorf("the call records the files by type and size: %s", calls[0].RequestBody)
	}

	// The upstreams that take JSON get data: URIs, each its own way; none takes a mask.
	relay, _ := catalog.Provider("relay")
	for _, tc := range []struct {
		vendor string
		extra  []any
		path   string
		check  func(map[string]any) bool
	}{
		{"xai", []any{"size", "1536x1024"}, "/v1/images/edits", func(j map[string]any) bool {
			im, _ := j["image"].(map[string]any)
			return im["type"] == "image_url" && strings.HasPrefix(im["url"].(string), "data:") && j["aspect_ratio"] == "3:2" && j["size"] == nil
		}},
		{"openrouter", nil, "/v1/images/generations", func(j map[string]any) bool {
			refs, _ := j["input_references"].([]any)
			return len(refs) == 1 && strings.HasPrefix(refs[0].(map[string]any)["image_url"].(map[string]any)["url"].(string), "data:")
		}},
		{"siliconflow", []any{"n", 2}, "/v1/images/generations", func(j map[string]any) bool {
			return strings.HasPrefix(j["image"].(string), "data:") && j["n"] == float64(2) && j["image2"] == nil
		}},
	} {
		relay.Vendor = tc.vendor
		code, body := do(edit(fields("relay/gi", tc.extra...), []string{"PNG1"}, ""))
		if code != 200 || got.path != tc.path || got.contentType != "application/json" || !tc.check(got.json) {
			t.Errorf("%s: %d %s, sent %s %v", tc.vendor, code, body, got.path, got.json)
		}
		if code, body := do(edit(fields("relay/gi"), []string{"PNG1"}, "MASK")); code != 400 || !strings.Contains(body, "takes no mask") || got.path != "" {
			t.Errorf("%s mask: %d %s", tc.vendor, code, body)
		}
	}
	relay.Vendor = "siliconflow"
	if code, body := do(edit(fields("relay/gi"), []string{"1", "2", "3", "4"}, "")); code != 400 || !strings.Contains(body, "at most 3") {
		t.Errorf("siliconflow takes 3 images: %d %s", code, body)
	}
	relay.Vendor = ""

	// Ark: a generation with image, a list; its field list refuses what it does not know.
	if code, body := do(edit(fields("ark/sd"), []string{"PNG1", "PNG2"}, "")); code != 200 || got.path != "/api/v3/images/generations" || len(got.json["image"].([]any)) != 2 {
		t.Errorf("ark: %d %s, sent %v", code, body, got.json)
	}
	if code, body := do(edit(fields("ark/sd", "quality", "high"), []string{"PNG1"}, "")); code != 400 || got.path != "" {
		t.Errorf("ark quality: %d %s", code, body)
	}
	// The Dreamina CLI: the images as references, so image2image, in the shape of the first unless the caller
	// sets one (left alone, the CLI makes every edit 16:9).
	var png3x2 bytes.Buffer
	png.Encode(&png3x2, image.NewRGBA(image.Rect(0, 0, 30, 20)))
	for _, tc := range []struct {
		extra       []any
		ratio, size string
	}{{nil, "3:2", ""}, {[]any{"size", "auto"}, "3:2", ""}, {[]any{"size", "4k"}, "3:2", "4k"}, {[]any{"size", "2048x1024"}, "", "2048x1024"}} {
		dreaminaBackend.got = nil
		if code, body := do(edit(fields("dm/5.0", tc.extra...), []string{png3x2.String()}, "")); code != 200 || dreaminaBackend.got == nil ||
			len(dreaminaBackend.got.Images) != 1 || !strings.HasPrefix(dreaminaBackend.got.Images[0].URL, "data:image/png") || dreaminaBackend.got.Ratio != tc.ratio || dreaminaBackend.got.Size != tc.size {
			t.Errorf("dreamina %v: %d %s, got %+v", tc.extra, code, body, dreaminaBackend.got)
		}
	}

	// Without an image it is the caller's mistake.
	if code, body := do(edit(fields("relay/gi"), nil, "")); code != 400 || !strings.Contains(body, "image is required") {
		t.Errorf("no image: %d %s", code, body)
	}
}
