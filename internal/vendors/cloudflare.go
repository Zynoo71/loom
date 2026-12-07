package vendors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Cloudflare: Workers AI, on the account's REST API (checked 2026-10-15). Its text models are at the OpenAI-compatible
// /ai/v1, chat only: its Responses takes two models, without streaming, so Responses callers are translated to chat.
// Its Clef decision models take requests in the TypeSafe format and give its answers, but at /ai/run/<model>, each
// answer inside Cloudflare's {"result", "success", "errors"}; the model is named in full in the path and by its short
// name in the body. The bases are templates, the account's id in place of the placeholder; the key is an API token
// that may use Workers AI. Clef's output is free; the text models' prices are on models.dev.
type cloudflare struct{ openAICompatible }

func init() {
	accountAIBase := "https://api.cloudflare.com/client/v4/accounts/" + provider.ResourcePlaceholder + "/ai"
	register("cloudflare", cloudflare{}, map[string]provider.Preset{
		"cloudflare": {Bases: map[provider.Protocol]string{provider.Chat: accountAIBase + "/v1", provider.SystemOne: accountAIBase}},
	})
	registerTile(Tile{Name: "Cloudflare", Subtitle: "Workers AI", Group: Official, Logo: "cloudflare", Plans: []Plan{{Preset: "cloudflare", Label: "API", Name: "Cloudflare",
		Note: "The API token needs Workers AI permission.", Resource: "Account ID", KeyIsAPIToken: true}}})
	provider.RegisterKindWords(provider.KindDecision, "clef")
}

// Cloudflare's own models are named under this prefix; a model named without it is one of them.
const cloudflareOwnModelPrefix = "@cf/cloudflare/"

// Per million input tokens, by the decision model's short name.
var clefInputPriceUSDByModel = map[string]float64{"clef": 0.24, "clef-flash": 0.038}

// The text generation models come from GET /ai/models/search, which can answer in OpenRouter's format
// ({"data": [{"id"}]}); the decision models are in no list.
func (cloudflare) Models(ctx context.Context, p *provider.Provider) ([]Model, error) {
	var models []Model
	if accountAIBase, speaksChat := strings.CutSuffix(p.Bases[provider.Chat], "/v1"); speaksChat {
		request, err := upstream.NewRequest(ctx, p, provider.Chat, http.MethodGet, "", nil)
		if err != nil {
			return nil, err
		}
		search := url.Values{"task": {"Text Generation"}, "format": {"openrouter"}, "per_page": {"1000"}}
		request.URL, err = url.Parse(accountAIBase + "/models/search?" + search.Encode())
		if err != nil {
			return nil, err
		}
		if models, err = listModels(request); err != nil {
			return nil, err
		}
	}
	if p.Speaks(provider.SystemOne) {
		for _, decisionModel := range []string{"clef", "clef-flash"} {
			isListed := slices.ContainsFunc(models, func(listed Model) bool {
				return strings.TrimPrefix(listed.ID, cloudflareOwnModelPrefix) == decisionModel
			})
			if !isListed {
				models = append(models, Model{ID: decisionModel, Kind: string(provider.KindDecision)})
			}
		}
	}
	return models, nil
}

func (cloudflare) Catalog(*provider.Provider) (string, map[string]string) {
	return "cloudflare-workers-ai", nil
}

// The path takes the model's full name, @cf/cloudflare/clef, and the body its short one, clef: Clef refuses the full
// one there.
func (cloudflare) SystemOne(model string) (string, string) {
	if !strings.HasPrefix(model, "@") {
		return "/run/" + cloudflareOwnModelPrefix + model, model
	}
	return "/run/" + model, strings.TrimPrefix(model, cloudflareOwnModelPrefix)
}

func (cloudflare) SystemOneResult(_ string, body []byte) []byte {
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(body, &envelope) != nil || len(envelope.Result) == 0 {
		return body
	}
	return envelope.Result
}

func (cloudflare) ListPrice(model string) (provider.Price, bool) {
	inputPrice, ok := clefInputPriceUSDByModel[strings.TrimPrefix(model, cloudflareOwnModelPrefix)]
	return provider.Price{Unit: provider.UnitMillionTokens, In: inputPrice, Currency: "USD"}, ok
}
