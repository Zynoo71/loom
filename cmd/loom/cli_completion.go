package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/agent"
	"github.com/Zynoo71/loom/internal/client"
)

const completionUsage = "usage: loom completion <zsh|bash|fish>"

const completionTimeout = 800 * time.Millisecond

func runCompletionCommand(args []string, stdout, stderr io.Writer) int {
	if hasHelpFlag(args) {
		fmt.Fprintln(stdout, completionUsage)
		return exitOK
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, completionUsage)
		return exitUsage
	}
	switch args[0] {
	case "zsh":
		fmt.Fprint(stdout, zshCompletionScript)
		return exitOK
	case "bash":
		fmt.Fprint(stdout, bashCompletionScript)
		return exitOK
	case "fish":
		fmt.Fprint(stdout, fishCompletionScript)
		return exitOK
	default:
		fmt.Fprintf(stderr, "loom: unsupported shell %q; choose zsh, bash or fish\n", args[0])
		return exitUsage
	}
}

var topLevelSubcommands = []string{
	"agents", "alias", "aliases", "api-key", "ask", "autostart", "calls",
	"completion", "config", "connect", "doctor", "env", "health", "help",
	"limits", "models", "open", "presets", "price", "prices", "provider",
	"providers", "recording", "run", "serve", "status", "test", "usage",
	"version", "watch",
}

func runCompleteCommand(ctx context.Context, args []string, stdout, _ io.Writer) int {
	prefix := ""
	var words []string
	if len(args) > 0 {
		words = args[:len(args)-1]
		prefix = args[len(args)-1]
	}
	addrOverride, cleanWords, expectingAddrValue := extractCompletionWords(words)
	if expectingAddrValue {
		return exitOK
	}
	env, err := loadCLIEnv(addrOverride)
	if err != nil {
		return exitOK
	}
	shortCtx, cancel := context.WithTimeout(ctx, completionTimeout)
	defer cancel()
	loom := client.New(env.ListenAddr)
	candidates := completionCandidates(shortCtx, loom, cleanWords, prefix)
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, prefix) {
			fmt.Fprintln(stdout, candidate)
		}
	}
	return exitOK
}

func extractCompletionWords(words []string) (addrOverride string, cleanWords []string, expectingAddrValue bool) {
	for i := 0; i < len(words); i++ {
		word := words[i]
		if word == "--json" || word == "--no-color" {
			continue
		}
		if word == "--addr" {
			if i+1 >= len(words) {
				return addrOverride, cleanWords, true
			}
			i++
			addrOverride = words[i]
			continue
		}
		if strings.HasPrefix(word, "--addr=") {
			addrOverride = strings.TrimPrefix(word, "--addr=")
			continue
		}
		cleanWords = append(cleanWords, word)
	}
	return addrOverride, cleanWords, false
}

