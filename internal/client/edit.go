package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

// Object keeps its members in order, so an edit leaves the rest of providers.json as it was written.
type Object = jsonobj.Object

// KeyEnvs reads key_env written as a list, or as a single name (the older form).
func KeyEnvs(providerConfig Object) []string {
	var keyVars provider.KeyVars
	_ = json.Unmarshal(providerConfig.Get("key_env"), &keyVars)
	return keyVars.Names()
}

func KeyVars(providerConfig Object) []provider.KeyVar {
	var keyVars provider.KeyVars
	_ = json.Unmarshal(providerConfig.Get("key_env"), &keyVars)
	return keyVars
}

func SetKeyVars(providerConfig *Object, keyVars []provider.KeyVar) {
	if len(keyVars) == 0 {
		providerConfig.Del("key_env")
		return
	}
	encoded := make([]any, 0, len(keyVars))
	for _, keyVar := range keyVars {
		if keyVar.Note == "" {
			encoded = append(encoded, keyVar.Env)
		} else {
			encoded = append(encoded, keyVar)
		}
	}
	providerConfig.Set("key_env", encoded)
}

func (c Config) PlanForPreset(preset string) (vendors.Plan, vendors.Tile, bool) {
	chinaPreset := strings.TrimSuffix(preset, provider.GlobalSuffix)
	for _, tile := range c.Tiles {
		for _, plan := range tile.Plans {
			if plan.Preset == chinaPreset {
				return plan, tile, true
			}
		}
	}
	return vendors.Plan{}, vendors.Tile{}, false
}

// Edit is providers.json being changed: read with Config, written with Save.
type Edit struct {
	config    Config
	root      Object
	Providers []Object
}

func (config Config) Edit() (*Edit, error) {
	edit := &Edit{config: config}
	if len(config.Config) == 0 || string(config.Config) == "null" {
		return nil, fmt.Errorf("%s is not valid JSON; fix it by hand first", config.Path)
	}
	if err := json.Unmarshal(config.Config, &edit.root); err != nil {
		return nil, fmt.Errorf("%s: %w", config.Path, err)
	}
	if providers := edit.root.Get("providers"); providers != nil {
		if err := json.Unmarshal(providers, &edit.Providers); err != nil {
			return nil, fmt.Errorf("%s: providers: %w", config.Path, err)
		}
	}
	return edit, nil
}

// Find is the index of provider id, or -1.
func (e *Edit) Find(id string) int {
	return slices.IndexFunc(e.Providers, func(providerConfig Object) bool { return providerConfig.String("id") == id })
}

// Save is refused when providers.json changed since it was read.
func (e *Edit) Save(c *Client) error {
	e.root.Set("providers", e.Providers)
	return c.SaveConfig(e.config.Version, e.root)
}

func (e *Edit) SaveWithRename(c *Client, fromID, toID string) error {
	e.root.Set("providers", e.Providers)
	return c.SaveConfigWithRename(e.config.Version, e.root, fromID, toID)
}

func (e *Edit) objectOrEmpty(key string) (Object, error) {
	raw := e.root.Get(key)
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return Object{}, nil
	}
	return e.root.Object(key)
}

type Alias struct {
	Name   string   `json:"name"`
	Models []string `json:"models"`
}

func (e *Edit) Aliases() ([]Alias, error) {
	aliasesObj, err := e.objectOrEmpty("aliases")
	if err != nil {
		return nil, err
	}
	aliases := make([]Alias, 0, len(aliasesObj))
	for _, member := range aliasesObj {
		models, err := parseAliasModels(member.Value)
		if err != nil {
			return nil, fmt.Errorf("aliases.%s: %w", member.Key, err)
		}
		aliases = append(aliases, Alias{Name: member.Key, Models: models})
	}
	return aliases, nil
}

func (e *Edit) SetAlias(name string, models []string) error {
	aliasesObj, err := e.objectOrEmpty("aliases")
	if err != nil {
		return err
	}
	aliasesObj.Set(name, encodeAliasModels(models))
	e.root.Set("aliases", aliasesObj)
	return nil
}

