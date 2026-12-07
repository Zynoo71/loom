package agent

import (
	"fmt"
	"strings"
	"sync"
)

// agentFilesMutex keeps Loom's changes to the agents' files one at a time: a reload syncs the listed models (Sync)
// on its own while a rename rewrites the model an agent starts with, both read-modify-writes of the same file in
// Grok.
var agentFilesMutex sync.Mutex

func modelUnderRenamedProvider(model, fromProviderID, toProviderID string) string {
	if modelPart, isOfProvider := strings.CutPrefix(model, fromProviderID+"/"); isOfProvider {
		return toProviderID + "/" + modelPart
	}
	return model
}

// RenameProvider follows a provider's new id in every agent that names one of its models. The models an agent
// lists are not renamed here: Sync lists them by their new names.
func (m Manager) RenameProvider(from, to string, loom Loom) error {
	agentFilesMutex.Lock()
	defer agentFilesMutex.Unlock()
	savedByAgent, err := m.loadSavedFields()
	if err != nil {
		return err
	}
	var firstErr error
	noteFailure := func(agentTitle string, err error) {
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %v", agentTitle, err)
		}
	}
	for _, a := range switchables {
		if !a.knownAgent().Installed() {
			continue
		}
		status, err := a.status(loom, savedByAgent[infoOf(a).Name])
		if err != nil {
			noteFailure(infoOf(a).Title, err)
			continue
		}
		renamedChoice := Choice{Model: modelUnderRenamedProvider(status.Model, from, to), Aliases: map[string]string{}}
		isRenamed := renamedChoice.Model != status.Model
		for alias, aliasModel := range status.Aliases {
			renamedChoice.Aliases[alias] = modelUnderRenamedProvider(aliasModel, from, to)
			isRenamed = isRenamed || renamedChoice.Aliases[alias] != aliasModel
		}
		if status.ThroughLoom && isRenamed {
			noteFailure(infoOf(a).Title, a.switchTo(loom, renamedChoice))
		}
	}
	for _, a := range listers {
		if a.knownAgent().Installed() {
			noteFailure(infoOf(a).Title, a.renameStartModelProvider(from, to))
		}
	}
	return firstErr
}
