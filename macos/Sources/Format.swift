import Foundation

private let secondsPerMinute = 60.0, secondsPerHour = 3600.0, secondsPerDay = 86400.0
private let minutesPerHour = 60, minutesPerDay = 1440, minutesPerWeek = 10080

/// Go's RFC 3339 times have fractional seconds up to nine digits, which are left out. The pages read hundreds as they
/// draw: Date.ISO8601FormatStyle takes half a microsecond for one, ISO8601DateFormatter 66 (ICU), which made
/// switching to Calls take a tenth of a second.
func parseTime(_ text: String?) -> Date? {
    guard var text else { return nil }
    if let dot = text.firstIndex(of: "."), let zone = text[dot...].firstIndex(where: { $0 == "Z" || $0 == "+" || $0 == "-" }) {
        text.removeSubrange(dot..<zone)
    }
    return try? Date.ISO8601FormatStyle().parse(text)
}

func twentyFourHourClock(_ date: Date) -> String {
    let time = Calendar.current.dateComponents([.hour, .minute], from: date)
    return String(format: "%02d:%02d", time.hour ?? 0, time.minute ?? 0)
}

func daysSummedIntoEachWeekdayHour(ofDaysEndingAt now: Date, dayCount: Int, calendar: Calendar = .current) -> [[Int]] {
    var daysSummed = Array(repeating: Array(repeating: 0, count: 24), count: 7)
    let hourNow = calendar.component(.hour, from: now)
    for daysAgo in 0..<dayCount {
        guard let date = calendar.date(byAdding: .day, value: -daysAgo, to: now) else { continue }
        let mondayFirstWeekday = (calendar.component(.weekday, from: date) + 5) % 7
        let hoursThatHavePassed = daysAgo == 0 ? hourNow + 1 : 24
        for hour in 0..<hoursThatHavePassed { daysSummed[mondayFirstWeekday][hour] += 1 }
    }
    return daysSummed
}

func spanLabel(_ start: Date, hourly: Bool) -> String {
    if hourly {
        return twentyFourHourClock(start) + "–" + twentyFourHourClock(start.addingTimeInterval(secondsPerHour))
    }
    return start.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day().locale(L10n.locale))
}

func callsText(_ count: Int) -> String {
    count == 1 ? L("1 call") : L("\(count.formatted()) calls")
}

enum ProviderHealth: Equatable {
    case ok, idle, failing, missing(String) // missing: what it lacks to work, its key or its CLI
}

func healthOf(_ provider: Provider) -> ProviderHealth {
    if provider.cli_missing == true { return .missing(L("CLI not found")) }
    if let keys = provider.keys, !keys.isEmpty, keys.allSatisfy({ $0.source == "unset" }) { return .missing(L("Key not set")) }
    let lastSuccess = parseTime(provider.last_ok), lastFailure = parseTime(provider.last_fail)
    if lastSuccess == nil && lastFailure == nil { return .idle }
    return (lastFailure ?? .distantPast) > (lastSuccess ?? .distantPast) ? .failing : .ok
}

func windowName(_ window: LimitWindow) -> String {
    if window.monthly == true { return L("Monthly") }
    if window.minutes == minutesPerWeek { return L("Weekly") }
    if window.minutes % minutesPerDay == 0 {
        let days = window.minutes / minutesPerDay
        return L("\(days) days")
    }
    let hours = Int((Double(window.minutes) / Double(minutesPerHour)).rounded())
    return L("\(hours) hours")
}

/// The windows of a plan that are for the same models.
struct WindowGroup: Identifiable {
    let name: String? // nil when the plan has one set of limits, or is not read yet
    var windows: [LimitWindow]
    var id: String { name ?? "" }
}

func windowGroups(_ windows: [LimitWindow]) -> [WindowGroup] {
    var groups: [WindowGroup] = []
    for window in windows {
        if let index = groups.firstIndex(where: { $0.name == window.group }) {
            groups[index].windows.append(window)
        } else {
            groups.append(WindowGroup(name: window.group, windows: [window]))
        }
    }
    return groups.isEmpty ? [WindowGroup(name: nil, windows: [])] : groups
}

