package upstream

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

func TestRestingModelsLastPutsCoolingProvidersLastToo(t *testing.T) {
	clock := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	a := &provider.Provider{ID: "ra", Keys: []provider.Key{{Env: "A", Value: "a"}}}
	b := &provider.Provider{ID: "rb"}
	route := []provider.Entry{{Name: "ra/m", Provider: a}, {Name: "rb/m", Provider: b}}
	order := func() string {
		var names []string
		for _, entry := range RestingModelsLast(route) {
			names = append(names, entry.Name)
		}
		return strings.Join(names, ",")
	}

	RecordModelFailure("ra/m")
	RecordModelFailure("ra/m")
	if got := order(); got != "ra/m,rb/m" {
		t.Errorf("two failures do not rest it: %s", got)
	}
	RecordModelFailure("ra/m")
	if got := order(); got != "rb/m,ra/m" {
		t.Errorf("three do: %s", got)
	}
	clock = clock.Add(31 * time.Second)
	if got := order(); got != "ra/m,rb/m" {
		t.Errorf("back after 30 seconds: %s", got)
	}
	RecordModelFailure("ra/m")
	clock = clock.Add(31 * time.Second)
	if got := order(); got != "rb/m,ra/m" {
		t.Errorf("failing again rests it for a minute: %s", got)
	}
	RecordModelAnswer("ra/m")
	if got := order(); got != "ra/m,rb/m" {
		t.Errorf("an answer ends it: %s", got)
	}

	CoolDownKey(a, a.Keys[0], &http.Response{StatusCode: http.StatusTooManyRequests})
	if got := order(); got != "rb/m,ra/m" {
		t.Errorf("its only key cools down: %s", got)
	}
	RecordModelFailure("rb/m")
	RecordModelFailure("rb/m")
	RecordModelFailure("rb/m")
	if got := order(); got != "ra/m,rb/m" {
		t.Errorf("both resting: as listed: %s", got)
	}
}
