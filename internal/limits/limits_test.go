package limits

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// inUTC makes windows compare by the instant alone: reflect.DeepEqual tells time zones apart.
func inUTC(windows []Window) []Window {
	for i := range windows {
		windows[i].ResetsAt = windows[i].ResetsAt.UTC()
	}
	return windows
}

func makeStale(r *Reader, key string) {
	entry := r.lastEntryByKey[key]
	entry.AskedAt = time.Time{}
	r.lastEntryByKey[key] = entry
}

func timeAt(rfc3339 string) time.Time {
	parsed, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		panic(err)
	}
	return parsed
}

func TestClaudeWindowsComeFromItsStatuslineAndItsPlanFromItsLogin(t *testing.T) {
	defer func(original []source) { sources = original }(sources)
	sources = []source{{name: "claude-code", title: "Claude Code", kind: KindAgent, command: "sh", errorUntilWindowsPushed: "none passed on yet", readPlan: func(context.Context) (string, []Window, error) {
		return "Ultra", nil, nil
	}}}
	ctx := context.Background()
	if got, _ := (&Reader{}).Read(ctx, nil, WaitForReading); got[0].Plan != "Ultra" || got[0].Error == "" || len(got[0].Windows) != 0 {
		t.Errorf("nothing passed on yet: %+v", got[0])
	}
	path := filepath.Join(t.TempDir(), "limits.json")
	r := &Reader{Path: path}
	// As Claude Code 2.1.285 hands it to its statusline, other members left out.
	input := `{"model":{"id":"claude-opus-5-5"},"rate_limits":{"five_hour":{"used_percentage":6,"resets_at":1790778000},
	"seven_day":{"used_percentage":19,"resets_at":1791136800}}}`
	inputWithoutRateLimits := `{"model":{"id":"glm-5.2"}}`
	for _, statuslineInput := range []string{input, inputWithoutRateLimits} {
		if err := r.TakeClaudeStatusline([]byte(statuslineInput)); err != nil {
			t.Fatal(err)
		}
	}
	if r.TakeClaudeStatusline([]byte("{")) == nil {
		t.Error("an input that is not JSON is an error")
	}
	want := []Window{{Minutes: 300, UsedPercent: 6, ResetsAt: time.Unix(1790778000, 0).UTC()}, {Minutes: 10080, UsedPercent: 19, ResetsAt: time.Unix(1791136800, 0).UTC()}}
	got, _ := r.Read(ctx, nil, WaitForReading)
	if got[0].Plan != "Ultra" || got[0].Error != "" || got[0].CheckedAt.IsZero() || !reflect.DeepEqual(inUTC(got[0].Windows), want) {
		t.Errorf("%+v", got[0])
	}
	if got, _ := (&Reader{Path: path}).Read(ctx, nil, ShowLastReading); !reflect.DeepEqual(inUTC(got[0].Windows), want) {
		t.Errorf("from the file: %+v", got[0])
	}
	if plan := claudePlan(claudeLogin{SubscriptionType: "max", RateLimitTier: "default_claude_max_20x"}); plan != "Ultra" {
		t.Error(plan)
	}
	if plan := claudePlan(claudeLogin{SubscriptionType: "max", RateLimitTier: "default_claude_max_5x"}); plan != "Max" {
		t.Error(plan)
	}
	// Not signed in to a Claude plan (an API key, another provider's API): no row, not an error asking to log in.
	sources[0].readPlan = func(context.Context) (string, []Window, error) { return "", nil, errNoPlan }
	if got, _ := (&Reader{}).Read(ctx, nil, WaitForReading); len(got) != 0 {
		t.Errorf("no plan, no row: %+v", got)
	}
	// Signed in by CLAUDE_CODE_OAUTH_TOKEN there is no login to find, but limits passed on make a row, before
	// and after the plan is read, and from the file.
	path = filepath.Join(t.TempDir(), "limits.json")
	r = &Reader{Path: path}
	if got, _ := r.Read(ctx, nil, WaitForReading); len(got) != 0 {
		t.Errorf("no plan, no row: %+v", got)
	}
	if err := r.TakeClaudeStatusline([]byte(input)); err != nil {
		t.Fatal(err)
	}
	for _, fresh := range []bool{false, true} {
		mode := WaitForReading
		if fresh {
			mode = ForceFreshReading
			time.Sleep(freshReadMinGap)
		}
		if got, _ := r.Read(ctx, nil, mode); len(got) != 1 || got[0].Plan != "" || got[0].Error != "" || !reflect.DeepEqual(inUTC(got[0].Windows), want) {
			t.Errorf("limits passed on with no login found (fresh %v): %+v", fresh, got)
		}
	}
	if got, _ := (&Reader{Path: path}).Read(ctx, nil, ShowLastReading); len(got) != 1 || !reflect.DeepEqual(inUTC(got[0].Windows), want) {
		t.Errorf("from the file: %+v", got)
	}
}

