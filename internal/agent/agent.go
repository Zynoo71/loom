// Package agent points the coding agents on this machine at Loom, in one of two ways. One it switches (Claude Code,
// Codex): it reads which model the agent starts with, switches it to a Loom model by writing the agent's own
// configuration, and puts back what it changed. One it lists in (pi, omp, Grok): Loom's models join the agent's own in its
// model picker (/model), and the model it starts with stays its user's. As in CC Switch, Loom owns a few fields in
// each agent's files and leaves every other one as it is. Before the first switch it keeps their values
// (agents.json) and a copy of each file (agent-backups/), both next to providers.json; Restore writes the values back.
package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/provider"
)

type Info struct {
	Name            string            `json:"name"`
	Title           string            `json:"title"`
	Protocol        provider.Protocol `json:"protocol"` // what it speaks to Loom
	NeedsRestart    bool              `json:"restart"`  // a switch reaches it then, not with its next session
	HasOwnService   bool              `json:"direct"`   // an official one (a login) to go back to; pi has none
	ListsLoomModels bool              `json:"lists"`    // in its model picker, rather than being switched to one
	// AliasSlots are the model aliases it pins, each to a model of Loom's (known.Agent.ModelAliases); Choice.Aliases
	// fills them.
	AliasSlots []string `json:"alias_slots,omitempty"`
	Logo       string   `json:"logo,omitempty"`
}

// described is an agent that tells what is its own of its Info; package known tells the rest.
type described interface {
	info() Info
	knownAgent() known.Agent
}

func infoOf(a described) Info {
	info, entry := a.info(), a.knownAgent()
	info.Name, info.Title, info.AliasSlots, info.Logo = entry.Name, entry.Title, entry.ModelAliases, entry.Logo
	return info
}

type Status struct {
	Info
	ThroughLoom      bool              `json:"loom"`
	Model            string            `json:"model"`             // the Loom model when through Loom, else its own; "" for its default
	Aliases          map[string]string `json:"aliases,omitempty"` // Claude Code through Loom: an alias that is not on Model → its model
	OwnModel         string            `json:"own"`               // what Restore goes back to (an agent that lists: the one it starts with); "" for its default
	CanRestore       bool              `json:"can_restore"`       // through Loom, with a direct setup Loom knows how to put back
	ListedModelCount int               `json:"listed,omitempty"`
}

type Choice struct {
	Model   string            `json:"model"`
	Aliases map[string]string `json:"aliases,omitempty"` // Claude Code: opus, sonnet, haiku, fable; "" or missing follows Model
}

// Loom is this Loom as an agent reaches it.
type Loom struct {
	BaseURL string  // http://host:port, without a path
	APIKey  string  // "" when it has none
	Models  []Model // for an agent that lists them
}

// keepListedBaseURL as Loom.BaseURL lists Loom's models at the address the agent already has them at.
const keepListedBaseURL = ""

const placeholderAPIKey = "loom"

func (l Loom) openAIBaseURL() string { return l.BaseURL + "/v1" }

// apiKeyOrPlaceholder is never empty, and Loom takes the placeholder when it has no key: without a key Claude Code
// would send its claude.ai login instead, and pi offers only the models it has a key for.
func (l Loom) apiKeyOrPlaceholder() string {
	if l.APIKey == "" {
		return placeholderAPIKey
	}
	return l.APIKey
}

type Model struct {
	ID       string // provider/model, what the agent sends
	Upstream string // the name the upstream knows it by, to find what the agent already knows about it
}

// ownedFields are the fields Loom owns in an agent's files, each as written there (JSON or TOML text); nil for a
// field that is absent.
type ownedFields map[string]*string

type switchable interface {
	described
	ownedFiles() []string
	readOwnedFields() (ownedFields, error)
	status(loom Loom, saved ownedFields) (Status, error)
	switchTo(loom Loom, choice Choice) error
	writeOwnedFields(fields ownedFields) error // a nil field is deleted
	// unswitchedFields are what Restore writes when Loom saved nothing (the agent was switched by hand); nil when
	// unknown.
	unswitchedFields() ownedFields
}

var switchables = []switchable{claudeCode{}, codex{}}

