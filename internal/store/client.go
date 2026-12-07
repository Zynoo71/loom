package store

import (
	"strings"

	"github.com/Zynoo71/loom/internal/agent/known"
)

const (
	unknownClient  = "Unknown"
	loomTestClient = "Loom Test"
)

// ClientName names the program a call came from: a coding agent Loom knows by its title (known.ByUserAgent), any
// other by the first word of its User-Agent less its version (curl, Python-urllib). Calls recorded before Loom kept
// the User-Agent have none, like calls sent without one.
func ClientName(userAgent string) string {
	name, _ := clientOf(userAgent)
	return name
}

// ClientLogo is a known agent's logo (known.Agent.Logo), "loom" for Loom's own tests and "unknown" for no
// User-Agent, which the app draws as its mark and a question mark; "" for any other.
func ClientLogo(userAgent string) string {
	_, agent := clientOf(userAgent)
	return agent.Logo
}

// clientOf returns a known.Agent with only its logo for Loom's tests and for calls without a User-Agent.
func clientOf(userAgent string) (string, known.Agent) {
	firstProduct, _, _ := strings.Cut(userAgent, " ")
	name := withoutNumericVersion(firstProduct)
	switch {
	case name == "":
		return unknownClient, known.Agent{Logo: "unknown"}
	case name == "loom" || strings.HasPrefix(name, "loom/"): // a build from source is versioned by its commit
		return loomTestClient, known.Agent{Logo: "loom"}
	}
	if agent, ok := known.ByUserAgent(name); ok {
		return agent.Title, agent
	}
	return name, known.Agent{}
}

// withoutNumericVersion cuts "/8.7.1" from "curl/8.7.1" but leaves "OpenAI/Python" whole.
func withoutNumericVersion(product string) string {
	slash := strings.IndexByte(product, '/')
	if slash < 0 || slash+1 >= len(product) {
		return product
	}
	if afterSlash := product[slash+1]; afterSlash < '0' || afterSlash > '9' {
		return product
	}
	return product[:slash]
}