func TestCodexFreePlanHasOneThirtyDayWindow(t *testing.T) {
	// As Codex's app server answered a Free account.
	answer := `{"ordinaryUsageAllowed":true,"rateLimits":{"limitId":"codex","primary":{"usedPercent":9,"windowDurationMins":43200,"resetsAt":1792302729},
	"secondary":null,"credits":{"hasCredits":false,"unlimited":false,"balance":null},"planType":"free"}}`
	plan, got, err := parseCodex(json.RawMessage(answer))
	if err != nil || plan != "Free" || !reflect.DeepEqual(inUTC(got), []Window{{Minutes: 43200, UsedPercent: 9, ResetsAt: time.Unix(1792302729, 0).UTC()}}) {
		t.Errorf("%q %+v %v", plan, got, err)
	}
}

func TestGrokAllowanceIsAShareOfTheWeeksCredits(t *testing.T) {
	// As grok's x.ai/billing answered a SuperGrok account.
	answer := `{"config":{"creditUsagePercent":6.0,"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","start":"2026-09-25T01:54:53.872429+00:00",
	"end":"2026-10-02T01:54:53.872429+00:00"},"isUnifiedBillingUser":true},"subscription_tier":"SuperGrok"}`
	plan, got, err := parseGrok(json.RawMessage(answer))
	if err != nil || plan != "SuperGrok" || !reflect.DeepEqual(inUTC(got), []Window{{Minutes: 10080, UsedPercent: 6, ResetsAt: timeAt("2026-10-02T01:54:53.872429Z")}}) {
		t.Errorf("%q %+v %v", plan, got, err)
	}
}

func TestAntigravityWindowsAreGroupedByModelsTheShortestFirst(t *testing.T) {
	// agy 1.3.3's /usage on 2026-10-12, which tells the weekly limit first.
	usageJSON := []byte(`{"conversation_id":"","status":"SUCCESS","response":"...","command":{"name":"usage","data":{"groups":[
	{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.75,"reset_time":"2026-10-19T02:18:23Z"},
		{"id":"gemini-5h","window":"5h","remaining_fraction":0.5,"reset_time":"2026-10-12T07:18:23Z"}]},
	{"name":"Claude and GPT models","buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":1,"reset_time":"2026-10-19T02:24:38Z"},
		{"id":"3p-5h","window":"5h","remaining_fraction":1,"reset_time":"2026-10-12T07:24:38Z"}]}]}}}`)
	plan, got, err := parseAntigravity(usageJSON)
	want := []Window{
		{Minutes: 300, UsedPercent: 50, ResetsAt: timeAt("2026-10-12T07:18:23Z"), Group: "Gemini"},
		{Minutes: 10080, UsedPercent: 25, ResetsAt: timeAt("2026-10-19T02:18:23Z"), Group: "Gemini"},
		{Minutes: 300, UsedPercent: 0, ResetsAt: timeAt("2026-10-12T07:24:38Z"), Group: "Claude and GPT"},
		{Minutes: 10080, UsedPercent: 0, ResetsAt: timeAt("2026-10-19T02:24:38Z"), Group: "Claude and GPT"},
	}
	if err != nil || plan != "" || !reflect.DeepEqual(inUTC(got), want) {
		t.Errorf("%q %+v %v", plan, got, err)
	}

	exhaustedJSON := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	{"name":"Claude and GPT models","buckets":[
		{"id":"3p-weekly","window":"weekly","remaining_fraction":0,"reset_time":"2026-12-09T09:35:47Z"},
		{"id":"3p-5h","window":"5h","disabled":true,"remaining_fraction":0.83}]}]}}}`)
	_, exhaustedGot, err := parseAntigravity(exhaustedJSON)
	if err != nil || len(exhaustedGot) != 2 || !exhaustedGot[0].Paused || !exhaustedGot[0].ResetsAt.UTC().Equal(timeAt("2026-12-09T09:35:47Z")) {
		t.Errorf("disabled 5h bucket should inherit weekly reset time: %+v %v", exhaustedGot, err)
	}

	unstartedJSON := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	{"name":"Gemini models","buckets":[
		{"id":"weekly","window":"weekly","remaining_fraction":0.6,"reset_time":"2026-12-15T09:35:47Z"},
		{"id":"5h","window":"5h","remaining_fraction":1}]}]}}}`)
	_, unstartedGot, err := parseAntigravity(unstartedJSON)
	if err != nil || len(unstartedGot) != 2 || unstartedGot[0].Paused || !unstartedGot[0].ResetsAt.IsZero() {
		t.Errorf("a 5h window that is not paused should keep no reset time: %+v %v", unstartedGot, err)
	}
}