// lister is an agent Loom lists its models in, beside the agent's own, rather than one it switches: its user picks
// among them with /model, and the model it starts with is theirs.
type lister interface {
	described
	listedModelCount() (int, error)
	listModels(loom Loom) error // in place of those listed before
	// unlistModels also clears the model the agent starts with when that is one of Loom's: it would start on a model
	// it no longer has.
	unlistModels() error
	renameStartModelProvider(fromProviderID, toProviderID string) error
}

type startModelReader interface {
	startModel() (string, error) // "" for the agent's own default
}

var listers = []lister{pi{}, omp{}, grok{}}

func findLister(name string) lister {
	for _, a := range listers {
		if infoOf(a).Name == name && a.knownAgent().Installed() {
			return a
		}
	}
	return nil
}

func findSwitchable(name string) switchable {
	for _, a := range switchables {
		if infoOf(a).Name == name && a.knownAgent().Installed() {
			return a
		}
	}
	return nil
}

type Manager struct {
	ConfigDir string // Loom's
}

func (m Manager) Find(name string) (Info, bool) {
	if a := findSwitchable(name); a != nil {
		return infoOf(a), true
	}
	if a := findLister(name); a != nil {
		return infoOf(a), true
	}
	return Info{}, false
}

func (m Manager) List(loom Loom) ([]Status, error) {
	savedByAgent, err := m.loadSavedFields()
	if err != nil {
		return nil, err
	}
	statuses := []Status{}
	for _, a := range switchables {
		if !a.knownAgent().Installed() {
			continue
		}
		status, err := m.status(a, loom, savedByAgent)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", infoOf(a).Title, err)
		}
		statuses = append(statuses, status)
	}
	for _, a := range listers {
		if !a.knownAgent().Installed() {
			continue
		}
		status, err := listerStatus(a)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", infoOf(a).Title, err)
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

func listerStatus(a lister) (Status, error) {
	listedCount, err := a.listedModelCount()
	status := Status{Info: infoOf(a), ThroughLoom: listedCount > 0, ListedModelCount: listedCount}
	if reader, ok := a.(startModelReader); ok && err == nil {
		status.OwnModel, err = reader.startModel()
	}
	return status, err
}

func (m Manager) ListLoomModels(name string, loom Loom) (Status, error) {
	return changeListing(name, func(a lister) error { return a.listModels(loom) })
}

func (m Manager) UnlistLoomModels(name string) (Status, error) {
	return changeListing(name, func(a lister) error { return a.unlistModels() })
}

func changeListing(name string, change func(lister) error) (Status, error) {
	agentFilesMutex.Lock()
	defer agentFilesMutex.Unlock()
	a := findLister(name)
	if a == nil {
		return Status{}, fmt.Errorf("%s is not an agent Loom lists its models in", name)
	}
	if err := change(a); err != nil {
		return Status{}, err
	}
	return listerStatus(a)
}

// Sync is for when Loom's models or its key have changed. One agent's failure does not keep the others from being
// synced.
func (m Manager) Sync(loom Loom) error {
	agentFilesMutex.Lock()
	defer agentFilesMutex.Unlock()
	loom.BaseURL = keepListedBaseURL
	var firstErr error
	for _, a := range listers {
		if !a.knownAgent().Installed() {
			continue
		}
		if listedCount, err := a.listedModelCount(); err != nil || listedCount == 0 {
			continue
		}
		if err := a.listModels(loom); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %v", infoOf(a).Title, err)
		}
	}
	return firstErr
}

func (m Manager) status(a switchable, loom Loom, savedByAgent map[string]ownedFields) (Status, error) {
	saved := savedByAgent[infoOf(a).Name]
	status, err := a.status(loom, saved)
	status.Info = infoOf(a)
	status.CanRestore = status.HasOwnService && status.ThroughLoom && (saved != nil || a.unswitchedFields() != nil)
	return status, err
}

func (m Manager) Use(name string, loom Loom, choice Choice) (Status, error) {
	agentFilesMutex.Lock()
	defer agentFilesMutex.Unlock()
	a := findSwitchable(name)
	if a == nil {
		return Status{}, fmt.Errorf("%s is not an agent Loom switches", name)
	}
	savedByAgent, err := m.loadSavedFields()
	if err != nil {
		return Status{}, err
	}
	if isFirstSwitch := savedByAgent[name] == nil; isFirstSwitch {
		if err := m.saveForRestore(a, name, savedByAgent); err != nil {
			return Status{}, err
		}
	}
	if err := a.switchTo(loom, choice); err != nil {
		return Status{}, err
	}
	return m.status(a, loom, savedByAgent)
}

