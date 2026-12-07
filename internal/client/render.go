package client

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

var (
	bold  = Bold.Render
	muted = Muted.Render
)

const (
	healthRowErrorRunes      = 70
	providerDetailErrorRunes = 90
	callRowNoteRunes         = 50
	percentTenthsScale       = 1000
	tenthsPerPercent         = 10
)

func TotalsLine(totals store.Totals) string {
	parts := []string{}
	if costs := Costs(totals.Cost); costs != "" {
		parts = append(parts, bold(costs))
	}
	parts = append(parts, Plural(totals.Calls, "call"), Tokens(totals.In+totals.Out)+" tokens")
	if totals.Errors > 0 {
		parts = append(parts, Bad.Render(fmt.Sprintf("%d failed", totals.Errors)))
	}
	if totals.Unpriced > 0 {
		parts = append(parts, muted(fmt.Sprintf("%d unpriced", totals.Unpriced)))
	}
	return strings.Join(parts, muted(" · "))
}

func HealthTable(providers []Provider, indent string) string {
	var rows [][]string
	for _, p := range providers {
		label, style := HealthLabel(p.Health())
		last24hCounts := ""
		if p.Calls24h > 0 {
			last24hCounts = fmt.Sprintf("24h %s, %d failed", Plural(int(p.Calls24h), "call"), p.Errors24h)
		}
		if speed := speedText(p); speed != "" {
			if last24hCounts != "" {
				last24hCounts += " · "
			}
			last24hCounts += speed
		}
		rows = append(rows, []string{style.Render("●"), p.ID, style.Render(label), muted(last24hCounts), muted(healthDetail(p))})
	}
	return Table(rows, indent)
}

func HealthDetailTable(providers []Provider) string {
	rows := [][]string{{"", muted("provider"), muted("health"), muted("success"), muted("24h"), muted("ttfb"), muted("output"), muted("last ok"), muted("detail")}}
	for _, p := range providers {
		label, style := HealthLabel(p.Health())
		success := muted("—")
		calls := muted("0")
		if p.Calls24h > 0 {
			success = successRateText(p.Calls24h, p.Errors24h)
			calls = ThousandsSeparated(p.Calls24h)
			if p.Errors24h > 0 {
				calls += "/" + Bad.Render(ThousandsSeparated(p.Errors24h)+" err")
			}
		}
		ttfb := muted("—")
		if p.MedianTTFBMS > 0 {
			ttfb = MS(p.MedianTTFBMS)
		}
		output := muted("—")
		if p.MedianOutputTokensPerSecond > 0 {
			output = fmt.Sprintf("%.0f t/s", p.MedianOutputTokensPerSecond)
		}
		lastOK := muted("—")
		if !p.LastOK.IsZero() {
			lastOK = Ago(p.LastOK)
		}
		detailParts := coolingKeyNotes(p)
		if detail := healthDetail(p); detail != "" && p.Health() != healthOK {
			detailParts = append(detailParts, detail)
		}
		rows = append(rows, []string{
			style.Render("●"),
			bold(p.ID),
			style.Render(label),
			success,
			calls,
			ttfb,
			output,
			lastOK,
			muted(strings.Join(detailParts, " · ")),
		})
	}
	return AlignedTable(rows, "", []Alignment{AlignLeft, AlignLeft, AlignLeft, AlignRight, AlignRight, AlignRight, AlignRight, AlignRight, AlignLeft})
}

func successRateText(calls, errors int64) string {
	if errors == 0 {
		return OK.Render("100%")
	}
	successPercent := math.Floor(float64(calls-errors)/float64(calls)*percentTenthsScale) / tenthsPerPercent
	return fmt.Sprintf("%g%%", successPercent)
}

func speedText(p Provider) string {
	var parts []string
	if p.MedianTTFBMS > 0 {
		parts = append(parts, "ttfb "+MS(p.MedianTTFBMS))
	}
	if p.MedianOutputTokensPerSecond > 0 {
		parts = append(parts, fmt.Sprintf("%.0f t/s", p.MedianOutputTokensPerSecond))
	}
	return strings.Join(parts, " · ")
}

func coolingKeyNotes(p Provider) []string {
	var notes []string
	for _, key := range p.Keys {
		if key.IsCooling {
			label := key.Note
			if label == "" {
				label = key.Env
			}
			notes = append(notes, label+" resting")
		}
	}
	return notes
}

