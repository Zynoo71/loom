package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/Zynoo71/loom/internal/client"
	"github.com/Zynoo71/loom/internal/config"
)

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

type cli struct {
	loom            *client.Client
	env             config.Env
	stdin           io.Reader
	stdout          io.Writer
	stderr          io.Writer
	asJSON          bool
	isColorDisabled bool
}

type globalOptions struct {
	asJSON          bool
	addr            string
	isColorDisabled bool
}

var ansiEscapePattern = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

func stripANSI(text string) string {
	return ansiEscapePattern.ReplaceAllString(text, "")
}

func fprintlnStyled(stdout io.Writer, isColorDisabled bool, a ...any) {
	if isColorDisabled {
		fmt.Fprint(stdout, stripANSI(fmt.Sprintln(a...)))
		return
	}
	lipgloss.Fprintln(stdout, a...)
}

var clientCommands = map[string]func(*cli, context.Context, []string) int{
	"status":    (*cli).showStatus,
	"health":    (*cli).showHealth,
	"limits":    (*cli).runLimitsCommand,
	"agents":    (*cli).runAgentsCommand,
	"providers": (*cli).listProviders,
	"provider":  (*cli).runProviderCommand,
	"aliases":   (*cli).listAliases,
	"alias":     (*cli).runAliasCommand,
	"prices":    (*cli).listPrices,
	"price":     (*cli).runPriceCommand,
	"models":    (*cli).listModels,
	"usage":     (*cli).showUsage,
	"calls":     (*cli).showCalls,
	"recording": (*cli).manageRecording,
	"presets":   (*cli).listPresets,
	"api-key":   (*cli).manageAPIKey,
	"test":      (*cli).testProvider,
	"connect":   (*cli).runConnect,
	"env":       (*cli).runEnv,
	"run":       (*cli).runWithEnv,
	"ask":       (*cli).runAsk,
	"watch":     (*cli).runWatch,
}

func takesSubcommandValue(command, flag string) bool {
	if flag == "-f" {
		return command == "connect"
	}
	switch flag {
	case "--agent", "--before", "--client", "--format", "--interval", "--model", "--provider", "--system", "-i", "-n", "-p", "-s":
		return true
	}
	return false
}

func extractGlobalFlags(args []string) (globalOptions, []string, error) {
	var options globalOptions
	var remaining []string
	var command string
	askPositionals := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			remaining = append(remaining, args[i:]...)
			break
		}
		if command != "" && takesSubcommandValue(command, arg) && i+1 < len(args) {
			remaining = append(remaining, arg, args[i+1])
			i++
			continue
		}
		switch {
		case arg == "--json":
			options.asJSON = true
		case arg == "--no-color":
			options.isColorDisabled = true
		case arg == "--addr":
			if i+1 >= len(args) || args[i+1] == "" {
				return options, nil, errors.New("--addr requires an address (host:port)")
			}
			i++
			options.addr = args[i]
		case strings.HasPrefix(arg, "--addr="):
			options.addr = strings.TrimPrefix(arg, "--addr=")
			if options.addr == "" {
				return options, nil, errors.New("--addr requires an address (host:port)")
			}
		default:
			if command == "" {
				if !strings.HasPrefix(arg, "-") {
					command = arg
				}
				remaining = append(remaining, arg)
				continue
			}
			if command == "ask" && !strings.HasPrefix(arg, "-") {
				askPositionals++
				if askPositionals >= 2 {
					remaining = append(remaining, args[i:]...)
					return options, remaining, nil
				}
			}
			remaining = append(remaining, arg)
		}
	}
	return options, remaining, nil
}

func hasHelpFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func loadCLIEnv(addrOverride string) (config.Env, error) {
	if addrOverride != "" {
		if _, _, err := net.SplitHostPort(addrOverride); err != nil {
			return config.Env{}, fmt.Errorf("--addr=%q should be host:port, e.g. %s", addrOverride, config.DefaultListenAddr)
		}
	}
	getenv := os.Getenv
	if addrOverride != "" {
		getenv = func(name string) string {
			if name == "LOOM_ADDR" {
				return addrOverride
			}
			return os.Getenv(name)
		}
	}
	return config.LoadEnv(getenv)
}

func newCLI(env config.Env, options globalOptions, stdin io.Reader, stdout, stderr io.Writer) *cli {
	if stdin == nil {
		stdin = os.Stdin
	}
	isColorDisabled := options.isColorDisabled || os.Getenv("NO_COLOR") != ""
	return &cli{
		loom:            client.New(env.ListenAddr),
		env:             env,
		stdin:           stdin,
		stdout:          stdout,
		stderr:          stderr,
		asJSON:          options.asJSON,
		isColorDisabled: isColorDisabled,
	}
}

func (x *cli) print(a ...any) {
	if x.isColorDisabled {
		fmt.Fprint(x.stdout, stripANSI(fmt.Sprint(a...)))
		return
	}
	lipgloss.Fprint(x.stdout, a...)
}

func (x *cli) println(a ...any) {
	fprintlnStyled(x.stdout, x.isColorDisabled, a...)
}

