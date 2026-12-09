package store

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "loom.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

var saturdayAfternoon = time.Date(2026, 9, 26, 15, 30, 0, 0, time.FixedZone("CST", 8*3600))

func TestUsage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := saturdayAfternoon
	for _, c := range []Call{
		{Time: now.Add(-10 * time.Minute), Model: "ds/flash", Provider: "ds", Status: 200, Usage: Usage{In: 100, Out: 50}, Cost: 0.5, Currency: "CNY", Priced: true, UserAgent: "claude-cli/2.1.292 (external, cli)"},
		{Time: now.Add(-2 * time.Hour), Model: "or/grok", Provider: "or", Status: 200, Usage: Usage{In: 1000, Out: 100}, Cost: 0.002, Currency: "USD", Priced: true, UserAgent: "claude-cli/2.1.292 (external, sdk-cli)"},
		{Time: now.Add(-3 * time.Hour), Model: "relay/sol", Provider: "relay", Status: 200, Usage: Usage{In: 9, Out: 24}, UserAgent: "pi (darwin 27.0.0; arm64)"},
		{Time: now.Add(-4 * time.Hour), Model: "relay/sol", Provider: "relay", Status: 429},
		{Time: now.Add(-26 * time.Hour), Model: "ds/flash", Provider: "ds", Status: 200, Cost: 7, Currency: "CNY", Priced: true},      // yesterday
		{Time: now.Add(-40 * 24 * time.Hour), Model: "ds/flash", Provider: "ds", Status: 200, Cost: 9, Currency: "CNY", Priced: true}, // too old
	} {
		if err := s.Insert(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := s.Usage(ctx, Today, now)
	if err != nil {
		t.Fatal(err)
	}
	totals := rep.Totals
	if totals.Calls != 4 || totals.Errors != 1 || totals.In != 1109 || totals.Unpriced != 1 || totals.Cost["CNY"] != 0.5 || totals.Cost["USD"] != 0.002 {
		t.Errorf("today's totals (cost kept per currency): %+v", totals)
	}
	if c := rep.Clients; len(c) != 3 || c[0].Name != "Claude Code" || c[0].Calls != 2 || c[0].Cost["USD"] != 0.002 || c[1].Name != "Pi" || c[2].Name != "Unknown" ||
		c[0].Agent != "claude-code" || c[0].Logo != "claudecode" || c[1].Agent != "pi" || c[2].Agent != "" || c[2].Logo != "unknown" {
		t.Errorf("today by client: %+v", c)
	}
	if len(rep.Series) != 16 || rep.Series[15].Calls != 1 || rep.Series[13].Calls != 1 {
		t.Errorf("hourly series up to the current hour: len=%d", len(rep.Series))
	}
	var dsProvider Group
	for _, provider := range rep.Providers {
		if provider.Name == "ds" {
			dsProvider = provider
		}
	}
	if len(dsProvider.Models) != 1 || dsProvider.Models[0].Name != "flash" || dsProvider.Models[0].Calls != 1 {
		t.Errorf("provider models strip provider prefix: %+v", dsProvider.Models)
	}
	if len(dsProvider.Series) != 16 || dsProvider.Series[15].Calls != 1 || dsProvider.Series[13].Calls != 0 {
		t.Errorf("provider series buckets match report series: len=%d h15=%d h13=%d", len(dsProvider.Series), dsProvider.Series[15].Calls, dsProvider.Series[13].Calls)
	}

	if rep.Hours != nil {
		t.Errorf("today has no hours by weekday: %d", len(rep.Hours))
	}
	if g := rep.Grid; len(g) != 7 || len(g[0]) != 24 || g[5][15].Calls != 1 || g[5][15].In != 100 || g[5][13].Calls != 1 || g[1][11].Errors != 1 {
		t.Errorf("today grid (7x24, AM rows 0-2 / PM rows 4-6 x 24h cols): %+v", g)
	}

	rep, _ = s.Usage(ctx, Week, now)
	if rep.Totals.Calls != 5 || len(rep.Series) != 7 || rep.Series[5].Calls != 1 {
		t.Errorf("7d: calls=%d series=%d", rep.Totals.Calls, len(rep.Series))
	}
	const friday, saturday = 4, 5
	if h := rep.Hours; len(h) != 7 || len(h[0]) != 24 || h[saturday][15].Calls != 1 || h[saturday][15].In != 100 || h[saturday][13].Calls != 1 ||
		h[saturday][11].Errors != 1 || h[friday][13].Calls != 1 {
		t.Errorf("7d by weekday and hour: %+v", h)
	}
	if rep.Grid != nil {
		t.Errorf("7d reuses hours instead of duplicating grid: %+v", rep.Grid)
	}

	monthRep, _ := s.Usage(ctx, Month, now)
	if monthRep.Grid != nil {
		t.Errorf("30d reuses hours instead of duplicating grid: %+v", monthRep.Grid)
	}
	if h := monthRep.Hours; len(h) != 7 || len(h[0]) != 24 || h[saturday][15].Calls != 1 || h[saturday][13].Calls != 1 || h[friday][13].Calls != 1 {
		t.Errorf("30d hours (7x24, weekday rows x 24h cols): %+v", h)
	}
}

func TestPruneBodiesClearsOldBodiesAndKeepsTheCalls(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := saturdayAfternoon
	old := Call{Time: now.Add(-8 * 24 * time.Hour), Model: "ds/flash", Provider: "ds", Status: 200, RequestBody: []byte(`{}`), ResponseBody: []byte(`{}`)}
	if err := s.Insert(ctx, old); err != nil {
		t.Fatal(err)
	}
	if cleared, err := s.PruneBodies(ctx, now.AddDate(0, 0, -7)); err != nil || cleared != 1 {
		t.Errorf("PruneBodies should clear the old call's bodies: %d %v", cleared, err)
	}
	if cleared, _ := s.PruneBodies(ctx, now.AddDate(0, 0, -7)); cleared != 0 {
		t.Errorf("a call with no bodies is not cleared again: %d", cleared)
	}
	if rep, _ := s.Usage(ctx, Month, now); rep.Totals.Calls != 1 {
		t.Errorf("the calls stay: %d", rep.Totals.Calls)
	}
}

func TestHealthSpeedIsTheMedianOverSuccessfulStreamedCallsOfADay(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := saturdayAfternoon
	ms := time.Millisecond
	for _, c := range []Call{
		{Model: "or/flash", Provider: "or", Status: 200, Stream: true, Duration: 2000 * ms, TTFB: 500 * ms, Usage: Usage{Out: 300}},  // 200 a second
		{Model: "or/flash", Provider: "or", Status: 200, Stream: true, Duration: 3000 * ms, TTFB: 1000 * ms, Usage: Usage{Out: 100}}, // 50
		{Model: "or/flash", Provider: "or", Status: 200, Stream: true, Duration: 1500 * ms, TTFB: 700 * ms, Usage: Usage{Out: 80}},   // 100
		{Model: "or/flash", Provider: "or", Status: 429, Stream: true, Duration: 100 * ms, TTFB: 90 * ms},                            // failed: not counted
		{Model: "or/flash", Provider: "or", Status: 200, Duration: 9000 * ms, TTFB: 9000 * ms, Usage: Usage{Out: 10}},                // not streamed
		{Model: "ds/chat", Provider: "ds", Status: 200, Duration: 800 * ms, Usage: Usage{Out: 10}},                                   // none streamed
	} {
		c.Time = now.Add(-time.Minute)
		if err := s.Insert(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	old := Call{Model: "or/flash", Provider: "or", Status: 200, Stream: true, Duration: 9000 * ms, TTFB: 8000 * ms, Usage: Usage{Out: 1}, Time: now.Add(-25 * time.Hour)}
	if err := s.Insert(ctx, old); err != nil {
		t.Fatal(err)
	}
	healthByProvider, err := s.Health(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if h := healthByProvider["or"]; h.MedianTTFBMS != 700 || h.MedianOutputTokensPerSecond != 100 {
		t.Errorf("or: median TTFB 700 ms, 100 a second; got %+v", h)
	}
	if h := healthByProvider["ds"]; h.MedianTTFBMS != 0 || h.MedianOutputTokensPerSecond != 0 {
		t.Errorf("ds streamed nothing: no speed; got %+v", h)
	}
}

func TestClient(t *testing.T) {
	for userAgent, want := range map[string]string{ // as each sent them, 2026-10-07
		"claude-cli/2.1.292 (external, sdk-cli)":                                       "Claude Code",
		"codex_exec/0.154.0 (Mac OS 27.0.1; arm64) Orca/1.4.212 (codex_exec; 0.154.0)": "Codex",
		"codex_cli_rs/0.154.0 (Mac OS 27.0.1; arm64) iTerm.app/3.6.2":                  "Codex",
		"pi (darwin 27.0.0; arm64)":                                                    "Pi",
		"grok-shell/1.0.50 (macos; aarch64)":                                           "Grok", // 2026-10-15
		"grok-pager/1.0.46 grok-shell/1.0.46 (macos; aarch64)":                         "Grok",
		"pipeline/2.0":          "pipeline",
		"loom/0.9.0":            "Loom Test",
		"loom/e8943ac-dirty":    "Loom Test", // 2026-10-15
		"curl/8.7.1":            "curl",
		"Python-urllib/3.14":    "Python-urllib",
		"OpenAI/Python 1.109.1": "OpenAI/Python",
		"":                      "Unknown",
	} {
		if got := ClientName(userAgent); got != want {
			t.Errorf("Client(%q) = %q, want %q", userAgent, got, want)
		}
	}
}

func TestMigrateAddsUserAgentToAnOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loom.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	schemaBeforeUserAgent := strings.Replace(schema, ",\n\tuser_agent     TEXT NOT NULL DEFAULT ''", "", 1)
	if schemaBeforeUserAgent == schema {
		t.Fatal("the schema's user_agent line moved")
	}
	if _, err := db.Exec(schemaBeforeUserAgent); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.Insert(ctx, Call{Time: time.Now(), Model: "ds/flash", Provider: "ds", Status: 200, UserAgent: "curl/8.7.1"}); err != nil {
		t.Fatal(err)
	}
	if c, ok, err := s.Get(ctx, 1); err != nil || !ok || c.UserAgent != "curl/8.7.1" {
		t.Errorf("after migrating: %+v %v %v", c, ok, err)
	}
}

func TestBillingSplitsPayAsYouGoFromPlansAndLeavesOutTheEmptyOne(t *testing.T) {
	g := func(name string, calls int, cost float64) Group {
		return Group{Name: name, Totals: Totals{Calls: calls, Cost: map[string]float64{"USD": cost}}}
	}
	got := GroupByBilling([]Group{g("deepseek", 2, 1), g("glm", 3, 4), g("openrouter", 1, 0.5)}, func(provider string) bool { return provider == "glm" })
	if len(got) != 2 || got[0].Name != "pay-as-you-go" || got[0].Calls != 3 || got[0].Cost["USD"] != 1.5 || got[1].Name != "plan" || got[1].Calls != 3 {
		t.Errorf("%+v", got)
	}
	if got := GroupByBilling([]Group{g("deepseek", 2, 1)}, func(string) bool { return false }); len(got) != 1 || got[0].Name != "pay-as-you-go" {
		t.Errorf("no plan calls: %+v", got)
	}
}
