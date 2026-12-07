package upstream

import (
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// An alias's models are tried in turn (provider.Catalog.Route). One that fails time and again (5xx, unreachable)
// rests, so the next serves at once rather than after another failure; an answer ends it. In memory only.
const (
	failuresToRest = 3
	firstRest      = 30 * time.Second
	maxRest        = 5 * time.Minute
)

var resting = struct {
	sync.Mutex
	byModelName map[string]*rest
}{byModelName: map[string]*rest{}}

type rest struct {
	consecutiveFailures int
	until               time.Time
	nextRest            time.Duration
}

// RecordModelFailure counts a failure that the next model of an alias may not share. modelName is provider/model.
func RecordModelFailure(modelName string) {
	resting.Lock()
	defer resting.Unlock()
	modelRest := resting.byModelName[modelName]
	if modelRest == nil {
		modelRest = &rest{nextRest: firstRest}
		resting.byModelName[modelName] = modelRest
	}
	modelRest.consecutiveFailures++
	if modelRest.consecutiveFailures >= failuresToRest {
		modelRest.until = now().Add(modelRest.nextRest)
		modelRest.nextRest = min(2*modelRest.nextRest, maxRest)
	}
}

func RecordModelAnswer(modelName string) {
	resting.Lock()
	delete(resting.byModelName, modelName)
	resting.Unlock()
}

// Resting models stay in the route rather than being dropped: the upstream has the last word.
// Strategies other than trying in turn (shares, budgets) would order the route here.
func RestingModelsLast(route []provider.Entry) []provider.Entry {
	if len(route) < 2 {
		return route
	}
	var ready, rested []provider.Entry
	for _, entry := range route {
		if isModelResting(entry.Name) || isEverySetKeyCooling(entry.Provider) {
			rested = append(rested, entry)
		} else {
			ready = append(ready, entry)
		}
	}
	return append(ready, rested...)
}

func isModelResting(modelName string) bool {
	resting.Lock()
	defer resting.Unlock()
	modelRest := resting.byModelName[modelName]
	return modelRest != nil && now().Before(modelRest.until)
}

// A provider without keys never counts as cooling.
func isEverySetKeyCooling(p *provider.Provider) bool {
	setKeyCount := 0
	for _, key := range p.Keys {
		if key.Value == "" {
			continue
		}
		setKeyCount++
		if !IsKeyCooling(p, key) {
			return false
		}
	}
	return setKeyCount > 0
}
