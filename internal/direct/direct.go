// Package direct counts what the coding agents on this machine call their own services for, not through Loom
// (Claude Code on its subscription, say), from the usage each logs itself, as ccusage and CodexBar read it. It
// only reads the logs. Each agent is a Source: where its logs are and how to read one; the rest knows no format.
// A log that changed is read whole again, and its rows written over the ones it gave before (each has a key of its
// own), so the logs' shapes don't matter: appended lines (Claude Code, Codex, Grok) or a database (Antigravity).
// The rows stay when an agent deletes its logs (Claude Code after 30 days).
package direct

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
)

// Source is an agent that logs its usage. ReadLog leaves out the calls the agent made through Loom, which Loom
// counted already.
type Source struct {
	Agent known.Agent
	// "" at first: a new one has the logs read before read again.
	ParserVersion string
	Catalog       string // models.dev's catalog its models are priced from; "" for the first-party one that sells each
	// Codename is the codename a model's name in its logs stands for, when it logs a model by a codename alone
	// (Antigravity: carbon); the model is then the one the makers sell under it (listprice.Book.ModelByCodename).
	Codename func(model string) (string, bool)
	LogFiles func(dir string) ([]string, error) // dir is known.Agent.Dir
	ReadLog  func(path string) ([]store.Direct, error)
}

var sources = []Source{
	{Agent: known.ClaudeCode, Catalog: "anthropic", LogFiles: claudeFiles, ReadLog: readClaude},
	{Agent: known.Codex, Catalog: "openai", LogFiles: codexFiles, ReadLog: readCodex},
	{Agent: known.Grok, Catalog: "xai", LogFiles: grokFiles, ReadLog: readGrok},
	{Agent: known.Antigravity, ParserVersion: antigravityReadRevision, Catalog: "", Codename: antigravityCodename, LogFiles: antigravityFiles, ReadLog: readAntigravity},
	{Agent: known.Pi, LogFiles: piFiles, ReadLog: readPi},
	{Agent: known.OMP, LogFiles: piFiles, ReadLog: readPi},
}

const scanInterval = time.Minute

