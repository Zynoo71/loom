package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/client"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	_ "github.com/Zynoo71/loom/internal/vendors"
)

const configUsage = `usage:
  loom config path [--json]
  loom config show [--json]
  loom config warnings [--json]
  loom config validate [path] [--json]
  loom config edit`

const (
	doctorUsage                 = "usage: loom doctor [--json]"
	watchUsage                  = "usage: loom watch [--interval <seconds>] [--no-clear]"
	dotenvGroupOtherMask        = 0o077
	largeDatabaseWarnBytes      = 200 << 20
	defaultWatchIntervalSeconds = 5
	minWatchIntervalSeconds     = 1
	maxWatchIntervalSeconds     = 60
	watchCallsListed            = 10
	minWatchRefreshGap          = 500 * time.Millisecond
)

func (x *cli) runConfigCommand(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(configUsage)
	}
	if len(args) == 0 {
		return x.usageErr("%s", configUsage)
	}
	switch args[0] {
	case "path":
		return x.showConfigPaths(ctx, args[1:])
	case "show":
		return x.showConfigJSON(ctx, args[1:])
	case "warnings":
		return x.showConfigWarnings(ctx, args[1:])
	case "validate":
		return x.validateConfig(ctx, args[1:])
	case "edit":
		return x.editConfigFile(ctx, args[1:])
	default:
		return x.usageErr("%s", configUsage)
	}
}

func (x *cli) showConfigPaths(ctx context.Context, args []string) int {
	if len(args) > 0 {
		return x.usageErr("usage: loom config path [--json]")
	}
	providersPath := x.env.ProvidersPath
	if loadedConfig, err := x.loom.ConfigContext(ctx); err == nil && loadedConfig.Path != "" {
		providersPath = loadedConfig.Path
	}
	dotenvPath := filepath.Join(filepath.Dir(providersPath), ".env")
	dbPath := x.env.DBPath
	if x.asJSON {
		return x.printJSONValue(map[string]string{
			"providers": providersPath,
			"dotenv":    dotenvPath,
			"db":        dbPath,
		})
	}
	x.print(client.Table([][]string{
		{muted("providers.json"), providersPath},
		{muted(".env"), dotenvPath},
		{muted("loom.db"), dbPath},
	}, ""))
	return exitOK
}

func (x *cli) showConfigJSON(ctx context.Context, args []string) int {
	if len(args) > 0 {
		return x.usageErr("usage: loom config show [--json]")
	}
	loadedConfig, err := x.loom.ConfigContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	if len(loadedConfig.Config) == 0 || string(loadedConfig.Config) == "null" {
		return x.fail(fmt.Errorf("%s is not valid JSON", loadedConfig.Path))
	}
	return x.printJSON(loadedConfig.Config)
}

func (x *cli) showConfigWarnings(ctx context.Context, args []string) int {
	if len(args) > 0 {
		return x.usageErr("usage: loom config warnings [--json]")
	}
	loadedConfig, err := x.loom.ConfigContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"warnings": loadedConfig.Warnings})
	}
	if len(loadedConfig.Warnings) == 0 {
		x.println(ok("✓"), "no warnings")
		return exitOK
	}
	for _, warning := range loadedConfig.Warnings {
		x.println(client.Warn.Render("!"), warning)
	}
	return exitOK
}

func (x *cli) validateConfig(ctx context.Context, args []string) int {
	if len(args) > 1 || (len(args) == 1 && strings.HasPrefix(args[0], "-")) {
		return x.usageErr("usage: loom config validate [path] [--json]")
	}
	path := x.env.ProvidersPath
	if len(args) == 1 {
		path = args[0]
	} else if loadedConfig, err := x.loom.ConfigContext(ctx); err == nil && loadedConfig.Path != "" {
		path = loadedConfig.Path
	}
	catalog, err := validateProvidersFile(path)
	if err != nil {
		problems := strings.Split(err.Error(), "\n")
		if x.asJSON {
			return x.printJSONValueWithCode(map[string]any{"valid": false, "path": path, "problems": problems}, exitFailure)
		}
		fmt.Fprintf(x.stderr, "loom: %s is invalid:\n", path)
		for _, problem := range problems {
			fmt.Fprintln(x.stderr, "  -", problem)
		}
		return exitFailure
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{
			"valid":     true,
			"path":      path,
			"providers": len(catalog.Providers),
			"models":    len(catalog.Entries()),
			"warnings":  catalog.Warnings,
		})
	}
	x.println(ok("✓"), path, "is valid", muted(fmt.Sprintf("· %s, %s", client.Plural(len(catalog.Providers), "provider"), client.Plural(len(catalog.Entries()), "model"))))
	for _, warning := range catalog.Warnings {
		x.println(" ", client.Warn.Render("!"), warning)
	}
	return exitOK
}

