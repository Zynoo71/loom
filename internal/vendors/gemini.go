package vendors

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
)

// Google Gemini: its OpenAI-compatible endpoint, in beta (checked 2026-09-28), and its decision model on its own
// Decisions API (gemini_decisions.go).
type gemini struct{ openAICompatible }

func init() {
	register("gemini", gemini{}, map[string]provider.Preset{
		"gemini": {Bases: map[provider.Protocol]string{
			provider.Chat:      "https://generativelanguage.googleapis.com/v1beta/openai",
			provider.SystemOne: "https://generativelanguage.googleapis.com",
		}},
	})
	registerTile(Tile{Name: "Gemini", Subtitle: "Google AI Studio", Group: Official, Logo: "gemini", Plans: []Plan{{Preset: "gemini", Label: "API", Name: "Gemini"}}})
	provider.RegisterKindWords(provider.KindImage, "imagen")
	provider.RegisterKindWords(provider.KindVideo, "veo-")
	provider.RegisterKindWords(provider.KindDecision, "gemini-decision")
}

// Its list names each model as its native API does (models/gemini-flash-latest); its chat takes the bare
// name too (checked 2026-10-12), which is the one its list prices are under. The list has its decision model
// (checked 2026-11-17); a provider that speaks its decisions alone lists that one.
func (g gemini) Models(ctx context.Context, p *provider.Provider) ([]Model, error) {
	if !p.Speaks(provider.Chat) && p.Speaks(provider.SystemOne) {
		return []Model{{ID: geminiDecisionModel, Kind: string(provider.KindDecision)}}, nil
	}
	models, err := g.openAICompatible.Models(ctx, p)
	for i := range models {
		models[i].ID = strings.TrimPrefix(models[i].ID, geminiNativeModelPrefix)
	}
	return models, err
}

func (gemini) Catalog(*provider.Provider) (string, map[string]string) { return "google", nil }

func (gemini) MakesOwnModels() bool { return true }

// Google accepts this in place of a tool call's own thought signature.
const geminiStandInSignature = `{"google":{"thought_signature":"skip_thought_signature_validator"}}`

// Gemini's chat refuses fields it does not know, OpenAI's store among them (pi sends store: false), and wants back
// the thought_signature its replies put on each tool call (extra_content.google), which chat clients drop (pi does):
// a request whose history has a call without one is a 400 (tried 2026-11-04). Such a call gets the stand-in
// signature; the model then reasons on without its earlier thoughts.
func (gemini) AdaptChatRequest(_ string, request map[string]json.RawMessage) {
	delete(request, "store")
	var messages []map[string]json.RawMessage
	if json.Unmarshal(request["messages"], &messages) != nil {
		return
	}
	hasChangedMessage := false
	for _, message := range messages {
		var toolCalls []map[string]json.RawMessage
		if string(message["role"]) != `"assistant"` || json.Unmarshal(message["tool_calls"], &toolCalls) != nil {
			continue
		}
		if signUnsignedToolCalls(toolCalls) {
			message["tool_calls"], _ = json.Marshal(toolCalls)
			hasChangedMessage = true
		}
	}
	if hasChangedMessage {
		request["messages"], _ = json.Marshal(messages)
	}
}

func signUnsignedToolCalls(toolCalls []map[string]json.RawMessage) (signedAny bool) {
	for _, toolCall := range toolCalls {
		var extra struct {
			Google struct {
				ThoughtSignature string `json:"thought_signature"`
			} `json:"google"`
		}
		if json.Unmarshal(toolCall["extra_content"], &extra) == nil && extra.Google.ThoughtSignature != "" {
			continue
		}
		toolCall["extra_content"] = json.RawMessage(geminiStandInSignature)
		signedAny = true
	}
	return signedAny
}
