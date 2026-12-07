package direct

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Zynoo71/loom/internal/store"
)

// codexFiles are Codex's session rollouts, live and archived. An archived one keeps its session's keys, so it is
// not counted again.
func codexFiles(dir string) ([]string, error) {
	var paths []string
	for _, sessionsDir := range []string{"sessions", "archived_sessions"} {
		rollouts, err := filesNamed(filepath.Join(dir, sessionsDir), "*.jsonl")
		if err != nil {
			return nil, err
		}
		paths = append(paths, rollouts...)
	}
	return paths, nil
}

// codexTokens is Codex's token usage: input with its cached and cache-written parts in it (OpenAI's way), output
// with its reasoning.
type codexTokens struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Reasoning  int64 `json:"reasoning_output_tokens"`
	Total      int64 `json:"total_tokens"`
}

// replayGap tells a fork's copied history from its own turns: a fork writes its parent's history at its start in
// one go, its token counts a few milliseconds apart, and its own first turn seconds after (ccusage measured
// 10–40 ms against 5.8–15.3 s).
const replayGap = time.Second

const (
	codexOwnProvider = "openai"
	// sessionOffOpenAI stands for the id of a session on another provider, whose counts are not Codex's own: Loom
	// is a provider of its own to Codex.
	sessionOffOpenAI    = "-"
	priorityServiceTier = "priority"
	standardRate        = 1.0
	// OpenAI charges twice the standard price on priority (Fast mode), as ccusage prices it.
	priorityRate = 2.0
)

var codexUsageLineMarkers = [][]byte{
	[]byte(`"session_meta"`), []byte(`"turn_context"`), []byte(`"token_count"`), []byte(`"thread_settings_applied"`),
}

func mayTellCodexUsage(line []byte) bool {
	for _, marker := range codexUsageLineMarkers {
		if bytes.Contains(line, marker) {
			return true
		}
	}
	return false
}

// readCodex reads a rollout's token counts: each tells the last request's usage (last_token_usage), under the
// model of the turn it is in. A count that repeats the running total of the one before is the same request told
// again; a fork's counts copied from its parent at its start are not its own.
func readCodex(path string) ([]store.Direct, error) {
	var rows []store.Direct
	var session, model string
	var previousTotalTokens int64 = -1
	var lastReplayedAt time.Time // zero once out of a fork's copied history
	rate := standardRate
	lineNumber := 0
	err := forEachLine(path, func(line []byte) {
		lineNumber++
		var entry struct {
			Timestamp time.Time `json:"timestamp"`
			Type      string    `json:"type"`
			Payload   struct {
				Type     string `json:"type"`
				ID       string `json:"id"`
				Forked   string `json:"forked_from_id"`
				Provider string `json:"model_provider"`
				Model    string `json:"model"`
				Settings struct {
					Tier string `json:"service_tier"`
				} `json:"thread_settings"`
				Info *struct {
					Total codexTokens  `json:"total_token_usage"`
					Last  *codexTokens `json:"last_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if !mayTellCodexUsage(line) || json.Unmarshal(line, &entry) != nil {
			return
		}
		payload := entry.Payload
		switch {
		case entry.Type == "session_meta":
			// Only the first counts: a fork's copied history may hold its parent's.
			if session != "" {
				return
			}
			session = payload.ID
			if payload.Provider != codexOwnProvider {
				session = sessionOffOpenAI
			}
			if payload.Forked != "" {
				lastReplayedAt = entry.Timestamp
			}
		case entry.Type == "turn_context":
			model = payload.Model
		case payload.Type == "thread_settings_applied":
			rate = standardRate
			if payload.Settings.Tier == priorityServiceTier {
				rate = priorityRate
			}
		case payload.Type == "token_count" && payload.Info != nil && payload.Info.Last != nil && session != "" && session != sessionOffOpenAI:
			totalTokens := payload.Info.Total.Total
			if isInReplay := !lastReplayedAt.IsZero(); isInReplay {
				if entry.Timestamp.Sub(lastReplayedAt) <= replayGap {
					lastReplayedAt, previousTotalTokens = entry.Timestamp, totalTokens
					return
				}
				lastReplayedAt = time.Time{}
			}
			if totalTokens == previousTotalTokens {
				return
			}
			previousTotalTokens = totalTokens
			request := payload.Info.Last
			uncachedInput := max(request.Input-request.Cached-request.CacheWrite, 0)
			rows = append(rows, store.Direct{Key: fmt.Sprintf("%s:%d", session, lineNumber), Time: entry.Timestamp, Model: model, Calls: 1, PriceMultiplier: rate,
				Usage: store.Usage{In: uncachedInput, Out: request.Output, CacheRead: request.Cached, CacheWrite: request.CacheWrite,
					Reasoning: request.Reasoning}})
		}
	})
	return rows, err
}
