package listprice

import (
	"context"
	"io"
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// A slice of models.dev as it was on 2026-09-29: pay-as-you-go catalogs, a plan's catalog at zero, and resellers;
// with names and relays' catalogs as on 2026-10-18.
const modelsDev = `{
	"deepseek": {"models": {"deepseek-flash": {"name": "DeepSeek V4.1 Flash", "cost": {"input": 0.15, "output": 0.6, "reasoning": 0.6, "cache_read": 0.003}, "reasoning_options": [{"type": "toggle"}, {"type": "effort", "values": ["low", "high", "max"]}]}}},
	"moonshotai-cn": {"models": {"kimi-k3": {"cost": {"input": 3, "output": 15, "cache_read": 0.3}, "reasoning_options": [{"type": "effort", "values": ["low", "high", "max"]}]}}},
	"moonshotai": {"models": {"kimi-k3": {"cost": {"input": 0.6, "output": 2.5}, "reasoning_options": [{"type": "effort", "values": ["low", "high", "max"]}]}}},
	"kimi-code-plan-cn": {"models": {"k3": {"cost": {"input": 0, "output": 0}}}},
	"volcengine": {"models": {"doubao-seed-evolving": {"cost": {"input": 0.8906, "output": 4.45301, "cache_read": 0.17812}}}},
	"openai": {"models": {"gpt-5.6-sol": {"cost": {"input": 4, "output": 20, "cache_read": 0.4, "cache_write": 5}}, "shared": {"cost": {"input": 1, "output": 1}}}},
	"anthropic": {"models": {"shared": {"cost": {"input": 2, "output": 2}}}},
	"azure": {"models": {"gpt-5.6-terra": {"cost": {"input": 2, "output": 12}, "reasoning_options": [{"type": "effort", "values": ["none", "low", "medium", "high", "xhigh"]}]}, "grok-4.7": {}}},
	"xai": {"models": {"grok-4.7": {"cost": {"input": 2, "output": 6, "cache_read": 0.5}, "reasoning_options": [{"type": "effort", "values": ["low", "medium", "high", "xhigh"]}]}}},
	"nano-gpt": {"models": {"openai/gpt-6-sol": {"cost": {"input": 2, "output": 10}}, "anthropic/shared": {"cost": {"input": 2, "output": 2}}, "tencent/hy4-preview": {"cost": {"input": 0.834, "output": 2.501}}}},
	"deepinfra": {"models": {"tencent/Hy4-preview": {"name": "Hy4 preview", "cost": {"input": 0.834, "output": 2.501}}}},
	"venice": {"models": {"hy4-preview": {"cost": {"input": 1.0425, "output": 3.12625}}}},
	"tencent-coding-plan": {"models": {"hy4-preview": {"cost": {"input": 0, "output": 0}}}},
	"google": {"models": {"gemini-flash-latest": {"cost": {"input": 0.75, "output": 3.75}}, "gemini-4-carbon": {"cost": {"input": 2, "output": 10, "cache_read": 0.1}},
		"gemini-4-argon": {"cost": {"input": 1, "output": 5}}, "gemini-3-argon": {"cost": {"input": 0.5, "output": 2}}}},
	"zhipuai": {"models": {"glm-4.5-flash": {"cost": {"input": 0, "output": 0}}, "no-cost": {}}}
}`

const providers = `{"providers": [
	{"id": "deepseek", "preset": "deepseek", "models": ["deepseek-flash"]},
	{"id": "kimi-code", "preset": "kimi-code", "models": ["kimi-for-coding", "k3"]},
	{"id": "ark", "preset": "ark-plan", "models": ["ark-code-latest", "doubao-seed-evolving"]},
	{"id": "relay", "chat": "https://api.oaipro.com/v1", "models": [{"id": "sol", "upstream": "gpt-5.6-sol"}, "gpt-6-sol", "shared", "deepseek-v4.1-flash", "tencent/Hy4-preview", "unheard-of"]},
	{"id": "gemini", "preset": "gemini", "models": ["models/gemini-flash-latest"]},
	{"id": "zhipu", "preset": "zhipu", "models": ["glm-4.5-flash", "no-cost"]},
	{"id": "kimi", "chat": "https://api.moonshot.ai/v1", "models": ["kimi-k3"]},
	{"id": "azure", "preset": "azure", "chat": "https://res.openai.azure.com/openai/v1", "models": ["gpt-5.6-terra", "grok-4.7"]}
], "prices": {"deepseek/deepseek-flash": {"unit": "mtok", "in": 1, "out": 2, "currency": "CNY"}}}`

func bookAndCatalog(t *testing.T) (*Book, *provider.Catalog) {
	t.Helper()
	prices, efforts, err := parse([]byte(modelsDev))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := provider.Parse([]byte(providers), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return &Book{prices: prices, efforts: efforts}, catalog
}

func TestOfPricesAModelAtItsVendorsListPrice(t *testing.T) {
	b, catalog := bookAndCatalog(t)
	const unpriced = -1
	for _, c := range []struct {
		model    string
		in, out  float64
		currency string
	}{
		{"deepseek/deepseek-flash", 1, 2, "CNY"},    // providers.json over models.dev
		{"kimi-code/kimi-for-coding", 3, 15, "USD"}, // a plan's own name: the model it stands for, at pay-as-you-go rates
		{"kimi-code/k3", 3, 15, "USD"},
		{"ark/ark-code-latest", 0.8906, 4.45301, "USD"},
		{"kimi/kimi-k3", 0.6, 2.5, "USD"}, // a base URL on Kimi's global host: its global catalog
		{"ark/doubao-seed-evolving", 0.8906, 4.45301, "USD"},
		{"relay/sol", 4, 20, "USD"},                        // one maker alone sells it: the maker's
		{"zhipu/glm-4.5-flash", 0, 0, "USD"},               // free is a price
		{"relay/gpt-6-sol", 2, 10, "USD"},                  // only resellers sell it: the market's
		{"relay/shared", 2, 2, "USD"},                      // two vendors do: the one more catalogs list
		{"relay/deepseek-v4.1-flash", 0.15, 0.6, "USD"},    // DeepSeek's name for deepseek-flash
		{"relay/tencent/Hy4-preview", 0.834, 2.501, "USD"}, // most catalogs' price, a plan's zero aside
		{"relay/unheard-of", unpriced, 0, ""},
		{"gemini/models/gemini-flash-latest", 0.75, 3.75, "USD"}, // Gemini's names are paths
		{"zhipu/no-cost", unpriced, 0, ""},                       // listed without a price
		{"azure/gpt-5.6-terra", 2, 12, "USD"},                    // Azure's own price
		{"azure/grok-4.7", 2, 6, "USD"},                          // Azure lists it without a price: xAI's
	} {
		resolved, err := catalog.Resolve(c.model)
		if err != nil {
			t.Fatal(err)
		}
		price, ok := b.PriceOf(catalog, resolved.Provider, resolved.Name, resolved.Model.Upstream)
		if c.in == unpriced {
			if ok {
				t.Errorf("%s: priced at %+v, want none", c.model, price)
			}
			continue
		}
		if !ok || price.In != c.in || price.Out != c.out || price.Currency != c.currency {
			t.Errorf("%s: %+v %v", c.model, price, ok)
		}
	}
}

func TestEffortsAreTheCatalogsWithNoneFirstWhenReasoningTurnsOff(t *testing.T) {
	b, catalog := bookAndCatalog(t)
	for model, want := range map[string]string{
		"deepseek/deepseek-flash": "none low high max", // models.dev lists a toggle
		"azure/gpt-5.6-terra":     "none low medium high xhigh",
		"azure/grok-4.7":          "low medium high xhigh", // Azure's catalog lists none: xAI's
		"kimi/kimi-k3":            "none low high max",     // Kimi says so
		"kimi-code/k3":            "none low high max",
		"zhipu/glm-4.5-flash":     "", // models.dev tells none
	} {
		resolved, err := catalog.Resolve(model)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(b.ReasoningEfforts(resolved.Provider, resolved.Model.Upstream), " "); got != want {
			t.Errorf("%s: %q, want %q", model, got, want)
		}
	}
}

func TestRepricePricesOnlyAnsweredTextCallsWithoutAPrice(t *testing.T) {
	b, catalog := bookAndCatalog(t)
	ctx := context.Background()
	callStore, err := store.Open(filepath.Join(t.TempDir(), "loom.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer callStore.Close()
	call := func(model, upstreamModel, to string, status int, priced bool) store.Call {
		providerID, _, _ := strings.Cut(model, "/")
		return store.Call{Time: time.Now(), Model: model, Provider: providerID, UpstreamModel: upstreamModel, CallerProtocol: to, UpstreamProtocol: to, Status: status,
			Usage: store.Usage{In: 1_000_000, Out: 100_000, CacheRead: 1_000_000}, Priced: priced, Cost: 9, Currency: "USD"}
	}
	for _, c := range []store.Call{
		call("kimi-code/k3", "k3", "anthropic", http.StatusOK, false),
		call("kimi-code/k3", "k3", "anthropic", http.StatusInternalServerError, false),
		call("ark/doubao-seed-evolving", "doubao-seed-evolving", "ark", http.StatusOK, false), // media
		call("relay/sol", "gpt-5.6-sol", "responses", http.StatusOK, true),
	} {
		if err := callStore.Insert(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	repricedCount, err := b.Reprice(ctx, catalog, callStore)
	if err != nil || repricedCount != 1 {
		t.Fatalf("%d %v", repricedCount, err)
	}
	got, _ := callStore.List(ctx, 0, 0, 10)
	k3 := got[3] // newest first
	if want := 3 + 1.5 + 0.3; !k3.Priced || math.Abs(k3.Cost-want) > 1e-9 || k3.Currency != "USD" {
		t.Errorf("k3: %+v", k3)
	}
	if got[2].Priced || got[1].Priced || got[0].Cost != 9 {
		t.Errorf("left alone: %+v %+v %+v", got[2], got[1], got[0])
	}
}

// A model without a price in its vendor's catalog is told, its plan names and providers.json's prices counted, and
// relays left aside; it has the prices fetched again within the hour, once: not again while models.dev lacks it.
func TestUnpricedModelHasPricesFetchedAgainOnce(t *testing.T) {
	b, catalog := bookAndCatalog(t)
	unpriced := b.unpricedModels(catalog)
	if len(unpriced) != 1 || !unpriced["zhipuai/no-cost"] {
		t.Fatalf("missing = %v", unpriced)
	}
	for _, c := range []struct {
		age                                 time.Duration
		unpricedNow, unpricedAfterLastFetch map[string]bool
		want                                bool
	}{
		{25 * time.Hour, nil, nil, true},           // a day old
		{2 * time.Hour, unpriced, nil, true},       // a model just added
		{30 * time.Minute, unpriced, nil, false},   // but not within the hour of the last fetch
		{2 * time.Hour, unpriced, unpriced, false}, // models.dev lacked it then too
		{2 * time.Hour, nil, nil, false},           // nothing missing
	} {
		if got := isRefreshDue(c.age, c.unpricedNow, c.unpricedAfterLastFetch); got != c.want {
			t.Errorf("due(%v, %v, %v) = %v", c.age, c.unpricedNow, c.unpricedAfterLastFetch, got)
		}
	}
}

func TestModelByCodenameIsTheOneMakersModelEndingInTheCodename(t *testing.T) {
	b, _ := bookAndCatalog(t)
	if model, price, ok := b.ModelByCodename(" Carbon "); !ok || model != "gemini-4-carbon" || price.In != 2 || price.Out != 10 {
		t.Errorf("carbon: %q %+v %v", model, price, ok)
	}
	// argon: models of two names end in it.
	for _, name := range []string{"argon", "unheard-of", "", "gemini-4-carbon"} {
		if model, _, ok := b.ModelByCodename(name); ok {
			t.Errorf("%q: %q, want none", name, model)
		}
	}
	if _, _, ok := (*Book)(nil).ModelByCodename("carbon"); ok {
		t.Error("no book, yet a model")
	}
}

func TestModelWithElidedVersionResolvesUniqueVersionedModel(t *testing.T) {
	b, _ := bookAndCatalog(t)
	if model, price, ok := b.ModelWithElidedVersion("", "gemini-carbon"); !ok || model != "gemini-4-carbon" || price.In != 2 || price.Out != 10 {
		t.Errorf("gemini-carbon: %q %+v %v", model, price, ok)
	}
	if model, price, ok := b.ModelWithElidedVersion("openai", "gpt-sol"); !ok || model != "gpt-5.6-sol" || price.In != 4 {
		t.Errorf("gpt-sol: %q %+v %v", model, price, ok)
	}
	for _, name := range []string{"gemini-argon", "gemini-preview", "gemini-4-carbon", "unheard-of", ""} {
		if model, _, ok := b.ModelWithElidedVersion("", name); ok {
			t.Errorf("%q: %q, want none", name, model)
		}
	}
	if _, _, ok := (*Book)(nil).ModelWithElidedVersion("", "gemini-carbon"); ok {
		t.Error("no book, yet a model")
	}
}
