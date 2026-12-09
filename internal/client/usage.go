package client

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/Zynoo71/loom/internal/store"
)

const (
	chartRows             = 5
	chartMinimumWidth     = 48
	shareBarCells         = 14
	figuresGap            = "      "
	sectionIndent         = "  "
	subRowIndent          = "    "
	daysInWeek            = 7
	hoursInDay            = 24
	lastHourOfDay         = hoursInDay - 1
	heatmapMaxLevel       = 4
	heatmapMidLevelsCount = 3
	firstQuartilePercent  = 25
	secondQuartilePercent = 50
	thirdQuartilePercent  = 75
	quartileDivisor       = 100
	mondayWeekdayOffset   = 6
)

var verticalEighths = []rune(" ▁▂▃▄▅▆▇█")

type UsageOptions struct {
	ShowHours  bool
	ShowCache  bool
	DirectOnly bool
	LoomOnly   bool
	Provider   string
	Agent      string
}

type UsageScope struct {
	IncludeLoom       bool
	IncludeDirect     bool
	IncludeLoomSeries bool
}

func UsageView(report store.Report, periodLabel string) string {
	return UsageViewWithOptions(report, periodLabel, UsageOptions{})
}

func UsageViewWithOptions(report store.Report, periodLabel string, options UsageOptions) string {
	filtered, scope := FilterUsageReport(report, options)
	everything := ReportTotals(filtered, scope)
	var view strings.Builder
	view.WriteString(bold("Usage") + muted(" · "+periodLabel) + "\n\n")
	view.WriteString(headlineFigures(everything) + "\n")
	if chart := tokenChartFor(filtered, scope); chart != "" {
		view.WriteString(muted(sectionIndent+"tokens by "+filtered.Bucket) + "\n" + chart + "\n")
	}
	if options.ShowHours && len(filtered.Hours) == daysInWeek {
		view.WriteString(sectionHeading("Activity by hour", "Monday to Sunday"))
		view.WriteString(hoursHeatmapForReport(filtered) + "\n")
	}
	everythingTokens := everything.In + everything.Out
	if scope.IncludeDirect && len(filtered.Direct) > 0 {
		view.WriteString(sectionHeading("Direct", "agents on their own subscriptions"))
		view.WriteString(directTable(filtered.Direct, everythingTokens) + "\n")
	}
	if scope.IncludeLoom && filtered.Totals.Calls > 0 {
		view.WriteString(sectionHeading("Through Loom", TotalsLine(filtered.Totals)))
		view.WriteString(loomTable(filtered))
		if options.ShowCache {
			if cacheTable := CacheTable(filtered.Models); cacheTable != "" {
				view.WriteString("\n" + sectionHeading("Cache", "input read from prompt cache"))
				view.WriteString(cacheTable)
			}
		}
	}
	return view.String()
}

func ReportTotals(report store.Report, scope UsageScope) store.Totals {
	everything := store.Totals{Cost: map[string]float64{}}
	if scope.IncludeLoom {
		everything.Merge(report.Totals)
	}
	if scope.IncludeDirect {
		for _, directAgent := range report.Direct {
			everything.Merge(directAgent.Totals)
		}
	}
	return everything
}

func FilterUsageReport(report store.Report, options UsageOptions) (store.Report, UsageScope) {
	filtered := report
	scope := UsageScope{
		IncludeDirect:     !options.LoomOnly && options.Provider == "",
		IncludeLoom:       !options.DirectOnly,
		IncludeLoomSeries: !options.DirectOnly && options.Provider == "" && options.Agent == "",
	}
	if options.DirectOnly || options.Provider != "" || options.Agent != "" {
		filtered.Hours = nil
	}
	if !scope.IncludeLoom {
		filtered.Totals = store.Totals{Cost: map[string]float64{}}
		filtered.Models = nil
		filtered.Providers = nil
		filtered.Clients = nil
		filtered.Billing = nil
	}
	if !scope.IncludeDirect {
		filtered.Direct = nil
	}
	if options.Provider != "" {
		filtered.Models = filterGroups(report.Models, func(group store.Group) bool { return group.Provider == options.Provider })
		filtered.Providers = filterGroups(report.Providers, func(group store.Group) bool { return group.Name == options.Provider })
		filtered.Clients = nil
		filtered.Billing = nil
		filtered.Totals = sumGroupsTotals(filtered.Providers)
	}
	if options.Agent != "" {
		matchesAgent := func(group store.Group) bool {
			return strings.EqualFold(group.Agent, options.Agent) || strings.EqualFold(group.Name, options.Agent)
		}
		filtered.Direct = filterGroups(filtered.Direct, matchesAgent)
		filtered.Clients = filterGroups(filtered.Clients, matchesAgent)
		if options.Provider == "" && !options.DirectOnly {
			filtered.Totals = sumGroupsTotals(filtered.Clients)
			filtered.Models = nil
			filtered.Providers = nil
			filtered.Billing = nil
		}
	}
	if !scope.IncludeLoomSeries {
		if scope.IncludeDirect && len(filtered.Direct) > 0 {
			series := make([]store.Point, len(report.Series))
			for i, point := range report.Series {
				series[i] = store.Point{Label: point.Label, Time: point.Time, Totals: store.Totals{Cost: map[string]float64{}}}
			}
			filtered.Series = series
		} else {
			filtered.Series = nil
		}
	}
	return filtered, scope
}

