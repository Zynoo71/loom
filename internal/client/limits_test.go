package client

import (
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/limits"
)

func TestLimitsViewFormatsAgentsPlansStartedOverAndBalances(t *testing.T) {
	now := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	reply := LimitsReply{
		IsReading: true,
		Limits: []limits.Report{
			{
				Name:      "claude-code",
				Kind:      limits.KindAgent,
				Title:     "Claude Code",
				Plan:      "Ultra",
				CheckedAt: now.Add(-2 * time.Minute),
				Windows: []limits.Window{
					{Minutes: 300, UsedPercent: 75, ResetsAt: now.Add(2*time.Hour + 15*time.Minute)},
					{Minutes: 10080, UsedPercent: 92, ResetsAt: now.Add(-10 * time.Minute)},
				},
			},
			{
				Name:      "antigravity",
				Kind:      limits.KindAgent,
				Title:     "Antigravity",
				CheckedAt: now.Add(-48 * time.Hour),
				Windows: []limits.Window{
					{Minutes: 300, UsedPercent: 25, ResetsAt: now.Add(3 * time.Hour), Group: "Gemini"},
				},
			},
			{
				Name:  "kimi-code",
				Kind:  limits.KindPlan,
				Title: "Kimi Code",
				Windows: []limits.Window{
					{Minutes: 43200, IsCalendarMonth: true, UsedPercent: 40, ResetsAt: now.Add(10 * 24 * time.Hour)},
				},
			},
			{
				Name:  "zhipu-coding",
				Kind:  limits.KindPlan,
				Title: "GLM Coding Plan",
				Error: "the key was turned away",
			},
		},
		Balances: []limits.Report{
			{
				Name:  "deepseek",
				Kind:  limits.KindBalance,
				Title: "DeepSeek",
				Balance: &limits.Balance{
					Currency: "CNY",
					Amount:   50,
					Parts:    []limits.Part{{Name: "topped up", Amount: 40}, {Name: "granted", Amount: 10}},
				},
			},
			{
				Name:  "dreamina",
				Kind:  limits.KindBalance,
				Title: "Dreamina",
				Balance: &limits.Balance{
					Currency: "credits",
					Amount:   120,
				},
			},
		},
	}

	view := plainText(LimitsView(reply, now))
	for _, want := range []string{
		"Coding agents",
		"Claude Code", "Ultra", "5h", "75%", "resets in 2h 15m",
		"Weekly", "0%", "started over",
		"Antigravity", "read 2d ago", "Gemini · 5h", "25%",
		"Coding plans",
		"Kimi Code", "Monthly", "40%",
		"GLM Coding Plan", "the key was turned away",
		"Balances",
		"DeepSeek", "¥50.00", "topped up ¥40.00 · granted ¥10.00",
		"Dreamina", "120 credits",
		"updating in background",
		"│",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("LimitsView = %q, want %q", view, want)
		}
	}
}

func TestLimitsViewErrorAlignmentBalanceSeparatorAndCalendarMonthPace(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	reply := LimitsReply{
		Limits: []limits.Report{
			{
				Name:    "claude-code",
				Kind:    limits.KindAgent,
				Title:   "Claude Code",
				Error:   "Claude Code tells its limits to its statusline, and none has reached Loom yet",
				Windows: nil,
			},
			{
				Name:  "codex",
				Kind:  limits.KindAgent,
				Title: "Codex",
				Windows: []limits.Window{
					{Minutes: 300, UsedPercent: 25, ResetsAt: now.Add(2 * time.Hour)},
				},
			},
			{
				Name:  "kimi-code",
				Kind:  limits.KindPlan,
				Title: "Kimi Code",
				Windows: []limits.Window{
					{IsCalendarMonth: true, UsedPercent: 30, ResetsAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
				},
			},
		},
		Balances: []limits.Report{
			{
				Name:      "deepseek",
				Kind:      limits.KindBalance,
				Title:     "DeepSeek",
				CheckedAt: now.Add(-time.Minute),
				Error:     "the key was turned away",
			},
		},
	}

	view := plainText(LimitsView(reply, now))
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "Codex") && strings.Contains(line, "25%") {
			if strings.Contains(line, strings.Repeat(" ", 20)) {
				t.Errorf("Codex line = %q, want compact percent alignment unaffected by error row", line)
			}
		}
		if strings.Contains(line, "DeepSeek") && strings.Contains(line, "· the key was turned away") {
			t.Errorf("DeepSeek balance line = %q, want no stray leading separator before error", line)
		}
		if strings.Contains(line, "Kimi Code") && !strings.Contains(line, "│") {
			t.Errorf("Kimi Code line = %q, want calendar month pace marker │", line)
		}
	}
}
