import SwiftUI

struct UsageView: View {
    @AppStorage("period") private var period = "today"
    @State private var reportsByPeriod: [String: UsageReport] = [:]
    @State private var lastLoadedReport: UsageReport?
    @State private var lastUsageLoad: (period: String, at: ContinuousClock.Instant)?
    @State private var callsSeenAtLastUsageLoad = 0
    @State private var limits: [Limit] = []
    @State private var balances: [Limit] = []
    @State private var hasLoadedLimits = false
    @State private var error: String?
    @State private var isRefreshing = false
    private var catalog: Catalog { Catalog.shared }

    private static let shortestTimeBetweenLoadsOfAPeriod = Duration.seconds(15)
    private static let periodWhoseFiguresACallChangesVisibly = "today"

    var body: some View {
        let report = reportsByPeriod[period] ?? lastLoadedReport
        Page(subtitle: [Self.periodLabel(period), updated].filter { !$0.isEmpty }.joined(separator: " · ")) {
            Seg(
                options: [("today", L("Today")), ("7d", L("7 days")), ("30d", L("30 days"))],
                value: $period
            )
            Button { Task { await refresh() } } label: {
                if isRefreshing {
                    PhysicsLoader(size: 14, color: Ink.fg, alwaysAnimates: true)
                } else {
                    Image(systemName: "arrow.clockwise")
                        .font(.system(size: 12, weight: .regular))
                }
            }
            .buttonStyle(Secondary())
            .help(L("Refresh"))
            .disabled(isRefreshing)
        } content: {
            if let error { Notice(text: L("Could not load: \(error)"), state: .bad) }
            UsageBento(
                report: report,
                limits: ordered(Self.shownLimits(limits, usage: report)),
                balances: balances,
                logo: logo
            )
        }
        .whenShown(.usage) { // hidden, it stops asking
            if catalog.providers.isEmpty { _ = try? await catalog.loadHealth() }
            while !Task.isCancelled {
                await loadLimits(fresh: false)
                try? await Task.sleep(for: .seconds(60))
            }
        }
        .whenShown(.usage, id: period) { // the agents' logs are read each minute
            while !Task.isCancelled {
                await loadUsage()
                try? await Task.sleep(for: .seconds(60))
            }
        }
        .whenShown(.usage, id: "\(period == Self.periodWhoseFiguresACallChangesVisibly ? catalog.callsSeen : 0)") {
            guard period == Self.periodWhoseFiguresACallChangesVisibly else { return }
            await waitBeforeLoadingTheSamePeriodAgain()
            if !Task.isCancelled && catalog.callsSeen != callsSeenAtLastUsageLoad { await loadUsage() }
        }
    }

    private var updated: String {
        let times = (limits + balances).compactMap { parseTime($0.checked_at) }
        guard let oldest = times.filter({ Date.now.timeIntervalSince($0) <= 86400 }).min() ?? times.min() else { return "" }
        return L("Updated \(timeAgo(oldest))")
    }