func (e *Edit) RemoveAlias(name string) (bool, error) {
	aliasesObj, err := e.objectOrEmpty("aliases")
	if err != nil {
		return false, err
	}
	if aliasesObj.Get(name) == nil {
		return false, nil
	}
	aliasesObj.Del(name)
	if len(aliasesObj) == 0 {
		e.root.Del("aliases")
	} else {
		e.root.Set("aliases", aliasesObj)
	}
	return true, nil
}

func parseAliasModels(raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, err
		}
		return []string{single}, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var object struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return nil, err
	}
	return object.Models, nil
}

func encodeAliasModels(models []string) any {
	if len(models) == 1 {
		return models[0]
	}
	return struct {
		Models []string `json:"models"`
	}{Models: models}
}

type PriceEntry struct {
	Model string         `json:"model"`
	Price provider.Price `json:"price"`
}

type priceRecord struct {
	Unit       string   `json:"unit"`
	In         float64  `json:"in"`
	Out        float64  `json:"out"`
	CacheRead  *float64 `json:"cache_read,omitempty"`
	CacheWrite *float64 `json:"cache_write,omitempty"`
	Currency   string   `json:"currency"`
}

func (e *Edit) Prices() ([]PriceEntry, error) {
	pricesObj, err := e.objectOrEmpty("prices")
	if err != nil {
		return nil, err
	}
	entries := make([]PriceEntry, 0, len(pricesObj))
	for _, member := range pricesObj {
		var price provider.Price
		if err := json.Unmarshal(member.Value, &price); err != nil {
			return nil, fmt.Errorf("prices.%s: %w", member.Key, err)
		}
		entries = append(entries, PriceEntry{Model: member.Key, Price: price})
	}
	return entries, nil
}

func (e *Edit) SetPrice(model string, price provider.Price) error {
	pricesObj, err := e.objectOrEmpty("prices")
	if err != nil {
		return err
	}
	pricesObj.Set(model, priceRecord(price))
	e.root.Set("prices", pricesObj)
	return nil
}

func (e *Edit) RemovePrice(model string) (bool, error) {
	pricesObj, err := e.objectOrEmpty("prices")
	if err != nil {
		return false, err
	}
	if pricesObj.Get(model) == nil {
		return false, nil
	}
	pricesObj.Del(model)
	if len(pricesObj) == 0 {
		e.root.Del("prices")
	} else {
		e.root.Set("prices", pricesObj)
	}
	return true, nil
}

func (e *Edit) RenameProvider(fromID, toID string) error {
	index := e.Find(fromID)
	if index < 0 {
		return fmt.Errorf("no provider %q", fromID)
	}
	if toID == "" {
		return fmt.Errorf("new provider id cannot be empty")
	}
	if fromID == toID {
		return fmt.Errorf("provider id is already %q", fromID)
	}
	if e.Find(toID) >= 0 {
		return fmt.Errorf("provider %q already exists", toID)
	}
	rewriteModel := func(model string) string {
		if rest, ok := strings.CutPrefix(model, fromID+"/"); ok {
			return toID + "/" + rest
		}
		return model
	}
	aliasesObj, err := e.objectOrEmpty("aliases")
	if err != nil {
		return err
	}
	for _, member := range aliasesObj {
		models, err := parseAliasModels(member.Value)
		if err != nil {
			return err
		}
		for i, model := range models {
			models[i] = rewriteModel(model)
		}
		aliasesObj.Set(member.Key, encodeAliasModels(models))
	}
	pricesObj, err := e.objectOrEmpty("prices")
	if err != nil {
		return err
	}
	renamedPrices := Object{}
	for _, member := range pricesObj {
		renamedPrices.Set(rewriteModel(member.Key), member.Value)
	}

	e.Providers[index].Set("id", toID)
	if len(aliasesObj) > 0 {
		e.root.Set("aliases", aliasesObj)
	}
	if len(renamedPrices) > 0 {
		e.root.Set("prices", renamedPrices)
	}
	return nil
}

func (e *Edit) RemoveProvider(id string) error {
	index := e.Find(id)
	if index < 0 {
		return fmt.Errorf("no provider %q", id)
	}
	e.Providers = slices.Delete(e.Providers, index, index+1)
	return nil
}