func validateProvidersFile(path string) (*provider.Catalog, error) {
	providersJSON, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dotenvPath := filepath.Join(filepath.Dir(path), ".env")
	dotenv := map[string]string{}
	if dotenvContent, err := os.ReadFile(dotenvPath); err == nil {
		if dotenv, err = config.ParseDotenv(dotenvContent); err != nil {
			return nil, fmt.Errorf("%s: %w", dotenvPath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	lookupKey := func(name string) (string, bool) {
		if value, isSet := os.LookupEnv(name); isSet && value != "" {
			return value, true
		}
		value, isSet := dotenv[name]
		return value, isSet
	}
	return provider.Parse(providersJSON, lookupKey)
}

func (x *cli) editConfigFile(ctx context.Context, args []string) int {
	if len(args) > 0 {
		return x.usageErr("usage: loom config edit")
	}
	loadedConfig, err := x.loom.ConfigContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	initial := bytes.TrimSpace(loadedConfig.Config)
	var formatted bytes.Buffer
	if len(initial) == 0 || bytes.Equal(initial, []byte("null")) {
		diskBytes, readErr := os.ReadFile(loadedConfig.Path)
		switch {
		case errors.Is(readErr, fs.ErrNotExist):
			formatted.WriteString("{\n  \"providers\": []\n}\n")
		case readErr != nil:
			return x.fail(readErr)
		default:
			formatted.Write(diskBytes)
			if len(diskBytes) > 0 && diskBytes[len(diskBytes)-1] != '\n' {
				formatted.WriteByte('\n')
			}
		}
	} else {
		if err := json.Indent(&formatted, initial, "", "  "); err != nil {
			return x.fail(err)
		}
		formatted.WriteByte('\n')
	}

	tempFile, err := os.CreateTemp("", "loom-config-*.json")
	if err != nil {
		return x.fail(err)
	}
	tempPath := tempFile.Name()
	keepDraft := false
	defer func() {
		if !keepDraft {
			_ = os.Remove(tempPath)
		}
	}()
	if _, err := tempFile.Write(formatted.Bytes()); err != nil {
		_ = tempFile.Close()
		return x.fail(err)
	}
	if err := tempFile.Close(); err != nil {
		return x.fail(err)
	}

	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	process := exec.CommandContext(ctx, "/bin/sh", "-c", editor+` "$1"`, "loom-editor", tempPath)
	process.Stdin = x.stdin
	process.Stdout = x.stdout
	process.Stderr = x.stderr
	if err := process.Run(); err != nil {
		return x.fail(err)
	}

	edited, err := os.ReadFile(tempPath)
	if err != nil {
		return x.fail(err)
	}
	if bytes.Equal(bytes.TrimSpace(edited), bytes.TrimSpace(formatted.Bytes())) {
		x.println(muted("no changes"))
		return exitOK
	}
	if !json.Valid(edited) {
		keepDraft = true
		return x.fail(fmt.Errorf("edited file is not valid JSON (draft kept at %s)", tempPath))
	}
	if err := x.loom.SaveConfig(loadedConfig.Version, json.RawMessage(edited)); err != nil {
		keepDraft = true
		fmt.Fprintf(x.stderr, "loom: draft kept at %s\n", tempPath)
		return x.fail(err)
	}
	x.println(ok("✓"), "configuration saved")
	return exitOK
}

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func (x *cli) runDoctor(ctx context.Context, hasAddrOverride bool, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(doctorUsage)
	}
	if len(args) > 0 {
		return x.usageErr("%s", doctorUsage)
	}
	checks := x.collectDoctorChecks(ctx, hasAddrOverride)
	hasFailure := false
	for _, check := range checks {
		if check.Status == "fail" {
			hasFailure = true
			break
		}
	}
	if x.asJSON {
		code := exitOK
		if hasFailure {
			code = exitFailure
		}
		return x.printJSONValueWithCode(map[string]any{"checks": checks}, code)
	}
	var rows [][]string
	for _, check := range checks {
		mark := ok("✓")
		switch check.Status {
		case "warn":
			mark = client.Warn.Render("!")
		case "fail":
			mark = client.Bad.Render("✗")
		}
		rows = append(rows, []string{mark, bold(check.Name), check.Detail})
	}
	x.print(client.Table(rows, ""))
	if hasFailure {
		return exitFailure
	}
	return exitOK
}

func (x *cli) collectDoctorChecks(ctx context.Context, hasAddrOverride bool) []doctorCheck {
	var checks []doctorCheck
	gatewayCheck, isGatewayRunning := x.checkGateway(ctx, hasAddrOverride)
	checks = append(checks, gatewayCheck)

	providersPath := x.env.ProvidersPath
	var loadedConfig *client.Config
	if isGatewayRunning {
		if cfg, err := x.loom.ConfigContext(ctx); err == nil {
			loadedConfig = &cfg
			if cfg.Path != "" {
				if !hasAddrOverride && x.env.ProvidersPath != "" && cfg.Path != x.env.ProvidersPath {
					checks = append(checks, doctorCheck{
						Name:   "env",
						Status: "warn",
						Detail: fmt.Sprintf("LOOM_PROVIDERS is %s but gateway reads %s", x.env.ProvidersPath, cfg.Path),
					})
				}
				providersPath = cfg.Path
			}
		}
	}

	checks = append(checks, checkProvidersConfigFile(providersPath, isGatewayRunning))
	checks = append(checks, checkDotenvFile(filepath.Join(filepath.Dir(providersPath), ".env")))
	if isGatewayRunning {
		if providerCheck, ok := x.checkGatewayProviders(ctx); ok {
			checks = append(checks, providerCheck)
		}
		if pricingCheck, ok := x.checkPricing(ctx); ok {
			checks = append(checks, pricingCheck)
		}
		if loadedConfig != nil && len(loadedConfig.Warnings) > 0 {
			checks = append(checks, doctorCheck{Name: "warnings", Status: "warn", Detail: strings.Join(loadedConfig.Warnings, "; ")})
		}
	}
	checks = append(checks, x.checkDatabase(ctx, isGatewayRunning))
	checks = append(checks, x.checkAgents(ctx, isGatewayRunning))
	return checks
}

func (x *cli) checkGateway(ctx context.Context, hasAddrOverride bool) (doctorCheck, bool) {
	info, err := x.loom.InfoContext(ctx)
	switch {
	case err != nil:
		return doctorCheck{Name: "gateway", Status: "warn", Detail: fmt.Sprintf("not reachable at %s (%v)", x.loom.BaseURL, err)}, false
	case !hasAddrOverride && x.env.IsExposed() && !info.Auth:
		return doctorCheck{Name: "gateway", Status: "fail", Detail: fmt.Sprintf("%s exposed without LOOM_API_KEY", info.BaseURL)}, true
	default:
		return doctorCheck{Name: "gateway", Status: "ok", Detail: fmt.Sprintf("%s running at %s (%d models)", info.Version, info.BaseURL, len(info.Models))}, true
	}
}

func checkProvidersConfigFile(providersPath string, isGatewayRunning bool) doctorCheck {
	if _, err := os.Stat(providersPath); errors.Is(err, fs.ErrNotExist) {
		return doctorCheck{Name: "config", Status: "warn", Detail: fmt.Sprintf("%s does not exist yet", providersPath)}
	} else if err != nil {
		return doctorCheck{Name: "config", Status: "fail", Detail: err.Error()}
	}
	catalog, err := validateProvidersFile(providersPath)
	if err != nil {
		return doctorCheck{Name: "config", Status: "fail", Detail: strings.ReplaceAll(err.Error(), "\n", "; ")}
	}
	if !isGatewayRunning && len(catalog.Warnings) > 0 {
		return doctorCheck{Name: "config", Status: "warn", Detail: fmt.Sprintf("%s valid with %d warning(s): %s", providersPath, len(catalog.Warnings), catalog.Warnings[0])}
	}
	return doctorCheck{Name: "config", Status: "ok", Detail: fmt.Sprintf("%s valid (%d providers)", providersPath, len(catalog.Providers))}
}

func checkDotenvFile(dotenvPath string) doctorCheck {
	stat, err := os.Stat(dotenvPath)
	if errors.Is(err, fs.ErrNotExist) {
		return doctorCheck{Name: "dotenv", Status: "ok", Detail: fmt.Sprintf("%s not created yet", dotenvPath)}
	}
	if err != nil {
		return doctorCheck{Name: "dotenv", Status: "warn", Detail: err.Error()}
	}
	content, err := os.ReadFile(dotenvPath)
	if err != nil {
		return doctorCheck{Name: "dotenv", Status: "warn", Detail: err.Error()}
	}
	if _, err := config.ParseDotenv(content); err != nil {
		return doctorCheck{Name: "dotenv", Status: "fail", Detail: fmt.Sprintf("%s: %v", dotenvPath, err)}
	}
	if stat.Mode().Perm()&dotenvGroupOtherMask != 0 {
		return doctorCheck{Name: "dotenv", Status: "warn", Detail: fmt.Sprintf("%s has permissions %#o (recommend 0600)", dotenvPath, stat.Mode().Perm())}
	}
	return doctorCheck{Name: "dotenv", Status: "ok", Detail: fmt.Sprintf("%s permissions %#o", dotenvPath, stat.Mode().Perm())}
}

func (x *cli) checkGatewayProviders(ctx context.Context) (doctorCheck, bool) {
	providers, err := x.loom.ProvidersContext(ctx)
	if err != nil {
		return doctorCheck{Name: "providers", Status: "warn", Detail: err.Error()}, true
	}
	var issues []string
	for _, provider := range providers {
		health := provider.Health()
		if health != "ok" && health != "idle" {
			issues = append(issues, fmt.Sprintf("%s (%s)", provider.ID, health))
		}
		for _, key := range provider.Keys {
			if key.IsCooling {
				issues = append(issues, fmt.Sprintf("%s key %s resting", provider.ID, key.Env))
			}
		}
	}
	if len(issues) > 0 {
		return doctorCheck{Name: "providers", Status: "warn", Detail: strings.Join(issues, ", ")}, true
	}
	return doctorCheck{Name: "providers", Status: "ok", Detail: fmt.Sprintf("%d provider(s) healthy", len(providers))}, true
}

func (x *cli) checkPricing(ctx context.Context) (doctorCheck, bool) {
	report, err := x.loom.UsageContext(ctx, "30d")
	if err != nil {
		return doctorCheck{}, false
	}
	return unpricedDirectCheck(report)
}

func unpricedDirectCheck(report store.Report) (doctorCheck, bool) {
	var unpriced []string
	totalUnpriced := 0
	for _, group := range report.Direct {
		for _, model := range group.Models {
			if model.Unpriced > 0 {
				totalUnpriced += model.Unpriced
				unpriced = append(unpriced, fmt.Sprintf("%s/%s (%d)", group.Agent, model.Name, model.Unpriced))
			}
		}
	}
	if totalUnpriced == 0 {
		return doctorCheck{}, false
	}
	return doctorCheck{
		Name:   "pricing",
		Status: "warn",
		Detail: fmt.Sprintf("%d unpriced direct calls in 30d: %s", totalUnpriced, strings.Join(unpriced, ", ")),
	}, true
}

func (x *cli) checkDatabase(ctx context.Context, isGatewayRunning bool) doctorCheck {
	detail := x.env.DBPath + " (not created yet)"
	status := "ok"
	var dbBytes int64
	if stat, err := os.Stat(x.env.DBPath); err == nil {
		dbBytes = stat.Size()
		detail = fmt.Sprintf("%s (%s)", x.env.DBPath, client.Bytes(dbBytes))
		if dbBytes > largeDatabaseWarnBytes {
			status = "warn"
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		status = "warn"
		detail = fmt.Sprintf("%s (%v)", x.env.DBPath, err)
	}
	if isGatewayRunning {
		if recording, err := x.loom.Recording(); err == nil {
			if recording.On {
				detail += fmt.Sprintf(" · recording bodies (%d days)", recording.Days)
			} else {
				detail += " · body recording off"
			}
		}
	}
	return doctorCheck{Name: "database", Status: status, Detail: detail}
}

func (x *cli) checkAgents(ctx context.Context, isGatewayRunning bool) doctorCheck {
	var installedNames []string
	for _, knownAgent := range known.Agents {
		if knownAgent.Installed() {
			installedNames = append(installedNames, knownAgent.Name)
		}
	}
	if len(installedNames) == 0 && !isGatewayRunning {
		return doctorCheck{Name: "agents", Status: "ok", Detail: "none detected"}
	}
	detail := strings.Join(installedNames, ", ")
	if len(installedNames) == 0 {
		detail = "none detected"
	}
	status := "ok"
	if isGatewayRunning {
		agentStatuses, err := x.loom.Agents()
		if err != nil {
			status = "warn"
			detail += fmt.Sprintf(" (error: %v)", err)
		} else {
			var throughLoom []string
			for _, agentStatus := range agentStatuses {
				if agentStatus.ThroughLoom {
					throughLoom = append(throughLoom, agentStatus.Name)
				}
			}
			if len(throughLoom) > 0 {
				detail += fmt.Sprintf(" · %d via Loom (%s)", len(throughLoom), strings.Join(throughLoom, ", "))
			}
		}
	}
	return doctorCheck{Name: "agents", Status: status, Detail: detail}
}

func (x *cli) runWatch(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(watchUsage)
	}
	if x.asJSON {
		return x.usageErr("watch does not support --json")
	}
	intervalSeconds := defaultWatchIntervalSeconds
	shouldClearScreen := true
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--no-clear":
			shouldClearScreen = false
		case arg == "--interval" || arg == "-i":
			if i+1 >= len(args) {
				return x.usageErr("%s", watchUsage)
			}
			i++
			parsed, err := strconv.Atoi(args[i])
			if err != nil || parsed < minWatchIntervalSeconds || parsed > maxWatchIntervalSeconds {
				return x.usageErr("--interval must be %d..%d seconds", minWatchIntervalSeconds, maxWatchIntervalSeconds)
			}
			intervalSeconds = parsed
		case strings.HasPrefix(arg, "--interval="):
			parsed, err := strconv.Atoi(strings.TrimPrefix(arg, "--interval="))
			if err != nil || parsed < minWatchIntervalSeconds || parsed > maxWatchIntervalSeconds {
				return x.usageErr("--interval must be %d..%d seconds", minWatchIntervalSeconds, maxWatchIntervalSeconds)
			}
			intervalSeconds = parsed
		default:
			return x.usageErr("%s", watchUsage)
		}
	}
	isTTY := false
	if file, isFile := x.stdout.(*os.File); isFile {
		if stat, err := file.Stat(); err == nil && (stat.Mode()&os.ModeCharDevice) != 0 {
			isTTY = true
		}
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	for {
		frameStart := time.Now()
		var frame strings.Builder
		info, err := x.loom.InfoContext(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return exitOK
			}
			return x.fail(err)
		}
		providers, err := x.loom.ProvidersContext(ctx)
		if err != nil && (errors.Is(err, context.Canceled) || ctx.Err() != nil) {
			return exitOK
		}
		todaysUsage, err := x.loom.UsageContext(ctx, defaultPeriod)
		if err != nil && (errors.Is(err, context.Canceled) || ctx.Err() != nil) {
			return exitOK
		}
		activity, activityErr := x.loom.ActivityContext(ctx, -1, 0)
		if activityErr != nil && (errors.Is(activityErr, context.Canceled) || ctx.Err() != nil) {
			return exitOK
		}
		callsPage, _, callsErr := x.loom.ListCalls(ctx, client.CallsQuery{Limit: watchCallsListed})
		if callsErr != nil && (errors.Is(callsErr, context.Canceled) || ctx.Err() != nil) {
			return exitOK
		}
		limitsReply, _, limitsErr := x.loom.Limits(ctx, client.LimitsCached)
		if limitsErr != nil && (errors.Is(limitsErr, context.Canceled) || ctx.Err() != nil) {
			return exitOK
		}

		frame.WriteString(fmt.Sprintf("%s %s · %s · updated %s\n",
			client.Brand.Render("Loom"), info.Version, info.BaseURL, time.Now().Format("15:04:05")))
		inflightText := ""
		if activityErr == nil && activity.Inflight > 0 {
			inflightText = " · " + client.Data.Render(fmt.Sprintf("%d in flight", activity.Inflight))
		}
		frame.WriteString("  " + client.TotalsLine(todaysUsage.TotalsWithDirect()) + inflightText + "\n")
		if len(providers) > 0 {
			frame.WriteString("\n" + client.HealthTable(providers, "  "))
		}
		if limitsErr == nil && (len(limitsReply.Limits) > 0 || len(limitsReply.Balances) > 0) {
			frame.WriteString("\n" + client.LimitsView(limitsReply, time.Now()))
		}
		if len(callsPage.Calls) > 0 {
			frame.WriteString("\n" + bold("Recent calls") + "\n")
			frame.WriteString(client.CallsTable(callsPage.Calls))
		}
		if isTTY && shouldClearScreen {
			fmt.Fprint(x.stdout, "\x1b[2J\x1b[H")
		}
		x.print(frame.String())

		if remainingGap := minWatchRefreshGap - time.Since(frameStart); remainingGap > 0 {
			gapTimer := time.NewTimer(remainingGap)
			select {
			case <-gapTimer.C:
			case <-ctx.Done():
				gapTimer.Stop()
				return exitOK
			}
		}
		if activityErr != nil {
			pollTimer := time.NewTimer(time.Duration(intervalSeconds) * time.Second)
			select {
			case <-pollTimer.C:
			case <-ctx.Done():
				pollTimer.Stop()
				return exitOK
			}
			continue
		}
		if _, err := x.loom.ActivityContext(ctx, activity.Seq, intervalSeconds); err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return exitOK
			}
			return x.fail(err)
		}
	}
}
