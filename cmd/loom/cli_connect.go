package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/client"
)

const signalExitBase = 128

const connectUsage = `usage:
  loom connect [model] [--format <name>] [--all] [--json]`

const envUsage = `usage:
  loom env [model] [--openai | --anthropic | --typesafe] [--fish] [--json]`

const runUsage = `usage:
  loom run <model> [--openai | --anthropic | --typesafe] -- <command> [args…]`

const askUsage = `usage:
  loom ask <model> [--system <text>] [--no-stream] [--reasoning] [--stats] [--json] [--] [prompt…]`

func (x *cli) runConnect(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(connectUsage)
	}
	var options client.ConnectOptions
	var modelSpec string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--all":
			options.ShowAll = true
		case arg == "--format" || arg == "-f":
			if i+1 >= len(args) || args[i+1] == "" {
				return x.usageErr("%s", connectUsage)
			}
			i++
			options.Format = args[i]
		case strings.HasPrefix(arg, "--format="):
			value := strings.TrimPrefix(arg, "--format=")
			if value == "" {
				return x.usageErr("%s", connectUsage)
			}
			options.Format = value
		case strings.HasPrefix(arg, "-") || modelSpec != "":
			return x.usageErr("%s", connectUsage)
		default:
			modelSpec = arg
		}
	}
	if options.ShowAll && options.Format != "" {
		return x.usageErr("choose either --all or --format")
	}
	info, model, err := x.resolveModelInfo(ctx, modelSpec)
	if err != nil {
		return x.fail(err)
	}
	apiKey, err := x.loom.APIKey()
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		snippets, err := client.SelectSnippets(model, info, apiKey, client.ConnectOptions{Format: options.Format, ShowAll: options.Format == ""})
		if err != nil {
			return x.fail(err)
		}
		endpoints := make([]client.InfoAPI, 0)
		for _, api := range info.APIs {
			if slices.Contains(model.APIs, api.Path) {
				endpoints = append(endpoints, api)
			}
		}
		return x.printJSONValue(map[string]any{
			"base_url":  info.BaseURL,
			"mcp_url":   info.MCPURLFor(model),
			"api_key":   apiKey,
			"model":     model,
			"endpoints": endpoints,
			"snippets":  snippets,
		})
	}
	view, err := client.ConnectView(info, apiKey, model, options)
	if err != nil {
		return x.fail(err)
	}
	x.print(view)
	return exitOK
}

func (x *cli) runEnv(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(envUsage)
	}
	var mode, modelSpec string
	var isFishShell bool
	for _, arg := range args {
		switch arg {
		case "--openai", "--anthropic", "--typesafe":
			picked := strings.TrimPrefix(arg, "--")
			if mode != "" && mode != picked {
				return x.usageErr("choose at most one of --openai, --anthropic, --typesafe")
			}
			mode = picked
		case "--fish":
			isFishShell = true
		default:
			if strings.HasPrefix(arg, "-") || modelSpec != "" {
				return x.usageErr("%s", envUsage)
			}
			modelSpec = arg
		}
	}
	info, model, err := x.resolveModelInfo(ctx, modelSpec)
	if err != nil {
		return x.fail(err)
	}
	apiKey, err := x.loom.APIKey()
	if err != nil {
		return x.fail(err)
	}
	vars, err := client.EnvVarsFor(info, apiKey, model, client.EnvOptions{Mode: mode})
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(vars)
	}
	if isFishShell {
		fmt.Fprintln(x.stdout, client.FormatFishEnvExports(vars))
	} else {
		fmt.Fprintln(x.stdout, client.FormatPOSIXEnvExports(vars))
	}
	return exitOK
}

