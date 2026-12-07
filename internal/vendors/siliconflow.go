package vendors

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/Zynoo71/loom/internal/provider"
)

type siliconflow struct{ openAICompatible }

func init() {
	register("siliconflow", siliconflow{}, map[string]provider.Preset{
		"siliconflow": {
			Bases: map[provider.Protocol]string{
				provider.Chat:   "https://api.siliconflow.cn/v1",
				provider.Images: "https://api.siliconflow.cn/v1",
			},
			GlobalHost: "api.siliconflow.com",
		},
	})
	registerTile(Tile{Name: "SiliconFlow", Group: Relay, Logo: "siliconcloud", Plans: []Plan{{Preset: "siliconflow", Label: "API", Name: "SiliconFlow"}}})
}

// SiliconFlow drops the OpenAI fields it does not use without a word, and answers with links alone.
// Edits go to its generation endpoint, with image, image2 and image3.
func (siliconflow) ImageDialect() *ImageDialect { return &siliconFlowImages }

const siliconFlowMaxEditImages = 3

var siliconFlowImages = ImageDialect{
	Name:            "siliconflow",
	IgnoredFields:   []string{"quality", "style", "background", "output_format", "output_compression", "moderation", "partial_images"},
	AnswersURLsOnly: true,
	Edit: func(fields map[string]json.RawMessage, dataURIs []string) (string, error) {
		if len(dataURIs) > siliconFlowMaxEditImages {
			return "", fmt.Errorf("takes at most %d images to edit, got %d", siliconFlowMaxEditImages, len(dataURIs))
		}
		for i, dataURI := range dataURIs {
			field := "image"
			if i > 0 {
				field += strconv.Itoa(i + 1)
			}
			fields[field], _ = json.Marshal(dataURI)
		}
		return "/images/generations", nil
	},
}

func (siliconflow) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "siliconflow-cn", "siliconflow"), nil
}