func (e *Edit) RemoveProviderAndReferences(id string) error {
	index := e.Find(id)
	if index < 0 {
		return fmt.Errorf("no provider %q", id)
	}
	isOfProvider := func(model string) bool { return strings.HasPrefix(model, id+"/") }
	aliasesObj, err := e.objectOrEmpty("aliases")
	if err != nil {
		return err
	}
	keptAliases := Object{}
	for _, member := range aliasesObj {
		models, err := parseAliasModels(member.Value)
		if err != nil {
			return err
		}
		var remaining []string
		for _, model := range models {
			if !isOfProvider(model) {
				remaining = append(remaining, model)
			}
		}
		if len(remaining) > 0 {
			keptAliases.Set(member.Key, encodeAliasModels(remaining))
		}
	}
	pricesObj, err := e.objectOrEmpty("prices")
	if err != nil {
		return err
	}
	keptPrices := Object{}
	for _, member := range pricesObj {
		if !isOfProvider(member.Key) {
			keptPrices = append(keptPrices, member)
		}
	}

	e.Providers = slices.Delete(e.Providers, index, index+1)
	if len(keptAliases) == 0 {
		e.root.Del("aliases")
	} else {
		e.root.Set("aliases", keptAliases)
	}
	if len(keptPrices) == 0 {
		e.root.Del("prices")
	} else {
		e.root.Set("prices", keptPrices)
	}
	return nil
}

func (e *Edit) MoveProvider(id, target string) error {
	fromIndex := e.Find(id)
	if fromIndex < 0 {
		return fmt.Errorf("no provider %q", id)
	}
	var toIndex int
	maxPosition := max(1, len(e.Providers))
	switch target {
	case "top":
		toIndex = 0
	case "bottom":
		toIndex = maxPosition - 1
	default:
		position, err := strconv.Atoi(target)
		if err != nil || position < 1 || position > maxPosition {
			return fmt.Errorf("position must be 1..%d, top or bottom", maxPosition)
		}
		toIndex = position - 1
	}
	if len(e.Providers) <= 1 || fromIndex == toIndex {
		return nil
	}
	moved := e.Providers[fromIndex]
	without := slices.Delete(slices.Clone(e.Providers), fromIndex, fromIndex+1)
	e.Providers = slices.Insert(without, toIndex, moved)
	return nil
}

// Models reads a provider's models, each written either as "id" or as {id, upstream, kind}.
func Models(providerConfig Object) []Model {
	var rawModels []json.RawMessage
	_ = json.Unmarshal(providerConfig.Get("models"), &rawModels)
	var models []Model
	for _, rawModel := range rawModels {
		trimmed := bytes.TrimSpace(rawModel)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var model Model
		if trimmed[0] == '"' {
			_ = json.Unmarshal(trimmed, &model.ID)
		} else {
			_ = json.Unmarshal(trimmed, &model)
		}
		models = append(models, model)
	}
	return models
}

// SetModels writes the short form when a model has only an id, as the admin UI does.
func SetModels(providerConfig *Object, models []Model) {
	written := make([]any, 0, len(models))
	for _, model := range models {
		if model.Upstream == model.ID {
			model.Upstream = ""
		}
		if model.Upstream == "" && model.Kind == "" {
			written = append(written, model.ID)
		} else {
			written = append(written, model)
		}
	}
	providerConfig.Set("models", written)
}

// Name is what the model is called upstream.
func (m Model) Name() string {
	if m.Upstream != "" {
		return m.Upstream
	}
	return m.ID
}

var Kinds = func() (kinds []string) {
	for _, kind := range provider.Kinds {
		kinds = append(kinds, string(kind))
	}
	return kinds
}()

// In the order providers.json lists them.
var BaseURLFields = func() (fields []string) {
	for _, protocol := range provider.Protocols {
		fields = append(fields, protocol.BaseURLField())
	}
	return fields
}()

// NewProvider describes a provider to add: from a preset, or with base URLs of its own.
type NewProvider struct {
	ID       string
	Name     string
	Preset   string
	Bases    map[string]string // protocol → base URL, or the command for cli
	Resource string            // fills in the preset's template base URLs: Azure's resource, Cloudflare's account
	KeyEnv   string            // "" for none
}

