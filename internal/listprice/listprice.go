// Package listprice prices text calls at their vendor's pay-as-you-go list price when nothing else does: the
// upstream reports no cost and providers.json sets no price. So a call on a coding plan still shows what it would
// have cost ("equivalent billing"). Prices come from models.dev, fetched once a day and kept next to
// providers.json, as CodexBar does; each is looked up in its vendor's own catalog, never across vendors, but for
// a vendor that resells other makers' models and lists some without a price (Azure): those are the maker's. A relay's
// is its maker's, else the one most of models.dev's catalogs list it at (marketCatalog). Names are matched as their
// makers write them too (normalizedName: "DeepSeek V4.1 Flash" is deepseek-v4.1-flash). The same catalog tells the
// reasoning efforts each model takes (ReasoningEfforts).
package listprice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
	"github.com/Zynoo71/loom/internal/vendors"
)

const (
	sourceURL        = "https://models.dev/api.json"
	fileName         = "list-prices.json" // next to providers.json
	maxAge           = 24 * time.Hour
	checkInterval    = time.Hour
	maxSourceBytes   = 64 << 20
	effortNone       = "none"
	perMillionTokens = "mtok"
	sourceCurrency   = "USD"
)

// makerCatalogs are where a model is looked up when its provider's vendor has no catalog (a relay), or resells it
// without a price (vendors.Vendor.ResellsOtherMakers); it is priced only when exactly one of them sells a model of
// that name.
var makerCatalogs = vendors.MakerCatalogs()

// marketCatalog holds the price most of models.dev's catalogs list a model at, under its normalized name: where a
// relay's model is priced that none or several of the makers sell (vendors that resell or rename theirs, as relays
// do). Paid prices only: a plan's catalog lists its models at zero.
const marketCatalog = "*"

var nameSeparators = regexp.MustCompile(`[^a-z0-9.]+`)

// normalizedName is a model's name as relays and makers alike write it: lower case, without the path of a relay's
// catalog (models/, deepseek/), dashes between words: "DeepSeek V4.1 Flash" and "tencent/Hy4-preview" are
// deepseek-v4.1-flash and hy4-preview.
func normalizedName(name string) string {
	name = strings.ToLower(name)
	name = name[strings.LastIndex(name, "/")+1:]
	return strings.Trim(nameSeparators.ReplaceAllString(name, "-"), "-")
}

func entryOf[T any](entryByModel map[string]T, model string) (T, bool) {
	if entry, ok := entryByModel[model]; ok {
		return entry, true
	}
	entry, ok := entryByModel[normalizedName(model)]
	return entry, ok
}

type (
	// The catalog is a vendor's name at models.dev, or marketCatalog; the model is in lower case.
	pricesByCatalog  = map[string]map[string]provider.Price
	effortsByCatalog = map[string]map[string][]string
)

type Book struct {
	path    string
	mu      sync.RWMutex
	prices  pricesByCatalog // in USD
	efforts effortsByCatalog
	fetched time.Time
}

type savedBook struct {
	Fetched   time.Time        `json:"fetched"`
	Vendors   pricesByCatalog  `json:"vendors"`
	Reasoning effortsByCatalog `json:"reasoning"`
}

// Open reads the list prices kept in dir, if any.
func Open(dir string) *Book {
	b := &Book{path: filepath.Join(dir, fileName)}
	var saved savedBook
	if content, err := os.ReadFile(b.path); err == nil && json.Unmarshal(content, &saved) == nil {
		b.prices, b.efforts, b.fetched = saved.Vendors, saved.Reasoning, saved.Fetched
	}
	return b
}

// PriceOf is the price a call is charged at: its price in providers.json, else its vendor's list price, from
// models.dev or, for the decision models it has none of, from the vendor's own docs. b may be nil.
func (b *Book) PriceOf(catalog *provider.Catalog, p *provider.Provider, model, upstreamModel string) (provider.Price, bool) {
	if configuredPrice, ok := catalog.Prices[model]; ok {
		return configuredPrice, true
	}
	if b != nil {
		if listPrice, ok := b.listPrice(p, upstreamModel); ok {
			return listPrice, true
		}
	}
	return vendors.Of(p).ListPrice(upstreamModel)
}

