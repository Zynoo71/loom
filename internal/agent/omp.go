package agent

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
)

const (
	ompLoomProvider    = "loom"
	ompLoomModelPrefix = ompLoomProvider + "/"
)

// omp is Oh My Pi (oh-my-pi), pi's fork: models.yml adds providers to its own (its docs: custom models and
// providers), and config.yml's modelRoles say which model each role starts with, default the main one. Loom lists
// its models there as a "loom" provider, picked with /model as loom/<provider/model>; the roles are its user's. omp
// reads them when it starts.
type omp struct{}

func (omp) info() Info {
	return Info{Protocol: provider.Chat, NeedsRestart: true, ListsLoomModels: true}
}

func (omp) knownAgent() known.Agent { return known.OMP }

func (o omp) modelsPath() string { return filepath.Join(o.knownAgent().Dir(), "models.yml") }

func (o omp) configPath() string { return filepath.Join(o.knownAgent().Dir(), "config.yml") }

func (o omp) listedModelCount() (int, error) {
	modelsFile, err := readYAMLMapping(o.modelsPath())
	if err != nil {
		return 0, err
	}
	loomProvider := yamlChild(yamlChild(modelsFile, "providers"), ompLoomProvider)
	return len(yamlItems(yamlChild(loomProvider, "models"))), nil
}

// listModels leaves models.yml's other providers. A model listed before keeps its entry, with what its user added
// to it (a context window, say).
func (o omp) listModels(loom Loom) error {
	modelsFile, err := readYAMLMapping(o.modelsPath())
	if err != nil {
		return err
	}
	loomProvider := yamlChild(yamlChild(modelsFile, "providers"), ompLoomProvider)
	listedEntryByID := map[string]*yaml.Node{}
	for _, entry := range yamlItems(yamlChild(loomProvider, "models")) {
		listedEntryByID[yamlScalar(yamlChild(entry, "id"))] = entry
	}
	entries := &yaml.Node{Kind: yaml.SequenceNode}
	for _, model := range loom.Models {
		entry := listedEntryByID[model.ID]
		if entry == nil {
			entry = &yaml.Node{Kind: yaml.MappingNode}
			setYAMLScalar(entry, "id", model.ID)
		}
		entries.Content = append(entries.Content, entry)
	}
	baseURL := loom.openAIBaseURL()
	if loom.BaseURL == keepListedBaseURL {
		baseURL = yamlScalar(yamlChild(loomProvider, "baseUrl"))
	}
	if loomProvider == nil {
		loomProvider = &yaml.Node{Kind: yaml.MappingNode}
	}
	setYAMLScalar(loomProvider, "baseUrl", baseURL)
	setYAMLScalar(loomProvider, "api", openAICompletionsAPI)
	setYAMLScalar(loomProvider, "apiKey", loom.apiKeyOrPlaceholder())
	setYAMLChild(loomProvider, "models", entries)
	providers := yamlChild(modelsFile, "providers")
	if providers == nil {
		providers = &yaml.Node{Kind: yaml.MappingNode}
		setYAMLChild(modelsFile, "providers", providers)
	}
	setYAMLChild(providers, ompLoomProvider, loomProvider)
	return writeYAML(o.modelsPath(), modelsFile)
}

func (o omp) startModel() (string, error) {
	configFile, err := readYAMLMapping(o.configPath())
	return yamlScalar(yamlChild(yamlChild(configFile, "modelRoles"), "default")), err
}

func (o omp) renameStartModelProvider(fromProviderID, toProviderID string) error {
	return o.rewriteModelRoles(func(roleModel string) (string, bool) {
		loomModel, isLoomModel := strings.CutPrefix(roleModel, ompLoomModelPrefix)
		renamed := modelUnderRenamedProvider(loomModel, fromProviderID, toProviderID)
		return ompLoomModelPrefix + renamed, isLoomModel && renamed != loomModel
	})
}

// unlistModels takes each role on one of Loom's models out of config.yml: omp would start on a model it no longer
// has.
func (o omp) unlistModels() error {
	modelsFile, err := readYAMLMapping(o.modelsPath())
	if err != nil {
		return err
	}
	if providers := yamlChild(modelsFile, "providers"); yamlChild(providers, ompLoomProvider) != nil {
		deleteYAMLChild(providers, ompLoomProvider)
		if err := writeYAML(o.modelsPath(), modelsFile); err != nil {
			return err
		}
	}
	return o.rewriteModelRoles(func(roleModel string) (string, bool) {
		return removeRole, strings.HasPrefix(roleModel, ompLoomModelPrefix)
	})
}

// removeRole, as the model a role is rewritten to, takes the role out.
const removeRole = ""

func (o omp) rewriteModelRoles(rewrite func(roleModel string) (newModel string, isChanged bool)) error {
	configFile, err := readYAMLMapping(o.configPath())
	if err != nil {
		return err
	}
	roles := yamlChild(configFile, "modelRoles")
	if roles == nil {
		return nil
	}
	anyChanged := false
	for i := 0; i+1 < len(roles.Content); i += 2 {
		newModel, isChanged := rewrite(roles.Content[i+1].Value)
		if !isChanged {
			continue
		}
		anyChanged = true
		if newModel == removeRole {
			roles.Content = append(roles.Content[:i], roles.Content[i+2:]...)
			i -= 2
		} else {
			roles.Content[i+1].Value = newModel
		}
	}
	if !anyChanged {
		return nil
	}
	return writeYAML(o.configPath(), configFile)
}

// readYAMLMapping is a YAML file's top mapping, as nodes so that its user's comments and order stay when it is
// written back; an empty one when the file is missing or empty.
func readYAMLMapping(path string) (*yaml.Node, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	if err != nil {
		return nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	return document.Content[0], nil
}

func writeYAML(path string, mapping *yaml.Node) error {
	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	if err := encoder.Encode(mapping); err != nil {
		return err
	}
	return config.WriteAtomic(path, encoded.Bytes(), privateFileMode)
}

// The yaml helpers below take a nil node for an empty one, so lookups chain without checks.

func yamlChild(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func yamlScalar(node *yaml.Node) string {
	if node == nil {
		return ""
	}
	return node.Value
}

func yamlItems(sequence *yaml.Node) []*yaml.Node {
	if sequence == nil {
		return nil
	}
	return sequence.Content
}

func setYAMLScalar(mapping *yaml.Node, key, value string) {
	setYAMLChild(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Value: value})
}

func setYAMLChild(mapping *yaml.Node, key string, child *yaml.Node) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1] = child
			return
		}
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, child)
}

func deleteYAMLChild(mapping *yaml.Node, key string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}
