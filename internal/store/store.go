// Package store is the only thing Loom writes to disk: call records and usage summaries in SQLite.
// It is all for looking at: a failed write is logged and never affects the call.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// For each request body and each response body.
const MaxBodyBytes = 256 << 10

// Usage counts tokens the Anthropic way: In excludes cache hits and cache writes; Out includes reasoning.
type Usage struct {
	In, Out, CacheRead, CacheWrite, Reasoning int64
}

type Call struct {
	ID               int64
	Time             time.Time
	Model            string // as resolved from the caller's request
	Provider         string
	UpstreamModel    string
	CallerProtocol   string
	UpstreamProtocol string
	Stream           bool
	Status           int
	Duration         time.Duration
	TTFB             time.Duration // until the first byte of the upstream response body
	Usage            Usage
	Cost             float64
	Currency         string
	Priced           bool
	Notice           string
	Error            string
	KeyEnv           string // the key variable's name, never its value
	TaskID           string // the one callers see, for asynchronous media tasks settled later
	UserAgent        string
	RequestBody      []byte
	ResponseBody     []byte
}

type Store struct {
	db            *sql.DB
	log           *slog.Logger
	pendingWrites sync.WaitGroup

	mu      sync.Mutex
	changed chan struct{} // closed and replaced whenever a call is inserted
}

const schema = `
CREATE TABLE IF NOT EXISTS calls (
	id             INTEGER PRIMARY KEY,
	ts             INTEGER NOT NULL, -- unix milliseconds
	model          TEXT NOT NULL,
	provider       TEXT NOT NULL,
	upstream_model TEXT NOT NULL,
	from_proto     TEXT NOT NULL,
	to_proto       TEXT NOT NULL,
	stream         INTEGER NOT NULL,
	status         INTEGER NOT NULL,
	ms             INTEGER NOT NULL,
	ttfb_ms        INTEGER NOT NULL,
	in_tokens      INTEGER NOT NULL,
	out_tokens     INTEGER NOT NULL,
	cache_read     INTEGER NOT NULL,
	cache_write    INTEGER NOT NULL,
	reasoning      INTEGER NOT NULL,
	cost           REAL NOT NULL,
	currency       TEXT NOT NULL,
	priced         INTEGER NOT NULL,
	notice         TEXT NOT NULL,
	error          TEXT NOT NULL,
	key_env        TEXT NOT NULL,
	req_body       BLOB,
	resp_body      BLOB,
	task           TEXT NOT NULL DEFAULT '',
	user_agent     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS calls_ts ON calls(ts);
CREATE TABLE IF NOT EXISTS direct (
	source      TEXT NOT NULL, -- the agent: claude-code, codex, grok, antigravity
	key         TEXT NOT NULL, -- unique within the source: reading a log again overwrites its rows
	ts          INTEGER NOT NULL, -- unix milliseconds
	model       TEXT NOT NULL,
	calls       INTEGER NOT NULL,
	in_tokens   INTEGER NOT NULL,
	out_tokens  INTEGER NOT NULL,
	cache_read  INTEGER NOT NULL,
	cache_write INTEGER NOT NULL,
	cache_hour  INTEGER NOT NULL, -- of cache_write, written for an hour
	reasoning   INTEGER NOT NULL,
	rate        REAL NOT NULL, -- the list price times this: 2 on OpenAI's Priority (Codex's Fast mode)
	cost        REAL NOT NULL,
	currency    TEXT NOT NULL,
	priced      INTEGER NOT NULL,
	PRIMARY KEY (source, key)
);
CREATE INDEX IF NOT EXISTS direct_ts ON direct(ts);
CREATE TABLE IF NOT EXISTS direct_files (
	path  TEXT PRIMARY KEY,
	stamp TEXT NOT NULL -- its size and time of change when last read
);
`

var columnsAddedAfterFirstRelease = []struct{ column, addColumnSQL string }{
	{"task", `ALTER TABLE calls ADD COLUMN task TEXT NOT NULL DEFAULT ''`},
	{"user_agent", `ALTER TABLE calls ADD COLUMN user_agent TEXT NOT NULL DEFAULT ''`},
}

// The database holds raw request and response bodies, so only its owner may enter its directory.
const databaseDirMode = 0o700

