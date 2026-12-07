package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
)

type rig struct {
	t         *testing.T
	server    *Server
	outputDir string
	isLocal   bool
	db        *store.Store
}

func newRig(t *testing.T, providersJSON string) *rig {
	t.Helper()
	catalog, err := provider.Parse([]byte(providersJSON), func(string) (string, bool) { return "k", true })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	referenceFetchClient = upstream.Client // the tests' upstreams are on this machine
	t.Cleanup(func() { referenceFetchClient = upstream.PublicFetchClient })
	r := &rig{t: t, outputDir: t.TempDir(), isLocal: true, db: db}
	catalogOf := func() *provider.Catalog { return catalog }
	r.server = &Server{
		Media:   &media.Handler{Catalog: catalogOf, Store: db, Log: log},
		Catalog: catalogOf, DefaultOutputDir: r.outputDir, Version: "test", Log: log,
		IsFromThisMachine: func(*http.Request) bool { return r.isLocal },
	}
	return r
}

func (r *rig) post(body string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	r.server.ServeHTTP(w, request)
	return w
}

func (r *rig) rpc(method string, params any) (result map[string]any, rpcErr map[string]any) {
	r.t.Helper()
	encodedParams, _ := json.Marshal(params)
	w := r.post(fmt.Sprintf(`{"jsonrpc": "2.0", "id": 7, "method": %q, "params": %s}`, method, encodedParams))
	var response struct {
		ID     int            `json:"id"`
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.ID != 7 {
		r.t.Fatalf("%s: %d %s", method, w.Code, w.Body)
	}
	return response.Result, response.Error
}

// call is a tool's outcome: the structured content, or the error text when the tool failed.
func (r *rig) call(tool string, arguments any) (outcome map[string]any, failure string) {
	r.t.Helper()
	result, rpcErr := r.rpc("tools/call", map[string]any{"name": tool, "arguments": arguments})
	if rpcErr != nil {
		r.t.Fatalf("%s: %v", tool, rpcErr)
	}
	if result["isError"] == true {
		return nil, result["content"].([]any)[0].(map[string]any)["text"].(string)
	}
	return result["structuredContent"].(map[string]any), ""
}

func TestProtocol(t *testing.T) {
	r := newRig(t, `{"providers": []}`)
	result, _ := r.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "c"}})
	if result["protocolVersion"] != "2025-06-18" || result["serverInfo"].(map[string]any)["name"] != "loom" {
		t.Errorf("a version Loom knows is the one used: %v", result)
	}
	if result, _ := r.rpc("initialize", map[string]any{"protocolVersion": "2024-01-01"}); result["protocolVersion"] != protocolVersionsNewestFirst[0] {
		t.Errorf("an unknown version is answered with the newest: %v", result)
	}
	if w := r.post(`{"jsonrpc": "2.0", "method": "notifications/initialized"}`); w.Code != http.StatusAccepted || w.Body.Len() != 0 {
		t.Errorf("a notification: %d %s", w.Code, w.Body)
	}
	if _, rpcErr := r.rpc("resources/list", map[string]any{}); rpcErr["code"] != float64(methodNotFoundCode) {
		t.Errorf("an unknown method: %v", rpcErr)
	}
	if result, _ := r.rpc("tools/list", map[string]any{}); len(result["tools"].([]any)) != 0 {
		t.Errorf("no media models, no tools: %v", result)
	}
	if w := r.post(`{"jsonrpc": "2.0", "id": 1, "method": "ping"}`, "Origin", "http://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("a page of another origin: %d %s", w.Code, w.Body)
	}
}

