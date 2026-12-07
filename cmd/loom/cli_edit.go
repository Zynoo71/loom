package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Zynoo71/loom/internal/client"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/media/dreamina"
	"github.com/Zynoo71/loom/internal/provider"
)

var providerUsage = `usage:
  loom provider <id>                              one provider in full
  loom provider add <preset> key=… models=a,b     from a preset (loom presets); models=all takes all; supports id=upstream[:kind]; key=- reads stdin
  loom provider add <id> chat=https://… key=… models=…   your own OpenAI-compatible upstream
                                                  also: name=, key_env=, ` + strings.Join(client.BaseURLFields[1:], "=, ") + `=,
                                                  resource= (Azure's resource, Cloudflare's account id)
  loom provider set <id> <field>=<value>…         update name, preset, resource, icon, key_env, urls, rejects, forward_headers, headers (field= clears)
  loom provider rename <old-id> <new-id>          rename provider and update aliases, prices, calls and agents
  loom provider move <id> <pos|top|bottom>        change provider order in providers.json
  loom provider key <id> <key> [<key>…]           set keys in .env in order (- reads stdin, "" removes from .env)
  loom provider key note <id> <slot|ENV> <note>   set or clear a key note
  loom provider key rm <id> <slot|ENV>            remove a key slot from providers.json and .env
  loom provider models <id> [add|rm <model>…]     its models, and what else the upstream offers (supports id=upstream[:kind])
  loom provider rm <id> [--force | -f]            remove provider (--force also removes referencing aliases and prices)
  loom provider test [<id> | --all] [--cached]    test one or all providers (also: loom test)`

const (
	listErrorRunes        = 120
	modelsInAddHint       = 2
	millisecondsPerSecond = 1000
)

func (x *cli) runProviderCommand(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(providerUsage)
	}
	if len(args) == 0 {
		return x.usageErr("%s", providerUsage)
	}
	switch args[0] {
	case "add":
		return x.addProvider(ctx, args[1:])
	case "set":
		return x.setProvider(ctx, args[1:])
	case "rename":
		return x.renameProvider(ctx, args[1:])
	case "move":
		return x.moveProvider(ctx, args[1:])
	case "key":
		return x.runProviderKeyCommand(ctx, args[1:])
	case "models":
		return x.editProviderModels(ctx, args[1:])
	case "rm":
		return x.removeProvider(ctx, args[1:])
	case "test":
		return x.testProvider(ctx, args[1:])
	}
	if len(args) > 1 {
		return x.usageErr("%s", providerUsage)
	}
	return x.showProvider(ctx, args[0])
}

var (
	addFields = append([]string{"name", "key", "key_env", "models", "resource"}, client.BaseURLFields...)
	setFields = append([]string{"name", "preset", "resource", "icon", "key_env", "rejects", "forward_headers", "headers"}, client.BaseURLFields...)
)