func filterGroups(groups []store.Group, keep func(store.Group) bool) []store.Group {
	var kept []store.Group
	for _, group := range groups {
		if keep(group) {
			kept = append(kept, group)
		}
	}
	return kept
}

func sumGroupsTotals(groups []store.Group) store.Totals {
	total := store.Totals{Cost: map[string]float64{}}
	for _, group := range groups {
		total.Merge(group.Totals)
	}
	return total
}

func sectionHeading(title, subtitle string) string {
	return sectionIndent + bold(title) + muted(" · ") + subtitle + "\n"
}

func headlineFigures(totals store.Totals) string {
	spend, spendDetail := "—", "not priced"
	if costs := Costs(totals.Cost); costs != "" {
		spend, spendDetail = costs, "list price"
	}
	if totals.Unpriced > 0 {
		spendDetail = fmt.Sprintf("+%d unpriced", totals.Unpriced)
	}
	cacheHit, cacheDetail := "—", "no input"
	if share, ok := cacheHitShare(totals); ok {
		cacheHit, cacheDetail = fmt.Sprintf("%.0f%%", 100*share), Tokens(totals.CacheRead)+" from cache"
	}
	callsDetail := muted(Tokens(totals.Reasoning) + " reasoning")
	if totals.Errors > 0 {
		callsDetail = Bad.Render(fmt.Sprintf("%s failed", ThousandsSeparated(totals.Errors)))
	}
	rows := [][]string{
		{Bold.Foreground(lipgloss.Green).Render(spend), bold(Tokens(totals.In + totals.Out)), bold(cacheHit), bold(ThousandsSeparated(totals.Calls))},
		{muted("spend"), muted("tokens"), muted("cache hit"), muted("calls")},
		{muted(spendDetail), muted("in " + Tokens(totals.In) + " · out " + Tokens(totals.Out)), muted(cacheDetail), callsDetail},
	}
	for _, row := range rows {
		for column := range row[:len(row)-1] {
			row[column] += figuresGap
		}
	}
	return Table(rows, sectionIndent)
}

func cacheHitShare(totals store.Totals) (float64, bool) {
	input := totals.In + totals.CacheWrite + totals.CacheRead
	if input == 0 {
		return 0, false
	}
	return float64(totals.CacheRead) / float64(input), true
}

func tokenChart(report store.Report) string {
	return tokenChartFor(report, UsageScope{IncludeLoom: true, IncludeDirect: true, IncludeLoomSeries: true})
}

func tokenChartFor(report store.Report, scope UsageScope) string {
	if !scope.IncludeLoomSeries && (!scope.IncludeDirect || len(report.Direct) == 0) {
		return ""
	}
	series := make([]store.Totals, len(report.Series))
	for i, point := range report.Series {
		series[i] = store.Totals{Cost: map[string]float64{}}
		if scope.IncludeLoomSeries {
			series[i].Merge(point.Totals)
		}
		if scope.IncludeDirect {
			for _, directAgent := range report.Direct {
				if i < len(directAgent.Series) {
					series[i].Merge(directAgent.Series[i])
				}
			}
		}
	}
	if len(series) < 2 {
		return ""
	}
	tokensByBucket := make([]int64, len(series))
	var peakTokens int64
	for i, bucket := range series {
		tokensByBucket[i] = bucket.In + bucket.Out
		peakTokens = max(peakTokens, tokensByBucket[i])
	}
	if peakTokens == 0 {
		return ""
	}
	slotCells := max(2, chartMinimumWidth/len(series))
	barCells := slotCells - 1
	chartCells := slotCells * len(series)
	peakLabel := Tokens(peakTokens)
	axisCells := lipgloss.Width(peakLabel)
	eighthsTall := chartRows * (len(verticalEighths) - 1)

	var chart strings.Builder
	for row := chartRows - 1; row >= 0; row-- {
		label := ""
		if row == chartRows-1 {
			label = peakLabel
		}
		chart.WriteString(sectionIndent + muted(fmt.Sprintf("%*s ┤", axisCells, label)))
		for _, tokens := range tokensByBucket {
			heightInEighths := int(math.Ceil(float64(tokens) / float64(peakTokens) * float64(eighthsTall)))
			eighthsInThisRow := min(max(heightInEighths-row*(len(verticalEighths)-1), 0), len(verticalEighths)-1)
			chart.WriteString(Data.Render(strings.Repeat(string(verticalEighths[eighthsInThisRow]), barCells)) + " ")
		}
		chart.WriteString("\n")
	}
	chart.WriteString(sectionIndent + muted(fmt.Sprintf("%*s └%s", axisCells, "0", strings.Repeat("─", chartCells))) + "\n")
	chart.WriteString(sectionIndent + strings.Repeat(" ", axisCells+2) + muted(axisLabels(report.Series, chartCells)) + "\n")
	return chart.String()
}

