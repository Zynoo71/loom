package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

var testLoom = Loom{BaseURL: "http://127.0.0.1:8488", Models: []Model{
	{ID: "ark/doubao-seed-evolving", Upstream: "doubao-seed-evolving"}, {ID: "deepseek/deepseek-flash", Upstream: "deepseek-flash"}}}

func managerWithTempAgentDirs(t *testing.T) (Manager, map[string]string) {
	t.Helper()
	dirByEnv := map[string]string{}
	for _, env := range []string{"PI_CODING_AGENT_DIR", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME"} {
		dirByEnv[env] = t.TempDir()
		t.Setenv(env, dirByEnv[env])
	}
	return Manager{ConfigDir: t.TempDir()}, dirByEnv
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPiListsLoomModelsBesideItsOwnAndUnlistsThem(t *testing.T) {
	m, dirs := managerWithTempAgentDirs(t)
	dir := dirs["PI_CODING_AGENT_DIR"]
	write(t, filepath.Join(dir, "settings.json"), `{"defaultModel": "ark-code-latest", "defaultProvider": "agent-plan", "theme": "dark"}`)
	write(t, filepath.Join(dir, "models.json"), `{"providers": {"agent-plan": {
		"api": "anthropic-messages", "apiKey": "!op read 'op://a&b'", "baseUrl": "https://ark.example/api/plan",
		"models": [{"id": "ark-code-latest"}, {"id": "doubao-seed-evolving", "contextWindow": 1048576, "input": ["text", "image"], "api": "anthropic-messages"}]}}}`)
	status, err := m.ListLoomModels("pi", testLoom)
	if err != nil {
		t.Fatal(err)
	}
	if !status.ThroughLoom || status.ListedModelCount != 2 || !status.ListsLoomModels {
		t.Errorf("status = %+v", status)
	}
	if got := read(t, filepath.Join(dir, "settings.json")); !strings.Contains(got, `"defaultProvider": "agent-plan"`) {
		t.Errorf("the model pi starts with changed: %s", got)
	}
	var modelsFile struct {
		Providers map[string]struct {
			BaseURL string           `json:"baseUrl"`
			APIKey  string           `json:"apiKey"`
			Models  []map[string]any `json:"models"`
		} `json:"providers"`
	}
	json.Unmarshal([]byte(read(t, filepath.Join(dir, "models.json"))), &modelsFile)
	if agentPlan := modelsFile.Providers["agent-plan"]; agentPlan.APIKey != "!op read 'op://a&b'" || len(agentPlan.Models) != 2 {
		t.Errorf("agent-plan changed: %+v", agentPlan)
	}
	loom := modelsFile.Providers["loom"]
	if loom.BaseURL != "http://127.0.0.1:8488/v1" || loom.APIKey != "loom" || len(loom.Models) != 2 {
		t.Fatalf("loom provider = %+v", loom)
	}
	if borrowed := loom.Models[0]; borrowed["id"] != "ark/doubao-seed-evolving" || borrowed["contextWindow"] != 1048576.0 || borrowed["api"] != nil {
		t.Errorf("borrowed model = %v", borrowed)
	}
	if unknownToPi := loom.Models[1]; len(unknownToPi) != 1 {
		t.Errorf("new model = %v", unknownToPi)
	}

	// Loom.BaseURL is left out: a sync keeps the address pi has.
	if err := m.Sync(Loom{APIKey: "sk-loom", Models: testLoom.Models[:1]}); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal([]byte(read(t, filepath.Join(dir, "models.json"))), &modelsFile)
	if loom := modelsFile.Providers["loom"]; loom.BaseURL != "http://127.0.0.1:8488/v1" || loom.APIKey != "sk-loom" || len(loom.Models) != 1 {
		t.Errorf("synced: %+v", loom)
	}

	// As pi's /model writes it when its user picks one of Loom's models.
	write(t, filepath.Join(dir, "settings.json"), `{"defaultModel": "ark/doubao-seed-evolving", "defaultProvider": "loom", "theme": "dark"}`)
	if status, err := m.UnlistLoomModels("pi"); err != nil || status.ThroughLoom || status.ListedModelCount != 0 {
		t.Errorf("%+v %v", status, err)
	}
	if got := read(t, filepath.Join(dir, "settings.json")); strings.Contains(got, "default") || !strings.Contains(got, `"theme": "dark"`) {
		t.Errorf("settings = %s", got)
	}
	if got := read(t, filepath.Join(dir, "models.json")); strings.Contains(got, `"loom"`) || !strings.Contains(got, "agent-plan") {
		t.Errorf("models = %s", got)
	}
}

func TestOmpListsLoomModelsBesideItsOwnAndUnlistsThem(t *testing.T) {
	m, _ := managerWithTempAgentDirs(t)
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	models, config := filepath.Join(dir, "models.yml"), filepath.Join(dir, "config.yml")
	write(t, models, "# mine\nproviders:\n  spark:\n    baseUrl: http://192.168.10.223:8000/v1\n    api: openai-completions\n    apiKey: dummy\n")
	write(t, config, "theme:\n  light: light\nmodelRoles:\n  default: spark/minimax-m3\n")
	status, err := m.ListLoomModels("omp", testLoom)
	if err != nil || !status.ThroughLoom || status.ListedModelCount != 2 || status.OwnModel != "spark/minimax-m3" {
		t.Fatalf("%+v %v", status, err)
	}
	got := read(t, models)
	for _, want := range []string{"# mine", "spark:", "apiKey: dummy", "  loom:\n    baseUrl: http://127.0.0.1:8488/v1\n    api: openai-completions\n    apiKey: loom\n",
		"- id: ark/doubao-seed-evolving"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}

	// Its user gave a Loom model a context window and started on it, smol on another.
	write(t, models, strings.Replace(got, "- id: ark/doubao-seed-evolving", "- id: ark/doubao-seed-evolving\n        contextWindow: 256000", 1))
	write(t, config, "theme:\n  light: light\nmodelRoles:\n  default: loom/ark/doubao-seed-evolving\n  smol: spark/minimax-m3\n")
	if err := m.Sync(Loom{APIKey: "sk-loom", Models: testLoom.Models[:1]}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, models); !strings.Contains(got, "contextWindow: 256000") || !strings.Contains(got, "apiKey: sk-loom") ||
		!strings.Contains(got, "baseUrl: http://127.0.0.1:8488/v1") || strings.Count(got, "- id:") != 1 {
		t.Errorf("synced:\n%s", got)
	}
	if err := m.RenameProvider("ark", "volc", testLoom); err != nil {
		t.Fatal(err)
	}
	if got := read(t, config); !strings.Contains(got, "default: loom/volc/doubao-seed-evolving") || !strings.Contains(got, "smol: spark/minimax-m3") {
		t.Errorf("renamed:\n%s", got)
	}

	if status, err := m.UnlistLoomModels("omp"); err != nil || status.ThroughLoom || status.OwnModel != "" {
		t.Errorf("%+v %v", status, err)
	}
	if got := read(t, models); strings.Contains(got, "loom") || !strings.Contains(got, "spark:") {
		t.Errorf("taken out:\n%s", got)
	}
	if got := read(t, config); got != "theme:\n  light: light\nmodelRoles:\n  smol: spark/minimax-m3\n" {
		t.Errorf("roles:\n%q", got)
	}
}

func TestGrokListsLoomModelsBesideItsOwnAndUnlistsThem(t *testing.T) {
	m, _ := managerWithTempAgentDirs(t)
	dir := t.TempDir()
	t.Setenv("GROK_HOME", dir)
	path := filepath.Join(dir, "config.toml")
	write(t, path, "[cli]\nhooks = true # mine\n\n[models]\ndefault = \"grok-4.7\"\n")
	// glm-5.3 and glm-5-3 read alike as table names.
	loom := Loom{BaseURL: "http://127.0.0.1:8488", Models: []Model{{ID: "deepseek/deepseek-flash"}, {ID: "zhipu/glm-5.3"}, {ID: "zhipu/glm-5-3"}}}
	status, err := m.ListLoomModels("grok", loom)
	if err != nil || !status.ThroughLoom || status.ListedModelCount != 3 || status.OwnModel != "grok-4.7" {
		t.Fatalf("%+v %v", status, err)
	}
	got := read(t, path)
	for _, want := range []string{"hooks = true # mine", `default = "grok-4.7"`, "[model.loom-deepseek-deepseek-flash]", `model = "deepseek/deepseek-flash"`,
		`base_url = "http://127.0.0.1:8488/v1"`, `api_key = "loom"`, `api_backend = "chat_completions"`, "[model.loom-zhipu-glm-5-3]", "[model.loom-zhipu-glm-5-3-2]"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if err := m.Sync(Loom{Models: loom.Models[:1]}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); strings.Count(got, "[model.loom-") != 1 || !strings.Contains(got, `base_url = "http://127.0.0.1:8488/v1"`) {
		t.Errorf("synced:\n%s", got)
	}
	write(t, path, strings.Replace(read(t, path), `default = "grok-4.7"`, `default = "loom-deepseek-deepseek-flash"`, 1))
	if status, err := m.UnlistLoomModels("grok"); err != nil || status.ThroughLoom || status.OwnModel != "" {
		t.Errorf("%+v %v", status, err)
	}
	if got := read(t, path); got != "[cli]\nhooks = true # mine\n\n[models]\n" {
		t.Errorf("taken out:\n%q", got)
	}
}

func TestClaudeCodeSwitchesToLoomAndRestoresItsSettings(t *testing.T) {
	m, dirs := managerWithTempAgentDirs(t)
	path := filepath.Join(dirs["CLAUDE_CONFIG_DIR"], "settings.json")
	original := "{\n  \"model\": \"opus[1m]\",\n  \"env\": {\n    \"DISABLE_TELEMETRY\": \"1\"\n  },\n  \"hooks\": {\n    \"Stop\": []\n  }\n}\n"
	write(t, path, original)
	status, err := m.Use("claude-code", testLoom, Choice{Model: "deepseek/deepseek-flash", Aliases: map[string]string{"haiku": "ark/doubao-seed-evolving"}})
	if err != nil {
		t.Fatal(err)
	}
	if !status.ThroughLoom || status.Model != "deepseek/deepseek-flash" || len(status.Aliases) != 1 || status.Aliases["haiku"] != "ark/doubao-seed-evolving" || status.OwnModel != "opus[1m]" {
		t.Errorf("status = %+v", status)
	}
	settings := read(t, path)
	for _, want := range []string{`"ANTHROPIC_BASE_URL": "http://127.0.0.1:8488"`, `"ANTHROPIC_AUTH_TOKEN": "loom"`, `"ANTHROPIC_DEFAULT_OPUS_MODEL": "deepseek/deepseek-flash"`,
		`"ANTHROPIC_DEFAULT_HAIKU_MODEL": "ark/doubao-seed-evolving"`, `"DISABLE_TELEMETRY": "1"`} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings.json lacks %s:\n%s", want, settings)
		}
	}
	if strings.Index(settings, `"model"`) > strings.Index(settings, `"env"`) || strings.Index(settings, `"env"`) > strings.Index(settings, `"hooks"`) {
		t.Errorf("settings.json reordered:\n%s", settings)
	}
	// /model while on Loom saves a Loom model as the settings' "model".
	settings = strings.Replace(read(t, path), `"model": "opus[1m]"`, `"model": "deepseek/deepseek-flash"`, 1)
	write(t, path, settings)
	if _, err := m.Restore("claude-code", testLoom); err != nil {
		t.Fatal(err)
	}
	if settings := read(t, path); settings != original {
		t.Errorf("restored settings.json:\n%s\nwant:\n%s", settings, original)
	}
}

