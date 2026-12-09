import Foundation
import Testing
@testable import Loom

@Test func times() {
    #expect(parseTime("2026-10-01T11:48:24.821089+08:00") == Date(timeIntervalSince1970: 1790826504))
    #expect(parseTime("2026-10-02T01:54:53Z") == Date(timeIntervalSince1970: 1790906093))
    #expect(parseTime(nil) == nil)
    let now = Date(timeIntervalSince1970: 0)
    #expect(timeLeft(now.addingTimeInterval(5 * 60), now: now) == "5m")
    #expect(timeLeft(now.addingTimeInterval(2 * 3600 + 14 * 60), now: now) == "2h 14m")
    #expect(timeLeft(now.addingTimeInterval(3 * 86400 + 4 * 3600), now: now) == "3d 4h")
}

@Test func windowNames() {
    let window = { (minutes: Int, monthly: Bool?) in LimitWindow(minutes: minutes, monthly: monthly, used: 0, resets_at: nil) }
    #expect(windowName(window(300, nil)) == "5 hours")
    #expect(windowName(window(10080, nil)) == "Weekly")
    #expect(windowName(window(43200, nil)) == "30 days")
    #expect(windowName(window(43200, true)) == "Monthly")
}

@Test func windowGroupsKeepTheOrder() {
    let window = { (minutes: Int, group: String?) in LimitWindow(minutes: minutes, monthly: nil, used: 0, resets_at: nil, group: group) }
    #expect(windowGroups([window(300, "Gemini"), window(10080, "Gemini"), window(300, "Claude and GPT"), window(10080, "Claude and GPT")])
        .map { "\($0.name ?? "") \($0.windows.count)" } == ["Gemini 2", "Claude and GPT 2"])
    #expect(windowGroups([window(300, nil), window(10080, nil)]).map(\.windows.count) == [2])
    #expect(windowGroups([]).map(\.windows.count) == [0])
}

@Test func pace() {
    let now = Date(timeIntervalSince1970: 1_000_000)
    let weekly = { (usedPercent: Double, secondsLeft: TimeInterval) in
        LimitWindow(minutes: 10080, monthly: nil, used: usedPercent, resets_at: now.addingTimeInterval(secondsLeft).ISO8601Format())
    }
    // A day into the week, 45% used: an even pace is at a seventh, and the rest goes in another 1.2 days.
    let fast = Pace(weekly(45, 6 * 86400), now: now)
    #expect(fast.map { ($0.expected * 10).rounded() / 10 } == 14.3)
    #expect(fast?.runsOut == now.addingTimeInterval(86400 * 55 / 45))
    #expect(Pace(weekly(28, 1.5 * 86400), now: now)?.runsOut == nil) // behind pace: lasts until it starts over
    #expect(Pace(weekly(0, 6 * 86400), now: now)?.runsOut == nil)
    #expect(Pace(weekly(100, 6 * 86400), now: now)?.runsOut == nil) // already out
    #expect(Pace(weekly(5, 7 * 86400 - 600), now: now) == nil) // ten minutes in: too early to tell
    #expect(Pace(LimitWindow(minutes: 300, monthly: nil, used: 0, resets_at: nil), now: now) == nil)
}

@Test func figures() {
    #expect(money("USD", 0.0045) == "$0.0045")
    #expect(money("CNY", 1.2) == "¥1.20")
    #expect(money("USD", 0.0000076) == "<$0.0001") // not $0.0000, which reads as free
    #expect(moneyParts("USD", 0.0000076) == ("<$", "0.0001"))
    #expect(money("credits", 15030) == "15,030 credits")
    #expect(compact(950) == "950")
    #expect(compact(12_100) == "12.1k")
    #expect(compact(3_400_000) == "3.4M")
    #expect(Tokens(in: 2_002, out: 1_923_952, cacheRead: 181_677_165, cacheWrite: 5_149_138).kinds
        == "Input 2k · Output 1.9M · Cache read 181.7M · Cache write 5.1M")
    #expect(Tokens(in: 950, out: 12_100).kinds == "Input 950 · Output 12.1k") // no cache, none said
    #expect(Tokens(in: 50, out: 10, cacheRead: 900, cacheWrite: 50).cacheHitShare == 0.9) // cache writes are fresh input
    #expect(Tokens(in: 0, out: 10).cacheHitShare == nil)
}