func TestAskSkipsNotificationsAndReturnsARepliedErrorAsItsMessage(t *testing.T) {
	ctx := context.Background()
	server := `printf '{"id":1,"result":{}}\n{"method":"note"}\n{"id":2,"result":{"ok":true}}\n'; cat >/dev/null`
	result, err := ask(ctx, "sh", []string{"-c", server}, map[string]any{"id": 1}, map[string]any{"method": "initialized"}, map[string]any{"id": 2})
	if err != nil || string(result) != `{"ok":true}` {
		t.Errorf("%s %v", result, err)
	}
	server = `printf '{"id":1,"error":{"code":-32603,"message":"Internal error","data":"Billing service error: 401"}}\n'; cat >/dev/null`
	if _, err := ask(ctx, "sh", []string{"-c", server}, map[string]any{"id": 1}); err == nil || err.Error() != "Internal error: Billing service error: 401" {
		t.Error(err)
	}
	if _, err := ask(ctx, "sh", []string{"-c", "exit 0"}, map[string]any{"id": 1}); err == nil {
		t.Error("a server that stops without answering is an error")
	}
}

// A page gets what was read last at once, the first time a row with nothing in it, while the agents are read
// in the background; the reading outlives Loom in the file, and is read again only when readingMaxAge old.
func TestReader(t *testing.T) {
	readCount := 0
	defer func(original []source) { sources = original }(sources)
	sources = []source{{name: "a", title: "A", kind: KindAgent, command: "sh", readPlan: func(context.Context) (string, []Window, error) {
		readCount++
		return "Pro", []Window{{Minutes: 300, UsedPercent: 40}}, nil
	}}}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "limits.json")
	r := &Reader{Path: path}
	got, reading := r.Read(ctx, nil, ShowLastReading)
	if !reading || len(got) != 1 || got[0].Name != "a" || len(got[0].Windows) != 0 {
		t.Fatalf("first: %+v %v", got, reading)
	}
	got, reading = r.Read(ctx, nil, WaitForReading)
	if reading || got[0].Plan != "Pro" || got[0].Windows[0].UsedPercent != 40 || got[0].CheckedAt.IsZero() {
		t.Fatalf("waited: %+v %v", got, reading)
	}
	readerAfterRestart := &Reader{Path: path}
	got, reading = readerAfterRestart.Read(ctx, nil, ShowLastReading)
	if reading || got[0].Plan != "Pro" || readCount != 1 {
		t.Fatalf("from the file: %+v %v, %d reads", got, reading, readCount)
	}
	if _, reading = readerAfterRestart.Read(ctx, nil, ForceFreshReading); reading || readCount != 1 {
		t.Errorf("fresh within three seconds read again: %d reads", readCount)
	}
}

