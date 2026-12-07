package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/agent"
	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/client"
)

const agentsUsage = `usage:
  loom agents [--json]
  loom agents use <agent> <model> [<slot>=<model>…] [--json]
  loom agents restore <agent> [--json]
  loom agents list <agent> <on|off> [--json]
  loom agents hide <agent> [<agent>…] [--json]
  loom agents show <agent> [<agent>…] [--json]`

func (x *cli) runAgentsCommand(_ context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(agentsUsage)
	}
	if len(args) == 0 {
		return x.listAgents()
	}
	switch args[0] {
	case "use":
		return x.useAgent(args[1:])
	case "restore":
		return x.restoreAgent(args[1:])
	case "list":
		return x.setAgentListing(args[1:])
	case "hide":
		return x.hideAgents(args[1:])
	case "show":
		return x.showAgents(args[1:])
	default:
		return x.usageErr("%s", agentsUsage)
	}
}

func (x *cli) listAgents() int {
	visible, err := x.loom.Agents()
	if err != nil {
		return x.fail(err)
	}
	installed, err := x.loom.InstalledAgents()
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"agents": visible, "installed": installed})
	}
	hasHidden := slices.ContainsFunc(installed, func(agentInfo client.InstalledAgent) bool { return agentInfo.IsHidden })
	if len(visible) == 0 && !hasHidden {
		x.println(muted("no coding agents found on this machine"))
		return exitOK
	}
	x.print(client.AgentsTable(visible, installed))
	return exitOK
}

func (x *cli) useAgent(args []string) int {
	if len(args) < 2 {
		return x.usageErr("usage: loom agents use <agent> <model> [<slot>=<model>…]")
	}
	name, model := args[0], args[1]
	aliases := map[string]string{}
	for _, assignment := range args[2:] {
		slot, slotModel, ok := strings.Cut(assignment, "=")
		if !ok || slot == "" || slotModel == "" {
			return x.usageErr("%q: alias overrides must be <slot>=<model>", assignment)
		}
		aliases[slot] = slotModel
	}
	choice := agent.Choice{Model: model}
	if len(aliases) > 0 {
		choice.Aliases = aliases
	}
	status, err := x.loom.UseAgent(name, choice)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(status)
	}
	when := "takes effect on next session"
	if status.NeedsRestart {
		when = fmt.Sprintf("restart %s to apply", status.Title)
	}
	x.println(ok("✓"), bold(status.Title), muted("→"), status.Model, muted("· "+when))
	return exitOK
}

func (x *cli) restoreAgent(args []string) int {
	if len(args) != 1 {
		return x.usageErr("usage: loom agents restore <agent>")
	}
	status, err := x.loom.RestoreAgent(args[0])
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(status)
	}
	target := "direct"
	if status.OwnModel != "" {
		target = "direct · " + status.OwnModel
	}
	when := "takes effect on next session"
	if status.NeedsRestart {
		when = fmt.Sprintf("restart %s to apply", status.Title)
	}
	x.println(ok("✓"), bold(status.Title), muted("restored to"), target, muted("· "+when))
	return exitOK
}

func (x *cli) setAgentListing(args []string) int {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
		return x.usageErr("usage: loom agents list <agent> <on|off>")
	}
	var status agent.Status
	var err error
	if args[1] == "on" {
		status, err = x.loom.ListAgentModels(args[0])
	} else {
		status, err = x.loom.UnlistAgentModels(args[0])
	}
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(status)
	}
	if status.ThroughLoom {
		x.println(ok("✓"), bold(status.Title), muted("now lists"), client.Plural(status.ListedModelCount, "Loom model"), muted("in /model"))
	} else {
		x.println(ok("✓"), bold(status.Title), muted("now lists only its own models"))
	}
	return exitOK
}

func (x *cli) hideAgents(names []string) int {
	if code := x.validateKnownAgentArgs("usage: loom agents hide <agent> [<agent>…]", names); code != exitOK {
		return code
	}
	updated, err := x.updateHiddenAgents(func(hidden map[string]bool) {
		for _, name := range names {
			hidden[name] = true
		}
	})
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"agents": updated})
	}
	x.println(ok("✓"), "hidden:", strings.Join(names, ", "))
	return exitOK
}

func (x *cli) showAgents(names []string) int {
	if code := x.validateKnownAgentArgs("usage: loom agents show <agent> [<agent>…]", names); code != exitOK {
		return code
	}
	updated, err := x.updateHiddenAgents(func(hidden map[string]bool) {
		for _, name := range names {
			delete(hidden, name)
		}
	})
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"agents": updated})
	}
	x.println(ok("✓"), "shown:", strings.Join(names, ", "))
	return exitOK
}

func (x *cli) validateKnownAgentArgs(usage string, names []string) int {
	if len(names) == 0 {
		return x.usageErr("%s", usage)
	}
	for _, name := range names {
		if strings.HasPrefix(name, "-") {
			return x.usageErr("%s", usage)
		}
		if _, isKnown := known.Named(name); !isKnown {
			return x.fail(fmt.Errorf("unknown coding agent %q", name))
		}
	}
	return exitOK
}

func (x *cli) updateHiddenAgents(mutate func(map[string]bool)) ([]client.InstalledAgent, error) {
	installed, err := x.loom.InstalledAgents()
	if err != nil {
		return nil, err
	}
	hiddenSet := map[string]bool{}
	for _, agentInfo := range installed {
		if agentInfo.IsHidden {
			hiddenSet[agentInfo.Name] = true
		}
	}
	mutate(hiddenSet)
	hidden := make([]string, 0, len(hiddenSet))
	for name := range hiddenSet {
		hidden = append(hidden, name)
	}
	slices.Sort(hidden)
	return x.loom.SetHiddenAgents(hidden)
}