func healthDetail(p Provider) string {
	switch p.Health() {
	case healthOK:
		return "last ok " + Ago(p.LastOK)
	case healthFailing:
		return Ago(p.LastFail) + ": " + FirstLine(p.LastError, healthRowErrorRunes)
	case healthNoKey:
		return "set its key"
	case healthNoCLI:
		return "set its cli to the full path: which " + p.Bases[string(provider.Dreamina)]
	}
	return ""
}

func ProvidersTable(providers []Provider) string {
	rows := [][]string{{muted("id"), muted("protocols"), muted("key"), muted("models"), muted("health")}}
	for _, p := range providers {
		label, style := HealthLabel(p.Health())
		rows = append(rows, []string{bold(p.ID), strings.Join(p.Protocols, ","), KeyText(p), strconv.Itoa(p.ModelCount), style.Render(label)})
	}
	return Table(rows, "")
}

// KeyText is where a provider's first key comes from, never the key itself, and how many more it has.
func KeyText(p Provider) string {
	if len(p.Keys) == 0 {
		return muted("none")
	}
	text := sourceAndHint(p.Keys[0])
	if len(p.Keys) > 1 {
		text += muted(fmt.Sprintf(" +%d", len(p.Keys)-1))
	}
	return text
}

func sourceAndHint(key Key) string {
	text := key.Hint
	switch {
	case key.Source == config.KeyUnset:
		return Warn.Render("not set")
	case key.Source == config.KeyProcess:
		text += muted(" (environment)")
	}
	if key.IsCooling {
		text += Warn.Render(" resting")
	}
	return text
}

// ProviderDetail lists the models as providers.json names them.
func ProviderDetail(p Provider, providerConfig Object) string {
	rows := [][]string{}
	for _, protocol := range p.Protocols {
		rows = append(rows, []string{muted(protocol), p.Bases[protocol]})
	}
	if len(p.Serves) > len(p.Protocols) {
		rows = append(rows, []string{muted("serves"), strings.Join(p.Serves, ", ")})
	}
	if preset := providerConfig.String("preset"); preset != "" {
		rows = append(rows, []string{muted("preset"), preset})
	}
	if resource := providerConfig.String("resource"); resource != "" {
		rows = append(rows, []string{muted("resource"), resource})
	}
	for i, key := range p.Keys {
		label := "key"
		if len(p.Keys) > 1 {
			label = fmt.Sprintf("key %d", i+1)
		}
		name := key.Env
		if key.Note != "" {
			name = key.Note + muted(" "+key.Env)
		}
		rows = append(rows, []string{muted(label), name + "  " + sourceAndHint(key)})
	}
	label, style := HealthLabel(p.Health())
	health := style.Render(label)
	if p.Calls24h > 0 {
		health += muted(fmt.Sprintf(" · 24h: %s, %d failed", Plural(int(p.Calls24h), "call"), p.Errors24h))
	}
	rows = append(rows, []string{muted("health"), health})
	if speed := speedText(p); speed != "" {
		rows = append(rows, []string{muted("speed"), speed})
	}
	if p.LastError != "" {
		rows = append(rows, []string{muted("last error"), Ago(p.LastFail) + ": " + FirstLine(p.LastError, providerDetailErrorRunes)})
	}
	for _, listField := range []string{"rejects", "forward_headers"} {
		if raw := providerConfig.Get(listField); raw != nil {
			var values []string
			if json.Unmarshal(raw, &values) == nil && len(values) > 0 {
				rows = append(rows, []string{muted(listField), strings.Join(values, ", ")})
			}
		}
	}
	if raw := providerConfig.Get("headers"); raw != nil {
		var headers map[string]string
		if json.Unmarshal(raw, &headers) == nil && len(headers) > 0 {
			var pairs []string
			for _, name := range slices.Sorted(maps.Keys(headers)) {
				pairs = append(pairs, name+"="+headers[name])
			}
			rows = append(rows, []string{muted("headers"), strings.Join(pairs, ", ")})
		}
	}

	var detail strings.Builder
	detail.WriteString(bold(p.ID) + " " + muted(p.Name) + "\n")
	detail.WriteString(Table(rows, "  "))
	detail.WriteString("\n")
	detail.WriteString(ModelRows(Models(providerConfig), "  "))
	return detail.String()
}

func ModelRows(models []Model, indent string) string {
	rows := [][]string{}
	for _, model := range models {
		upstreamName := ""
		if model.Upstream != "" && model.Upstream != model.ID {
			upstreamName = muted("→ " + model.Upstream)
		}
		rows = append(rows, []string{model.ID, upstreamName, muted(model.Kind)})
	}
	return Table(rows, indent)
}

