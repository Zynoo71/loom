package vendors

import (
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
)

// TypeSafe: its Jev decision models over the TypeSafe format, which it made and others copy. Every Jev is $0.042 per
// million input tokens, its output free (its models page, checked 2026-10-15).
type typesafe struct{ openAICompatible }

func init() {
	register("typesafe", typesafe{}, map[string]provider.Preset{
		"typesafe": {Bases: map[provider.Protocol]string{provider.SystemOne: "https://api.typesafe.ai"}},
	})
	registerTile(Tile{Name: "TypeSafe", Subtitle: "Jev", Group: Official, Logo: "typesafe", Plans: []Plan{{Preset: "typesafe", Label: "API", Name: "TypeSafe",
		Models: []string{"jev-latest"}}}})
	provider.RegisterKindWords(provider.KindDecision, "jev-")
}

const jevInputPriceUSD = 0.042

func (typesafe) ListPrice(model string) (provider.Price, bool) {
	if strings.HasPrefix(model, "jev-") {
		return provider.Price{Unit: provider.UnitMillionTokens, In: jevInputPriceUSD, Currency: "USD"}, true
	}
	return provider.Price{}, false
}
