package client

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/Zynoo71/loom/internal/provider"
)

var horizontalEighths = []rune(" ▏▎▍▌▋▊▉█")

// The styles use the terminal's own palette, so they read on a light or a dark background alike.
var (
	Bold  = lipgloss.NewStyle().Bold(true)
	Muted = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	OK    = lipgloss.NewStyle().Foreground(lipgloss.Green)
	Bad   = lipgloss.NewStyle().Foreground(lipgloss.Red)
	Warn  = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
	Brand = lipgloss.NewStyle().Foreground(lipgloss.Blue).Bold(true)
	Data  = lipgloss.NewStyle().Foreground(lipgloss.Blue)
)

// Tokens writes a count the way the admin UI does: 950, 12.3k, 4.5M.
func Tokens(count int64) string {
	magnitude := math.Abs(float64(count))
	switch {
	case magnitude >= 1e9:
		return oneDecimalUnlessZero(float64(count)/1e9) + "B"
	case magnitude >= 1e6:
		return oneDecimalUnlessZero(float64(count)/1e6) + "M"
	case magnitude >= 1e3:
		return oneDecimalUnlessZero(float64(count)/1e3) + "k"
	}
	return fmt.Sprint(count)
}

func ThousandsSeparated[Number int | int64](count Number) string {
	digits := fmt.Sprint(count)
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	const groupDigits = 3
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%groupDigits == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(digit)
	}
	return sign + grouped.String()
}

func oneDecimalUnlessZero(number float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", number), ".0")
}

const (
	smallestShownAmount   = 0.0001
	bytesPerKiB           = 1024
	hoursPerDay           = 24
	oneDecimalRoundFactor = 10
)

func Money(currency string, amount float64) string {
	if currency == provider.Credits {
		return fmt.Sprintf("%.0f credits", amount)
	}
	if amount > 0 && amount < smallestShownAmount/2 {
		return "<" + Money(currency, smallestShownAmount)
	}
	decimals := decimalsFor(amount)
	switch currency {
	case "CNY":
		return fmt.Sprintf("¥%.*f", decimals, amount)
	case "USD":
		return fmt.Sprintf("$%.*f", decimals, amount)
	}
	return fmt.Sprintf("%.*f %s", decimals, amount, currency)
}

// A small amount gets more decimals, so it does not read as zero.
func decimalsFor(amount float64) int {
	magnitude := math.Abs(amount)
	switch {
	case magnitude == 0:
		return 2
	case magnitude < 0.01:
		return 4
	case magnitude < 1:
		return 3
	}
	return 2
}

// Costs is every currency spent, main ones first.
func Costs(costByCurrency map[string]float64) string {
	var spentCurrencies []string
	for currency, amount := range costByCurrency {
		if amount != 0 {
			spentCurrencies = append(spentCurrencies, currency)
		}
	}
	rankOf := func(currency string) int {
		if rank := slices.Index(provider.Currencies, currency); rank >= 0 {
			return rank
		}
		return len(provider.Currencies)
	}
	slices.SortFunc(spentCurrencies, func(a, b string) int {
		if rankDiff := rankOf(a) - rankOf(b); rankDiff != 0 {
			return rankDiff
		}
		return cmp.Compare(a, b)
	})
	var amounts []string
	for _, currency := range spentCurrencies {
		amounts = append(amounts, Money(currency, costByCurrency[currency]))
	}
	return strings.Join(amounts, " · ")
}

func Ago(t time.Time) string {
	return AgoAt(t, time.Now())
}

