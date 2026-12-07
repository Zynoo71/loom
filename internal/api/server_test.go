package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
)

const catalogJSON = `{
  "providers": [
    { "id": "deepseek", "chat": "https://api.deepseek.com", "models": ["deepseek-chat"] },
    { "id": "dreamina", "ark": "http://127.0.0.1:8399",
      "models": [{"id": "seedance2.5", "kind": "video"}, {"id": "5.0", "kind": "image"}] }
  ],
  "aliases": {"ds": "deepseek/deepseek-chat", "video": "dreamina/seedance2.5"}
}`

func newServer(t *testing.T, key string) *Server {
	t.Helper()
	catalog, err := provider.Parse([]byte(catalogJSON), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return New(Options{
		APIKey:  func() string { return key },
		Catalog: func() *provider.Catalog { return catalog },
		Version: "test",
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

type req struct {
	method, path string
	remote, host string
	header       map[string]string
}

const (
	localRemoteAddr = "127.0.0.1:50000"
	localHost       = "127.0.0.1:8488"
)

func do(s *Server, request req) *httptest.ResponseRecorder {
	if request.method == "" {
		request.method = "GET"
	}
	r := httptest.NewRequest(request.method, request.path, nil)
	r.RemoteAddr = localRemoteAddr
	if request.remote != "" {
		r.RemoteAddr = request.remote
	}
	r.Host = localHost
	if request.host != "" {
		r.Host = request.host
	}
	for name, value := range request.header {
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder, into any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, w.Body)
	}
}

func errorOf(t *testing.T, w *httptest.ResponseRecorder) oai.ErrorBody {
	t.Helper()
	var body map[string]oai.ErrorBody
	decode(t, w, &body)
	return body["error"]
}

// The route table must match the endpoint table in doc/api.md (between the routes markers) row by row.
func TestRoutesMatchDoc(t *testing.T) {
	apiDoc, err := os.Open("../../doc/api.md")
	if err != nil {
		t.Fatal(err)
	}
	defer apiDoc.Close()
	var documentedRows []string
	isInRoutesTable := false
	scanner := bufio.NewScanner(apiDoc)
	for scanner.Scan() {
		line := scanner.Text()
		switch strings.TrimSpace(line) {
		case "<!-- routes -->":
			isInRoutesTable = true
			continue
		case "<!-- /routes -->":
			isInRoutesTable = false
			continue
		}
		if !isInRoutesTable || !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(line, "|")
		documentedRows = append(documentedRows, strings.TrimSpace(cells[1])+" | "+strings.TrimSpace(cells[2])+" | "+strings.TrimSpace(cells[3]))
	}

	var routeRows []string
	for _, route := range newServer(t, "").Routes() {
		match := "exact"
		if route.Suffix != "" {
			match = "suffix `" + route.Suffix + "`"
		}
		access := map[Access]string{KeyRequired: "key", LocalOnly: "local"}[route.Access]
		routeRows = append(routeRows, "`"+route.Name()+"` | "+match+" | "+access)
	}
	if strings.Join(documentedRows, "\n") != strings.Join(routeRows, "\n") {
		t.Errorf("the endpoint table in doc/api.md does not match the route table\ndoc:\n%s\ncode:\n%s", strings.Join(documentedRows, "\n"), strings.Join(routeRows, "\n"))
	}
}

func TestModels(t *testing.T) {
	s := newServer(t, "")
	for _, path := range []string{"/v1/models", "/api/v3/models/"} {
		w := do(s, req{path: path})
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		var body struct {
			Object string        `json:"object"`
			Data   []modelObject `json:"data"`
		}
		decode(t, w, &body)
		if body.Object != "list" || len(body.Data) != 5 {
			t.Fatalf("%s: %+v", path, body)
		}
		if m := body.Data[0]; m.ID != "deepseek/deepseek-chat" || m.OwnedBy != "deepseek" || m.XKind != "" {
			t.Errorf("text model: %+v", m)
		}
		if m := body.Data[1]; m.ID != "dreamina/seedance2.5" || m.XKind != provider.KindVideo {
			t.Errorf("media models should carry x_kind: %+v", m)
		}
		if m := body.Data[3]; m.ID != "ds" || m.OwnedBy != "deepseek" || m.XKind != "" {
			t.Errorf("aliases come last, as the model they name: %+v", m)
		}
		if m := body.Data[4]; m.ID != "video" || m.XKind != provider.KindVideo {
			t.Errorf("an alias of a media model should carry its x_kind: %+v", m)
		}
	}
	if strings.Contains(do(s, req{path: "/v1/models"}).Body.String(), `"x_kind":""`) {
		t.Error("text models should not carry an empty x_kind")
	}
}

func TestInfo(t *testing.T) {
	w := do(newServer(t, ""), req{path: "/", host: "localhost:8488"})
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var body struct {
		Name    string      `json:"name"`
		Version string      `json:"version"`
		BaseURL string      `json:"base_url"`
		MCPURL  string      `json:"mcp_url"`
		APIs    []infoAPI   `json:"apis"`
		Models  []infoModel `json:"models"`
	}
	decode(t, w, &body)
	if body.Name != "loom" || body.Version != "test" || body.BaseURL != "http://localhost:8488/v1" || body.MCPURL != "http://localhost:8488/mcp" {
		t.Errorf("%+v", body)
	}
	var apis []string
	for _, api := range body.APIs {
		apis = append(apis, api.Method+" "+api.Path+" "+fmt.Sprint(api.Kinds))
	}
	if got := strings.Join(apis, ","); got != "GET /v1/models [],POST /v1/chat/completions [text],POST /v1/responses [text],POST /mcp [image video]" {
		t.Errorf("apis should list the caller endpoints with the kind of model each serves: %s", got)
	}
	if len(body.Models) != 3 || body.Models[0].Kind != provider.KindText || body.Models[2].Kind != provider.KindImage {
		t.Errorf("models: %+v", body.Models)
	}
	if got := strings.Join(body.Models[2].APIs, ","); got != "/mcp" {
		t.Errorf("a model reached through the MCP tools alone has no use for the shared /v1/models; a model should list the endpoints it can be used over: %s", got)
	}
}

// A chat provider serves /v1/responses through translation.
func TestInfoListsOnlyEndpointsAConfiguredModelCanUse(t *testing.T) {
	for providersJSON, want := range map[string]string{
		`{"providers": [{"id": "deepseek", "chat": "https://api.deepseek.com", "models": ["deepseek-chat"]}]}`: "/v1/models,/v1/chat/completions,/v1/responses",
		// OpenAI decides with its text models: a decisions provider's text model gets /v1/decisions too.
		`{"providers": [{"id": "openai", "preset": "openai", "models": ["gpt-6-luna"]}]}`:                "/v1/models,/v1/chat/completions,/v1/responses,/v1/decisions",
		`{"providers": [{"id": "ark", "preset": "ark-plan", "models": [{"id": "s", "kind": "image"}]}]}`: "/v1/models,/mcp",
	} {
		catalog, err := provider.Parse([]byte(providersJSON), func(string) (string, bool) { return "", false })
		if err != nil {
			t.Fatal(err)
		}
		s := New(Options{Catalog: func() *provider.Catalog { return catalog }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
		var body struct {
			APIs []infoAPI `json:"apis"`
		}
		decode(t, do(s, req{path: "/"}), &body)
		var paths []string
		for _, api := range body.APIs {
			paths = append(paths, api.Path)
		}
		if got := strings.Join(paths, ","); got != want {
			t.Errorf("%s: apis = %s, want %s", providersJSON, got, want)
		}
	}
}

func TestLocalOnly(t *testing.T) {
	s := newServer(t, "secret")
	localRequests := []req{
		{path: "/"},
		{path: "/", host: "localhost"},
		{path: "/", remote: "[::1]:50000", host: "[::1]:8488"},
	}
	for _, request := range localRequests {
		if w := do(s, request); w.Code != http.StatusOK {
			t.Errorf("%+v should be allowed (admin endpoints ignore the key): %d %s", request, w.Code, w.Body)
		}
	}
	remoteRequests := []struct {
		request    req
		wantReason string
	}{
		{req{path: "/", remote: "192.168.1.9:50000"}, "remote address"},
		{req{path: "/", host: "evil.example:8488"}, "Host header"},
		{req{path: "/", host: "0.0.0.0:8488"}, "Host header"},
	}
	for _, tc := range remoteRequests {
		w := do(s, tc.request)
		refusal := errorOf(t, w)
		if w.Code != http.StatusForbidden || refusal.Code != "local_only" || !strings.Contains(refusal.Message, tc.wantReason) {
			t.Errorf("%+v: %d %+v", tc.request, w.Code, refusal)
		}
	}
}

func TestKeyEndpointsAreReachableFromOtherMachines(t *testing.T) {
	s := newServer(t, "secret")
	w := do(s, req{path: "/v1/models", remote: "192.168.1.9:50000", host: "loom.lan:8488", header: map[string]string{"Authorization": "Bearer secret"}})
	if w.Code != http.StatusOK {
		t.Errorf("a remote caller with the right key should reach /v1/models: %d %s", w.Code, w.Body)
	}
}

func TestKeylessMCPIsForThisMachinesOwnHostOnly(t *testing.T) {
	rebound := req{method: "POST", path: "/mcp", host: "evil.example:8488"}
	if w := do(newServer(t, ""), rebound); w.Code != http.StatusForbidden || errorOf(t, w).Code != "local_only" {
		t.Errorf("without a key, a page that rebinds its own name to this machine is refused: %d %s", w.Code, w.Body)
	}
	rebound.header = map[string]string{"Authorization": "Bearer secret"}
	if w := do(newServer(t, "secret"), rebound); w.Code == http.StatusForbidden {
		t.Errorf("with the key, another host name is another machine's way in: %d %s", w.Code, w.Body)
	}
}

func TestAPIKey(t *testing.T) {
	keyless := newServer(t, "")
	if w := do(keyless, req{path: "/v1/models"}); w.Code != http.StatusOK {
		t.Errorf("no authentication without a key: %d", w.Code)
	}

	s := newServer(t, "secret")
	cases := []struct {
		header     map[string]string
		wantStatus int
	}{
		{nil, http.StatusUnauthorized},
		{map[string]string{"Authorization": "Bearer wrong"}, http.StatusUnauthorized},
		{map[string]string{"Authorization": "Bearer secret"}, http.StatusOK},
		{map[string]string{"X-Api-Key": "secret"}, http.StatusOK},
	}
	for _, tc := range cases {
		w := do(s, req{path: "/v1/models", header: tc.header})
		if w.Code != tc.wantStatus {
			t.Errorf("%v: %d, want %d", tc.header, w.Code, tc.wantStatus)
		}
		if w.Code == http.StatusUnauthorized {
			if refusal := errorOf(t, w); refusal.Type != "authentication_error" || strings.Contains(refusal.Message, "secret") {
				t.Errorf("wrong 401 body (and it must not echo the key): %+v", refusal)
			}
		}
	}
}

func TestUnknownPathAndMethod(t *testing.T) {
	s := newServer(t, "")
	w := do(s, req{path: "/v2/foo"})
	refusal := errorOf(t, w)
	if w.Code != http.StatusNotFound || refusal.Code != "unknown_path" || !strings.Contains(refusal.Message, "Supported: GET /, GET /usage,") || !strings.Contains(refusal.Message, "POST /limits/claude-code, GET /v1/models") {
		t.Errorf("unknown paths should be 404 and list every endpoint: %d %+v", w.Code, refusal)
	}
	if refusal.Param != nil || !strings.Contains(w.Body.String(), `"param":null`) {
		t.Errorf("param should be null: %s", w.Body)
	}

	w = do(s, req{method: "POST", path: "/v1/models"})
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" || errorOf(t, w).Code != "method_not_allowed" {
		t.Errorf("a wrong method should be 405 with Allow: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("errors should be JSON too: %v", w.Header())
	}
}

func TestTextModelsServedOver(t *testing.T) {
	var ids []string
	for _, model := range textModelsServedOver(provider.Chat, newServer(t, "").options.Catalog()) {
		ids = append(ids, model.ID+":"+model.Upstream)
	}
	if got := strings.Join(ids, ","); got != "deepseek/deepseek-chat:deepseek-chat,ds:deepseek-chat" {
		t.Errorf("agents list the text models, then their aliases, a video alias left out: %s", got)
	}
}