/// How a window is being used against an even pace through it.
struct Pace: Equatable {
    /// CodexBar's threshold: with less of a window gone, there is no telling its pace.
    private static let earliestShareOfWindow = 0.03

    let expected: Double // the percent an even pace would have used by now
    let runsOut: Date? // when it runs out at the pace so far, if that is before it starts over

    init?(_ window: LimitWindow, now: Date = .now) {
        guard window.paused != true, let resets = parseTime(window.resets_at), resets > now, window.minutes > 0 else { return nil }
        let windowSeconds = Double(window.minutes) * secondsPerMinute
        let goneSeconds = min(windowSeconds, windowSeconds - resets.timeIntervalSince(now))
        guard goneSeconds >= windowSeconds * Self.earliestShareOfWindow else { return nil }
        expected = goneSeconds / windowSeconds * 100
        let runsOutAtThisPace = window.used > 0 && window.used < 100
            ? now.addingTimeInterval(goneSeconds * (100 - window.used) / window.used)
            : nil
        runsOut = runsOutAtThisPace.flatMap { $0 < resets ? $0 : nil }
    }
}

private func daysHoursMinutes(until: Date, now: Date) -> (days: Int, hours: Int, minutes: Int) {
    let totalMinutes = max(0, Int((until.timeIntervalSince(now) / secondsPerMinute).rounded()))
    return (totalMinutes / minutesPerDay, (totalMinutes % minutesPerDay) / minutesPerHour, totalMinutes % minutesPerHour)
}

func timeLeft(_ until: Date, now: Date = .now) -> String {
    let (days, hours, minutes) = daysHoursMinutes(until: until, now: now)
    return days > 0 ? "\(days)d \(hours)h" : hours > 0 ? "\(hours)h \(minutes)m" : "\(minutes)m"
}

func localizedTimeLeft(_ until: Date, now: Date = .now) -> String {
    guard L10n.isZh else { return timeLeft(until, now: now) }
    let (days, hours, minutes) = daysHoursMinutes(until: until, now: now)
    if days > 0 { return hours > 0 ? "\(days)天\(hours)时" : "\(days)天" }
    if hours > 0 { return minutes > 0 ? "\(hours)时\(minutes)分" : "\(hours)时" }
    return "\(minutes)分"
}

/// The gateway names a plan's groups of models in English; the ones known have a translation.
func localizedWindowGroup(_ name: String) -> String {
    if name == "Claude and GPT" { return L("Claude and GPT") }
    return name
}

func twoDecimalMoney(_ currency: String, _ amount: Double) -> String {
    if currency == Currency.credits {
        let count = Int(amount.rounded()).formatted()
        return L("\(count) credits")
    }
    let roundsToZero = abs(amount) > 0 && abs(amount) < 0.005
    let figure = roundsToZero
        ? (0.01).formatted(.number.precision(.fractionLength(2)))
        : amount.formatted(.number.precision(.fractionLength(2)))
    guard let symbol = Currency.symbols[currency] else {
        return (roundsToZero ? "<" : "") + figure + " " + currency
    }
    return (roundsToZero ? "<" : "") + symbol + figure
}

func panelCents(_ cost: [String: Double]?) -> String {
    let amounts = Currency.sorted(cost).map { twoDecimalMoney($0.key, $0.value) }
    return amounts.isEmpty ? "—" : amounts.joined(separator: " + ")
}

func panelTotalUSD(_ cost: [String: Double]?, tokens: Tokens, calls: Int) -> String {
    let total = Currency.usdTotal(cost)
    let unconverted = Currency.sorted(cost).filter { !Currency.convertsToUSD($0.key) }
    guard total.amount != 0 || !unconverted.isEmpty else {
        return compact(tokens.total) + " tokens · " + callsText(calls)
    }
    var parts: [String] = []
    if total.amount != 0 {
        parts.append((total.isApproximate ? "≈" : "") + twoDecimalMoney("USD", total.amount))
    }
    parts += unconverted.map { twoDecimalMoney($0.key, $0.value) }
    return parts.joined(separator: " + ")
}

