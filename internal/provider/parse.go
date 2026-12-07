package provider

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/logos"
)

type fileJSON struct {
	Providers []providerJSON             `json:"providers"`
	Aliases   map[string]aliasJSON       `json:"aliases"`
	Prices    map[string]json.RawMessage `json:"prices"`
}

type providerJSON struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Icon           string            `json:"icon"`
	Preset         string            `json:"preset"`
	Chat           string            `json:"chat"`
	Responses      string            `json:"responses"`
	Anthropic      string            `json:"anthropic"`
	Ark            string            `json:"ark"`
	Images         string            `json:"images"`
	CLI            string            `json:"cli"`
	SystemOne      string            `json:"systemone"`
	Decisions      string            `json:"decisions"`
	Resource       string            `json:"resource"`
	KeyEnv         KeyVars           `json:"key_env"`
	Headers        map[string]string `json:"headers"`
	ForwardHeaders []string          `json:"forward_headers"`
	Models         []modelJSON       `json:"models"`
	Rejects        []string          `json:"rejects"`
}

func (p providerJSON) base(protocol Protocol) string {
	switch protocol {
	case Chat:
		return p.Chat
	case Responses:
		return p.Responses
	case Anthropic:
		return p.Anthropic
	case Ark:
		return p.Ark
	case Images:
		return p.Images
	case Dreamina:
		return p.CLI
	case SystemOne:
		return p.SystemOne
	case Decisions:
		return p.Decisions
	}
	return ""
}

type modelJSON struct {
	ID       string `json:"id"`
	Upstream string `json:"upstream"`
	Kind     Kind   `json:"kind"`
}

func (m *modelJSON) UnmarshalJSON(raw []byte) error {
	if isJSONString(raw) {
		*m = modelJSON{}
		return json.Unmarshal(raw, &m.ID)
	}
	type plain modelJSON
	var object plain
	if err := decodeStrict(raw, &object); err != nil {
		return err
	}
	*m = modelJSON(object)
	return nil
}

type aliasJSON struct {
	Models []string `json:"models"`
}

func (a *aliasJSON) UnmarshalJSON(raw []byte) error {
	if isJSONString(raw) {
		*a = aliasJSON{Models: []string{""}}
		return json.Unmarshal(raw, &a.Models[0])
	}
	type plain aliasJSON
	var object plain
	if err := decodeStrict(raw, &object); err != nil {
		return err
	}
	*a = aliasJSON(object)
	return nil
}

func isJSONString(raw []byte) bool { return len(raw) > 0 && raw[0] == '"' }

