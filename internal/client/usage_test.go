package client

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/store"
)

var terminalStyle = regexp.MustCompile("\x1b\\[[0-9;]*m")

func plainText(styled string) string { return terminalStyle.ReplaceAllString(styled, "") }

func usageReportWithDirect() store.Report {
	return store.Report{
		Bucket: "hour",
		Totals: store.Totals{Calls: 2, Errors: 1, In: 100, Out: 50, Cost: map[string]float64{"USD": 0.5}},
		Models: []store.Group{{Name: "ds/flash", Totals: store.Totals{Calls: 2, Errors: 1, In: 100, Out: 50, Cost: map[string]float64{"USD": 0.5}}}},
		Direct: []store.Group{{
			Name:   "Claude Code",
			Totals: store.Totals{Calls: 1200, In: 1000, Out: 2000, CacheRead: 9000, Cost: map[string]float64{"USD": 12}},
			Models: []store.Group{
				{Name: "claude-fable-5-2", Totals: store.Totals{Calls: 1000, In: 900, Out: 1900, Cost: map[string]float64{"USD": 11}}},
				{Name: "claude-opus-5-5", Totals: store.Totals{Calls: 200, In: 100, Out: 100, Cost: map[string]float64{"USD": 1}}},
			},
			Series: []store.Totals{{}, {In: 1000, Out: 2000}},
		}},
		Series: []store.Point{
			{Label: "00:00", Totals: store.Totals{In: 100, Out: 50}},
			{Label: "01:00"},
		},
	}
}

func TestUsageViewCountsTheAgentsDirectUseInTheHeadlineFigures(t *testing.T) {
	view := plainText(UsageView(usageReportWithDirect(), "today"))
	for _, want := range []string{"$12.50", "1,202", "1 failed", "89%"} {
		if !strings.Contains(view, want) {
			t.Errorf("UsageView =\n%s\nwant its figures to contain %q", view, want)
		}
	}
}

func TestUsageViewHangsEachDirectAgentsModelsUnderIt(t *testing.T) {
	view := plainText(UsageView(usageReportWithDirect(), "today"))
	for _, want := range []string{"Direct · agents on their own subscriptions", "Claude Code", "├ claude-fable-5-2", "└ claude-opus-5-5", "Through Loom · $0.500 · 2 calls · 150 tokens · 1 failed"} {
		if !strings.Contains(view, want) {
			t.Errorf("UsageView =\n%s\nwant it to contain %q", view, want)
		}
	}
}

func TestUsageViewLeavesOutTheLoomSectionWithoutLoomCalls(t *testing.T) {
	report := usageReportWithDirect()
	report.Totals, report.Models = store.Totals{}, nil
	if view := plainText(UsageView(report, "today")); strings.Contains(view, "Through Loom") || strings.Contains(view, "by model") {
		t.Errorf("UsageView =\n%s\nwant no Loom section", view)
	}
}

func TestTokenChartScalesEachBucketToThePeakAcrossLoomAndDirect(t *testing.T) {
	chartLines := strings.Split(plainText(tokenChart(usageReportWithDirect())), "\n")
	topRow, bottomRow := chartLines[0], chartLines[chartRows-1]
	if !strings.Contains(topRow, "3k ┤") || strings.Count(topRow, "█") != chartMinimumWidth/2-1 {
		t.Errorf("tokenChart top row = %q, want the peak label and only the second bucket full", topRow)
	}
	if want := strings.Repeat("▂", chartMinimumWidth/2-1) + " " + strings.Repeat("█", chartMinimumWidth/2-1); !strings.Contains(bottomRow, want) {
		t.Errorf("tokenChart bottom row = %q, want the first bucket a fifth tall in it", bottomRow)
	}
}

func TestShareBarGivesAnyUseAtLeastAnEighth(t *testing.T) {
	if got := plainText(shareBar(1, 1_000_000)); !strings.HasPrefix(got, "▏") {
		t.Errorf("shareBar(1, 1000000) = %q, want it to start with ▏", got)
	}
	if got := plainText(shareBar(200, 100)); !strings.Contains(got, "100%") {
		t.Errorf("shareBar(200, 100) = %q, want clamped 100%%", got)
	}
	if got := plainText(shareBar(-5, 100)); got != "" {
		t.Errorf("shareBar(-5, 100) = %q, want \"\"", got)
	}
}

