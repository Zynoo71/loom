package store

import (
	"context"
	"fmt"
	"time"
)

// Direct is usage a coding agent logged itself of calls it made to its own service, not through Loom (package
// direct reads the logs). A row is a call, or a turn of several (Calls).
type Direct struct {
	Source               string // the agent whose plan it used, when another agent called it (pi, omp)
	Key                  string // unique within its source
	Time                 time.Time
	Model                string
	Calls                int
	Usage                Usage
	HourCacheWriteTokens int64   // of Usage.CacheWrite; Anthropic's hour cache has a higher price
	PriceMultiplier      float64 // of the list price, on a dearer tier (Codex's Fast mode: 2); 0 for 1
	Cost                 float64 // what the agent says it cost, when it says (Priced)
	Currency             string
	Priced               bool
}

// DirectSum is the usage of one model of one source in a quarter of an hour, its rows priced by the agent, and those
// at each rate, apart from the others.
type DirectSum struct {
	Source, Model        string
	QuarterStart         time.Time // any time zone's hours and days begin on one
	Priced               bool
	HourCacheWriteTokens int64
	PriceMultiplier      float64
	Totals
}

const quarterHourMillis = 15 * 60 * 1000

func (s *Store) DirectStamps(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, stamp FROM direct_files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stampByPath := map[string]string{}
	for rows.Next() {
		var path, stamp string
		if err := rows.Scan(&path, &stamp); err != nil {
			return nil, err
		}
		stampByPath[path] = stamp
	}
	return stampByPath, rows.Err()
}

// PutDirect replaces what an earlier reading of the log wrote, and records the log's stamp, in one transaction.
// A key another log holds too keeps the row with the more output: Claude Code copies an answer into a subagent's
// transcript before it is done.
func (s *Store) PutDirect(ctx context.Context, logSource, path, stamp string, entries []Direct) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, entry := range entries {
		source, usage, rate := logSource, entry.Usage, entry.PriceMultiplier
		if entry.Source != "" {
			source = entry.Source
		}
		if rate == 0 {
			rate = 1
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO direct (source, key, ts, model, calls, in_tokens, out_tokens,
			cache_read, cache_write, cache_hour, reasoning, rate, cost, currency, priced) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (source, key) DO UPDATE SET ts = excluded.ts, model = excluded.model, calls = excluded.calls,
			in_tokens = excluded.in_tokens, out_tokens = excluded.out_tokens, cache_read = excluded.cache_read,
			cache_write = excluded.cache_write, cache_hour = excluded.cache_hour, reasoning = excluded.reasoning, rate = excluded.rate,
			cost = excluded.cost, currency = excluded.currency, priced = excluded.priced
			WHERE excluded.out_tokens >= direct.out_tokens`,
			source, entry.Key, entry.Time.UnixMilli(), entry.Model, entry.Calls, usage.In, usage.Out, usage.CacheRead, usage.CacheWrite,
			entry.HourCacheWriteTokens, usage.Reasoning, rate, entry.Cost, entry.Currency, entry.Priced); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO direct_files (path, stamp) VALUES (?, ?)`, path, stamp); err != nil {
		return err
	}
	return tx.Commit()
}

var sumDirectByQuarterHourSQL = fmt.Sprintf(`SELECT source, model, ts / %[1]d, priced, rate, currency, SUM(calls), SUM(in_tokens), SUM(out_tokens),
	SUM(cache_read), SUM(cache_write), SUM(cache_hour), SUM(reasoning), SUM(cost) FROM direct WHERE ts >= ?
	GROUP BY source, model, ts / %[1]d, priced, rate, currency ORDER BY source, model`, quarterHourMillis)

func (s *Store) DirectUsage(ctx context.Context, since time.Time) ([]DirectSum, error) {
	rows, err := s.db.QueryContext(ctx, sumDirectByQuarterHourSQL, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sums []DirectSum
	for rows.Next() {
		var sum DirectSum
		var currency string
		var cost float64
		var quarterHoursSinceEpoch int64
		sum.Totals = newTotals()
		if err := rows.Scan(&sum.Source, &sum.Model, &quarterHoursSinceEpoch, &sum.Priced, &sum.PriceMultiplier, &currency, &sum.Calls, &sum.In, &sum.Out,
			&sum.CacheRead, &sum.CacheWrite, &sum.HourCacheWriteTokens, &sum.Reasoning, &cost); err != nil {
			return nil, err
		}
		sum.QuarterStart = time.UnixMilli(quarterHoursSinceEpoch * quarterHourMillis)
		if sum.Priced {
			sum.Cost[currency] = cost
		}
		sums = append(sums, sum)
	}
	return sums, rows.Err()
}
