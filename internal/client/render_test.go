package client

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/agent"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

func TestRenderTablesAndPresetsFallback(t *testing.T) {
	agentsOut := plainText(AgentsTable(
		[]agent.Status{
			{Name: "claude-code", Title: "Claude Code", Protocol: "anthropic", ThroughLoom: true, Model: "ds/flash", Aliases: map[string]string{"haiku": "ds/fast"}},
			{Name: "codex", Title: "Codex", Protocol: "responses", HasOwnService: true, OwnModel: "gpt-5", NeedsRestart: true},
			{Name: "pi", Title: "Pi", Protocol: "chat", ListsLoomModels: true, ListedModelCount: 3},
		},
		[]InstalledAgent{{Name: "grok", Title: "Grok", IsHidden: true}},
	))
	for _, want := range []string{"claude-code Claude Code", "ds/flash (haiku=ds/fast)", "codex Codex", "direct · gpt-5", "3 Loom models in /model", "grok Grok", "hidden"} {
		if !strings.Contains(agentsOut, want) {
			t.Errorf("AgentsTable() = %q, want %q", agentsOut, want)
		}
	}

	healthOut := plainText(HealthDetailTable([]Provider{
		{ID: "ds", Calls24h: 1000, Errors24h: 1, LastOK: time.Now(), LastFail: time.Now().Add(-time.Minute)},
	}))
	if !strings.Contains(healthOut, "99.9%") {
		t.Errorf("HealthDetailTable() = %q, want 99.9%% floored success rate", healthOut)
	}

	aliasesOut := plainText(AliasesTable([]Alias{{Name: "smart", Models: []string{"ds/flash", "or/gpt"}}}))
	if !strings.Contains(aliasesOut, "smart") || !strings.Contains(aliasesOut, "└  or/gpt") {
		t.Errorf("AliasesTable() = %q, want tree branch", aliasesOut)
	}

	inPrice := 0.5
	pricesOut := plainText(PricesTable([]PriceEntry{{Model: "ds/flash", Price: provider.Price{Unit: "mtok", In: 1, Out: 2, CacheRead: &inPrice, Currency: "USD"}}}))
	if !strings.Contains(pricesOut, "$0.500") || !strings.Contains(pricesOut, "in") {
		t.Errorf("PricesTable() = %q, want formatted cache read and \"in\" fallback", pricesOut)
	}

	presetsOut := plainText(PresetsView(
		[]vendors.Tile{{Group: vendors.Official, Name: "DeepSeek", Plans: []vendors.Plan{{Preset: "deepseek", Name: "DeepSeek"}}}},
		map[string]map[string]string{
			"deepseek": {"chat": "https://api.deepseek.com"},
			"custom":   {"chat": "https://custom.example.com"},
		},
	))
	if !strings.Contains(presetsOut, "Official") || !strings.Contains(presetsOut, "Other") || !strings.Contains(presetsOut, "custom") {
		t.Errorf("PresetsView() = %q, want Official and Other fallback section", presetsOut)
	}
}

func TestFormatHelpersEdgeCases(t *testing.T) {
	if got := Bytes(1024*1024 - 1); got != "1.0 MB" {
		t.Errorf("Bytes(1MB-1) = %q, want \"1.0 MB\"", got)
	}
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	if got := Countdown(now.Add(2*time.Hour+5*time.Minute), now); got != "2h 5m" {
		t.Errorf("Countdown(2h5m) = %q, want \"2h 5m\"", got)
	}
	if got := FirstLine("hello\r\nworld", 0); got != "" {
		t.Errorf("FirstLine(..., 0) = %q, want \"\"", got)
	}
	if got := FirstLine("hello\r\n", 10); got != "hello" {
		t.Errorf("FirstLine(hello\\r\\n) = %q, want \"hello\"", got)
	}
	if got := Money(provider.Credits, 0.00001); got != "0 credits" {
		t.Errorf("Money(credits, 0.00001) = %q, want \"0 credits\"", got)
	}
	if got := Money("USD", -5); got != "$-5.00" {
		t.Errorf("Money(USD, -5) = %q, want \"$-5.00\"", got)
	}
	if got := Costs(map[string]float64{"GBP": 2, "AUD": 1}); got != "1.00 AUD · 2.00 GBP" {
		t.Errorf("Costs(unknown) = %q, want deterministic \"1.00 AUD · 2.00 GBP\"", got)
	}
	nan := math.NaN()
	if got := plainText(UsageBar(3, &nan, 8)); strings.Contains(got, "│") {
		t.Errorf("UsageBar(3, NaN) = %q, want no pace marker on NaN", got)
	}
	if got := UsageBar(3, new(2.0), 8); !strings.Contains(got, "│") {
		t.Errorf("UsageBar(3, 2) = %q, want pace marker", got)
	}
}
