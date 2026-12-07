package limits

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
)

// readCodex asks Codex's app server (account/rateLimits/read), which answers with the ChatGPT login Codex keeps
// and refreshes itself.
func readCodex(ctx context.Context, agent known.Agent) (string, []Window, error) {
	rateLimits, err := ask(ctx, agent.Command, []string{"app-server"},
		map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "loom", "title": "Loom", "version": "1"}}},
		map[string]any{"method": "initialized"},
		map[string]any{"id": 2, "method": "account/rateLimits/read"})
	if err != nil {
		return "", nil, fmt.Errorf("%s: %v", agent.Title, err)
	}
	return parseCodex(rateLimits)
}

// parseCodex reads Codex's limits; which windows there are depends on the plan (five hours and a week on Plus,
// thirty days on Free), each told apart by its length.
func parseCodex(rawRateLimits json.RawMessage) (string, []Window, error) {
	type rateLimitWindow struct {
		UsedPercent         float64 `json:"usedPercent"`
		WindowDurationMins  int     `json:"windowDurationMins"`
		ResetsAtUnixSeconds int64   `json:"resetsAt"`
	}
	var answer struct {
		RateLimits struct {
			PlanType  string           `json:"planType"`
			Primary   *rateLimitWindow `json:"primary"`
			Secondary *rateLimitWindow `json:"secondary"`
		} `json:"rateLimits"`
	}
	if err := json.Unmarshal(rawRateLimits, &answer); err != nil {
		return "", nil, fmt.Errorf("Codex answered something else: %v", err)
	}
	windows := []Window{}
	for _, limit := range []*rateLimitWindow{answer.RateLimits.Primary, answer.RateLimits.Secondary} {
		if limit == nil {
			continue
		}
		window := Window{Minutes: limit.WindowDurationMins, UsedPercent: limit.UsedPercent}
		if limit.ResetsAtUnixSeconds > 0 {
			window.ResetsAt = time.Unix(limit.ResetsAtUnixSeconds, 0)
		}
		windows = append(windows, window)
	}
	return capitalized(answer.RateLimits.PlanType), windows, nil
}
