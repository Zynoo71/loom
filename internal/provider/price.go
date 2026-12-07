package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// Price is a model's price set in providers.json (media is priced by its vendor's own rules).
type Price struct {
	Unit       string   `json:"unit"`
	In         float64  `json:"in"`          // input, excluding cache hits
	Out        float64  `json:"out"`         // output, including reasoning
	CacheRead  *float64 `json:"cache_read"`  // cache hits; charged at "in" when unset
	CacheWrite *float64 `json:"cache_write"` // cache writes; charged at "in" when unset
	Currency   string   `json:"currency"`    // e.g. CNY, USD
}

const (
	UnitMillionTokens = "mtok"
	tokensPerUnit     = 1e6
)

// Credits is the currency of what is counted in a vendor's own credits rather than money: a Dreamina call's cost,
// and the balance its CLI tells.
const Credits = "credits"

// Currencies are the main currencies, in the order a cost spent in several is shown.
var Currencies = []string{"USD", "CNY", "EUR", Credits}

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

func parsePrice(raw json.RawMessage) (Price, error) {
	var price Price
	if err := decodeStrict(raw, &price); err != nil {
		return Price{}, err
	}
	switch {
	case price.Unit != UnitMillionTokens:
		return Price{}, fmt.Errorf("unknown unit %q; only mtok (per million tokens) is supported", price.Unit)
	case !currencyPattern.MatchString(price.Currency):
		return Price{}, fmt.Errorf("currency %q must be three uppercase letters, e.g. CNY, USD", price.Currency)
	case price.In < 0 || price.Out < 0 || isNegative(price.CacheRead) || isNegative(price.CacheWrite):
		return Price{}, errors.New("prices cannot be negative")
	}
	return price, nil
}

func isNegative(optionalPrice *float64) bool { return optionalPrice != nil && *optionalPrice < 0 }

// Unset cache prices fall back to the input price, erring on the high side.
func (p Price) Cost(inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int64) float64 {
	cacheReadPrice, cacheWritePrice := p.In, p.In
	if p.CacheRead != nil {
		cacheReadPrice = *p.CacheRead
	}
	if p.CacheWrite != nil {
		cacheWritePrice = *p.CacheWrite
	}
	return (float64(inputTokens)*p.In + float64(outputTokens)*p.Out +
		float64(cacheReadTokens)*cacheReadPrice + float64(cacheWriteTokens)*cacheWritePrice) / tokensPerUnit
}