func (x *cli) addProvider(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return x.usageErr("%s", providerUsage)
	}
	presetOrID, assignments := args[0], args[1:]
	valueByField := map[string]string{}
	for _, assignment := range assignments {
		field, value, isAssignment := strings.Cut(assignment, "=")
		if !isAssignment || !slices.Contains(addFields, field) {
			return x.usageErr("%q: fields are k=v, one of %s", assignment, strings.Join(addFields, ", "))
		}
		valueByField[field] = value
	}
	loadedConfig, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	baseByProtocol := map[string]string{}
	for _, protocol := range client.BaseURLFields {
		baseByProtocol[protocol] = valueByField[protocol]
	}
	draft, err := edit.Draft(presetOrID, baseByProtocol)
	if err != nil {
		return x.fail(err)
	}
	draft.Name, draft.Resource = valueByField["name"], valueByField["resource"]
	if keyEnv, isGiven := valueByField["key_env"]; isGiven {
		draft.KeyEnv = keyEnv
	}
	if rawKey := valueByField["key"]; rawKey != "" {
		if draft.KeyEnv == "" {
			return x.usageErr("%s needs no key", draft.ID)
		}
		key, err := x.readKeyInput(rawKey)
		if err != nil {
			return x.usageErr("%s", err)
		}
		keyInfo, err := x.loom.SetKey(draft.KeyEnv, key)
		if err != nil {
			return x.fail(err)
		}
		x.println(ok("✓"), "key saved to .env as", draft.KeyEnv, muted(keyInfo.Hint))
	}

	var offered []client.Model
	canList := draft.CanList(loadedConfig)
	var wantedNames []string
	if rawModels := valueByField["models"]; rawModels != "" {
		wantedNames = splitTrimmedCSV(rawModels)
	}
	namesModels := len(wantedNames) > 0
	if !namesModels {
		if plan, _, hasPlan := loadedConfig.PlanForPreset(draft.Preset); hasPlan && len(plan.Models) > 0 {
			wantedNames = plan.Models
			namesModels = true
		}
	}
	// The upstream's list names the models, and gives Dreamina's their CLI name and kind.
	needsUpstreamList := !namesModels || slices.Contains(wantedNames, client.AllModels) || draft.IsCLI(loadedConfig)
	if canList && needsUpstreamList {
		if offered, err = x.loom.FetchModels(draft.FetchBody(loadedConfig)); err != nil {
			return x.fail(fmt.Errorf("listing %s's models: %w", draft.ID, err))
		}
	}
	if !namesModels {
		if !canList {
			return x.usageErr("%s cannot list its models: name them with their kind, models=<model>:image,<model>:video", draft.ID)
		}
		if len(offered) == 0 {
			x.printf("%s listed no models; name them with models=<model>…\n", draft.ID)
			return exitFailure
		}
		x.printf("%s offers %s; name the ones to use:\n", draft.ID, client.Plural(len(offered), "model"))
		x.print(client.ModelRows(offered, "  "))
		x.println(muted("  " + addCommandNamingModels(args, offered)))
		return exitFailure
	}
	models := client.Resolve(wantedNames, offered)
	edit.Add(draft, models)
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), "added", bold(draft.ID), "with", client.Plural(len(models), "model"), muted("· loom provider "+draft.ID))
	return exitOK
}

// The key is left out of the command to run again: it is saved already.
func addCommandNamingModels(addArgs []string, offered []client.Model) string {
	words := []string{"loom provider add"}
	for _, argument := range addArgs {
		if !strings.HasPrefix(argument, "key=") && !strings.HasPrefix(argument, "models=") {
			if strings.ContainsAny(argument, " \t") {
				argument = strconv.Quote(argument)
			}
			words = append(words, argument)
		}
	}
	var exampleModelIDs []string
	for _, model := range offered[:min(modelsInAddHint, len(offered))] {
		exampleModelIDs = append(exampleModelIDs, model.ID)
	}
	return strings.Join(append(words, "models="+strings.Join(exampleModelIDs, ",")), " ")
}

func (x *cli) setProvider(ctx context.Context, args []string) int {
	if len(args) < 2 {
		return x.usageErr("usage: loom provider set <id> <field>=<value>…")
	}
	providerID, assignments := args[0], args[1:]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	index := edit.Find(providerID)
	if index < 0 {
		return x.fail(fmt.Errorf("no provider %q", providerID))
	}
	target := &edit.Providers[index]
	accumulatedHeaders := map[string]string{}
	shouldUpdateHeaders := false
	for _, assignment := range assignments {
		field, value, isAssignment := strings.Cut(assignment, "=")
		if !isAssignment || !slices.Contains(setFields, field) {
			return x.usageErr("%q: fields are k=v, one of %s", assignment, strings.Join(setFields, ", "))
		}
		switch field {
		case "rejects", "forward_headers", "key_env":
			items := splitTrimmedCSV(value)
			if len(items) == 0 {
				target.Del(field)
			} else {
				target.Set(field, items)
			}
		case "headers":
			shouldUpdateHeaders = true
			if strings.TrimSpace(value) == "" {
				accumulatedHeaders = map[string]string{}
				continue
			}
			for _, part := range splitHeaderAssignments(value) {
				headerName, headerValue, valid := parseHeaderAssignment(part)
				if !valid {
					return x.usageErr("headers entries must be Name:Value or Name=Value")
				}
				accumulatedHeaders[headerName] = headerValue
			}
		default:
			if value == "" {
				target.Del(field)
			} else {
				target.Set(field, value)
			}
		}
	}
	if shouldUpdateHeaders {
		if len(accumulatedHeaders) == 0 {
			target.Del("headers")
		} else {
			target.Set("headers", accumulatedHeaders)
		}
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), "updated", bold(providerID))
	return exitOK
}