// Zhipu's API provider is not asked, though it shares the plan's key.
func TestPlansAskEachKeyOnceForAVendor(t *testing.T) {
	catalog, err := provider.Parse([]byte(`{"providers": [
		{"id": "kimi-code", "preset": "kimi-code", "key_env": "KIMI", "models": ["k3"]},
		{"id": "zhipu", "preset": "zhipu", "key_env": "ZHIPU", "models": ["glm"]},
		{"id": "zhipu-coding", "preset": "zhipu-coding", "key_env": "ZHIPU", "models": ["glm"]},
		{"id": "moonshot", "preset": "moonshot", "key_env": "MOONSHOT", "models": ["kimi-k3"]},
		{"id": "nokey", "preset": "kimi-code-global", "key_env": "UNSET", "models": ["k3"]}]}`),
		func(env string) (string, bool) {
			return map[string]string{"KIMI": "a", "ZHIPU": "b", "MOONSHOT": "c"}[env], env != "UNSET"
		})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range plans(catalog) {
		names = append(names, s.name)
	}
	if strings.Join(names, ",") != "kimi-code,zhipu-coding" {
		t.Error(names)
	}
}

func TestBalancesAreOfProvidersWithAKeyAndOfDreaminaWhichNeedsNone(t *testing.T) {
	catalog, err := provider.Parse([]byte(`{"providers": [
		{"id": "deepseek", "preset": "deepseek", "key_env": "DS", "models": ["deepseek-flash"]},
		{"id": "openrouter", "preset": "openrouter", "key_env": "OR", "models": ["x-ai/grok-4.7"]},
		{"id": "moonshot", "preset": "moonshot", "key_env": "MOONSHOT", "models": ["kimi-k3"]},
		{"id": "kimi-code", "preset": "kimi-code", "key_env": "KIMI", "models": ["k3"]},
		{"id": "nokey", "preset": "deepseek", "key_env": "UNSET", "models": ["deepseek-flash"]},
		{"id": "dreamina", "preset": "dreamina", "models": [{"id": "5.0", "kind": "image"}]}]}`),
		func(env string) (string, bool) {
			if env == "UNSET" {
				return "", false
			}
			return "a", true
		})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range balances(catalog) {
		names = append(names, s.name+":"+string(s.kind))
	}
	if strings.Join(names, ",") != "deepseek:balance,openrouter:balance,moonshot:balance,dreamina:balance" {
		t.Error(names)
	}
}

// Grok leaves its tier out of an answer now and then.
func TestReaderKeepsThePlanNameWhenAReadingHasNone(t *testing.T) {
	plan := "SuperGrok"
	defer func(original []source) { sources = original }(sources)
	sources = []source{{name: "grok", title: "Grok", kind: KindAgent, command: "sh", readPlan: func(context.Context) (string, []Window, error) {
		return plan, []Window{{Minutes: 10080, UsedPercent: 3}}, nil
	}}}
	ctx := context.Background()
	r := &Reader{}
	r.Read(ctx, nil, WaitForReading)
	plan = ""
	makeStale(r, "grok")
	got, _ := r.Read(ctx, nil, WaitForReading)
	if len(got) != 1 || got[0].Plan != "SuperGrok" || got[0].Windows[0].UsedPercent != 3 {
		t.Errorf("%+v", got)
	}
}

func TestReaderKeepsTheLastBalanceWhenAReadFails(t *testing.T) {
	isDown := false
	defer func(original []source) { sources = original }(sources)
	sources = []source{{name: "deepseek", title: "DeepSeek", kind: KindBalance, command: "sh", readBalance: func(context.Context) (*Balance, error) {
		if isDown {
			return nil, errors.New("down")
		}
		return &Balance{Currency: "CNY", Amount: 93.43}, nil
	}}}
	ctx := context.Background()
	r := &Reader{}
	got, _ := r.Read(ctx, nil, WaitForReading)
	if len(got) != 1 || got[0].Kind != KindBalance || got[0].Balance == nil || got[0].Balance.Amount != 93.43 || len(got[0].Windows) != 0 {
		t.Fatalf("%+v", got)
	}
	isDown = true
	makeStale(r, "balance:deepseek")
	got, _ = r.Read(ctx, nil, WaitForReading)
	if got[0].Error != "down" || got[0].Balance == nil || got[0].Balance.Amount != 93.43 {
		t.Errorf("%+v", got[0])
	}
}
