package vendors

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Anthropic: its own API, and an OpenAI-compatible one that is meant for testing and drops unsupported fields
// silently (checked 2026-09-28); the rejects are those its OpenAI SDK compatibility page lists, less response_format,
// which chat callers now get over Messages (ChatProtocol) as output_config.format.
type anthropic struct{ openAICompatible }

func init() {
	register("anthropic", anthropic{}, map[string]provider.Preset{
		"anthropic": {
			Bases:   map[provider.Protocol]string{provider.Chat: "https://api.anthropic.com/v1", provider.Anthropic: "https://api.anthropic.com"},
			Rejects: []string{"seed", "logprobs", "top_logprobs"},
		},
	})
	registerTile(Tile{Name: "Anthropic", Group: Official, Logo: "anthropic", Plans: []Plan{{Preset: "anthropic", Label: "API", Name: "Anthropic"}}})
}

// Anthropic's own list, GET /v1/models, wants the key as x-api-key alone, as its docs give it; its
// OpenAI-compatible endpoint lists none for an API key.
func (anthropic) Models(ctx context.Context, p *provider.Provider) ([]Model, error) {
	if !p.Speaks(provider.Anthropic) {
		return openAICompatible{}.Models(ctx, p)
	}
	request, err := upstream.NewRequest(ctx, p, provider.Anthropic, http.MethodGet, "/v1/models?limit=1000", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Del("Authorization")
	return listModels(request)
}

func (anthropic) Catalog(*provider.Provider) (string, map[string]string) { return "anthropic", nil }

// Messages. Its OpenAI-compatible endpoint has no prompt caching (its OpenAI SDK compatibility page,
// checked 2026-10-09), so a long conversation pays its whole input every turn.
func (anthropic) ChatProtocol(string, map[string]json.RawMessage) provider.Protocol {
	return provider.Anthropic
}

func (anthropic) MakesOwnModels() bool { return true }
