package api

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/media/dreamina"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

type adminRig struct {
	s             *Server
	dir           string
	db            *store.Store
	providersPath string
}

func newAdmin(t *testing.T) *adminRig {
	t.Helper()
	dir := t.TempDir()
	providersPath := filepath.Join(dir, "providers.json")
	os.WriteFile(providersPath, []byte(`{"providers": [{"id": "ds", "chat": "https://api.deepseek.com", "key_env": "DS_KEY", "models": ["flash"]}]}`), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("# upstream keys\nDS_KEY=sk-secret-value\n\nOTHER=1 # keep me\n"), 0o600)
	configStore, db := openConfigAndDB(t, providersPath)
	return &adminRig{dir: dir, db: db, providersPath: providersPath,
		s: New(Options{APIKey: configStore.APIKey, Catalog: configStore.Catalog, Config: configStore, Store: db, Version: "test", Log: discardLog})}
}

var discardLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func openConfigAndDB(t *testing.T, providersPath string) (*config.Store, *store.Store) {
	t.Helper()
	noProcessEnv := func(string) (string, bool) { return "", false }
	configStore := config.NewStore(providersPath, noProcessEnv, discardLog)
	if err := configStore.Load(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(filepath.Dir(providersPath), "loom.db"), discardLog)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return configStore, db
}

