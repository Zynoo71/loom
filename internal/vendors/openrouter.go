package vendors

import (
	"encoding/json"
	"fmt"

	"github.com/Zynoo71/loom/internal/provider"
)

// OpenRouter. Its TypeSafe-format endpoint serves TypeSafe's Jev as typesafe/jev-1.13 and reports the cost in usage,
// as its chat does (checked 2026-10-15); its model list leaves Jev out.
type openrouter struct{ openAICompatible }

func init() {
	register("openrouter", openrouter{}, map[string]provider.Preset{
		"openrouter": {Bases: map[provider.Protocol]string{
			provider.Chat:      "https://openrouter.ai/api/v1",
			provider.Responses: "https://openrouter.ai/api/v1",
			provider.Anthropic: "https://openrouter.ai/api",
			provider.Images:    "https://openrouter.ai/api/v1",
			provider.SystemOne: "https://openrouter.ai/api",
		}},
	})
	registerTile(Tile{Name: "OpenRouter", Group: Relay, Logo: "openrouter", Plans: []Plan{{Preset: "openrouter", Label: "API", Name: "OpenRouter"}}})
}

func (openrouter) Balance(p *provider.Provider) BalanceReader {
	return bearerBalanceReader(siteOrigin(p)+"/api/v1/credits", parseOpenRouterBalance)
}

// OpenRouter tells the credits bought and used, in dollars, not what is left.
func parseOpenRouterBalance(body []byte) (*Balance, error) {
	var answer struct {
		Data *struct {
			Credits float64 `json:"total_credits"`
			Used    float64 `json:"total_usage"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.Data == nil {
		return nil, errNotABalance
	}
	return &Balance{Currency: "USD", Amount: answer.Data.Credits - answer.Data.Used,
		Parts: []Part{{"Credits", answer.Data.Credits}, {"Used", answer.Data.Used}}}, nil
}

// OpenRouter's usage.cost is in dollars.
func (openrouter) ReportedCostUSD(usage json.RawMessage) *float64 {
	var reported struct {
		Cost *float64 `json:"cost"`
	}
	if json.Unmarshal(usage, &reported) != nil {
		return nil
	}
	return reported.Cost
}

// OpenRouter drops the OpenAI fields it does not use without a word, and answers with b64_json alone.
// Its image models differ in the ratios and resolutions they take; these are all of them, and a model that
// lacks one says so. Edits go to its generation endpoint, with input_references.
func (openrouter) ImageDialect() *ImageDialect { return &openRouterImages }

var openRouterImages = ImageDialect{
	Name:          "openrouter",
	IgnoredFields: []string{"style", "moderation", "partial_images"},
	AspectRatios: []string{"1:1", "4:3", "3:4", "16:9", "9:16", "3:2", "2:3", "21:9", "9:21", "4:5", "5:4", "2:1", "1:2",
		"9:19.5", "19.5:9", "9:20", "20:9", "1:4", "4:1", "1:8", "8:1"},
	Resolution: func(longSidePixels int) (string, error) {
		switch {
		case longSidePixels <= largestOpenAISidePixels:
			return "", nil
		case longSidePixels <= sidePixels2K:
			return "2K", nil
		case longSidePixels <= sidePixels4K:
			return "4K", nil
		}
		return "", fmt.Errorf("openrouter makes images of at most 4096 pixels a side")
	},
	AnswersB64Only: true,
	Edit: func(fields map[string]json.RawMessage, dataURIs []string) (string, error) {
		references := make([]map[string]any, len(dataURIs))
		for i, dataURI := range dataURIs {
			references[i] = map[string]any{"type": "image_url", "image_url": map[string]string{"url": dataURI}}
		}
		fields["input_references"], _ = json.Marshal(references)
		return "/images/generations", nil
	},
}

func (openrouter) Catalog(*provider.Provider) (string, map[string]string) { return "openrouter", nil }
