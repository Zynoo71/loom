package vendors

import "github.com/Zynoo71/loom/internal/provider"

type openai struct{ openAICompatible }

func init() {
	register("openai", openai{}, map[string]provider.Preset{
		"openai": {Bases: map[provider.Protocol]string{
			provider.Chat:      "https://api.openai.com/v1",
			provider.Responses: "https://api.openai.com/v1",
			provider.Images:    "https://api.openai.com/v1",
			provider.Decisions: "https://api.openai.com/v1",
		}},
	})
	registerTile(Tile{Name: "OpenAI", Group: Official, Logo: "openai", Plans: []Plan{{Preset: "openai", Label: "API", Name: "OpenAI"}}})
	provider.RegisterKindWords(provider.KindImage, "dall-e")
	provider.RegisterKindWords(provider.KindVideo, "sora")
}

func (openai) Catalog(*provider.Provider) (string, map[string]string) { return "openai", nil }

func (openai) MakesOwnModels() bool { return true }
