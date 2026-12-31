package direct

import (
	"context"
	"database/sql"
	"encoding/binary"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

func writeLog(t *testing.T, name string, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var discardLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func nothingHidden(string) bool { return false }

func openStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	usageStore, err := store.Open(filepath.Join(dir, "loom.db"), discardLog)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { usageStore.Close() })
	return usageStore
}

func TestEverySourceIsPricedFromAMakersCatalog(t *testing.T) {
	for _, source := range sources {
		if source.Catalog != "" && !slices.Contains(vendors.MakerCatalogs(), source.Catalog) {
			t.Errorf("%s: %q is no maker's catalog", source.Agent.Name, source.Catalog)
		}
	}
}

func TestClaudeCountsAStreamedMessageOnceAndSkipsAnswersThroughLoom(t *testing.T) {
	path := writeLog(t, "s.jsonl",
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","timestamp":"2026-10-15T01:00:00Z","message":{"id":"msg_1","model":"claude-opus-5-5","usage":{"input_tokens":3,"cache_read_input_tokens":900,"cache_creation_input_tokens":50,"output_tokens":10}}}`,
		`{"type":"assistant","timestamp":"2026-10-15T01:00:02Z","message":{"id":"msg_1","model":"claude-opus-5-5","usage":{"input_tokens":3,"cache_read_input_tokens":900,"cache_creation_input_tokens":50,"cache_creation":{"ephemeral_1h_input_tokens":40,"ephemeral_5m_input_tokens":10},"output_tokens":400,"output_tokens_details":{"thinking_tokens":120}}}}`,
		`{"type":"assistant","timestamp":"2026-10-15T01:01:00Z","message":{"id":"msg_2","model":"deepseek-v4-pro","usage":{"input_tokens":5,"output_tokens":5}}}`)
	rows, err := readClaude(path)
	if err != nil {
		t.Fatal(err)
	}
	want := store.Usage{In: 3, Out: 400, CacheRead: 900, CacheWrite: 50, Reasoning: 120}
	if len(rows) != 1 || rows[0].Key != "msg_1" || rows[0].Usage != want || rows[0].HourCacheWriteTokens != 40 || !rows[0].Time.Equal(time.Date(2026, 10, 15, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("rows: %+v", rows)
	}
}

func TestCodexSkipsReplayedAndRepeatedCountsAndSessionsThroughLoom(t *testing.T) {
	tokenCount := func(at string, total, in, cached, out int) string {
		return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":` +
			strconv.Itoa(total) + `},"last_token_usage":{"input_tokens":` + strconv.Itoa(in) + `,"cached_input_tokens":` + strconv.Itoa(cached) +
			`,"output_tokens":` + strconv.Itoa(out) + `,"reasoning_output_tokens":2}}}}`
	}
	path := writeLog(t, "fork.jsonl",
		`{"timestamp":"2026-10-15T01:00:00.000Z","type":"session_meta","payload":{"id":"s1","forked_from_id":"s0","model_provider":"openai"}}`,
		`{"timestamp":"2026-10-15T01:00:00.001Z","type":"session_meta","payload":{"id":"s0","model_provider":"openai"}}`,
		`{"timestamp":"2026-10-15T01:00:00.002Z","type":"turn_context","payload":{"model":"gpt-5.6-terra"}}`,
		tokenCount("2026-10-15T01:00:00.005Z", 100, 90, 0, 10),
		tokenCount("2026-10-15T01:00:00.009Z", 300, 180, 80, 20),
		`{"timestamp":"2026-10-15T01:00:06.000Z","type":"turn_context","payload":{"model":"gpt-5.6-sol"}}`,
		`{"timestamp":"2026-10-15T01:00:06.100Z","type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"service_tier":"priority"}}}`,
		tokenCount("2026-10-15T01:00:09.000Z", 1000, 650, 600, 50),
		tokenCount("2026-10-15T01:00:09.500Z", 1000, 650, 600, 50),
		tokenCount("2026-10-15T01:00:12.000Z", 1100, 80, 0, 20))
	rows, err := readCodex(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Key != "s1:8" || rows[0].Model != "gpt-5.6-sol" || rows[0].PriceMultiplier != 2 ||
		rows[0].Usage != (store.Usage{In: 50, Out: 50, CacheRead: 600, Reasoning: 2}) || rows[1].Usage.In != 80 {
		t.Errorf("rows: %+v", rows)
	}

	loom := writeLog(t, "loom.jsonl",
		`{"timestamp":"2026-10-15T01:00:00Z","type":"session_meta","payload":{"id":"s2","model_provider":"loom"}}`,
		tokenCount("2026-10-15T01:00:05Z", 100, 90, 0, 10))
	if rows, err := readCodex(loom); err != nil || len(rows) != 0 {
		t.Errorf("through Loom: %+v %v", rows, err)
	}
}

func TestGrokCountsOnlyTurnsThatTellTheirCost(t *testing.T) {
	path := writeLog(t, "updates.jsonl",
		`{"timestamp":1792000000,"method":"_x.ai/session/update","params":{"sessionId":"g1","update":{"sessionUpdate":"agent_message_chunk"}}}`,
		`{"timestamp":1792000000,"method":"_x.ai/session/update","params":{"sessionId":"g1","update":{"sessionUpdate":"turn_completed","prompt_id":"p1","usage":{"modelUsage":{"grok-4.7-build":{"inputTokens":1000,"outputTokens":30,"cachedReadTokens":600,"cacheCreationTokens":0,"reasoningTokens":10,"modelCalls":3,"costUsdTicks":314214400}}}},"_meta":{"eventId":"g1-7","agentTimestampMs":1792000000123}}}`,
		`{"timestamp":1792000100,"method":"_x.ai/session/update","params":{"sessionId":"g1","update":{"sessionUpdate":"turn_completed","prompt_id":"p2","usage":{"modelUsage":{"deepseek-flash":{"inputTokens":500,"outputTokens":2,"modelCalls":1}}}},"_meta":{"eventId":"g1-9","agentTimestampMs":1792000100000}}}`)
	rows, err := readGrok(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Key != "g1-7:grok-4.7-build" || rows[0].Calls != 3 || !rows[0].Priced || rows[0].Cost != 0.03142144 ||
		rows[0].Usage != (store.Usage{In: 400, Out: 30, CacheRead: 600, Reasoning: 10}) || rows[0].Time.UnixMilli() != 1792000000123 {
		t.Errorf("rows: %+v", rows)
	}
}

func varintField(number int, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, uint64(number)<<pbWireTypeBits|pbVarintWire), value)
}

func bytesField(number int, content []byte) []byte {
	return append(binary.AppendUvarint(binary.AppendUvarint(nil, uint64(number)<<pbWireTypeBits|pbLengthPrefixWire), uint64(len(content))), content...)
}

func textField(number int, text string) []byte { return bytesField(number, []byte(text)) }

// A generation's usage and a failed attempt's, at its step's time; the attempt that answered, listed again among the
// attempts, once; the effort after the model's name is left out, a variant of Antigravity's own named by the name
// shown, a tier left out. Orchestra's worker is the model shown before its role; its orchestrator, shown as the role
// and the model's codename, is the model the makers sell under that codename, counted and priced with that model's
// other calls, and goes by the codename while the price book has none.
func TestAntigravity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conv1.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	const fieldLoomDoesNotRead = 1
	usage := func(messageID string, in, out, cacheRead, reasoning, visible uint64) []byte {
		return slices.Concat(varintField(fieldLoomDoesNotRead, 1418), varintField(usageInputField, in), varintField(usageOutputField, out),
			varintField(usageCacheReadField, cacheRead), varintField(usageReasoningField, reasoning), varintField(usageVisibleOutputField, visible),
			textField(usageMessageIDField, messageID))
	}
	generation := func(usage []byte, modelName string, more ...[]byte) []byte {
		chat := slices.Concat(bytesField(chatUsageField, usage), textField(chatModelNameField, modelName))
		return bytesField(generationChatField, slices.Concat(append([][]byte{chat}, more...)...))
	}
	shown := func(name string) []byte { return textField(chatShownModelNameField, name) }
	attempt := func(usage []byte) []byte { return bytesField(chatAttemptsField, bytesField(attemptUsageField, usage)) }
	retried := generation(usage("bot-2", 2772, 156, 34299, 28, 128), "gemini-4-argon-high",
		attempt(usage("bot-1", 100, 5, 0, 0, 5)),
		attempt(usage("bot-2", 2772, 156, 34299, 28, 128)),
		bytesField(chatKeyValuesField, slices.Concat(textField(keyValueKeyField, lastStepIndexKey), textField(keyValueValueField, "3"))))
	variant := generation(usage("bot-3", 10, 1, 0, 0, 1), "gemini-4-argon-b", shown("Gemini 4 Argon (High)"))
	tiered := generation(usage("bot-4", 20, 2, 0, 0, 2), "gemini-3.8-flash-tiered")
	worker := generation(usage("bot-5", 30, 3, 0, 0, 3), "gemini-flash-worker-agy", shown("Gemini 4 Hydrogen (Orchestrator)"))
	orchestrator := generation(usage("bot-6", 1000000, 100000, 2000000, 0, 100000), "gemini-pro-orchestrator", shown("Orchestrator (Carbon)"))
	carbon := generation(usage("bot-7", 1000000, 0, 0, 0, 0), "gemini-4-carbon", shown("Gemini 4 Carbon (Medium)"))
	versionedRaw := generation(usage("bot-8", 1000000, 0, 0, 0, 0), "gemini-4-carbon", shown("Gemini Carbon (Medium)"))
	versionlessOnly := generation(usage("bot-9", 1000000, 0, 0, 0, 0), "", shown("Gemini Carbon (High)"))
	helium := generation(usage("bot-10", 1000000, 0, 0, 0, 0), "gemini-helium", shown("Gemini Helium (High)"))
	step := bytesField(stepStartedAtField, slices.Concat(varintField(timestampSecondsField, 1791949564), varintField(timestampNanosecondField, 270197000)))
	for _, createTable := range []string{
		`CREATE TABLE steps (idx integer PRIMARY KEY, metadata blob)`,
		`CREATE TABLE gen_metadata (idx integer PRIMARY KEY, data blob)`,
	} {
		if _, err := db.Exec(createTable); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES (3, ?)`, step); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gen_metadata VALUES (0, ?), (1, ?), (2, ?), (3, ?), (4, ?), (5, ?), (6, ?), (7, ?), (8, ?)`, retried, variant, tiered, worker, orchestrator, carbon, versionedRaw, versionlessOnly, helium); err != nil {
		t.Fatal(err)
	}
	db.Close()

	rows, err := readAntigravity(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 10 || rows[0].Key != "conv1:bot-2" || rows[0].Model != "gemini-4-argon" ||
		rows[0].Usage != (store.Usage{In: 2772, Out: 156, CacheRead: 34299, Reasoning: 28}) ||
		!rows[0].Time.Equal(time.Unix(1791949564, 270197000)) || rows[1].Usage.In != 100 ||
		rows[2].Model != "gemini-4-argon" || rows[3].Model != "gemini-3.8-flash" ||
		rows[4].Model != "gemini-4-hydrogen" || rows[5].Model != "codename:carbon" || rows[6].Model != "gemini-4-carbon" ||
		rows[7].Model != "gemini-4-carbon" || rows[8].Model != "gemini-carbon" || rows[9].Model != "gemini-helium" {
		t.Errorf("rows: %+v", rows)
	}

	usageStore := openStore(t, dir)
	ctx := context.Background()
	source := sourceNamed("antigravity")
	source.LogFiles = func(string) ([]string, error) { return []string{path}, nil }
	scan(ctx, usageStore, discardLog, source, map[string]string{})
	groupByModel := func(book *listprice.Book) map[string]store.Group {
		got, err := Usage(ctx, usageStore, book, time.Unix(0, 0), nil, nothingHidden)
		if err != nil || len(got) != 1 {
			t.Fatalf("usage: %+v, %v", got, err)
		}
		groups := map[string]store.Group{}
		for _, modelGroup := range got[0].Models {
			groups[modelGroup.Name] = modelGroup
		}
		return groups
	}
	if groups := groupByModel(nil); groups["carbon"].Calls != 1 || groups["carbon"].Unpriced != 1 ||
		groups["gemini-carbon"].Calls != 1 || groups["gemini-carbon"].Unpriced != 1 || groups["gemini-4-carbon"].Calls != 2 {
		t.Errorf("without a price book the orchestrator goes by its codename and versionless names stay unpriced: %+v", groups)
	}
	prices := `{"fetched":"2026-11-18T00:00:00Z","vendors":{"google":{
		"gemini-4-carbon":{"unit":"mtok","in":2,"out":10,"cache_read":0.1,"currency":"USD"},
		"gemini-4-hydrogen":{"unit":"mtok","in":1.5,"out":7.5,"cache_read":0.075,"currency":"USD"},
		"gemini-helium":{"unit":"mtok","in":1.5,"out":7.5,"currency":"USD"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "list-prices.json"), []byte(prices), 0o600); err != nil {
		t.Fatal(err)
	}
	groups := groupByModel(listprice.Open(dir))
	const orchestratorCost = 1*2 + 0.1*10 + 2*0.1 // 1M in at 2, 100k out at 10, 2M read from cache at 0.1
	const carbonOwnCost = 1 * 2                   // 1M in at 2
	if carbon, ok := groups["gemini-4-carbon"]; !ok || carbon.Calls != 4 || carbon.Unpriced != 0 ||
		math.Abs(carbon.Cost["USD"]-(orchestratorCost+3*carbonOwnCost)) > 1e-9 ||
		groups["gemini-helium"].Calls != 1 || groups["gemini-helium"].Unpriced != 0 || math.Abs(groups["gemini-helium"].Cost["USD"]-1.5) > 1e-9 ||
		len(groups) != 5 {
		t.Errorf("the orchestrator and versionless display name are priced as the model of their codename: %+v", groups)
	}
}

func TestPiCountsAnswersOnAnAgentsPlanUnderThatAgent(t *testing.T) {
	path := writeLog(t, "s1.jsonl",
		`{"type":"message","id":"m1","timestamp":"2026-10-28T05:53:55Z","message":{"role":"assistant","provider":"google-antigravity","model":"gemini-4-argon","usage":{"input":2091,"output":64,"cacheRead":10335,"reasoningTokens":38}}}`,
		`{"type":"message","id":"m2","timestamp":"2026-10-28T05:54:00Z","message":{"role":"assistant","provider":"xai-oauth","model":"grok-4.7","usage":{"input":100,"output":10,"reasoning":4}}}`,
		`{"type":"message","id":"m3","timestamp":"2026-10-28T05:55:00Z","message":{"role":"assistant","provider":"xai-oauth","model":"grok-4.7","stopReason":"aborted","usage":{"input":0,"output":0}}}`,
		`{"type":"message","id":"m4","timestamp":"2026-10-28T05:56:00Z","message":{"role":"assistant","provider":"loom","model":"deepseek/deepseek-flash","usage":{"input":50,"output":5}}}`)
	rows, err := readPi(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Source != "antigravity" || rows[0].Key != "s1:m1" || rows[0].Model != "gemini-4-argon" ||
		rows[0].Usage != (store.Usage{In: 2091, Out: 64, CacheRead: 10335, Reasoning: 38}) ||
		rows[1].Source != "grok" || rows[1].Key != "s1:m2" || rows[1].Usage.Reasoning != 4 {
		t.Errorf("rows: %+v", rows)
	}
	usageStore := openStore(t, t.TempDir())
	scan(context.Background(), usageStore, discardLog,
		Source{Agent: known.OMP, LogFiles: func(string) ([]string, error) { return []string{path}, nil }, ReadLog: readPi}, map[string]string{})
	got, err := Usage(context.Background(), usageStore, nil, time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), nil, nothingHidden)
	if err != nil || len(got) != 2 || got[0].Agent != "antigravity" || got[1].Agent != "grok" {
		t.Errorf("usage by plan's agent: %+v, %v", got, err)
	}
}

// A log read again when it changed, or how it is read did, writes over its rows, not beside them, and a row another
// log holds less of stays; Usage sums by agent, pricing at list price a model the agent gave no cost for, its writes
// to a cache kept an hour at twice the input price; with no prices, unpriced.
func TestScan(t *testing.T) {
	usageStore := openStore(t, t.TempDir())
	ctx := context.Background()
	answerLine := func(id string, out int) string {
		return `{"type":"assistant","timestamp":"2026-10-15T01:00:00Z","message":{"id":"` + id + `","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":` + strconv.Itoa(out) +
			`,"cache_creation_input_tokens":1000,"cache_creation":{"ephemeral_1h_input_tokens":600}}}}`
	}
	path := writeLog(t, "s.jsonl", answerLine("m1", 5))
	subagentCopyOfUnfinishedAnswer := writeLog(t, "agent-a1.jsonl", answerLine("m1", 2))
	source := Source{Agent: known.ClaudeCode, Catalog: "anthropic", LogFiles: func(string) ([]string, error) { return []string{path, subagentCopyOfUnfinishedAnswer}, nil }, ReadLog: readClaude}
	stampByPath := map[string]string{}
	scan(ctx, usageStore, discardLog, source, stampByPath)
	if err := os.WriteFile(path, []byte(answerLine("m1", 7)+"\n"+answerLine("m2", 1)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	scan(ctx, usageStore, discardLog, source, stampByPath)

	day := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	hourStarts := []time.Time{day, day.Add(time.Hour), day.Add(2 * time.Hour)}
	if got, err := Usage(ctx, usageStore, nil, day, hourStarts, func(name string) bool { return name == "claude-code" }); err != nil || len(got) != 0 {
		t.Errorf("an agent hidden has no usage: %+v, %v", got, err)
	}
	got, err := Usage(ctx, usageStore, nil, day, hourStarts, nothingHidden)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Claude Code" || got[0].Agent != "claude-code" || got[0].Logo != "claudecode" || got[0].Calls != 2 || got[0].In != 20 || got[0].Out != 8 || got[0].Unpriced != 2 {
		t.Errorf("usage: %+v", got)
	}
	// Both calls are at 01:00, in the second hour.
	if series := got[0].Series; len(series) != 3 || series[0].Calls != 0 || series[1].Calls != 2 || series[2].Calls != 0 {
		t.Errorf("series: %+v", series)
	}
	if models := got[0].Models; len(models) != 1 || models[0].Name != "claude-opus-5-5" || models[0].Calls != 2 || models[0].Out != 8 {
		t.Errorf("models: %+v", models)
	}
	dir := t.TempDir()
	prices := `{"fetched":"2026-10-15T00:00:00Z","vendors":{"anthropic":{"claude-opus-5-5":{"unit":"mtok","in":4,"out":20,"cache_read":0.2,"cache_write":5,"currency":"USD"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "list-prices.json"), []byte(prices), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Usage(ctx, usageStore, listprice.Open(dir), day, hourStarts, nothingHidden)
	// 20 in at 4, 8 out at 20, 800 five-minute writes at 5, 1200 hour writes at 8
	if want := (20*4 + 8*20 + 800*5 + 1200*8) / 1e6; err != nil || len(got) != 1 || got[0].Unpriced != 0 || math.Abs(got[0].Cost["USD"]-want) > 1e-12 ||
		math.Abs(got[0].Series[1].Cost["USD"]-want) > 1e-12 || math.Abs(got[0].Models[0].Cost["USD"]-want) > 1e-12 {
		t.Errorf("priced: %+v %v, want %v", got, err, want)
	}
	if saved, _ := usageStore.DirectStamps(ctx); saved[path] != stampByPath[path] || saved[path] == "" {
		t.Errorf("stamps: %v, kept %v", saved, stampByPath)
	}
	source.ParserVersion = "2"
	scan(ctx, usageStore, discardLog, source, stampByPath)
	if saved, _ := usageStore.DirectStamps(ctx); !strings.HasPrefix(saved[path], "2 ") {
		t.Errorf("a log not read again when how it is read changed: %v", saved)
	}
}

func TestUsageForPeriodPopulatesGridAndHoursAndMergesWithLoomCalls(t *testing.T) {
	ctx := context.Background()
	usageStore := openStore(t, t.TempDir())
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 8, 15, 24, 0, 0, loc) // Tuesday 15:24

	if err := usageStore.Insert(ctx, store.Call{
		Time:     now,
		Model:    "ds/flash",
		Provider: "ds",
		Status:   200,
		Usage:    store.Usage{In: 100, Out: 50},
		Cost:     0.2,
		Currency: "USD",
		Priced:   true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := usageStore.PutDirect(ctx, "antigravity", "/ag.db", "1", []store.Direct{
		{
			Key:      "today-slot",
			Time:     now,
			Model:    "gemini-4-carbon",
			Calls:    3,
			Usage:    store.Usage{In: 1200, Out: 300},
			Cost:     1.5,
			Currency: "USD",
			Priced:   true,
		},
		{
			Key:      "week-ago-slot",
			Time:     now.AddDate(0, 0, -20),
			Model:    "gemini-4-carbon",
			Calls:    2,
			Usage:    store.Usage{In: 800, Out: 200},
			Cost:     1.0,
			Currency: "USD",
			Priced:   true,
		},
	}); err != nil {
		t.Fatal(err)
	}

	for _, period := range []store.Period{store.Today, store.Week, store.Month} {
		rep, err := usageStore.Usage(ctx, period, now)
		if err != nil {
			t.Fatal(err)
		}
		rep.Direct, err = UsageForPeriod(ctx, usageStore, nil, period, rep.Since, rep.BucketStarts(), nothingHidden)
		if err != nil {
			t.Fatal(err)
		}
		grid := rep.GridWithDirect()
		switch period {
		case store.Today:
			if len(grid) != 7 || len(grid[0]) != 24 || grid[5][15].Calls != 4 || grid[5][15].In != 1300 || grid[5][15].Out != 350 {
				t.Fatalf("today merged grid[5][15] = %+v", grid[5][15])
			}
		case store.Week:
			const tuesday = 1
			if grid != nil {
				t.Fatalf("7d should omit duplicate grid: %+v", grid)
			}
			hours := rep.HoursWithDirect()
			if len(hours) != 7 || len(hours[0]) != 24 || hours[tuesday][15].Calls != 4 || hours[tuesday][15].In != 1300 {
				t.Fatalf("7d merged hours[tuesday][15] = %+v", hours[tuesday][15])
			}
		case store.Month:
			const tuesday, wednesday = 1, 2
			if grid != nil {
				t.Fatalf("30d should omit duplicate grid: %+v", grid)
			}
			hours := rep.HoursWithDirect()
			if len(hours) != 7 || len(hours[0]) != 24 || hours[tuesday][15].Calls != 4 || hours[wednesday][15].Calls != 2 || hours[wednesday][15].In != 800 {
				t.Fatalf("30d merged hours: tue=%+v wed=%+v", hours[tuesday][15], hours[wednesday][15])
			}
		}
	}
}
