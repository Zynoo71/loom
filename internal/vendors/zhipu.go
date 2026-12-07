package vendors

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// Zhipu: its API, and the GLM Coding Plan (a coding plan, see the package doc), each a vendor of its own though one
// key serves both: the base URL decides the billing, so a plan's limits are told on the plan's provider alone, not
// on an API provider that happens to share its key. The API registers first: a base URL on the host that matches
// neither's paths is the API's.
type (
	zhipu       struct{ openAICompatible }
	zhipuCoding struct{ zhipu }
)

func init() {
	register("zhipu", zhipu{}, map[string]provider.Preset{
		"zhipu": {Bases: map[provider.Protocol]string{provider.Chat: "https://open.bigmodel.cn/api/paas/v4"}, GlobalHost: "api.z.ai"},
	})
	register("zhipu-coding", zhipuCoding{}, map[string]provider.Preset{
		"zhipu-coding": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://open.bigmodel.cn/api/coding/paas/v4",
				provider.Anthropic: "https://open.bigmodel.cn/api/anthropic",
			},
			GlobalHost: "api.z.ai",
			IsPlan:     true,
		},
	})
	registerTile(Tile{Name: "Zhipu GLM", Group: Official, Logo: "zhipu", Plans: []Plan{
		{Preset: "zhipu", Label: "API", Name: "Zhipu GLM"},
		{Preset: "zhipu-coding", Label: "Coding Plan", Name: "GLM Coding Plan", Models: []string{"glm-5.3", "glm-5.3-flash"},
			Note: "Same key as the API: the base URL decides which one is billed."},
	}})
}

// The GLM Coding Plan's limits are asked where Zhipu's own usage plugin asks, with the bare key.
func (zhipuCoding) Plan(p *provider.Provider) PlanReader {
	quotaURL := siteOrigin(p) + "/api/monitor/usage/quota/limit"
	return func(ctx context.Context, key string) (string, []Window, error) {
		body, err := getAccountJSON(ctx, quotaURL, key)
		if err != nil {
			return "", nil, fmt.Errorf("GLM Coding Plan: %v", err)
		}
		return parseZhipuPlan(body)
	}
}

// The GLM Coding Plan tells its windows apart by their unit: 3 (of which it counts 5) is hours, 6 a week.
const (
	zhipuFiveHoursUnit = 3
	zhipuWeekUnit      = 6
)

// Errors come back as HTTP 200 with success false; an account on no plan has no limits.
func parseZhipuPlan(body []byte) (plan string, windows []Window, err error) {
	var answer struct {
		Success bool   `json:"success"`
		Msg     string `json:"msg"`
		Data    struct {
			Level  string `json:"level"`
			Limits []struct {
				Unit          int     `json:"unit"`
				Percentage    float64 `json:"percentage"`
				NextResetTime int64   `json:"nextResetTime"`
			} `json:"limits"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return "", nil, fmt.Errorf("GLM Coding Plan answered something else")
	}
	if !answer.Success {
		return "", nil, fmt.Errorf("GLM Coding Plan: %s", answer.Msg)
	}
	windows = []Window{}
	for _, limit := range answer.Data.Limits {
		window := Window{UsedPercent: limit.Percentage, ResetsAt: time.UnixMilli(limit.NextResetTime)}
		switch limit.Unit {
		case zhipuFiveHoursUnit:
			window.Minutes = fiveHoursInMinutes
		case zhipuWeekUnit:
			window.Minutes = weekInMinutes
		default:
			continue
		}
		windows = append(windows, window)
	}
	if len(windows) == 0 {
		return "", nil, ErrNoPlan
	}
	return capitalizedPlanName(answer.Data.Level), windows, nil
}

// GLM-5.3 takes none and thinks a third as much (tried 2026-10-12), on the plan too.
func (zhipu) AcceptsEffortNone() bool { return true }

func (zhipu) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "zhipuai", "zai"), nil
}

func (zhipu) MakesOwnModels() bool { return true }
