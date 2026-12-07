package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Zynoo71/loom/internal/client"
)

var (
	bold  = client.Bold.Render
	muted = client.Muted.Render
	ok    = client.OK.Render
)

func (x *cli) showStatus(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText("usage: loom status [--json]")
	}
	if len(args) > 0 {
		return x.usageErr("usage: loom status [--json]")
	}
	if x.asJSON {
		return x.printAnswers(ctx, "/", "/healthz", "/usage?period=today")
	}
	info, err := x.loom.InfoContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	providers, err := x.loom.ProvidersContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	todaysUsage, err := x.loom.UsageContext(ctx, defaultPeriod)
	if err != nil {
		return x.fail(err)
	}
	auth := muted("none: callers may send any key")
	if info.Auth {
		auth = "set · callers send it as Authorization: Bearer (loom api-key)"
	}
	rows := [][]string{
		{muted("base url"), info.BaseURL},
		{muted("api key"), auth},
		{muted("today"), client.TotalsLine(todaysUsage.TotalsWithDirect())},
		{muted("models"), modelCountsByKind(info)},
	}
	if activity, err := x.loom.ActivityContext(ctx, -1, 0); err == nil && activity.Inflight > 0 {
		rows = append(rows, []string{muted("active"), client.Data.Render(fmt.Sprintf("%d in flight", activity.Inflight))})
	}
	x.println(client.Brand.Render("Loom"), info.Version, muted("running"))
	x.print(client.Table(rows, "  "))
	if len(providers) > 0 {
		x.println()
		x.print(client.HealthTable(providers, "  "))
	}
	if loadedConfig, err := x.loom.ConfigContext(ctx); err == nil {
		warnings := slices.Clone(loadedConfig.Warnings)
		if len(loadedConfig.Config) == 0 || string(loadedConfig.Config) == "null" {
			warnings = append(warnings, fmt.Sprintf("%s is not valid JSON (using the previous valid configuration)", loadedConfig.Path))
		}
		if len(warnings) > 0 {
			x.println()
			x.println("  " + client.Warn.Render("warnings"))
			for _, warning := range warnings {
				x.println("    " + client.Warn.Render("!") + " " + warning)
			}
		}
	}
	return exitOK
}

func (x *cli) showHealth(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText("usage: loom health [--json]")
	}
	if len(args) > 0 {
		return x.usageErr("usage: loom health [--json]")
	}
	if x.asJSON {
		return x.printAnswers(ctx, "/healthz")
	}
	providers, err := x.loom.ProvidersContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	if len(providers) == 0 {
		x.println(muted("no providers yet · add one: loom presets, then loom provider add <preset> key=…"))
		return exitOK
	}
	x.print(client.HealthDetailTable(providers))
	return exitOK
}

func modelCountsByKind(info client.Info) string {
	countByKind := map[string]int{}
	for _, model := range info.Models {
		countByKind[model.Kind]++
	}
	var counts []string
	for _, kind := range client.Kinds {
		if countByKind[kind] > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", countByKind[kind], kind))
		}
	}
	if len(counts) == 0 {
		return muted("none")
	}
	return strings.Join(counts, " · ")
}

func (x *cli) listProviders(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText("usage: loom providers [--json]")
	}
	if len(args) > 0 {
		return x.usageErr("usage: loom providers [--json]")
	}
	if x.asJSON {
		return x.printAnswers(ctx, "/healthz")
	}
	providers, err := x.loom.ProvidersContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	if len(providers) == 0 {
		x.println(muted("no providers yet · add one: loom presets, then loom provider add <preset> key=…"))
		return exitOK
	}
	x.print(client.ProvidersTable(providers))
	return exitOK
}

func (x *cli) showProvider(ctx context.Context, id string) int {
	providers, err := x.loom.ProvidersContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	index := slices.IndexFunc(providers, func(provider client.Provider) bool { return provider.ID == id })
	if index < 0 {
		var configuredIDs []string
		for _, provider := range providers {
			configuredIDs = append(configuredIDs, provider.ID)
		}
		return x.fail(fmt.Errorf("no provider %q; configured: %s", id, strings.Join(configuredIDs, ", ")))
	}
	health := providers[index]
	loadedConfig, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	configIndex := edit.Find(id)
	if configIndex < 0 {
		return x.fail(fmt.Errorf("provider %q is active in memory but missing from %s", id, loadedConfig.Path))
	}
	providerConfig := edit.Providers[configIndex]
	if x.asJSON {
		return x.printJSONValue(map[string]any{"provider": providerConfig, "health": health})
	}
	x.print(client.ProviderDetail(health, providerConfig))
	return exitOK
}

