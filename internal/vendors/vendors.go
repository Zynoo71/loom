// Package vendors is what Loom knows of each vendor beyond the protocols it speaks, a vendor to a file: its
// presets (base URLs, the fields its upstream drops, its global site), its tile in the app (Tile), the names of its
// image, video and decision models (provider.RegisterKindWords) and what it does its own way: its model list, the
// balance or plan its key reads, the cost it reports, its images dialect and its models.dev catalog. A
// provider finds its vendor by its Vendor, set from its preset or, for one given by base URL, from its host
// (Provider.SetVendor); one of no known vendor is plain OpenAI-compatible.
//
// Base URLs, global sites and rejects are as each vendor's own docs give them, checked 2026-09-28; dropping a
// reject loses the conversation, the instructions, the output format, tools or stop sequences.
//
// Coding plans are subscriptions sold apart from the pay-as-you-go API, whose terms allow their models in coding
// tools only (Claude Code, Codex …): Loom relays those tools' requests. Each is a preset of its own, so the plan
// and the API can both be added, each with its key. The base URL decides the billing (for Ark the key is the same
// as pay-as-you-go), so it is fixed; MiniMax's plan is told by its key alone, at the API's URLs. They are as each
// vendor documents them for Claude Code and Codex (checked 2026-09-29); none documents Responses.
package vendors

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/Zynoo71/loom/internal/provider"
)

// Every vendor embeds openAICompatible and overrides what differs.
type Vendor interface {
	// Models returns an ErrNoModels when the provider has no list to fetch.
	Models(ctx context.Context, p *provider.Provider) ([]Model, error)
	// Balance is nil when the vendor tells none.
	Balance(p *provider.Provider) BalanceReader
	// Plan is nil when the vendor sells no subscription plan.
	Plan(p *provider.Provider) PlanReader
	// Accounting prefers the cost the upstream put in a reply's usage over configured prices; nil when it reports none.
	ReportedCostUSD(usage json.RawMessage) *float64
	// nil when its images API is OpenAI's.
	ImageDialect() *ImageDialect
	// Catalog is the provider's catalog on models.dev, where its list prices are looked up (package listprice),
	// and the names its plans give models, as the model each stands for there; "" for none.
	Catalog(p *provider.Provider) (name string, aliases map[string]string)
	// A maker's catalog (its global site's) is where a model sold by a relay, or resold, is priced (MakerCatalogs).
	MakesOwnModels() bool
	// A reseller's catalog lists some of the other makers' models without a price: those are priced at their maker's
	// (Azure's Grok, checked 2026-10-12).
	ResellsOtherMakers() bool
	// What the upstream refuses for the model (its upstream name), though a client sends it, comes out.
	AdaptChatRequest(model string, request map[string]json.RawMessage)
	// ChatProtocol is Chat itself, or the one Loom translates a chat request for the model (its upstream name) to
	// (package text) where the vendor's chat falls short; used when the provider speaks it.
	ChatProtocol(model string, request map[string]json.RawMessage) provider.Protocol
	// models.dev does not list none (reasoning off) for the reasoning models that take it (package listprice).
	AcceptsEffortNone() bool
	// SystemOne is where a request in the TypeSafe format for the model (its upstream name) goes, as the path after its
	// systemone base URL, and the name its body gives the model.
	SystemOne(model string) (path, name string)
	// SystemOneRequest makes a request in the TypeSafe format (its fields) the one its upstream takes, where its
	// format is its own (Gemini's); what has no counterpart there is an *Untranslatable.
	SystemOneRequest(request map[string]json.RawMessage) error
	// SystemOneAuth puts the key where its decisions endpoint reads it, when that is not Authorization: Bearer.
	SystemOneAuth(header http.Header, key string)
	// SystemOneResult is the TypeSafe-format answer in the body of its successful reply, from the model (its upstream
	// name).
	SystemOneResult(model string, body []byte) []byte
	// ListPrice is the model's price where models.dev has none (decision models), as the vendor's docs give it.
	ListPrice(model string) (provider.Price, bool)
}

// Untranslatable: a request in the TypeSafe format asks what the vendor's own format cannot say.
type Untranslatable struct{ Param, Why string }

func (e *Untranslatable) Error() string { return e.Param + ": " + e.Why }

// Upstream is set only when Loom gives the model another name; Kind is "" for text.
type Model struct{ ID, Upstream, Kind string }

var vendorByName = map[string]Vendor{}

func register(name string, vendor Vendor, presetByName map[string]provider.Preset) {
	vendorByName[name] = vendor
	for presetName, preset := range presetByName {
		preset.Vendor = name
		provider.RegisterPreset(presetName, preset)
		vendorNameByPreset[presetName] = name
	}
}

func Of(p *provider.Provider) Vendor {
	if vendor, ok := vendorByName[p.Vendor]; ok {
		return vendor
	}
	return openAICompatible{}
}

func Catalogs() []string {
	var catalogs []string
	for _, vendor := range vendorByName {
		for _, isOnGlobalSite := range []bool{false, true} {
			catalog, _ := vendor.Catalog(&provider.Provider{OnGlobalSite: isOnGlobalSite})
			if catalog != "" && !slices.Contains(catalogs, catalog) {
				catalogs = append(catalogs, catalog)
			}
		}
	}
	return catalogs
}

func MakerCatalogs() []string {
	var catalogs []string
	for _, vendor := range vendorByName {
		catalog, _ := vendor.Catalog(&provider.Provider{OnGlobalSite: true})
		if vendor.MakesOwnModels() && catalog != "" && !slices.Contains(catalogs, catalog) {
			catalogs = append(catalogs, catalog)
		}
	}
	slices.Sort(catalogs)
	return catalogs
}

func catalogOnSite(p *provider.Provider, chinaCatalog, globalCatalog string) string {
	if p.OnGlobalSite {
		return globalCatalog
	}
	return chinaCatalog
}