func TestCodexSwitchesToLoomAndRestoresItsConfig(t *testing.T) {
	m, dirs := managerWithTempAgentDirs(t)
	path := filepath.Join(dirs["CODEX_HOME"], "config.toml")
	write(t, path, "# mine\nmodel = \"gpt-5.6-sol\" # the best\nmodel_reasoning_effort = \"low\"\n\n[mcp_servers.x]\n# keep\ncommand = \"x\"\n\n[memories]\ngenerate_memories = true\n")
	for _, model := range []string{"deepseek/deepseek-flash", "ark/doubao-seed-evolving"} {
		if _, err := m.Use("codex", Loom{BaseURL: "http://127.0.0.1:8488", APIKey: "sk-loom"}, Choice{Model: model}); err != nil {
			t.Fatal(err)
		}
	}
	config := read(t, path)
	for _, want := range []string{"# mine\nmodel = \"ark/doubao-seed-evolving\"\nmodel_reasoning_effort = \"low\"\nmodel_provider = \"loom\"\n\n[mcp_servers.x]\n# keep\n",
		"[memories]\ngenerate_memories = true\nextract_model = \"ark/doubao-seed-evolving\"\nconsolidation_model = \"ark/doubao-seed-evolving\"\n",
		"[model_providers.loom]\nname = \"Loom\"\nbase_url = \"http://127.0.0.1:8488/v1\"\nwire_api = \"responses\"\nexperimental_bearer_token = \"sk-loom\"\n"} {
		if !strings.Contains(config, want) {
			t.Errorf("config.toml lacks %q:\n%s", want, config)
		}
	}
	if strings.Count(config, "[model_providers.loom]") != 1 {
		t.Errorf("the loom table twice:\n%s", config)
	}
	status, err := m.Restore("codex", testLoom)
	if err != nil {
		t.Fatal(err)
	}
	if status.ThroughLoom || status.Model != "gpt-5.6-sol" {
		t.Errorf("restored status = %+v", status)
	}
	if config := read(t, path); !strings.HasPrefix(config, "# mine\nmodel = \"gpt-5.6-sol\" # the best\nmodel_reasoning_effort = \"low\"\n\n[mcp_servers.x]") ||
		!strings.Contains(config, "[memories]\ngenerate_memories = true\n\n") {
		t.Errorf("restored config.toml:\n%s", config)
	}
	if _, err := os.Stat(filepath.Join(m.ConfigDir, "agent-backups", "codex", "config.toml")); err != nil {
		t.Error("no backup of config.toml:", err)
	}
}

