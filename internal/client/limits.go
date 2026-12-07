package client

import (
	"fmt"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/limits"
)

const (
	limitsBarCells        = 16
	staleReadingAge       = 24 * time.Hour
	minutesPerHour        = 60
	minutesPerDay         = 24 * 60
	minutesPerWeek        = 7 * minutesPerDay
	minutesPer30Days      = 30 * minutesPerDay
	fiveHourWindowMinutes = 5 * minutesPerHour
	limitWarnPercent      = 70
	limitDangerPercent    = 90
	maxPercent            = 100
)

func LimitsView(reply LimitsReply, now time.Time) string {
	if len(reply.Limits) == 0 && len(reply.Balances) == 0 {
		return Muted.Render("no limits or balances configured") + "\n"
	}
	var agents, plans []limits.Report
	for _, report := range reply.Limits {
		if report.Kind == limits.KindPlan {
			plans = append(plans, report)
		} else {
			agents = append(agents, report)
		}
	}
	var out strings.Builder
	writeLimitSection(&out, "Coding agents", agents, now)
	writeLimitSection(&out, "Coding plans", plans, now)
	writeBalancesSection(&out, reply.Balances, now)
	if reply.IsReading {
		out.WriteString("\n" + Muted.Render("updating in background · run with --wait or --fresh for latest") + "\n")
	}
	return out.String()
}

func writeLimitSection(out *strings.Builder, heading string, reports []limits.Report, now time.Time) {
	if len(reports) == 0 {
		return
	}
	if out.Len() > 0 {
		out.WriteByte('\n')
	}
	out.WriteString(Bold.Render(heading) + "\n")
	var rows [][]string
	for _, report := range reports {
		title := report.Title
		if title == "" {
			title = report.Name
		}
		headerParts := []string{Bold.Render(title)}
		if report.Plan != "" {
			headerParts = append(headerParts, Muted.Render(report.Plan))
		}
		if !report.CheckedAt.IsZero() && now.Sub(report.CheckedAt) > staleReadingAge {
			headerParts = append(headerParts, Muted.Render("read "+AgoAt(report.CheckedAt, now)))
		}
		if len(report.Windows) == 0 {
			status := Muted.Render("reading…")
			if report.Error != "" {
				status = Bad.Render(report.Error)
			}
			rows = append(rows, []string{strings.Join(headerParts, " ") + "  " + status})
			continue
		}
		for i, window := range report.Windows {
			lead := ""
			if i == 0 {
				lead = strings.Join(headerParts, " ")
			}
			rows = append(rows, windowRow(lead, window, now))
		}
		if report.Error != "" {
			rows = append(rows, []string{Bad.Render("  " + report.Error)})
		}
	}
	out.WriteString(AlignedTable(rows, "  ", []Alignment{AlignLeft, AlignLeft, AlignRight, AlignLeft, AlignLeft}))
}

func windowRow(lead string, window limits.Window, now time.Time) []string {
	hasStartedOver := !window.ResetsAt.IsZero() && !window.ResetsAt.After(now)
	usedPercent := min(maxPercent, max(0, window.UsedPercent))
	if hasStartedOver {
		usedPercent = 0
	}
	var elapsed *float64
	if !hasStartedOver && !window.ResetsAt.IsZero() {
		if window.IsCalendarMonth {
			start := window.ResetsAt.AddDate(0, -1, 0)
			if span := window.ResetsAt.Sub(start); span > 0 {
				elapsedPercent := min(maxPercent, max(0, now.Sub(start).Seconds()/span.Seconds()*maxPercent))
				elapsed = &elapsedPercent
			}
		} else if window.Minutes > 0 {
			elapsedPercent := min(maxPercent, max(0, maxPercent-window.ResetsAt.Sub(now).Minutes()/float64(window.Minutes)*maxPercent))
			elapsed = &elapsedPercent
		}
	}
	percentText := fmt.Sprintf("%.0f%%", usedPercent)
	switch {
	case usedPercent >= limitDangerPercent:
		percentText = Bad.Render(percentText)
	case usedPercent >= limitWarnPercent:
		percentText = Warn.Render(percentText)
	default:
		percentText = Bold.Render(percentText)
	}
	resetText := ""
	switch {
	case hasStartedOver:
		resetText = Muted.Render("started over")
	case !window.ResetsAt.IsZero():
		resetText = Muted.Render("resets in " + Countdown(window.ResetsAt, now))
	}
	return []string{lead, Muted.Render(windowLabel(window)), percentText, UsageBar(usedPercent, elapsed, limitsBarCells), resetText}
}

func windowLabel(window limits.Window) string {
	var base string
	switch {
	case window.IsCalendarMonth:
		base = "Monthly"
	case window.Minutes == fiveHourWindowMinutes:
		base = "5h"
	case window.Minutes == minutesPerWeek:
		base = "Weekly"
	case window.Minutes == minutesPer30Days:
		base = "30d"
	case window.Minutes > 0 && window.Minutes%minutesPerDay == 0:
		base = fmt.Sprintf("%dd", window.Minutes/minutesPerDay)
	case window.Minutes > 0 && window.Minutes%minutesPerHour == 0:
		base = fmt.Sprintf("%dh", window.Minutes/minutesPerHour)
	default:
		base = fmt.Sprintf("%dm", window.Minutes)
	}
	if window.Group != "" {
		return window.Group + " · " + base
	}
	return base
}

func writeBalancesSection(out *strings.Builder, balances []limits.Report, now time.Time) {
	if len(balances) == 0 {
		return
	}
	if out.Len() > 0 {
		out.WriteByte('\n')
	}
	out.WriteString(Bold.Render("Balances") + "\n")
	var rows [][]string
	for _, balanceReport := range balances {
		title := balanceReport.Title
		if title == "" {
			title = balanceReport.Name
		}
		amountText := Muted.Render("—")
		var detailParts []string
		if balanceReport.Balance != nil {
			amountText = Bold.Render(Money(balanceReport.Balance.Currency, balanceReport.Balance.Amount))
			for _, part := range balanceReport.Balance.Parts {
				detailParts = append(detailParts, fmt.Sprintf("%s %s", part.Name, Money(balanceReport.Balance.Currency, part.Amount)))
			}
		}
		if !balanceReport.CheckedAt.IsZero() && now.Sub(balanceReport.CheckedAt) > staleReadingAge {
			detailParts = append(detailParts, "read "+AgoAt(balanceReport.CheckedAt, now))
		}
		var detailText string
		if len(detailParts) > 0 {
			detailText = Muted.Render(strings.Join(detailParts, " · "))
		}
		if balanceReport.Error != "" {
			if detailText != "" {
				detailText += Muted.Render(" · ")
			}
			detailText += Bad.Render(balanceReport.Error)
		}
		rows = append(rows, []string{Bold.Render(title), amountText, detailText})
	}
	out.WriteString(AlignedTable(rows, "  ", []Alignment{AlignLeft, AlignRight, AlignLeft}))
}
