package provider

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

// Preset is one of a vendor's offerings, ready to use: what a provider gets from "preset": <name>. Each vendor
// registers its own (package vendors), so all a vendor is lives in one file there.
type Preset struct {
	// Vendor is the vendor whose code serves the preset (vendors.Of): its model list, balance, plan and so on.
	Vendor string
	// Bases are the protocols it speaks: protocol → base URL, request URL = base + endpoint path (e.g.
	// /chat/completions); the command for dreamina. Only confirmed protocols are listed; others are added with
	// an explicit base URL. Anthropic bases are what each vendor gives for ANTHROPIC_BASE_URL, without /v1.
	Bases map[Protocol]string
	// Rejects are fields its upstream silently ignores, which Loom answers with 400 instead (see Rejects). They
	// add to the provider's own rejects; to send them anyway, give the base URL instead of the preset. Only
	// fields whose presence shows intent are listed, so a client that always sends penalties of 0 still works.
	// What Codex and Claude Code always send is left alone (store, include, prompt_cache_key; thinking,
	// context_management): Claude Code does not retry a context_management refusal, so rejecting it would break
	// every request. A field named in one protocol only never appears in another's requests.
	Rejects []string
	// The vendor's site for accounts outside mainland China, when it has one: the same service with the same paths,
	// as the preset <name>-global with the same rejects. Keys work on one site only.
	GlobalHost string
	// A plan is a subscription sold apart from the pay-as-you-go API (a coding plan, Ark's Agent Plan), which pays
	// for its calls: what they cost is what pay-as-you-go would have charged, not money spent.
	IsPlan bool

	isGlobalCopy bool
}

// GlobalSuffix names a vendor's global site: moonshot-global.
const GlobalSuffix = "-global"

// ResourcePlaceholder stands in a preset's base URL for what each account has of its own (an Azure resource's name,
// a Cloudflare account's id): such a base is a template, which a provider fills in with its resource, replaces with
// its own URL or goes without.
const ResourcePlaceholder = "<resource>"

func IsTemplate(base string) bool { return strings.Contains(base, ResourcePlaceholder) }

func (p Preset) hasTemplateBases() bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(p.Bases)), IsTemplate)
}

var (
	presets = map[string]Preset{}
	// presetBases and presetByHost find the preset of a provider given by base URL. Registration order matters:
	// presetByHost keeps the first preset registered on a host.
	presetBases  []presetBase
	presetByHost = map[string]Preset{}
)

type presetBase struct {
	base   string
	preset Preset
}

// RegisterPreset adds a preset, and its global site's copy when it has one. Vendors register theirs at init.
func RegisterPreset(name string, preset Preset) {
	registerOnePreset(name, preset)
	if preset.GlobalHost == "" {
		return
	}
	globalCopy := Preset{Vendor: preset.Vendor, Bases: map[Protocol]string{}, Rejects: preset.Rejects, IsPlan: preset.IsPlan, isGlobalCopy: true}
	for protocol, base := range preset.Bases {
		globalBase, _ := url.Parse(base)
		globalBase.Host = preset.GlobalHost
		globalCopy.Bases[protocol] = globalBase.String()
	}
	registerOnePreset(name+GlobalSuffix, globalCopy)
}

func registerOnePreset(name string, preset Preset) {
	presets[name] = preset
	for _, base := range preset.Bases {
		presetBases = append(presetBases, presetBase{base, preset})
		baseURL, err := url.Parse(base)
		if err != nil || baseURL.Host == "" {
			continue
		}
		if _, isTaken := presetByHost[baseURL.Host]; !isTaken {
			presetByHost[baseURL.Host] = preset
		}
	}
}

// SetVendor settles the provider's vendor, whether it is on that vendor's global site and whether it is on a plan.
func (p *Provider) SetVendor(presetName string) {
	preset := presetOf(presetName, p.Bases)
	p.Vendor, p.OnGlobalSite, p.OnPlan = preset.Vendor, preset.isGlobalCopy, preset.IsPlan
}

// presetOf is the preset a provider belongs to: its own; else the preset whose base URL its own are under; else
// the preset on their host; else none (a relay, a host of its own). A Dreamina CLI is Dreamina's.
func presetOf(presetName string, ownBases map[Protocol]string) Preset {
	if preset, ok := presets[presetName]; ok {
		return preset
	}
	if _, ok := ownBases[Dreamina]; ok {
		return presets[string(Dreamina)]
	}
	for _, protocol := range Protocols {
		if preset, ok := presetWithLongestBaseOver(ownBases[protocol]); ok {
			return preset
		}
	}
	for _, protocol := range Protocols {
		if preset, ok := presetOnHostOf(ownBases[protocol]); ok {
			return preset
		}
	}
	return Preset{}
}

// The longest base wins because Zhipu's API and plan share a host; of equals the first registered does (MiniMax's
// API before its plan, at the same URLs).
func presetWithLongestBaseOver(ownBase string) (Preset, bool) {
	if ownBase == "" {
		return Preset{}, false
	}
	var longest *presetBase
	for i, candidate := range presetBases {
		isUnder := ownBase == candidate.base || strings.HasPrefix(ownBase, candidate.base+"/")
		if isUnder && (longest == nil || len(candidate.base) > len(longest.base)) {
			longest = &presetBases[i]
		}
	}
	if longest == nil {
		return Preset{}, false
	}
	return longest.preset, true
}

func presetOnHostOf(ownBase string) (Preset, bool) {
	ownURL, err := url.Parse(ownBase)
	if err != nil || ownURL.Host == "" {
		return Preset{}, false
	}
	preset, ok := presetByHost[ownURL.Host]
	return preset, ok
}

// TemplatePresets lists the presets whose base URLs are templates.
func TemplatePresets() []string {
	var names []string
	for _, name := range PresetNames() {
		if presets[name].hasTemplateBases() {
			names = append(names, name)
		}
	}
	return names
}

func PresetNames() []string {
	return slices.Sorted(maps.Keys(presets))
}

// Presets returns the base URLs of every preset, by preset name.
func Presets() map[string]map[Protocol]string {
	basesByPreset := make(map[string]map[Protocol]string, len(presets))
	for name, preset := range presets {
		basesByPreset[name] = maps.Clone(preset.Bases)
	}
	return basesByPreset
}
