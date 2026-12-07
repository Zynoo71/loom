package text

import (
	"encoding/json"
	"slices"

	"github.com/Zynoo71/loom/internal/provider"
)

// The nearest supported effort above the one asked for, else below, as pi clamps thinking levels: none on a model
// that cannot stop reasoning is its lowest. No supported efforts means the model is unknown, and the effort stays.
func fitEffort(effort string, supportedEfforts []string) string {
	askedIndex := slices.Index(provider.ReasoningEfforts, effort)
	if len(supportedEfforts) == 0 || askedIndex < 0 || slices.Contains(supportedEfforts, effort) {
		return effort
	}
	for _, e := range provider.ReasoningEfforts[askedIndex+1:] {
		if slices.Contains(supportedEfforts, e) {
			return e
		}
	}
	for j := askedIndex - 1; j >= 0; j-- {
		if slices.Contains(supportedEfforts, provider.ReasoningEfforts[j]) {
			return provider.ReasoningEfforts[j]
		}
	}
	return effort
}

// An upstream refuses an effort its model does not know, so the effort asked for is fitted to the model. This runs
// before any translation, so it holds for the translated request too.
func (h *Passthrough) fitReasoning(ex *exchange, p *provider.Provider, upstreamModel string, request map[string]json.RawMessage) {
	fitField := func(field string, raw json.RawMessage) json.RawMessage {
		var asked string
		if json.Unmarshal(raw, &asked) != nil {
			return nil
		}
		fitted := fitEffort(asked, h.ListPrices.ReasoningEfforts(p, upstreamModel))
		if fitted == asked {
			return nil
		}
		ex.tellCaller(field + ":" + asked + "->" + fitted)
		out, _ := json.Marshal(fitted)
		return out
	}
	switch h.Protocol {
	case provider.Chat:
		if fitted := fitField("reasoning_effort", request["reasoning_effort"]); fitted != nil {
			request["reasoning_effort"] = fitted
		}
	case provider.Responses:
		var reasoning map[string]json.RawMessage
		if json.Unmarshal(request["reasoning"], &reasoning) != nil {
			return
		}
		if fitted := fitField("reasoning.effort", reasoning["effort"]); fitted != nil {
			reasoning["effort"] = fitted
			request["reasoning"], _ = json.Marshal(reasoning)
		}
	}
}
