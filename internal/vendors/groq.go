package vendors

import "github.com/Zynoo71/loom/internal/provider"

type groq struct{ openAICompatible }

func init() {
	register("groq", groq{}, map[string]provider.Preset{
		"groq": {Bases: map[provider.Protocol]string{
			provider.Chat:      "https://api.groq.com/openai/v1",
			provider.Responses: "https://api.groq.com/openai/v1",
		}},
	})
	registerTile(Tile{Name: "Groq", Group: Relay, Logo: "groq", Plans: []Plan{{Preset: "groq", Label: "API", Name: "Groq"}}})
}

func (groq) Catalog(*provider.Provider) (string, map[string]string) { return "groq", nil }