func CallsTable(calls []Call) string {
	rows := [][]string{{muted("id"), muted("time"), muted("model"), muted("client"), muted("status"), muted("took"), muted("in → out"), muted("cost"), ""}}
	for _, call := range calls {
		rows = append(rows, callTableRow(call))
	}
	return Table(rows, "")
}

func CallLine(call Call) string {
	return strings.TrimRight(Table([][]string{callTableRow(call)}, ""), "\n")
}

func callTableRow(call Call) []string {
	cost := ""
	if call.Priced {
		cost = Money(call.Currency, call.Cost)
	}
	tokens := ""
	if call.Usage.In+call.Usage.Out > 0 {
		tokens = Tokens(call.Usage.In) + " → " + Tokens(call.Usage.Out)
	}
	note := FirstLine(call.Error, callRowNoteRunes)
	if note == "" {
		note = FirstLine(call.Notice, callRowNoteRunes)
	}
	return []string{muted(strconv.FormatInt(call.ID, 10)), Clock(call.Time), call.Model, muted(call.Client), Status(call.Status), MS(call.MS), tokens, cost, muted(note)}
}

func CallDetail(call Call) string {
	route := call.Provider + " · " + call.UpstreamModel + " · " + call.CallerProtocol
	if call.UpstreamProtocol != call.CallerProtocol {
		route += " → " + call.UpstreamProtocol
	}
	if call.Stream {
		route += " · stream"
	}
	caller := call.Client
	if call.UserAgent != "" {
		caller += muted(" · " + call.UserAgent)
	}
	rows := [][]string{
		{muted("upstream"), route},
		{muted("client"), caller},
	}
	if call.KeyEnv != "" {
		rows = append(rows, []string{muted("key"), call.KeyEnv})
	}
	rows = append(rows,
		[]string{muted("took"), MS(call.MS) + muted(", first byte "+MS(call.TTFBMS))},
		[]string{muted("tokens"), fmt.Sprintf("in %s  out %s  cache read %s  cache write %s  reasoning %s",
			Tokens(call.Usage.In), Tokens(call.Usage.Out), Tokens(call.Usage.CacheRead), Tokens(call.Usage.CacheWrite), Tokens(call.Usage.Reasoning))},
	)
	if call.Priced {
		rows = append(rows, []string{muted("cost"), Money(call.Currency, call.Cost)})
	}
	for _, optional := range []struct{ label, text string }{{"task", call.TaskID}, {"notice", call.Notice}, {"error", call.Error}} {
		if optional.text != "" {
			rows = append(rows, []string{muted(optional.label), optional.text})
		}
	}

	var detail strings.Builder
	detail.WriteString(bold(fmt.Sprintf("call %d", call.ID)) + " " + call.Model + " " + Status(call.Status) + " " + muted(call.Time.Local().Format("2006-01-02 15:04:05")) + "\n")
	detail.WriteString(Table(rows, "  "))
	for _, recorded := range []struct {
		label string
		body  *string
	}{{"request", call.RequestBody}, {"response", call.ResponseBody}} {
		detail.WriteString("\n" + muted(recorded.label) + "\n")
		if recorded.body == nil || *recorded.body == "" {
			detail.WriteString(muted("  (not recorded)") + "\n")
			continue
		}
		detail.WriteString(FormatRecordedBody(*recorded.body) + "\n")
	}
	return detail.String()
}

func FormatRecordedBody(body string) string {
	return indentedIfJSON(body)
}

func AliasesTable(aliases []Alias) string {
	if len(aliases) == 0 {
		return ""
	}
	rows := [][]string{{muted("alias"), "", muted("targets")}}
	for _, alias := range aliases {
		if len(alias.Models) == 0 {
			continue
		}
		rows = append(rows, []string{bold(alias.Name), muted("→"), alias.Models[0]})
		for i, fallback := range alias.Models[1:] {
			branch := "├"
			if i == len(alias.Models)-2 {
				branch = "└"
			}
			rows = append(rows, []string{"", muted(branch), fallback})
		}
	}
	return Table(rows, "")
}

