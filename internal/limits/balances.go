package limits

import (
	"context"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

type (
	Balance = vendors.Balance
	Part    = vendors.Part
)

// balances are the providers whose own key reads what is left on the account, as their vendor tells it:
// DeepSeek, OpenRouter, Kimi's API (Moonshot), and the Dreamina CLI's credits, which takes no key. Each provider is
// asked with its first key; one whose keys are all unset is not asked.
func balances(catalog *provider.Catalog) []source {
	var balanceSources []source
	for _, p := range catalog.Providers {
		key := firstSetKey(p)
		readBalance := vendors.Of(p).Balance(p)
		hasOnlyUnsetKeys := key == "" && len(p.Keys) > 0
		if readBalance == nil || hasOnlyUnsetKeys {
			continue
		}
		balanceSources = append(balanceSources, source{name: p.ID, title: p.Name, kind: KindBalance,
			readBalance: func(ctx context.Context) (*Balance, error) { return readBalance(ctx, key) }})
	}
	return balanceSources
}
