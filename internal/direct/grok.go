package direct

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/Zynoo71/loom/internal/store"
)

// grokFiles are the updates of Grok's sessions: sessions/<cwd>/<session>/updates.jsonl.
func grokFiles(dir string) ([]string, error) {
	return filesNamed(filepath.Join(dir, "sessions"), "updates.jsonl")
}

const (
	grokTurnCompleted = "turn_completed"
	// Grok tells a turn's cost in costUsdTicks, each a ten-billionth of a dollar.
	usdTicksPerDollar = 1e10
)

// readGrok reads a session's finished turns: each tells its usage by model (inputs with their cached part in them,
// outputs with their reasoning) and, from xAI's own service, what it cost. Only those with a cost count: through
// Loom, a turn tells none. A turn killed before it ends tells nothing.
func readGrok(path string) ([]store.Direct, error) {
	var rows []store.Direct
	err := forEachLine(path, func(line []byte) {
		if !bytes.Contains(line, []byte(`"`+grokTurnCompleted+`"`)) {
			return
		}
		var entry struct {
			TimestampSeconds int64 `json:"timestamp"`
			Params           struct {
				SessionID string `json:"sessionId"`
				Update    struct {
					Kind     string `json:"sessionUpdate"`
					PromptID string `json:"prompt_id"`
					Usage    struct {
						Models map[string]struct {
							Input        int64  `json:"inputTokens"`
							Output       int64  `json:"outputTokens"`
							CacheRead    int64  `json:"cachedReadTokens"`
							CacheCreate  int64  `json:"cacheCreationTokens"`
							Reasoning    int64  `json:"reasoningTokens"`
							Calls        int    `json:"modelCalls"`
							CostUSDTicks *int64 `json:"costUsdTicks"`
						} `json:"modelUsage"`
					} `json:"usage"`
				} `json:"update"`
				Meta struct {
					EventID          string `json:"eventId"`
					AgentTimestampMs int64  `json:"agentTimestampMs"`
				} `json:"_meta"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Params.Update.Kind != grokTurnCompleted {
			return
		}
		params := entry.Params
		at := time.UnixMilli(params.Meta.AgentTimestampMs)
		if params.Meta.AgentTimestampMs == 0 {
			at = time.Unix(entry.TimestampSeconds, 0)
		}
		turnKey := params.Meta.EventID
		if turnKey == "" {
			turnKey = params.SessionID + ":" + params.Update.PromptID
		}
		for model, usage := range params.Update.Usage.Models {
			if usage.CostUSDTicks == nil {
				continue
			}
			uncachedInput := max(usage.Input-usage.CacheRead-usage.CacheCreate, 0)
			rows = append(rows, store.Direct{Key: turnKey + ":" + model, Time: at, Model: model,
				Calls: max(usage.Calls, 1), Usage: store.Usage{In: uncachedInput, Out: usage.Output,
					CacheRead: usage.CacheRead, CacheWrite: usage.CacheCreate, Reasoning: usage.Reasoning},
				Cost: float64(*usage.CostUSDTicks) / usdTicksPerDollar, Currency: "USD", Priced: true})
		}
	})
	return rows, err
}
