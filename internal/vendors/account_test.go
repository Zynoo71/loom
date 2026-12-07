package vendors

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// The balances as DeepSeek, OpenRouter and Kimi's API answered on 2026-10-06.
func TestParseBalances(t *testing.T) {
	credits, used := 18.65, 6.441668345 // what is left is worked out as the code does, in float64
	parseMoonshotCNY := func(body []byte) (*Balance, error) { return parseMoonshotBalance(body, "CNY") }
	for _, tc := range []struct {
		parse func([]byte) (*Balance, error)
		body  string
		want  Balance
	}{
		{parseDeepSeekBalance, `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"93.43","granted_balance":"0.00","topped_up_balance":"93.43"}]}`,
			Balance{"CNY", 93.43, []Part{{"Topped up", 93.43}, {"Granted", 0}}}},
		{parseOpenRouterBalance, `{"data":{"total_credits":18.65,"total_usage":6.441668345}}`,
			Balance{"USD", credits - used, []Part{{"Credits", credits}, {"Used", used}}}},
		{parseMoonshotCNY, `{"code":0,"data":{"available_balance":16.621618,"voucher_balance":0,"cash_balance":16.621618},"scode":"0x0","status":true}`,
			Balance{"CNY", 16.621618, []Part{{"Cash", 16.621618}, {"Vouchers", 0}}}},
	} {
		got, err := tc.parse([]byte(tc.body))
		if err != nil || !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%+v %v", got, err)
		}
		if _, err := tc.parse([]byte(`{"error":"no"}`)); err == nil {
			t.Errorf("%s: no error on another answer", tc.body[:20])
		}
	}
}

// Kimi Code's usages as it answered on 2026-09-29: five hours and the month (the plan's total), no week.
func TestParseKimiCodeWindows(t *testing.T) {
	body := `{"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","used":"3"}}],
	"usages":{"limit_5h":{"used_ratio":0.033402,"reset_time":"2026-09-29T10:55:27Z"},
	"limit_month_total":{"used_ratio":0.1383,"reset_time":"2026-10-19T00:00:00Z"},"limit_month_code":{"used_ratio":0.0015,"reset_time":"2026-10-19T00:00:00Z"}}}`
	got, err := parseKimiCodeWindows([]byte(body))
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	at := func(rfc3339 string) time.Time { parsed, _ := time.Parse(time.RFC3339, rfc3339); return parsed }
	for i, want := range []Window{{Minutes: 300, UsedPercent: 3.3402, ResetsAt: at("2026-09-29T10:55:27Z")}, {Minutes: 43200, IsCalendarMonth: true, UsedPercent: 13.83, ResetsAt: at("2026-10-19T00:00:00Z")}} {
		window := got[i]
		if window.Minutes != want.Minutes || window.IsCalendarMonth != want.IsCalendarMonth || math.Abs(window.UsedPercent-want.UsedPercent) > 1e-9 || !window.ResetsAt.Equal(want.ResetsAt) {
			t.Errorf("%d: %+v", i, window)
		}
	}
}

// The GLM Coding Plan as it answered a Max account on 2026-09-29; errors come as HTTP 200, and an account on no
// plan reads none.
func TestParseZhipuPlan(t *testing.T) {
	body := `{"code":200,"msg":"操作成功","data":{"limits":[{"type":"CREDIT_LIMIT","unit":3,"number":5,"usage":28000,"currentValue":4991,
	"remaining":23008,"percentage":17,"nextResetTime":1790681129665},{"type":"CREDIT_LIMIT","unit":6,"number":1,"percentage":36,
	"nextResetTime":1790924337998}],"level":"max"},"success":true}`
	plan, got, err := parseZhipuPlan([]byte(body))
	want := []Window{{Minutes: 300, UsedPercent: 17, ResetsAt: time.UnixMilli(1790681129665)}, {Minutes: 10080, UsedPercent: 36, ResetsAt: time.UnixMilli(1790924337998)}}
	if err != nil || plan != "Max" || len(got) != 2 {
		t.Fatalf("%q %+v %v", plan, got, err)
	}
	for i := range want {
		if got[i].Minutes != want[i].Minutes || got[i].UsedPercent != want[i].UsedPercent || !got[i].ResetsAt.Equal(want[i].ResetsAt) {
			t.Errorf("%d: %+v", i, got[i])
		}
	}
	if _, _, err := parseZhipuPlan([]byte(`{"code":401,"msg":"令牌已过期","success":false}`)); err == nil || !strings.Contains(err.Error(), "令牌已过期") {
		t.Error(err)
	}
	if _, _, err := parseZhipuPlan([]byte(`{"code":200,"data":{"limits":[]},"success":true}`)); err != ErrNoPlan {
		t.Error(err)
	}
}