    private func loadUsage() async {
        let requestedPeriod = period
        lastUsageLoad = (requestedPeriod, .now)
        callsSeenAtLastUsageLoad = catalog.callsSeen
        do {
            let loaded = try await API.get("/usage?period=\(requestedPeriod)", as: UsageReport.self)
            if reportsByPeriod[requestedPeriod] != loaded { reportsByPeriod[requestedPeriod] = loaded }
            if period == requestedPeriod && lastLoadedReport != loaded { lastLoadedReport = loaded }
            if error != nil { error = nil }
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    private func waitBeforeLoadingTheSamePeriodAgain() async {
        guard let lastUsageLoad, lastUsageLoad.period == period else { return }
        try? await Task.sleep(until: lastUsageLoad.at + Self.shortestTimeBetweenLoadsOfAPeriod)
    }

    private func loadLimits(fresh: Bool) async {
        do {
            let reply = try await API.get("/limits", as: LimitsReply.self)
            if hasLoadedLimits { withAnimation(.smooth) { showLimits(reply) } } else { showLimits(reply) }
            hasLoadedLimits = true
            if let again = try await reply.again(fresh: fresh) {
                withAnimation(.smooth) { showLimits(again) }
            }
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    private func refresh() async {
        isRefreshing = true
        defer { isRefreshing = false }
        async let usageLoad: () = loadUsage()
        async let limitsLoad: () = loadLimits(fresh: true)
        _ = await (usageLoad, limitsLoad)
    }

    private func showLimits(_ reply: LimitsReply) {
        limits = reply.limits
        balances = reply.balances ?? []
    }

    private func logo(_ limit: Limit) -> String? { limit.logo(catalog.providers) }

    nonisolated static func shownLimits(_ limits: [Limit], usage: UsageReport?) -> [Limit] {
        limits.filter { limit in
            let spent = limit.kind == .agent
                ? usage?.direct?.first { $0.agent == limit.name }
                : usage?.providers.first { $0.name == limit.name }
            return (spent?.calls ?? 0) > 0
        }
    }

    static func periodLabel(_ period: String) -> String {
        let today = Date.now
        let locale = L10n.locale
        if period == "today" { return today.formatted(.dateTime.weekday(.wide).month(.wide).day().locale(locale)) }
        let days = period == "30d" ? 29 : 6
        let since = Calendar.current.date(byAdding: .day, value: -days, to: today) ?? today
        return since.formatted(.dateTime.month(.abbreviated).day().locale(locale)) + " – " + today.formatted(.dateTime.month(.abbreviated).day().locale(locale))
    }

}

extension String {
    func ifEmpty(_ other: String) -> String { isEmpty ? other : self }
}

enum HeatLevel {
    static func weekday(_ day: Int) -> String { weekdays(full: false)[(day + 1) % 7] }

    private static func weekdays(full: Bool) -> [String] {
        let formatter = DateFormatter()
        formatter.locale = L10n.locale
        return full ? formatter.standaloneWeekdaySymbols : formatter.shortStandaloneWeekdaySymbols
    }

    static func steps(_ values: [Int]) -> [Int] {
        let positiveValues = values.filter { $0 > 0 }.sorted()
        guard let highest = positiveValues.last else { return [] }
        return [0.25, 0.5, 0.75].map { positiveValues[Int(Double(positiveValues.count - 1) * $0)] } + [highest]
    }

    static func level(_ value: Int, _ steps: [Int]) -> Int {
        guard value > 0, steps.count == 4 else { return 0 }
        return value >= steps[3] ? 4 : 1 + steps[..<3].filter { value > $0 }.count
    }

}

struct Tip: View {
    let title: String
    let calls: Double, out: Int, `in`: Int // calls: a typical day's are an average
    let cost: [String: Double]?
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 10, style: .continuous)
        let isDark = colorScheme == .dark
        VStack(alignment: .leading, spacing: 0) {
            Text(title).font(.ui(0.885, .semibold)).padding(.bottom, 5)
            row(nil, L("Calls"), String(format: "%g", (calls * 10).rounded() / 10))
            row(Ink.data, L("Output"), compact(out))
            row(Ink.dataSecondary, L("Input"), compact(`in`))
            if !costInEachCurrency(cost).isEmpty { row(nil, L("Cost"), costInEachCurrency(cost)) }
        }
        .font(.ui(0.846)).foregroundStyle(Ink.fg) // its own colour, not that of the labels around it
        .padding(.horizontal, 11).padding(.vertical, 9)
        .frame(minWidth: 150, alignment: .leading)
        .background {
            if reduceTransparency {
                shape.fill(Ink.card)
            } else {
                ZStack {
                    BehindWindowBlur(material: .hudWindow, blendingMode: .withinWindow, alpha: isDark ? 0.72 : 0.58)
                        .clipShape(shape)
                    shape.fill(
                        LinearGradient(
                            stops: [
                                .init(color: (isDark ? Color.black : Color.white).opacity(isDark ? 0.34 : 0.42), location: 0.0),
                                .init(color: (isDark ? Color.black : Color.white).opacity(isDark ? 0.22 : 0.24), location: 0.55),
                                .init(color: (isDark ? Color.black : Color.white).opacity(isDark ? 0.30 : 0.36), location: 1.0),
                            ],
                            startPoint: .topLeading,
                            endPoint: .bottomTrailing
                        )
                    )
                }
            }
        }
        .clipShape(shape)
        .overlay {
            ZStack {
                shape
                    .inset(by: 0.5)
                    .strokeBorder(
                        LinearGradient(
                            colors: [
                                .white.opacity(isDark ? 0.36 : 0.92),
                                .white.opacity(isDark ? 0.10 : 0.25),
                                .white.opacity(isDark ? 0.20 : 0.55),
                            ],
                            startPoint: .topLeading,
                            endPoint: .bottomTrailing
                        ),
                        lineWidth: 1
                    )
                shape.strokeBorder(Color.black.opacity(isDark ? 0.28 : 0.08), lineWidth: 0.5)
            }
        }
        .shadow(color: .black.opacity(isDark ? 0.26 : 0.10), radius: 14, y: 6)
        .shadow(color: .black.opacity(isDark ? 0.14 : 0.04), radius: 3, y: 1)
        .fixedSize()
    }

    private func row(_ swatch: Color?, _ name: String, _ value: String) -> some View {
        HStack(spacing: 7) {
            if let swatch { RoundedRectangle(cornerRadius: 2).fill(swatch).frame(width: 7, height: 7) }
            Text(name).foregroundStyle(Ink.fgSecondary)
            Spacer(minLength: 12)
            Text(value).fontWeight(.medium).monospacedDigit()
        }
        .frame(height: 19)
    }
}

func besideX(_ index: Int, of count: Int, width: CGFloat, spacing: CGFloat, mark: CGFloat = .infinity, tip: CGFloat) -> CGFloat {
    let pitch = (width + spacing) / CGFloat(count), slot = pitch - spacing, markWidth = min(mark, slot)
    let left = CGFloat(index) * pitch + (slot - markWidth) / 2
    return left + markWidth + 10 + tip <= width ? left + markWidth + 10 : left - 10 - tip
}

struct GroupCard: View {
    let title: String
    var note = ""
    let groups: [UsageReport.Group]
    let total: Int
    let kind: Kind
    var balancesByProvider: [String: Limit] = [:]
    var stretch = false
    private var catalog: Catalog { Catalog.shared }

    enum Kind { case model, provider, client, cache }


    var body: some View {
        VStack(spacing: 0) {
            CardHead(title: title, note: note) {
                if kind == .cache {
                    columns(Text(L("Hit")), Text(L("Cached")), Text(L("Fresh")))
                } else {
                    columns(Text(L("Calls")), Text("Tokens"), Text(L("Cost")))
                }
            }
            VStack(spacing: 0) {
                if groups.isEmpty { EmptyNote(text: L("Nothing yet")) }
                ForEach(Array(groups.prefix(8))) { group in
                    groupRow(group)
                }
            }
            .padding(.horizontal, 6).padding(.bottom, 7)
        }
        .frame(maxWidth: .infinity, maxHeight: stretch ? .infinity : nil, alignment: .top)
        .well()
    }

    private func groupRow(_ group: UsageReport.Group) -> some View {
        let share = kind == .cache ? group.cacheHitShare ?? 0 : total > 0 ? Double(group.calls) / Double(total) : 0
        let sharePercent = Int((share * 100).rounded())
        let costLine = groupCost(group.cost)
        let tip: String = {
            if kind == .cache { return L("\(sharePercent)% of its input read from cache") }
            var text = L("\(sharePercent)% of calls")
            if kind == .client { text += clientTip(group.logo) }
            if kind == .provider && group.name.isEmpty { text += L(" · calls to a model no provider has") }
            if costLine.contains(" · ") { text += "\n" + costLine }
            return text
        }()
        return HStack(spacing: 10) {
            if kind == .client {
                ClientLogo(name: group.name, logo: group.logo)
            } else if kind == .provider && group.name.isEmpty {
                Image(systemName: "questionmark.circle").font(.system(size: 14)).foregroundStyle(Ink.muted).frame(width: 15, height: 15)
            } else {
                Logo(icon: icon(group), title: group.name, size: 15, bare: true)
            }
            VStack(alignment: .leading, spacing: 5) {
                if kind == .model || kind == .cache, let provider = group.provider, !provider.isEmpty {
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Text(bareModel(group.name, provider: provider)).lineLimit(1).truncationMode(.middle).layoutPriority(1)
                        Text(catalog.providerName(provider)).font(.ui(0.846)).foregroundStyle(Ink.muted).lineLimit(1)
                    }
                } else if kind == .provider {
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Text(group.name.isEmpty ? L("No provider") : catalog.providerName(group.name))
                            .lineLimit(1).truncationMode(.tail).layoutPriority(1)
                        if let balanceLimit = balancesByProvider[group.name] {
                            providerBalanceNote(balanceLimit)
                        }
                    }
                } else {
                    Text(group.name).lineLimit(1).truncationMode(.tail)
                }
                GeometryReader { track in
                    ZStack(alignment: .leading) {
                        Capsule().fill(Ink.fg.opacity(0.06))
                        Capsule().fill(Ink.data.opacity(0.75)).frame(width: max(2, track.size.width * share))
                    }
                }
                .frame(height: 3)
            }
            .help(tip)
            if kind == .cache {
                columns(
                    Text("\(sharePercent)%"),
                    Text(compact(group.cache_read ?? 0)),
                    Text(compact(group.tokens.inputNotFromCache)))
                    .font(.ui(0.923)).foregroundStyle(Ink.fg)
            } else {
                let mainCostText = mainCost(group.cost)
                columns(
                    Text("\(group.calls)"),
                    Text(compact(group.in + group.out)),
                    Text(mainCostText).foregroundStyle(mainCostText == "—" ? Ink.faint : Ink.fg))
                    .font(.ui(0.923)).foregroundStyle(Ink.fg)
            }
        }
        .padding(.horizontal, 10).frame(height: 42)
        .hoverFill(radius: 7)
    }

