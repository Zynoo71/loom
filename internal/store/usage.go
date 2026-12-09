package store

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

type Period string

const (
	Today Period = "today"
	Week  Period = "7d"
	Month Period = "30d"
)

var Periods = []Period{Today, Week, Month}

const (
	daysInWeekPeriod    = 7
	daysInMonthPeriod   = 30
	hoursInDay          = 24
	todayGridRows       = 7
	todayPMRowOffset    = 4
	hoursPerHalfDay     = 12
	minutesPerTodayCell = 20

	PayAsYouGoBilling = "pay-as-you-go"
	PlanBilling       = "plan"

	bucketHour = "hour"
	bucketDay  = "day"
)

// Totals keeps Cost per currency: vendors bill in different currencies and nothing is converted.
type Totals struct {
	Calls      int                `json:"calls"`
	Errors     int                `json:"errors"`
	In         int64              `json:"in"`
	Out        int64              `json:"out"`
	CacheRead  int64              `json:"cache_read"`
	CacheWrite int64              `json:"cache_write"`
	Reasoning  int64              `json:"reasoning"`
	Cost       map[string]float64 `json:"cost"`     // currency → amount
	Unpriced   int                `json:"unpriced"` // successful calls with no known price
}

func newTotals() Totals { return Totals{Cost: map[string]float64{}} }

func (t *Totals) add(call callRow) {
	t.Calls++
	if call.isError() {
		t.Errors++
		return
	}
	t.In += call.in
	t.Out += call.out
	t.CacheRead += call.cacheRead
	t.CacheWrite += call.cacheWrite
	t.Reasoning += call.reasoning
	if call.priced {
		t.Cost[call.currency] += call.cost
	} else {
		t.Unpriced++
	}
}

func (t *Totals) Merge(other Totals) {
	t.Calls += other.Calls
	t.Errors += other.Errors
	t.In += other.In
	t.Out += other.Out
	t.CacheRead += other.CacheRead
	t.CacheWrite += other.CacheWrite
	t.Reasoning += other.Reasoning
	t.Unpriced += other.Unpriced
	for currency, amount := range other.Cost {
		t.Cost[currency] += amount
	}
}

// Group is the totals of one model, provider, client or way of billing.
type Group struct {
	Name     string `json:"name"`
	Provider string `json:"provider,omitempty"` // set when grouping by model
	Agent    string `json:"agent,omitempty"`    // set when grouping by client, and the client is a known agent
	Logo     string `json:"logo,omitempty"`     // the client's (ClientLogo)
	Totals
	Models []Group    `json:"models,omitempty"` // a direct agent's (package direct), the dearest first
	Series []Totals   `json:"series,omitempty"` // a direct agent's, in the report's series' buckets
	Hours  [][]Totals `json:"hours,omitempty"`
	Grid   [][]Totals `json:"grid,omitempty"`
}

// Point is one bucket of the time series; a bucket without calls still gets a point.
type Point struct {
	Label string    `json:"label"`
	Time  time.Time `json:"time"`
	Totals
}

// Report is the body of GET /usage.
type Report struct {
	Period    Period     `json:"period"`
	Since     time.Time  `json:"since"`
	Bucket    string     `json:"bucket"` // hour | day
	Totals    Totals     `json:"totals"`
	Models    []Group    `json:"models"`
	Providers []Group    `json:"providers"`
	Clients   []Group    `json:"clients"` // by Client
	Billing   []Group    `json:"billing"` // pay-as-you-go, then plans; the API sorts the providers into them
	Direct    []Group    `json:"direct"`  // by agent: what they called their own services for, not through Loom (package direct)
	Series    []Point    `json:"series"`
	Hours     [][]Totals `json:"hours,omitempty"` // 7d and 30d: by weekday, Monday first, then by hour of the day
	Grid      [][]Totals `json:"grid,omitempty"`
}

func (r Report) BucketStarts() []time.Time {
	starts := make([]time.Time, len(r.Series))
	for i, point := range r.Series {
		starts[i] = point.Time
	}
	return starts
}

func (r Report) TotalsWithDirect() Totals {
	everything := newTotals()
	everything.Merge(r.Totals)
	for _, agent := range r.Direct {
		everything.Merge(agent.Totals)
	}
	return everything
}

func (r Report) SeriesWithDirect() []Totals {
	everything := make([]Totals, len(r.Series))
	for i, point := range r.Series {
		everything[i] = newTotals()
		everything[i].Merge(point.Totals)
		for _, agent := range r.Direct {
			if i < len(agent.Series) {
				everything[i].Merge(agent.Series[i])
			}
		}
	}
	return everything
}

func (r Report) HoursWithDirect() [][]Totals {
	return mergeDirectMatrices(r.Hours, r.Direct, func(agent Group) [][]Totals { return agent.Hours })
}

