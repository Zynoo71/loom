package vendors

import (
	"encoding/json"
	"fmt"

	"github.com/Zynoo71/loom/internal/provider"
)

type xai struct{ openAICompatible }

func init() {
	register("xai", xai{}, map[string]provider.Preset{
		"xai": {Bases: map[provider.Protocol]string{
			provider.Chat:      "https://api.x.ai/v1",
			provider.Responses: "https://api.x.ai/v1",
			provider.Images:    "https://api.x.ai/v1",
		}},
	})
	registerTile(Tile{Name: "xAI", Group: Official, Logo: "grok", Plans: []Plan{{Preset: "xai", Label: "API", Name: "xAI"}}})
}

const xaiTicksPerUSD = 1e10

// xAI reports usage.cost_in_usd_ticks in every modality.
func (xai) ReportedCostUSD(usage json.RawMessage) *float64 {
	var reported struct {
		Ticks *int64 `json:"cost_in_usd_ticks"`
	}
	if json.Unmarshal(usage, &reported) != nil || reported.Ticks == nil {
		return nil
	}
	costUSD := float64(*reported.Ticks) / xaiTicksPerUSD
	return &costUSD
}

// xAI drops the OpenAI fields it does not use without a word. Edits go to its own /images/edits, which
// takes JSON only: image (or images) as {type: image_url, url}.
func (xai) ImageDialect() *ImageDialect { return &xaiImages }

var xaiImages = ImageDialect{
	Name:          "xai",
	IgnoredFields: []string{"style", "background", "output_format", "output_compression", "moderation", "partial_images"},
	AspectRatios:  []string{"1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2", "9:19.5", "19.5:9", "9:20", "20:9", "1:2", "2:1", "21:9", "5:2"},
	Resolution: func(longSidePixels int) (string, error) {
		switch {
		case longSidePixels <= largestOpenAISidePixels:
			return "", nil
		case longSidePixels <= sidePixels2K:
			return "2k", nil
		}
		return "", fmt.Errorf("xai makes images of at most 2048 pixels a side")
	},
	Edit: func(fields map[string]json.RawMessage, dataURIs []string) (string, error) {
		references := make([]map[string]string, len(dataURIs))
		for i, dataURI := range dataURIs {
			references[i] = map[string]string{"type": "image_url", "url": dataURI}
		}
		if len(references) == 1 {
			fields["image"], _ = json.Marshal(references[0])
		} else {
			fields["images"], _ = json.Marshal(references)
		}
		return "/images/edits", nil
	},
}

func (xai) Catalog(*provider.Provider) (string, map[string]string) { return "xai", nil }

func (xai) MakesOwnModels() bool { return true }