func panelBalance(_ balance: Balance?) -> String? {
    guard let balance else { return nil }
    return twoDecimalMoney(balance.currency, balance.amount)
}

enum Currency {
    static let credits = "credits" // Dreamina's, which are no money
    static let symbols = ["USD": "$", "CNY": "¥"]
    static let order = ["USD", "CNY", "EUR", credits]
    private static let usdRates: [String: Double] = [
        "USD": 1.0,
        "CNY": 1.0 / 7.25,
        "EUR": 1.08,
        "GBP": 1.27,
        "HKD": 1.0 / 7.78,
        "JPY": 1.0 / 152.0,
    ]

    static func convertsToUSD(_ currency: String) -> Bool {
        usdRates[currency] != nil
    }

    static func usdTotal(_ cost: [String: Double]?) -> (amount: Double, isApproximate: Bool) {
        var amount = 0.0
        var isApproximate = false
        for (currency, value) in cost ?? [:] where value != 0 {
            guard let rate = usdRates[currency] else { continue }
            amount += value * rate
            isApproximate = isApproximate || currency != "USD"
        }
        return (amount, isApproximate)
    }

    /// The amounts that are not zero, in order's order, other currencies after by name.
    static func sorted(_ cost: [String: Double]?) -> [(key: String, value: Double)] {
        func rank(_ currency: String) -> (Int, String) { (order.firstIndex(of: currency) ?? order.count, currency) }
        return (cost ?? [:]).filter { $0.value != 0 }.sorted { rank($0.key) < rank($1.key) }
    }
}

/// An amount too small for four places is <$0.0001, not $0.0000, which would read as free.
func money(_ currency: String, _ amount: Double) -> String {
    if currency == Currency.credits {
        let count = Int(amount.rounded()).formatted()
        return L("\(count) credits")
    }
    let fractionDigits = amount == 0 ? 2 : amount < 0.01 ? 4 : amount < 1 ? 3 : 2
    let roundsToZero = amount > 0 && amount < 0.00005
    let figure = roundsToZero ? "0.0001" : String(format: "%.\(fractionDigits)f", amount)
    guard let symbol = Currency.symbols[currency] else { return figure + " " + currency }
    return (roundsToZero ? "<" : "") + symbol + figure
}

/// A cost in its first currency, to the cent from a cent up ($0.77, not $0.772), so figures among others line up.
func costToTheCent(_ cost: [String: Double]?) -> String {
    guard let (currency, amount) = Currency.sorted(cost).first else { return "—" }
    guard amount >= 0.01, let symbol = Currency.symbols[currency] else { return money(currency, amount) }
    return symbol + amount.formatted(.number.precision(.fractionLength(2)))
}

/// money's symbol apart from its amount; nil for a currency money writes after the amount.
func moneyParts(_ currency: String, _ amount: Double) -> (symbol: String?, amount: String) {
    let whole = money(currency, amount)
    guard let symbol = Currency.symbols[currency] else { return (nil, whole) }
    if whole.hasPrefix("<") { return ("<" + symbol, String(whole.dropFirst(symbol.count + 1))) }
    return (symbol, String(whole.dropFirst(symbol.count)))
}

/// A call to a model that does not exist has no provider, and keeps the name it asked for.
func bareModel(_ model: String, provider: String?) -> String {
    guard let provider, !provider.isEmpty, model.hasPrefix(provider + "/") else { return model }
    return String(model.dropFirst(provider.count + 1))
}

func compact(_ count: Int) -> String {
    let magnitude = Double(abs(count))
    func toOneDecimal(_ value: Double) -> String { String(format: "%g", (value * 10).rounded() / 10) }
    if magnitude >= 1e9 { return toOneDecimal(Double(count) / 1e9) + "B" }
    if magnitude >= 1e6 { return toOneDecimal(Double(count) / 1e6) + "M" }
    if magnitude >= 1e3 { return toOneDecimal(Double(count) / 1e3) + "k" }
    return String(count)
}

