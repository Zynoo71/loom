// Package provider manages upstreams: parsing and validating providers.json, the presets vendors register,
// model resolution and aliases.
package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

type Key struct {
	Env   string
	Value string // "" when unset; never logged
	Note  string
}

func (k Key) Label() string {
	if k.Note != "" {
		return k.Note
	}
	return k.Env
}

func (p *Provider) KeyEnvs() []string {
	envs := make([]string, len(p.Keys))
	for i, key := range p.Keys {
		envs[i] = key.Env
	}
	return envs
}

// KeyVar is one item of key_env.
type KeyVar struct {
	Env  string `json:"env"`
	Note string `json:"note,omitempty"`
}

func (v *KeyVar) UnmarshalJSON(raw []byte) error {
	if json.Unmarshal(raw, &v.Env) == nil {
		return nil
	}
	type plain KeyVar
	var withNote plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&withNote); err != nil {
		return errors.New(`each key_env item is a variable name, or {"env": name, "note": text}`)
	}
	*v = KeyVar(withNote)
	return nil
}

// KeyVars is key_env, in the order the keys are tried.
type KeyVars []KeyVar

// Files written before key_env was a list give one name as a string.
func (e *KeyVars) UnmarshalJSON(raw []byte) error {
	var singleEnv string
	if json.Unmarshal(raw, &singleEnv) == nil {
		*e = nil
		if singleEnv != "" {
			*e = KeyVars{{Env: singleEnv}}
		}
		return nil
	}
	var keyVars []KeyVar
	if err := json.Unmarshal(raw, &keyVars); err != nil {
		if strings.Contains(err.Error(), "key_env item") {
			return err
		}
		return errors.New("key_env must be a list of environment variable names")
	}
	*e = keyVars
	return nil
}

func (e KeyVars) Names() []string {
	names := make([]string, len(e))
	for i, keyVar := range e {
		names[i] = keyVar.Env
	}
	return names
}

type Model struct {
	ID       string // public name, exposed as provider/ID
	Upstream string // name sent upstream; equals ID when not configured
	Kind     Kind
}

type Provider struct {
	ID    string              // referenced by model names, task ids and usage records; do not rename
	Name  string              // display only; equals ID when not configured
	Icon  string              // display only: a bundled logo (logos.Names), an http(s) URL or icons/<file>; empty lets the UI guess
	Bases map[Protocol]string // only the protocols it speaks; request URL = base + endpoint path (Dreamina: the command)
	Keys  []Key               // in order: the first usable one serves, the next takes over while it cools down

	Headers        map[string]string
	ForwardHeaders []string
	Models         []Model
	Rejects        []string

	// Vendor is the vendor whose code serves it (package vendors): its preset's, else the one its host belongs
	// to; "" for none, a relay or a host of its own.
	Vendor       string
	OnGlobalSite bool // that vendor's, for accounts outside mainland China
	// The subscription pays for its calls (Preset.IsPlan); their cost is pay-as-you-go's equivalent.
	OnPlan bool
	// Preset is the preset it was made from ("preset" in providers.json), "" for none: one without a name of its own
	// is shown by the preset's (vendors.Title).
	Preset string
}

func (p *Provider) Speaks(protocol Protocol) bool {
	_, ok := p.Bases[protocol]
	return ok
}

// FirstRejectedField is "" when the request carries none of the provider's rejects. "a.b" names field b inside object
// a, for an upstream that ignores part of an object (Qwen drops text.format but text itself is harmless).
func (p *Provider) FirstRejectedField(request map[string]json.RawMessage) string {
	for _, reject := range p.Rejects {
		field, subfield, isNested := strings.Cut(reject, ".")
		raw, ok := request[field]
		if !ok {
			continue
		}
		if !isNested {
			return reject
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) == nil {
			if _, ok := object[subfield]; ok {
				return reject
			}
		}
	}
	return ""
}

// Serves reports whether Loom can serve callers of a protocol with this provider: Loom translates responses to chat.
func (p *Provider) Serves(protocol Protocol) bool {
	return p.Speaks(protocol) || protocol == Responses && p.Speaks(Chat)
}

func (p *Provider) speaksText() bool {
	for protocol := range p.Bases {
		if protocol.IsText() {
			return true
		}
	}
	return false
}

func (p *Provider) speaksMedia() bool {
	for protocol := range p.Bases {
		if protocol.IsMedia() {
			return true
		}
	}
	return false
}

// Model finds a model by its public name.
func (p *Provider) Model(id string) (Model, bool) {
	for _, model := range p.Models {
		if model.ID == id {
			return model, true
		}
	}
	return Model{}, false
}

// Catalog is a parsed providers.json. It is read-only once parsed and safe to share across requests.
type Catalog struct {
	Providers []*Provider
	Aliases   map[string]Alias // short name → the models it names
	Prices    map[string]Price // provider/model → price
	Warnings  []string         // worth mentioning but not fatal, e.g. an unset key

	providerByID map[string]*Provider
}

// Empty is the catalog while providers.json does not exist yet.
func Empty() *Catalog {
	return &Catalog{Aliases: map[string]Alias{}, Prices: map[string]Price{}, providerByID: map[string]*Provider{}}
}

// Alias is a short name for one model, or for several of one kind tried in turn: the first serves, and each next one
// takes over when the one before it fails before answering (text and decisions only; package text).
type Alias struct {
	Models []string // provider/model, in the order they are tried
}

func (c *Catalog) Provider(id string) (*Provider, bool) {
	provider, ok := c.providerByID[id]
	return provider, ok
}

type Entry struct {
	Name     string // provider/model
	Provider *Provider
	Model    Model
}

func (c *Catalog) Entries() []Entry {
	var entries []Entry
	for _, provider := range c.Providers {
		for _, model := range provider.Models {
			entries = append(entries, Entry{Name: provider.ID + "/" + model.ID, Provider: provider, Model: model})
		}
	}
	return entries
}

// AliasEntries lists every alias as its first model, sorted by alias: an entry's Name is the alias.
func (c *Catalog) AliasEntries() []Entry {
	var entries []Entry
	for _, alias := range slices.Sorted(maps.Keys(c.Aliases)) {
		if entry, err := c.Resolve(alias); err == nil {
			entry.Name = alias
			entries = append(entries, entry)
		}
	}
	return entries
}
