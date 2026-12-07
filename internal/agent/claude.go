package agent

import (
	"path/filepath"
	"strings"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/provider"
)

// claudeCode is configured by settings.json. Loom owns the gateway variables in its env: set there, they win over
// the claude.ai login and the settings' own "model", both of which stay as they are; without them Claude Code goes
// back to those (its gateway docs). Loom owns that "model" too, as CC Switch does: /model saves its pick there, and
// one made on Loom names a Loom model, so going Direct puts back the one it had before.
type claudeCode struct{}

const (
	claudeBaseURLEnvKey   = "ANTHROPIC_BASE_URL"
	claudeAuthTokenEnvKey = "ANTHROPIC_AUTH_TOKEN"
	claudeModelEnvKey     = "ANTHROPIC_MODEL"
	claudeSettingsEnvKey  = "env"
	claudeSettingsModel   = "model"
)

func (claudeCode) info() Info {
	return Info{Protocol: provider.Anthropic, HasOwnService: true}
}

func (claudeCode) knownAgent() known.Agent { return known.ClaudeCode }

func (c claudeCode) settingsPath() string {
	return filepath.Join(c.knownAgent().Dir(), "settings.json")
}

func (c claudeCode) ownedFiles() []string { return []string{c.settingsPath()} }

func claudeEnvKeys() []string {
	keys := []string{claudeBaseURLEnvKey, claudeAuthTokenEnvKey, claudeModelEnvKey}
	for _, alias := range known.ClaudeCode.ModelAliases {
		keys = append(keys, aliasEnvKey(alias))
	}
	return keys
}

// aliasEnvKey is the variable Claude Code resolves a model alias through. Each alias must be pinned to a Loom
// model: background work runs on haiku, and an unpinned alias reaches Loom as a Claude id it does not know.
func aliasEnvKey(alias string) string {
	return "ANTHROPIC_DEFAULT_" + strings.ToUpper(alias) + "_MODEL"
}

func (c claudeCode) readSettingsAndEnv() (settings, env jsonobj.Object, err error) {
	settings, err = readJSONObject(c.settingsPath())
	if err != nil {
		return nil, nil, err
	}
	env, err = settings.Object(claudeSettingsEnvKey)
	return settings, env, err
}

func claudeOwnedFieldsFrom(settings, env jsonobj.Object) ownedFields {
	fields := ownedFields{claudeSettingsModel: fieldText(settings, claudeSettingsModel)}
	for _, key := range claudeEnvKeys() {
		fields[key] = fieldText(env, key)
	}
	return fields
}

func (c claudeCode) readOwnedFields() (ownedFields, error) {
	settings, env, err := c.readSettingsAndEnv()
	if err != nil {
		return nil, err
	}
	return claudeOwnedFieldsFrom(settings, env), nil
}

func (c claudeCode) status(loom Loom, saved ownedFields) (Status, error) {
	settings, env, err := c.readSettingsAndEnv()
	if err != nil {
		return Status{}, err
	}
	current := claudeOwnedFieldsFrom(settings, env)
	settingsModel := settings.String(claudeSettingsModel)
	status := Status{Info: c.info(), ThroughLoom: jsonStringValue(current[claudeBaseURLEnvKey]) == loom.BaseURL}
	if !status.ThroughLoom {
		status.Model = claudeOwnModel(current, settingsModel)
		status.OwnModel = status.Model
		return status, nil
	}
	status.Model = jsonStringValue(current[claudeModelEnvKey])
	for _, alias := range known.ClaudeCode.ModelAliases {
		if aliasModel := jsonStringValue(current[aliasEnvKey(alias)]); aliasModel != status.Model {
			if status.Aliases == nil {
				status.Aliases = map[string]string{}
			}
			status.Aliases[alias] = aliasModel
		}
	}
	if saved != nil {
		status.OwnModel = claudeOwnModel(saved, settingsModel)
	} else {
		status.OwnModel = settingsModel
	}
	return status, nil
}

// claudeOwnModel prefers ANTHROPIC_MODEL: fields that have one were set for another gateway, where it wins over
// the settings' "model".
func claudeOwnModel(fields ownedFields, settingsModel string) string {
	if gatewayModel := jsonStringValue(fields[claudeModelEnvKey]); gatewayModel != "" {
		return gatewayModel
	}
	if model, ok := fields[claudeSettingsModel]; ok {
		return jsonStringValue(model)
	}
	return settingsModel
}

func (c claudeCode) switchTo(loom Loom, choice Choice) error {
	fields := ownedFields{
		claudeBaseURLEnvKey:   jsonStringField(loom.BaseURL),
		claudeAuthTokenEnvKey: jsonStringField(loom.apiKeyOrPlaceholder()),
		claudeModelEnvKey:     jsonStringField(choice.Model),
	}
	for _, alias := range known.ClaudeCode.ModelAliases {
		aliasModel := choice.Aliases[alias]
		if aliasModel == "" {
			aliasModel = choice.Model
		}
		fields[aliasEnvKey(alias)] = jsonStringField(aliasModel)
	}
	return c.writeOwnedFields(fields)
}

func (c claudeCode) writeOwnedFields(fields ownedFields) error {
	settings, env, err := c.readSettingsAndEnv()
	if err != nil {
		return err
	}
	for _, key := range claudeEnvKeys() {
		if text, ok := fields[key]; ok {
			putField(&env, key, text)
		}
	}
	settings.Set(claudeSettingsEnvKey, env)
	if text, ok := fields[claudeSettingsModel]; ok {
		putField(&settings, claudeSettingsModel, text)
	}
	return writeJSONObject(c.settingsPath(), settings)
}

// Without the gateway variables and a model of its own, Claude Code is back on its own login and its account's
// default model.
func (claudeCode) unswitchedFields() ownedFields {
	fields := ownedFields{claudeSettingsModel: nil}
	for _, key := range claudeEnvKeys() {
		fields[key] = nil
	}
	return fields
}