const modelsUsage = "usage: loom models [text|image|video|decision] [--provider <id>] [--json]"

func (x *cli) listModels(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(modelsUsage)
	}
	var kindFilter, providerFilter string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--provider", "-p":
			if i+1 >= len(args) || args[i+1] == "" {
				return x.usageErr("%s", modelsUsage)
			}
			i++
			providerFilter = args[i]
		default:
			if value, isFlag := strings.CutPrefix(args[i], "--provider="); isFlag {
				if value == "" {
					return x.usageErr("%s", modelsUsage)
				}
				providerFilter = value
				continue
			}
			if kindFilter == "" && slices.Contains(client.Kinds, args[i]) {
				kindFilter = args[i]
				continue
			}
			return x.usageErr("%s", modelsUsage)
		}
	}
	info, err := x.loom.InfoContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	kindByModel := map[string]string{}
	filteredModels := []client.InfoModel{}
	for _, model := range info.Models {
		kindByModel[model.ID] = model.Kind
		if kindFilter != "" && model.Kind != kindFilter {
			continue
		}
		if providerFilter != "" && !strings.HasPrefix(model.ID, providerFilter+"/") {
			continue
		}
		filteredModels = append(filteredModels, model)
	}
	filteredAliases := []client.Alias{}
	if aliases, err := x.loadAliases(ctx); err == nil {
		for _, alias := range aliases {
			aliasKind := firstActiveAliasKind(alias, kindByModel)
			if aliasKind == "" {
				continue
			}
			if kindFilter != "" && aliasKind != kindFilter {
				continue
			}
			if providerFilter != "" && !slices.ContainsFunc(alias.Models, func(model string) bool { return strings.HasPrefix(model, providerFilter+"/") }) {
				continue
			}
			filteredAliases = append(filteredAliases, alias)
		}
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"models": filteredModels, "aliases": filteredAliases})
	}
	if len(filteredModels) == 0 && len(filteredAliases) == 0 {
		if kindFilter != "" || providerFilter != "" {
			x.println(muted("no matching models"))
		} else {
			x.println(muted("no models yet · add a provider: loom presets, then loom provider add <preset> key=…"))
		}
		return exitOK
	}
	for _, kind := range client.Kinds {
		if kindFilter != "" && kindFilter != kind {
			continue
		}
		var modelIDs []string
		for _, model := range filteredModels {
			if model.Kind == kind {
				modelIDs = append(modelIDs, model.ID)
			}
		}
		if len(modelIDs) == 0 {
			continue
		}
		x.println(bold(kind), muted(strconv.Itoa(len(modelIDs))))
		for _, modelID := range modelIDs {
			providerID, modelName, _ := strings.Cut(modelID, "/")
			x.println("  " + muted(providerID+"/") + modelName)
		}
	}
	if len(filteredAliases) > 0 {
		x.println(bold("aliases"), muted(strconv.Itoa(len(filteredAliases))))
		for _, alias := range filteredAliases {
			x.println("  " + alias.Name + muted(" → "+strings.Join(alias.Models, " → ")))
		}
	}
	return exitOK
}

func firstActiveAliasKind(alias client.Alias, kindByModel map[string]string) string {
	for _, target := range alias.Models {
		if kind, exists := kindByModel[target]; exists {
			return kind
		}
	}
	return ""
}

const (
	defaultPeriod = "today"
	usageCmdHelp  = "usage: loom usage [today|7d|30d] [--hours] [--cache] [--direct|--loom] [--provider <id>] [--agent <name>] [--json]"
)

var labelByPeriod = map[string]string{defaultPeriod: "today", "7d": "last 7 days", "30d": "last 30 days"}

