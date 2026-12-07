package vendors

import (
	"cmp"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
)

// Tile is a vendor as the app's add-provider sheet shows it (GET /config): its name and logo, and the presets it
// sells as plans, the pay-as-you-go API first. A vendor that sells subscriptions apart from its API (coding plans,
// Ark's Agent Plan) has them as plans of their own, so the API and a plan can both be added, each with its key. Each
// vendor's file registers its tile; one serving several Go vendors (Kimi's API and Kimi Code) is registered once, in
// the file they share.
type Tile struct {
	ID       string `json:"id"` // its first plan's preset
	Name     string `json:"name"`
	Subtitle string `json:"sub,omitempty"` // its product (Workers AI), its models (Jev)
	Group    Group  `json:"group"`
	Logo     string `json:"logo,omitempty"` // a bundled logo (logos.Names), which its providers show
	Plans    []Plan `json:"plans"`          // one, the vendor's API, for a vendor without plans
}

// Plan is one of a tile's presets. Its models are the ones its vendor documents for coding tools (checked
// 2026-09-29), which the form fills in.
type Plan struct {
	Preset string   `json:"preset"`
	Label  string   `json:"label"` // its name beside the tile's others: API, Coding Plan
	Name   string   `json:"name"`  // a provider's name when it is added: Kimi Code
	Models []string `json:"models,omitempty"`
	Note   string   `json:"note,omitempty"` // what to know before adding it: a key it shares with the API, say
	// Resource names what fills in its template base URLs (resource in providers.json): Cloudflare's account,
	// Azure's resource.
	Resource      string `json:"resource,omitempty"`
	KeyIsAPIToken bool   `json:"token,omitempty"` // Cloudflare's; the form says so
}

// Group is where a tile is in the sheet.
type Group string

const (
	Official Group = "official" // a vendor's own API
	Relay    Group = "relay"    // one reselling many makers' models
	Local    Group = "local"    // on this Mac
)

// The sheet shows the tiles in this order, by id: a new vendor's tile is added here.
var tileOrder = []string{
	"deepseek", "moonshot", "qwen", "openai", "anthropic", "gemini", "xai", "zhipu", "minimax", "ark", "mistral", "azure",
	"typesafe", "cloudflare", "openrouter", "siliconflow", "groq", "ollama", "dreamina",
}

var (
	tileByID           = map[string]Tile{}
	vendorNameByPreset = map[string]string{}
)

func registerTile(tile Tile) {
	tile.ID = tile.Plans[0].Preset
	tileByID[tile.ID] = tile
}

func Tiles() []Tile {
	ordered := make([]Tile, len(tileOrder))
	for i, id := range tileOrder {
		ordered[i] = tileByID[id]
	}
	return ordered
}

// A global site's preset is the plan of its China preset.
func planOf(preset string) (Plan, bool) {
	chinaPreset := strings.TrimSuffix(preset, provider.GlobalSuffix)
	for _, tile := range tileByID {
		for _, plan := range tile.Plans {
			if plan.Preset == chinaPreset {
				return plan, true
			}
		}
	}
	return Plan{}, false
}

// Title is the provider's display name: its own when it was given one; else the name of what its preset (its id,
// without one) reaches: Kimi, Kimi Global, Kimi Code; else its id.
func Title(p *provider.Provider) string {
	if hasNameOfItsOwn := p.Name != "" && p.Name != p.ID; hasNameOfItsOwn {
		return p.Name
	}
	preset := cmp.Or(p.Preset, p.ID)
	plan, ok := planOf(preset)
	if !ok {
		return p.ID
	}
	if strings.HasSuffix(preset, provider.GlobalSuffix) {
		return plan.Name + " Global"
	}
	return plan.Name
}

func Logo(p *provider.Provider) string {
	if p.Vendor == "" {
		return ""
	}
	for _, tile := range tileByID {
		for _, plan := range tile.Plans {
			if vendorNameByPreset[plan.Preset] == p.Vendor {
				return tile.Logo
			}
		}
	}
	return ""
}