func splitTrimmedCSV(raw string) []string {
	var parts []string
	for item := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return parts
}

func splitHeaderAssignments(raw string) []string {
	var entries []string
	current := ""
	for segment := range strings.SplitSeq(raw, ",") {
		trimmed := strings.TrimSpace(segment)
		if current == "" {
			current = trimmed
			continue
		}
		if _, _, startsNewHeader := parseHeaderAssignment(trimmed); startsNewHeader {
			entries = append(entries, current)
			current = trimmed
		} else {
			current += ", " + trimmed
		}
	}
	if current != "" {
		entries = append(entries, current)
	}
	return entries
}

func parseHeaderAssignment(part string) (string, string, bool) {
	colonIndex := strings.IndexByte(part, ':')
	equalsIndex := strings.IndexByte(part, '=')
	delimiterIndex := -1
	switch {
	case colonIndex >= 0 && (equalsIndex < 0 || colonIndex < equalsIndex):
		delimiterIndex = colonIndex
	case equalsIndex >= 0:
		delimiterIndex = equalsIndex
	}
	if delimiterIndex <= 0 {
		return "", "", false
	}
	name := strings.TrimSpace(part[:delimiterIndex])
	if name == "" || strings.ContainsAny(name, " \t") {
		return "", "", false
	}
	return name, strings.TrimSpace(part[delimiterIndex+1:]), true
}

func (x *cli) renameProvider(ctx context.Context, args []string) int {
	if len(args) != 2 {
		return x.usageErr("usage: loom provider rename <old-id> <new-id>")
	}
	oldID, newID := args[0], args[1]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	if err := edit.RenameProvider(oldID, newID); err != nil {
		return x.fail(err)
	}
	if err := edit.SaveWithRename(x.loom, oldID, newID); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), "renamed", oldID, muted("→"), bold(newID))
	return exitOK
}

func (x *cli) moveProvider(ctx context.Context, args []string) int {
	if len(args) != 2 {
		return x.usageErr("usage: loom provider move <id> <pos|top|bottom>")
	}
	providerID, target := args[0], args[1]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	if err := edit.MoveProvider(providerID, target); err != nil {
		return x.fail(err)
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), "moved", bold(providerID), "to", target)
	return exitOK
}

func (x *cli) runProviderKeyCommand(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return x.usageErr("%s", providerUsage)
	}
	switch args[0] {
	case "note":
		return x.setProviderKeyNote(ctx, args[1:])
	case "rm":
		return x.removeProviderKeySlot(ctx, args[1:])
	default:
		return x.setProviderKeys(ctx, args)
	}
}

func (x *cli) setProviderKeyNote(ctx context.Context, args []string) int {
	if len(args) != 3 {
		return x.usageErr("usage: loom provider key note <id> <slot|ENV> <note>")
	}
	providerID, selector, note := args[0], args[1], args[2]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	index := edit.Find(providerID)
	if index < 0 {
		return x.fail(fmt.Errorf("no provider %q", providerID))
	}
	keyVars := client.KeyVars(edit.Providers[index])
	if len(keyVars) == 0 {
		return x.fail(fmt.Errorf("%s has no key_env", providerID))
	}
	slotIndex, err := resolveKeySlot(keyVars, selector)
	if err != nil {
		return x.fail(err)
	}
	keyVars[slotIndex].Note = note
	client.SetKeyVars(&edit.Providers[index], keyVars)
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	if note == "" {
		x.println(ok("✓"), "cleared note on", keyVars[slotIndex].Env)
	} else {
		x.println(ok("✓"), keyVars[slotIndex].Env, muted("note:"), note)
	}
	return exitOK
}