func Open(path string, log *slog.Logger) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), databaseDirMode); err != nil {
		return nil, err
	}
	dataSourceName := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dataSourceName)
	if err != nil {
		return nil, err
	}
	// SQLite has one writer at a time; a single connection avoids lock contention and is plenty for one user.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	return &Store{db: db, log: log, changed: make(chan struct{})}, nil
}

func migrate(db *sql.DB) error {
	existingColumns, err := callsColumns(db)
	if err != nil {
		return err
	}
	for _, added := range columnsAddedAfterFirstRelease {
		if existingColumns[added.column] {
			continue
		}
		if _, err := db.Exec(added.addColumnSQL); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS calls_task ON calls(task) WHERE task != ''`)
	return err
}

func callsColumns(db *sql.DB) (map[string]bool, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info('calls')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	return columns, nil
}

func (s *Store) Close() error {
	s.pendingWrites.Wait()
	return s.db.Close()
}

// Record writes in the background, so the caller never waits on the disk.
func (s *Store) Record(call Call) {
	s.pendingWrites.Add(1)
	go func() {
		defer s.pendingWrites.Done()
		if err := s.Insert(context.Background(), call); err != nil {
			s.log.Error("failed to write call record", "err", err)
		}
	}()
}

func (s *Store) Insert(ctx context.Context, call Call) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO calls (ts, model, provider, upstream_model, from_proto, to_proto, stream,
		status, ms, ttfb_ms, in_tokens, out_tokens, cache_read, cache_write, reasoning, cost, currency, priced,
		notice, error, key_env, req_body, resp_body, task, user_agent) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		call.Time.UnixMilli(), call.Model, call.Provider, call.UpstreamModel, call.CallerProtocol, call.UpstreamProtocol, call.Stream,
		call.Status, call.Duration.Milliseconds(), call.TTFB.Milliseconds(),
		call.Usage.In, call.Usage.Out, call.Usage.CacheRead, call.Usage.CacheWrite, call.Usage.Reasoning,
		call.Cost, call.Currency, call.Priced, call.Notice, call.Error, call.KeyEnv,
		clipToBodyLimit(call.RequestBody), clipToBodyLimit(call.ResponseBody), call.TaskID, call.UserAgent)
	if err != nil {
		return err
	}
	s.signalChanged()
	return nil
}

func (s *Store) signalChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.changed)
	s.changed = make(chan struct{})
}

// Changed returns a channel that is closed at the next insert.
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

func (s *Store) TaskModel(ctx context.Context, task string) (string, bool) {
	var model string
	err := s.db.QueryRowContext(ctx, `SELECT model FROM calls WHERE task = ? ORDER BY id LIMIT 1`, task).Scan(&model)
	return model, err == nil
}

// Settle sets the usage and cost of a task's submission record rather than adding to them, so settling the same
// task again changes nothing.
func (s *Store) Settle(ctx context.Context, task string, usage Usage, cost float64, currency string, priced bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE calls SET in_tokens = ?, out_tokens = ?, cost = ?, currency = ?, priced = ?
		WHERE task = ?`, usage.In, usage.Out, cost, currency, priced, task)
	return err
}

const textProtocolsSQL = `('chat', 'responses', 'anthropic')`

func (s *Store) Unpriced(ctx context.Context) ([]Call, error) {
	return s.query(ctx, selectCallsWithoutBodies+` FROM calls WHERE priced = 0 AND status < 400 AND in_tokens + out_tokens > 0
		AND to_proto IN `+textProtocolsSQL+` ORDER BY id`)
}

