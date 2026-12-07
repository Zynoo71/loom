package vendors

import (
	"encoding/json"
	"strconv"

	"github.com/Zynoo71/loom/internal/provider"
)

// DeepSeek. Its Responses API went live on 2026-08-13 (for Codex); the rejects are from its Responses and
// Anthropic docs (checked 2026-09-28).
type deepseek struct{ openAICompatible }

func init() {
	register("deepseek", deepseek{}, map[string]provider.Preset{
		"deepseek": {
			Bases: map[provider.Protocol]string{
				provider.Chat:      "https://api.deepseek.com",
				provider.Responses: "https://api.deepseek.com",
				provider.Anthropic: "https://api.deepseek.com/anthropic",
			},
			Rejects: []string{"previous_response_id", "conversation", "prompt", "mcp_servers", "container", "output_config.format"},
		},
	})
	registerTile(Tile{Name: "DeepSeek", Group: Official, Logo: "deepseek", Plans: []Plan{{Preset: "deepseek", Label: "API", Name: "DeepSeek"}}})
}

func (deepseek) Balance(p *provider.Provider) BalanceReader {
	return bearerBalanceReader(siteOrigin(p)+"/user/balance", parseDeepSeekBalance)
}

// DeepSeek gives amounts as strings, and an entry for each currency: the first is the account's.
func parseDeepSeekBalance(body []byte) (*Balance, error) {
	var answer struct {
		Infos []struct {
			Currency string `json:"currency"`
			Total    string `json:"total_balance"`
			Granted  string `json:"granted_balance"`
			ToppedUp string `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	if json.Unmarshal(body, &answer) != nil || len(answer.Infos) == 0 {
		return nil, errNotABalance
	}
	account := answer.Infos[0]
	return &Balance{Currency: account.Currency, Amount: amountOrZero(account.Total),
		Parts: []Part{{"Topped up", amountOrZero(account.ToppedUp)}, {"Granted", amountOrZero(account.Granted)}}}, nil
}

func amountOrZero(decimal string) float64 {
	amount, _ := strconv.ParseFloat(decimal, 64)
	return amount
}

func (deepseek) Catalog(*provider.Provider) (string, map[string]string) { return "deepseek", nil }

func (deepseek) MakesOwnModels() bool { return true }