func (x *cli) removeProviderKeySlot(ctx context.Context, args []string) int {
	if len(args) != 2 {
		return x.usageErr("usage: loom provider key rm <id> <slot|ENV>")
	}
	providerID, selector := args[0], args[1]
	loadedConfig, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	index := edit.Find(providerID)
	if index < 0 {
		return x.fail(fmt.Errorf("no provider %q", providerID))
	}
	keyVars := client.KeyVars(edit.Providers[index])
	if len(keyVars) == 0 {
		return x.fail(fmt.Errorf("%s has no key_env", providerID))
	}
	slotIndex, err := resolveKeySlot(keyVars, selector)
	if err != nil {
		return x.fail(err)
	}
	removedEnv := keyVars[slotIndex].Env
	isUsedElsewhere := false
	for i, other := range edit.Providers {
		if i != index && slices.Contains(client.KeyEnvs(other), removedEnv) {
			isUsedElsewhere = true
			break
		}
	}
	isFromProcess := loadedConfig.Keys[removedEnv].Source == config.KeyProcess
	keyVars = slices.Delete(keyVars, slotIndex, slotIndex+1)
	client.SetKeyVars(&edit.Providers[index], keyVars)
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	if isUsedElsewhere || isFromProcess {
		x.println(ok("✓"), "removed", removedEnv, "from", providerID)
		return exitOK
	}
	if _, err := x.loom.SetKey(removedEnv, ""); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), "removed", removedEnv, "from", providerID, "and .env")
	return exitOK
}

// setProviderKeys sets a provider's keys in the order they are tried. More keys than key variables add variables
// named after the first (DEEPSEEK_API_KEY_2, _3, …); "" removes a key from .env and leaves its variable.
func (x *cli) setProviderKeys(ctx context.Context, args []string) int {
	if len(args) < 2 {
		return x.usageErr(`usage: loom provider key <id> <key> [<key>…]   (in the order they are tried; - reads stdin; "" removes one)`)
	}
	providerID, rawKeys := args[0], args[1:]
	keys, err := x.readKeyInputs(rawKeys)
	if err != nil {
		return x.usageErr("%s", err)
	}
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	index := edit.Find(providerID)
	if index < 0 {
		return x.fail(fmt.Errorf("no provider %q", providerID))
	}
	keyVars := client.KeyVars(edit.Providers[index])
	if len(keyVars) == 0 {
		return x.fail(fmt.Errorf("%s has no key_env; it needs no key", providerID))
	}
	hasAddedSlots := len(keys) > len(keyVars)
	if hasAddedSlots {
		keyVars = appendKeySlots(keyVars, len(keys))
	}
	for i, key := range keys {
		keyInfo, err := x.loom.SetKey(keyVars[i].Env, key)
		if err != nil {
			return x.fail(err)
		}
		if key == "" {
			x.println(ok("✓"), keyVars[i].Env, "removed from .env")
		} else {
			x.println(ok("✓"), "key saved to .env as", keyVars[i].Env, muted(keyInfo.Hint))
		}
	}
	if hasAddedSlots {
		client.SetKeyVars(&edit.Providers[index], keyVars)
		if err := edit.Save(x.loom); err != nil {
			return x.fail(err)
		}
	}
	return exitOK
}

func appendKeySlots(keyVars []provider.KeyVar, needed int) []provider.KeyVar {
	usedEnvs := map[string]bool{}
	for _, keyVar := range keyVars {
		usedEnvs[keyVar.Env] = true
	}
	baseEnv := keyVars[0].Env
	for suffix := 2; len(keyVars) < needed; suffix++ {
		candidate := fmt.Sprintf("%s_%d", baseEnv, suffix)
		if usedEnvs[candidate] {
			continue
		}
		usedEnvs[candidate] = true
		keyVars = append(keyVars, provider.KeyVar{Env: candidate})
	}
	return keyVars
}

func (x *cli) readKeyInputs(rawKeys []string) ([]string, error) {
	stdinCount := 0
	for _, rawKey := range rawKeys {
		if rawKey == "-" {
			stdinCount++
		}
	}
	if stdinCount == 0 {
		return rawKeys, nil
	}
	if stdinCount == 1 {
		key, err := x.readKeyInput("-")
		if err != nil {
			return nil, err
		}
		keys := slices.Clone(rawKeys)
		for i, rawKey := range keys {
			if rawKey == "-" {
				keys[i] = key
			}
		}
		return keys, nil
	}
	rawStdin, err := x.readAllStdin()
	if err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.SplitSeq(rawStdin, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) < stdinCount {
		return nil, fmt.Errorf("expected %d keys on stdin, got %d", stdinCount, len(lines))
	}
	keys := make([]string, len(rawKeys))
	lineIndex := 0
	for i, rawKey := range rawKeys {
		if rawKey == "-" {
			keys[i] = lines[lineIndex]
			lineIndex++
		} else {
			keys[i] = rawKey
		}
	}
	return keys, nil
}

