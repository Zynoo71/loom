package vendors

import "github.com/Zynoo71/loom/internal/provider"

// Ollama, on this machine: Responses from 0.13.3, the TypeSafe format (Cloudflare's Clef) from 0.35.1. Its rejects
// are from its source (checked 2026-09-28).
type ollama struct{ openAICompatible }

func init() {
	register("ollama", ollama{}, map[string]provider.Preset{
		"ollama": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "http://127.0.0.1:11434/v1",
				provider.Responses: "http://127.0.0.1:11434/v1",
				provider.SystemOne: "http://127.0.0.1:11434",
			},
			Rejects: []string{"previous_response_id", "conversation", "prompt"},
		},
	})
	registerTile(Tile{Name: "Ollama", Group: Local, Logo: "ollama", Plans: []Plan{{Preset: "ollama", Label: "API", Name: "Ollama"}}})
}