@Test func health() throws {
    let provider = { (json: String) in try JSONDecoder().decode(Provider.self, from: Data(json.utf8)) }
    #expect(healthOf(try provider(#"{"id": "a"}"#)) == .idle)
    #expect(healthOf(try provider(#"{"id": "a", "last_ok": "2026-10-01T10:00:00Z", "last_fail": "2026-10-01T11:00:00Z"}"#)) == .failing)
    #expect(healthOf(try provider(#"{"id": "a", "last_ok": "2026-10-01T12:00:00Z", "last_fail": "2026-10-01T11:00:00Z"}"#)) == .ok)
    #expect(healthOf(try provider(#"{"id": "a", "keys": [{"source": "unset"}]}"#)) == .missing("Key not set"))
    #expect(healthOf(try provider(#"{"id": "a", "cli_missing": true}"#)) == .missing("CLI not found"))
}

// A provider's logo is its icon, else its vendor's as the gateway tells it (by its preset or host), else the brand
// its id or name says, else its base URLs: the hosts of vendors Loom has presets for are the gateway's to know.
@Test func providerLogos() throws {
    let provider = { (json: String) in try JSONDecoder().decode(Provider.self, from: Data(json.utf8)) }
    #expect(Logos.provider(try provider(#"{"id": "k", "icon": "openai", "logo": "kimi"}"#)) == "openai")
    #expect(Logos.provider(try provider(#"{"id": "kimi-code", "provider": "kimi-code", "logo": "kimi"}"#)) == "kimi")
    #expect(Logos.provider(try provider(#"{"id": "relay", "bases": {"chat": "https://api.x.ai/v1"}, "logo": "grok"}"#)) == "grok")
    #expect(Logos.provider(try provider(#"{"id": "relay", "bases": {"chat": "https://api.x.ai/v1"}}"#)) == nil)
    #expect(Logos.provider(try provider(#"{"id": "ark", "name": "Volcengine Ark (Agent Plan)"}"#)) == "volcengine")
    #expect(Logos.provider(try provider(#"{"id": "relay", "bases": {"chat": "https://api.stepfun.com/v1"}}"#)) == "stepfun")
    #expect(Logos.provider(try provider(#"{"id": "relay", "name": "Custom relay"}"#)) == nil)
    #expect(Logos.match(Logos.providerRules, "ark-2") == "volcengine") // one no longer configured, by its id
}

@Test func gatewayErrors() {
    #expect(gatewayError(#"time=2026 level=ERROR msg="invalid configuration" path=/x err="line 3: unknown preset \"kimmi\"""#)
        == #"invalid configuration: line 3: unknown preset "kimmi""#)
    #expect(gatewayError("listen tcp 127.0.0.1:8488: bind: address already in use") == "listen tcp 127.0.0.1:8488: bind: address already in use")
}

// A reading over a day old says how old (Claude Code set to another provider's API tells Loom nothing new).
@Test func readingAge() throws {
    let now = Date(timeIntervalSince1970: 1_790_900_000)
    let limitRead = { (secondsAgo: Double, plan: String?) in
        Limit(name: "claude-code", kind: .agent, title: "Claude Code", logo: "claudecode", plan: plan, windows: [], balance: nil, error: nil,
              checked_at: now.addingTimeInterval(-secondsAgo).ISO8601Format())
    }
    #expect(planNote(limitRead(3 * 86400 + 60, "Ultra"), now: now) == "Ultra · Read 3d ago")
    #expect(planNote(limitRead(3600, "Ultra"), now: now) == "Ultra")
    #expect(planNote(limitRead(2 * 86400, nil), now: now) == "Read 2d ago")
    #expect(readAge(limitRead(3600, nil), now: now) == nil)
}

