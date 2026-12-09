package vendors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

type Balance struct {
	Currency string  `json:"currency"` // CNY, USD
	Amount   float64 `json:"amount"`
	Parts    []Part  `json:"parts,omitempty"`
}

// Part is a part of a balance, or what took from it: topped up and granted (DeepSeek), cash and vouchers (Kimi),
// credits bought and used (OpenRouter).
type Part struct {
	Name   string  `json:"name"`
	Amount float64 `json:"amount"`
}

type BalanceReader func(ctx context.Context, key string) (*Balance, error)

var errNotABalance = errors.New("the balance endpoint answered something else")

// Window is one limit of a plan: the share of it used, and when it starts over.
type Window struct {
	Minutes         int       `json:"minutes"`
	IsCalendarMonth bool      `json:"monthly,omitempty"` // Kimi Code's, not a run of Minutes
	UsedPercent     float64   `json:"used"`              // 0–100
	ResetsAt        time.Time `json:"resets_at,omitzero"`
	Group           string    `json:"group,omitempty"` // the models it is for, when a plan has limits for each (Antigravity)
	Paused          bool      `json:"paused,omitempty"`
}

const (
	fiveHoursInMinutes = 5 * 60
	weekInMinutes      = 7 * 24 * 60
	monthInMinutes     = 30 * 24 * 60
)

// A PlanReader's plan is the subscription's name, "" if the vendor tells none.
type PlanReader func(ctx context.Context, key string) (plan string, windows []Window, err error)

// ErrNoPlan: no plan to show, so no row: a provider's key reads none (a pay-as-you-go account), or Claude Code is
// not signed in to a Claude plan (an API key, another provider's API).
var ErrNoPlan = errors.New("no plan")

// A provider's account is asked on its own site, which may be its vendor's global one.
func siteOrigin(p *provider.Provider) string {
	for _, protocol := range provider.Protocols {
		if base, err := url.Parse(p.Bases[protocol]); err == nil && base.Host != "" {
			return base.Scheme + "://" + base.Host
		}
	}
	return ""
}

func bearerBalanceReader(balanceURL string, parse func([]byte) (*Balance, error)) BalanceReader {
	return func(ctx context.Context, key string) (*Balance, error) {
		body, err := getAccountJSON(ctx, balanceURL, "Bearer "+key)
		if err != nil {
			return nil, fmt.Errorf("balance: %v", err)
		}
		return parse(body)
	}
}

const maxAccountAnswerBytes = 4 << 20

// Vendors differ in the Authorization they want: Kimi wants Bearer, Zhipu the bare key.
func getAccountJSON(ctx context.Context, accountURL, authorization string) ([]byte, error) {
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, accountURL, nil)
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Accept", "application/json")
	response, err := upstream.Client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAccountAnswerBytes))
	if err != nil {
		return nil, err
	}
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return nil, errors.New("the key was turned away; check it on the Providers page")
	case response.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the endpoint answered HTTP %d", response.StatusCode)
	}
	return body, nil
}

func capitalizedPlanName(tier string) string {
	lowered := strings.ToLower(tier)
	if lowered == "" {
		return ""
	}
	return strings.ToUpper(lowered[:1]) + lowered[1:]
}