// A balance is asked on the provider's own site: Kimi's global one answers in dollars.
func TestBalanceOnItsSite(t *testing.T) {
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/users/me/balance" || r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, `{"code":0,"data":{"available_balance":49.58894,"voucher_balance":46.58893,"cash_balance":3.00001},"scode":"0x0","status":true}`)
	}))
	defer fakeUpstream.Close()
	p := &provider.Provider{Vendor: "moonshot", OnGlobalSite: true, Bases: map[provider.Protocol]string{provider.Anthropic: fakeUpstream.URL + "/anthropic"}}
	got, err := Of(p).Balance(p)(context.Background(), "k")
	if err != nil || got.Currency != "USD" || got.Amount != 49.58894 {
		t.Errorf("%+v %v", got, err)
	}
	if (openAICompatible{}).Balance(p) != nil {
		t.Error("a vendor that tells no balance has no reader")
	}
}

// The Agent Plan as arkcli 1.0.25 told it on 2026-10-08, in fuel points; the Coding Plan's 5 hours are its session.
func TestParseArkPlan(t *testing.T) {
	plan, windows, err := parseArkPlan([]byte(`{"viewer":{"auth_method":"sso"},"items":[{"product":"agent-plan","edition":"personal",
		"tier":"medium","subscribed":true,"periods":[
		{"label":"5h","used":44.8273,"total":10000,"percent":0.448273,"reset_at":"2026-10-08T20:51:49+08:00"},
		{"label":"weekly","used":72.1231,"total":35000,"percent":0.206066,"reset_at":"2026-10-12T00:00:00+08:00"},
		{"label":"monthly","used":6319.5198,"total":100000,"percent":6.3195198,"reset_at":"2026-10-24T23:59:59+08:00"}],"error":null}]}`))
	if err != nil || plan != "Medium" || len(windows) != 3 || windows[0].Minutes != 300 || windows[1].Minutes != 10080 ||
		!windows[2].IsCalendarMonth || windows[2].UsedPercent != 6.3195198 || windows[0].ResetsAt.IsZero() {
		t.Errorf("%q %+v %v", plan, windows, err)
	}
	if _, codingWindows, err := parseArkPlan([]byte(`{"items":[{"product":"coding-plan","subscribed":true,"periods":[{"label":"session","percent":12}]}]}`)); err != nil || len(codingWindows) != 1 || codingWindows[0].Minutes != 300 {
		t.Errorf("coding plan: %+v %v", codingWindows, err)
	}
	if _, _, err := parseArkPlan([]byte(`{"items":[{"product":"coding-plan","subscribed":false}]}`)); err != ErrNoPlan {
		t.Errorf("not subscribed: %v", err)
	}
	signedOut := `{"ok":false,"error":{"type":"error","message":"auto-discover subscriptions: ... please run ` + "`arkcli auth login volc-sso`" + `: ..."}}`
	if _, _, err := parseArkPlan([]byte(signedOut)); err == nil || !strings.Contains(err.Error(), "arkcli auth login volc-sso") {
		t.Errorf("signed out: %v", err)
	}
	// arkcli 1.0.37 on 2026-10-11, its SSO's refresh token expired: the item, not subscribed, carries the error.
	expired := `{"items":[{"product":"agent-plan","edition":"personal","subscribed":false,"error":"usage.get_afp_usage: ark: GetAFPUsage requires Volcengine Ark SSO STS, please run ` + "`arkcli auth login volc-sso`" + `: identity volc-0000000000 STS 续期失败: token 交换失败: invalid_request - The request parameter refresh_token is invalid. "}]}`
	if _, _, err := parseArkPlan([]byte(expired)); err == nil || !strings.Contains(err.Error(), "arkcli auth login volc-sso") {
		t.Errorf("login expired: %v", err)
	}
}

// Dreamina's balance is its CLI's credits, read without a key.
func TestDreaminaBalance(t *testing.T) {
	defer func(original func(context.Context, string) (float64, error)) { CLICredits = original }(CLICredits)
	CLICredits = func(_ context.Context, command string) (float64, error) {
		if command != "/opt/dreamina" {
			t.Errorf("command %q", command)
		}
		return 15030, nil
	}
	p := &provider.Provider{ID: "dm", Vendor: "dreamina", Bases: map[provider.Protocol]string{provider.Dreamina: "/opt/dreamina"}}
	if balance, err := Of(p).Balance(p)(context.Background(), ""); err != nil || balance.Currency != "credits" || balance.Amount != 15030 {
		t.Errorf("%+v %v", balance, err)
	}
}