    @ViewBuilder private func providerBalanceNote(_ limit: Limit) -> some View {
        if let balanceText = panelBalance(limit.balance) {
            Text(balanceText)
                .font(.ui(0.846))
                .monospacedDigit()
                .foregroundStyle(Ink.muted)
                .lineLimit(1)
                .help(balanceTip(limit))
        } else if let errorText = limit.error, !errorText.isEmpty {
            Image(systemName: "exclamationmark.circle")
                .font(.ui(0.846))
                .foregroundStyle(Ink.warn)
                .help(errorText)
        }
    }

    private func columns(_ first: Text, _ second: Text, _ third: Text) -> some View {
        HStack(spacing: 12) {
            first.frame(minWidth: 38, alignment: .trailing)
            second.frame(minWidth: 60, alignment: .trailing)
            third.frame(minWidth: 60, alignment: .trailing)
        }
        .monospacedDigit()
        .fixedSize()
    }

    private func icon(_ group: UsageReport.Group) -> String? {
        switch kind {
        case .model, .cache: Logos.model(group.name, provider: group.provider ?? "")
        case .provider: catalog.logo(group.name)
        case .client: nil
        }
    }

    private func clientTip(_ logo: String?) -> String {
        switch logo {
        case "loom": L(" · tests from Health and the provider sheets")
        case "unknown": L(" · calls without a User-Agent, and those made before Loom kept it")
        default: ""
        }
    }