func (r Report) GridWithDirect() [][]Totals {
	return mergeDirectMatrices(r.Grid, r.Direct, func(agent Group) [][]Totals { return agent.Grid })
}

func mergeDirectMatrices(base [][]Totals, directGroups []Group, pick func(Group) [][]Totals) [][]Totals {
	if len(base) == 0 {
		return nil
	}
	merged := emptyTotalsMatrix(len(base), len(base[0]))
	for row := range base {
		for col := range base[row] {
			merged[row][col].Merge(base[row][col])
		}
	}
	for _, agent := range directGroups {
		matrix := pick(agent)
		for row := 0; row < len(merged) && row < len(matrix); row++ {
			for col := 0; col < len(merged[row]) && col < len(matrix[row]); col++ {
				merged[row][col].Merge(matrix[row][col])
			}
		}
	}
	return merged
}

type callRow struct {
	at                                        time.Time
	model, provider, userAgent                string
	status                                    int
	in, out, cacheRead, cacheWrite, reasoning int64
	cost                                      float64
	currency                                  string
	priced                                    bool
}

func (c callRow) isError() bool { return c.status >= http.StatusBadRequest }

// Usage buckets the calls of a period in now's time zone.
func (s *Store) Usage(ctx context.Context, period Period, now time.Time) (Report, error) {
	report, err := emptyReport(period, now)
	if err != nil {
		return Report{}, err
	}

	rows, err := s.db.QueryContext(ctx, `SELECT ts, model, provider, status, in_tokens, out_tokens,
		cache_read, cache_write, reasoning, cost, currency, priced, user_agent FROM calls WHERE ts >= ? ORDER BY ts`, report.Since.UnixMilli())
	if err != nil {
		return Report{}, err
	}
	defer rows.Close()

	byModel := map[string]*Group{}
	byProvider := map[string]*Group{}
	modelsByProvider := map[string]map[string]*Group{}
	byClient := map[string]*Group{}
	for rows.Next() {
		var call callRow
		var unixMillis int64
		if err := rows.Scan(&unixMillis, &call.model, &call.provider, &call.status, &call.in, &call.out,
			&call.cacheRead, &call.cacheWrite, &call.reasoning, &call.cost, &call.currency, &call.priced, &call.userAgent); err != nil {
			return Report{}, err
		}
		call.at = time.UnixMilli(unixMillis).In(now.Location())
		report.Totals.add(call)
		groupNamed(byModel, call.model, call.provider).add(call)
		provider := providerGroupNamed(byProvider, call.provider, len(report.Series))
		provider.add(call)
		providerModels := modelsByProvider[call.provider]
		if providerModels == nil {
			providerModels = map[string]*Group{}
			modelsByProvider[call.provider] = providerModels
		}
		groupNamed(providerModels, bareModelName(call.model, call.provider), call.provider).add(call)
		clientName, agent := clientOf(call.userAgent)
		client := groupNamed(byClient, clientName, "")
		client.Agent, client.Logo = agent.Name, agent.Logo
		client.add(call)
		if i := seriesIndexAt(report, call.at); i >= 0 && i < len(report.Series) {
			report.Series[i].add(call)
			provider.Series[i].add(call)
		}
		if report.Hours != nil {
			report.Hours[MondayFirstWeekday(call.at.Weekday())][call.at.Hour()].add(call)
		}
		if report.Grid != nil {
			if row, col, ok := GridCell(period, report.Since, call.at); ok {
				report.Grid[row][col].add(call)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	for name, provider := range byProvider {
		provider.Models = sortedDearestFirst(modelsByProvider[name])
	}
	report.Models = sortedByCalls(byModel)
	report.Providers = sortedByCalls(byProvider)
	report.Clients = sortedByCalls(byClient)
	return report, nil
}

func emptyReport(period Period, now time.Time) (Report, error) {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	report := Report{Period: period, Totals: newTotals(), Models: []Group{}, Providers: []Group{}, Clients: []Group{}, Billing: []Group{}, Direct: []Group{}, Series: []Point{}}
	switch period {
	case Today:
		report.Since, report.Bucket = midnight, bucketHour
		for hour := 0; hour <= now.Hour(); hour++ {
			start := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
			report.Series = append(report.Series, Point{Label: start.Format("15:00"), Time: start, Totals: newTotals()})
		}
		report.Grid = EmptyGrid(period)
	case Week, Month:
		days := daysInWeekPeriod
		if period == Month {
			days = daysInMonthPeriod
		}
		report.Since, report.Bucket = midnight.AddDate(0, 0, -(days-1)), bucketDay
		for i := range days {
			start := report.Since.AddDate(0, 0, i)
			report.Series = append(report.Series, Point{Label: start.Format("01-02"), Time: start, Totals: newTotals()})
		}
		report.Hours = EmptyHoursByWeekday()
	default:
		return Report{}, fmt.Errorf("unknown period %q; choose one of: today, 7d, 30d", period)
	}
	return report, nil
}

func EmptyHoursByWeekday() [][]Totals {
	return emptyTotalsMatrix(daysInWeekPeriod, hoursInDay)
}

func EmptyGrid(period Period) [][]Totals {
	if period == Today {
		return emptyTotalsMatrix(todayGridRows, hoursInDay)
	}
	return nil
}

func emptyTotalsMatrix(rows, cols int) [][]Totals {
	matrix := make([][]Totals, rows)
	for row := range matrix {
		matrix[row] = make([]Totals, cols)
		for col := range matrix[row] {
			matrix[row][col] = newTotals()
		}
	}
	return matrix
}

func GridCell(period Period, since time.Time, at time.Time) (row, col int, ok bool) {
	if period != Today {
		return 0, 0, false
	}
	local := at.In(since.Location())
	if local.Before(since) {
		return 0, 0, false
	}
	y1, m1, d1 := since.Date()
	y2, m2, d2 := local.Date()
	if y1 != y2 || m1 != m2 || d1 != d2 {
		return 0, 0, false
	}
	col = local.Hour()
	subRow := local.Minute() / minutesPerTodayCell
	if local.Hour() < hoursPerHalfDay {
		return subRow, col, true
	}
	return todayPMRowOffset + subRow, col, true
}

func MondayFirstWeekday(weekday time.Weekday) int {
	return (int(weekday) + 6) % 7
}

// GroupByBilling sorts the providers' totals by how their calls are paid for: pay-as-you-go is money spent (a price in
// providers.json, a list price, or what the upstream reported); a plan's calls are paid for by a subscription, and
// their cost is what pay-as-you-go would have charged. Either is left out when it has no calls.
func GroupByBilling(providers []Group, onPlan func(provider string) bool) []Group {
	payAsYouGo, plans := Group{Name: PayAsYouGoBilling, Totals: newTotals()}, Group{Name: PlanBilling, Totals: newTotals()}
	for _, provider := range providers {
		if onPlan(provider.Name) {
			plans.Merge(provider.Totals)
		} else {
			payAsYouGo.Merge(provider.Totals)
		}
	}
	billing := []Group{}
	for _, group := range []Group{payAsYouGo, plans} {
		if group.Calls > 0 {
			billing = append(billing, group)
		}
	}
	return billing
}

// median sorts values in place. Of an even count it is the higher of the middle two; of none, 0.
func median[T int64 | float64](values []T) T {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	return values[len(values)/2]
}

func providerGroupNamed(groupsByName map[string]*Group, name string, bucketCount int) *Group {
	group, ok := groupsByName[name]
	if !ok {
		series := make([]Totals, bucketCount)
		for i := range series {
			series[i] = newTotals()
		}
		group = &Group{Name: name, Totals: newTotals(), Series: series}
		groupsByName[name] = group
	}
	return group
}

func bareModelName(model, provider string) string {
	if provider == "" {
		return model
	}
	return strings.TrimPrefix(model, provider+"/")
}

func sortedDearestFirst(groupsByName map[string]*Group) []Group {
	groups := make([]Group, 0, len(groupsByName))
	for _, group := range groupsByName {
		groups = append(groups, *group)
	}
	totalCost := func(group Group) (total float64) {
		for _, cost := range group.Cost {
			total += cost
		}
		return total
	}
	sort.Slice(groups, func(i, j int) bool {
		if a, b := totalCost(groups[i]), totalCost(groups[j]); a != b {
			return a > b
		}
		if a, b := groups[i].In+groups[i].Out, groups[j].In+groups[j].Out; a != b {
			return a > b
		}
		return groups[i].Name < groups[j].Name
	})
	return groups
}

func groupNamed(groupsByName map[string]*Group, name, provider string) *Group {
	group, ok := groupsByName[name]
	if !ok {
		group = &Group{Name: name, Provider: provider, Totals: newTotals()}
		groupsByName[name] = group
	}
	return group
}

func sortedByCalls(groupsByName map[string]*Group) []Group {
	groups := make([]Group, 0, len(groupsByName))
	for _, group := range groupsByName {
		groups = append(groups, *group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Calls != groups[j].Calls {
			return groups[i].Calls > groups[j].Calls
		}
		return groups[i].Name < groups[j].Name
	})
	return groups
}

// seriesIndexAt is -1 when no point of the report's series covers the time.
func seriesIndexAt(report Report, at time.Time) int {
	if report.Bucket == bucketHour {
		// An hourly series starts at midnight, so its point n is hour n on the clock.
		return at.Hour()
	}
	// Match calendar days rather than 24-hour spans: days crossing a DST change are not 24 hours long.
	year, month, day := at.Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, at.Location())
	for i, point := range report.Series {
		if point.Time.Equal(midnight) {
			return i
		}
	}
	return -1
}