func (x *cli) editProviderModels(ctx context.Context, args []string) int {
	if len(args) == 0 || (len(args) > 1 && (len(args) < 3 || (args[1] != "add" && args[1] != "rm"))) {
		return x.usageErr("usage: loom provider models <id> [add|rm <model>…]")
	}
	providerID := args[0]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	index := edit.Find(providerID)
	if index < 0 {
		return x.fail(fmt.Errorf("no provider %q", providerID))
	}
	configured := client.Models(edit.Providers[index])
	if len(args) == 1 {
		offered, fetchErr := x.loom.FetchModels(map[string]string{"provider": providerID})
		x.printConfiguredAndOfferedModels(providerID, configured, offered, fetchErr)
		return exitOK
	}

	action, modelNames := args[1], args[2:]
	if action == "add" {
		offered, fetchErr := x.loom.FetchModels(map[string]string{"provider": providerID})
		if fetchErr != nil && slices.Contains(modelNames, client.AllModels) {
			return x.fail(fetchErr)
		}
		for _, added := range client.Resolve(modelNames, offered) {
			if !slices.ContainsFunc(configured, func(model client.Model) bool { return model.ID == added.ID }) {
				configured = append(configured, added)
			}
		}
	} else {
		for _, removedName := range modelNames {
			position := slices.IndexFunc(configured, func(model client.Model) bool { return model.ID == removedName })
			if position < 0 {
				return x.fail(fmt.Errorf("%s has no model %q", providerID, removedName))
			}
			configured = slices.Delete(configured, position, position+1)
		}
	}
	client.SetModels(&edit.Providers[index], configured)
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), providerID, "now has", client.Plural(len(configured), "model"))
	return exitOK
}

func (x *cli) printConfiguredAndOfferedModels(providerID string, configured, offered []client.Model, err error) {
	x.println(bold(providerID), muted(client.Plural(len(configured), "model")))
	x.print(client.ModelRows(configured, "  "))
	if err != nil {
		x.println()
		x.println(muted(providerID + " cannot list what else it offers: " + client.FirstLine(err.Error(), listErrorRunes)))
		return
	}
	var notConfigured []client.Model
	for _, offeredModel := range offered {
		if !slices.ContainsFunc(configured, func(model client.Model) bool { return model.Name() == offeredModel.Name() }) {
			notConfigured = append(notConfigured, offeredModel)
		}
	}
	if len(notConfigured) > 0 {
		x.println()
		x.println(muted(fmt.Sprintf("%s also offers %d · loom provider models %s add <model>…", providerID, len(notConfigured), providerID)))
		x.print(client.ModelRows(notConfigured, "  "))
	}
}

func (x *cli) removeProvider(ctx context.Context, args []string) int {
	var removeReferences bool
	var providerID string
	for _, arg := range args {
		switch arg {
		case "--force", "-f":
			removeReferences = true
		default:
			if providerID != "" || strings.HasPrefix(arg, "-") {
				return x.usageErr("usage: loom provider rm <id> [--force]")
			}
			providerID = arg
		}
	}
	if providerID == "" {
		return x.usageErr("usage: loom provider rm <id> [--force]")
	}
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	if removeReferences {
		err = edit.RemoveProviderAndReferences(providerID)
	} else {
		err = edit.RemoveProvider(providerID)
	}
	if err != nil {
		return x.fail(err)
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	x.println(ok("✓"), "removed", providerID, muted("(its key stays in .env)"))
	return exitOK
}

func (x *cli) manageAPIKey(_ context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText("usage: loom api-key [new | set <key> | off] [--json]")
	}
	var newKey string
	switch {
	case len(args) == 0:
		return x.showAPIKey()
	case len(args) == 1 && args[0] == "new":
		newKey = client.NewAPIKey()
	case len(args) == 2 && args[0] == "set" && args[1] != "":
		var err error
		newKey, err = x.readKeyInput(args[1])
		if err != nil {
			return x.usageErr("%s", err)
		}
	case len(args) == 1 && args[0] == "off":
	default:
		return x.usageErr("usage: loom api-key [new | set <key> | off]")
	}
	if err := x.loom.SetAPIKey(newKey); err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]string{"key": newKey})
	}
	if newKey == "" {
		x.println(ok("✓"), "API key removed: callers may send any key")
	} else {
		x.println(ok("✓"), "API key set:", newKey)
	}
	return exitOK
}

