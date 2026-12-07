// Package limits reads the plan limits of the coding agents on this machine that are signed in to an official
// subscription (Claude Code, Codex, Grok, Antigravity): how much of each window is used, and when it resets. It only
// reads; each agent keeps and refreshes its own login. Codex and Grok are asked through their own interfaces (codex
// app-server, grok agent stdio), Antigravity by its /usage (agy -p); Claude Code tells its statusline, which passes
// it on (Reader.TakeClaudeStatusline). It reads the plans of the providers on one too (plans), and what is left on
// the accounts that tell it (balances).
package limits

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

type Window = vendors.Window

const (
	fiveHourMinutes = 5 * 60
	weekMinutes     = 7 * 24 * 60
)

// Report is what an agent's account, a provider's plan, or a provider's balance shows now.
type Report struct {
	Name      string    `json:"name"` // an agent's name; for a plan or a balance, the provider's id
	Kind      Kind      `json:"kind"`
	Title     string    `json:"title"`
	Logo      string    `json:"logo,omitempty"` // an agent's (known.Agent.Logo)
	Plan      string    `json:"plan,omitempty"` // Ultra, Plus, SuperGrok
	Windows   []Window  `json:"windows"`
	Balance   *Balance  `json:"balance,omitempty"`
	Error     string    `json:"error,omitempty"` // the last read failed; Windows and Balance are then from the one before, if any
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

type Kind string

const (
	KindAgent   Kind = "agent"   // a coding agent's plan
	KindPlan    Kind = "plan"    // a provider on a subscription plan
	KindBalance Kind = "balance" // what is left on a provider's account
)

type source struct {
	name, title string
	logo        string // an agent's
	kind        Kind
	command     string // an agent's
	// errorUntilWindowsPushed is set for an agent whose windows are not read but pushed to Loom (Claude Code's):
	// it is the report's error until the first are. readPlan then reads the plan's name alone.
	errorUntilWindowsPushed string
	readPlan                func(ctx context.Context) (plan string, windows []Window, err error)
	readBalance             func(ctx context.Context) (*Balance, error) // of a balance, read in place of a plan
}

func (s source) hasPushedWindows() bool { return s.errorUntilWindowsPushed != "" }

var sources = []source{
	agentSource(known.ClaudeCode, readClaude, "Claude Code tells its limits to its statusline, and none has reached Loom yet"),
	agentSource(known.Codex, readCodex, ""),
	agentSource(known.Grok, readGrok, ""),
	agentSource(known.Antigravity, readAntigravity, ""),
}

type agentPlanReader func(ctx context.Context, agent known.Agent) (plan string, windows []Window, err error)

func agentSource(agent known.Agent, readPlan agentPlanReader, errorUntilWindowsPushed string) source {
	return source{name: agent.Name, title: agent.Title, logo: agent.Logo, kind: KindAgent, command: agent.Command,
		errorUntilWindowsPushed: errorUntilWindowsPushed,
		readPlan:                func(ctx context.Context) (string, []Window, error) { return readPlan(ctx, agent) }}
}

func (s source) entryKey() string {
	if s.kind == KindAgent {
		return s.name
	}
	return providerKey(s.kind, s.name)
}

func providerKey(kind Kind, providerID string) string { return string(kind) + ":" + providerID }

// Reader keeps what it last read of each agent, in memory and in a file, and reads again in the background:
// a page shows what was read before at once and takes the new reading when it comes: Codex and Grok take a
// second or two each.
type Reader struct {
	Path          string                 // where the readings are kept between runs (limits.json next to providers.json); "" for none
	IsAgentHidden func(name string) bool // those are not read (config.Store.IsAgentHidden); nil for none

	mu             sync.Mutex
	isLoaded       bool
	lastEntryByKey map[string]Entry
	readDone       chan struct{} // closed when the running read ends; nil when none runs
}

type Entry struct {
	Report
	AskedAt   time.Time `json:"at"`                // whether or not that worked
	HasNoPlan bool      `json:"no_plan,omitempty"` // the provider's key reads none: no row
}

const (
	readingMaxAge = 5 * time.Minute
	// freshReadMinGap keeps Refresh from reading again what it has just read, so that it answers right away.
	freshReadMinGap = 3 * time.Second
	// agy can take 40 s to answer /usage, and 6 s the next time.
	readTimeout = time.Minute
)

type ReadMode int

const (
	ShowLastReading ReadMode = iota
	WaitForReading
	ForceFreshReading
)

// Read reports every agent on this machine (its command on PATH) not hidden, every plan of the catalog's providers
// (plans) and every balance (balances), as last read, and whether a read is running. It starts one when a reading
// is missing or older than readingMaxAge, or freshReadMinGap under ForceFreshReading. Under any mode but
// ShowLastReading it returns once that read has ended; a read runs to its end even when no one waits for it.
func (r *Reader) Read(ctx context.Context, catalog *provider.Catalog, mode ReadMode) ([]Report, bool) {
	shown := r.shownSources(catalog)
	maxAge := readingMaxAge
	if mode == ForceFreshReading {
		maxAge = freshReadMinGap
	}
	r.mu.Lock()
	r.loadOnceLocked()
	if r.readDone == nil {
		var stale []source
		for _, s := range shown {
			if entry, wasRead := r.lastEntryByKey[s.entryKey()]; !wasRead || time.Since(entry.AskedAt) >= maxAge {
				stale = append(stale, s)
			}
		}
		if len(stale) > 0 {
			r.startReadingLocked(stale)
		}
	}
	readDone := r.readDone
	r.mu.Unlock()
	if readDone != nil && mode != ShowLastReading {
		select {
		case <-readDone:
		case <-ctx.Done():
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	reports := []Report{}
	for _, s := range shown {
		entry, wasRead := r.lastEntryByKey[s.entryKey()]
		switch {
		case !wasRead:
			reports = append(reports, Report{Name: s.name, Kind: s.kind, Title: s.title, Logo: s.logo, Windows: []Window{}})
		case !entry.HasNoPlan:
			// The file may hold entries from before they had a kind, and never holds a logo.
			entry.Kind, entry.Logo = s.kind, s.logo
			reports = append(reports, entry.Report)
		}
	}
	return reports, r.readDone != nil
}

func (r *Reader) shownSources(catalog *provider.Catalog) []source {
	var shown []source
	for _, s := range sources {
		if r.IsAgentHidden != nil && r.IsAgentHidden(s.name) {
			continue
		}
		if _, err := exec.LookPath(s.command); err == nil {
			shown = append(shown, s)
		}
	}
	if catalog != nil {
		shown = append(shown, plans(catalog)...)
		shown = append(shown, balances(catalog)...)
	}
	return shown
}

func (r *Reader) startReadingLocked(stale []source) {
	readDone := make(chan struct{})
	r.readDone = readDone
	go func() {
		var reads sync.WaitGroup
		for _, s := range stale {
			reads.Go(func() { r.readAndKeep(s) })
		}
		reads.Wait()
		r.mu.Lock()
		r.saveLocked()
		r.readDone = nil
		r.mu.Unlock()
		close(readDone)
	}()
}

func (r *Reader) readAndKeep(s source) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	report := Report{Name: s.name, Kind: s.kind, Title: s.title}
	var err error
	if s.readBalance != nil {
		report.Windows = []Window{}
		report.Balance, err = s.readBalance(ctx)
	} else {
		report.Plan, report.Windows, err = s.readPlan(ctx)
	}
	report.CheckedAt = time.Now()
	// Without this the error of a read that timed out is "signal: killed".
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("%s didn't answer within a minute", s.title)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	last := r.lastEntryByKey[s.entryKey()]
	if s.hasPushedWindows() {
		report.Windows, report.CheckedAt = last.Windows, last.CheckedAt
		if last.CheckedAt.IsZero() {
			report.Windows, report.Error = []Window{}, s.errorUntilWindowsPushed
		}
	}
	// Grok leaves its tier out of an answer now and then (seen 2026-10-28): a plan stays till another is read.
	if report.Plan == "" {
		report.Plan = last.Plan
	}
	if err != nil && err != errNoPlan {
		report = last.Report
		report.Name, report.Kind, report.Title, report.Error = s.name, s.kind, s.title, err.Error()
		if report.Windows == nil {
			report.Windows = []Window{}
		}
	}
	// Limits pushed are a plan's, whatever login Loom finds: Claude Code signed in by CLAUDE_CODE_OAUTH_TOKEN
	// (claude setup-token) keeps none in the Keychain or .credentials.json, and its row then has no plan name.
	hasPushedLimits := s.hasPushedWindows() && !report.CheckedAt.IsZero()
	r.lastEntryByKey[s.entryKey()] = Entry{Report: report, AskedAt: time.Now(), HasNoPlan: err == errNoPlan && !hasPushedLimits}
}

// RenameProvider keeps a provider's plan and balance as last read under its new id, so its row is not empty
// until they are read again.
func (r *Reader) RenameProvider(from, to string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadOnceLocked()
	for _, kind := range []Kind{KindPlan, KindBalance} {
		if entry, ok := r.lastEntryByKey[providerKey(kind, from)]; ok {
			entry.Name = to
			r.lastEntryByKey[providerKey(kind, to)] = entry
			delete(r.lastEntryByKey, providerKey(kind, from))
		}
	}
	r.saveLocked()
}

func (r *Reader) loadOnceLocked() {
	if r.isLoaded {
		return
	}
	r.isLoaded, r.lastEntryByKey = true, map[string]Entry{}
	if r.Path != "" {
		if content, err := os.ReadFile(r.Path); err == nil {
			_ = json.Unmarshal(content, &r.lastEntryByKey)
		}
	}
}

// The file holds usage and plan names only: no login is kept.
func (r *Reader) saveLocked() {
	if r.Path == "" {
		return
	}
	if content, err := json.MarshalIndent(r.lastEntryByKey, "", "  "); err == nil {
		_ = config.WriteAtomic(r.Path, append(content, '\n'), 0o644)
	}
}

const maxReplyLineBytes = 16 << 20

type jsonRPCReply struct {
	ID     any             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
		Data    any    `json:"data"`
	} `json:"error"`
}

// ask runs an agent's JSON-RPC interface over stdio (one message a line), sends each message in turn, waiting
// for the answer to those with an id, and returns the last answer's result.
func ask(ctx context.Context, command string, args []string, messages ...map[string]any) (json.RawMessage, error) {
	process := exec.CommandContext(ctx, command, args...)
	stdin, err := process.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := process.Start(); err != nil {
		return nil, err
	}
	defer func() { stdin.Close(); process.Process.Kill(); process.Wait() }()
	replyLines := bufio.NewScanner(stdout)
	replyLines.Buffer(nil, maxReplyLineBytes)
	var lastResult json.RawMessage
	for _, message := range messages {
		encoded, _ := json.Marshal(message)
		if _, err := stdin.Write(append(encoded, '\n')); err != nil {
			return nil, fmt.Errorf("%s: %v", command, err)
		}
		isNotification := message["id"] == nil
		if isNotification {
			continue
		}
		reply, err := awaitReply(ctx, command, replyLines, message["id"])
		if err != nil {
			return nil, err
		}
		if reply.Error != nil {
			errorText := reply.Error.Message
			if detail, ok := reply.Error.Data.(string); ok && detail != "" {
				errorText += ": " + detail
			}
			return nil, errors.New(errorText)
		}
		lastResult = reply.Result
	}
	return lastResult, nil
}

// awaitReply skips the lines that are not the reply to requestID: notifications, and lines that are not JSON.
func awaitReply(ctx context.Context, command string, replyLines *bufio.Scanner, requestID any) (jsonRPCReply, error) {
	for replyLines.Scan() {
		var reply jsonRPCReply
		if json.Unmarshal(replyLines.Bytes(), &reply) == nil && fmt.Sprint(reply.ID) == fmt.Sprint(requestID) {
			return reply, nil
		}
	}
	if ctx.Err() != nil {
		return jsonRPCReply{}, fmt.Errorf("%s did not answer in time", command)
	}
	return jsonRPCReply{}, fmt.Errorf("%s stopped without answering", command)
}

func capitalized(planName string) string {
	if planName == "" {
		return ""
	}
	return strings.ToUpper(planName[:1]) + planName[1:]
}