func (x *cli) runWithEnv(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(runUsage)
	}
	separatorIndex := slices.Index(args, "--")
	if separatorIndex < 0 || separatorIndex+1 >= len(args) {
		return x.usageErr("%s", runUsage)
	}
	before, after := args[:separatorIndex], args[separatorIndex+1:]
	var mode, modelSpec string
	for _, arg := range before {
		switch arg {
		case "--openai", "--anthropic", "--typesafe":
			picked := strings.TrimPrefix(arg, "--")
			if mode != "" && mode != picked {
				return x.usageErr("choose at most one of --openai, --anthropic, --typesafe")
			}
			mode = picked
		default:
			if strings.HasPrefix(arg, "-") || modelSpec != "" {
				return x.usageErr("%s", runUsage)
			}
			modelSpec = arg
		}
	}
	if modelSpec == "" {
		return x.usageErr("%s", runUsage)
	}
	info, model, err := x.resolveModelInfo(ctx, modelSpec)
	if err != nil {
		return x.fail(err)
	}
	apiKey, err := x.loom.APIKey()
	if err != nil {
		return x.fail(err)
	}
	commandName, commandArgs := after[0], after[1:]
	isForClaude := filepath.Base(commandName) == known.ClaudeCode.Command
	var unsetVars []string
	if isForClaude && mode == "" {
		if !slices.Contains(model.APIs, "/v1/messages") {
			return x.fail(fmt.Errorf("%s does not speak anthropic (required by %s)", model.ID, known.ClaudeCode.Title))
		}
		mode = "anthropic"
	}
	if isForClaude {
		unsetVars = []string{"ANTHROPIC_API_KEY"}
	}
	vars, err := client.EnvVarsFor(info, apiKey, model, client.EnvOptions{Mode: mode, ForClaude: isForClaude})
	if err != nil {
		return x.fail(err)
	}
	process := exec.CommandContext(ctx, commandName, commandArgs...)
	process.Stdin = x.stdin
	process.Stdout = x.stdout
	process.Stderr = x.stderr
	process.Env = mergeEnv(os.Environ(), vars, unsetVars)
	signal.Ignore(os.Interrupt)
	runErr := process.Run()
	signal.Reset(os.Interrupt)
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			if waitStatus, ok := exitErr.Sys().(syscall.WaitStatus); ok && waitStatus.Signaled() {
				return signalExitBase + int(waitStatus.Signal())
			}
			return exitErr.ExitCode()
		}
		return x.fail(runErr)
	}
	return exitOK
}

func mergeEnv(base []string, overrides map[string]string, unsetNames []string) []string {
	merged := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		name, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, overridden := overrides[name]; overridden || slices.Contains(unsetNames, name) {
				continue
			}
		}
		merged = append(merged, entry)
	}
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		merged = append(merged, name+"="+overrides[name])
	}
	return merged
}

type chatUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

type askOptions struct {
	isStreaming   bool
	showReasoning bool
	showStats     bool
}

func (x *cli) runAsk(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(askUsage)
	}
	var systemPrompt string
	options := askOptions{isStreaming: !x.asJSON}
	var positional []string
	isParsingFlags := true
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if isParsingFlags && arg == "--" {
			isParsingFlags = false
			continue
		}
		if isParsingFlags {
			switch {
			case arg == "--no-stream":
				options.isStreaming = false
				continue
			case arg == "--reasoning":
				options.showReasoning = true
				continue
			case arg == "--stats":
				options.showStats = true
				continue
			case arg == "--system" || arg == "-s":
				if i+1 >= len(args) {
					return x.usageErr("%s", askUsage)
				}
				i++
				systemPrompt = args[i]
				continue
			case strings.HasPrefix(arg, "--system="):
				systemPrompt = strings.TrimPrefix(arg, "--system=")
				continue
			case strings.HasPrefix(arg, "-"):
				return x.usageErr("%s", askUsage)
			}
		}
		positional = append(positional, arg)
		if len(positional) >= 2 {
			isParsingFlags = false
		}
	}
	if len(positional) == 0 {
		return x.usageErr("%s", askUsage)
	}
	modelSpec := positional[0]
	promptArg := strings.Join(positional[1:], " ")
	stdinText, err := x.readNonTerminalStdin()
	if err != nil {
		return x.fail(err)
	}
	trimmedStdin := strings.TrimSpace(stdinText)
	prompt := cmp.Or(promptArg, trimmedStdin)
	if promptArg != "" && trimmedStdin != "" {
		prompt = promptArg + "\n\n" + trimmedStdin
	}
	if prompt == "" {
		return x.usageErr("provide a prompt as arguments or on stdin")
	}

	apiKey, err := x.loom.APIKey()
	if err != nil {
		return x.fail(err)
	}
	var messages []map[string]string
	if systemPrompt != "" {
		messages = append(messages, map[string]string{"role": "system", "content": systemPrompt})
	}
	messages = append(messages, map[string]string{"role": "user", "content": prompt})
	payload := map[string]any{
		"model":    modelSpec,
		"messages": messages,
		"stream":   options.isStreaming,
	}
	if options.showStats && options.isStreaming {
		payload["stream_options"] = map[string]bool{"include_usage": true}
	}

	startedAt := time.Now()
	response, err := x.loom.OpenChatStream(ctx, apiKey, "loom-cli/"+version, payload)
	if err != nil {
		return x.fail(err)
	}
	defer response.Body.Close()

	isEventStream := strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream")
	if !options.isStreaming || !isEventStream {
		return x.writeNonStreamAnswer(response, startedAt, options)
	}
	return x.streamAnswer(response, startedAt, options)
}

