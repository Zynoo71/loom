package agent

import (
	"encoding/json"
	"path/filepath"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/provider"
)

const (
	piLoomProvider       = "loom"
	openAICompletionsAPI = "openai-completions"
)

// pi is the pi coding agent, configured by settings.json (the model it starts with) and models.json (custom
// providers, reread each time /model opens). Loom lists its models there as a "loom" provider of its own; the model
// pi starts with is its user's, picked with /model.
type pi struct{}

func (pi) info() Info { return Info{Protocol: provider.Chat, ListsLoomModels: true} }

func (pi) knownAgent() known.Agent { return known.Pi }

func (p pi) settingsPath() string { return filepath.Join(p.knownAgent().Dir(), "settings.json") }

func (p pi) modelsPath() string { return filepath.Join(p.knownAgent().Dir(), "models.json") }

func (p pi) readModelsFileAndProviders() (modelsFile, providers jsonobj.Object, err error) {
	modelsFile, err = readJSONObject(p.modelsPath())
	if err != nil {
		return nil, nil, err
	}
	providers, err = modelsFile.Object("providers")
	return modelsFile, providers, err
}

// modelsOfProvider is empty for a provider without models, or one that is not an object.
func modelsOfProvider(rawProvider json.RawMessage) []json.RawMessage {
	var parsed struct{ Models []json.RawMessage }
	_ = json.Unmarshal(rawProvider, &parsed)
	return parsed.Models
}

func (p pi) listedModelCount() (int, error) {
	_, providers, err := p.readModelsFileAndProviders()
	if err != nil {
		return 0, err
	}
	rawLoomProvider := providers.Get(piLoomProvider)
	if rawLoomProvider == nil {
		return 0, nil
	}
	return len(modelsOfProvider(rawLoomProvider)), nil
}

// listModels leaves models.json's other providers, so pi's /model reaches them all. Loom knows nothing of context
// windows or image input, so each model keeps what pi already had for it: its entry under "loom" from before, else
// the entry of another provider with the same upstream id (such as the provider that reached the upstream directly
// before); pi's defaults otherwise.
func (p pi) listModels(loom Loom) error {
	modelsFile, providers, err := p.readModelsFileAndProviders()
	if err != nil {
		return err
	}
	listedEntryByID, otherEntryByUpstreamID := map[string]jsonobj.Object{}, map[string]jsonobj.Object{}
	for _, member := range providers {
		for _, rawEntry := range modelsOfProvider(member.Value) {
			entry, err := jsonobj.Parse(rawEntry)
			if err != nil {
				continue
			}
			id := entry.String("id")
			if member.Key == piLoomProvider {
				listedEntryByID[id] = entry
			} else if _, seen := otherEntryByUpstreamID[id]; !seen {
				otherEntryByUpstreamID[id] = entry
			}
		}
	}
	entries := make([]jsonobj.Object, 0, len(loom.Models))
	for _, model := range loom.Models {
		entry, wasListed := listedEntryByID[model.ID]
		if !wasListed {
			entry = append(jsonobj.Object{}, otherEntryByUpstreamID[model.Upstream]...)
			// It reaches Loom as chat, whatever the other provider spoke.
			entry.Del("api")
			entry.Set("id", model.ID)
		}
		entries = append(entries, entry)
	}
	loomProvider, err := providers.Object(piLoomProvider)
	if err != nil {
		return err
	}
	if loom.BaseURL != keepListedBaseURL {
		loomProvider.Set("baseUrl", loom.openAIBaseURL())
	}
	loomProvider.Set("api", openAICompletionsAPI)
	loomProvider.Set("apiKey", loom.apiKeyOrPlaceholder())
	loomProvider.Set("models", entries)
	providers.Set(piLoomProvider, loomProvider)
	modelsFile.Set("providers", providers)
	return writeJSONObject(p.modelsPath(), modelsFile)
}

func (p pi) renameStartModelProvider(fromProviderID, toProviderID string) error {
	settings, err := readJSONObject(p.settingsPath())
	if err != nil || settings.String("defaultProvider") != piLoomProvider {
		return err
	}
	startModel := settings.String("defaultModel")
	renamed := modelUnderRenamedProvider(startModel, fromProviderID, toProviderID)
	if renamed == startModel {
		return nil
	}
	settings.Set("defaultModel", renamed)
	return writeJSONObject(p.settingsPath(), settings)
}

func (p pi) unlistModels() error {
	modelsFile, providers, err := p.readModelsFileAndProviders()
	if err != nil {
		return err
	}
	if providers.Get(piLoomProvider) != nil {
		providers.Del(piLoomProvider)
		modelsFile.Set("providers", providers)
		if err := writeJSONObject(p.modelsPath(), modelsFile); err != nil {
			return err
		}
	}
	settings, err := readJSONObject(p.settingsPath())
	if err != nil || settings.String("defaultProvider") != piLoomProvider {
		return err
	}
	settings.Del("defaultProvider")
	settings.Del("defaultModel")
	return writeJSONObject(p.settingsPath(), settings)
}
