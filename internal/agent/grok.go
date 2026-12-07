package agent

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/provider"
)

const (
	grokModelTablePrefix     = "model."
	grokLoomTableNamePrefix  = "loom-"
	grokStartModelKey        = "models.default"
	grokLoomModelTablePrefix = grokModelTablePrefix + grokLoomTableNamePrefix
)

// grok is xAI's Grok Build CLI, configured by config.toml. Each [model.<name>] table adds an OpenAI-compatible
// model to its own (its docs: custom models), picked with /model <name>; Loom lists its models as tables named
// loom-…, and leaves [models] default, the model Grok starts with, to its user. Grok reads its configuration when
// it starts.
type grok struct{}

func (grok) info() Info {
	return Info{Protocol: provider.Chat, NeedsRestart: true, HasOwnService: true, ListsLoomModels: true}
}

func (grok) knownAgent() known.Agent { return known.Grok }

func (g grok) configPath() string { return filepath.Join(g.knownAgent().Dir(), "config.toml") }

func (g grok) startModel() (string, error) {
	doc, err := readTOML(g.configPath())
	return tomlStringValue(doc.rawValue(grokStartModelKey)), err
}

func (d tomlDoc) loomModelTables() []string {
	var tables []string
	for _, line := range d {
		if nameAndBracket, ok := strings.CutPrefix(strings.TrimSpace(line), "["+grokLoomModelTablePrefix); ok && strings.HasSuffix(nameAndBracket, "]") {
			tables = append(tables, grokLoomModelTablePrefix+strings.TrimSuffix(nameAndBracket, "]"))
		}
	}
	return tables
}

func (g grok) listedModelCount() (int, error) {
	doc, err := readTOML(g.configPath())
	if err != nil {
		return 0, err
	}
	return len(doc.loomModelTables()), nil
}

func (g grok) listModels(loom Loom) error {
	doc, err := readTOML(g.configPath())
	if err != nil {
		return err
	}
	baseURL := loom.openAIBaseURL()
	if listedTables := doc.loomModelTables(); loom.BaseURL == keepListedBaseURL && len(listedTables) > 0 {
		baseURL = tomlStringValue(doc.rawValue(listedTables[0] + ".base_url"))
	}
	doc.dropLoomModelTables()
	apiKey := loom.apiKeyOrPlaceholder()
	usedTableNames := map[string]bool{}
	for _, model := range loom.Models {
		tableName := unusedTableName(grokTableName(model.ID), usedTableNames)
		usedTableNames[tableName] = true
		doc.appendTable(grokModelTablePrefix+tableName, []string{
			"model = " + quoteTOML(model.ID),
			"base_url = " + quoteTOML(baseURL),
			"name = " + quoteTOML(model.ID+" · Loom"),
			"api_key = " + quoteTOML(apiKey),
			`api_backend = "chat_completions"`,
		})
	}
	return doc.write(g.configPath())
}

// unusedTableName numbers a name already used: two ids that read alike as table names (a/b.c and a/b-c) would
// make the file invalid.
func unusedTableName(tableName string, usedTableNames map[string]bool) string {
	unused := tableName
	for suffix := 2; usedTableNames[unused]; suffix++ {
		unused = tableName + "-" + strconv.Itoa(suffix)
	}
	return unused
}

var charsNotInBareTOMLKey = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func grokTableName(modelID string) string {
	return grokLoomTableNamePrefix + strings.Trim(charsNotInBareTOMLKey.ReplaceAllString(modelID, "-"), "-")
}

// renameStartModelProvider follows the tables' names: Sync names them after the provider's new id.
func (g grok) renameStartModelProvider(fromProviderID, toProviderID string) error {
	doc, err := readTOML(g.configPath())
	if err != nil {
		return err
	}
	startModel := tomlStringValue(doc.rawValue(grokStartModelKey))
	modelPart, isOfProvider := strings.CutPrefix(startModel, grokTableName(fromProviderID)+"-")
	if !isOfProvider {
		return nil
	}
	doc.set(grokStartModelKey, quoteTOML(grokTableName(toProviderID)+"-"+modelPart))
	return doc.write(g.configPath())
}

func (g grok) unlistModels() error {
	doc, err := readTOML(g.configPath())
	if err != nil {
		return err
	}
	doc.dropLoomModelTables()
	if strings.HasPrefix(tomlStringValue(doc.rawValue(grokStartModelKey)), grokLoomTableNamePrefix) {
		doc.delete(grokStartModelKey)
	}
	return doc.write(g.configPath())
}

func (d *tomlDoc) dropLoomModelTables() {
	for _, table := range d.loomModelTables() {
		from, to, _ := d.tableRange(table)
		firstDroppedLine := from - 1
		if firstDroppedLine > 0 && isBlank((*d)[firstDroppedLine-1]) {
			firstDroppedLine--
		}
		*d = append((*d)[:firstDroppedLine], (*d)[to:]...)
	}
}