struct Tokens: Equatable {
    var `in` = 0, out = 0, cacheRead = 0, cacheWrite = 0

    /// Input and output only: the cache's tokens, read and written, are counted apart (and are mostly what a coding
    /// agent's cost is).
    var total: Int { `in` + out }
    /// Uncached input and what was written to cache.
    var inputNotFromCache: Int { `in` + cacheWrite }
    /// 0–1; nil without input.
    var cacheHitShare: Double? { inputNotFromCache + cacheRead > 0 ? Double(cacheRead) / Double(inputNotFromCache + cacheRead) : nil }

    var kinds: String {
        var parts = [L("Input ") + compact(`in`), L("Output ") + compact(out)]
        if cacheRead > 0 { parts.append(L("Cache read ") + compact(cacheRead)) }
        if cacheWrite > 0 { parts.append(L("Cache write ") + compact(cacheWrite)) }
        return parts.joined(separator: " · ")
    }

    static func + (a: Tokens, b: Tokens) -> Tokens {
        Tokens(in: a.in + b.in, out: a.out + b.out, cacheRead: a.cacheRead + b.cacheRead, cacheWrite: a.cacheWrite + b.cacheWrite)
    }
}

/// The gateway logs slog's text lines (msg="…" err=…), of which this keeps what they say: `invalid configuration: …`.
func gatewayError(_ line: String) -> String {
    let field = { (key: String) -> String? in
        guard let match = line.firstMatch(of: try! Regex(#"(?:^| )"# + key + #"=(?:"((?:[^"\\]|\\.)*)"|(\S+))"#)) else { return nil }
        return (match.output[1].substring ?? match.output[2].substring).map { String($0).replacing(#"\""#, with: "\"") }
    }
    let parts = [field("msg"), field("err")].compactMap { $0 }
    return parts.isEmpty ? line : parts.joined(separator: ": ")
}

func durationLabel(milliseconds: Int) -> String {
    milliseconds >= 10_000 ? "\(milliseconds / 1000)s"
        : milliseconds >= 1000 ? String(format: "%.1fs", Double(milliseconds) / 1000)
        : "\(milliseconds)ms"
}

func timeAgo(_ date: Date?, now: Date = .now) -> String {
    guard let date else { return "" }
    let seconds = now.timeIntervalSince(date)
    if seconds < secondsPerMinute { return L("just now") }
    if seconds < secondsPerHour {
        let minutes = Int(seconds / secondsPerMinute)
        return L("\(minutes)m ago")
    }
    if seconds < secondsPerDay {
        let hours = Int(seconds / secondsPerHour)
        return L("\(hours)h ago")
    }
    let days = Int(seconds / secondsPerDay)
    return L("\(days)d ago")
}

/// One amount per currency: $0.12 · ¥3.40; "" when nothing was spent.
func costInEachCurrency(_ cost: [String: Double]?) -> String {
    Currency.sorted(cost).map { money($0.key, $0.value) }.joined(separator: " · ")
}

func dayLabel(_ date: Date, now: Date = .now) -> String {
    let calendar = Calendar.current
    if calendar.isDate(date, inSameDayAs: now) { return L("Today") }
    if let yesterday = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(date, inSameDayAs: yesterday) { return L("Yesterday") }
    return date.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day().locale(L10n.locale))
}


func pretty(_ recordedBody: String?) -> String {
    guard let recordedBody, !recordedBody.isEmpty else { return L("(not recorded)") }
    guard let json = try? JSON(parsing: recordedBody) else { return recordedBody }
    return json.text
}

func shortVersion(ofBuild describedVersion: String) -> String {
    let withoutDirtyMark = describedVersion.replacing(/-dirty$/, with: "")
    guard let commitsSinceTag = withoutDirtyMark.wholeMatch(of: /(.+)-(\d+)-g[0-9a-f]+/) else { return withoutDirtyMark }
    return "\(commitsSinceTag.1)+\(commitsSinceTag.2)"
}
