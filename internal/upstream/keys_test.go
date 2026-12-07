package upstream

import (
	"net/http"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

func TestPickKeyServesFirstUsableKeyWhileBlamedKeysRest(t *testing.T) {
	clock := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	p := &provider.Provider{ID: "pick", Keys: []provider.Key{{Env: "A", Value: "a"}, {Env: "B"}, {Env: "C", Value: "c"}}}
	pick := func(tried map[string]bool) string {
		key, found := PickKey(p, tried)
		if !found {
			return "-"
		}
		return key.Env
	}

	if got := pick(nil); got != "A" {
		t.Fatalf("the first set key serves: %s", got)
	}
	CoolDownKey(p, p.Keys[0], &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"30"}}})
	if got := pick(nil); got != "C" {
		t.Errorf("A rests, B is unset, so C: %s", got)
	}
	clock = clock.Add(31 * time.Second)
	if got := pick(nil); got != "A" {
		t.Errorf("A is back after its Retry-After: %s", got)
	}
	CoolDownKey(p, p.Keys[0], &http.Response{StatusCode: http.StatusUnauthorized})
	CoolDownKey(p, p.Keys[2], &http.Response{StatusCode: http.StatusPaymentRequired})
	if got := pick(nil); got != "A" || pick(map[string]bool{"A": true}) != "C" || pick(map[string]bool{"A": true, "C": true}) != "-" {
		t.Errorf("all resting: tried in order anyway, until each is tried")
	}
	CoolDownKey(p, p.Keys[0], &http.Response{StatusCode: http.StatusInternalServerError})
	p.Keys[0].Value = "a2"
	if got := pick(nil); got != "A" || IsKeyCooling(p, p.Keys[0]) {
		t.Errorf("a new value starts fresh; a 500 blames no key: %s", got)
	}

	keyless := &provider.Provider{ID: "none"}
	if key, found := PickKey(keyless, nil); !found || key.Env != "" {
		t.Errorf("a provider without keys sends none")
	}
	unset := &provider.Provider{ID: "unset", Keys: []provider.Key{{Env: "X"}}}
	if _, found := PickKey(unset, nil); found {
		t.Errorf("keys configured but none set: nothing to use")
	}
}