// Each provider called through Loom today carries its models into the panel, the dearest first, failed-only ones left out.
@Test @MainActor func panelSpendsCarryProviderModels() throws {
    let report = try JSONDecoder().decode(UsageReport.self, from: Data("""
    {"period": "today", "since": "2026-11-12T00:00:00Z", "bucket": "hour",
     "totals": {"calls": 5, "errors": 1, "in": 300, "out": 50, "cache_read": 0, "reasoning": 0, "unpriced": 1, "cost": {"USD": 1.2}},
     "models": [
       {"name": "relay/cheap", "provider": "relay", "calls": 3, "errors": 0, "in": 200, "out": 20, "cost": {"USD": 0.2}},
       {"name": "relay/dear", "provider": "relay", "calls": 1, "errors": 0, "in": 50, "out": 20, "cost": {"USD": 1.0}},
       {"name": "relay/broken", "provider": "relay", "calls": 1, "errors": 1, "in": 0, "out": 0, "cost": {}},
       {"name": "sf/sys1", "provider": "sf", "calls": 1, "errors": 0, "in": 50, "out": 10, "cost": {}, "unpriced": 1}
     ],
     "providers": [
       {"name": "relay", "calls": 5, "errors": 1, "in": 250, "out": 40, "cost": {"USD": 1.2}},
       {"name": "sf", "calls": 1, "errors": 0, "in": 50, "out": 10, "cost": {}, "unpriced": 1}
     ],
     "series": []}
    """.utf8))
    let providers = try JSONDecoder().decode([Provider].self, from: Data(#"[{"id": "relay", "name": "Relay"}, {"id": "sf", "name": "SiFlow"}]"#.utf8))
    let spends = Spend.all(report, providers: providers, logo: { _ in nil })
    #expect(spends.map(\.name) == ["Relay", "SiFlow"])
    #expect(spends[0].models.map { bareModel($0.name, provider: $0.provider) } == ["dear", "cheap"])
    #expect(spends[0].help.contains("dear   70 tokens · $1.00"))
    #expect(spends[1].models.map { bareModel($0.name, provider: $0.provider) } == ["sys1"])
}

@Test @MainActor func chineseFormatting() throws {
    let provider = { (json: String) in try JSONDecoder().decode(Provider.self, from: Data(json.utf8)) }
    let unsetProvider = try provider(#"{"id": "a", "keys": [{"source": "unset"}]}"#)
    let cliMissingProvider = try provider(#"{"id": "a", "cli_missing": true}"#)
    let window = { (minutes: Int, monthly: Bool?) in LimitWindow(minutes: minutes, monthly: monthly, used: 0, resets_at: nil) }
    let now = Date(timeIntervalSince1970: 1_790_900_000)

    #expect(callsText(1) == "1 call")
    #expect(callsText(1204) == "1,204 calls")
    #expect(timeAgo(now.addingTimeInterval(-10), now: now) == "just now")
    #expect(timeAgo(now.addingTimeInterval(-5 * 60), now: now) == "5m ago")
    #expect(timeAgo(now.addingTimeInterval(-3 * 3600), now: now) == "3h ago")
    #expect(timeAgo(now.addingTimeInterval(-2 * 86400), now: now) == "2d ago")
    #expect(dayLabel(now, now: now) == "Today")
    #expect(dayLabel(Calendar.current.date(byAdding: .day, value: -1, to: now)!, now: now) == "Yesterday")
    #expect(pretty(nil) == "(not recorded)")

    L10n.$testOverride.withValue(.zh) {
        #expect(L10n.isZh == true)
        #expect(L10n.locale.identifier.hasPrefix("zh"))

        #expect(callsText(1) == "1 次调用")
        #expect(callsText(1204) == "1,204 次调用")

        #expect(windowName(window(300, nil)) == "5 小时")
        #expect(windowName(window(10080, nil)) == "每周")
        #expect(windowName(window(43200, nil)) == "30 天")
        #expect(windowName(window(43200, true)) == "每月")

        #expect(timeAgo(now.addingTimeInterval(-10), now: now) == "刚刚")
        #expect(timeAgo(now.addingTimeInterval(-5 * 60), now: now) == "5 分钟前")
        #expect(timeAgo(now.addingTimeInterval(-3 * 3600), now: now) == "3 小时前")
        #expect(timeAgo(now.addingTimeInterval(-2 * 86400), now: now) == "2 天前")

        #expect(dayLabel(now, now: now) == "今天")
        #expect(dayLabel(Calendar.current.date(byAdding: .day, value: -1, to: now)!, now: now) == "昨天")
        let older = Calendar.current.date(byAdding: .day, value: -5, to: now)!
        #expect(dayLabel(older, now: now).contains("月") || dayLabel(older, now: now).contains("周"))
        #expect(spanLabel(older, hourly: false).contains("月") || spanLabel(older, hourly: false).contains("周"))
        #expect(spanLabel(now, hourly: true).contains("–"))

        #expect(healthOf(unsetProvider) == .missing("未设置密钥"))
        #expect(healthOf(cliMissingProvider) == .missing("未找到 CLI"))
        #expect(ProviderHealth.ok.label == "正常")
        #expect(ProviderHealth.idle.label == "暂无调用")
        #expect(ProviderHealth.failing.label == "异常")

        #expect(money("USD", 0.0045) == "$0.0045")
        #expect(money("CNY", 1.2) == "¥1.20")
        #expect(money("credits", 15030) == "15,030 积分")
        #expect(Tokens(in: 2_002, out: 1_923_952, cacheRead: 181_677_165, cacheWrite: 5_149_138).kinds
            == "输入 2k · 输出 1.9M · 缓存读取 181.7M · 缓存写入 5.1M")
        #expect(Tokens(in: 950, out: 12_100).kinds == "输入 950 · 输出 12.1k")
        #expect(pretty(nil) == "（未记录）")

        let limit = { (secondsAgo: Double, plan: String?) in
            Limit(name: "claude-code", kind: .agent, title: "Claude Code", logo: "claudecode", plan: plan,
                  windows: [], balance: nil, error: nil,
                  checked_at: now.addingTimeInterval(-secondsAgo).ISO8601Format())
        }
        #expect(planNote(limit(3 * 86400 + 60, "Ultra"), now: now) == "Ultra · 读取于 3 天前")
        #expect(planNote(limit(2 * 86400, nil), now: now) == "读取于 2 天前")
        #expect(periodName("today") == "今天")
        #expect(periodName("7d") == "7 天")
        #expect(periodName("30d") == "30 天")

        // The labels are translated; the raw values, which are JSON, are not.
        #expect((0..<7).map { HeatLevel.weekday($0) } == ["周一", "周二", "周三", "周四", "周五", "周六", "周日"])
        #expect(ModelKind.allCases.map(\.rawValue) == ["text", "image", "video", "decision"])
        #expect(ModelKind.allCases.map(\.label) == ["文本", "图像", "视频", "决策"])
        #expect(L("Editing") == "编辑中" && L("Unsaved changes") == "有未保存修改" && L("Discard unsaved changes?") == "放弃未保存的修改？")

        #expect(localizedWindowGroup("Claude and GPT") == "Claude 与 GPT")
        #expect(localizedTimeLeft(now.addingTimeInterval(22 * 60), now: now) == "22分")
        #expect(localizedTimeLeft(now.addingTimeInterval(3 * 86400 + 22 * 3600), now: now) == "3天22时")
        let calmWindow = LimitWindow(minutes: 300, monthly: nil, used: 75, resets_at: now.addingTimeInterval(22 * 60).ISO8601Format(), group: "Gemini")
        let calmStatus = WindowLine.statusText(window: calmWindow, now: now)
        #expect(calmStatus.text == "22分后重置" && calmStatus.urgent == false)
        let hotWindow = LimitWindow(minutes: 300, monthly: nil, used: 80, resets_at: now.addingTimeInterval(4 * 3600).ISO8601Format(), group: "Gemini")
        let hotStatus = WindowLine.statusText(window: hotWindow, now: now)
        #expect(hotStatus.text == "约 15分后耗尽" && hotStatus.urgent == true)
        let pausedWindow = LimitWindow(minutes: 300, monthly: nil, used: 17, resets_at: now.addingTimeInterval(22 * 3600 + 58 * 60).ISO8601Format(), group: "Claude and GPT", paused: true)
        let pausedStatus = WindowLine.statusText(window: pausedWindow, now: now)
        #expect(pausedStatus.text == "随每周重置 · 22时58分" && pausedStatus.urgent == false && Pace(pausedWindow, now: now) == nil)
    }
}

@Test @MainActor func panelProviderItemsAndTwoDecimalCost() throws {
    #expect(panelCents(["USD": 0.00008]) == "<$0.01")
    #expect(panelCents(["USD": 42.674]) == "$42.67")
    #expect(panelCents(["USD": 1.2, "CNY": 0.001]) == "$1.20 + <¥0.01")
    let noTokens = Tokens()
    #expect(panelTotalUSD(["USD": 10.0], tokens: noTokens, calls: 1) == "$10.00")
    #expect(panelTotalUSD(["USD": 10.0, "CNY": 7.25, "credits": 500], tokens: noTokens, calls: 1) == "≈$11.00 + 500 credits")
    #expect(panelTotalUSD(["CNY": 0.01], tokens: noTokens, calls: 1) == "≈<$0.01")
    #expect(panelTotalUSD(["USD": 1.0, "KRW": 15000], tokens: noTokens, calls: 1) == "$1.00 + 15,000.00 KRW")
    #expect(Panel.PeriodTotals(calls: 3, tokens: Tokens(in: 100, out: 50), cost: ["USD": 242.64, "CNY": 30.89]).costLine == "≈$246.90")
    #expect(Panel.PeriodTotals(calls: 40, tokens: Tokens(in: 2_000_000), cost: [:]).costLine == "2M tokens · 40 calls")
    #expect(localizedWindowGroup("Claude and GPT") == "Claude and GPT")

    let report = try JSONDecoder().decode(UsageReport.self, from: Data("""
    {"period": "today", "since": "2026-10-12T00:00:00Z", "bucket": "hour",
     "totals": {"calls": 2, "errors": 0, "in": 60, "out": 20, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 0.0001}},
     "models": [
       {"name": "deepseek/deepseek-flash", "provider": "deepseek", "calls": 1, "errors": 0, "in": 40, "out": 9, "cost": {"USD": 0.00006}},
       {"name": "openai/gpt-5.6-luna", "provider": "openai", "calls": 1, "errors": 0, "in": 10, "out": 5, "cost": {"USD": 0.00004}}
     ],
     "providers": [
       {"name": "deepseek", "calls": 1, "errors": 0, "in": 40, "out": 9, "cost": {"USD": 0.00006}},
       {"name": "openai", "calls": 1, "errors": 0, "in": 10, "out": 5, "cost": {"USD": 0.00004}}
     ],
     "direct": [
       {"name": "Codex", "agent": "codex", "calls": 10, "errors": 0, "in": 1000, "out": 500, "cost": {"USD": 1.25}}
     ],
     "series": []}
    """.utf8))
    let providers = try JSONDecoder().decode([Provider].self, from: Data("""
    [{"id": "deepseek", "name": "DeepSeek"}, {"id": "openai", "name": "OpenAI"}, {"id": "kimi", "name": "Kimi"}]
    """.utf8))
    let balances = [
        Limit(name: "deepseek", kind: .balance, title: "DeepSeek", logo: nil, plan: nil, windows: [],
              balance: Balance(currency: "CNY", amount: 71.94, parts: nil), error: nil, checked_at: nil),
        Limit(name: "kimi", kind: .balance, title: "Kimi", logo: nil, plan: nil, windows: [],
              balance: Balance(currency: "CNY", amount: 18.5, parts: nil), error: nil, checked_at: nil),
    ]
    let spends = Spend.all(report, providers: providers, logo: { _ in nil })
    let items = Panel.providerItems(spends: spends, balances: balances, plans: [], providers: providers, logo: { _ in nil })

    // Agents ("codex") are excluded from API providers; spent providers come first with balance attached, followed by unspent balanced providers.
    #expect(items.map(\.name) == ["DeepSeek", "OpenAI", "Kimi"])
    #expect(panelBalance(items[0].balanceLimit?.balance) == "¥71.94")
    #expect(items[1].balanceLimit == nil)
    #expect(panelBalance(items[2].balanceLimit?.balance) == "¥18.50")
    #expect(items[2].spend == nil)
}

@Test func shortVersionKeepsTheTagAndTheCommitsSinceIt() {
    #expect(shortVersion(ofBuild: "0.1.0") == "0.1.0")
    #expect(shortVersion(ofBuild: "0.1.0-76-gb982181") == "0.1.0+76")
    #expect(shortVersion(ofBuild: "0.1.0-76-gb982181-dirty") == "0.1.0+76")
    #expect(shortVersion(ofBuild: "0.1.0-dirty") == "0.1.0")
    #expect(shortVersion(ofBuild: "0.2.0-beta-3-g0a1b2c3") == "0.2.0-beta+3")
    #expect(shortVersion(ofBuild: "b982181") == "b982181")
    #expect(shortVersion(ofBuild: "dev") == "dev")
}

@Test func clockReadsOnTwentyFourHours() {
    let calendar = Calendar.current
    let midnight = calendar.startOfDay(for: Date(timeIntervalSince1970: 1_795_000_000))
    #expect(twentyFourHourClock(midnight) == "00:00")
    #expect(twentyFourHourClock(midnight.addingTimeInterval(6 * 3600 + 5 * 60)) == "06:05")
    #expect(twentyFourHourClock(midnight.addingTimeInterval(13 * 3600 + 30 * 60)) == "13:30")
}

@Test func typicalDayLeavesOutTheHoursOfTodayStillToCome() throws {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = try #require(TimeZone(identifier: "UTC"))
    let fridayNoon = try #require(calendar.date(from: DateComponents(year: 2026, month: 11, day: 20, hour: 12)))
    let daysSummed = daysSummedIntoEachWeekdayHour(ofDaysEndingAt: fridayNoon, dayCount: 30, calendar: calendar)
    let thursday = 3, friday = 4, saturday = 5
    #expect(daysSummed[thursday][18] == 5)
    #expect(daysSummed[saturday][18] == 4)
    #expect(daysSummed[friday][12] == 5)
    #expect(daysSummed[friday][13] == 4)
    #expect(daysSummed[friday][18] == 4)
}

@Test func spendChartLabelsItsLastDayAndCrowdsNoNeighbour() {
    #expect(SpendBarChart.axisIndices(count: 7, isHourly: false) == [0, 1, 2, 3, 4, 5, 6])
    #expect(SpendBarChart.axisIndices(count: 30, isHourly: false) == [0, 7, 14, 21, 29])
    #expect(SpendBarChart.axisIndices(count: 15, isHourly: true) == [0, 6, 12])
    #expect(SpendBarChart.axisIndices(count: 0, isHourly: false).isEmpty)
}

@Test func limitRowColumnsFillTheRowAtEveryWidth() {
    for rowWidth in [700.0, 1000.0, 1500.0] as [CGFloat] {
        let leading = LimitRowView.leadingColumnWidth(inRowOfWidth: rowWidth)
        let besideLeading = LimitRowView.widthBesideLeadingColumn(inRowOfWidth: rowWidth)
        let longWindowCell = LimitRowView.longWindowCellWidth(inRowOfWidth: rowWidth)
        #expect(leading >= 268)
        #expect(abs(leading + 24 + besideLeading + LimitRowView.horizontalInset * 2 - rowWidth) < 0.001)
        #expect(abs(longWindowCell * 2 + 20 - besideLeading) < 0.001)
    }
    #expect(abs(LimitRowView.leadingColumnWidth(inRowOfWidth: 1500) / (1500 - LimitRowView.horizontalInset * 2) - 0.28) < 0.001)
}
