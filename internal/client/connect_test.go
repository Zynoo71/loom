package client

import (
	"strings"
	"testing"
)

func TestSnippetsForAllModelKindsAndProtocols(t *testing.T) {
	textModel := InfoModel{
		ID:   "ds/chat",
		Kind: "text",
		APIs: []string{"/v1/models", "/v1/chat/completions", "/v1/responses", "/v1/messages"},
	}
	snippets := SnippetsFor(textModel, Info{BaseURL: "http://127.0.0.1:8488/v1"}, "sk-loom-123")
	var names []string
	for _, snippet := range snippets {
		names = append(names, snippet.Name)
	}
	wantNames := "curl,python,node,responses,anthropic,env"
	if got := strings.Join(names, ","); got != wantNames {
		t.Errorf("text snippets = %q, want %q", got, wantNames)
	}
	if !strings.Contains(snippets[4].Code, `base_url="http://127.0.0.1:8488"`) {
		t.Errorf("anthropic snippet should drop /v1 suffix:\n%s", snippets[4].Code)
	}

	// Images and videos are made with the MCP tools: the snippets register Loom as an MCP server, at the address the
	// gateway gives, with the key only when Loom has one.
	media := Info{BaseURL: "http://127.0.0.1:8488/v1", MCPURL: "http://127.0.0.1:8488/mcp"}
	imageModel := InfoModel{ID: "ark/seedream", Kind: "image", APIs: []string{"/mcp"}}
	if got := SnippetsFor(imageModel, media, ""); len(got) != 3 || got[0].Code != "claude mcp add --transport http loom http://127.0.0.1:8488/mcp" ||
		strings.Contains(got[1].Code+got[2].Code, "Authorization") {
		t.Errorf("SnippetsFor(image) without a key = %+v", got)
	}
	videoModel := InfoModel{ID: "dm/seedance", Kind: "video", APIs: []string{"/mcp"}}
	got := SnippetsFor(videoModel, media, "sk-loom-1")
	if len(got) != 3 || !strings.Contains(got[0].Code, `--header 'Authorization: Bearer sk-loom-1'`) || !strings.Contains(got[1].Code, "tool_timeout_sec = 300") ||
		!strings.Contains(got[2].Code, `"Authorization": "Bearer sk-loom-1"`) {
		t.Errorf("SnippetsFor(video) with a key = %+v", got)
	}
	if _, err := EnvVarsFor(media, "", videoModel, EnvOptions{}); err == nil || !strings.Contains(err.Error(), "MCP") {
		t.Errorf("a media model has no environment variables: %v", err)
	}
	if view, err := ConnectView(media, "", videoModel, ConnectOptions{}); err != nil || !strings.Contains(view, "http://127.0.0.1:8488/mcp") || strings.Contains(view, "base url") {
		t.Errorf("loom connect for a media model shows the MCP address, not the base URL: %v\n%s", err, view)
	}

	sysOneModel := InfoModel{ID: "ts/jev", Kind: "decision", APIs: []string{"/v1/systemone"}}
	if got := SnippetsFor(sysOneModel, Info{BaseURL: "http://127.0.0.1:8488/v1"}, ""); len(got) != 3 || !strings.Contains(got[1].Code, "TypeSafeClient") {
		t.Errorf("SnippetsFor(systemone) = %+v, want 3 snippets with TypeSafeClient", got)
	}

	oaiDecisionModel := InfoModel{ID: "openai/gpt-6-luna", Kind: "decision", APIs: []string{"/v1/decisions"}}
	if got := SnippetsFor(oaiDecisionModel, Info{BaseURL: "http://127.0.0.1:8488/v1"}, ""); len(got) != 2 || !strings.Contains(got[1].Code, "client.decisions.create") {
		t.Errorf("SnippetsFor(decisions) = %+v, want 2 snippets with client.decisions.create", got)
	}

	anthropicOnly := InfoModel{ID: "ant/sonnet", Kind: "text", APIs: []string{"/v1/messages"}}
	if got := SnippetsFor(anthropicOnly, Info{BaseURL: "http://127.0.0.1:8488/v1/"}, `k"$'`); len(got) != 2 || !strings.Contains(got[1].Code, "ANTHROPIC_BASE_URL=http://127.0.0.1:8488") {
		t.Errorf("SnippetsFor(anthropic-only) = %+v, want anthropic env snippet without trailing slash", got)
	}

	trickyModel := InfoModel{ID: "p/it's$1", Kind: "text", APIs: []string{"/v1/chat/completions"}}
	curlCode := SnippetsFor(trickyModel, Info{BaseURL: "http://127.0.0.1:8488/v1/"}, `a"b$c`)[0].Code
	if !strings.Contains(curlCode, `'Authorization: Bearer a"b$c'`) || !strings.Contains(curlCode, `"model": "p/it'\''s$1"`) {
		t.Errorf("curl snippet quoting = %s, want single-quoted header and escaped model quote", curlCode)
	}
}

