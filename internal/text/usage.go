package text

import (
	"encoding/json"

	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

// vendorUsage is the union of how vendors spell usage: chat's prompt/completion tokens, Responses' input/output
// tokens, and Anthropic's input/output tokens with its cache counts beside them. A reply uses one spelling,
// so the others read as zero.
type vendorUsage struct {
	PromptTokens         int64 `json:"prompt_tokens"`
	CompletionTokens     int64 `json:"completion_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
	InputTokens          int64 `json:"input_tokens"`
	OutputTokens         int64 `json:"output_tokens"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"` // DeepSeek
	PromptTokensDetails  struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"` // OpenRouter and others
	} `json:"prompt_tokens_details"`
	InputTokensDetails struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
	// Anthropic: input_tokens already leaves these out.
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

// Loom's convention: input excludes cache hits and cache writes.
func parseUsage(raw json.RawMessage) (store.Usage, bool) {
	var reported vendorUsage
	if !isPresent(raw) || json.Unmarshal(raw, &reported) != nil {
		return store.Usage{}, false
	}
	// OpenAI's spellings count cache hits and writes inside the input; Anthropic's count them beside it.
	cacheReadTokens := max(reported.PromptTokensDetails.CachedTokens+reported.InputTokensDetails.CachedTokens, reported.PromptCacheHitTokens)
	cacheWriteTokens := reported.PromptTokensDetails.CacheWriteTokens + reported.InputTokensDetails.CacheWriteTokens
	usage := store.Usage{
		In:         max(0, reported.PromptTokens+reported.InputTokens-cacheReadTokens-cacheWriteTokens),
		Out:        reported.CompletionTokens + reported.OutputTokens,
		CacheRead:  cacheReadTokens + reported.CacheReadInputTokens,
		CacheWrite: cacheWriteTokens + reported.CacheCreationInputTokens,
		Reasoning:  reported.CompletionTokensDetails.ReasoningTokens + reported.OutputTokensDetails.ReasoningTokens,
	}
	// Chat's completion tokens count the reasoning, except on Gemini (which tells it in the total alone) and Grok
	// (which tells it apart, in reasoning_tokens), checked 2026-10-12: what the total holds beyond the prompt and
	// the completion is reasoning, output that is charged.
	hiddenReasoningTokens := reported.TotalTokens - reported.PromptTokens - reported.CompletionTokens
	if reported.PromptTokens > 0 && hiddenReasoningTokens > 0 {
		usage.Out += hiddenReasoningTokens
		usage.Reasoning = max(usage.Reasoning, hiddenReasoningTokens)
	}
	return usage, true
}

// The cost the upstream reports in its usage wins (its vendor's ReportedCostUSD); else the price in providers.json,
// else the vendor's list price, else the call stays unpriced.
func priceCall(call *store.Call, p *provider.Provider, catalog *provider.Catalog, listPrices *listprice.Book, rawUsage json.RawMessage) {
	if reported := vendors.Of(p).ReportedCostUSD(rawUsage); reported != nil {
		call.Cost, call.Currency, call.Priced = *reported, "USD", true
		return
	}
	if listPrice, ok := listPrices.PriceOf(catalog, p, call.Model, call.UpstreamModel); ok {
		u := call.Usage
		call.Cost, call.Currency, call.Priced = listPrice.Cost(u.In, u.Out, u.CacheRead, u.CacheWrite), listPrice.Currency, true
	}
}
