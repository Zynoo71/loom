package limits

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
)

// readAntigravity reads the Antigravity CLI's limits from `agy -p /usage --output-format json`, which answers with
// the Google login agy keeps and refreshes itself, and runs no model.
func readAntigravity(ctx context.Context, agent known.Agent) (string, []Window, error) {
	usageJSON, err := exec.CommandContext(ctx, agent.Command, "-p", "/usage", "--output-format", "json").Output()
	if err != nil {
		return "", nil, fmt.Errorf("%s: %v", agent.Title, err)
	}
	return parseAntigravity(usageJSON)
}

var minutesByAntigravityWindow = map[string]int{"5h": fiveHourMinutes, "weekly": weekMinutes}

// parseAntigravity reads agy's /usage: a group of models for each set of limits (Gemini, Claude and GPT), each
// with a 5-hour and a weekly one, as shares left. It tells no tier.
func parseAntigravity(usageJSON []byte) (string, []Window, error) {
	var answer struct {
		Status   string `json:"status"`
		Response string `json:"response"`
		Command  struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						Window            string    `json:"window"`
						Disabled          bool      `json:"disabled"`
						RemainingFraction float64   `json:"remaining_fraction"`
						ResetTime         time.Time `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(usageJSON, &answer); err != nil {
		return "", nil, fmt.Errorf("Antigravity answered something else: %v", err)
	}
	windows := []Window{}
	for _, group := range answer.Command.Data.Groups {
		groupName := strings.TrimSuffix(strings.TrimSuffix(group.Name, " Models"), " models")
		var groupWindows []Window
		for _, bucket := range group.Buckets {
			if minutes := minutesByAntigravityWindow[bucket.Window]; minutes > 0 {
				usedPercent := (1 - bucket.RemainingFraction) * 100
				groupWindows = append(groupWindows, Window{
					Minutes:     minutes,
					UsedPercent: usedPercent,
					ResetsAt:    bucket.ResetTime,
					Group:       groupName,
					Paused:      bucket.Disabled,
				})
			}
		}
		resumePausedWindowsWithLongest(groupWindows)
		// The shortest first, as on every other plan: agy tells the weekly one first.
		slices.SortFunc(groupWindows, func(a, b Window) int { return a.Minutes - b.Minutes })
		windows = append(windows, groupWindows...)
	}
	if len(windows) == 0 && answer.Status != "SUCCESS" && answer.Response != "" {
		return "", nil, fmt.Errorf("Antigravity: %s", strings.TrimSpace(answer.Response))
	}
	return "", windows, nil
}

// agy pauses the 5-hour window while the weekly one is spent; it starts again when that one resets.
func resumePausedWindowsWithLongest(groupWindows []Window) {
	var longest *Window
	for i := range groupWindows {
		if !groupWindows[i].ResetsAt.IsZero() && (longest == nil || groupWindows[i].Minutes > longest.Minutes) {
			longest = &groupWindows[i]
		}
	}
	if longest == nil {
		return
	}
	for i := range groupWindows {
		if groupWindows[i].Paused && groupWindows[i].ResetsAt.IsZero() {
			groupWindows[i].ResetsAt = longest.ResetsAt
		}
	}
}