func completionCandidates(ctx context.Context, loom *client.Client, words []string, prefix string) []string {
	if len(words) == 0 {
		if strings.HasPrefix(prefix, "-") {
			return []string{"--addr", "--help", "--json", "--no-color"}
		}
		return topLevelSubcommands
	}
	command, rest := words[0], words[1:]
	previousWord := ""
	if len(rest) > 0 {
		previousWord = rest[len(rest)-1]
	}
	switch command {
	case "usage":
		switch previousWord {
		case "--provider", "-p":
			return fetchProviderIDs(ctx, loom)
		case "--agent":
			return fetchAgentNames(ctx, loom)
		}
		return []string{"today", "7d", "30d", "--hours", "--cache", "--direct", "--loom", "--provider", "--agent"}
	case "models":
		if previousWord == "--provider" || previousWord == "-p" {
			return fetchProviderIDs(ctx, loom)
		}
		if len(rest) == 0 {
			return []string{"text", "image", "video", "decision", "--provider"}
		}
		return []string{"--provider"}
	case "calls":
		switch previousWord {
		case "--provider", "-p":
			return fetchProviderIDs(ctx, loom)
		case "--model":
			return append(fetchModelIDs(ctx, loom), fetchAliasNames(ctx, loom)...)
		}
		return []string{"-n", "-f", "--follow", "--before", "--provider", "--model", "--client", "--errors", "--req", "--resp"}
	case "watch":
		return []string{"--interval", "--no-clear"}
	case "autostart":
		if len(rest) == 0 {
			return []string{"on", "off"}
		}
	case "api-key":
		if len(rest) == 0 {
			return []string{"new", "set", "off"}
		}
	case "recording":
		if len(rest) == 0 {
			return []string{"on", "off", "days"}
		}
	case "completion":
		if len(rest) == 0 {
			return []string{"zsh", "bash", "fish"}
		}
	case "limits":
		if len(rest) == 0 {
			return []string{"push", "--wait", "--fresh"}
		}
		if rest[0] == "push" && len(rest) == 1 {
			return []string{"claude-code"}
		}
	case "config":
		if len(rest) == 0 {
			return []string{"path", "show", "warnings", "validate", "edit"}
		}
	case "test":
		if len(rest) == 0 {
			return append(fetchProviderIDs(ctx, loom), "--all", "--cached")
		}
		return []string{"--cached"}
	case "provider":
		return providerCompletions(ctx, loom, rest)
	case "agents":
		return agentCompletions(ctx, loom, rest)
	case "alias":
		if len(rest) == 0 {
			return append([]string{"set", "rm"}, fetchAliasNames(ctx, loom)...)
		}
		if rest[0] == "rm" && len(rest) == 1 {
			return fetchAliasNames(ctx, loom)
		}
		if rest[0] == "set" && len(rest) >= 2 {
			return fetchModelIDs(ctx, loom)
		}
	case "price":
		if len(rest) == 0 {
			return append([]string{"set", "rm"}, fetchModelIDs(ctx, loom)...)
		}
		if (rest[0] == "set" || rest[0] == "rm") && len(rest) == 1 {
			return fetchModelIDs(ctx, loom)
		}
		if rest[0] == "set" && len(rest) >= 2 {
			return []string{"in=", "out=", "cache_read=", "cache_write=", "currency=", "unit=mtok"}
		}
	case "connect":
		if previousWord == "--format" || previousWord == "-f" {
			return []string{"curl", "python", "node", "responses", "decisions", "anthropic", "env", "claude", "codex", "json"}
		}
		if len(rest) == 0 && !strings.HasPrefix(prefix, "-") {
			return append(fetchModelIDs(ctx, loom), fetchAliasNames(ctx, loom)...)
		}
		return []string{"--format", "--all"}
	case "env":
		if len(rest) == 0 && !strings.HasPrefix(prefix, "-") {
			return append(fetchModelIDs(ctx, loom), fetchAliasNames(ctx, loom)...)
		}
		return []string{"--openai", "--anthropic", "--typesafe", "--fish"}
	case "run":
		if len(rest) == 0 && !strings.HasPrefix(prefix, "-") {
			return append(fetchModelIDs(ctx, loom), fetchAliasNames(ctx, loom)...)
		}
		if !slices.Contains(rest, "--") {
			return []string{"--openai", "--anthropic", "--typesafe", "--"}
		}
	case "ask":
		if len(rest) == 0 && !strings.HasPrefix(prefix, "-") {
			return append(fetchModelIDs(ctx, loom), fetchAliasNames(ctx, loom)...)
		}
		if !slices.Contains(rest, "--") {
			return []string{"--system", "--no-stream", "--reasoning", "--stats"}
		}
	}
	return nil
}

