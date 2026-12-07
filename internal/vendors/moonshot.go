package vendors

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// Moonshot: Kimi's API, and Kimi Code, a coding plan (see the package doc). The API's Responses serves kimi-k3 only;
// its rejects are from its Responses docs (checked 2026-09-28).
type (
	moonshot struct{ openAICompatible }
	kimiCode struct{ openAICompatible }
)

func init() {
	register("moonshot", moonshot{}, map[string]provider.Preset{
		"moonshot": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://api.moonshot.cn/v1",
				provider.Responses: "https://api.moonshot.cn/v1",
				provider.Anthropic: "https://api.moonshot.cn/anthropic",
			},
			Rejects:    []string{"previous_response_id", "conversation", "prompt"},
			GlobalHost: "api.moonshot.ai",
		},
	})
	register("kimi-code", kimiCode{}, map[string]provider.Preset{
		"kimi-code": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://api.kimi.com/coding/v1",
				provider.Anthropic: "https://api.kimi.com/coding",
			},
			GlobalHost: "api.kimi.ai",
			IsPlan:     true,
		},
	})
	registerTile(Tile{Name: "Kimi", Group: Official, Logo: "kimi", Plans: []Plan{
		{Preset: "moonshot", Label: "API", Name: "Kimi"},
		{Preset: "kimi-code", Label: "Kimi Code", Name: "Kimi Code", Models: []string{"kimi-for-coding"}},
	}})
}

// The balance is in yuan on the China site, in dollars on the global one (its docs, checked 2026-10-08).
func (moonshot) Balance(p *provider.Provider) BalanceReader {
	currency := "CNY"
	if p.OnGlobalSite {
		currency = "USD"
	}
	return bearerBalanceReader(siteOrigin(p)+"/v1/users/me/balance", func(body []byte) (*Balance, error) {
		return parseMoonshotBalance(body, currency)
	})
}

// Kimi Code's usages are asked where its own CLI's /usage asks.
func (kimiCode) Plan(p *provider.Provider) PlanReader {
	usagesURL := siteOrigin(p) + "/coding/v1/usages"
	return func(ctx context.Context, key string) (string, []Window, error) {
		body, err := getAccountJSON(ctx, usagesURL, "Bearer "+key)
		if err != nil {
			return "", nil, fmt.Errorf("Kimi Code: %v", err)
		}
		windows, err := parseKimiCodeWindows(body)
		return "", windows, err
	}
}

// A Kimi Code plan may lack any of these (the week, often); the month is the plan's total, not its coding part
// alone.
var kimiCodeLimits = []struct {
	usagesKey string
	minutes   int
	isMonthly bool
}{
	{"limit_5h", fiveHoursInMinutes, false},
	{"limit_7d", weekInMinutes, false},
	{"limit_month_total", monthInMinutes, true},
}

func parseKimiCodeWindows(body []byte) ([]Window, error) {
	var answer struct {
		Usages map[string]*struct {
			UsedRatio float64   `json:"used_ratio"`
			ResetTime time.Time `json:"reset_time"`
		} `json:"usages"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Usages == nil {
		return nil, fmt.Errorf("Kimi Code answered something else")
	}
	windows := []Window{}
	for _, limit := range kimiCodeLimits {
		usage := answer.Usages[limit.usagesKey]
		if usage == nil {
			continue
		}
		usedPercent := usage.UsedRatio * 100
		windows = append(windows, Window{Minutes: limit.minutes, IsCalendarMonth: limit.isMonthly, UsedPercent: usedPercent, ResetsAt: usage.ResetTime})
	}
	return windows, nil
}

func parseMoonshotBalance(body []byte, currency string) (*Balance, error) {
	var answer struct {
		Data *struct {
			Available float64 `json:"available_balance"`
			Voucher   float64 `json:"voucher_balance"`
			Cash      float64 `json:"cash_balance"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.Data == nil {
		return nil, errNotABalance
	}
	return &Balance{Currency: currency, Amount: answer.Data.Available,
		Parts: []Part{{"Cash", answer.Data.Cash}, {"Vouchers", answer.Data.Voucher}}}, nil
}

func (moonshot) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "moonshotai-cn", "moonshotai"), nil
}

// Kimi Code is priced at the API's rates, its kimi-for-coding and k3 as Kimi K3.
func (kimiCode) Catalog(p *provider.Provider) (string, map[string]string) {
	return catalogOnSite(p, "moonshotai-cn", "moonshotai"), map[string]string{"kimi-for-coding": "kimi-k3", "k3": "kimi-k3"}
}

// Kimi K3 has these sampling fields fixed (temperature 1, top_p 0.95, n 1, no penalties): any other value is a 400,
// "invalid temperature: only 1 is allowed for this model", and its docs say not to send them. A client that always
// sends one (Grok's background requests, temperature 0.2) would fail.
var kimiK3FixedSamplingFields = []string{"temperature", "top_p", "n", "presence_penalty", "frequency_penalty"}

// Kimi K3 takes none and thinks not, on the API and Kimi Code alike (tried 2026-10-12).
func (moonshot) AcceptsEffortNone() bool { return true }
func (kimiCode) AcceptsEffortNone() bool { return true }

func (moonshot) AdaptChatRequest(model string, request map[string]json.RawMessage) {
	if strings.HasPrefix(model, "kimi-k3") {
		for _, field := range kimiK3FixedSamplingFields {
			delete(request, field)
		}
	}
}

func (moonshot) MakesOwnModels() bool { return true }
func (kimiCode) MakesOwnModels() bool { return true }
