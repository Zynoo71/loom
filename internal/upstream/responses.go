package upstream

import (
	"sync"

	"github.com/Zynoo71/loom/internal/provider"
)

type chatResponsesScope uint8

const (
	preferResponsesForTools chatResponsesScope = iota + 1
	preferResponsesAlways
)

type chatModelKey struct {
	responsesBase string
	upstreamModel string
}

var chatResponsesPrefs = struct {
	sync.Mutex
	scopeByModel map[chatModelKey]chatResponsesScope
}{scopeByModel: map[chatModelKey]chatResponsesScope{}}

func RecordChatNeedsResponses(p *provider.Provider, upstreamModel string, withTools bool) {
	base := p.Bases[provider.Responses]
	if base == "" || upstreamModel == "" {
		return
	}
	key := chatModelKey{responsesBase: base, upstreamModel: upstreamModel}
	chatResponsesPrefs.Lock()
	defer chatResponsesPrefs.Unlock()
	if withTools {
		if chatResponsesPrefs.scopeByModel[key] == preferResponsesAlways {
			return
		}
		chatResponsesPrefs.scopeByModel[key] = preferResponsesForTools
		return
	}
	chatResponsesPrefs.scopeByModel[key] = preferResponsesAlways
}

func ForgetChatNeedsResponses(p *provider.Provider, upstreamModel string) {
	base := p.Bases[provider.Responses]
	if base == "" || upstreamModel == "" {
		return
	}
	key := chatModelKey{responsesBase: base, upstreamModel: upstreamModel}
	chatResponsesPrefs.Lock()
	delete(chatResponsesPrefs.scopeByModel, key)
	chatResponsesPrefs.Unlock()
}

func PrefersResponsesForChat(p *provider.Provider, upstreamModel string, hasToolsWithReasoning bool) bool {
	base := p.Bases[provider.Responses]
	if base == "" || upstreamModel == "" {
		return false
	}
	key := chatModelKey{responsesBase: base, upstreamModel: upstreamModel}
	chatResponsesPrefs.Lock()
	scope := chatResponsesPrefs.scopeByModel[key]
	chatResponsesPrefs.Unlock()
	return scope == preferResponsesAlways || (scope == preferResponsesForTools && hasToolsWithReasoning)
}