func axisLabels(series []store.Point, chartCells int) string {
	first, last := series[0].Label, series[len(series)-1].Label
	middle := series[len(series)/2].Label
	gapCells := chartCells - lipgloss.Width(first) - lipgloss.Width(middle) - lipgloss.Width(last)
	if gapCells < 2 || len(series) < 3 {
		return first + strings.Repeat(" ", max(1, chartCells-lipgloss.Width(first)-lipgloss.Width(last))) + last
	}
	leftGap := chartCells/2 - lipgloss.Width(first) - lipgloss.Width(middle)/2
	return first + strings.Repeat(" ", max(1, leftGap)) + middle + strings.Repeat(" ", max(1, gapCells-leftGap)) + last
}

var figureAlignments = []Alignment{AlignLeft, AlignRight, AlignRight, AlignLeft, AlignRight, AlignLeft}

func figureHeader() []string {
	return []string{"", muted("tokens"), muted("calls"), "", muted("cost"), muted("share of tokens")}
}

func directTable(agents []store.Group, everythingTokens int64) string {
	rows := [][]string{figureHeader()}
	for _, agent := range agents {
		rows = append(rows, append([]string{bold(agent.Name)}, figureCells(agent.Totals, everythingTokens)...))
		for i, model := range agent.Models {
			branch := "├ "
			if i == len(agent.Models)-1 {
				branch = "└ "
			}
			rows = append(rows, append([]string{muted(branch) + model.Name}, mutedFigureCells(model.Totals)...))
		}
	}
	return AlignedTable(rows, subRowIndent, figureAlignments)
}

func loomTable(report store.Report) string {
	loomTokens := report.Totals.In + report.Totals.Out
	breakdowns := []struct {
		heading string
		groups  []store.Group
	}{{"by model", report.Models}, {"by provider", report.Providers}, {"by client", report.Clients}}
	if hasPlanBilling(report.Billing) {
		breakdowns = append(breakdowns, struct {
			heading string
			groups  []store.Group
		}{"by billing · plans at list price", report.Billing})
	}
	rows := [][]string{figureHeader()}
	for _, breakdown := range breakdowns {
		if len(breakdown.groups) == 0 {
			continue
		}
		if len(rows) > 1 {
			rows = append(rows, []string{""})
		}
		rows = append(rows, []string{muted(breakdown.heading)})
		for _, group := range breakdown.groups {
			name := group.Name
			if name == "" {
				name = muted("no provider")
			}
			rows = append(rows, append([]string{name}, figureCells(group.Totals, loomTokens)...))
		}
	}
	return AlignedTable(rows, subRowIndent, figureAlignments)
}

func figureCells(totals store.Totals, totalTokens int64) []string {
	failed := ""
	if totals.Errors > 0 {
		failed = Bad.Render(fmt.Sprintf("%s failed", ThousandsSeparated(totals.Errors)))
	}
	cost := Costs(totals.Cost)
	if cost == "" && totals.Unpriced > 0 {
		cost = muted("unpriced")
	}
	tokens := totals.In + totals.Out
	return []string{Tokens(tokens), ThousandsSeparated(totals.Calls), failed, cost, shareBar(tokens, totalTokens)}
}

func mutedFigureCells(totals store.Totals) []string {
	cells := figureCells(totals, 0)
	for i, cell := range cells {
		if i != len(cells)-1 {
			cells[i] = muted(cell)
		}
	}
	return cells
}

func shareBar(part, whole int64) string {
	if whole <= 0 || part <= 0 {
		return ""
	}
	share := min(1, max(0, float64(part)/float64(whole)))
	fullEighths := len(horizontalEighths) - 1
	barEighths := min(shareBarCells*fullEighths, max(1, int(math.Round(share*float64(shareBarCells*fullEighths)))))
	bar := strings.Repeat(string(horizontalEighths[fullEighths]), barEighths/fullEighths)
	if remainder := barEighths % fullEighths; remainder > 0 {
		bar += string(horizontalEighths[remainder])
	}
	padding := strings.Repeat(" ", max(0, shareBarCells-lipgloss.Width(bar)))
	return Data.Render(bar) + padding + muted(fmt.Sprintf("%4.0f%%", maxPercent*share))
}