func (x *cli) writeNonStreamAnswer(response *http.Response, startedAt time.Time, options askOptions) int {
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSON(raw)
	}
	var parsed struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
		Usage chatUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return x.fail(err)
	}
	if errText := payloadErrorMessage(parsed.Error); errText != "" {
		return x.fail(errors.New(errText))
	}
	if len(parsed.Choices) > 0 {
		if options.showReasoning && parsed.Choices[0].Message.ReasoningContent != "" {
			x.println(muted(parsed.Choices[0].Message.ReasoningContent))
		}
		text := parsed.Choices[0].Message.Content
		fmt.Fprint(x.stdout, text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			fmt.Fprintln(x.stdout)
		}
	}
	if options.showStats {
		x.writeAskStats(time.Since(startedAt), 0, parsed.Usage)
	}
	return exitOK
}

func (x *cli) streamAnswer(response *http.Response, startedAt time.Time, options askOptions) int {
	reader := bufio.NewReader(response.Body)
	var firstByteAt time.Time
	var lastByte byte
	var wroteAny bool
	var wroteReasoning, wroteContent bool
	var usage chatUsage

	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if data, isData := bytes.CutPrefix(trimmed, []byte("data:")); isData {
				data = bytes.TrimSpace(data)
				if bytes.Equal(data, []byte("[DONE]")) {
					break
				}
				if firstByteAt.IsZero() {
					firstByteAt = time.Now()
				}
				var chunk struct {
					Error   json.RawMessage `json:"error"`
					Choices []struct {
						Delta struct {
							Content          string `json:"content"`
							ReasoningContent string `json:"reasoning_content"`
						} `json:"delta"`
					} `json:"choices"`
					Usage *chatUsage `json:"usage"`
				}
				if json.Unmarshal(data, &chunk) == nil {
					if errText := payloadErrorMessage(chunk.Error); errText != "" {
						if wroteAny && lastByte != '\n' {
							fmt.Fprintln(x.stdout)
						}
						return x.fail(errors.New(errText))
					}
					if chunk.Usage != nil {
						usage = *chunk.Usage
					}
					if len(chunk.Choices) > 0 {
						delta := chunk.Choices[0].Delta
						if options.showReasoning && delta.ReasoningContent != "" {
							x.print(muted(delta.ReasoningContent))
							lastByte = delta.ReasoningContent[len(delta.ReasoningContent)-1]
							wroteAny, wroteReasoning = true, true
						}
						if delta.Content != "" {
							if wroteReasoning && !wroteContent && lastByte != '\n' {
								fmt.Fprintln(x.stdout)
							}
							fmt.Fprint(x.stdout, delta.Content)
							lastByte = delta.Content[len(delta.Content)-1]
							wroteAny, wroteContent = true, true
						}
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if wroteAny && lastByte != '\n' {
				fmt.Fprintln(x.stdout)
			}
			return x.fail(err)
		}
	}
	if wroteAny && lastByte != '\n' {
		fmt.Fprintln(x.stdout)
	}
	if options.showStats {
		var ttfb time.Duration
		if !firstByteAt.IsZero() {
			ttfb = firstByteAt.Sub(startedAt)
		}
		x.writeAskStats(time.Since(startedAt), ttfb, usage)
	}
	return exitOK
}

func payloadErrorMessage(rawError json.RawMessage) string {
	trimmed := bytes.TrimSpace(rawError)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var object struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(trimmed, &object) == nil && object.Message != "" {
		return object.Message
	}
	var text string
	if json.Unmarshal(trimmed, &text) == nil && text != "" {
		return text
	}
	return string(trimmed)
}

func (x *cli) writeAskStats(took, ttfb time.Duration, usage chatUsage) {
	parts := []string{"took " + client.MS(took.Milliseconds())}
	if ttfb > 0 {
		parts = append(parts, "ttfb "+client.MS(ttfb.Milliseconds()))
	}
	if usage.PromptTokens+usage.CompletionTokens > 0 {
		parts = append(parts, fmt.Sprintf("in %s · out %s", client.Tokens(usage.PromptTokens), client.Tokens(usage.CompletionTokens)))
	}
	if usage.PromptTokensDetails.CachedTokens > 0 {
		parts = append(parts, "cached "+client.Tokens(usage.PromptTokensDetails.CachedTokens))
	}
	if usage.CompletionTokensDetails.ReasoningTokens > 0 {
		parts = append(parts, "reasoning "+client.Tokens(usage.CompletionTokensDetails.ReasoningTokens))
	}
	fmt.Fprintln(x.stderr, strings.Join(parts, " · "))
}