// Draft fills in a new provider the way the admin UI does: the id from the preset, the key variable from
// the id (none for the Dreamina CLI). A preset makes one provider: more keys go to the one already there.
func (e *Edit) Draft(presetOrID string, baseByProtocol map[string]string) (NewProvider, error) {
	draft := NewProvider{Bases: map[string]string{}}
	for protocol, base := range baseByProtocol {
		if base != "" {
			draft.Bases[protocol] = base
		}
	}
	if _, isPreset := e.config.Presets[presetOrID]; isPreset {
		draft.Preset = presetOrID
	} else if len(draft.Bases) == 0 {
		return draft, fmt.Errorf("%q is not a preset (%s); a provider of your own needs a base URL, e.g. chat=https://…/v1",
			presetOrID, strings.Join(e.sortedPresetNames(), ", "))
	}
	draft.ID = presetOrID
	if draft.Preset != "" {
		for _, existing := range e.Providers {
			if isMadeFromPreset(existing, draft.Preset) {
				return draft, fmt.Errorf("%s is already added as %s; give it more keys with: loom provider key %s <key> <key>…", draft.Preset, existing.String("id"), existing.String("id"))
			}
		}
		draft.ID = SuggestID(draft.Preset, e.providerIDs())
	} else {
		if !providerIDPattern.MatchString(draft.ID) {
			return draft, fmt.Errorf("id %q may only use lowercase letters, digits and . _ -, starting with a letter or digit", draft.ID)
		}
		if draft.ID == provider.ReservedGroupPrefix {
			return draft, fmt.Errorf("id cannot be %q", draft.ID)
		}
		if e.Find(draft.ID) >= 0 {
			return draft, fmt.Errorf("provider %q already exists", draft.ID)
		}
	}
	if !draft.IsCLI(e.config) {
		draft.KeyEnv = KeyEnvFor(draft.ID)
	}
	return draft, nil
}

func (e *Edit) sortedPresetNames() []string {
	return slices.Sorted(maps.Keys(e.config.Presets))
}

// A provider written by hand names no preset, and counts as the preset's when it carries the preset's name as id.
func isMadeFromPreset(providerConfig Object, preset string) bool {
	return providerConfig.String("preset") == preset ||
		providerConfig.String("preset") == "" && providerConfig.String("id") == preset
}

func (n NewProvider) IsCLI(config Config) bool { return n.CLI(config) != "" }

// CLI is the Dreamina command the provider runs, "" for none.
func (n NewProvider) CLI(config Config) string {
	if command := n.Bases["cli"]; command != "" {
		return command
	}
	return config.Presets[n.Preset][string(provider.Dreamina)]
}

// FetchBody is what /config/fetch-models needs to list a provider that is not saved yet: its preset, resource and
// key, and its own base URLs, which Loom puts over the preset's. A template counts as not given: Loom fills the
// preset's in from the resource.
func (n NewProvider) FetchBody(config Config) map[string]any {
	givenBases := map[string]string{}
	for field, base := range n.Bases {
		if !provider.IsTemplate(base) {
			givenBases[field] = base
		}
	}
	if command := n.CLI(config); command != "" {
		givenBases[provider.Dreamina.BaseURLField()] = command
	}
	return map[string]any{"preset": n.Preset, "resource": n.Resource, "key_env": n.KeyEnv, "bases": givenBases}
}

// CanList reports whether Loom has where to ask for the provider's models before it is saved: the Dreamina CLI,
// a resource to fill the preset's templates in with, or a base URL of its own or its preset's that is no template.
func (n NewProvider) CanList(config Config) bool {
	if n.IsCLI(config) || n.Resource != "" {
		return true
	}
	ownAndPresetBases := slices.Concat(slices.Collect(maps.Values(n.Bases)), slices.Collect(maps.Values(config.Presets[n.Preset])))
	for _, base := range ownAndPresetBases {
		if base != "" && !provider.IsTemplate(base) {
			return true
		}
	}
	return false
}