func (b *Book) listPrice(p *provider.Provider, model string) (provider.Price, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return findForProvider(b.prices, p, model)
}

// From none (reasoning off) up, as models.dev tells them, with none when its vendor says so
// (vendors.Vendor.AcceptsEffortNone); nil when it tells none (b may be nil).
func (b *Book) ReasoningEfforts(p *provider.Provider, model string) []string {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	efforts, _ := findForProvider(b.efforts, p, model)
	b.mu.RUnlock()
	if len(efforts) > 0 && !slices.Contains(efforts, effortNone) && vendors.Of(p).AcceptsEffortNone() {
		efforts = append([]string{effortNone}, efforts...)
	}
	return efforts
}

// The catalog is a vendor's (models.dev's name: anthropic, openai), or with none, the one first-party catalog that
// sells the model: for the agents' own calls (package direct), which have no provider. b may be nil.
func (b *Book) PriceInCatalog(catalog, model string) (provider.Price, bool) {
	if b == nil {
		return provider.Price{}, false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return find(b.prices, lookup{catalog: catalog}, model)
}

// ModelByCodename is the one model the makers sell whose name ends in a codename (carbon: gemini-4-carbon) and its
// list price, for an agent's own calls logged by the codename alone (package direct: Antigravity's Orchestrator
// (Carbon)). None when no maker's model ends in it, or models of more than one name do. b may be nil.
func (b *Book) ModelByCodename(codename string) (string, provider.Price, bool) {
	codename = strings.ToLower(strings.TrimSpace(codename))
	if b == nil || codename == "" {
		return "", provider.Price{}, false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	codenamedModel := ""
	for _, makerCatalog := range makerCatalogs {
		for model := range b.prices[makerCatalog] {
			if !strings.HasSuffix(model, "-"+codename) {
				continue
			}
			if codenamedModel != "" && codenamedModel != model {
				return "", provider.Price{}, false
			}
			codenamedModel = model
		}
	}
	if codenamedModel == "" {
		return "", provider.Price{}, false
	}
	price, ok := find(b.prices, lookup{}, codenamedModel)
	return codenamedModel, price, ok
}

func (b *Book) ModelWithElidedVersion(catalog, model string) (string, provider.Price, bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	if b == nil || model == "" {
		return "", provider.Price{}, false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	catalogs := makerCatalogs
	if catalog != "" {
		catalogs = []string{catalog}
	}
	matched := ""
	for _, cat := range catalogs {
		for candidate := range b.prices[cat] {
			if !IsVersionedFormOf(candidate, model) {
				continue
			}
			if matched != "" && matched != candidate {
				return "", provider.Price{}, false
			}
			matched = candidate
		}
	}
	if matched == "" {
		return "", provider.Price{}, false
	}
	price, ok := find(b.prices, lookup{catalog: catalog}, matched)
	return matched, price, ok
}

func IsVersionedFormOf(candidate, versionless string) bool {
	prefix, suffix, ok := strings.Cut(versionless, "-")
	if !ok || prefix == "" || suffix == "" {
		return false
	}
	rest, ok := strings.CutPrefix(candidate, prefix+"-")
	if !ok {
		return false
	}
	middle, ok := strings.CutSuffix(rest, "-"+suffix)
	return ok && isVersionSegment(middle)
}

func isVersionSegment(s string) bool {
	s = strings.TrimPrefix(s, "v")
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && c != '.' && c != '-' {
			return false
		}
	}
	return s[len(s)-1] >= '0' && s[len(s)-1] <= '9'
}

// lookup says where a model is looked for first: its vendor's catalog ("" for a vendor with none), under the name
// the catalog knows it by.
type lookup struct {
	catalog          string
	catalogNameByOwn map[string]string
	// resellsUnpriced: the vendor's catalog lists some makers' models without a price, which are then the maker's.
	resellsUnpriced bool
}

func findForProvider[T any](entriesByCatalog map[string]map[string]T, p *provider.Provider, model string) (T, bool) {
	vendor := vendors.Of(p)
	catalog, aliases := vendor.Catalog(p)
	return find(entriesByCatalog, lookup{catalog: catalog, catalogNameByOwn: aliases, resellsUnpriced: vendor.ResellsOtherMakers()}, model)
}

// find looks a model up in its vendor's catalog, else in the one maker's catalog that has it, else in the market.
func find[T any](entriesByCatalog map[string]map[string]T, where lookup, model string) (T, bool) {
	model = strings.ToLower(model)
	if where.catalog != "" {
		if catalogName, ok := where.catalogNameByOwn[model]; ok {
			model = catalogName
		}
		if entry, ok := entryOf(entriesByCatalog[where.catalog], model); ok || !where.resellsUnpriced {
			return entry, ok
		}
	}
	var makersEntry T
	makersSellingIt := 0
	for _, makerCatalog := range makerCatalogs {
		if entry, ok := entryOf(entriesByCatalog[makerCatalog], model); ok {
			makersEntry, makersSellingIt = entry, makersSellingIt+1
		}
	}
	if makersSellingIt == 1 {
		return makersEntry, true
	}
	return entryOf(entriesByCatalog[marketCatalog], model)
}

// Refresh fetches the prices from models.dev and keeps them, in memory and next to providers.json.
func (b *Book) Refresh(ctx context.Context) error {
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	response, err := upstream.Client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("models.dev answered HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSourceBytes))
	if err != nil {
		return err
	}
	prices, efforts, err := parse(body)
	if err != nil {
		return err
	}
	// Round(0) drops the monotonic clock reading, so that the age is told by the wall clock: the monotonic one stops
	// while the Mac sleeps, and a day of it can take days.
	saved := savedBook{Fetched: time.Now().Round(0), Vendors: prices, Reasoning: efforts}
	content, _ := json.Marshal(saved)
	if err := config.WriteAtomic(b.path, content, 0o644); err != nil {
		return err
	}
	b.mu.Lock()
	b.prices, b.efforts, b.fetched = saved.Vendors, saved.Reasoning, saved.Fetched
	b.mu.Unlock()
	return nil
}

type sourceCost struct {
	Input      float64  `json:"input"`
	Output     float64  `json:"output"`
	CacheRead  *float64 `json:"cache_read"`
	CacheWrite *float64 `json:"cache_write"`
}

// price takes models.dev's unit as it is: USD per million tokens, with input excluding cache hits, as in Loom.
func (c sourceCost) price() provider.Price {
	return provider.Price{Unit: perMillionTokens, In: c.Input, Out: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite,
		Currency: sourceCurrency}
}

func (c sourceCost) isFree() bool { return c.Input == 0 && c.Output == 0 }

type sourceReasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

type sourceModel struct {
	Name             string                  `json:"name"`
	Cost             *sourceCost             `json:"cost"`
	ReasoningOptions []sourceReasoningOption `json:"reasoning_options"`
}

// efforts are the values of the model's effort option, with none first when reasoning can be toggled off.
func (m sourceModel) efforts() []string {
	var canToggleOff bool
	var efforts []string
	for _, option := range m.ReasoningOptions {
		switch option.Type {
		case "toggle":
			canToggleOff = true
		case "effort":
			efforts = option.Values
		}
	}
	if len(efforts) > 0 && canToggleOff && !slices.Contains(efforts, effortNone) {
		efforts = append([]string{effortNone}, efforts...)
	}
	return efforts
}

type sourceCatalog struct {
	Models map[string]sourceModel `json:"models"`
}

// parse keeps, of models.dev's catalogs, the prices and reasoning efforts of the vendors Loom looks up. Each is kept
// by its id, and by the normalized names of its id and its name where no other model has them. And the market's
// prices, from every catalog.
func parse(body []byte) (pricesByCatalog, effortsByCatalog, error) {
	var sourceByCatalog map[string]sourceCatalog
	if err := json.Unmarshal(body, &sourceByCatalog); err != nil {
		return nil, nil, fmt.Errorf("models.dev answered something else: %v", err)
	}
	isLookedUp := map[string]bool{}
	for _, catalog := range vendors.Catalogs() {
		isLookedUp[catalog] = true
	}
	for _, catalog := range makerCatalogs {
		isLookedUp[catalog] = true
	}
	prices, efforts := pricesByCatalog{}, effortsByCatalog{}
	for catalog := range isLookedUp {
		sourceModels := sourceByCatalog[catalog].Models
		sortedIDs := slices.Sorted(maps.Keys(sourceModels))
		for _, sourceID := range sortedIDs {
			sourceModel := sourceModels[sourceID]
			id := strings.ToLower(sourceID)
			if modelEfforts := sourceModel.efforts(); len(modelEfforts) > 0 {
				if efforts[catalog] == nil {
					efforts[catalog] = map[string][]string{}
				}
				efforts[catalog][id] = modelEfforts
			}
			if sourceModel.Cost == nil {
				continue
			}
			if prices[catalog] == nil {
				prices[catalog] = map[string]provider.Price{}
			}
			prices[catalog][id] = sourceModel.Cost.price()
		}
		for _, sourceID := range sortedIDs {
			for _, otherName := range []string{normalizedName(sourceID), normalizedName(sourceModels[sourceID].Name)} {
				keepUnderOtherName(prices[catalog], strings.ToLower(sourceID), otherName)
				keepUnderOtherName(efforts[catalog], strings.ToLower(sourceID), otherName)
			}
		}
	}
	if len(prices) == 0 {
		return nil, nil, errors.New("models.dev answered without prices")
	}
	prices[marketCatalog] = marketPrices(sourceByCatalog)
	return prices, efforts, nil
}

// marketPrices is, for each normalized name, the paid price most catalogs list it at; a tie goes to the price
// whose JSON sorts first, whatever order the maps are walked in.
func marketPrices(sourceByCatalog map[string]sourceCatalog) map[string]provider.Price {
	catalogCountByPriceByName := map[string]map[string]int{}
	priceByJSON := map[string]provider.Price{}
	for _, catalog := range sourceByCatalog {
		for sourceID, sourceModel := range catalog.Models {
			if sourceModel.Cost == nil || sourceModel.Cost.isFree() {
				continue
			}
			price := sourceModel.Cost.price()
			encodedPrice, _ := json.Marshal(price)
			priceJSON := string(encodedPrice)
			priceByJSON[priceJSON] = price
			for _, name := range slices.Compact([]string{normalizedName(sourceID), normalizedName(sourceModel.Name)}) {
				if catalogCountByPriceByName[name] == nil {
					catalogCountByPriceByName[name] = map[string]int{}
				}
				catalogCountByPriceByName[name][priceJSON]++
			}
		}
	}
	market := map[string]provider.Price{}
	for name, catalogCountByPrice := range catalogCountByPriceByName {
		var mostListed string
		for priceJSON, catalogCount := range catalogCountByPrice {
			mostListedCount := catalogCountByPrice[mostListed]
			if mostListed == "" || catalogCount > mostListedCount || catalogCount == mostListedCount && priceJSON < mostListed {
				mostListed = priceJSON
			}
		}
		if name != "" {
			market[name] = priceByJSON[mostListed]
		}
	}
	return market
}

// keepUnderOtherName leaves the other name to the model that has it already.
func keepUnderOtherName[T any](entryByModel map[string]T, id, otherName string) {
	if entry, ok := entryByModel[id]; ok && otherName != "" {
		if _, isTaken := entryByModel[otherName]; !isTaken {
			entryByModel[otherName] = entry
		}
	}
}

// Run keeps the prices up to date, fetching them when a day old (checked hourly), or an hour old when a model of
// providers.json has no price in its vendor's catalog that it lacked at the last fetch too (one just added, often
// just released): models.dev may have it by now. It prices the calls recorded without one, at start and after each
// update.
func (b *Book) Run(ctx context.Context, currentCatalog func() *provider.Catalog, callStore *store.Store, log *slog.Logger) {
	reprice := func() {
		if repricedCount, err := b.Reprice(ctx, currentCatalog(), callStore); err != nil {
			log.Error("failed to price past calls", "err", err)
		} else if repricedCount > 0 {
			log.Info("priced past calls at list prices", "calls", repricedCount)
		}
	}
	reprice()
	// Models still unpriced after the last fetch are not fetched for again each hour.
	var unpricedAfterLastFetch map[string]bool
	for {
		b.mu.RLock()
		age := time.Since(b.fetched)
		// A file saved before Loom kept the efforts, or the market, lacks them.
		lacksEffortsOrMarket := b.efforts == nil || b.prices[marketCatalog] == nil
		b.mu.RUnlock()
		if lacksEffortsOrMarket || isRefreshDue(age, b.unpricedModels(currentCatalog()), unpricedAfterLastFetch) {
			if err := b.Refresh(ctx); err != nil {
				log.Warn("could not update list prices from models.dev; keeping the last ones", "err", err)
			} else {
				log.Info("updated list prices from models.dev")
				unpricedAfterLastFetch = b.unpricedModels(currentCatalog())
				reprice()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(checkInterval):
		}
	}
}

const newModelRetryAge = time.Hour

func isRefreshDue(age time.Duration, unpricedNow, unpricedAfterLastFetch map[string]bool) bool {
	if age >= maxAge {
		return true
	}
	for model := range unpricedNow {
		if isNewlyUnpriced := !unpricedAfterLastFetch[model]; isNewlyUnpriced {
			return age >= newModelRetryAge
		}
	}
	return false
}

// unpricedModels lists the text models of the catalog's providers that their vendor's catalog has no price for,
// as catalog/model: those with a price in providers.json, and relays (no catalog of their own), aside.
func (b *Book) unpricedModels(catalog *provider.Catalog) map[string]bool {
	unpriced := map[string]bool{}
	for _, p := range catalog.Providers {
		vendorCatalog, _ := vendors.Of(p).Catalog(p)
		if vendorCatalog == "" {
			continue
		}
		for _, model := range p.Models {
			if _, hasConfiguredPrice := catalog.Prices[p.ID+"/"+model.ID]; hasConfiguredPrice || model.Kind != provider.KindText {
				continue
			}
			if _, ok := b.listPrice(p, model.Upstream); !ok {
				unpriced[vendorCatalog+"/"+strings.ToLower(model.Upstream)] = true
			}
		}
	}
	return unpriced
}

// Reprice prices the text calls recorded without a price that can be priced now, and returns how many.
func (b *Book) Reprice(ctx context.Context, catalog *provider.Catalog, callStore *store.Store) (int, error) {
	unpricedCalls, err := callStore.Unpriced(ctx)
	if err != nil {
		return 0, err
	}
	repricedCount := 0
	for _, call := range unpricedCalls {
		p, ok := catalog.Provider(call.Provider)
		if !ok {
			continue
		}
		price, ok := b.PriceOf(catalog, p, call.Model, call.UpstreamModel)
		if !ok {
			continue
		}
		usage := call.Usage
		cost := price.Cost(usage.In, usage.Out, usage.CacheRead, usage.CacheWrite)
		if err := callStore.SetCost(ctx, call.ID, cost, price.Currency); err != nil {
			return repricedCount, err
		}
		repricedCount++
	}
	return repricedCount, nil
}