func (x *cli) showUsage(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(usageCmdHelp)
	}
	period := ""
	var options client.UsageOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--hours" || arg == "--heatmap":
			options.ShowHours = true
		case arg == "--cache":
			options.ShowCache = true
		case arg == "--direct":
			options.DirectOnly = true
		case arg == "--loom":
			options.LoomOnly = true
		case arg == "--provider" || arg == "-p":
			if i+1 >= len(args) || args[i+1] == "" {
				return x.usageErr("%s", usageCmdHelp)
			}
			i++
			options.Provider = args[i]
		case strings.HasPrefix(arg, "--provider="):
			value := strings.TrimPrefix(arg, "--provider=")
			if value == "" {
				return x.usageErr("%s", usageCmdHelp)
			}
			options.Provider = value
		case arg == "--agent":
			if i+1 >= len(args) || args[i+1] == "" {
				return x.usageErr("%s", usageCmdHelp)
			}
			i++
			options.Agent = args[i]
		case strings.HasPrefix(arg, "--agent="):
			value := strings.TrimPrefix(arg, "--agent=")
			if value == "" {
				return x.usageErr("%s", usageCmdHelp)
			}
			options.Agent = value
		case period == "" && labelByPeriod[arg] != "":
			period = arg
		default:
			return x.usageErr("%s", usageCmdHelp)
		}
	}
	if options.DirectOnly && options.LoomOnly {
		return x.usageErr("choose either --direct or --loom")
	}
	if options.DirectOnly && options.Provider != "" {
		return x.usageErr("cannot combine --direct and --provider")
	}
	if options.Provider != "" && options.Agent != "" {
		return x.usageErr("cannot combine --provider and --agent")
	}
	if period == "" {
		period = defaultPeriod
	}
	isFiltered := options.DirectOnly || options.LoomOnly || options.Provider != "" || options.Agent != ""
	if x.asJSON && !isFiltered {
		return x.printAnswers(ctx, "/usage?period="+period)
	}
	report, err := x.loom.UsageContext(ctx, period)
	if err != nil {
		return x.fail(err)
	}
	filtered, scope := client.FilterUsageReport(report, options)
	if x.asJSON {
		return x.printJSONValue(filtered)
	}
	if client.ReportTotals(filtered, scope).Calls == 0 {
		if isFiltered {
			x.println(muted("no matching calls " + labelByPeriod[period]))
		} else {
			x.println(muted("no calls " + labelByPeriod[period]))
		}
		return exitOK
	}
	x.print(client.UsageViewWithOptions(report, labelByPeriod[period], options))
	return exitOK
}

const (
	defaultCallsListed = 20
	defaultFollowCalls = 10
	filterScanLimit    = 200
	followPollLimit    = 100
	followWaitSeconds  = 25
	maxCallsListed     = 500
	callsUsageLine     = `usage:
  loom calls [-n 20] [-f] [--before <id>] [--provider <id>] [--model <substr>] [--client <substr>] [--errors] [--json]
  loom calls <id> [--req | --resp] [--json]`
)

type callFilters struct {
	hasExplicitLimit bool
	limit            int
	isFollowing      bool
	beforeID         int64
	provider         string
	model            string
	client           string
	onlyErrors       bool
	bodyPart         string
}