func TestConnectViewFormatSelectionAndErrors(t *testing.T) {
	info := Info{
		BaseURL: "http://127.0.0.1:8488/v1",
		APIs: []InfoAPI{
			{Method: "POST", Path: "/v1/chat/completions"},
			{Method: "POST", Path: "/v1/messages"},
		},
	}
	model := InfoModel{ID: "ds/chat", Kind: "text", APIs: []string{"/v1/chat/completions", "/v1/messages"}}
	view, err := ConnectView(info, "sk-loom-1", model, ConnectOptions{Format: "Anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	plain := plainText(view)
	for _, want := range []string{"http://127.0.0.1:8488/v1", "sk-loom-1", "from anthropic import Anthropic"} {
		if !strings.Contains(plain, want) {
			t.Errorf("ConnectView() = %q, want %q", plain, want)
		}
	}
	if _, err := ConnectView(info, "", model, ConnectOptions{Format: "nope"}); err == nil || !strings.Contains(err.Error(), "choose one of") {
		t.Errorf("ConnectView(nope) err = %v, want \"choose one of\"", err)
	}
}

func TestEnvVarsAndShellQuoting(t *testing.T) {
	info := Info{BaseURL: "http://127.0.0.1:8488/v1"}
	model := InfoModel{ID: "ds/chat", Kind: "text", APIs: []string{"/v1/chat/completions", "/v1/messages"}}

	vars, err := EnvVarsFor(info, `k\'1`, model, EnvOptions{Mode: "anthropic", ForClaude: true})
	if err != nil {
		t.Fatal(err)
	}
	if vars["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:8488" || vars["ANTHROPIC_DEFAULT_HAIKU_MODEL"] != "ds/chat" {
		t.Errorf("EnvVarsFor() = %+v, want ANTHROPIC_BASE_URL and HAIKU model", vars)
	}
	if _, hasAPIKey := vars["ANTHROPIC_API_KEY"]; hasAPIKey {
		t.Errorf("EnvVarsFor(ForClaude=true) included ANTHROPIC_API_KEY in %+v, want only ANTHROPIC_AUTH_TOKEN", vars)
	}
	posix := FormatPOSIXEnvExports(vars)
	if !strings.Contains(posix, `export ANTHROPIC_AUTH_TOKEN='k\'\''1'`) {
		t.Errorf("FormatPOSIXEnvExports() = %q, want POSIX quoted key", posix)
	}
	fish := FormatFishEnvExports(map[string]string{
		"URL":  "http://127.0.0.1:8488",
		"KEY":  `-k\'1\`,
		"FLAG": "-flag",
	})
	if !strings.Contains(fish, "set -gx -- URL http://127.0.0.1:8488") ||
		!strings.Contains(fish, `set -gx -- FLAG '-flag'`) ||
		!strings.Contains(fish, `set -gx -- KEY '-k\\\'1\\'`) {
		t.Errorf("FormatFishEnvExports() = %q, want escaped backslashes/quotes and '--'", fish)
	}

	chatOnly := InfoModel{ID: "relay/a", Kind: "text", APIs: []string{"/v1/chat/completions"}}
	if _, err := EnvVarsFor(info, "", chatOnly, EnvOptions{Mode: "anthropic"}); err == nil {
		t.Error("EnvVarsFor(anthropic on chatOnly) = nil, want error")
	}
	anthropicOnly := InfoModel{ID: "ant/sonnet", Kind: "text", APIs: []string{"/v1/messages"}}
	if _, err := EnvVarsFor(info, "", anthropicOnly, EnvOptions{Mode: "openai"}); err == nil {
		t.Error("EnvVarsFor(openai on anthropicOnly) = nil, want error")
	}
}