func PricesTable(entries []PriceEntry) string {
	if len(entries) == 0 {
		return ""
	}
	rows := [][]string{{muted("model"), muted("in"), muted("out"), muted("cache read"), muted("cache write"), muted("unit")}}
	for _, entry := range entries {
		cacheRead := muted("in")
		if entry.Price.CacheRead != nil {
			cacheRead = Money(entry.Price.Currency, *entry.Price.CacheRead)
		}
		cacheWrite := muted("in")
		if entry.Price.CacheWrite != nil {
			cacheWrite = Money(entry.Price.Currency, *entry.Price.CacheWrite)
		}
		rows = append(rows, []string{
			bold(entry.Model),
			Money(entry.Price.Currency, entry.Price.In),
			Money(entry.Price.Currency, entry.Price.Out),
			cacheRead,
			cacheWrite,
			muted(entry.Price.Currency + " / " + entry.Price.Unit),
		})
	}
	return AlignedTable(rows, "", []Alignment{AlignLeft, AlignRight, AlignRight, AlignRight, AlignRight, AlignLeft})
}

func PresetsView(tiles []vendors.Tile, basesByPreset map[string]map[string]string) string {
	if len(tiles) == 0 {
		return PresetsTable(basesByPreset)
	}
	groupHeadings := []struct {
		group vendors.Group
		title string
	}{
		{vendors.Official, "Official"},
		{vendors.Relay, "Relays"},
		{vendors.Local, "Local"},
	}
	coveredPresets := map[string]bool{}
	var out strings.Builder
	writeSection := func(title string, rows [][]string) {
		if len(rows) == 0 {
			return
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(bold(title) + "\n")
		out.WriteString(Table(rows, "  "))
	}
	for _, heading := range groupHeadings {
		var rows [][]string
		for _, tile := range tiles {
			if tile.Group != heading.group {
				continue
			}
			for _, plan := range tile.Plans {
				coveredPresets[plan.Preset] = true
				coveredPresets[plan.Preset+provider.GlobalSuffix] = true
				presetLabel := bold(plan.Preset)
				if _, hasGlobal := basesByPreset[plan.Preset+provider.GlobalSuffix]; hasGlobal {
					presetLabel += muted(", -global")
				}
				nameText := plan.Name
				if tile.Subtitle != "" && plan.Name == tile.Name {
					nameText += " " + muted("("+tile.Subtitle+")")
				}
				var notes []string
				if plan.Resource != "" {
					notes = append(notes, "resource="+plan.Resource)
				}
				if plan.Note != "" {
					notes = append(notes, plan.Note)
				}
				rows = append(rows, []string{presetLabel, nameText, formatPresetBases(basesByPreset[plan.Preset]), muted(strings.Join(notes, " · "))})
			}
		}
		writeSection(heading.title, rows)
	}
	var otherRows [][]string
	for _, name := range slices.Sorted(maps.Keys(basesByPreset)) {
		if coveredPresets[name] {
			continue
		}
		otherRows = append(otherRows, []string{bold(name), "", formatPresetBases(basesByPreset[name]), ""})
	}
	writeSection("Other", otherRows)
	return out.String()
}

// A body that is not JSON (an SSE stream) is shown as it is.
func indentedIfJSON(body string) string {
	var indented bytes.Buffer
	if json.Indent(&indented, []byte(body), "", "  ") == nil {
		return indented.String()
	}
	return strings.TrimRight(body, "\n")
}

func Plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return ThousandsSeparated(count) + " " + noun + "s"
}

func FirstLine(text string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	firstLine, _, _ := strings.Cut(text, "\n")
	firstLine = strings.TrimRight(firstLine, "\r")
	if runes := []rune(firstLine); len(runes) > maxRunes {
		if maxRunes == 1 {
			return "…"
		}
		return string(runes[:maxRunes-1]) + "…"
	}
	return firstLine
}

func PresetsTable(basesByPreset map[string]map[string]string) string {
	rows := [][]string{}
	for _, name := range slices.Sorted(maps.Keys(basesByPreset)) {
		rows = append(rows, []string{bold(name), formatPresetBases(basesByPreset[name])})
	}
	return Table(rows, "")
}

func formatPresetBases(basesByProtocol map[string]string) string {
	var bases []string
	for _, protocol := range slices.Sorted(maps.Keys(basesByProtocol)) {
		bases = append(bases, muted(protocol+" ")+basesByProtocol[protocol])
	}
	return strings.Join(bases, "  ")
}

const apiKeyRandomBytes = 16

// NewAPIKey makes a key for Loom the way the admin UI does: sk-loom- and 128 random bits in hex.
func NewAPIKey() string {
	random := make([]byte, apiKeyRandomBytes)
	_, _ = rand.Read(random)
	return "sk-loom-" + hex.EncodeToString(random)
}
