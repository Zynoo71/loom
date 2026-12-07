package vendors

import "github.com/Zynoo71/loom/internal/provider"

// Qwen, on Alibaba Cloud Model Studio (DashScope), and its coding plan (see the package doc). The API keeps
// conversations, but drops all of text (checked 2026-09-28).
type qwen struct{ openAICompatible }

func init() {
	register("qwen", qwen{}, map[string]provider.Preset{
		"qwen": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://dashscope.aliyuncs.com/compatible-mode/v1",
				provider.Responses: "https://dashscope.aliyuncs.com/compatible-mode/v1",
				provider.Anthropic: "https://dashscope.aliyuncs.com/apps/anthropic",
			},
			Rejects:    []string{"prompt", "background", "text.format"},
			GlobalHost: "dashscope-intl.aliyuncs.com",
		},
		"qwen-coding": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://coding.dashscope.aliyuncs.com/v1",
				provider.Anthropic: "https://coding.dashscope.aliyuncs.com/apps/anthropic",
			},
			GlobalHost: "coding-intl.dashscope.aliyuncs.com",
			IsPlan:     true,
		},
	})
	registerTile(Tile{Name: "Qwen", Group: Official, Logo: "qwen", Plans: []Plan{
		{Preset: "qwen", Label: "API", Name: "Qwen"},
		{Preset: "qwen-coding", Label: "Coding Plan", Name: "Qwen Coding Plan", Models: []string{"qwen3.7-plus"}},
	}})
}

func (qwen) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "alibaba-cn", "alibaba"), nil
}

func (qwen) MakesOwnModels() bool { return true }
