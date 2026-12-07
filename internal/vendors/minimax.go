package vendors

import "github.com/Zynoo71/loom/internal/provider"

// MiniMax, and its coding plan (see the package doc), told by its key alone at the API's URLs. The rejects are
// from its Responses and Anthropic docs (checked 2026-09-28).
type minimax struct{ openAICompatible }

func init() {
	bases := map[provider.Protocol]string{
		provider.Chat:      "https://api.minimaxi.com/v1",
		provider.Responses: "https://api.minimaxi.com/v1",
		provider.Anthropic: "https://api.minimaxi.com/anthropic",
	}
	rejects := []string{"stop_sequences", "mcp_servers", "container"}
	// The API registers first: a base URL given alone, the plan's being the same, is the API's.
	register("minimax", minimax{}, map[string]provider.Preset{"minimax": {Bases: bases, Rejects: rejects, GlobalHost: "api.minimax.io"}})
	register("minimax", minimax{}, map[string]provider.Preset{"minimax-plan": {Bases: bases, Rejects: rejects, GlobalHost: "api.minimax.io", IsPlan: true}})
	registerTile(Tile{Name: "MiniMax", Group: Official, Logo: "minimax", Plans: []Plan{
		{Preset: "minimax", Label: "API", Name: "MiniMax"},
		{Preset: "minimax-plan", Label: "Token Plan", Name: "MiniMax Token Plan", Models: []string{"MiniMax-M3"}},
	}})
}

func (minimax) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "minimax-cn", "minimax"), nil
}

func (minimax) MakesOwnModels() bool { return true }
