package vendors

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
)

// Azure: Azure OpenAI's v1 API and Claude on Microsoft Foundry. Each account calls a resource of its own, so the
// preset's bases are templates its provider fills in with the resource's URLs, keeping the protocols it gives.
// The v1 API is OpenAI's at /openai/v1, with the key as OpenAI's SDK sends it; Claude's base is the one Foundry
// gives the Anthropic SDK. On both the model is a deployment's name (checked 2026-10-10).
type azure struct{ openAICompatible }

func init() {
	openAIBase := "https://" + provider.ResourcePlaceholder + ".openai.azure.com/openai/v1"
	register("azure", azure{}, map[string]provider.Preset{
		"azure": {Bases: map[provider.Protocol]string{
			provider.Chat:      openAIBase,
			provider.Responses: openAIBase,
			provider.Anthropic: "https://" + provider.ResourcePlaceholder + ".services.ai.azure.com/anthropic",
		}},
	})
	registerTile(Tile{Name: "Azure", Subtitle: "OpenAI · Foundry", Group: Official, Logo: "azure", Plans: []Plan{{Preset: "azure", Label: "API", Name: "Azure",
		Note: "Use your deployments' names as model names.", Resource: "Resource name"}}})
}

// GET /openai/v1/models lists every model Azure has (466 on a Foundry resource, 2026-10-10), not the resource's
// deployments, whose names the calls take; listing those needs Azure's management API.
func (azure) Models(context.Context, *provider.Provider) ([]Model, error) {
	return nil, noModelsBecause("Azure lists every model it has, not your deployments: enter your deployments' names by hand")
}

func (azure) Catalog(*provider.Provider) (string, map[string]string) { return "azure", nil }

// Foundry sells other makers' models (Grok, DeepSeek …), and lists some without a price.
func (azure) ResellsOtherMakers() bool { return true }

// A deployment is taken to be named after its model: OpenAI's are the gpt- ones.
func isOpenAIModel(model string) bool { return strings.HasPrefix(model, "gpt-") }

// OpenAI's models refuse max_tokens ("Use 'max_completion_tokens' instead", tried 2026-11-04), which older clients
// still send for the same thing.
func (azure) AdaptChatRequest(model string, request map[string]json.RawMessage) {
	maxTokens, hasMaxTokens := request["max_tokens"]
	if !hasMaxTokens || !isOpenAIModel(model) {
		return
	}
	if _, hasNewField := request["max_completion_tokens"]; !hasNewField {
		request["max_completion_tokens"] = maxTokens
	}
	delete(request, "max_tokens")
}