    private func mainCost(_ cost: [String: Double]?) -> String {
        groupCost(cost).components(separatedBy: " · ").first ?? "—"
    }

    private func groupCost(_ cost: [String: Double]?) -> String {
        let costText = costInEachCurrency(cost)
        if !costText.isEmpty { return costText }
        let zero = (cost ?? [:]).keys.sorted().map { money($0, 0) }.joined(separator: " · ")
        return zero.isEmpty ? "—" : zero
    }
}


private struct UsageBento: View {
    let report: UsageReport?
    let limits: [Limit]
    let balances: [Limit]
    let logo: (Limit) -> String?

    private static let sectionSpacing: CGFloat = 18
    private static let blockSpacing: CGFloat = 14
    private static let columnGutter: CGFloat = 44
    private static let narrowestFiguresColumn: CGFloat = 260

    @State private var topRowWidth: CGFloat = 0

    private var figuresColumnWidth: CGFloat? {
        guard topRowWidth > 0 else { return nil }
        let alignedWithLongWindowCells = LimitRowView.longWindowCellWidth(inRowOfWidth: topRowWidth) + LimitRowView.horizontalInset
        let alignedWithAllWindowCells = LimitRowView.widthBesideLeadingColumn(inRowOfWidth: topRowWidth) + LimitRowView.horizontalInset
        return alignedWithLongWindowCells >= Self.narrowestFiguresColumn ? alignedWithLongWindowCells : alignedWithAllWindowCells
    }

    private enum ChartTab: String, Hashable { case tokens, average }
    @State private var chartTab: ChartTab = .tokens

