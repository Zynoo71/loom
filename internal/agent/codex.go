package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
)

const (
	codexLoomProvider          = "loom"
	codexModelKey              = "model"
	codexProviderKey           = "model_provider"
	codexExtractModelKey       = "memories.extract_model"
	codexConsolidationModelKey = "memories.consolidation_model"
)

// codex is OpenAI's Codex CLI, configured by config.toml. Loom owns the top-level model and model_provider, and
// its own [model_providers.loom] table, which it leaves in place on Restore. Codex speaks only Responses to a
// custom provider (wire_api "chat" is gone); Loom translates it for chat-only upstreams. It reads its configuration
// when it starts.
type codex struct{}

func (codex) info() Info {
	return Info{Protocol: provider.Responses, NeedsRestart: true, HasOwnService: true}
}

func (codex) knownAgent() known.Agent { return known.Codex }

func (c codex) configPath() string { return filepath.Join(c.knownAgent().Dir(), "config.toml") }

func (c codex) ownedFiles() []string { return []string{c.configPath()} }

// The models of the memories feature are owned too: they otherwise ask for OpenAI's own models whatever the
// provider (seen: gpt-5.6-terra for consolidation).
var codexOwnedKeys = []string{codexModelKey, codexProviderKey, codexExtractModelKey, codexConsolidationModelKey}

func (c codex) readOwnedFields() (ownedFields, error) {
	doc, err := readTOML(c.configPath())
	if err != nil {
		return nil, err
	}
	fields := ownedFields{}
	for _, key := range codexOwnedKeys {
		fields[key] = doc.rawValue(key)
	}
	return fields, nil
}

func (c codex) status(loom Loom, saved ownedFields) (Status, error) {
	current, err := c.readOwnedFields()
	if err != nil {
		return Status{}, err
	}
	status := Status{Info: infoOf(c), ThroughLoom: tomlStringValue(current[codexProviderKey]) == codexLoomProvider,
		Model: tomlStringValue(current[codexModelKey])}
	if !status.ThroughLoom {
		status.OwnModel = status.Model
	} else if saved != nil {
		status.OwnModel = tomlStringValue(saved[codexModelKey])
	}
	return status, nil
}

func (c codex) switchTo(loom Loom, choice Choice) error {
	doc, err := readTOML(c.configPath())
	if err != nil {
		return err
	}
	providerTable := []string{
		`name = "Loom"`,
		"base_url = " + quoteTOML(loom.openAIBaseURL()),
		`wire_api = "responses"`,
	}
	if loom.APIKey != "" {
		providerTable = append(providerTable, "experimental_bearer_token = "+quoteTOML(loom.APIKey))
	}
	doc.setTable("model_providers."+codexLoomProvider, providerTable)
	model := quoteTOML(choice.Model)
	doc.set(codexModelKey, model)
	doc.set(codexProviderKey, quoteTOML(codexLoomProvider))
	doc.set(codexExtractModelKey, model)
	doc.set(codexConsolidationModelKey, model)
	return doc.write(c.configPath())
}

func (c codex) writeOwnedFields(fields ownedFields) error {
	doc, err := readTOML(c.configPath())
	if err != nil {
		return err
	}
	for _, key := range codexOwnedKeys {
		if rawValue, ok := fields[key]; ok && rawValue == nil {
			doc.delete(key)
		} else if ok {
			doc.set(key, *rawValue)
		}
	}
	return doc.write(c.configPath())
}

// Without these keys Codex is back on OpenAI with its default models.
func (codex) unswitchedFields() ownedFields {
	fields := ownedFields{}
	for _, key := range codexOwnedKeys {
		fields[key] = nil
	}
	return fields
}

// tomlDoc is a TOML file as its lines. Loom only sets and deletes a few keys and replaces one table of its own,
// so it edits lines and leaves comments, order and everything else as they are. A key is named by its path:
// "model" at the top level, "memories.extract_model" in [memories].
type tomlDoc []string

const tomlTopLevel = ""

