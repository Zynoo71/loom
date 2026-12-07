package provider

import (
	"fmt"
	"strings"
)

type NotFoundError struct {
	Name      string
	Available []string // every provider/model
}

func (e *NotFoundError) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("model %q does not exist: providers.json has no models yet", e.Name)
	}
	return fmt.Sprintf("model %q does not exist. Available: %s", e.Name, strings.Join(e.Available, ", "))
}

// AmbiguousError: a bare model name exists under several providers; Loom does not pick one for the caller.
type AmbiguousError struct {
	Name       string
	Candidates []string
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("model %q exists under several providers; spell it out: %s (or give it a short name in aliases)",
		e.Name, strings.Join(e.Candidates, ", "))
}

// Resolve tries, in order: an alias (its first model), provider/model, a bare model name.
// Model names may contain "/" themselves (e.g. z-ai/glm-5), so a failed provider/model match falls back to
// the bare-name search. Only public names match, never upstream names: renaming exists so callers need not
// know what the upstream calls a model.
func (c *Catalog) Resolve(name string) (Entry, error) {
	if alias, ok := c.Aliases[name]; ok {
		name = alias.Models[0]
	}
	if entry, ok := c.entryByFullName(name); ok {
		return entry, nil
	}
	var matches []Entry
	for _, entry := range c.Entries() {
		if entry.Model.ID == name {
			matches = append(matches, entry)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		var allNames []string
		for _, entry := range c.Entries() {
			allNames = append(allNames, entry.Name)
		}
		return Entry{}, &NotFoundError{Name: name, Available: allNames}
	}
	var candidates []string
	for _, match := range matches {
		candidates = append(candidates, match.Name)
	}
	return Entry{}, &AmbiguousError{Name: name, Candidates: candidates}
}

// Route lists what serves a caller's model name, in the order to try.
func (c *Catalog) Route(name string) ([]Entry, error) {
	alias, ok := c.Aliases[name]
	if !ok {
		entry, err := c.Resolve(name)
		if err != nil {
			return nil, err
		}
		return []Entry{entry}, nil
	}
	entries := make([]Entry, len(alias.Models))
	for i, fullName := range alias.Models {
		entries[i], _ = c.entryByFullName(fullName)
	}
	return entries, nil
}

func (c *Catalog) entryByFullName(fullName string) (Entry, bool) {
	providerID, modelID, ok := strings.Cut(fullName, "/")
	if !ok {
		return Entry{}, false
	}
	provider, ok := c.providerByID[providerID]
	if !ok {
		return Entry{}, false
	}
	model, ok := provider.Model(modelID)
	return Entry{Name: fullName, Provider: provider, Model: model}, ok
}