func TestAPIKeySetFromUIAppliesAtOnceAndCannotBeRemovedWhileExposed(t *testing.T) {
	a := newAdmin(t)
	call := func(key string) int {
		r := httptest.NewRequest("GET", "/v1/models", nil)
		r.RemoteAddr, r.Host = localRemoteAddr, localHost
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		a.s.ServeHTTP(w, r)
		return w.Code
	}
	if w := a.write("PUT", "/config/api-key", `{"key": "sk-loom-abc"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if call("") != http.StatusUnauthorized || call("sk-loom-abc") != http.StatusOK {
		t.Errorf("the new key should be required at once: without %d, with %d", call(""), call("sk-loom-abc"))
	}
	if w := a.write("GET", "/config/api-key", "", nil); !strings.Contains(w.Body.String(), `"sk-loom-abc"`) {
		t.Errorf("the Connect page should read the key back: %s", w.Body)
	}

	a.s.options.IsExposed = true
	if w := a.write("PUT", "/config/api-key", `{"key": ""}`, nil); w.Code != http.StatusBadRequest {
		t.Errorf("removing the key while exposed should be refused: %d", w.Code)
	}
	a.s.options.IsExposed = false
	if w := a.write("PUT", "/config/api-key", `{"key": ""}`, nil); w.Code != http.StatusOK || call("") != http.StatusOK {
		t.Errorf("removing the key should turn authentication off: %d, %d", w.Code, call(""))
	}
}

// write sends an admin write the way the UI does; breakCSRFCondition, when not nil, changes its headers first.
func (a *adminRig) write(method, path, body string, breakCSRFCondition func(headers map[string]string)) *httptest.ResponseRecorder {
	headers := map[string]string{"X-Loom-UI": "1", "Content-Type": "application/json", "Origin": "http://" + localHost}
	if breakCSRFCondition != nil {
		breakCSRFCondition(headers)
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr, r.Host = localRemoteAddr, localHost
	for name, value := range headers {
		if value != "" {
			r.Header.Set(name, value)
		}
	}
	w := httptest.NewRecorder()
	a.s.ServeHTTP(w, r)
	return w
}

func TestCSRF(t *testing.T) {
	a := newAdmin(t)
	for name, breakCSRFCondition := range map[string]func(map[string]string){
		"no X-Loom-UI":   func(headers map[string]string) { headers["X-Loom-UI"] = "" },
		"foreign Origin": func(headers map[string]string) { headers["Origin"] = "http://evil.example" },
		"form post":      func(headers map[string]string) { headers["Content-Type"] = "text/plain" },
	} {
		w := a.write("PUT", "/config/keys/DS_KEY", `{"value": "x"}`, breakCSRFCondition)
		if w.Code != http.StatusForbidden || errorOf(t, w).Code != "csrf" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if dotenv, _ := os.ReadFile(filepath.Join(a.dir, ".env")); !strings.Contains(string(dotenv), "sk-secret-value") {
		t.Error("a refused write must not change .env")
	}
}

func TestConfigReadWrite(t *testing.T) {
	a := newAdmin(t)
	w := do(a.s, req{path: "/config"})
	if strings.Contains(w.Body.String(), "sk-secret-value") {
		t.Fatal("GET /config must never contain a key value")
	}
	var got struct {
		Version   string                    `json:"version"`
		Keys      map[string]config.KeyInfo `json:"keys"`
		Tiles     []vendors.Tile            `json:"tiles"`
		KindWords []provider.KindWords      `json:"kind_words"`
	}
	decode(t, w, &got)
	if key := got.Keys["DS_KEY"]; key.Source != "dotenv" || key.Hint != "" { // "sk-secret-value" is too short for a hint
		t.Errorf("key status: %v", got.Keys)
	}
	if !slices.EqualFunc(got.Tiles, vendors.Tiles(), func(a, b vendors.Tile) bool { return a.ID == b.ID && len(a.Plans) == len(b.Plans) }) ||
		got.Tiles[0].Logo != "deepseek" || len(got.KindWords) != 3 || got.KindWords[2].Kind != provider.KindDecision {
		t.Errorf("tiles %+v, kind_words %+v", got.Tiles, got.KindWords)
	}

	before, _ := os.ReadFile(a.providersPath)
	w = a.write("PUT", "/config", `{"version": "`+got.Version+`", "config": {"providers": [{"id": "ds", "models": []}]}}`, nil)
	var refusal struct{ Problems []string }
	decode(t, w, &refusal)
	if after, _ := os.ReadFile(a.providersPath); w.Code != http.StatusBadRequest || len(refusal.Problems) < 2 || string(after) != string(before) {
		t.Errorf("an invalid config lists every problem and leaves the file alone: %d %s", w.Code, w.Body)
	}

	withSecondModel := `{"providers": [{"id": "ds", "chat": "https://api.deepseek.com", "key_env": "DS_KEY", "models": ["flash", "pro"]}]}`
	if w = a.write("PUT", "/config", `{"version": "`+got.Version+`", "config": `+withSecondModel+`}`, nil); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if _, ok := a.s.options.Catalog().Provider("ds"); !ok || len(a.s.options.Catalog().Entries()) != 2 {
		t.Error("a saved config takes effect at once")
	}
	if w = a.write("PUT", "/config", `{"version": "`+got.Version+`", "config": `+withSecondModel+`}`, nil); w.Code != http.StatusConflict {
		t.Errorf("saving over a newer file must be a 409: %d", w.Code)
	}
}

func TestSetKeyKeepsOtherLines(t *testing.T) {
	a := newAdmin(t)
	if w := a.write("PUT", "/config/keys/LONG_KEY", `{"value": "sk-0123456789abcdef"}`, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"hint":"sk-…cdef"`) || strings.Contains(w.Body.String(), "0123456789") {
		t.Errorf("a long key gets a hint of its first 3 and last 4 characters, never more: %s", w.Body)
	}
	a.write("PUT", "/config/keys/LONG_KEY", `{"value": ""}`, nil)
	if w := a.write("PUT", "/config/keys/NEW_KEY", `{"value": "a b#c"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := a.write("PUT", "/config/keys/DS_KEY", `{"value": ""}`, nil); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	dotenv, _ := os.ReadFile(filepath.Join(a.dir, ".env"))
	if want := "# upstream keys\n\nOTHER=1 # keep me\nNEW_KEY=\"a b#c\"\n"; string(dotenv) != want {
		t.Errorf(".env:\n%s\nwant:\n%s", dotenv, want)
	}
	if fileInfo, _ := os.Stat(filepath.Join(a.dir, ".env")); fileInfo.Mode().Perm() != 0o600 {
		t.Errorf(".env mode %v", fileInfo.Mode())
	}
}

func TestGetKeyReturnsOnlyConfiguredKeys(t *testing.T) {
	a := newAdmin(t)
	w := do(a.s, req{path: "/config/keys/DS_KEY"})
	var got struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	decode(t, w, &got)
	if w.Code != http.StatusOK || got.Name != "DS_KEY" || got.Value != "sk-secret-value" {
		t.Fatalf("GET /config/keys/DS_KEY = %d %s, want DS_KEY=sk-secret-value", w.Code, w.Body)
	}
	if w := do(a.s, req{path: "/config/keys/UNKNOWN_KEY"}); w.Code != http.StatusNotFound {
		t.Errorf("GET /config/keys/UNKNOWN_KEY = %d, want 404", w.Code)
	}
	if w := do(a.s, req{path: "/config/keys/bad-name"}); w.Code != http.StatusBadRequest {
		t.Errorf("GET /config/keys/bad-name = %d, want 400", w.Code)
	}
	if w := do(a.s, req{path: "/config/keys/DS_KEY", remote: "192.168.1.9:1234"}); w.Code != http.StatusForbidden {
		t.Errorf("remote GET /config/keys/DS_KEY = %d, want 403", w.Code)
	}
}

func TestCallsLongPoll(t *testing.T) {
	a := newAdmin(t)
	a.db.Insert(t.Context(), store.Call{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 200})
	var first struct{ Calls []callView }
	decode(t, do(a.s, req{path: "/calls"}), &first)
	if len(first.Calls) != 1 {
		t.Fatalf("calls: %+v", first)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		a.db.Record(store.Call{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 502, Error: "boom"})
	}()
	start := time.Now()
	var next struct{ Calls []callView }
	decode(t, do(a.s, req{path: "/calls?after=" + jsonNum(first.Calls[0].ID) + "&wait=10"}), &next)
	if len(next.Calls) != 1 || next.Calls[0].Error != "boom" || time.Since(start) > 5*time.Second {
		t.Errorf("the long poll should return the new call as soon as it is written: %+v", next)
	}
}

func TestCallsPageBackNewestFirstWithTheTotal(t *testing.T) {
	a := newAdmin(t)
	for range 5 {
		a.db.Insert(t.Context(), store.Call{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 200})
	}
	type page struct {
		Calls []callView
		Total int64
	}
	var first, second, last page
	decode(t, do(a.s, req{path: "/calls?limit=2"}), &first)
	decode(t, do(a.s, req{path: "/calls?limit=2&before=" + jsonNum(first.Calls[1].ID)}), &second)
	decode(t, do(a.s, req{path: "/calls?limit=2&before=" + jsonNum(second.Calls[1].ID)}), &last)
	ids := func(p page) (ids []int64) {
		for _, call := range p.Calls {
			ids = append(ids, call.ID)
		}
		return ids
	}
	got := append(append(ids(first), ids(second)...), ids(last)...)
	if first.Total != 5 || len(got) != 5 || got[0] != 5 || got[4] != 1 || len(last.Calls) != 1 {
		t.Errorf("pages: %v, total %d", got, first.Total)
	}
	for i := 1; i < len(got); i++ {
		if got[i] != got[i-1]-1 {
			t.Errorf("pages should run on, newest first: %v", got)
		}
	}
}

func TestCallCarriesItsBodiesOnlyWhenRecorded(t *testing.T) {
	a := newAdmin(t)
	a.db.Insert(t.Context(), store.Call{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 200})
	a.db.Insert(t.Context(), store.Call{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 200, RequestBody: []byte(`{"a":1}`), ResponseBody: []byte(`{}`)})
	var with, without callView
	decode(t, do(a.s, req{path: "/calls/2"}), &with)
	decode(t, do(a.s, req{path: "/calls/1"}), &without)
	if with.RequestBody == nil || *with.RequestBody != `{"a":1}` || with.ResponseBody == nil || without.RequestBody != nil || without.ResponseBody != nil {
		t.Errorf("bodies: %v %v / %v %v", with.RequestBody, with.ResponseBody, without.RequestBody, without.ResponseBody)
	}
}

func TestActivityCountsModelRequestsNotAdminOnesAndWakesLongPolls(t *testing.T) {
	a := newAdmin(t)
	var current activityView
	decode(t, do(a.s, req{path: "/activity"}), &current)
	if current != (activityView{}) {
		t.Fatalf("at start: %+v", current)
	}
	do(a.s, req{method: "POST", path: "/v1/chat/completions"}) // refused at once (no body), after passing through
	do(a.s, req{path: "/healthz"})
	decode(t, do(a.s, req{path: "/activity"}), &current)
	if current != (activityView{Seq: 2, Inflight: 0, Started: 1}) {
		t.Errorf("after one request: %+v", current)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		a.s.activity.begin()
	}()
	start := time.Now()
	decode(t, do(a.s, req{path: "/activity?seq=2&wait=10"}), &current)
	if current.Inflight != 1 || current.Started != 2 || time.Since(start) > 5*time.Second {
		t.Errorf("the long poll should return as soon as a request starts: %+v", current)
	}
}

func jsonNum(n int64) string { return strconv.FormatInt(n, 10) }

// Every path the macOS app requests (API.get, API.send in macos/Sources) must be in the route table.
func TestAppPathsAreRoutes(t *testing.T) {
	s := newServer(t, "")
	swiftFiles, _ := filepath.Glob("../../macos/Sources/*.swift")
	apiRequest := regexp.MustCompile(`API\.(?:get\(|send\("(GET|PUT|POST|DELETE)", )"(/[^"?]*)`)
	swiftInterpolation := regexp.MustCompile(`\\\([^)]*\)`)
	const anySegment = "x"
	requestCount := 0
	for _, swiftFile := range swiftFiles {
		source, _ := os.ReadFile(swiftFile)
		for _, match := range apiRequest.FindAllStringSubmatch(string(source), -1) {
			method, swiftPath := match[1], match[2]
			if method == "" {
				method = "GET"
			}
			path := swiftInterpolation.ReplaceAllString(swiftPath, anySegment)
			if isBuiltByAppendingAName := strings.HasSuffix(path, "/") && path != "/"; isBuiltByAppendingAName {
				path += anySegment
			}
			requestCount++
			isRoute := slices.ContainsFunc(s.Routes(), func(route Route) bool { return route.Method == method && route.matches(path) })
			if !isRoute {
				t.Errorf("%s: %s %s is not a route", swiftFile, method, swiftPath)
			}
		}
	}
	if requestCount < 15 {
		t.Errorf("found only %d requests; did the pattern stop matching?", requestCount)
	}
}

func TestUploadedIconIsStoredByContentAndServedSandboxed(t *testing.T) {
	a := newAdmin(t)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	body := func(image []byte) string { return `{"data": "` + base64.StdEncoding.EncodeToString(image) + `"}` }
	w := a.write("POST", "/config/icons", body(png), nil)
	var got struct{ Icon string }
	decode(t, w, &got)
	if w.Code != http.StatusOK || !provider.IconFilePattern.MatchString(got.Icon) || !strings.HasSuffix(got.Icon, ".png") {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if saved, err := os.ReadFile(filepath.Join(a.dir, got.Icon)); err != nil || string(saved) != string(png) {
		t.Errorf("the icon should be saved next to providers.json: %v", err)
	}
	if w := a.write("POST", "/config/icons", body(png), nil); !strings.Contains(w.Body.String(), got.Icon) {
		t.Errorf("the same image should get the same name: %s", w.Body)
	}

	w = do(a.s, req{path: "/" + strings.Replace(got.Icon, "icons/", "config/icons/", 1)})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("serve: %d %v", w.Code, w.Header())
	}
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	decode(t, a.write("POST", "/config/icons", body(svg), nil), &got)
	if w := do(a.s, req{path: "/" + strings.Replace(got.Icon, "icons/", "config/icons/", 1)}); w.Header().Get("Content-Type") != "image/svg+xml" ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("an SVG must be served with scripts blocked: %v", w.Header())
	}

	for name, badBody := range map[string]string{"text": body([]byte("hello")), "too big": body(make([]byte, 2<<20)), "not base64": `{"data": "%%%"}`} {
		if w := a.write("POST", "/config/icons", badBody, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := a.write("POST", "/config/icons", body(png), func(headers map[string]string) { headers["X-Loom-UI"] = "" }); w.Code != http.StatusForbidden {
		t.Errorf("an upload without the UI header is refused like any admin write: %d", w.Code)
	}
	for _, path := range []string{"/config/icons/..%2Fproviders.json", "/config/icons/providers.json", "/config/icons/nope.png"} {
		if w := do(a.s, req{path: path}); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, w.Code)
		}
	}
}

func TestHealthReportsMissingCLIAndWhatEachProviderServes(t *testing.T) {
	dir := t.TempDir()
	providersPath := filepath.Join(dir, "providers.json")
	os.WriteFile(providersPath, []byte(`{"providers": [
	  {"id": "dm", "cli": "no-such-dreamina-cli", "models": [{"id": "v", "kind": "video"}]},
	  {"id": "ok", "cli": "sh", "models": [{"id": "v", "kind": "video"}]},
	  {"id": "c", "chat": "http://x/v1", "models": ["m"]}]}`), 0o644)
	configStore, db := openConfigAndDB(t, providersPath)
	s := New(Options{Catalog: configStore.Catalog, Config: configStore, Store: db, Version: "test", Log: discardLog})
	w := do(s, req{path: "/healthz"})
	var health struct {
		Providers []struct {
			ID         string   `json:"id"`
			Title      string   `json:"title"`
			Logo       string   `json:"logo"`
			CLIMissing bool     `json:"cli_missing"`
			Protocols  []string `json:"protocols"`
			Serves     []string `json:"serves"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || len(health.Providers) != 3 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	missingCLI, foundCLI, chatOnly := health.Providers[0], health.Providers[1], health.Providers[2]
	if !missingCLI.CLIMissing || foundCLI.CLIMissing {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	// A Dreamina CLI has Dreamina's logo, whatever its id; a host of no known vendor has none.
	if missingCLI.Title != "dm" || missingCLI.Logo != "jimeng" || chatOnly.Title != "c" || chatOnly.Logo != "" {
		t.Errorf("titles and logos: %+v %+v", missingCLI, chatOnly)
	}
	// Callers reach a chat-only provider over responses too, which Loom translates.
	if !slices.Equal(chatOnly.Protocols, []string{"chat"}) || !slices.Equal(chatOnly.Serves, []string{"chat", "responses"}) {
		t.Errorf("%+v", chatOnly)
	}
}

func TestProviderTestSendsOneRequestThroughLoomsOwnHandlers(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/anthropic/v1/messages" {
			io.WriteString(w, `{"type": "message", "content": [{"type": "thinking", "thinking": "hmm"}, {"type": "text", "text": "ok"}],
			  "usage": {"input_tokens": 5, "output_tokens": 1}}`)
			return
		}
		if r.URL.Path == "/v1/systemone" {
			io.WriteString(w, `{"model": "jev-1.13.0", "answers": {"ok": {"type": "noul", "noul": 0.9871}}, "usage": {"input_tokens": 40, "output_tokens": 0}}`)
			return
		}
		if r.URL.Path == "/v1/responses" && r.Header.Get("Authorization") == "Bearer good" {
			io.WriteString(w, `{"model": "real-m", "output": [{"type": "reasoning", "content": [{"type": "reasoning_text", "text": "thinking"}]},
			  {"type": "message", "content": [{"type": "output_text", "text": "ok"}]}], "usage": {"input_tokens": 5, "output_tokens": 1}}`)
			return
		}
		if r.URL.Path == "/v1/responses" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error": {"message": "Invalid API key", "type": "authentication_error"}}`)
			return
		}
		io.WriteString(w, `{"model": "real-m", "choices": [{"message": {"role": "assistant", "content": "ok"}}], "usage": {"prompt_tokens": 11, "completion_tokens": 1}}`)
	}))
	defer fakeUpstream.Close()
	up := fakeUpstream.URL
	dir := t.TempDir()
	t.Setenv("HOME", dir) // no Dreamina version.json: the status leaves versions out
	cli := filepath.Join(dir, "dreamina")
	os.WriteFile(cli, []byte("#!/bin/sh\necho '{\"total_credit\": 42}'\n"), 0o755)
	providersPath := filepath.Join(dir, "providers.json")
	os.WriteFile(providersPath, []byte(`{"providers": [
	  {"id": "up", "chat": "`+up+`/v1", "responses": "`+up+`/v1", "models": [{"id": "img", "kind": "image"}, "m"], "images": "`+up+`/v1"},
	  {"id": "media", "images": "`+up+`/v1", "models": [{"id": "img", "kind": "image"}]},
	  {"id": "dm", "cli": "`+cli+`", "models": [{"id": "v", "kind": "video"}]},
	  {"id": "bad", "responses": "`+up+`/v1", "models": ["m"]},
	  {"id": "good", "responses": "`+up+`/v1", "anthropic": "`+up+`/anthropic", "headers": {"Authorization": "Bearer good"}, "models": ["m"]},
	  {"id": "claude", "anthropic": "`+up+`/anthropic", "models": ["m"]},
	  {"id": "jev", "systemone": "`+up+`", "models": ["jev-latest"]}]}`), 0o644)
	configStore, db := openConfigAndDB(t, providersPath)
	a := &adminRig{s: New(Options{Catalog: configStore.Catalog, Config: configStore, Store: db, Version: "test", Log: discardLog})}

	w := a.write("POST", "/config/test", `{"provider": "up"}`, nil)
	var answer struct {
		Results []probeResult `json:"results"`
		Note    string        `json:"note"`
	}
	json.Unmarshal(w.Body.Bytes(), &answer)
	if w.Code != http.StatusOK || len(answer.Results) != 1 || answer.Results[0] != (probeResult{Protocol: "chat", Model: "up/m", Status: 200, TookMS: answer.Results[0].TookMS, Detail: "ok"}) {
		t.Fatalf("one request, over chat: %d %s", w.Code, w.Body)
	}
	db.Flush()
	if calls, _ := db.Recent(t.Context(), 10); len(calls) != 1 || calls[0].Provider != "up" {
		t.Errorf("the try should be recorded: %+v", calls)
	}

	// A failure says what the upstream said; a reply is the message's text, not the reasoning or thinking before it.
	for id, want := range map[string]probeResult{
		"bad":    {Protocol: "responses", Status: 401, Detail: "bad: Invalid API key"},
		"good":   {Protocol: "responses", Status: 200, Detail: "ok"},
		"claude": {Protocol: "anthropic", Status: 200, Detail: "ok"},
		"jev":    {Protocol: "systemone", Status: 200, Detail: "yes: 0.987"},
	} {
		w = a.write("POST", "/config/test", `{"provider": "`+id+`"}`, nil)
		json.Unmarshal(w.Body.Bytes(), &answer)
		if len(answer.Results) != 1 || answer.Results[0].Protocol != want.Protocol || answer.Results[0].Status != want.Status || answer.Results[0].Detail != want.Detail {
			t.Errorf("%s: %d %s", id, w.Code, w.Body)
		}
	}

	w = a.write("POST", "/config/test", `{"provider": "media"}`, nil)
	json.Unmarshal(w.Body.Bytes(), &answer)
	if w.Code != http.StatusOK || len(answer.Results) != 0 || !strings.Contains(answer.Note, "no text or decision models") {
		t.Errorf("media only: %d %s", w.Code, w.Body)
	}
	if w := a.write("POST", "/config/test", `{"provider": "nope"}`, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown provider: %d", w.Code)
	}

	// The Dreamina CLI is not sent a request (it would cost credits); its status is read instead, for a saved
	// provider or a command not saved yet.
	for _, body := range []string{`{"provider": "dm"}`, `{"cli": "` + cli + `"}`} {
		w = a.write("POST", "/config/test", body, nil)
		var cliAnswer struct {
			Results []probeResult    `json:"results"`
			CLI     *dreamina.Status `json:"cli"`
		}
		json.Unmarshal(w.Body.Bytes(), &cliAnswer)
		if w.Code != http.StatusOK || cliAnswer.Results == nil || len(cliAnswer.Results) != 0 || cliAnswer.CLI == nil || *cliAnswer.CLI != (dreamina.Status{Tool: "dreamina", LoggedIn: true, Credits: 42}) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

func TestFetchModelsOfUnsavedProviderUsesGivenBasesAndRefusesUnusableOnes(t *testing.T) {
	var askedPath string
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		askedPath = r.URL.Path
		io.WriteString(w, `{"data": [{"id": "m"}]}`)
	}))
	defer fakeUpstream.Close()
	a := newAdmin(t)
	w := a.write("POST", "/config/fetch-models", `{"bases": {"responses": "`+fakeUpstream.URL+`/v1/"}}`, nil)
	if w.Code != http.StatusOK || askedPath != "/v1/models" || !strings.Contains(w.Body.String(), `"id":"m"`) {
		t.Errorf("listed over responses, the slash trimmed: %d %s (asked %s)", w.Code, w.Body, askedPath)
	}
	for body, param := range map[string]string{
		`{"bases": {"chat": "ftp://example.com"}}`:                                             "bases.chat",
		`{"bases": {"systemone": "https://` + provider.ResourcePlaceholder + `.example.com"}}`: "bases.systemone",
	} {
		if w := a.write("POST", "/config/fetch-models", body, nil); w.Code != http.StatusBadRequest || errorOf(t, w).Param == nil || *errorOf(t, w).Param != param {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{}`, `{"preset": "` + provider.TemplatePresets()[0] + `"}`, `{"base": "` + fakeUpstream.URL + `"}`} {
		if w := a.write("POST", "/config/fetch-models", body, nil); w.Code != http.StatusBadRequest || errorOf(t, w).Code != "bad_body" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

// Every agent's directory is a temporary one: the real ones are on this machine.
func TestPutAgentSwitchesOrListsAndRefusesAnythingElse(t *testing.T) {
	a := newAdmin(t)
	piDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", piDir)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("GROK_HOME", t.TempDir())
	if w := a.write("PUT", "/agents/claude-code", `{"model": "ds/flash"}`, nil); w.Code != http.StatusBadRequest || errorOf(t, w).Code != "unknown_model" {
		t.Errorf("a chat-only model for Claude Code: %d %s", w.Code, w.Body)
	}
	if w := a.write("PUT", "/agents/cursor", `{"model": "ds/flash"}`, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown agent: %d %s", w.Code, w.Body)
	}
	if w := a.write("PUT", "/agents/pi", `{"model": "ds/flash"}`, nil); w.Code != http.StatusBadRequest || errorOf(t, w).Code != "bad_body" {
		t.Errorf("pi is not switched: %d %s", w.Code, w.Body)
	}
	if w := a.write("PUT", "/agents/pi", `{"list": true}`, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"listed":`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	piModels, _ := os.ReadFile(filepath.Join(piDir, "models.json"))
	if !strings.Contains(string(piModels), `"baseUrl": "http://127.0.0.1:8488/v1"`) || !strings.Contains(string(piModels), `"id": "ds/flash"`) {
		t.Errorf("models.json:\n%s", piModels)
	}
	if w := a.write("PUT", "/agents/pi", `{"list": false}`, nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"listed":`) {
		t.Errorf("unlist: %d %s", w.Code, w.Body)
	}
}

func TestRenameProviderCarriesItsCallsAndTheAgentsUsingItsModels(t *testing.T) {
	a := newAdmin(t)
	dirByEnv := map[string]string{}
	for _, env := range []string{"PI_CODING_AGENT_DIR", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME"} {
		dirByEnv[env] = t.TempDir()
		t.Setenv(env, dirByEnv[env])
	}
	ctx := t.Context()
	for _, call := range []store.Call{
		{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 200, TaskID: "ds~t1"},
		{Time: time.Now(), Model: "dsx/flash", Provider: "dsx", Status: 200}, // another provider whose id starts alike
	} {
		if err := a.db.Insert(ctx, call); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct{ path, body string }{
		{"/agents/codex", `{"model": "ds/flash"}`}, {"/agents/pi", `{"list": true}`}, {"/agents/grok", `{"list": true}`},
	} {
		if w := a.write("PUT", step.path, step.body, nil); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", step.path, w.Code, w.Body)
		}
	}
	os.WriteFile(filepath.Join(dirByEnv["PI_CODING_AGENT_DIR"], "settings.json"), []byte(`{"defaultProvider": "loom", "defaultModel": "ds/flash"}`), 0o644)
	grokConfig := filepath.Join(dirByEnv["GROK_HOME"], "config.toml")
	listedModels, _ := os.ReadFile(grokConfig)
	os.WriteFile(grokConfig, append([]byte("[models]\ndefault = \"loom-ds-flash\"\n\n"), listedModels...), 0o644)

	var saved struct{ Version string }
	decode(t, do(a.s, req{path: "/config"}), &saved)
	renamed := `{"providers": [{"id": "deep", "chat": "https://api.deepseek.com", "key_env": "DS_KEY", "models": ["flash"]}]}`
	if w := a.write("PUT", "/config", `{"version": "`+saved.Version+`", "config": `+renamed+`, "rename": {"from": "ds", "to": "deep"}}`, nil); w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body)
	}

	calls, err := a.db.List(ctx, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		if call.Provider == "deep" && (call.Model != "deep/flash" || call.TaskID != "deep~t1") || call.Provider == "dsx" && call.Model != "dsx/flash" || call.Provider == "ds" {
			t.Errorf("call after the rename: %+v", call)
		}
	}
	for path, want := range map[string]string{
		filepath.Join(dirByEnv["CODEX_HOME"], "config.toml"):            `model = "deep/flash"`,
		filepath.Join(dirByEnv["PI_CODING_AGENT_DIR"], "models.json"):   `"id": "deep/flash"`,
		filepath.Join(dirByEnv["PI_CODING_AGENT_DIR"], "settings.json"): `"defaultModel": "deep/flash"`,
		grokConfig: `default = "loom-deep-flash"`,
	} {
		if settings, _ := os.ReadFile(path); !strings.Contains(string(settings), want) || strings.Contains(string(settings), "ds/flash") {
			t.Errorf("%s has no %s, or still the old name:\n%s", path, want, settings)
		}
	}
	if settings, _ := os.ReadFile(grokConfig); !strings.Contains(string(settings), "[model.loom-deep-flash]") {
		t.Errorf("Grok lists the model by its new name:\n%s", settings)
	}

	decode(t, do(a.s, req{path: "/config"}), &saved)
	if w := a.write("PUT", "/config", `{"version": "`+saved.Version+`", "config": `+renamed+`, "rename": {"from": "nope", "to": "deep"}}`, nil); w.Code != http.StatusBadRequest {
		t.Errorf("renaming a provider that does not exist: %d %s", w.Code, w.Body)
	}
}

func TestHiddenUninstalledAgentStaysInConfigAgentsUntilUnhidden(t *testing.T) {
	a := newAdmin(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GROK_HOME", filepath.Join(t.TempDir(), "missing-grok"))

	if w := a.write("PUT", "/config/agents", `{"hidden": ["grok"]}`, nil); w.Code != http.StatusOK {
		t.Fatalf("hide grok: %d %s", w.Code, w.Body)
	}
	var shown struct {
		Agents []installedAgent `json:"agents"`
	}
	decode(t, do(a.s, req{path: "/config/agents"}), &shown)
	foundHiddenGrok := false
	for _, entry := range shown.Agents {
		if entry.Name == "grok" && entry.Hidden {
			foundHiddenGrok = true
		}
	}
	if !foundHiddenGrok {
		t.Fatalf("GET /config/agents dropped hidden uninstalled grok: %+v", shown.Agents)
	}

	if w := a.write("PUT", "/config/agents", `{"hidden": []}`, nil); w.Code != http.StatusOK {
		t.Fatalf("unhide grok: %d %s", w.Code, w.Body)
	}
	shown.Agents = nil
	decode(t, do(a.s, req{path: "/config/agents"}), &shown)
	for _, entry := range shown.Agents {
		if entry.Name == "grok" {
			t.Errorf("unhidden uninstalled grok still listed: %+v", entry)
		}
	}
}
