package client

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/agent"
)

func AgentsTable(visible []agent.Status, installed []InstalledAgent) string {
	rows := [][]string{{muted("agent"), muted("status"), muted("model"), muted("protocol"), muted("applies")}}
	for _, status := range visible {
		statusCell := Muted.Render("off")
		if status.ThroughLoom {
			statusCell = OK.Render("loom")
		} else if status.HasOwnService {
			statusCell = Muted.Render("direct")
		}
		modelCell := agentModelSummary(status)
		applies := "new sessions"
		if status.NeedsRestart {
			applies = "restart"
		}
		rows = append(rows, []string{
			Bold.Render(status.Name) + " " + muted(status.Title),
			statusCell,
			modelCell,
			muted(string(status.Protocol)),
			muted(applies),
		})
	}
	for _, hiddenAgent := range installed {
		if !hiddenAgent.IsHidden {
			continue
		}
		rows = append(rows, []string{
			muted(hiddenAgent.Name + " " + hiddenAgent.Title),
			muted("hidden"),
			muted("—"),
			"",
			"",
		})
	}
	return Table(rows, "")
}

func agentModelSummary(status agent.Status) string {
	if status.ListsLoomModels {
		var parts []string
		if status.ListedModelCount > 0 {
			parts = append(parts, fmt.Sprintf("%s in /model", Plural(status.ListedModelCount, "Loom model")))
		} else {
			parts = append(parts, Muted.Render("only own models in /model"))
		}
		if status.OwnModel != "" {
			parts = append(parts, muted("start: "+status.OwnModel))
		}
		return strings.Join(parts, " ")
	}
	if status.ThroughLoom {
		if len(status.Aliases) == 0 {
			return status.Model
		}
		var overrides []string
		for _, slot := range slices.Sorted(maps.Keys(status.Aliases)) {
			overrides = append(overrides, slot+"="+status.Aliases[slot])
		}
		return status.Model + muted(" ("+strings.Join(overrides, ", ")+")")
	}
	if status.HasOwnService {
		own := status.OwnModel
		if own == "" {
			own = "default model"
		}
		return muted("direct · " + own)
	}
	return muted("—")
}