    var body: some View {
        let _ = L10n.shared.language
        let hasThroughLoom = (report?.totals.calls ?? 0) > 0
        VStack(alignment: .leading, spacing: Self.sectionSpacing) {
            if let report {
                let gridHours = activityHours(for: report)
                let hasAverage = gridHours != nil
                HStack(alignment: .top, spacing: Self.columnGutter) {
                    tokensTabbedModule(report, gridHours: gridHours)
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    kpiHeroModule(report.allTotals)
                        .frame(width: figuresColumnWidth)
                        .frame(maxWidth: figuresColumnWidth == nil ? .infinity : nil, maxHeight: .infinity, alignment: .topLeading)
                }
                .fixedSize(horizontal: false, vertical: true)
                .onGeometryChange(for: CGFloat.self, of: \.size.width) { topRowWidth = $0 }
                .onChange(of: hasAverage) { _, stillHasAverage in
                    if !stillHasAverage && chartTab != .tokens { chartTab = .tokens }
                }
            }

            if !limits.isEmpty {
                LimitTable(limits: limits, logo: logo, usage: report)
            }

            if let report, hasThroughLoom {
                let balancesByProvider = Dictionary(balances.map { ($0.name, $0) }, uniquingKeysWith: { first, _ in first })
                HStack(alignment: .top, spacing: Self.blockSpacing) {
                    GroupCard(title: L("By model"), groups: report.models, total: report.totals.calls, kind: .model, stretch: true)
                    GroupCard(title: L("By provider"), groups: report.providers, total: report.totals.calls, kind: .provider, balancesByProvider: balancesByProvider, stretch: true)
                }
                .fixedSize(horizontal: false, vertical: true)

                let cachedModels = modelsByUncachedInput(report.models)
                if !cachedModels.isEmpty || report.clients != nil {
                    HStack(alignment: .top, spacing: Self.blockSpacing) {
                        if !cachedModels.isEmpty { GroupCard(title: L("Cache"), groups: cachedModels, total: 0, kind: .cache, stretch: true) }
                        if let clients = report.clients { GroupCard(title: L("By client"), groups: clients, total: report.totals.calls, kind: .client, stretch: true) }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private func modelsByUncachedInput(_ models: [UsageReport.Group]) -> [UsageReport.Group] {
        models.filter { $0.cacheHitShare != nil }.sorted { ($0.tokens.inputNotFromCache, $0.name) > ($1.tokens.inputNotFromCache, $1.name) }
    }

    private func activityHours(for report: UsageReport) -> [[Figures]]? {
        if let weekHours = report.hours, weekHours.count == 7 {
            return weekHours
        }
        guard report.bucket == "hour" else { return nil }
        let points = report.allSeries
        guard !points.isEmpty else { return nil }
        let zero = Figures(calls: 0, errors: 0, in: 0, out: 0, cache_read: 0, reasoning: 0, unpriced: 0, cache_write: nil, cost: nil)
        var grid = Array(repeating: Array(repeating: zero, count: 24), count: 7)
        let calendar = Calendar.current
        for point in points {
            guard let date = parseTime(point.time) else { continue }
            let dayIndex = (calendar.component(.weekday, from: date) + 5) % 7 // Monday = 0 ... Sunday = 6
            let hour = calendar.component(.hour, from: date)
            grid[dayIndex][hour] = Figures(
                calls: point.calls,
                errors: 0,
                in: point.in,
                out: point.out,
                cache_read: 0,
                reasoning: 0,
                unpriced: 0,
                cache_write: nil,
                cost: point.cost
            )
        }
        return grid
    }

    private static let tabSpring: Animation = .spring(response: 0.32, dampingFraction: 0.84)
    private static let swipeThresholdPoints: CGFloat = 28
    private static let tabHeaderHeight: CGFloat = 28
    private static let chartBodyHeight: CGFloat = 184

    private func tokensTabbedModule(_ report: UsageReport, gridHours: [[Figures]]?) -> some View {
        let hasAverage = gridHours != nil
        let activeTab: ChartTab = hasAverage ? chartTab : .tokens
        let averageTitle = report.period == "30d" ? L("Average tokens") : L("Tokens by hour")
        let tabBinding = Binding<ChartTab>(
            get: { activeTab },
            set: { next in
                withAnimation(Self.tabSpring) { chartTab = next }
            }
        )

        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                if hasAverage {
                    AnimatedClipTabs(
                        options: [(.tokens, "Tokens"), (.average, averageTitle)],
                        value: tabBinding
                    )
                } else {
                    Text("Tokens")
                        .font(.ui(0.962, .semibold))
                        .foregroundStyle(Ink.fg)
                }
                Spacer(minLength: 8)
                if activeTab != .tokens {
                    HStack(spacing: 3) {
                        Text(L("Less")).padding(.trailing, 2)
                        ForEach(0..<5, id: \.self) { level in
                            RoundedRectangle(cornerRadius: 2, style: .continuous)
                                .fill(ActivityGridView.cellFill(level))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                                        .strokeBorder(Ink.fg.opacity(level == 0 ? 0.07 : 0.04), lineWidth: 0.5)
                                )
                                .frame(width: 8, height: 8)
                        }
                        Text(L("More")).padding(.leading, 2)
                    }
                    .font(.ui(0.769))
                    .foregroundStyle(Ink.muted)
                }
            }
            .frame(height: Self.tabHeaderHeight)

            ZStack(alignment: .center) {
                if activeTab == .tokens {
                    DotGraphChart(report: report)
                        .id("tokens")
                        .transition(.opacity)
                } else if let hours = gridHours {
                    ActivityGridView(hours: hours, daysSummedIntoEachCell: report.period == "30d" ? daysSummedIntoEachWeekdayHour(ofDaysEndingAt: .now, dayCount: report.series.count) : nil)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .id("average")
                        .transition(.opacity)
                }
            }
            .frame(maxWidth: .infinity)
            .frame(height: Self.chartBodyHeight)
            .contentShape(.rect)
            .simultaneousGesture(
                DragGesture(minimumDistance: Self.swipeThresholdPoints)
                    .onEnded { value in
                        guard hasAverage, abs(value.translation.width) > abs(value.translation.height) else { return }
                        if value.translation.width < -Self.swipeThresholdPoints, chartTab == .tokens {
                            withAnimation(Self.tabSpring) { chartTab = .average }
                        } else if value.translation.width > Self.swipeThresholdPoints, chartTab == .average {
                            withAnimation(Self.tabSpring) { chartTab = .tokens }
                        }
                    }
            )
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }

    private func kpiHeroModule(_ totals: Figures) -> some View {
        let spent = Currency.sorted(totals.cost)
        let spendFigure: (prefix: String?, main: String, subtitle: String) = {
            if let first = spent.first {
                let (symbol, amount) = moneyParts(first.key, first.value)
                let otherCurrencies = spent.dropFirst().map { money($0.key, $0.value) }.joined(separator: " · ")
                let unpricedCalls = totals.unpriced > 0 ? L("+\(totals.unpriced) unpriced") : ""
                return (symbol, amount, [otherCurrencies, unpricedCalls].filter { !$0.isEmpty }.joined(separator: " · ").ifEmpty(L("list price")))
            }
            return (nil, "—", totals.unpriced > 0 ? L("\(totals.unpriced) unpriced") : L("not priced"))
        }()
        let cacheHitText = totals.tokens.cacheHitShare.map { "\(Int(($0 * 100).rounded()))%" } ?? "—"
        let cacheSubtitle = L("\(compact(totals.cache_read)) from cache")

        return VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                Text(L("Spend"))
                    .font(.ui(0.846, .medium))
                    .foregroundStyle(Ink.muted)
                    .lineLimit(1)

                HStack(alignment: .firstTextBaseline, spacing: 2) {
                    if let prefix = spendFigure.prefix {
                        Text(prefix)
                            .font(GeistFont.display(20))
                            .foregroundStyle(Ink.muted)
                            .baselineOffset(9)
                    }
                    Text(spendFigure.main)
                        .font(GeistFont.display(40))
                        .tracking(-1.3)
                        .foregroundStyle(Ink.fg)
                        .lineLimit(1)
                        .minimumScaleFactor(0.75)
                        .rolls(spendFigure.main)
                }

                Text(spendFigure.subtitle)
                    .font(.code(0.769))
                    .foregroundStyle(Ink.faint)
                    .lineLimit(1)
            }

            Spacer(minLength: 10)

            RowDivider()
                .padding(.bottom, 12)

            HStack(alignment: .top, spacing: 14) {
                kpiSecondaryItem(
                    label: "Tokens",
                    value: compact(totals.in + totals.out),
                    subtitle: L("in \(compact(totals.in)) · out \(compact(totals.out))")
                        .replacingOccurrences(of: " · ", with: "\n")
                )
                kpiSecondaryItem(
                    label: L("Cache hit"),
                    value: cacheHitText,
                    subtitle: cacheSubtitle
                )
                kpiSecondaryItem(
                    label: L("Calls"),
                    value: compact(totals.calls),
                    subtitle: "\(L("Reasoning")) \(compact(totals.reasoning))"
                )
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func kpiSecondaryItem(
        label: String,
        value: String,
        subtitle: String
    ) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(.ui(0.769, .regular))
                .foregroundStyle(Ink.muted)
                .lineLimit(1)

            Text(value)
                .font(GeistFont.display(21))
                .tracking(-0.6)
                .foregroundStyle(Ink.fg)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
                .rolls(value)

            Text(subtitle)
                .font(.code(0.71))
                .foregroundStyle(Ink.faint)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }
}

private struct DotGraphChart: View {
    let report: UsageReport
    @State private var hoveredIndex: Int?
    @State private var plotWidth: CGFloat = 0
    @State private var tipWidth: CGFloat = 160

    private struct Sample {
        let date: Date
        let point: UsageReport.Point
        let total: Int
    }

    var body: some View {
        let hourly = report.bucket == "hour"
        let samples = report.allSeries.compactMap { point -> Sample? in
            guard let date = parseTime(point.time) else { return nil }
            return Sample(date: date, point: point, total: point.in + point.out)
        }
        let repeatFactor = (!hourly && samples.count > 0 && samples.count <= Self.sparseSampleLimit) ? 3 : 1
        let columns: [(sampleIndex: Int, total: Double)] = {
            if repeatFactor == 1 {
                return samples.enumerated().map { ($0.offset, Double($0.element.total)) }
            }
            var smoothedColumns: [(Int, Double)] = []
            for index in 0..<samples.count {
                let current = Double(samples[index].total)
                let previous = index > 0 ? Double(samples[index - 1].total) : current
                let next = index + 1 < samples.count ? Double(samples[index + 1].total) : current
                smoothedColumns.append((index, current * Self.ownWeight + previous * Self.neighbourWeight))
                smoothedColumns.append((index, current))
                smoothedColumns.append((index, current * Self.ownWeight + next * Self.neighbourWeight))
            }
            return smoothedColumns
        }()

        let maxTotal = columns.map(\.total).max() ?? 0
        let lastActiveColumn = columns.lastIndex { $0.total > 0 } ?? max(0, columns.count - 1)
        let recentStart = max(0, lastActiveColumn - max(2, columns.count / 6))
        let maxRows = Self.maxRows
        let hoveredSampleIndex = hoveredIndex.flatMap { index -> Int? in
            guard index >= 0 && index < columns.count else { return nil }
            return columns[index].sampleIndex
        }

        return VStack(alignment: .leading, spacing: 6) {
            Canvas { context, size in
                guard !columns.isEmpty else { return }
                let columnWidth = size.width / CGFloat(columns.count)
                let baseRadius = Self.dotDiameter * 0.5
                let stepY = Self.dotDiameter + Self.rowSpacing

                for (columnIndex, column) in columns.enumerated() {
                    let normalized = maxTotal > 0 ? (column.total / maxTotal) : 0
                    let dotCount = normalized > 0 ? max(1, min(maxRows, Int((normalized * Double(maxRows - 1)).rounded()) + 1)) : 1
                    let isHovered = hoveredSampleIndex != nil && column.sampleIndex == hoveredSampleIndex
                    let isDimmed = hoveredSampleIndex != nil && !isHovered
                    let isRecentColumn = column.total > 0 && columnIndex >= recentStart && columnIndex <= lastActiveColumn
                    let baseColor = isHovered
                        ? Ink.data
                        : isRecentColumn
                            ? Ink.data.opacity(0.92)
                            : (column.total > 0 ? Ink.data.opacity(0.32) : Ink.fg.opacity(0.14))
                    let color = isDimmed ? baseColor.opacity(0.22) : baseColor
                    let radius = isHovered ? baseRadius * Self.hoveredScale : baseRadius
                    let centerX = (CGFloat(columnIndex) + 0.5) * columnWidth

                    var columnPath = Path()
                    for rowIndex in 0..<dotCount {
                        let centerY = size.height - baseRadius - CGFloat(rowIndex) * stepY
                        columnPath.addEllipse(in: CGRect(x: centerX - radius, y: centerY - radius, width: radius * 2, height: radius * 2))
                    }
                    context.fill(columnPath, with: .color(color))
                }
            }
            .padding(.horizontal, Self.horizontalPaddingPoints)
            .padding(.top, 8)
            .padding(.bottom, 2)
            .frame(maxWidth: .infinity)
            .frame(height: Self.plotHeight)
            .onGeometryChange(for: CGFloat.self, of: \.size.width) { plotWidth = $0 }
            .contentShape(.rect)
            .onContinuousHover { phase in
                guard case .active(let pointer) = phase, plotWidth > 0, !columns.isEmpty else {
                    hoveredIndex = nil
                    return
                }
                let usableWidth = max(1, plotWidth - Self.horizontalPaddingPoints * 2)
                let hoverFraction = min(1, max(0, (pointer.x - Self.horizontalPaddingPoints) / usableWidth))
                hoveredIndex = min(columns.count - 1, max(0, Int((hoverFraction * CGFloat(columns.count)).rounded(.down))))
            }
            .overlay(alignment: .topLeading) {
                if let sampleIndex = hoveredSampleIndex, sampleIndex < samples.count {
                    let sample = samples[sampleIndex]
                    if sample.point.calls > 0 {
                        let columnIndex = hoveredIndex ?? 0
                        Tip(
                            title: spanLabel(sample.date, hourly: hourly),
                            calls: Double(sample.point.calls),
                            out: sample.point.out,
                            in: sample.point.in,
                            cost: sample.point.cost
                        )
                        .onGeometryChange(for: CGFloat.self, of: \.size.width) { tipWidth = $0 }
                        .offset(x: besideX(columnIndex, of: max(1, columns.count), width: plotWidth, spacing: 0, tip: tipWidth))
                        .allowsHitTesting(false)
                    }
                }
            }

            if !samples.isEmpty {
                let strideCount = hourly ? 6 : (samples.count <= 7 ? 1 : 7)
                HStack(spacing: 0) {
                    ForEach(Array(samples.enumerated()), id: \.offset) { index, sample in
                        let showsLabel = index % strideCount == 0 || (index == samples.count - 1 && !hourly && samples.count <= 7)
                        Text(showsLabel ? axisTickLabel(sample.date, hourly: hourly) : " ")
                            .font(.code(0.68))
                            .foregroundStyle(Ink.muted)
                            .lineLimit(1)
                            .fixedSize()
                            .frame(maxWidth: .infinity, alignment: index == 0 ? .leading : (index == samples.count - 1 ? .trailing : .center))
                    }
                }
                .padding(.horizontal, Self.horizontalPaddingPoints)
                .frame(height: 14)
            }
        }
    }

    private static let sparseSampleLimit = 10
    private static let ownWeight = 0.72
    private static let neighbourWeight = 0.28
    private static let maxRows = 12
    private static let dotDiameter: CGFloat = 4.5
    private static let rowSpacing: CGFloat = 5
    private static let hoveredScale: CGFloat = 1.45
    private static let plotHeight: CGFloat = 126
    private static let horizontalPaddingPoints: CGFloat = 4

    private func axisTickLabel(_ date: Date, hourly: Bool) -> String {
        if hourly {
            return twentyFourHourClock(date)
        }
        return date.formatted(.dateTime.month(.abbreviated).day().locale(L10n.locale))
    }
}

private struct ActivityGridView: View {
    let hours: [[Figures]] // Monday first (0..6), then 24 hours (0..23)
    var daysSummedIntoEachCell: [[Int]]?
    @State private var hovered: Cell?
    @State private var gridWidth: CGFloat = 0
    @State private var tipWidth: CGFloat = 160

    private struct Cell: Equatable { let day, hour: Int }
    private static let gap: CGFloat = 2.5
    private static let cellHeight: CGFloat = 11.2

    private static let opacityByHeatLevel = [0.24, 0.45, 0.70, 0.95]

    static func cellFill(_ level: Int) -> Color {
        level == 0 ? Ink.blank : Ink.data.opacity(opacityByHeatLevel[min(level, opacityByHeatLevel.count) - 1])
    }

    private func daysSummed(into day: Int, _ hour: Int) -> Int { max(daysSummedIntoEachCell?[day][hour] ?? 1, 1) }

    private func typicalTokens(_ day: Int, _ hour: Int) -> Int {
        (hours[day][hour].in + hours[day][hour].out) / daysSummed(into: day, hour)
    }

    var body: some View {
        let steps = HeatLevel.steps((0..<7).flatMap { day in (0..<24).map { typicalTokens(day, $0) } })
        return VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Color.clear.frame(width: 24, height: 1)
                HStack(spacing: Self.gap) {
                    ForEach(0..<24, id: \.self) { hour in
                        Text(hour % 6 == 0 ? String(format: "%02d:00", hour) : " ")
                            .font(.code(0.68))
                            .foregroundStyle(Ink.muted)
                            .lineLimit(1)
                            .fixedSize()
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            .frame(height: 12)

            HStack(alignment: .top, spacing: 6) {
                VStack(alignment: .leading, spacing: Self.gap) {
                    ForEach(0..<7, id: \.self) { day in
                        Text(day % 2 == 0 ? HeatLevel.weekday(day) : " ")
                            .font(.ui(0.68))
                            .foregroundStyle(Ink.muted)
                            .frame(height: Self.cellHeight)
                    }
                }
                .frame(width: 24, alignment: .leading)

                VStack(spacing: Self.gap) {
                    ForEach(0..<7, id: \.self) { day in
                        HStack(spacing: Self.gap) {
                            ForEach(0..<24, id: \.self) { hour in
                                let level = HeatLevel.level(typicalTokens(day, hour), steps)
                                let isHovered = hovered == Cell(day: day, hour: hour)
                                RoundedRectangle(cornerRadius: 2.5, style: .continuous)
                                    .fill(Self.cellFill(level))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 2.5, style: .continuous)
                                            .strokeBorder(
                                                isHovered ? Ink.fg.opacity(0.65) : Ink.fg.opacity(level == 0 ? 0.065 : 0.04),
                                                lineWidth: isHovered ? 1.0 : 0.5
                                            )
                                    )
                                    .frame(maxWidth: .infinity)
                                    .frame(height: Self.cellHeight)
                            }
                        }
                    }
                }
                .onGeometryChange(for: CGFloat.self, of: \.size.width) { gridWidth = $0 }
                .contentShape(.rect)
                .onContinuousHover { phase in
                    guard case .active(let pointer) = phase, gridWidth > 0 else { hovered = nil; return }
                    let columnPitch = (gridWidth + Self.gap) / 24.0
                    let rowPitch = Self.cellHeight + Self.gap
                    let hour = min(max(Int(pointer.x / columnPitch), 0), 23)
                    let day = min(max(Int(pointer.y / rowPitch), 0), 6)
                    hovered = Cell(day: day, hour: hour)
                }
                .overlay(alignment: .topLeading) {
                    if let cell = hovered, case let figures = hours[cell.day][cell.hour], figures.calls > 0 {
                        Tip(
                            title: HeatLevel.weekday(cell.day) + " · " + String(format: "%02d:00–%02d:00", cell.hour, cell.hour + 1),
                            calls: Double(figures.calls) / Double(daysSummed(into: cell.day, cell.hour)),
                            out: figures.out / daysSummed(into: cell.day, cell.hour),
                            in: figures.in / daysSummed(into: cell.day, cell.hour),
                            cost: figures.cost?.mapValues { $0 / Double(daysSummed(into: cell.day, cell.hour)) }
                        )
                        .onGeometryChange(for: CGFloat.self, of: \.size.width) { tipWidth = $0 }
                        .offset(x: besideX(cell.hour, of: 24, width: gridWidth, spacing: Self.gap, tip: tipWidth))
                        .allowsHitTesting(false)
                    }
                }
            }
        }
    }
}


private struct AnimatedClipTabs<V: Hashable>: View {
    private static var coordinateSpaceName: String { "animatedClipTabsSpace" }
    private static var pillSpring: Animation { .spring(response: 0.32, dampingFraction: 0.84) }

    let options: [(V, String)]
    @Binding var value: V

    @State private var frameByIndex: [Int: CGRect] = [:]
    @State private var hoveredIndex: Int?

    private var activeIndex: Int {
        options.firstIndex(where: { $0.0 == value }) ?? 0
    }

    private var activeRect: CGRect {
        frameByIndex[activeIndex] ?? .zero
    }

    var body: some View {
        HStack(spacing: 2) {
            ForEach(Array(options.enumerated()), id: \.offset) { index, item in
                Button {
                    if value != item.0 {
                        value = item.0
                    }
                } label: {
                    Text(item.1)
                        .font(.ui(0.846, .medium))
                        .foregroundStyle(hoveredIndex == index ? Ink.fg : Ink.muted)
                        .padding(.horizontal, 11)
                        .frame(height: 22)
                        .contentShape(.capsule)
                }
                .buttonStyle(.plain)
                .onHover { isOver in
                    hoveredIndex = isOver ? index : (hoveredIndex == index ? nil : hoveredIndex)
                }
                .background(
                    GeometryReader { geometry in
                        Color.clear.preference(
                            key: AnimatedTabFramesKey.self,
                            value: [index: geometry.frame(in: .named(Self.coordinateSpaceName))]
                        )
                    }
                )
            }
        }
        .overlay {
            HStack(spacing: 2) {
                ForEach(Array(options.enumerated()), id: \.offset) { _, item in
                    Text(item.1)
                        .font(.ui(0.846, .medium))
                        .foregroundStyle(Ink.onFg)
                        .padding(.horizontal, 11)
                        .frame(height: 22)
                }
            }
            .background(Ink.fg)
            .clipShape(ClipPillShape(minX: activeRect.minX, width: activeRect.width))
            .animation(Self.pillSpring, value: value)
            .allowsHitTesting(false)
        }
        .coordinateSpace(name: Self.coordinateSpaceName)
        .onPreferenceChange(AnimatedTabFramesKey.self) { frameByIndex = $0 }
        .padding(3)
        .background(Ink.well, in: Capsule())
        .overlay(Capsule().strokeBorder(Ink.line, lineWidth: 1))
        .fixedSize()
    }
}

private struct ClipPillShape: Shape {
    var minX: CGFloat
    var width: CGFloat

    var animatableData: AnimatablePair<CGFloat, CGFloat> {
        get { AnimatablePair(minX, width) }
        set {
            minX = newValue.first
            width = newValue.second
        }
    }

    func path(in rect: CGRect) -> Path {
        guard width > 0, rect.height > 0 else { return Path() }
        let pill = CGRect(x: minX, y: 0, width: width, height: rect.height)
        return Path(roundedRect: pill, cornerRadius: rect.height / 2, style: .continuous)
    }
}

private struct AnimatedTabFramesKey: PreferenceKey {
    static let defaultValue: [Int: CGRect] = [:]
    static func reduce(value: inout [Int: CGRect], nextValue: () -> [Int: CGRect]) {
        value.merge(nextValue(), uniquingKeysWith: { _, new in new })
    }
}