// Add writes the fields in the order the admin UI writes them.
func (e *Edit) Add(newProvider NewProvider, models []Model) {
	var added Object
	added.Set("id", newProvider.ID)
	if newProvider.Name != "" {
		added.Set("name", newProvider.Name)
	}
	if newProvider.Preset != "" {
		added.Set("preset", newProvider.Preset)
	}
	if newProvider.Resource != "" {
		added.Set("resource", newProvider.Resource)
	}
	for _, protocolField := range BaseURLFields {
		if base := newProvider.Bases[protocolField]; base != "" {
			added.Set(protocolField, base)
		}
	}
	if newProvider.KeyEnv != "" {
		added.Set("key_env", []string{newProvider.KeyEnv}) // always a list, whatever the number of keys
	}
	SetModels(&added, models)
	e.Providers = append(e.Providers, added)
}

func (e *Edit) providerIDs() []string {
	var ids []string
	for _, providerConfig := range e.Providers {
		ids = append(ids, providerConfig.String("id"))
	}
	return ids
}

var (
	providerIDPattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	charactersUnsafeInID      = regexp.MustCompile(`[^a-z0-9._-]+`)
	charactersUnsafeInEnvName = regexp.MustCompile(`[^A-Z0-9]+`)
)

// SuggestID makes a provider id from a name, unused among taken: deepseek, then deepseek-2.
func SuggestID(name string, taken []string) string {
	base := strings.Trim(charactersUnsafeInID.ReplaceAllString(strings.ToLower(name), "-"), "-._")
	if base == "" {
		base = "provider"
	}
	if base == "group" { // group/<id> names routing groups
		base = "group-1"
	}
	id := base
	for suffix := 2; slices.Contains(taken, id); suffix++ {
		id = fmt.Sprintf("%s-%d", base, suffix)
	}
	return id
}

func KeyEnvFor(providerID string) string {
	name := charactersUnsafeInEnvName.ReplaceAllString(strings.ToUpper(providerID), "_") + "_API_KEY"
	if name[0] >= '0' && name[0] <= '9' {
		name = "P_" + name
	}
	return name
}

// AllModels, in place of a model's name, takes every model the upstream lists.
const AllModels = "all"

// Resolve turns model names into models. A name the upstream lists (by its full name or its upstream name)
// takes the upstream name and kind from there; name:kind sets the kind, for an upstream that cannot list its
// models (Ark); id=upstream or id=upstream:kind renames a model publicly; any other name is used as given.
func Resolve(names []string, offered []Model) []Model {
	var resolved []Model
	for _, rawName := range names {
		rawName = strings.TrimSpace(rawName)
		if rawName == "" {
			continue
		}
		if rawName == AllModels {
			resolved = append(resolved, offered...)
			continue
		}
		namePart, kindPart := rawName, ""
		if colonIndex := strings.LastIndex(rawName, ":"); colonIndex > 0 {
			if maybeKind := rawName[colonIndex+1:]; slices.Contains(Kinds, maybeKind) {
				namePart, kindPart = rawName[:colonIndex], maybeKind
			}
		}
		if id, upstream, hasAlias := strings.Cut(namePart, "="); hasAlias && id != "" && upstream != "" {
			model := Model{ID: id, Upstream: upstream, Kind: kindPart}
			if match, found := findOfferedModel(offered, upstream); found {
				if match.Upstream != "" {
					model.Upstream = match.Upstream
				}
				if model.Kind == "" {
					model.Kind = match.Kind
				}
			}
			resolved = append(resolved, model)
			continue
		}
		lookupName := rawName
		if kindPart != "" {
			lookupName = namePart
		}
		model := Model{ID: lookupName}
		if match, found := findOfferedModel(offered, lookupName); found {
			model = match
		}
		if kindPart != "" {
			model.Kind = kindPart
		}
		resolved = append(resolved, model)
	}
	return resolved
}

func findOfferedModel(offered []Model, name string) (Model, bool) {
	for _, offeredModel := range offered {
		if offeredModel.ID == name || (offeredModel.Upstream != "" && offeredModel.Upstream == name) {
			return offeredModel, true
		}
	}
	return Model{}, false
}