func decodeStrict(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// Routing groups are named group/<id>, so no provider can have this id.
const ReservedGroupPrefix = "group"

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	resourcePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
	envVarPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Parse reports every problem of providers.json at once, not just the first.
func Parse(providersJSON []byte, lookupEnv func(string) (string, bool)) (*Catalog, error) {
	var file fileJSON
	if err := decodeStrict(providersJSON, &file); err != nil {
		return nil, fmt.Errorf("parse providers.json: %w", err)
	}
	catalog := Empty()
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	for i, config := range file.Providers {
		where := fmt.Sprintf("providers[%d]", i)
		if config.ID != "" {
			where += fmt.Sprintf(" (%s)", config.ID)
		}
		provider, problems, warnings := buildProvider(config, lookupEnv)
		for _, problem := range problems {
			fail("%s: %s", where, problem)
		}
		for _, warning := range warnings {
			catalog.Warnings = append(catalog.Warnings, where+": "+warning)
		}
		if provider == nil {
			continue
		}
		if _, isDuplicate := catalog.providerByID[provider.ID]; isDuplicate {
			fail("%s: duplicate id %q", where, provider.ID)
			continue
		}
		catalog.providerByID[provider.ID] = provider
		catalog.Providers = append(catalog.Providers, provider)
	}

	for name, alias := range file.Aliases {
		if name == "" || strings.Contains(name, "/") {
			fail("aliases: %q must be non-empty and contain no \"/\"; aliases are for names without a provider", name)
			continue
		}
		if problems := catalog.aliasProblems(alias.Models); len(problems) > 0 {
			for _, problem := range problems {
				fail("aliases: %q %s", name, problem)
			}
			continue
		}
		catalog.Aliases[name] = Alias(alias)
	}
	for fullName, raw := range file.Prices {
		if _, exists := catalog.entryByFullName(fullName); !exists {
			fail("prices: %q does not exist; write it as provider/model", fullName)
			continue
		}
		price, err := parsePrice(raw)
		if err != nil {
			fail("prices: %q: %s", fullName, err)
			continue
		}
		catalog.Prices[fullName] = price
	}
	slices.Sort(catalog.Warnings)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return catalog, nil
}

func (c *Catalog) aliasProblems(models []string) []string {
	if len(models) == 0 {
		return []string{"names no model; write it as provider/model"}
	}
	var problems []string
	var first Entry
	for i, fullName := range models {
		entry, exists := c.entryByFullName(fullName)
		switch {
		case !exists:
			problems = append(problems, fmt.Sprintf("points to %q, which does not exist; write it as provider/model", fullName))
		case slices.Index(models, fullName) < i:
			problems = append(problems, fmt.Sprintf("lists %s twice", fullName))
		case i == 0:
			first = entry
		case first.Name != "" && entry.Model.Kind != first.Model.Kind:
			problems = append(problems, fmt.Sprintf("mixes kinds: %s is %s but %s is %s; the models it tries in turn must be of one kind",
				first.Name, first.Model.Kind, fullName, entry.Model.Kind))
		}
	}
	if kind := first.Model.Kind; len(models) > 1 && (kind == KindImage || kind == KindVideo) {
		problems = append(problems, fmt.Sprintf("names %d %s models; %s models are never tried in turn (a job submitted may already be charged), so name one", len(models), kind, kind))
	}
	return problems
}

// IsEnvVarName is the one rule for key_env in providers.json and for the keys of .env.
func IsEnvVarName(name string) bool { return envVarPattern.MatchString(name) }

func buildProvider(config providerJSON, lookupEnv func(string) (string, bool)) (built *Provider, problems, warnings []string) {
	if !idPattern.MatchString(config.ID) {
		problems = append(problems, fmt.Sprintf("id %q may only use lowercase letters, digits and . _ -, starting with a letter or digit", config.ID))
	} else if config.ID == ReservedGroupPrefix {
		problems = append(problems, fmt.Sprintf("id cannot be %q: routing groups are named %s/<id> and would clash", config.ID, config.ID))
	}
	name := strings.TrimSpace(config.Name)
	if name == "" {
		name = config.ID
	}
	if config.Icon != "" && !isValidIcon(config.Icon) {
		problems = append(problems, fmt.Sprintf("icon %q must be one of %s, an http(s) URL, or icons/<file> (a PNG, JPEG, WebP, GIF or SVG next to providers.json); or leave it out",
			config.Icon, strings.Join(logos.Names, ", ")))
	}
	for _, header := range config.ForwardHeaders {
		if strings.EqualFold(header, "Authorization") || strings.EqualFold(header, "X-Api-Key") {
			problems = append(problems, fmt.Sprintf("forward_headers cannot include %s: it carries the caller's Loom key, which is never sent upstream", header))
		}
	}
	provider := &Provider{
		ID:             config.ID,
		Name:           name,
		Icon:           config.Icon,
		Preset:         config.Preset,
		Bases:          map[Protocol]string{},
		Headers:        config.Headers,
		ForwardHeaders: config.ForwardHeaders,
		Rejects:        slices.Concat(presets[config.Preset].Rejects, config.Rejects),
	}

	problems = append(problems, provider.takePresetBases(config)...)
	problems = append(problems, provider.takeOwnBases(config)...)
	unfilledTemplates := provider.dropUnfilledTemplateBases()
	provider.SetVendor(config.Preset)
	if len(provider.Bases) == 0 && unfilledTemplates > 0 {
		problems = append(problems, fmt.Sprintf("preset %s needs resource (your account's id or resource's name), which its base URLs are made from; or set the base URLs you use", config.Preset))
	} else if len(provider.Bases) == 0 && config.Preset == "" {
		var urlFields []string
		for _, protocol := range Protocols {
			if protocol != Dreamina {
				urlFields = append(urlFields, protocol.BaseURLField())
			}
		}
		problems = append(problems, fmt.Sprintf("set a base URL for at least one protocol (%s), a %s command, or a preset", strings.Join(urlFields, " / "), Dreamina.BaseURLField()))
	}
	var mediaFields []string
	for _, protocol := range Protocols {
		if protocol.IsMedia() && provider.Speaks(protocol) {
			mediaFields = append(mediaFields, protocol.BaseURLField())
		}
	}
	if len(mediaFields) > 1 {
		problems = append(problems, fmt.Sprintf("set only one of %s: media requests would only ever go to %s; make separate providers instead",
			strings.Join(mediaFields, ", "), mediaFields[0]))
	}

	keyProblems, keyWarnings := provider.takeKeys(config.KeyEnv, lookupEnv)
	problems = append(problems, keyProblems...)
	warnings = append(warnings, keyWarnings...)
	problems = append(problems, provider.takeModels(config.Models)...)

	if len(problems) > 0 {
		return nil, problems, warnings
	}
	return provider, nil, warnings
}

func (p *Provider) takePresetBases(config providerJSON) (problems []string) {
	if config.Preset != "" {
		preset, isKnown := presets[config.Preset]
		if !isKnown {
			problems = append(problems, fmt.Sprintf("unknown preset %q; choose one of: %s", config.Preset, strings.Join(PresetNames(), ", ")))
		}
		for protocol, base := range preset.Bases {
			if config.Resource != "" {
				base = strings.ReplaceAll(base, ResourcePlaceholder, config.Resource)
			}
			p.Bases[protocol] = base
		}
		if config.Resource != "" && !preset.hasTemplateBases() {
			problems = append(problems, fmt.Sprintf("resource is for presets whose base URLs are templates (%s); %s has none", strings.Join(TemplatePresets(), ", "), config.Preset))
		}
	}
	if config.Resource != "" && !resourcePattern.MatchString(config.Resource) {
		problems = append(problems, fmt.Sprintf("resource %q should be your account's id or resource's name: letters, digits and -", config.Resource))
	}
	if config.Resource != "" && config.Preset == "" {
		problems = append(problems, "resource needs a preset whose base URLs are templates: "+strings.Join(TemplatePresets(), ", "))
	}
	return problems
}

func (p *Provider) takeOwnBases(config providerJSON) (problems []string) {
	for _, protocol := range Protocols {
		raw := config.base(protocol)
		if raw == "" {
			continue
		}
		base, err := normalizeBase(raw)
		if protocol == Dreamina {
			base, err = normalizeCommand(raw)
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", protocol, err))
			continue
		}
		p.Bases[protocol] = base
	}
	return problems
}

// A template base the provider did not replace is a protocol it does not speak.
func (p *Provider) dropUnfilledTemplateBases() (dropped int) {
	for protocol, base := range p.Bases {
		if IsTemplate(base) {
			delete(p.Bases, protocol)
			dropped++
		}
	}
	return dropped
}

func (p *Provider) takeKeys(keyVars KeyVars, lookupEnv func(string) (string, bool)) (problems, warnings []string) {
	for _, keyVar := range keyVars {
		env := keyVar.Env
		switch {
		case !envVarPattern.MatchString(env):
			problems = append(problems, fmt.Sprintf("key_env %q must be an environment variable name, not the key itself", env))
		case slices.ContainsFunc(p.Keys, func(key Key) bool { return key.Env == env }):
			problems = append(problems, fmt.Sprintf("key_env lists %s twice", env))
		default:
			value, _ := lookupEnv(env)
			p.Keys = append(p.Keys, Key{Env: env, Value: value, Note: keyVar.Note})
			if value == "" {
				warnings = append(warnings, fmt.Sprintf("environment variable %s is not set; the upstream will reject calls that use it", env))
			}
		}
	}
	return problems, warnings
}

func (p *Provider) takeModels(configs []modelJSON) (problems []string) {
	if len(configs) == 0 {
		problems = append(problems, "models is empty")
	}
	indexByID := map[string]int{}
	for i, config := range configs {
		where := fmt.Sprintf("models[%d]", i)
		if config.ID == "" {
			problems = append(problems, where+": empty id")
			continue
		}
		where += fmt.Sprintf(" (%s)", config.ID)
		upstreamName := cmp.Or(config.Upstream, config.ID)
		if firstIndex, isTaken := indexByID[config.ID]; isTaken {
			problems = append(problems, fmt.Sprintf("%s: models[%d] has this public name already; give this one another (its upstream name can stay %s)", where, firstIndex, upstreamName))
			continue
		}
		indexByID[config.ID] = i
		kind, problem := p.settleKind(config.Kind, config.Upstream+" "+config.ID)
		if problem != "" {
			problems = append(problems, where+": "+problem)
			continue
		}
		p.Models = append(p.Models, Model{ID: config.ID, Upstream: upstreamName, Kind: kind})
	}
	return problems
}

func (p *Provider) settleKind(declared Kind, modelNames string) (kind Kind, problem string) {
	if declared == "" {
		return p.defaultKind(modelNames)
	}
	return p.checkDeclaredKind(declared)
}

func (p *Provider) defaultKind(modelNames string) (kind Kind, problem string) {
	if p.Speaks(SystemOne) && GuessKind(modelNames) == KindDecision {
		return KindDecision, ""
	}
	switch {
	case p.speaksText():
		return KindText, ""
	case p.speaksMedia():
		return "", `this provider only generates media, so set kind: {"id": "…", "kind": "image"} or "video"`
	}
	return KindDecision, ""
}

func (p *Provider) checkDeclaredKind(declared Kind) (kind Kind, problem string) {
	if !slices.Contains(Kinds, declared) {
		return "", fmt.Sprintf("unknown kind %q; choose one of: %s", declared, joinKinds(Kinds, ", "))
	}
	var servingFields []string
	for _, protocol := range Protocols {
		if !slices.Contains(protocol.Kinds(), declared) {
			continue
		}
		if p.Speaks(protocol) {
			return declared, ""
		}
		servingFields = append(servingFields, protocol.BaseURLField())
	}
	whatToAdd := "one of those"
	if len(servingFields) == 1 {
		whatToAdd = "it"
	}
	return "", fmt.Sprintf("kind is %s, but this provider does not speak %s, so Loom cannot serve it; remove the model or add %s", declared, joinWithOr(servingFields), whatToAdd)
}

func joinWithOr(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	lastIndex := len(words) - 1
	return strings.Join(words[:lastIndex], ", ") + " or " + words[lastIndex]
}

func joinKinds(kinds []Kind, separator string) string {
	names := make([]string, len(kinds))
	for i, kind := range kinds {
		names[i] = string(kind)
	}
	return strings.Join(names, separator)
}

func normalizeCommand(raw string) (string, error) {
	command := strings.TrimSpace(raw)
	if command == "" || strings.ContainsAny(command, " \t") {
		return "", fmt.Errorf("%q should be a command name or an absolute path, without arguments", raw)
	}
	if strings.Contains(command, "/") && !strings.HasPrefix(command, "/") {
		return "", fmt.Errorf("%q should be an absolute path", raw)
	}
	return command, nil
}

func normalizeBase(raw string) (string, error) {
	baseURL, err := url.Parse(raw)
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" {
		return "", fmt.Errorf("%q is not an http(s) URL", raw)
	}
	if baseURL.RawQuery != "" || baseURL.Fragment != "" {
		return "", fmt.Errorf("%q must not have a query string or fragment", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}