func (x *cli) printf(format string, a ...any) {
	if x.isColorDisabled {
		fmt.Fprint(x.stdout, stripANSI(fmt.Sprintf(format, a...)))
		return
	}
	lipgloss.Fprintf(x.stdout, format, a...)
}

func (x *cli) helpText(usage string) int {
	fmt.Fprintln(x.stdout, usage)
	return exitOK
}

func (x *cli) fail(err error) int {
	var refused *client.Error
	if errors.As(err, &refused) && len(refused.Problems) > 0 {
		fmt.Fprintln(x.stderr, "loom: the configuration was not saved:")
		for _, problem := range refused.Problems {
			fmt.Fprintln(x.stderr, "  -", problem)
		}
		return exitFailure
	}
	fmt.Fprintln(x.stderr, "loom:", err)
	return exitFailure
}

func (x *cli) usageErr(format string, a ...any) int {
	fmt.Fprintf(x.stderr, "loom: "+format+"\n", a...)
	return exitUsage
}

// printAnswers serves --json: one path's answer is printed as it is, several as an object keyed by path.
func (x *cli) printAnswers(ctx context.Context, paths ...string) int {
	answerByPath := map[string]json.RawMessage{}
	var lastAnswer []byte
	for _, path := range paths {
		answer, err := x.loom.DoContext(ctx, http.MethodGet, path, nil)
		if err != nil {
			return x.fail(err)
		}
		answerByPath[path], lastAnswer = answer, answer
	}
	if len(paths) > 1 {
		allAnswers, err := json.Marshal(answerByPath)
		if err != nil {
			return x.fail(err)
		}
		return x.printJSON(allAnswers)
	}
	return x.printJSON(lastAnswer)
}

func (x *cli) printJSONValue(value any) int {
	return x.printJSONValueWithCode(value, exitOK)
}

func (x *cli) printJSONValueWithCode(value any, code int) int {
	encoded, err := json.Marshal(value)
	if err != nil {
		return x.fail(err)
	}
	if printCode := x.printJSON(encoded); printCode != exitOK {
		return printCode
	}
	return code
}

func (x *cli) printJSON(compact []byte) int {
	var indented bytes.Buffer
	if err := json.Indent(&indented, compact, "", "  "); err != nil {
		return x.fail(err)
	}
	fmt.Fprintln(x.stdout, indented.String())
	return exitOK
}

func (x *cli) readNonTerminalStdin() (string, error) {
	if x.stdin == nil {
		return "", nil
	}
	if file, isFile := x.stdin.(*os.File); isFile {
		fileInfo, err := file.Stat()
		if err == nil && (fileInfo.Mode()&os.ModeCharDevice) != 0 {
			return "", nil
		}
	}
	return x.readAllStdin()
}

func (x *cli) readAllStdin() (string, error) {
	if x.stdin == nil {
		return "", nil
	}
	raw, err := io.ReadAll(x.stdin)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (x *cli) loadAliases(ctx context.Context) ([]client.Alias, error) {
	loadedConfig, err := x.loom.ConfigContext(ctx)
	if err != nil {
		return nil, err
	}
	edit, err := loadedConfig.Edit()
	if err != nil {
		return nil, err
	}
	return edit.Aliases()
}

func (x *cli) resolveModelInfo(ctx context.Context, spec string) (client.Info, client.InfoModel, error) {
	info, err := x.loom.InfoContext(ctx)
	if err != nil {
		return info, client.InfoModel{}, err
	}
	if len(info.Models) == 0 {
		return info, client.InfoModel{}, errors.New("no models configured; add a provider with `loom provider add`")
	}
	if spec == "" {
		for _, model := range info.Models {
			if model.Kind == "text" {
				return info, model, nil
			}
		}
		return info, info.Models[0], nil
	}
	for _, model := range info.Models {
		if model.ID == spec {
			return info, model, nil
		}
	}
	if aliases, err := x.loadAliases(ctx); err == nil {
		for _, alias := range aliases {
			if alias.Name == spec && len(alias.Models) > 0 {
				for _, model := range info.Models {
					if model.ID == alias.Models[0] {
						return info, client.InfoModel{ID: spec, Kind: model.Kind, APIs: model.APIs}, nil
					}
				}
			}
		}
	}
	var suffixMatches []client.InfoModel
	for _, model := range info.Models {
		if _, modelName, hasSlash := strings.Cut(model.ID, "/"); hasSlash && modelName == spec {
			suffixMatches = append(suffixMatches, model)
		}
	}
	if len(suffixMatches) == 1 {
		return info, suffixMatches[0], nil
	}
	if len(suffixMatches) > 1 {
		var ids []string
		for _, match := range suffixMatches {
			ids = append(ids, match.ID)
		}
		return info, client.InfoModel{}, fmt.Errorf("%q is ambiguous; choose one of: %s", spec, strings.Join(ids, ", "))
	}
	return info, client.InfoModel{}, fmt.Errorf("unknown model %q; see `loom models`", spec)
}
