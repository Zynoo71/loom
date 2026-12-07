package limits

import (
	"context"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

var errNoPlan = vendors.ErrNoPlan

// plans are the providers on a subscription plan whose limits their own key reads, as their vendor tells it:
// Kimi Code, and Zhipu's GLM Coding Plan. A key is asked once for a vendor, whichever of its providers share it.
func plans(catalog *provider.Catalog) []source {
	var planSources []source
	askedVendorKeys := map[string]bool{}
	for _, p := range catalog.Providers {
		key := firstSetKey(p)
		readPlan := vendors.Of(p).Plan(p)
		vendorKey := p.Vendor + " " + key
		if readPlan == nil || key == "" || askedVendorKeys[vendorKey] {
			continue
		}
		askedVendorKeys[vendorKey] = true
		planSources = append(planSources, source{name: p.ID, title: p.Name, kind: KindPlan,
			readPlan: func(ctx context.Context) (string, []Window, error) { return readPlan(ctx, key) }})
	}
	return planSources
}

func firstSetKey(p *provider.Provider) string {
	for _, key := range p.Keys {
		if key.Value != "" {
			return key.Value
		}
	}
	return ""
}