func AgoAt(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	elapsed := now.Sub(t)
	switch {
	case elapsed < time.Minute:
		return "now"
	case elapsed < time.Hour:
		return fmt.Sprintf("%dm ago", int(elapsed.Minutes()))
	case elapsed < hoursPerDay*time.Hour:
		return fmt.Sprintf("%dh ago", int(elapsed.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(elapsed.Hours()/hoursPerDay))
}

func Countdown(until, now time.Time) string {
	remaining := until.Sub(now)
	if remaining <= 0 {
		return "0m"
	}
	if remaining < time.Minute {
		return "<1m"
	}
	totalMinutes := int(remaining.Minutes())
	days := totalMinutes / minutesPerDay
	hours := (totalMinutes % minutesPerDay) / minutesPerHour
	minutes := totalMinutes % minutesPerHour
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

func Bytes(sizeBytes int64) string {
	if sizeBytes < bytesPerKiB {
		return fmt.Sprintf("%d B", sizeBytes)
	}
	value := float64(sizeBytes)
	for _, suffix := range []string{"KB", "MB", "GB", "TB"} {
		value /= float64(bytesPerKiB)
		if math.Round(value*oneDecimalRoundFactor)/oneDecimalRoundFactor < float64(bytesPerKiB) || suffix == "TB" {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%d B", sizeBytes)
}

func UsageBar(usedPercent float64, elapsedPercent *float64, widthCells int) string {
	if widthCells <= 0 {
		return ""
	}
	if math.IsNaN(usedPercent) {
		usedPercent = 0
	}
	clamped := min(maxPercent, max(0, usedPercent))
	fillStyle := Data
	switch {
	case clamped >= limitDangerPercent:
		fillStyle = Bad
	case clamped >= limitWarnPercent:
		fillStyle = Warn
	}
	fullEighths := len(horizontalEighths) - 1
	totalEighths := int(math.Round(clamped / maxPercent * float64(widthCells*fullEighths)))
	if clamped > 0 {
		totalEighths = max(totalEighths, 1)
	}
	paceColumn := -1
	if elapsedPercent != nil && !math.IsNaN(*elapsedPercent) {
		clampedElapsed := min(maxPercent, max(0, *elapsedPercent))
		paceColumn = min(widthCells-1, max(0, int(math.Floor(clampedElapsed/maxPercent*float64(widthCells)))))
	}
	var bar strings.Builder
	for column := range widthCells {
		cellEighths := min(max(totalEighths-column*fullEighths, 0), fullEighths)
		if column == paceColumn {
			paceStyle := Bold
			if cellEighths > 0 {
				paceStyle = fillStyle.Bold(true)
			}
			bar.WriteString(paceStyle.Render("│"))
			continue
		}
		if cellEighths > 0 {
			bar.WriteString(fillStyle.Render(string(horizontalEighths[cellEighths])))
		} else {
			bar.WriteString(Muted.Render("░"))
		}
	}
	return bar.String()
}

func MS(milliseconds int64) string {
	const perSecond = 1000
	switch {
	case milliseconds >= 10*perSecond:
		return fmt.Sprintf("%ds", milliseconds/perSecond)
	case milliseconds >= perSecond:
		return fmt.Sprintf("%.1fs", float64(milliseconds)/perSecond)
	}
	return fmt.Sprintf("%dms", milliseconds)
}

// Clock leaves the date out of a time that is today.
func Clock(t time.Time) string {
	t = t.Local()
	if isToday(t) {
		return t.Format("15:04:05")
	}
	return t.Format("01-02 15:04")
}

func isToday(t time.Time) bool {
	year, month, day := t.Date()
	now := time.Now()
	return now.Year() == year && now.Month() == month && now.Day() == day
}

func HealthLabel(health string) (string, lipgloss.Style) {
	switch health {
	case healthOK:
		return "ok", OK
	case healthFailing:
		return "failing", Bad
	case healthNoKey:
		return "key not set", Warn
	case healthNoCLI:
		return "cli not found", Warn
	}
	return "no calls yet", Muted
}

// Loom records a caller that hung up with nginx's status for it, which is not a caller's mistake.
const statusCallerGone = 499

func Status(code int) string {
	text := fmt.Sprint(code)
	switch {
	case code < http.StatusMultipleChoices:
		return OK.Render(text)
	case code < http.StatusInternalServerError && code != statusCallerGone:
		return Warn.Render(text)
	}
	return Bad.Render(text)
}

const columnGap = 2

type Alignment int

const (
	AlignLeft Alignment = iota
	AlignRight
)

func Table(rows [][]string, indent string) string { return AlignedTable(rows, indent, nil) }

// AlignedTable pads by display width, so styled text and CJK both count right; a row of one cell spans the table.
func AlignedTable(rows [][]string, indent string, alignments []Alignment) string {
	var columnWidths []int
	for _, row := range rows {
		if len(row) == 1 {
			continue
		}
		for column, cell := range row {
			if column >= len(columnWidths) {
				columnWidths = append(columnWidths, 0)
			}
			columnWidths[column] = max(columnWidths[column], lipgloss.Width(cell))
		}
	}
	isRightAligned := func(column int) bool { return column < len(alignments) && alignments[column] == AlignRight }
	var table strings.Builder
	for _, row := range rows {
		row = withoutTrailingEmptyCells(row)
		switch len(row) {
		case 0:
			table.WriteString("\n")
			continue
		case 1:
			table.WriteString(indent + row[0] + "\n")
			continue
		}
		table.WriteString(indent)
		for column, cell := range row {
			padding := strings.Repeat(" ", columnWidths[column]-lipgloss.Width(cell))
			isLastCell := column == len(row)-1
			switch {
			case isRightAligned(column):
				table.WriteString(padding + cell)
			case isLastCell:
				table.WriteString(cell)
			default:
				table.WriteString(cell + padding)
			}
			if !isLastCell {
				table.WriteString(strings.Repeat(" ", columnGap))
			}
		}
		table.WriteString("\n")
	}
	return table.String()
}

// Without them the last cell with text is the row's last, and gets no padding after it.
func withoutTrailingEmptyCells(row []string) []string {
	for len(row) > 0 && lipgloss.Width(row[len(row)-1]) == 0 {
		row = row[:len(row)-1]
	}
	return row
}
