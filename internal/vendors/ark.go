package vendors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// Volcengine Ark: pay-as-you-go, the Agent Plan and the Coding Plan, each a vendor of its own on one host, told
// apart by their paths: a plan's limits are told on its own provider. Pay-as-you-go registers first: a base URL on
// the host that matches none of their paths is pay-as-you-go. Its Responses rejects unknown fields itself, so it
// needs no rejects.
type (
	ark       struct{ openAICompatible }
	arkPlan   struct{ ark }
	arkCoding struct{ ark }
)

func init() {
	register("ark", ark{}, map[string]provider.Preset{
		"ark": {Bases: map[provider.Protocol]string{
			provider.Chat:      "https://ark.cn-beijing.volces.com/api/v3",
			provider.Responses: "https://ark.cn-beijing.volces.com/api/v3",
			provider.Anthropic: "https://ark.cn-beijing.volces.com/api/compatible",
			provider.Ark:       "https://ark.cn-beijing.volces.com/api/v3",
		}},
	})
	// The Agent Plan subscription, on a key of its own: its images and video over the API, its text models in
	// coding tools only, as a coding plan's (see the package doc). Its Responses was checked with real calls.
	register("ark-plan", arkPlan{}, map[string]provider.Preset{
		"ark-plan": {IsPlan: true, Bases: map[provider.Protocol]string{
			provider.Chat:      "https://ark.cn-beijing.volces.com/api/plan/v3",
			provider.Responses: "https://ark.cn-beijing.volces.com/api/plan/v3",
			provider.Anthropic: "https://ark.cn-beijing.volces.com/api/plan",
			provider.Ark:       "https://ark.cn-beijing.volces.com/api/plan/v3",
		}},
	})
	// The Coding Plan: the key is the same as pay-as-you-go, the base URL decides the billing.
	register("ark-coding", arkCoding{}, map[string]provider.Preset{
		"ark-coding": {IsPlan: true, Bases: map[provider.Protocol]string{
			provider.Chat:      "https://ark.cn-beijing.volces.com/api/coding/v3",
			provider.Anthropic: "https://ark.cn-beijing.volces.com/api/coding",
		}},
	})
	registerTile(Tile{Name: "Volcengine Ark", Group: Official, Logo: "volcengine", Plans: []Plan{
		{Preset: "ark", Label: "API", Name: "Volcengine Ark"},
		{Preset: "ark-coding", Label: "Coding Plan", Name: "Ark Coding Plan", Models: []string{"ark-code-latest"},
			Note: "Same key as the API: the base URL decides which one is billed."},
		{Preset: "ark-plan", Label: "Agent Plan", Name: "Ark Agent Plan"},
	}})
	provider.RegisterKindWords(provider.KindImage, "seedream")
	provider.RegisterKindWords(provider.KindVideo, "seedance")
}

// ark-code-latest picks a model for each request and is priced as Doubao Seed Evolving.
func (ark) Catalog(*provider.Provider) (string, map[string]string) {
	return "volcengine", map[string]string{"ark-code-latest": "doubao-seed-evolving"}
}

// The Agent Plan counts its limits in its fuel points (AFP).
func (arkPlan) Plan(*provider.Provider) PlanReader { return arkcliPlanReader("agent-plan") }

func (arkCoding) Plan(*provider.Provider) PlanReader { return arkcliPlanReader("coding-plan") }

// A plan's limits are read with Volcengine's own CLI, `arkcli usage plan`: an inference key cannot (the account's
// usage takes its SSO login or a signed AK/SK), and arkcli keeps that login itself. Nil without arkcli.
func arkcliPlanReader(product string) PlanReader {
	arkcliPath, err := exec.LookPath("arkcli")
	if err != nil {
		return nil
	}
	return func(ctx context.Context, _ string) (string, []Window, error) {
		output, err := exec.CommandContext(ctx, arkcliPath, "usage", "plan", "--product", product, "--format", "json").Output()
		if len(output) == 0 && err != nil {
			return "", nil, fmt.Errorf("arkcli: %v", err)
		}
		return parseArkPlan(output)
	}
}

// parseArkPlan reads `arkcli usage plan --format json`. Each period is a share used; the Coding Plan calls its five
// hours a session.
func parseArkPlan(arkcliOutput []byte) (plan string, windows []Window, err error) {
	var answer struct {
		OK    *bool `json:"ok"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Items []struct {
			Tier       string          `json:"tier"`
			Subscribed bool            `json:"subscribed"`
			Error      json.RawMessage `json:"error"`
			Periods    []struct {
				Label   string    `json:"label"`
				Percent float64   `json:"percent"`
				ResetAt time.Time `json:"reset_at"`
			} `json:"periods"`
		} `json:"items"`
	}
	if err := json.Unmarshal(arkcliOutput, &answer); err != nil {
		return "", nil, errors.New("arkcli answered something else")
	}
	if answer.Error != nil {
		return "", nil, arkcliError(answer.Error.Message)
	}
	if len(answer.Items) == 0 {
		return "", nil, ErrNoPlan
	}
	// An item that could not be read tells it as not subscribed, with its error alongside.
	item := answer.Items[0]
	if len(item.Error) > 0 && string(item.Error) != "null" {
		return "", nil, arkcliError(strings.Trim(string(item.Error), `"`))
	}
	if !item.Subscribed {
		return "", nil, ErrNoPlan
	}
	windows = []Window{}
	for _, period := range item.Periods {
		window := Window{UsedPercent: period.Percent, ResetsAt: period.ResetAt}
		switch period.Label {
		case "5h", "session":
			window.Minutes = fiveHoursInMinutes
		case "weekly":
			window.Minutes = weekInMinutes
		case "monthly":
			window.Minutes, window.IsCalendarMonth = monthInMinutes, true
		default:
			continue
		}
		windows = append(windows, window)
	}
	return capitalizedPlanName(item.Tier), windows, nil
}

// A login gone (its SSO's refresh token expired too) reads as signed out.
func arkcliError(message string) error {
	if strings.Contains(message, "auth login") {
		return errors.New("arkcli is signed out: run arkcli auth login volc-sso")
	}
	return fmt.Errorf("arkcli: %s", message)
}

func (ark) MakesOwnModels() bool { return true }