func (x *cli) showCalls(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(callsUsageLine)
	}
	filters, positional, message := parseCallFilters(args)
	if message != "" {
		return x.usageErr("%s", message)
	}
	if len(positional) == 1 {
		if filters.isFollowing || filters.beforeID > 0 || filters.hasFilters() || filters.hasExplicitLimit {
			return x.usageErr("%s", callsUsageLine)
		}
		return x.showCall(ctx, positional[0], filters.bodyPart)
	}
	if len(positional) > 1 || filters.bodyPart != "" {
		return x.usageErr("%s", callsUsageLine)
	}
	if filters.isFollowing {
		if filters.beforeID > 0 {
			return x.usageErr("cannot combine --before and --follow")
		}
		return x.followCalls(ctx, filters)
	}
	scanLimit := filters.limit
	if filters.hasFilters() {
		scanLimit = min(maxCallsListed, max(filters.limit, filterScanLimit))
	}
	queryLimit := scanLimit
	if scanLimit < maxCallsListed {
		queryLimit = scanLimit + 1
	}
	page, raw, err := x.loom.ListCalls(ctx, client.CallsQuery{Limit: queryLimit, Before: filters.beforeID})
	if err != nil {
		return x.fail(err)
	}
	hasOlderOnServer := false
	if scanLimit < maxCallsListed {
		if len(page.Calls) > scanLimit {
			hasOlderOnServer = true
			page.Calls = page.Calls[:scanLimit]
		}
	} else {
		hasOlderOnServer = len(page.Calls) == maxCallsListed && (filters.beforeID > 0 || page.Total > int64(len(page.Calls)))
	}
	if x.asJSON && !filters.hasFilters() && !hasOlderOnServer {
		return x.printJSON(raw)
	}
	if x.asJSON && !filters.hasFilters() {
		return x.printJSONValue(client.CallsPage{Calls: page.Calls, Total: page.Total})
	}
	matched := make([]client.Call, 0, min(filters.limit, len(page.Calls)))
	stoppedEarly := false
	for i, call := range page.Calls {
		if filters.matches(call) {
			matched = append(matched, call)
			if len(matched) == filters.limit {
				stoppedEarly = i < len(page.Calls)-1 || hasOlderOnServer
				break
			}
		}
	}
	if x.asJSON {
		return x.printJSONValue(client.CallsPage{Calls: matched, Total: page.Total})
	}
	var nextBeforeID int64
	switch {
	case stoppedEarly:
		nextBeforeID = matched[len(matched)-1].ID
	case hasOlderOnServer && len(page.Calls) > 0:
		nextBeforeID = page.Calls[len(page.Calls)-1].ID
	}
	if len(matched) == 0 {
		if filters.hasFilters() {
			if nextBeforeID > 0 {
				x.println(muted(fmt.Sprintf("no matching calls in latest %d · older: loom calls --before %d", len(page.Calls), nextBeforeID)))
			} else {
				x.println(muted("no matching calls"))
			}
		} else {
			x.println(muted("no calls yet"))
		}
		return exitOK
	}
	x.print(client.CallsTable(matched))
	if nextBeforeID > 0 {
		x.println(muted(fmt.Sprintf("showing %d of %s · older: loom calls --before %d", len(matched), client.ThousandsSeparated(page.Total), nextBeforeID)))
	}
	return exitOK
}

func parseCallFilters(args []string) (callFilters, []string, string) {
	filters := callFilters{limit: defaultCallsListed}
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-n":
			if i+1 >= len(args) {
				return filters, nil, "-n takes a number from 1 to 500"
			}
			i++
			requested, err := strconv.Atoi(args[i])
			if err != nil || requested < 1 || requested > maxCallsListed {
				return filters, nil, "-n takes a number from 1 to 500"
			}
			filters.limit, filters.hasExplicitLimit = requested, true
		case arg == "-f" || arg == "--follow":
			filters.isFollowing = true
		case arg == "--errors":
			filters.onlyErrors = true
		case arg == "--req" || arg == "--request":
			if filters.bodyPart == "resp" {
				return filters, nil, "choose either --req or --resp"
			}
			filters.bodyPart = "req"
		case arg == "--resp" || arg == "--response":
			if filters.bodyPart == "req" {
				return filters, nil, "choose either --req or --resp"
			}
			filters.bodyPart = "resp"
		case arg == "--before":
			if i+1 >= len(args) {
				return filters, nil, "--before takes a call id"
			}
			i++
			id, err := strconv.ParseInt(args[i], 10, 64)
			if err != nil || id < 1 {
				return filters, nil, "--before takes a positive call id"
			}
			filters.beforeID = id
		case strings.HasPrefix(arg, "--before="):
			id, err := strconv.ParseInt(strings.TrimPrefix(arg, "--before="), 10, 64)
			if err != nil || id < 1 {
				return filters, nil, "--before takes a positive call id"
			}
			filters.beforeID = id
		case arg == "--provider" || arg == "-p":
			if i+1 >= len(args) || args[i+1] == "" {
				return filters, nil, "--provider requires an id"
			}
			i++
			filters.provider = args[i]
		case strings.HasPrefix(arg, "--provider="):
			value := strings.TrimPrefix(arg, "--provider=")
			if value == "" {
				return filters, nil, "--provider requires an id"
			}
			filters.provider = value
		case arg == "--model":
			if i+1 >= len(args) || args[i+1] == "" {
				return filters, nil, "--model requires a filter"
			}
			i++
			filters.model = args[i]
		case strings.HasPrefix(arg, "--model="):
			value := strings.TrimPrefix(arg, "--model=")
			if value == "" {
				return filters, nil, "--model requires a filter"
			}
			filters.model = value
		case arg == "--client":
			if i+1 >= len(args) || args[i+1] == "" {
				return filters, nil, "--client requires a filter"
			}
			i++
			filters.client = args[i]
		case strings.HasPrefix(arg, "--client="):
			value := strings.TrimPrefix(arg, "--client=")
			if value == "" {
				return filters, nil, "--client requires a filter"
			}
			filters.client = value
		case strings.HasPrefix(arg, "-"):
			return filters, nil, callsUsageLine
		default:
			positional = append(positional, arg)
		}
	}
	return filters, positional, ""
}