func TestBrokenFileLeftAlone(t *testing.T) {
	m, dirs := managerWithTempAgentDirs(t)
	path := filepath.Join(dirs["CLAUDE_CONFIG_DIR"], "settings.json")
	write(t, path, `{"env": `)
	if _, err := m.Use("claude-code", testLoom, Choice{Model: "x/y"}); err == nil {
		t.Fatal("no error for a broken settings.json")
	}
	if settings := read(t, path); settings != `{"env": ` {
		t.Errorf("settings.json was overwritten: %s", settings)
	}
}

func TestEveryAgentTakesItsInfoFromPackageKnown(t *testing.T) {
	var all []described
	for _, a := range switchables {
		all = append(all, a)
	}
	for _, a := range listers {
		all = append(all, a)
	}
	for _, a := range all {
		if info, entry := infoOf(a), a.knownAgent(); entry.Command == "" || info.Name != entry.Name || info.Title != entry.Title ||
			!slices.Equal(info.AliasSlots, entry.ModelAliases) || info.Logo != entry.Logo {
			t.Errorf("%s: %+v", entry.Name, info)
		}
	}
}

func TestAliasEnvKey(t *testing.T) {
	if key := aliasEnvKey("haiku"); key != "ANTHROPIC_DEFAULT_HAIKU_MODEL" {
		t.Errorf("haiku's variable: %s", key)
	}
}