func providerCompletions(ctx context.Context, loom *client.Client, rest []string) []string {
	if len(rest) == 0 {
		subcommands := []string{"add", "set", "rename", "move", "key", "models", "rm", "test"}
		return append(subcommands, fetchProviderIDs(ctx, loom)...)
	}
	switch rest[0] {
	case "add":
		if len(rest) == 1 {
			return fetchPresetNames(ctx, loom)
		}
	case "set":
		if len(rest) == 1 {
			return fetchProviderIDs(ctx, loom)
		}
		fields := make([]string, 0, len(setFields))
		for _, field := range setFields {
			fields = append(fields, field+"=")
		}
		return fields
	case "rename":
		if len(rest) == 1 {
			return fetchProviderIDs(ctx, loom)
		}
	case "move":
		if len(rest) == 1 {
			return fetchProviderIDs(ctx, loom)
		}
		if len(rest) == 2 {
			return []string{"top", "bottom"}
		}
	case "rm":
		if len(rest) == 1 {
			return fetchProviderIDs(ctx, loom)
		}
		if len(rest) == 2 {
			return []string{"--force"}
		}
	case "test":
		if len(rest) == 1 {
			return append(fetchProviderIDs(ctx, loom), "--all", "--cached")
		}
		return []string{"--cached"}
	case "models":
		if len(rest) == 1 {
			return fetchProviderIDs(ctx, loom)
		}
		if len(rest) == 2 {
			return []string{"add", "rm"}
		}
		if rest[1] == "rm" {
			return fetchProviderModelIDs(ctx, loom, rest[0])
		}
	case "key":
		if len(rest) == 1 {
			return append([]string{"note", "rm"}, fetchProviderIDs(ctx, loom)...)
		}
		if (rest[1] == "note" || rest[1] == "rm") && len(rest) == 2 {
			return fetchProviderIDs(ctx, loom)
		}
		if (rest[1] == "note" || rest[1] == "rm") && len(rest) == 3 {
			return fetchProviderKeyEnvs(ctx, loom, rest[2])
		}
	}
	return nil
}

func agentCompletions(ctx context.Context, loom *client.Client, rest []string) []string {
	if len(rest) == 0 {
		return []string{"use", "restore", "list", "hide", "show"}
	}
	switch rest[0] {
	case "use":
		if len(rest) == 1 {
			return fetchAgentNames(ctx, loom)
		}
		if len(rest) == 2 {
			return fetchAgentModels(ctx, loom, rest[1])
		}
	case "restore", "list":
		if len(rest) == 1 {
			return fetchAgentNames(ctx, loom)
		}
		if rest[0] == "list" && len(rest) == 2 {
			return []string{"on", "off"}
		}
	case "hide", "show":
		return fetchAgentNames(ctx, loom)
	}
	return nil
}

func fetchProviderIDs(ctx context.Context, loom *client.Client) []string {
	raw, err := loom.DoContext(ctx, http.MethodGet, "/healthz", nil)
	if err != nil {
		return nil
	}
	var reply struct {
		Providers []client.Provider `json:"providers"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return nil
	}
	ids := make([]string, 0, len(reply.Providers))
	for _, provider := range reply.Providers {
		ids = append(ids, provider.ID)
	}
	return ids
}

func fetchModelIDs(ctx context.Context, loom *client.Client) []string {
	raw, err := loom.DoContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return nil
	}
	var info client.Info
	if json.Unmarshal(raw, &info) != nil {
		return nil
	}
	ids := make([]string, 0, len(info.Models))
	for _, model := range info.Models {
		ids = append(ids, model.ID)
	}
	return ids
}

func fetchPresetNames(ctx context.Context, loom *client.Client) []string {
	raw, err := loom.DoContext(ctx, http.MethodGet, "/config", nil)
	if err != nil {
		return nil
	}
	var loadedConfig client.Config
	if json.Unmarshal(raw, &loadedConfig) != nil {
		return nil
	}
	names := make([]string, 0, len(loadedConfig.Presets))
	for name := range loadedConfig.Presets {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func fetchAliasNames(ctx context.Context, loom *client.Client) []string {
	raw, err := loom.DoContext(ctx, http.MethodGet, "/config", nil)
	if err != nil {
		return nil
	}
	var loadedConfig client.Config
	if json.Unmarshal(raw, &loadedConfig) != nil {
		return nil
	}
	edit, err := loadedConfig.Edit()
	if err != nil {
		return nil
	}
	aliases, err := edit.Aliases()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		names = append(names, alias.Name)
	}
	return names
}

func fetchProviderModelIDs(ctx context.Context, loom *client.Client, providerID string) []string {
	loadedConfig, err := loom.ConfigContext(ctx)
	if err != nil {
		return nil
	}
	edit, err := loadedConfig.Edit()
	if err != nil {
		return nil
	}
	index := edit.Find(providerID)
	if index < 0 {
		return nil
	}
	var ids []string
	for _, model := range client.Models(edit.Providers[index]) {
		ids = append(ids, model.ID)
	}
	return ids
}

func fetchProviderKeyEnvs(ctx context.Context, loom *client.Client, providerID string) []string {
	loadedConfig, err := loom.ConfigContext(ctx)
	if err != nil {
		return nil
	}
	edit, err := loadedConfig.Edit()
	if err != nil {
		return nil
	}
	index := edit.Find(providerID)
	if index < 0 {
		return nil
	}
	return client.KeyEnvs(edit.Providers[index])
}

func fetchAgentNames(ctx context.Context, loom *client.Client) []string {
	raw, err := loom.DoContext(ctx, http.MethodGet, "/config/agents", nil)
	if err != nil {
		return nil
	}
	var reply struct {
		Agents []client.InstalledAgent `json:"agents"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return nil
	}
	names := make([]string, 0, len(reply.Agents))
	for _, agentInfo := range reply.Agents {
		names = append(names, agentInfo.Name)
	}
	return names
}