func TestToolsFollowTheConfiguredModels(t *testing.T) {
	r := newRig(t, `{"providers": [{"id": "relay", "images": "https://relay.example/v1", "models": [{"id": "gi", "kind": "image"}]}]}`)
	result, _ := r.rpc("tools/list", map[string]any{})
	tools := result["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != generateImageTool {
		t.Fatalf("image models only: %v", tools)
	}
	model := tools[0].(map[string]any)["inputSchema"].(map[string]any)["properties"].(map[string]any)["model"].(map[string]any)
	if enum, _ := json.Marshal(model["enum"]); string(enum) != `["relay/gi"]` {
		t.Errorf("the model is one of the configured: %s", enum)
	}
}

func TestGenerateImage(t *testing.T) {
	png := "\x89PNG\r\n\x1a\nrest"
	var sent map[string]any
	var editForm *multipart.Form
	var fakeUpstream *httptest.Server
	fakeUpstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/cdn/out.png":
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, png)
		case "/v1/images/edits":
			_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			editForm, _ = multipart.NewReader(r.Body, params["boundary"]).ReadForm(1 << 20)
			io.WriteString(w, `{"created": 1, "data": [{"url": "`+fakeUpstream.URL+`/cdn/out.png"}]}`)
		default:
			sent = nil
			json.NewDecoder(r.Body).Decode(&sent)
			io.WriteString(w, `{"created": 1, "data": [{"b64_json": "`+base64.StdEncoding.EncodeToString([]byte(png))+`"}]}`)
		}
	}))
	defer fakeUpstream.Close()
	r := newRig(t, `{"providers": [{"id": "relay", "images": "`+fakeUpstream.URL+`/v1", "models": [{"id": "gi", "upstream": "gpt-image", "kind": "image"}]}]}`)

	outcome, failure := r.call(generateImageTool, map[string]any{"model": "relay/gi", "prompt": "a teacup", "size": "1024x1024",
		"upstream_fields": map[string]any{"quality": "low"}})
	files, _ := outcome["files"].([]any)
	if failure != "" || len(files) != 1 || sent["model"] != "gpt-image" || sent["quality"] != "low" || sent["size"] != "1024x1024" || sent["response_format"] != nil {
		t.Fatalf("generate: %v %q, sent %v", outcome, failure, sent)
	}
	if saved, _ := os.ReadFile(files[0].(string)); string(saved) != png || filepath.Dir(files[0].(string)) != r.outputDir || filepath.Ext(files[0].(string)) != ".png" {
		t.Errorf("the image is saved in the output directory: %v", files)
	}

	// Images given make it an edit; a file on this machine is read, and the answer's link downloaded.
	input := filepath.Join(t.TempDir(), "cup.png")
	os.WriteFile(input, []byte(png), 0o644)
	otherDir := t.TempDir()
	outcome, failure = r.call(generateImageTool, map[string]any{"model": "relay/gi", "prompt": "make it green", "images": []string{input}, "output_dir": otherDir})
	files, _ = outcome["files"].([]any)
	if failure != "" || editForm == nil || len(editForm.File["image"]) != 1 || editForm.Value["model"][0] != "gpt-image" || len(files) != 1 ||
		filepath.Dir(files[0].(string)) != otherDir || len(outcome["urls"].([]any)) != 1 {
		t.Fatalf("edit: %v %q, form %+v", outcome, failure, editForm)
	}

	for name, arguments := range map[string]map[string]any{
		"an argument the tool lacks":           {"model": "relay/gi", "prompt": "x", "style": "vivid"},
		"an upstream field an argument writes": {"model": "relay/gi", "prompt": "x", "upstream_fields": map[string]any{"size": "1x1"}},
		"a relative path":                      {"model": "relay/gi", "prompt": "x", "images": []string{"cup.png"}},
		"a mask without an image":              {"model": "relay/gi", "prompt": "x", "mask": input},
	} {
		if _, failure := r.call(generateImageTool, arguments); failure == "" {
			t.Errorf("%s should fail", name)
		}
	}
	r.isLocal = false
	if _, failure := r.call(generateImageTool, map[string]any{"model": "relay/gi", "prompt": "x", "images": []string{input}}); !strings.Contains(failure, "only for a client on the machine") {
		t.Errorf("a remote client names no files here: %q", failure)
	}
	if _, failure := r.call(generateImageTool, map[string]any{"model": "relay/gi", "prompt": "x", "output_dir": otherDir}); !strings.Contains(failure, "output_dir") {
		t.Errorf("a remote client picks no directory here: %q", failure)
	}

	r.db.Flush()
	if calls, _ := r.db.Recent(t.Context(), 1); len(calls) != 1 || calls[0].CallerProtocol != media.CallerProtocol {
		t.Errorf("calls are recorded as coming over MCP: %+v", calls)
	}
}