func (m Manager) saveForRestore(a switchable, name string, savedByAgent map[string]ownedFields) error {
	fields, err := a.readOwnedFields()
	if err != nil {
		return err
	}
	savedByAgent[name] = fields
	for _, path := range a.ownedFiles() {
		if err := m.backUpOnce(name, path); err != nil {
			return err
		}
	}
	return m.writeSavedFields(savedByAgent)
}

// Restore puts back what an agent had before its first switch to Loom.
func (m Manager) Restore(name string, loom Loom) (Status, error) {
	agentFilesMutex.Lock()
	defer agentFilesMutex.Unlock()
	a := findSwitchable(name)
	if a == nil {
		return Status{}, fmt.Errorf("%s is not an agent Loom switches", name)
	}
	if !infoOf(a).HasOwnService {
		return Status{}, fmt.Errorf("%s has no official service of its own to go back to; pick another model", infoOf(a).Title)
	}
	savedByAgent, err := m.loadSavedFields()
	if err != nil {
		return Status{}, err
	}
	fields := savedByAgent[name]
	if fields == nil {
		fields = a.unswitchedFields()
	}
	if fields == nil {
		return Status{}, fmt.Errorf("Loom does not know what %s had before", infoOf(a).Title)
	}
	if err := a.writeOwnedFields(fields); err != nil {
		return Status{}, err
	}
	delete(savedByAgent, name)
	if err := m.writeSavedFields(savedByAgent); err != nil {
		return Status{}, err
	}
	return m.status(a, loom, savedByAgent)
}

func (m Manager) savedFieldsPath() string { return filepath.Join(m.ConfigDir, "agents.json") }

func (m Manager) loadSavedFields() (map[string]ownedFields, error) {
	savedByAgent := map[string]ownedFields{}
	content, err := os.ReadFile(m.savedFieldsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return savedByAgent, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(content, &savedByAgent); err != nil {
		return nil, fmt.Errorf("%s: %v", m.savedFieldsPath(), err)
	}
	return savedByAgent, nil
}

// privateFileMode: the agents keep keys in their files, and an agent's own gateway token may be among the fields
// Loom saves.
const privateFileMode = 0o600

func (m Manager) writeSavedFields(savedByAgent map[string]ownedFields) error {
	content, err := json.MarshalIndent(savedByAgent, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(m.savedFieldsPath(), append(content, '\n'), privateFileMode)
}

// backUpOnce copies an agent's file into agent-backups/<agent>/ unless a copy is there: the one kept is the file
// as it was before Loom first wrote it.
func (m Manager) backUpOnce(agentName, path string) error {
	backupPath := filepath.Join(m.ConfigDir, "agent-backups", agentName, filepath.Base(path))
	if _, err := os.Stat(backupPath); err == nil {
		return nil
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return config.WriteAtomic(backupPath, content, privateFileMode)
}

func fieldText(object jsonobj.Object, key string) *string {
	if raw := object.Get(key); raw != nil {
		text := string(raw)
		return &text
	}
	return nil
}

func putField(object *jsonobj.Object, key string, text *string) {
	if text == nil {
		object.Del(key)
	} else {
		object.Set(key, json.RawMessage(*text))
	}
}

// readJSONObject takes a missing file for an empty object. A file that is not a JSON object is an error, so that
// it is never overwritten.
func readJSONObject(path string) (jsonobj.Object, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return jsonobj.Object{}, nil
	}
	if err != nil {
		return nil, err
	}
	object, err := jsonobj.Parse(content)
	if err != nil {
		return nil, fmt.Errorf("%s is not a JSON object (%v); fix or remove it first", path, err)
	}
	return object, nil
}

func writeJSONObject(path string, object jsonobj.Object) error {
	var indented bytes.Buffer
	if err := json.Indent(&indented, jsonobj.Encode(object), "", "  "); err != nil {
		return err
	}
	indented.WriteByte('\n')
	return config.WriteAtomic(path, indented.Bytes(), privateFileMode)
}

func jsonStringField(value string) *string {
	text := string(jsonobj.Encode(value))
	return &text
}

// jsonStringValue is "" for a field that is absent or not a JSON string.
func jsonStringValue(field *string) string {
	var value string
	if field != nil {
		_ = json.Unmarshal([]byte(*field), &value)
	}
	return value
}