func (f callFilters) hasFilters() bool {
	return f.provider != "" || f.model != "" || f.client != "" || f.onlyErrors
}

func (f callFilters) matches(call client.Call) bool {
	if f.provider != "" && call.Provider != f.provider {
		return false
	}
	if f.model != "" &&
		!strings.Contains(strings.ToLower(call.Model), strings.ToLower(f.model)) &&
		!strings.Contains(strings.ToLower(call.UpstreamModel), strings.ToLower(f.model)) {
		return false
	}
	if f.client != "" &&
		!strings.Contains(strings.ToLower(call.Client), strings.ToLower(f.client)) &&
		!strings.Contains(strings.ToLower(call.UserAgent), strings.ToLower(f.client)) {
		return false
	}
	if f.onlyErrors && call.Status < http.StatusBadRequest {
		return false
	}
	return true
}

func (x *cli) followCalls(ctx context.Context, filters callFilters) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	initialLimit := defaultFollowCalls
	if filters.hasExplicitLimit {
		initialLimit = filters.limit
	}
	page, _, err := x.loom.ListCalls(ctx, client.CallsQuery{Limit: initialLimit})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return exitOK
		}
		return x.fail(err)
	}
	var lastSeenID int64
	if len(page.Calls) > 0 {
		lastSeenID = page.Calls[0].ID
	}
	printCall := func(call client.Call) {
		if !filters.matches(call) {
			return
		}
		if x.asJSON {
			if encoded, err := json.Marshal(call); err == nil {
				fmt.Fprintln(x.stdout, string(encoded))
			}
			return
		}
		x.println(client.CallLine(call))
	}
	for i := len(page.Calls) - 1; i >= 0; i-- {
		printCall(page.Calls[i])
	}
	for {
		nextPage, _, err := x.loom.ListCalls(ctx, client.CallsQuery{After: lastSeenID, Limit: followPollLimit, WaitSeconds: followWaitSeconds})
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return exitOK
			}
			return x.fail(err)
		}
		if len(nextPage.Calls) > 0 {
			lastSeenID = nextPage.Calls[0].ID
			for i := len(nextPage.Calls) - 1; i >= 0; i-- {
				printCall(nextPage.Calls[i])
			}
		}
	}
}

func (x *cli) showCall(ctx context.Context, idArgument, bodyPart string) int {
	id, err := strconv.ParseInt(idArgument, 10, 64)
	if err != nil || id < 1 {
		return x.usageErr("%s", callsUsageLine)
	}
	normalizedID := strconv.FormatInt(id, 10)
	if x.asJSON && bodyPart == "" {
		return x.printAnswers(ctx, "/calls/"+normalizedID)
	}
	call, err := x.loom.Call(id)
	if err != nil {
		return x.fail(err)
	}
	if bodyPart != "" {
		body := call.RequestBody
		label := "request"
		if bodyPart == "resp" {
			body = call.ResponseBody
			label = "response"
		}
		if body == nil || *body == "" {
			return x.fail(fmt.Errorf("no %s body recorded for call %d (enable with `loom recording on`)", label, id))
		}
		if x.asJSON {
			trimmed := bytes.TrimSpace([]byte(*body))
			if json.Valid(trimmed) {
				return x.printJSON(trimmed)
			}
			return x.printJSONValue(map[string]any{"id": id, "body": *body})
		}
		fmt.Fprintln(x.stdout, client.FormatRecordedBody(*body))
		return exitOK
	}
	x.print(client.CallDetail(call))
	return exitOK
}

func (x *cli) listPresets(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText("usage: loom presets [--json]")
	}
	if len(args) > 0 {
		return x.usageErr("usage: loom presets [--json]")
	}
	config, err := x.loom.ConfigContext(ctx)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(config.Presets)
	}
	x.print(client.PresetsView(config.Tiles, config.Presets))
	x.println(muted("add one: loom provider add <preset> key=<key>"))
	return exitOK
}
