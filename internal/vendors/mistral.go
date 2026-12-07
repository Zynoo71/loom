package vendors

import "github.com/Zynoo71/loom/internal/provider"

type mistral struct{ openAICompatible }

func init() {
	register("mistral", mistral{}, map[string]provider.Preset{
		"mistral": {Bases: map[provider.Protocol]string{provider.Chat: "https://api.mistral.ai/v1"}},
	})
	registerTile(Tile{Name: "Mistral", Group: Official, Logo: "mistral", Plans: []Plan{{Preset: "mistral", Label: "API", Name: "Mistral"}}})
}

func (mistral) Catalog(*provider.Provider) (string, map[string]string) { return "mistral", nil }

func (mistral) MakesOwnModels() bool { return true }
