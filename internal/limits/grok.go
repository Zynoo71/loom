package limits

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
)

// readGrok asks grok's agent interface (ACP over stdio) for the billing its /usage shows (x.ai/billing, an
// extension, so sent as _x.ai/billing); grok answers with the login it keeps and refreshes itself.
func readGrok(ctx context.Context, agent known.Agent) (string, []Window, error) {
	billing, err := ask(ctx, agent.Command, []string{"agent", "stdio"},
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "_x.ai/billing", "params": map[string]any{}})
	if err != nil {
		return "", nil, fmt.Errorf("%s: %v", agent.Title, err)
	}
	return parseGrok(billing)
}

// parseGrok reads Grok's one allowance: a share of the credits of the current period (a week, on the unified
// billing).
func parseGrok(rawBilling json.RawMessage) (string, []Window, error) {
	var billing struct {
		Config struct {
			CreditUsagePercent float64 `json:"creditUsagePercent"`
			CurrentPeriod      struct {
				Start time.Time `json:"start"`
				End   time.Time `json:"end"`
			} `json:"currentPeriod"`
		} `json:"config"`
		Tier string `json:"subscription_tier"`
	}
	if err := json.Unmarshal(rawBilling, &billing); err != nil {
		return "", nil, fmt.Errorf("Grok answered something else: %v", err)
	}
	period := billing.Config.CurrentPeriod
	periodMinutes := int(period.End.Sub(period.Start).Round(time.Minute).Minutes())
	window := Window{Minutes: periodMinutes, UsedPercent: billing.Config.CreditUsagePercent, ResetsAt: period.End}
	return billing.Tier, []Window{window}, nil
}