func TestUseAndRestoreRejectUnknownSwitchable(t *testing.T) {
	m, _ := managerWithTempAgentDirs(t)
	if _, err := m.Use("pi", testLoom, Choice{Model: "ark/doubao-seed-evolving"}); err == nil {
		t.Error("Use(pi) = nil, want error")
	}
	if _, err := m.Restore("no-such-agent", testLoom); err == nil {
		t.Error("Restore(no-such-agent) = nil, want error")
	}
}

func TestConcurrentUsePreservesBothSavedFields(t *testing.T) {
	m, dirs := managerWithTempAgentDirs(t)
	write(t, filepath.Join(dirs["CLAUDE_CONFIG_DIR"], "settings.json"), "{\"model\": \"opus[1m]\"}\n")
	write(t, filepath.Join(dirs["CODEX_HOME"], "config.toml"), "model = \"gpt-5.6-sol\"\n")
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := m.Use("claude-code", testLoom, Choice{Model: "deepseek/deepseek-flash"})
		errs <- err
	}()
	go func() {
		defer wg.Done()
		_, err := m.Use("codex", testLoom, Choice{Model: "ark/doubao-seed-evolving"})
		errs <- err
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	saved, err := m.loadSavedFields()
	if err != nil {
		t.Fatal(err)
	}
	if saved["claude-code"] == nil || saved["codex"] == nil {
		t.Fatalf("lost a saved agent in agents.json: %+v", saved)
	}
}
