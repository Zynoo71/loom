package limits

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
)

// Claude Code tells its limits to its statusline alone: after each answer it hands the statusline command a
// rate_limits member (documented), and the statusline passes it on to Loom (Reader.TakeClaudeStatusline), as Orca's
// does. The endpoint its /usage asks is undocumented, and once it turns a login away it keeps doing so for hours. The
// plan name comes from the login Claude Code keeps: in the Keychain on macOS, else in .credentials.json.

type claudeLogin struct {
	AccessToken      string `json:"accessToken"`
	SubscriptionType string `json:"subscriptionType"` // max, pro
	RateLimitTier    string `json:"rateLimitTier"`    // default_claude_max_20x
}

func readClaude(ctx context.Context, agent known.Agent) (string, []Window, error) {
	login, err := readClaudeLogin(ctx, agent.Dir())
	if err != nil {
		return "", nil, err
	}
	// No windows: they are not read but pushed (Reader.TakeClaudeStatusline).
	return claudePlan(login), nil, nil
}

// readClaudeLogin is Claude Code's claude.ai login; errNoPlan when it has none: signed in with an API key, or set to
// another provider's API, it has no Claude limits to show, so it gets no row. One signed in by CLAUDE_CODE_OAUTH_TOKEN
// (claude setup-token) keeps no login here either: it gets its row, without a plan name, once its statusline has
// passed limits on.
func readClaudeLogin(ctx context.Context, dir string) (claudeLogin, error) {
	var credentials []byte
	if runtime.GOOS == "darwin" {
		credentials, _ = exec.CommandContext(ctx, "security", "find-generic-password", "-s", "Claude Code-credentials", "-w").Output()
	}
	if len(credentials) == 0 {
		credentials, _ = os.ReadFile(filepath.Join(dir, ".credentials.json"))
	}
	var parsed struct {
		OAuth claudeLogin `json:"claudeAiOauth"`
	}
	if json.Unmarshal(credentials, &parsed) != nil || parsed.OAuth.AccessToken == "" {
		return claudeLogin{}, errNoPlan
	}
	return parsed.OAuth, nil
}

// The login still calls Ultra max, on the 20x tier (default_claude_max_20x); Max is default_claude_max_5x.
func claudePlan(login claudeLogin) string {
	if login.SubscriptionType == "max" && strings.HasSuffix(login.RateLimitTier, "_20x") {
		return "Ultra"
	}
	return capitalized(login.SubscriptionType)
}

// parseStatusline reads the rate_limits of Claude Code's statusline input: the session (five hours) and the
// week, each there only while it runs. None when there is no rate_limits (signed in with an API key, or on a
// Loom model).
func parseStatusline(statuslineInput []byte) ([]Window, error) {
	type rateLimit struct {
		UsedPercentage      float64 `json:"used_percentage"`
		ResetsAtUnixSeconds int64   `json:"resets_at"`
	}
	var parsed struct {
		RateLimits struct {
			FiveHour *rateLimit `json:"five_hour"`
			SevenDay *rateLimit `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if err := json.Unmarshal(statuslineInput, &parsed); err != nil {
		return nil, fmt.Errorf("not Claude Code's statusline input: %v", err)
	}
	windows := []Window{}
	appendWindow := func(minutes int, limit *rateLimit) {
		if limit != nil {
			windows = append(windows, Window{Minutes: minutes, UsedPercent: limit.UsedPercentage, ResetsAt: time.Unix(limit.ResetsAtUnixSeconds, 0)})
		}
	}
	appendWindow(fiveHourMinutes, parsed.RateLimits.FiveHour)
	appendWindow(weekMinutes, parsed.RateLimits.SevenDay)
	return windows, nil
}

// The statusline passes its input on as it got it. One without limits leaves the last ones as they are; they are
// written to the file when they change.
func (r *Reader) TakeClaudeStatusline(statuslineInput []byte) error {
	windows, err := parseStatusline(statuslineInput)
	if err != nil || len(windows) == 0 {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadOnceLocked()
	claude := known.ClaudeCode
	entry := r.lastEntryByKey[claude.Name]
	haveWindowsChanged := !slices.Equal(entry.Windows, windows)
	entry.Name, entry.Kind, entry.Title = claude.Name, KindAgent, claude.Title
	entry.Windows, entry.CheckedAt, entry.Error = windows, time.Now(), ""
	// It has limits, so it is on a plan, though Loom may have found no login (readClaudeLogin).
	entry.HasNoPlan = false
	r.lastEntryByKey[claude.Name] = entry
	if haveWindowsChanged {
		r.saveLocked()
	}
	return nil
}