func fetchAgentModels(ctx context.Context, loom *client.Client, agentName string) []string {
	agentsRaw, err := loom.DoContext(ctx, http.MethodGet, "/agents", nil)
	if err != nil {
		return nil
	}
	var agentReply struct {
		Agents []agent.Status `json:"agents"`
	}
	if json.Unmarshal(agentsRaw, &agentReply) != nil {
		return nil
	}
	var protocol string
	for _, status := range agentReply.Agents {
		if status.Name == agentName {
			protocol = string(status.Protocol)
			break
		}
	}
	if protocol == "" {
		return nil
	}
	infoRaw, err := loom.DoContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return nil
	}
	var info client.Info
	if json.Unmarshal(infoRaw, &info) != nil {
		return nil
	}
	requiredPath := ""
	for _, api := range info.APIs {
		if api.Protocol == protocol && api.Method == http.MethodPost {
			requiredPath = api.Path
			break
		}
	}
	usableSet := map[string]bool{}
	var models []string
	for _, model := range info.Models {
		if model.Kind == "text" && (requiredPath == "" || slices.Contains(model.APIs, requiredPath)) {
			models = append(models, model.ID)
			usableSet[model.ID] = true
		}
	}
	if cfgRaw, cfgErr := loom.DoContext(ctx, http.MethodGet, "/config", nil); cfgErr == nil {
		var loadedConfig client.Config
		if json.Unmarshal(cfgRaw, &loadedConfig) == nil {
			if edit, err := loadedConfig.Edit(); err == nil {
				if aliases, err := edit.Aliases(); err == nil {
					for _, alias := range aliases {
						if len(alias.Models) > 0 && usableSet[alias.Models[0]] {
							models = append(models, alias.Name)
						}
					}
				}
			}
		}
	}
	return models
}

const zshCompletionScript = `#compdef loom

_loom() {
  local -a prior=()
  if (( CURRENT > 2 )); then
    prior=("${words[@]:1:$CURRENT-2}")
  fi
  local out
  out="$(loom __complete "${prior[@]}" "${words[$CURRENT]}")"
  if [[ -n "$out" ]]; then
    local -a completions=("${(@f)out}")
    compadd -a completions
  fi
}

if [[ "$funcstack[1]" == "_loom" ]]; then
  _loom "$@"
elif (( $+functions[compdef] )); then
  compdef _loom loom
fi
`

const bashCompletionScript = `_loom_completions() {
  local -a words=()
  local word=""
  local prev_sep=0
  local i token
  for ((i = 1; i <= COMP_CWORD; i++)); do
    token="${COMP_WORDS[i]}"
    if [[ "$token" == ":" || "$token" == "=" ]]; then
      word+="$token"
      prev_sep=1
    elif (( prev_sep )); then
      word+="$token"
      prev_sep=0
    else
      if (( i > 1 )); then
        words+=("$word")
      fi
      word="$token"
    fi
  done
  words+=("$word")
  COMPREPLY=()
  local line colon_prefix=""
  if [[ "$word" == *:* && "$COMP_WORDBREAKS" == *:* ]]; then
    colon_prefix="${word%:*}:"
  fi
  while IFS= read -r line; do
    COMPREPLY+=("${line#"$colon_prefix"}")
  done < <(loom __complete "${words[@]}")
}

complete -F _loom_completions loom
`

const fishCompletionScript = `complete -c loom -f -a '(set -l tokens (commandline -opc); set -e tokens[1]; set -l cur (commandline -ct); loom __complete $tokens "$cur")'
`