func readTOML(path string) (tomlDoc, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || len(content) == 0 {
		return tomlDoc{}, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n"), nil
}

func (d tomlDoc) write(path string) error {
	return config.WriteAtomic(path, []byte(strings.Join(d, "\n")+"\n"), privateFileMode)
}

func isTableHeader(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "[") }

func isBlank(line string) bool { return strings.TrimSpace(line) == "" }

// tableRange is the range of a table's key lines, the header left out; found is false when the table is missing.
func (d tomlDoc) tableRange(table string) (from, to int, found bool) {
	if table != tomlTopLevel {
		from = -1
		for i, line := range d {
			if strings.TrimSpace(line) == "["+table+"]" {
				from = i + 1
				break
			}
		}
		if from < 0 {
			return 0, 0, false
		}
	}
	for to = from; to < len(d) && !isTableHeader(d[to]); to++ {
	}
	return from, to, true
}

func splitKeyPath(keyPath string) (table, key string) {
	if lastDot := strings.LastIndex(keyPath, "."); lastDot >= 0 {
		return keyPath[:lastDot], keyPath[lastDot+1:]
	}
	return tomlTopLevel, keyPath
}

const noLine = -1

func (d tomlDoc) lineIndexOf(keyPath string) int {
	table, key := splitKeyPath(keyPath)
	from, to, found := d.tableRange(table)
	for i := from; found && i < to; i++ {
		if afterKey, startsWithKey := strings.CutPrefix(strings.TrimSpace(d[i]), key); startsWithKey && strings.HasPrefix(strings.TrimSpace(afterKey), "=") {
			return i
		}
	}
	return noLine
}

func (d tomlDoc) rawValue(keyPath string) *string {
	i := d.lineIndexOf(keyPath)
	if i == noLine {
		return nil
	}
	rawValue := strings.TrimSpace(strings.SplitN(d[i], "=", 2)[1])
	return &rawValue
}

func (d *tomlDoc) set(keyPath, rawValue string) {
	table, key := splitKeyPath(keyPath)
	keyLine := key + " = " + rawValue
	if i := d.lineIndexOf(keyPath); i != noLine {
		(*d)[i] = keyLine
		return
	}
	from, to, found := d.tableRange(table)
	if !found {
		d.appendTable(table, []string{keyLine})
		return
	}
	insertAt := from
	for i := from; i < to; i++ {
		if !isBlank((*d)[i]) {
			insertAt = i + 1
		}
	}
	*d = append((*d)[:insertAt], append([]string{keyLine}, (*d)[insertAt:]...)...)
}

func (d *tomlDoc) delete(keyPath string) {
	if i := d.lineIndexOf(keyPath); i != noLine {
		*d = append((*d)[:i], (*d)[i+1:]...)
	}
}

func (d *tomlDoc) setTable(table string, body []string) {
	from, to, found := d.tableRange(table)
	if !found {
		d.appendTable(table, body)
		return
	}
	linesAfterTable := append([]string{}, (*d)[to:]...)
	if len(linesAfterTable) > 0 {
		body = append(body, "")
	}
	*d = append(append((*d)[:from], body...), linesAfterTable...)
}

func (d *tomlDoc) appendTable(table string, body []string) {
	if len(*d) > 0 && !isBlank((*d)[len(*d)-1]) {
		*d = append(*d, "")
	}
	*d = append(append(*d, "["+table+"]"), body...)
}

func quoteTOML(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// tomlStringValue is the string a raw value holds, a basic or a literal one, without the comment after it; ""
// when absent.
func tomlStringValue(rawValue *string) string {
	if rawValue == nil || *rawValue == "" {
		return ""
	}
	raw := *rawValue
	switch raw[0] {
	case '"':
		var unescaped strings.Builder
		for i := 1; i < len(raw); i++ {
			if raw[i] == '\\' && i+1 < len(raw) {
				i++
			} else if raw[i] == '"' {
				break
			}
			unescaped.WriteByte(raw[i])
		}
		return unescaped.String()
	case '\'':
		if closingQuote := strings.IndexByte(raw[1:], '\''); closingQuote >= 0 {
			return raw[1 : closingQuote+1]
		}
	}
	return raw
}