// Run reads the logs that changed, at start and each scanInterval, but those of the agents hidden
// (config.Store.IsAgentHidden).
func Run(ctx context.Context, usageStore *store.Store, isHidden func(agentName string) bool, log *slog.Logger) {
	stampByPath, err := usageStore.DirectStamps(ctx)
	if err != nil {
		log.Error("cannot read which agent logs were read", "err", err)
		return
	}
	for {
		for _, source := range sources {
			if !isHidden(source.Agent.Name) {
				scan(ctx, usageStore, log, source, stampByPath)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(scanInterval):
		}
	}
}

// scan reads the source's logs whose stamp changed. One that fails to read (a database mid-write) is logged, keeps
// the rows it gave before and is tried again next time.
func scan(ctx context.Context, usageStore *store.Store, log *slog.Logger, source Source, stampByPath map[string]string) {
	paths, err := source.LogFiles(source.Agent.Dir())
	if err != nil {
		log.Warn("cannot list an agent's logs", "agent", source.Agent.Name, "err", err)
		return
	}
	for _, path := range paths {
		stamp := stampOf(source, path)
		if stamp == goneStamp || stampByPath[path] == stamp || ctx.Err() != nil {
			continue
		}
		rows, err := source.ReadLog(path)
		if err != nil {
			log.Warn("cannot read an agent's log", "agent", source.Agent.Name, "path", path, "err", err)
			continue
		}
		if err := usageStore.PutDirect(ctx, source.Agent.Name, path, stamp, rows); err != nil {
			log.Error("failed to write an agent's usage", "agent", source.Agent.Name, "err", err)
			continue
		}
		stampByPath[path] = stamp
	}
}

const goneStamp = ""

// stampOf changes when the log does, or how the source reads it (ParserVersion). A SQLite database's write-ahead log
// is part of it: writes reach that file first.
func stampOf(source Source, path string) string {
	logInfo, err := os.Stat(path)
	if err != nil {
		return goneStamp
	}
	stamp := fmt.Sprintf("%d %d", logInfo.Size(), logInfo.ModTime().UnixNano())
	if source.ParserVersion != "" {
		stamp = source.ParserVersion + " " + stamp
	}
	if walInfo, err := os.Stat(path + "-wal"); err == nil {
		stamp += fmt.Sprintf(" %d %d", walInfo.Size(), walInfo.ModTime().UnixNano())
	}
	return stamp
}

// Usage is the direct usage since a time by agent (named by its title, with its name and logo), the dearest first,
// each with its models and its usage in the buckets starting at bucketStarts (the report's series); an agent hidden
// (config.Store.IsAgentHidden) has none. A model the agent gave no cost for is priced at its list price, times its
// rows' rate (book may be nil).
func Usage(ctx context.Context, usageStore *store.Store, book *listprice.Book, since time.Time, bucketStarts []time.Time,
	isHidden func(agentName string) bool) ([]store.Group, error) {
	return UsageForPeriod(ctx, usageStore, book, "", since, bucketStarts, isHidden)
}

func UsageForPeriod(ctx context.Context, usageStore *store.Store, book *listprice.Book, period store.Period, since time.Time,
	bucketStarts []time.Time, isHidden func(agentName string) bool) ([]store.Group, error) {
	bucket := store.DirectBucketForLocalHours
	if period == store.Today {
		bucket = store.DirectBucketForTodayTwentyMin
	}
	sums, err := usageStore.DirectUsage(ctx, since, bucket)
	if err != nil {
		return nil, err
	}
	groupByAgent := map[string]*store.Group{}
	modelGroupByAgent := map[string]map[string]*store.Group{}
	for _, sum := range sums {
		agentName := sum.Source
		if isHidden(agentName) {
			continue
		}
		source := sourceNamed(agentName)
		sum.Model = modelSoldAs(source, book, sum.Model)
		if !sum.Priced {
			if price, ok := book.PriceInCatalog(source.Catalog, sum.Model); ok {
				sum.Cost[price.Currency] += sum.PriceMultiplier * listCost(price, sum)
			} else {
				sum.Unpriced = sum.Calls
			}
		}
		agentGroup, ok := groupByAgent[agentName]
		if !ok {
			agentGroup = newAgentGroup(agentName, len(bucketStarts), period)
			groupByAgent[agentName], modelGroupByAgent[agentName] = agentGroup, map[string]*store.Group{}
		}
		agentGroup.Merge(sum.Totals)
		modelGroup, ok := modelGroupByAgent[agentName][sum.Model]
		if !ok {
			modelGroup = &store.Group{Name: sum.Model, Totals: emptyTotals()}
			modelGroupByAgent[agentName][sum.Model] = modelGroup
		}
		modelGroup.Merge(sum.Totals)
		if bucket, ok := bucketHolding(bucketStarts, sum.BucketStart); ok {
			agentGroup.Series[bucket].Merge(sum.Totals)
		}
		localAt := sum.BucketStart.In(since.Location())
		if agentGroup.Hours != nil && !localAt.Before(since) {
			agentGroup.Hours[store.MondayFirstWeekday(localAt.Weekday())][localAt.Hour()].Merge(sum.Totals)
		}
		if agentGroup.Grid != nil {
			if row, col, ok := store.GridCell(period, since, localAt); ok {
				agentGroup.Grid[row][col].Merge(sum.Totals)
			}
		}
	}
	groups := []store.Group{}
	for agentName, agentGroup := range groupByAgent {
		for _, modelGroup := range modelGroupByAgent[agentName] {
			agentGroup.Models = append(agentGroup.Models, *modelGroup)
		}
		sortDearestFirst(agentGroup.Models)
		groups = append(groups, *agentGroup)
	}
	sortDearestFirst(groups)
	return groups, nil
}

// modelSoldAs is the model a logged name is counted and priced as. One logged by its codename is the model sold
// under it, with that model's other calls; with no such model in the price book (or no book yet), it goes by the
// codename, and so without a price.
func modelSoldAs(source Source, book *listprice.Book, loggedModel string) string {
	if source.Codename != nil {
		if codename, isCodename := source.Codename(loggedModel); isCodename {
			if model, _, ok := book.ModelByCodename(codename); ok {
				return model
			}
			return codename
		}
	}
	if _, ok := book.PriceInCatalog(source.Catalog, loggedModel); ok {
		return loggedModel
	}
	if model, _, ok := book.ModelWithElidedVersion(source.Catalog, loggedModel); ok {
		return model
	}
	return loggedModel
}

func listCost(price provider.Price, sum store.DirectSum) float64 {
	fiveMinuteCacheWrites := sum.CacheWrite - sum.HourCacheWriteTokens
	return price.Cost(sum.In, sum.Out, sum.CacheRead, fiveMinuteCacheWrites) + hourCacheWriteCost(price, sum.HourCacheWriteTokens)
}

func newAgentGroup(agentName string, bucketCount int, period store.Period) *store.Group {
	group := &store.Group{
		Name:   agentName,
		Agent:  agentName,
		Totals: emptyTotals(),
		Series: make([]store.Totals, bucketCount),
		Grid:   store.EmptyGrid(period),
	}
	if period == store.Week || period == store.Month {
		group.Hours = store.EmptyHoursByWeekday()
	}
	for i := range group.Series {
		group.Series[i] = emptyTotals()
	}
	if agent, ok := known.Named(agentName); ok {
		group.Name, group.Logo = agent.Title, agent.Logo
	}
	return group
}

// bucketHolding is the index of the last bucket that starts at or before at; none when at is before them all.
func bucketHolding(bucketStarts []time.Time, at time.Time) (int, bool) {
	firstLaterBucket := sort.Search(len(bucketStarts), func(i int) bool { return bucketStarts[i].After(at) })
	return firstLaterBucket - 1, firstLaterBucket > 0
}

func emptyTotals() store.Totals { return store.Totals{Cost: map[string]float64{}} }

// sortDearestFirst adds a group's costs across currencies: one is all there is, as a rule.
func sortDearestFirst(groups []store.Group) {
	totalCost := func(group store.Group) (total float64) {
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
}

// Anthropic charges writes to a cache kept an hour twice the input price; models.dev lists the five-minute price
// alone (1.25 times the input).
const hourCacheWriteInputMultiple = 2

const tokensPerPriceUnit = 1e6

func hourCacheWriteCost(price provider.Price, tokens int64) float64 {
	return float64(tokens) * hourCacheWriteInputMultiple * price.In / tokensPerPriceUnit
}

// sourceNamed is a bare source of that name when Loom no longer knows the agent, so that its rows still show.
func sourceNamed(agentName string) Source {
	for _, source := range sources {
		if source.Agent.Name == agentName {
			return source
		}
	}
	return Source{Agent: known.Agent{Name: agentName}}
}

// filesNamed lists the files under root whose name matches pattern; none when root is missing.
func filesNamed(root, pattern string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if path == root && os.IsNotExist(err) {
				return filepath.SkipAll
			}
			return err
		}
		if matches, _ := filepath.Match(pattern, entry.Name()); matches && !entry.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}
