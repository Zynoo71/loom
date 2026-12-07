package upstream

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// A provider's keys are tried in order: the first usable one serves every request, so a conversation stays on
// one key and its prompt cache holds; the next takes over while it cools down after an upstream blamed it.

const (
	rateLimitCooldown = time.Minute
	refusedCooldown   = 10 * time.Minute
	maxCooldown       = 10 * time.Minute
)

// Cooldowns go by key value, not variable name, so a new key written to .env starts fresh; the values stay in
// memory only.
var cooldowns = struct {
	sync.Mutex
	endByProviderAndKeyValue map[string]time.Time
}{endByProviderAndKeyValue: map[string]time.Time{}}

var now = time.Now // replaced in tests

func providerAndKeyValue(p *provider.Provider, key provider.Key) string {
	return p.ID + "\x00" + key.Value
}

// PickKey returns the first set, untried key that is not cooling down. When all of those are cooling it returns
// the first of them anyway: the upstream has the last word.
func PickKey(p *provider.Provider, triedKeyEnvs map[string]bool) (provider.Key, bool) {
	if len(p.Keys) == 0 {
		isFirstAttempt := len(triedKeyEnvs) == 0
		return provider.Key{}, isFirstAttempt
	}
	cooldowns.Lock()
	defer cooldowns.Unlock()
	var firstCoolingKey *provider.Key
	for i, key := range p.Keys {
		if key.Value == "" || triedKeyEnvs[key.Env] {
			continue
		}
		if !isCoolingLocked(p, key) {
			return key, true
		}
		if firstCoolingKey == nil {
			firstCoolingKey = &p.Keys[i]
		}
	}
	if firstCoolingKey != nil {
		return *firstCoolingKey, true
	}
	return provider.Key{}, false
}

// Another key may fare better on a status that puts the fault on the key.
func IsBlamedOnKey(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusPaymentRequired ||
		status == http.StatusForbidden || status == http.StatusTooManyRequests
}

// The key rests for as long as the upstream's answer asks.
func CoolDownKey(p *provider.Provider, key provider.Key, response *http.Response) {
	if key.Value == "" || !IsBlamedOnKey(response.StatusCode) {
		return
	}
	cooldowns.Lock()
	cooldowns.endByProviderAndKeyValue[providerAndKeyValue(p, key)] = now().Add(cooldownFor(response))
	cooldowns.Unlock()
}

func cooldownFor(response *http.Response) time.Duration {
	if response.StatusCode != http.StatusTooManyRequests {
		return refusedCooldown
	}
	retryAfterSeconds, err := strconv.Atoi(response.Header.Get("Retry-After"))
	if err != nil || retryAfterSeconds <= 0 {
		return rateLimitCooldown
	}
	return min(time.Duration(retryAfterSeconds)*time.Second, maxCooldown)
}

func IsKeyCooling(p *provider.Provider, key provider.Key) bool {
	cooldowns.Lock()
	defer cooldowns.Unlock()
	return key.Value != "" && isCoolingLocked(p, key)
}

func isCoolingLocked(p *provider.Provider, key provider.Key) bool {
	return now().Before(cooldowns.endByProviderAndKeyValue[providerAndKeyValue(p, key)])
}