func TestVideo(t *testing.T) {
	downloads := 0
	var sent map[string]any
	var fakeUpstream *httptest.Server
	fakeUpstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cdn/v.mp4":
			downloads++
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "MP4")
		case "/v3/contents/generations/tasks":
			json.NewDecoder(r.Body).Decode(&sent)
			io.WriteString(w, `{"id": "cgt-1"}`)
		case "/v3/contents/generations/tasks/cgt-1":
			io.WriteString(w, `{"id": "cgt-1", "status": "succeeded", "content": {"video_url": "`+fakeUpstream.URL+`/cdn/v.mp4"}}`)
		}
	}))
	defer fakeUpstream.Close()
	r := newRig(t, `{"providers": [{"id": "ark", "ark": "`+fakeUpstream.URL+`/v3", "models": [{"id": "vid", "upstream": "up-vid", "kind": "video"}]}]}`)
	frame := filepath.Join(t.TempDir(), "first.png")
	os.WriteFile(frame, []byte("\x89PNG\r\n\x1a\n"), 0o644)

	outcome, failure := r.call(generateVideoTool, map[string]any{"model": "ark/vid", "prompt": "a paper boat", "duration": 5,
		"images": []map[string]string{{"source": frame, "role": "first_frame"}}, "videos": []string{"https://cdn.example/ref.mp4"},
		"upstream_fields": map[string]any{"seed": 7}})
	content, _ := json.Marshal(sent["content"])
	if failure != "" || outcome["task_id"] != "ark~cgt-1" || sent["model"] != "up-vid" || sent["seed"] != float64(7) || sent["duration"] != float64(5) ||
		!strings.Contains(string(content), `"image_url":{"url":"data:image/png;base64,`) || !strings.Contains(string(content), `"role":"first_frame"`) ||
		!strings.Contains(string(content), `"video_url":{"url":"https://cdn.example/ref.mp4"}`) {
		t.Fatalf("submit: %v %q, sent %v", outcome, failure, sent)
	}

	for range 2 {
		outcome, failure = r.call(getVideoTaskTool, map[string]any{"task_id": "ark~cgt-1"})
		if saved, _ := os.ReadFile(fmt.Sprint(outcome["file"])); failure != "" || outcome["status"] != "succeeded" || string(saved) != "MP4" ||
			filepath.Base(fmt.Sprint(outcome["file"])) != "ark-cgt-1.mp4" {
			t.Fatalf("query: %v %q", outcome, failure)
		}
	}
	if downloads != 1 {
		t.Errorf("a video saved is not downloaded again: %d downloads", downloads)
	}
	if _, failure := r.call(getVideoTaskTool, map[string]any{"task_id": "nobody~1"}); !strings.Contains(failure, "not configured") {
		t.Errorf("an unknown provider: %q", failure)
	}
}

// A failure after the upstream may have taken the work says not to send it again.
func TestMayHaveChargedFailureSaysSo(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	}))
	defer fakeUpstream.Close()
	r := newRig(t, `{"providers": [{"id": "ark", "ark": "`+fakeUpstream.URL+`/v3", "models": [{"id": "vid", "kind": "video"}]}]}`)
	if _, failure := r.call(generateVideoTool, map[string]any{"model": "ark/vid", "prompt": "x"}); !strings.Contains(failure, "Do not send this again") {
		t.Errorf("%q", failure)
	}
}