func hasPlanBilling(billing []store.Group) bool {
	for _, group := range billing {
		if group.Name == store.PlanBilling {
			return true
		}
	}
	return false
}

func CacheTable(models []store.Group) string {
	type cachedModel struct {
		group          store.Group
		uncachedTokens int64
		hitShare       float64
	}
	var entries []cachedModel
	for _, model := range models {
		uncachedTokens := model.In + model.CacheWrite
		totalInput := uncachedTokens + model.CacheRead
		if totalInput == 0 {
			continue
		}
		entries = append(entries, cachedModel{
			group:          model,
			uncachedTokens: uncachedTokens,
			hitShare:       float64(model.CacheRead) / float64(totalInput),
		})
	}
	if len(entries) == 0 {
		return ""
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].uncachedTokens != entries[j].uncachedTokens {
			return entries[i].uncachedTokens > entries[j].uncachedTokens
		}
		return entries[i].group.Name < entries[j].group.Name
	})
	rows := [][]string{{"", muted("hit"), muted("cached"), muted("fresh"), muted("cache rate")}}
	for _, entry := range entries {
		bar := shareBar(entry.group.CacheRead, entry.uncachedTokens+entry.group.CacheRead)
		rows = append(rows, []string{
			entry.group.Name,
			fmt.Sprintf("%.0f%%", maxPercent*entry.hitShare),
			Tokens(entry.group.CacheRead),
			Tokens(entry.uncachedTokens),
			bar,
		})
	}
	return AlignedTable(rows, subRowIndent, []Alignment{AlignLeft, AlignRight, AlignRight, AlignRight, AlignLeft})
}

func HoursHeatmap(hours [][]store.Totals) string {
	return hoursHeatmap(hours, nil)
}

func hoursHeatmapForReport(report store.Report) string {
	var weekdayCounts []int
	if report.Period == store.Month && len(report.Series) > 0 {
		weekdayCounts = make([]int, daysInWeek)
		for _, point := range report.Series {
			if !point.Time.IsZero() {
				weekdayCounts[(int(point.Time.Weekday())+mondayWeekdayOffset)%daysInWeek]++
			}
		}
	}
	return hoursHeatmap(report.HoursWithDirect(), weekdayCounts)
}

func hoursHeatmap(hours [][]store.Totals, weekdayCounts []int) string {
	if len(hours) != daysInWeek {
		return ""
	}
	tokensForCell := func(dayIndex int, cell store.Totals) int64 {
		tokens := cell.In + cell.Out
		if len(weekdayCounts) == daysInWeek && weekdayCounts[dayIndex] > 0 {
			return tokens / int64(weekdayCounts[dayIndex])
		}
		return tokens
	}
	var positives []int64
	for dayIndex, day := range hours {
		for _, cell := range day {
			if tokens := tokensForCell(dayIndex, cell); tokens > 0 {
				positives = append(positives, tokens)
			}
		}
	}
	slices.Sort(positives)
	var steps [heatmapMaxLevel]int64
	if len(positives) > 0 {
		steps = [heatmapMaxLevel]int64{
			positives[(len(positives)-1)*firstQuartilePercent/quartileDivisor],
			positives[(len(positives)-1)*secondQuartilePercent/quartileDivisor],
			positives[(len(positives)-1)*thirdQuartilePercent/quartileDivisor],
			positives[len(positives)-1],
		}
	}
	levelOf := func(tokens int64) int {
		if tokens <= 0 || len(positives) == 0 {
			return 0
		}
		if tokens >= steps[heatmapMidLevelsCount] {
			return heatmapMaxLevel
		}
		level := 1
		for _, step := range steps[:heatmapMidLevelsCount] {
			if tokens > step {
				level++
			}
		}
		return level
	}
	blocks := []string{Muted.Render("·"), Data.Render("░"), Data.Render("▒"), Data.Render("▓"), Data.Render("█")}
	weekdays := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	var out strings.Builder
	out.WriteString(subRowIndent + "    " + muted("00 02 04 06 08 10 12 14 16 18 20 22") + "\n")
	for dayIndex, day := range hours {
		if len(day) != hoursInDay {
			continue
		}
		out.WriteString(subRowIndent + muted(weekdays[dayIndex]) + " ")
		for hour := range hoursInDay {
			out.WriteString(blocks[levelOf(tokensForCell(dayIndex, day[hour]))])
			if hour%2 == 1 && hour < lastHourOfDay {
				out.WriteByte(' ')
			}
		}
		out.WriteByte('\n')
	}
	out.WriteString(subRowIndent + "    " + muted("less ") + strings.Join(blocks, "") + muted(" more") + "\n")
	return out.String()
}