func (x *cli) showAPIKey() int {
	currentKey, err := x.loom.APIKey()
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]string{"key": currentKey})
	}
	if currentKey == "" {
		x.println(muted("none: callers may send any key · loom api-key new"))
	} else {
		x.println(currentKey)
	}
	return exitOK
}

const recordingUsage = `usage:
  loom recording [--json]
  loom recording on [days]
  loom recording off
  loom recording days <n>`

func (x *cli) manageRecording(_ context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(recordingUsage)
	}
	var nextOn *bool
	var nextDays int
	switch {
	case len(args) == 0:
	case args[0] == "on" && len(args) <= 2:
		on := true
		nextOn = &on
		if len(args) == 2 {
			days, err := strconv.Atoi(args[1])
			if err != nil || days < 1 {
				return x.usageErr("days must be a positive integer")
			}
			nextDays = days
		}
	case args[0] == "off" && len(args) == 1:
		off := false
		nextOn = &off
	case args[0] == "days" && len(args) == 2:
		days, err := strconv.Atoi(args[1])
		if err != nil || days < 1 {
			return x.usageErr("days must be a positive integer")
		}
		nextDays = days
	default:
		return x.usageErr("%s", recordingUsage)
	}
	current, err := x.loom.Recording()
	if err != nil {
		return x.fail(err)
	}
	if len(args) == 0 {
		if x.asJSON {
			return x.printJSONValue(current)
		}
		if current.On {
			x.println(ok("on"), muted(fmt.Sprintf("· keeping bodies for %d day(s)", current.Days)))
		} else {
			x.println(muted("off"), muted(fmt.Sprintf("· retention %d day(s) when enabled", current.Days)))
		}
		return exitOK
	}
	if nextOn != nil {
		current.On = *nextOn
	}
	if nextDays > 0 {
		current.Days = nextDays
	}
	updated, err := x.loom.SetRecording(current)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(updated)
	}
	if updated.On {
		x.println(ok("✓"), "recording bodies", ok("on"), muted(fmt.Sprintf("(%d days)", updated.Days)))
	} else {
		x.println(ok("✓"), "recording bodies", muted("off"))
	}
	return exitOK
}

type testOptions struct {
	useCached bool
}

func (x *cli) testProvider(ctx context.Context, args []string) int {
	const testUsage = "usage: loom test [<id> | --all] [--cached] [--json]"
	if hasHelpFlag(args) {
		return x.helpText(testUsage)
	}
	var shouldTestAll bool
	var options testOptions
	var targetID string
	for _, arg := range args {
		switch arg {
		case "--all":
			shouldTestAll = true
		case "--cached":
			options.useCached = true
		default:
			if strings.HasPrefix(arg, "-") || targetID != "" {
				return x.usageErr("%s", testUsage)
			}
			targetID = arg
		}
	}
	if shouldTestAll && targetID != "" {
		return x.usageErr("%s", testUsage)
	}
	if shouldTestAll || targetID == "" {
		return x.testAllProviders(ctx, options)
	}
	result, rawResponse, err := x.runSingleTest(ctx, targetID, options)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		if code := x.printJSON(rawResponse); code != exitOK {
			return code
		}
		return testResultExitCode(result)
	}
	return x.renderTestResult("", result)
}

func (x *cli) runSingleTest(ctx context.Context, id string, options testOptions) (client.TestResult, []byte, error) {
	if options.useCached {
		return x.loom.TestProviderCachedContext(ctx, id)
	}
	return x.loom.TestProviderContext(ctx, id)
}