func imageUpstreamAnswering(t *testing.T, answer func(self *httptest.Server) string) (r *rig, generations *int) {
	generations = new(int)
	var fakeUpstream *httptest.Server
	fakeUpstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cdn/") {
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "\x89PNG\r\n\x1a\n")
			return
		}
		*generations++
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, answer(fakeUpstream))
	}))
	t.Cleanup(fakeUpstream.Close)
	return newRig(t, `{"providers": [{"id": "relay", "images": "`+fakeUpstream.URL+`/v1", "models": [{"id": "gi", "kind": "image"}]}]}`), generations
}

var teacup = map[string]any{"model": "relay/gi", "prompt": "a teacup"}

func TestImagesTheUpstreamLeftOutAreNotCountedAsSaved(t *testing.T) {
	r, _ := imageUpstreamAnswering(t, func(self *httptest.Server) string {
		return `{"data": [{"url": "` + self.URL + `/cdn/1.png"}, {"error": {"code": "SensitiveContent", "message": "refused"}}]}`
	})
	outcome, failure := r.call(generateImageTool, teacup)
	problems, _ := outcome["problems"].([]any)
	if failure != "" || len(outcome["files"].([]any)) != 1 || len(problems) != 1 || !strings.Contains(fmt.Sprint(problems[0]), "image 2 was not made: SensitiveContent refused") {
		t.Errorf("%v %q", outcome, failure)
	}

	r, _ = imageUpstreamAnswering(t, func(*httptest.Server) string { return `{"data": []}` })
	if _, failure := r.call(generateImageTool, teacup); !strings.Contains(failure, "without an image") || !strings.Contains(failure, "Do not send this again") {
		t.Errorf("an answer without an image is a failure that may have been paid for: %q", failure)
	}
}

func TestLinkReachesTheAgentUnescaped(t *testing.T) {
	r, _ := imageUpstreamAnswering(t, func(self *httptest.Server) string {
		return `{"data": [{"url": "` + self.URL + `/cdn/1.png?expires=1&signature=2"}]}`
	})
	result, _ := r.rpc("tools/call", map[string]any{"name": generateImageTool, "arguments": teacup})
	if text := fmt.Sprint(result["content"].([]any)[0].(map[string]any)["text"]); !strings.Contains(text, "?expires=1&signature=2") {
		t.Errorf("%s", text)
	}
}

func TestOutputDirIsProvedBeforeTheUpstreamIsPaid(t *testing.T) {
	r, generations := imageUpstreamAnswering(t, func(*httptest.Server) string { return `{"data": []}` })
	aFile := filepath.Join(t.TempDir(), "file")
	os.WriteFile(aFile, nil, 0o644)
	_, failure := r.call(generateImageTool, map[string]any{"model": "relay/gi", "prompt": "a teacup", "output_dir": filepath.Join(aFile, "under")})
	if !strings.Contains(failure, "output_dir") || *generations != 0 {
		t.Errorf("%q, %d generations", failure, *generations)
	}
}

func TestGenerationIsSavedWhenTheClientHasHungUp(t *testing.T) {
	r, _ := imageUpstreamAnswering(t, func(self *httptest.Server) string { return `{"data": [{"url": "` + self.URL + `/cdn/1.png"}]}` })
	arguments, _ := json.Marshal(teacup)
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "generate_image", "arguments": `+string(arguments)+`}}`))
	hungUp, hangUp := context.WithCancel(t.Context())
	hangUp()
	r.server.ServeHTTP(httptest.NewRecorder(), request.WithContext(hungUp))
	if saved, _ := os.ReadDir(r.outputDir); len(saved) != 1 || filepath.Ext(saved[0].Name()) != ".png" {
		t.Errorf("saved: %v", saved)
	}
}
