package client

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/agent/known"
)

type Snippet struct {
	Name string `json:"name"`
	Code string `json:"code"`
}

type ConnectOptions struct {
	Format  string
	ShowAll bool
}

type EnvOptions struct {
	Mode      string
	ForClaude bool
}

func SnippetsFor(model InfoModel, info Info, apiKey string) []Snippet {
	if mcpURL := info.MCPURLFor(model); mcpURL != "" {
		return mcpSnippets(mcpURL, apiKey)
	}
	baseURL := strings.TrimRight(info.BaseURL, "/")
	key := apiKey
	if key == "" {
		key = "loom"
	}
	root := strings.TrimSuffix(baseURL, "/v1")
	switch model.Kind {
	case "decision":
		return decisionSnippets(model, baseURL, root, key)
	default:
		return textSnippets(model, baseURL, root, key)
	}
}

func jsonLiteral(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func curlJSONSnippet(baseURL, path, key string, bodyLines []string) string {
	body := "{\n    " + strings.Join(bodyLines, "\n    ") + "\n  }"
	return strings.Join([]string{
		fmt.Sprintf("curl %s \\", shellSingleQuote(baseURL+path)),
		fmt.Sprintf("  -H %s \\", shellSingleQuote("Authorization: Bearer "+key)),
		`  -H "Content-Type: application/json" \`,
		"  -d " + shellSingleQuote(body),
	}, "\n")
}

func pythonOpenAISnippet(baseURL, key string, rest []string) string {
	lines := []string{
		"from openai import OpenAI",
		"",
		"client = OpenAI(",
		fmt.Sprintf("    base_url=%q,", baseURL),
		fmt.Sprintf("    api_key=%q,", key),
		")",
		"",
	}
	return strings.Join(append(lines, rest...), "\n")
}

func mcpSnippets(mcpURL, apiKey string) []Snippet {
	claudeCommand := []string{"claude mcp add --transport http loom " + shellSingleQuote(mcpURL)}
	codexConfig := []string{
		"# ~/.codex/config.toml: a generation can take minutes, longer than Codex's default tool timeout",
		"[mcp_servers.loom]",
		"url = " + jsonLiteral(mcpURL),
	}
	server := map[string]any{"type": "http", "url": mcpURL}
	if apiKey != "" {
		authorization := "Bearer " + apiKey
		claudeCommand = append(claudeCommand, "  --header "+shellSingleQuote("Authorization: "+authorization))
		codexConfig = append(codexConfig, "http_headers = { Authorization = "+jsonLiteral(authorization)+" }")
		server["headers"] = map[string]string{"Authorization": authorization}
	}
	codexConfig = append(codexConfig, "tool_timeout_sec = 300")
	mcpJSON, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"loom": server}}, "", "  ")
	return []Snippet{
		{Name: "claude", Code: strings.Join(claudeCommand, " \\\n")},
		{Name: "codex", Code: strings.Join(codexConfig, "\n")},
		{Name: "json", Code: string(mcpJSON)},
	}
}

func decisionSnippets(model InfoModel, baseURL, root, key string) []Snippet {
	if slices.Contains(model.APIs, "/v1/decisions") {
		return []Snippet{
			{Name: "curl", Code: curlJSONSnippet(baseURL, "/decisions", key, []string{
				fmt.Sprintf(`"model": %s,`, jsonLiteral(model.ID)),
				`"input": "I was charged twice. Please help ASAP.",`,
				`"questions": [`,
				`  {"type": "predicate", "name": "billing", "instructions": "Is this about billing?"}`,
				`]`,
			})},
			{Name: "python", Code: pythonOpenAISnippet(baseURL, key, []string{
				"r = client.decisions.create(",
				fmt.Sprintf("    model=%q,", model.ID),
				`    input="I was charged twice. Please help ASAP.",`,
				`    questions=[{"type": "predicate", "name": "billing", "instructions": "Is this about billing?"}],`,
				")",
				"print(r.answers[0].probability)",
			})},
		}
	}
	return []Snippet{
		{Name: "curl", Code: curlJSONSnippet(baseURL, "/systemone", key, []string{
			fmt.Sprintf(`"model": %s,`, jsonLiteral(model.ID)),
			`"state": "I was charged twice. Please help ASAP.",`,
			`"questions": {`,
			`  "billing": {"type": "noul", "instructions": "Is this about billing?"}`,
			`}`,
		})},
		{Name: "python", Code: strings.Join([]string{
			"from typesafe_sdk import Noul, TypeSafeClient",
			"",
			"client = TypeSafeClient(",
			fmt.Sprintf("    base_url=%q,", root),
			fmt.Sprintf("    api_key=%q,", key),
			fmt.Sprintf("    model=%q,", model.ID),
			")",
			"",
			"r = client.system_one(",
			`    "I was charged twice. Please help ASAP.",`,
			`    {"billing": Noul(instructions="Is this about billing?")},`,
			")",
			`print(r.nouls["billing"].noul)`,
		}, "\n")},
		{Name: "env", Code: FormatPOSIXEnvExports(map[string]string{
			"TYPESAFE_BASE_URL":      root,
			"TYPESAFE_API_KEY":       key,
			"TYPESAFE_DEFAULT_MODEL": model.ID,
		})},
	}
}

func textSnippets(model InfoModel, baseURL, root, key string) []Snippet {
	hasAPI := func(path string) bool { return slices.Contains(model.APIs, path) }
	var snippets []Snippet
	if hasAPI("/v1/chat/completions") {
		snippets = append(snippets,
			Snippet{Name: "curl", Code: curlJSONSnippet(baseURL, "/chat/completions", key, []string{
				fmt.Sprintf(`"model": %s,`, jsonLiteral(model.ID)),
				`"messages": [`,
				`  {"role": "user", "content": "Hello"}`,
				`]`,
			})},
			Snippet{Name: "python", Code: pythonOpenAISnippet(baseURL, key, []string{
				"r = client.chat.completions.create(",
				fmt.Sprintf("    model=%q,", model.ID),
				`    messages=[{"role": "user", "content": "Hello"}],`,
				")",
				"print(r.choices[0].message.content)",
			})},
			Snippet{Name: "node", Code: strings.Join([]string{
				`import OpenAI from "openai";`,
				"",
				"const client = new OpenAI({",
				fmt.Sprintf("  baseURL: %q,", baseURL),
				fmt.Sprintf("  apiKey: %q,", key),
				"});",
				"",
				"const r = await client.chat.completions.create({",
				fmt.Sprintf("  model: %q,", model.ID),
				`  messages: [{ role: "user", content: "Hello" }],`,
				"});",
				"console.log(r.choices[0].message.content);",
			}, "\n")},
		)
	}
	if hasAPI("/v1/responses") {
		snippets = append(snippets, Snippet{Name: "responses", Code: pythonOpenAISnippet(baseURL, key, []string{
			"r = client.responses.create(",
			fmt.Sprintf("    model=%q,", model.ID),
			`    input="Hello",`,
			")",
			"print(r.output_text)",
		})})
	}
	if hasAPI("/v1/decisions") {
		snippets = append(snippets, Snippet{Name: "decisions", Code: pythonOpenAISnippet(baseURL, key, []string{
			"r = client.decisions.create(",
			fmt.Sprintf("    model=%q,", model.ID),
			`    input="I was charged twice. Please help ASAP.",`,
			`    questions=[{"type": "predicate", "name": "billing", "instructions": "Is this about billing?"}],`,
			")",
			"print(r.answers[0].probability)",
		})})
	}
	if hasAPI("/v1/messages") {
		snippets = append(snippets, Snippet{Name: "anthropic", Code: strings.Join([]string{
			"from anthropic import Anthropic",
			"",
			"client = Anthropic(",
			fmt.Sprintf("    base_url=%q,", root),
			fmt.Sprintf("    api_key=%q,", key),
			")",
			"",
			"r = client.messages.create(",
			fmt.Sprintf("    model=%q,", model.ID),
			"    max_tokens=1024,",
			`    messages=[{"role": "user", "content": "Hello"}],`,
			")",
			"print(r.content[-1].text)",
		}, "\n")})
	}
	if envVars, err := EnvVarsFor(Info{BaseURL: baseURL}, key, model, EnvOptions{}); err == nil {
		snippets = append(snippets, Snippet{Name: "env", Code: FormatPOSIXEnvExports(envVars)})
	}
	return snippets
}

func SelectSnippets(model InfoModel, info Info, apiKey string, options ConnectOptions) ([]Snippet, error) {
	snippets := SnippetsFor(model, info, apiKey)
	if options.ShowAll {
		return snippets, nil
	}
	if options.Format == "" {
		if len(snippets) > 0 {
			return snippets[:1], nil
		}
		return nil, nil
	}
	for _, snippet := range snippets {
		if strings.EqualFold(snippet.Name, options.Format) {
			return []Snippet{snippet}, nil
		}
	}
	var names []string
	for _, snippet := range snippets {
		names = append(names, snippet.Name)
	}
	return nil, fmt.Errorf("unknown snippet format %q for %s; choose one of: %s", options.Format, model.ID, strings.Join(names, ", "))
}

func ConnectView(info Info, apiKey string, model InfoModel, options ConnectOptions) (string, error) {
	shown, err := SelectSnippets(model, info, apiKey, options)
	if err != nil {
		return "", err
	}

	keyDisplay := muted("none: callers may send any key")
	if apiKey != "" {
		keyDisplay = apiKey
	}
	var out strings.Builder
	out.WriteString(Table([][]string{
		addressRow(info, model),
		{muted("api key"), keyDisplay},
		{muted("model"), bold(model.ID) + " " + muted("("+model.Kind+")")},
	}, ""))

	var endpointRows [][]string
	for _, api := range info.APIs {
		if slices.Contains(model.APIs, api.Path) {
			endpointRows = append(endpointRows, []string{Data.Render(api.Method), api.Path})
		}
	}
	if len(endpointRows) > 0 {
		out.WriteString("\n" + bold("Endpoints") + "\n")
		out.WriteString(Table(endpointRows, "  "))
	}
	for _, snippet := range shown {
		out.WriteString("\n" + bold(snippet.Name) + "\n")
		out.WriteString(snippet.Code + "\n")
	}
	return out.String(), nil
}

func addressRow(info Info, model InfoModel) []string {
	if mcpURL := info.MCPURLFor(model); mcpURL != "" {
		return []string{muted("mcp url"), mcpURL}
	}
	return []string{muted("base url"), info.BaseURL}
}

func EnvVarsFor(info Info, apiKey string, model InfoModel, options EnvOptions) (map[string]string, error) {
	if info.MCPURLFor(model) != "" {
		return nil, fmt.Errorf("%s is used through Loom's MCP tools, not environment variables; see loom connect %s", model.ID, model.ID)
	}
	key := apiKey
	if key == "" {
		key = "loom"
	}
	baseURL := strings.TrimRight(info.BaseURL, "/")
	root := strings.TrimSuffix(baseURL, "/v1")
	mode := strings.ToLower(options.Mode)
	if mode == "" {
		switch {
		case model.Kind == "decision" && !slices.Contains(model.APIs, "/v1/decisions") && slices.Contains(model.APIs, "/v1/systemone"):
			mode = "typesafe"
		case speaksOpenAI(model.APIs):
			mode = "openai"
		case slices.Contains(model.APIs, "/v1/messages"):
			mode = "anthropic"
		default:
			mode = "openai"
		}
	}
	switch mode {
	case "openai":
		if options.Mode != "" && len(model.APIs) > 0 && !speaksOpenAI(model.APIs) {
			return nil, fmt.Errorf("%s does not speak an OpenAI endpoint", model.ID)
		}
		return map[string]string{
			"OPENAI_BASE_URL": baseURL,
			"OPENAI_API_KEY":  key,
			"OPENAI_MODEL":    model.ID,
		}, nil
	case "anthropic":
		if !slices.Contains(model.APIs, "/v1/messages") {
			return nil, fmt.Errorf("%s does not speak anthropic", model.ID)
		}
		vars := map[string]string{
			"ANTHROPIC_BASE_URL":   root,
			"ANTHROPIC_AUTH_TOKEN": key,
			"ANTHROPIC_MODEL":      model.ID,
		}
		if options.ForClaude {
			for _, alias := range known.ClaudeCode.ModelAliases {
				vars["ANTHROPIC_DEFAULT_"+strings.ToUpper(alias)+"_MODEL"] = model.ID
			}
		} else {
			vars["ANTHROPIC_API_KEY"] = key
		}
		return vars, nil
	case "typesafe":
		if !slices.Contains(model.APIs, "/v1/systemone") {
			return nil, fmt.Errorf("%s does not speak systemone (TypeSafe)", model.ID)
		}
		return map[string]string{
			"TYPESAFE_BASE_URL":      root,
			"TYPESAFE_API_KEY":       key,
			"TYPESAFE_DEFAULT_MODEL": model.ID,
		}, nil
	default:
		return nil, fmt.Errorf("unknown env mode %q; choose openai, anthropic or typesafe", options.Mode)
	}
}

func speaksOpenAI(apis []string) bool {
	for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/decisions"} {
		if slices.Contains(apis, path) {
			return true
		}
	}
	return false
}

func FormatPOSIXEnvExports(vars map[string]string) string {
	return formatEnvExports(vars, "export %s=%s", shellSingleQuote)
}

func FormatFishEnvExports(vars map[string]string) string {
	return formatEnvExports(vars, "set -gx -- %s %s", fishSingleQuote)
}

func formatEnvExports(vars map[string]string, lineFormat string, quote func(string) string) string {
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		lines = append(lines, fmt.Sprintf(lineFormat, name, quote(vars[name])))
	}
	return strings.Join(lines, "\n")
}

func isSafeBareShellValue(value string) bool {
	if value == "" || value[0] == '-' {
		return false
	}
	for _, character := range value {
		if !((character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || strings.ContainsRune("._-/:@", character)) {
			return false
		}
	}
	return true
}

func shellSingleQuote(value string) string {
	if isSafeBareShellValue(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func fishSingleQuote(value string) string {
	if isSafeBareShellValue(value) {
		return value
	}
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}