func (x *cli) testAllProviders(ctx context.Context, options testOptions) int {
	providers, err := x.loom.ProvidersContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	if len(providers) == 0 {
		if x.asJSON {
			return x.printJSONValue(map[string]any{})
		}
		x.println(muted("no providers yet"))
		return exitOK
	}
	type providerOutcome struct {
		id     string
		result client.TestResult
		raw    []byte
		err    error
	}
	outcomes := make([]providerOutcome, len(providers))
	var wg sync.WaitGroup
	for i, provider := range providers {
		wg.Go(func() {
			result, raw, err := x.runSingleTest(ctx, provider.ID, options)
			outcomes[i] = providerOutcome{id: provider.ID, result: result, raw: raw, err: err}
		})
	}
	wg.Wait()
	exitCode := exitOK
	for _, outcome := range outcomes {
		if outcome.err != nil || testResultExitCode(outcome.result) != exitOK {
			exitCode = exitFailure
		}
	}
	if x.asJSON {
		var ordered jsonobj.Object
		for _, outcome := range outcomes {
			if outcome.err != nil {
				ordered.Set(outcome.id, map[string]string{"error": outcome.err.Error()})
			} else {
				ordered.Set(outcome.id, json.RawMessage(outcome.raw))
			}
		}
		return x.printJSONValueWithCode(ordered, exitCode)
	}
	for _, outcome := range outcomes {
		if outcome.err != nil {
			x.println(client.Bad.Render("✗"), bold(outcome.id), outcome.err.Error())
			continue
		}
		x.renderTestResult(outcome.id, outcome.result)
	}
	return exitCode
}

func testResultExitCode(result client.TestResult) int {
	for _, probe := range result.Results {
		if probe.Status != http.StatusOK {
			return exitFailure
		}
	}
	if cliStatus := result.CLI; cliStatus != nil {
		if cliStatus.Error != "" || !cliStatus.LoggedIn {
			return exitFailure
		}
	}
	return exitOK
}

func (x *cli) renderTestResult(providerPrefix string, result client.TestResult) int {
	if result.Note != "" {
		if providerPrefix != "" {
			x.println(bold(providerPrefix), muted(result.Note))
		} else {
			x.println(muted(result.Note))
		}
	}
	for _, probe := range result.Results {
		mark := ok("✓")
		if probe.Status != http.StatusOK {
			mark = client.Bad.Render("✗")
		}
		tookSeconds := float64(probe.TookMS) / millisecondsPerSecond
		x.printf("%s %-9s %-28s %3d  %5.1fs  %s\n", mark, probe.Protocol, probe.Model, probe.Status, tookSeconds, probe.Detail)
	}
	if cliStatus := result.CLI; cliStatus != nil {
		// Named only when the CLI that answered is not the Dreamina CLI the provider names.
		answeredThrough := ""
		if cliStatus.Tool == dreamina.JimengCommand {
			answeredThrough = " (through " + cliStatus.Tool + ")"
		}
		line := ok("✓") + fmt.Sprintf(" logged in · %s credits", strconv.FormatFloat(cliStatus.Credits, 'f', -1, 64)) + answeredThrough
		switch {
		case cliStatus.Error != "":
			line = client.Bad.Render("✗") + " " + cliStatus.Error
		case !cliStatus.LoggedIn:
			line = client.Bad.Render("✗") + " not logged in; run `" + cliStatus.Login + "` in a terminal"
		}
		if providerPrefix != "" {
			x.println(bold(providerPrefix), line)
		} else {
			x.println(line)
		}
		if cliStatus.Latest != "" {
			x.printf("↑ Dreamina CLI %s is out (this machine has %s); update with: %s\n", cliStatus.Latest, cliStatus.Version, cliStatus.Update)
		}
	}
	return testResultExitCode(result)
}

func (x *cli) startEdit(ctx context.Context) (client.Config, *client.Edit, error) {
	loadedConfig, err := x.loom.ConfigContext(ctx)
	if err != nil {
		return loadedConfig, nil, err
	}
	edit, err := loadedConfig.Edit()
	return loadedConfig, edit, err
}

func (x *cli) readKeyInput(value string) (string, error) {
	if value != "-" {
		return value, nil
	}
	raw, err := x.readAllStdin()
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", fmt.Errorf("key from stdin is empty")
	}
	return key, nil
}

func resolveKeySlot(keyVars []provider.KeyVar, selector string) (int, error) {
	for i, keyVar := range keyVars {
		if keyVar.Env == selector {
			return i, nil
		}
	}
	if slot, err := strconv.Atoi(selector); err == nil && slot >= 1 && slot <= len(keyVars) {
		return slot - 1, nil
	}
	return -1, fmt.Errorf("no key %q (use 1..%d or an env variable name)", selector, len(keyVars))
}