func TestThousandsSeparatedGroupsByThree(t *testing.T) {
	for count, want := range map[int64]string{0: "0", 999: "999", 3095: "3,095", 1234567: "1,234,567", -4200: "-4,200"} {
		if got := ThousandsSeparated(count); got != want {
			t.Errorf("ThousandsSeparated(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestMoneyDoesNotShowASpentAmountAsZero(t *testing.T) {
	if got := Money("USD", 0.00001); got != "<$0.0001" {
		t.Errorf(`Money("USD", 0.00001) = %q, want "<$0.0001"`, got)
	}
}

func TestCacheTableHoursHeatmapAndFilteredUsageView(t *testing.T) {
	report := usageReportWithDirect()
	report.Models = append(report.Models, store.Group{
		Name:     "or/sonnet",
		Provider: "or",
		Totals:   store.Totals{Calls: 4, In: 500, Out: 100, CacheRead: 1500, CacheWrite: 0, Cost: map[string]float64{"USD": 0.2}},
	})
	report.Providers = []store.Group{
		{Name: "ds", Totals: report.Models[0].Totals},
		{Name: "or", Totals: report.Models[1].Totals},
	}
	hours := make([][]store.Totals, 7)
	for d := range hours {
		hours[d] = make([]store.Totals, 24)
	}
	hours[0][9] = store.Totals{In: 100, Out: 50}
	hours[4][14] = store.Totals{In: 1000, Out: 500}
	report.Hours = hours

	unfiltered := plainText(UsageViewWithOptions(report, "last 7 days", UsageOptions{ShowHours: true}))
	for _, want := range []string{"Activity by hour", "Mon ", "Fri "} {
		if !strings.Contains(unfiltered, want) {
			t.Errorf("UsageViewWithOptions(ShowHours) = %q, want %q", unfiltered, want)
		}
	}

	view := plainText(UsageViewWithOptions(report, "last 7 days", UsageOptions{
		ShowHours: true,
		ShowCache: true,
		Provider:  "or",
	}))
	for _, want := range []string{"Cache", "or/sonnet", "75%", "1.5k", "500"} {
		if !strings.Contains(view, want) {
			t.Errorf("UsageViewWithOptions(Provider=or) = %q, want %q", view, want)
		}
	}
	for _, unwanted := range []string{"Direct ·", "ds/flash", "Activity by hour", "tokens by "} {
		if strings.Contains(view, unwanted) {
			t.Errorf("UsageViewWithOptions(Provider=or) = %q, must not contain %q", view, unwanted)
		}
	}

	directOnly := plainText(UsageViewWithOptions(report, "today", UsageOptions{DirectOnly: true, ShowHours: true}))
	if !strings.Contains(directOnly, "$12.00") || strings.Contains(directOnly, "Through Loom") || strings.Contains(directOnly, "Activity by hour") {
		t.Errorf("UsageViewWithOptions(DirectOnly) = %q, want only Direct section and $12.00", directOnly)
	}

	monthHours := make([][]store.Totals, 7)
	for d := range monthHours {
		monthHours[d] = make([]store.Totals, 24)
	}
	monthHours[0][10] = store.Totals{In: 500}
	monthHours[2][10] = store.Totals{In: 800}
	var series []store.Point
	startDay := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC) // Monday; in 30 days Mon/Tue occur 5x, Wed-Sun occur 4x
	for dayOffset := range 30 {
		series = append(series, store.Point{Time: startDay.AddDate(0, 0, dayOffset)})
	}
	monthReport := store.Report{Period: store.Month, Series: series, Hours: monthHours}
	monthView := plainText(UsageViewWithOptions(monthReport, "last 30 days", UsageOptions{ShowHours: true}))
	if !strings.Contains(monthView, "Wed ·· ·· ·· ·· ·· █·") || !strings.Contains(monthView, "Mon ·· ·· ·· ·· ·· ░·") {
		t.Errorf("30d heatmap = %q, want Wed (avg 200) at max █ and Mon (avg 100) at ░", monthView)
	}
}