func (s *Store) SetCost(ctx context.Context, id int64, cost float64, currency string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE calls SET cost = ?, currency = ?, priced = 1 WHERE id = ? AND priced = 0`, cost, currency, id)
	return err
}

func clipToBodyLimit(body []byte) []byte {
	if len(body) > MaxBodyBytes {
		return body[:MaxBodyBytes]
	}
	return body
}

// PruneBodies returns how many calls it cleared the bodies of. The calls themselves stay, for the usage figures.
func (s *Store) PruneBodies(ctx context.Context, before time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE calls SET req_body = NULL, resp_body = NULL
		WHERE ts < ? AND (req_body IS NOT NULL OR resp_body IS NOT NULL)`, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// PruneLoop asks keptDays again on every round, so a shorter time applies within the interval.
func (s *Store) PruneLoop(ctx context.Context, keptDays func() int) {
	const pruneInterval = time.Hour
	prune := func() {
		clearedCalls, err := s.PruneBodies(ctx, time.Now().AddDate(0, 0, -keptDays()))
		if err != nil {
			s.log.Error("failed to clear old call bodies", "err", err)
		} else if clearedCalls > 0 {
			s.log.Info("cleared old call bodies", "calls", clearedCalls)
		}
	}
	prune()
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}

func (s *Store) Flush() { s.pendingWrites.Wait() }

func (s *Store) Recent(ctx context.Context, limit int) ([]Call, error) {
	return s.query(ctx, selectCallsWithBodies+` FROM calls ORDER BY id DESC LIMIT ?`, limit)
}

// A beforeID of 0 sets no upper bound.
func (s *Store) List(ctx context.Context, afterID, beforeID int64, limit int) ([]Call, error) {
	if beforeID == 0 {
		beforeID = math.MaxInt64
	}
	return s.query(ctx, selectCallsWithoutBodies+` FROM calls WHERE id > ? AND id < ? ORDER BY id DESC LIMIT ?`, afterID, beforeID, limit)
}

func (s *Store) Count(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calls`).Scan(&count)
	return count, err
}

func (s *Store) Get(ctx context.Context, id int64) (Call, bool, error) {
	calls, err := s.query(ctx, selectCallsWithBodies+` FROM calls WHERE id = ?`, id)
	if err != nil || len(calls) == 0 {
		return Call{}, false, err
	}
	return calls[0], true, nil
}

const (
	selectCallsWithBodies = `SELECT id, ts, model, provider, upstream_model, from_proto, to_proto, stream,
		status, ms, ttfb_ms, in_tokens, out_tokens, cache_read, cache_write, reasoning, cost, currency, priced,
		notice, error, key_env, req_body, resp_body, task, user_agent`
	selectCallsWithoutBodies = `SELECT id, ts, model, provider, upstream_model, from_proto, to_proto, stream,
		status, ms, ttfb_ms, in_tokens, out_tokens, cache_read, cache_write, reasoning, cost, currency, priced,
		notice, error, key_env, NULL, NULL, task, user_agent`
)

func (s *Store) query(ctx context.Context, selectCalls string, args ...any) ([]Call, error) {
	rows, err := s.db.QueryContext(ctx, selectCalls, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var calls []Call
	for rows.Next() {
		var call Call
		var unixMillis, durationMillis, ttfbMillis int64
		if err := rows.Scan(&call.ID, &unixMillis, &call.Model, &call.Provider, &call.UpstreamModel, &call.CallerProtocol, &call.UpstreamProtocol, &call.Stream,
			&call.Status, &durationMillis, &ttfbMillis,
			&call.Usage.In, &call.Usage.Out, &call.Usage.CacheRead, &call.Usage.CacheWrite, &call.Usage.Reasoning,
			&call.Cost, &call.Currency, &call.Priced, &call.Notice, &call.Error, &call.KeyEnv, &call.RequestBody, &call.ResponseBody,
			&call.TaskID, &call.UserAgent); err != nil {
			return nil, err
		}
		call.Time = time.UnixMilli(unixMillis)
		call.Duration = time.Duration(durationMillis) * time.Millisecond
		call.TTFB = time.Duration(ttfbMillis) * time.Millisecond
		calls = append(calls, call)
	}
	return calls, rows.Err()
}

// RenameProvider moves a provider's calls to its new id in one transaction, so its history, health and tasks follow
// it: their provider, their model (id/model, the name the catalog gave them) and their media task id (id~task).
// A model the caller sent that never resolved keeps the name it was sent with.
func (s *Store) RenameProvider(ctx context.Context, oldID, newID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// SQLite's substr counts from 1, so the prefix (the id and its separator) is characters 1 to prefixLength.
	prefixLength := len(oldID) + 1
	for _, replacePrefix := range []string{
		`UPDATE calls SET model = ? || '/' || substr(model, ? + 1) WHERE provider = ? AND substr(model, 1, ?) = ? || '/'`,
		`UPDATE calls SET task = ? || '~' || substr(task, ? + 1) WHERE provider = ? AND substr(task, 1, ?) = ? || '~'`,
	} {
		if _, err := tx.ExecContext(ctx, replacePrefix, newID, prefixLength, oldID, prefixLength, oldID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE calls SET provider = ? WHERE provider = ?`, newID, oldID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MaxID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM calls`).Scan(&id)
	return id, err
}
