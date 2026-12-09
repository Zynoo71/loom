package vendors

import "github.com/Zynoo71/loom/internal/provider"

// Qwen, on Alibaba Cloud Model Studio (qianwenaiapi.com / qwencloudapi.com), and its Token Plan (see the package doc).
// Both speak Chat, Responses and Anthropic; Responses keeps text.format and background, but silently drops prompt
// (checked 2026-12-09 with real calls).
type qwen struct{ openAICompatible }

func init() {
	rejects := []string{"prompt"}
	register("qwen", qwen{}, map[string]provider.Preset{
		"qwen": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://maas.qianwenaiapi.com/compatible-mode/v1",
				provider.Responses: "https://maas.qianwenaiapi.com/compatible-mode/v1",
				provider.Anthropic: "https://maas.qianwenaiapi.com/apps/anthropic",
			},
			Rejects:    rejects,
			GlobalHost: "maas.qwencloudapi.com",
		},
		"qwen-plan": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1",
				provider.Responses: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1",
				provider.Anthropic: "https://token-plan.maas.qianwenaiapi.com/apps/anthropic",
			},
			Rejects:    rejects,
			GlobalHost: "token-plan.maas.qwencloudapi.com",
			IsPlan:     true,
		},
	})
	registerTile(Tile{Name: "Qwen", Group: Official, Logo: "qwen", Plans: []Plan{
		{Preset: "qwen", Label: "API", Name: "Qwen"},
		{Preset: "qwen-plan", Label: "Token Plan", Name: "Qwen Token Plan", Models: []string{"qwen3.7-plus"}},
	}})
}

func (qwen) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "alibaba-cn", "alibaba"), nil
}

func (qwen) MakesOwnModels() bool { return true }
