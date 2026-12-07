import AppKit
import SwiftUI

struct Panel: View {
    @Environment(Store.self) private var store
    private var catalog: Catalog { Catalog.shared }
    @Environment(\.openWindow) private var openWindow
    @State private var contentHeight: CGFloat = 0
    @State private var refreshIconTurns = 0
    @State private var cardIDsWithModelsExpanded: Set<String> = []
    @State private var dismissedFailureTimeByProviderID = UserDefaults.standard.dictionary(forKey: Panel.dismissedDefaultsKey) as? [String: Double] ?? [:]

    private static let dismissedDefaultsKey = "dismissed"
    private static let screenShareForScrollArea = 0.74
    private static let headerChromeHeight: CGFloat = 110
    private static let fallbackScreenHeightPoints: CGFloat = 800
    private static let maxProviderItems = 8
    private static let panelWidthPoints: CGFloat = 368
    private static let expandDurationSeconds = 0.22
    private static let wordmarkScale: CGFloat = 1.12
    private static let statusDotSidePoints: CGFloat = 7
    private static let groundOpacity = 0.56
    private static let refreshSpinInterval: Duration = .seconds(1)

    private static var maxScrollHeight: CGFloat {
        (NSScreen.main?.visibleFrame.height ?? fallbackScreenHeightPoints) * screenShareForScrollArea - headerChromeHeight
    }

    private var problems: [(Provider, ProviderHealth)] {
        catalog.providers.compactMap { provider in
            let health = healthOf(provider)
            return health == .ok || health == .idle || isDismissed(provider) ? nil : (provider, health)
        }
    }

    private func lastFailureTime(_ provider: Provider) -> Double { parseTime(provider.last_fail)?.timeIntervalSince1970 ?? 0 }

    private func isDismissed(_ provider: Provider) -> Bool {
        guard healthOf(provider) == .failing, let dismissedFailureTime = dismissedFailureTimeByProviderID[provider.id] else { return false }
        return lastFailureTime(provider) <= dismissedFailureTime
    }

    private func dismiss(_ provider: Provider) {
        dismissedFailureTimeByProviderID[provider.id] = lastFailureTime(provider)
        UserDefaults.standard.set(dismissedFailureTimeByProviderID, forKey: Self.dismissedDefaultsKey)
    }

    private func toggleModelsExpanded(_ cardID: String) {
        withAnimation(.easeInOut(duration: Self.expandDurationSeconds)) {
            if cardIDsWithModelsExpanded.contains(cardID) {
                cardIDsWithModelsExpanded.remove(cardID)
            } else {
                cardIDsWithModelsExpanded.insert(cardID)
            }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            header
            if let error = store.error {
                PanelCard {
                    Text(error).font(.callout).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            if !problems.isEmpty {
                PanelCard {
                    VStack(spacing: 6) {
                        ForEach(Array(problems.enumerated()), id: \.element.0.id) { index, problem in
                            let (provider, health) = problem
                            if index > 0 { PanelHairline() }
                            HStack(spacing: 10) {
                                Logo(icon: Logos.provider(provider), title: provider.displayName, size: 20)
                                Text(provider.displayName).font(.callout.weight(.medium)).lineLimit(1)
                                Spacer()
                                Text(health == .failing ? "\(health.label) · \(timeAgo(parseTime(provider.last_fail)))" : health.label)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                Circle().fill(health == .failing ? Ink.bad : Ink.warn).frame(width: 7, height: 7)
                                if health == .failing {
                                    Button { dismiss(provider) } label: {
                                        Image(systemName: "xmark")
                                            .font(.system(size: 9, weight: .bold))
                                            .frame(width: 16, height: 16)
                                            .contentShape(.rect)
                                    }
                                    .buttonStyle(.borderless)
                                    .foregroundStyle(.secondary)
                                    .help(L("Dismiss until it fails again"))
                                }
                            }
                            .help(health == .failing ? provider.last_error ?? "" : "")
                        }
                    }
                }
            }
            ScrollView(.vertical, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 12) { usageSections }
                    .padding(.horizontal, 16)
                    .padding(.bottom, 2)
                    .onGeometryChange(for: CGFloat.self, of: \.size.height) { contentHeight = $0 }
            }
            .scrollIndicators(.hidden)
            .scrollDisabled(contentHeight <= Self.maxScrollHeight)
            .scrollBounceBehavior(.basedOnSize)
            .frame(height: min(contentHeight, Self.maxScrollHeight))
            .padding(.horizontal, -16)
        }
        .padding(16)
        .frame(width: Self.panelWidthPoints)
        .background { Rectangle().fill(Ink.ground.opacity(Self.groundOpacity)).allowsHitTesting(false) }
        .task { await store.refresh() }
        .onChange(of: store.refreshing) { _, isRefreshing in if isRefreshing { turnRefreshIcon() } }
    }

    private var header: some View {
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                BrandMark(live: true)
                LoomWordmark(scale: Self.wordmarkScale)
            }
            Spacer()
            if problems.isEmpty && !catalog.providers.isEmpty && store.error == nil {
                let dismissedCount = catalog.providers.filter(isDismissed).count
                Button { open(.providers) } label: {
                    Circle()
                        .fill(dismissedCount > 0 ? Color.secondary : .green)
                        .frame(width: Self.statusDotSidePoints, height: Self.statusDotSidePoints)
                        .frame(width: 18, height: 18)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
                .help("\(Self.providerSummary(total: catalog.providers.count, dismissed: dismissedCount)) · \(L("Open Providers"))")
            }
            PanelGlassIconButton(symbol: "arrow.clockwise", turns: refreshIconTurns, tip: L("Refresh")) {
                Task { await store.refresh(fresh: true) }
            }
            PanelGlassIconButton(symbol: "macwindow", tip: L("Open Loom")) {
                open(nil)
            }
        }
    }

    private static func providerSummary(total: Int, dismissed: Int) -> String {
        if dismissed > 0 {
            return L("\(total - dismissed) OK · \(dismissed) failing")
        }
        return total == 1 ? L("1 provider, not failing") : L("\(total) providers, none failing")
    }

    private func open(_ tab: Tab?) { openMain(tab, openWindow) }

    struct ProviderItem: Identifiable {
        let id: String // "plan:<providerId>"
        let providerId: String
        let name: String
        let logo: String?
        let spend: Spend?
        let balanceLimit: Limit?
    }

    static func providerItems(
        spends: [Spend],
        balances: [Limit],
        plans: [Limit],
        providers configured: [Provider],
        logo: (String) -> String?
    ) -> [ProviderItem] {
        let planIDs = Set(plans.map(\.id))
        let balanceByName = Dictionary(balances.map { ($0.name, $0) }, uniquingKeysWith: { first, _ in first })
        var items: [ProviderItem] = []
        var seenProviderIDs: Set<String> = []

        for spend in spends where spend.id.hasPrefix("plan:") && !planIDs.contains(spend.id) {
            let providerID = String(spend.id.dropFirst("plan:".count))
            seenProviderIDs.insert(providerID)
            items.append(
                ProviderItem(
                    id: spend.id,
                    providerId: providerID,
                    name: spend.name,
                    logo: spend.logo,
                    spend: spend,
                    balanceLimit: balanceByName[providerID]
                )
            )
        }

        for balance in balances where !seenProviderIDs.contains(balance.name) && !planIDs.contains("plan:" + balance.name) {
            guard balance.balance != nil || balance.error != nil else { continue }
            seenProviderIDs.insert(balance.name)
            let provider = configured.first { $0.id == balance.name }
            items.append(
                ProviderItem(
                    id: "plan:" + balance.name,
                    providerId: balance.name,
                    name: provider?.displayName ?? balance.title,
                    logo: logo(balance.name) ?? balance.logo(configured),
                    spend: nil,
                    balanceLimit: balance
                )
            )
        }

        return Array(items.prefix(maxProviderItems))
    }

    @ViewBuilder private var usageSections: some View {
        totalsCard(L("Today"), store.usage)

        let limits = ordered(store.limits)
        let agentLimits = limits.filter { !$0.isPlan }
        let codingPlans = limits.filter(\.isPlan)
        let spendsToday = Spend.all(store.usage, providers: catalog.providers, logo: catalog.logo)
        let spendsOfAgentsWithoutLimits = spendsToday.filter { spend in
            spend.id.hasPrefix("agent:") && !agentLimits.contains { $0.id == spend.id }
        }
        let apiProviders = Self.providerItems(
            spends: spendsToday,
            balances: store.balances,
            plans: limits,
            providers: catalog.providers,
            logo: catalog.logo
        )

        if !agentLimits.isEmpty || !spendsOfAgentsWithoutLimits.isEmpty {
            SectionBlock(title: L("Coding agents")) {
                ForEach(agentLimits) { limit in
                    LimitCard(
                        limit: limit,
                        logo: logo(limit),
                        today: spendsToday.first { $0.id == limit.id },
                        isExpanded: cardIDsWithModelsExpanded.contains(limit.id),
                        onToggle: { toggleModelsExpanded(limit.id) }
                    )
                }
                ForEach(spendsOfAgentsWithoutLimits) { spend in
                    ProviderSpendCard(
                        title: spend.name,
                        logo: spend.logo,
                        balanceLimit: nil,
                        spend: spend,
                        isExpanded: cardIDsWithModelsExpanded.contains(spend.id),
                        onToggle: { toggleModelsExpanded(spend.id) }
                    )
                }
            }
        }

        if !codingPlans.isEmpty {
            SectionBlock(title: L("Coding plans")) {
                ForEach(codingPlans) { plan in
                    LimitCard(
                        limit: plan,
                        logo: logo(plan),
                        today: spendsToday.first { $0.id == plan.id },
                        isExpanded: cardIDsWithModelsExpanded.contains(plan.id),
                        onToggle: { toggleModelsExpanded(plan.id) }
                    )
                }
            }
        }

        if !apiProviders.isEmpty {
            SectionBlock(title: L("API providers")) {
                ForEach(apiProviders) { item in
                    ProviderSpendCard(
                        title: item.name,
                        logo: item.logo,
                        balanceLimit: item.balanceLimit,
                        spend: item.spend,
                        isExpanded: cardIDsWithModelsExpanded.contains(item.id),
                        onToggle: { toggleModelsExpanded(item.id) }
                    )
                }
            }
        }
    }

    struct Day {
        var calls = 0
        var tokens = Tokens()
        var cost: [String: Double] = [:]

        var line: String {
            guard calls > 0 else { return L("No calls yet") }
            var parts: [String] = []
            if !Currency.sorted(cost).isEmpty { parts.append(panelCents(cost)) }
            parts.append(compact(tokens.total) + " tokens")
            parts.append(callsText(calls))
            return parts.joined(separator: " · ")
        }
    }

    private func totalsCard(_ label: String, _ report: UsageReport?) -> some View {
        let loom = Day(calls: report?.totals.calls ?? 0, tokens: report?.totals.tokens ?? Tokens(), cost: report?.totals.cost ?? [:])
        let own = (report?.direct ?? []).reduce(into: Day()) { day, group in
            day.calls += group.calls
            day.tokens = day.tokens + group.tokens
            for (currency, amount) in group.cost ?? [:] { day.cost[currency, default: 0] += amount }
        }
        var all = Day(calls: loom.calls + own.calls, tokens: loom.tokens + own.tokens, cost: loom.cost)
        for (currency, amount) in own.cost { all.cost[currency, default: 0] += amount }
        let breakdown = L("\(all.tokens.kinds)\n\nThrough Loom: \(loom.line)\nDirect, the agents to their own services: \(own.line)")
        return VStack(spacing: 8) {
            HStack(spacing: 8) {
                Text(label).font(.callout.weight(.medium)).foregroundStyle(.secondary)
                Spacer(minLength: 8)
                Text(all.line).font(.callout.weight(.semibold)).monospacedDigit().lineLimit(1)
            }
            .padding(.horizontal, 4)
            .help(breakdown)
            PanelHairline()
        }
    }

    private func logo(_ limit: Limit) -> String? { limit.logo(catalog.providers) }

    private func turnRefreshIcon() {
        refreshIconTurns += 1
        Task {
            try? await Task.sleep(for: Self.refreshSpinInterval)
            if store.refreshing { turnRefreshIcon() }
        }
    }
}

extension ProviderHealth {
    var label: String {
        switch self {
        case .ok: L("OK")
        case .idle: L("No calls yet")
        case .failing: L("Failing")
        case .missing(let what): what
        }
    }
}

private struct SectionBlock<Content: View>: View {
    let title: String
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            Text(title)
                .font(.caption.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 4)
            VStack(spacing: 8) {
                content
            }
        }
    }
}

private struct PanelCard<Content: View>: View {
    var verticalPadding: CGFloat = 10
    @ViewBuilder let content: Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 11, style: .continuous)
        let fill = Color.white.opacity(0.04)
        let stroke = Ink.line
        content
            .padding(.horizontal, 12)
            .padding(.vertical, verticalPadding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background {
                shape
                    .fill(fill)
                    .overlay {
                        shape.strokeBorder(stroke, lineWidth: 0.5)
                    }
            }
    }
}

private struct PanelHairline: View {
    var body: some View {
        Rectangle()
            .fill(Ink.tile)
            .frame(height: 0.5)
    }
}

struct PlanHead<Trailing: View>: View {
    let title: String
    let logo: String?
    var note: String? = nil
    @ViewBuilder var trailing: Trailing

    init(title: String, logo: String?, note: String? = nil, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.title = title
        self.logo = logo
        self.note = note
        self.trailing = trailing()
    }

    var body: some View {
        HStack(alignment: .center, spacing: 7) {
            Logo(icon: logo, title: title, size: 16, bare: true)
            Text(title).font(.callout.weight(.semibold)).lineLimit(1)
            if let note, !note.isEmpty {
                Text(note)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 6)
            trailing
        }
    }
}

private struct BalanceBadge: View {
    let limit: Limit

    var body: some View {
        if let balance = panelBalance(limit.balance) {
            Text(L("Bal \(balance)"))
                .font(.caption.weight(.medium))
                .monospacedDigit()
                .foregroundStyle(.primary.opacity(0.85))
                .padding(.horizontal, 7)
                .padding(.vertical, 2)
                .background(
                    Capsule()
                        .fill(Ink.tile)
                )
                .help(balanceTip(limit))
        } else if let error = limit.error, !error.isEmpty {
            Image(systemName: "exclamationmark.circle")
                .font(.caption)
                .foregroundStyle(Ink.warn)
                .help(error)
        }
    }
}

struct TodaySpend: View {
    let spend: Spend?
    var isExpanded: Bool = false
    var onToggle: (() -> Void)? = nil

    private static let maxExpandedModels = 10

    var body: some View {
        if let spend {
            let models = spend.models
            let summaryLine = Panel.Day(calls: spend.group.calls, tokens: spend.group.tokens, cost: spend.group.cost ?? [:]).line

            if models.count <= 1 {
                // The only model's figures are the total's: one row says both, not the same numbers on two lines.
                HStack(spacing: 6) {
                    HStack(spacing: 4) {
                        Text(L("Today")).foregroundStyle(.secondary).fixedSize()
                        if let only = models.first {
                            Text("·").foregroundStyle(.tertiary)
                            Text(bareModel(only.name, provider: only.provider))
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 8)
                    Text(summaryLine)
                        .foregroundStyle(.primary.opacity(0.9))
                        .lineLimit(1)
                        .layoutPriority(1)
                }
                .font(.caption)
                .monospacedDigit()
                .help(spend.help)
            } else {
                VStack(alignment: .leading, spacing: 5) {
                    Button {
                        onToggle?()
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "chevron.right")
                                .font(.system(size: 9, weight: .semibold))
                                .foregroundStyle(.tertiary)
                                .rotationEffect(.degrees(isExpanded ? 90 : 0))
                                .frame(width: 10)
                            Text(L("Today")).foregroundStyle(.secondary).fixedSize()
                            Text("·").foregroundStyle(.tertiary)
                            Text(L("\(models.count) models"))
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                            Spacer(minLength: 8)
                            Text(summaryLine)
                                .foregroundStyle(.primary.opacity(0.9))
                                .lineLimit(1)
                                .layoutPriority(1)
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .help(spend.help)

                    if isExpanded {
                        VStack(alignment: .leading, spacing: 4) {
                            ForEach(models.prefix(Self.maxExpandedModels)) { model in
                                let cost = panelCents(model.cost)
                                HStack(spacing: 10) {
                                    Text(bareModel(model.name, provider: model.provider))
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                    Spacer(minLength: 8)
                                    Text(compact(model.tokens.total))
                                        .foregroundStyle(.secondary)
                                    Text(cost)
                                        .foregroundStyle(cost == "—" ? .tertiary : .primary)
                                        .frame(minWidth: 52, alignment: .trailing)
                                }
                                .padding(.leading, 16)
                                .help(model.tokens.kinds + "\n\n" + callsText(model.calls))
                            }
                            if models.count > Self.maxExpandedModels {
                                let more = models.count - Self.maxExpandedModels
                                Text(L("\(more) more models"))
                                    .foregroundStyle(.tertiary)
                                    .padding(.leading, 16)
                            }
                        }
                        .padding(.top, 1)
                        .transition(.opacity)
                    }
                }
                .clipped()
                .font(.caption)
                .monospacedDigit()
            }
        }
    }
}

private struct LimitCard: View {
    let limit: Limit
    let logo: String?
    let today: Spend?
    let isExpanded: Bool
    let onToggle: () -> Void

    var body: some View {
        PanelCard {
            VStack(alignment: .leading, spacing: 8) {
                PlanHead(title: limit.title, logo: logo, note: planNote(limit))
                if limit.windows.isEmpty, let error = limit.error {
                    Text(error).font(.caption).foregroundStyle(.red)
                } else if !limit.windows.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(windowGroups(limit.windows)) { group in
                            if let name = group.name {
                                Text(localizedWindowGroup(name))
                                    .font(.caption.weight(.medium))
                                    .foregroundStyle(.secondary)
                                    .padding(.top, group.id == limit.windows.first?.group ? 0 : 3)
                            }
                            ForEach(group.windows, id: \.self) { WindowLine(window: $0) }
                        }
                    }
                }
                if today != nil {
                    PanelHairline()
                    TodaySpend(spend: today, isExpanded: isExpanded, onToggle: onToggle)
                }
            }
        }
    }
}

private struct ProviderSpendCard: View {
    let title: String
    let logo: String?
    let balanceLimit: Limit?
    let spend: Spend?
    let isExpanded: Bool
    let onToggle: () -> Void

    var body: some View {
        PanelCard(verticalPadding: spend == nil ? 8 : 10) {
            VStack(alignment: .leading, spacing: 7) {
                PlanHead(title: title, logo: logo) {
                    if let balanceLimit {
                        BalanceBadge(limit: balanceLimit)
                    }
                }
                if spend != nil {
                    PanelHairline()
                    TodaySpend(spend: spend, isExpanded: isExpanded, onToggle: onToggle)
                }
            }
        }
    }
}

struct WindowLine: View {
    private static let resetRevealResponseSeconds = 0.45
    private static let resetRevealDamping = 0.92
    private static let nameColumnWidthPoints: CGFloat = 50
    private static let percentColumnWidthPoints: CGFloat = 34

    let window: LimitWindow
    @State private var isHoveringRow = false

    static func statusText(window: LimitWindow, now: Date = .now) -> (text: String, urgent: Bool) {
        let resetsAt = parseTime(window.resets_at)
        let hasStartedOver = resetsAt.map { $0 <= now } ?? false
        let pace = hasStartedOver ? nil : Pace(window, now: now)
        if let runsOutAt = pace?.runsOut {
            return (L("Out in \(localizedTimeLeft(runsOutAt, now: now))"), true)
        }
        if hasStartedOver {
            return (L("Started over"), false)
        }
        guard let resetsAt else { return ("", false) }
        return (L("Resets in \(localizedTimeLeft(resetsAt, now: now))"), false)
    }

    var body: some View {
        let resetsAt = parseTime(window.resets_at)
        let hasStartedOver = resetsAt.map { $0 <= .now } ?? false
        let used = hasStartedOver ? 0 : min(100, max(0, window.used))
        let pace = hasStartedOver ? nil : Pace(window)
        let status = Self.statusText(window: window)
        let showsResetCountdown = (isHoveringRow || status.urgent) && !status.text.isEmpty

        HStack(spacing: 8) {
            Text(windowName(window))
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .frame(width: Self.nameColumnWidthPoints, alignment: .leading)
            UsageGauge(usedPercent: used, evenPacePercent: pace?.expected)
                .padding(.vertical, 5)
                .help(help(resetsAt: resetsAt, pace))
            Text(used > 0 && used < 0.5 ? "<1%" : "\(Int(used.rounded()))%")
                .font(.caption.weight(used > 0 ? .semibold : .regular))
                .monospacedDigit()
                .rolls(used)
                .foregroundStyle(UsageGauge.tint(used) ?? (used > 0 ? .primary : .secondary))
                .frame(width: Self.percentColumnWidthPoints, alignment: .trailing)
            if showsResetCountdown {
                Text(status.text)
                    .font(.caption)
                    .monospacedDigit()
                    .lineLimit(1)
                    .fixedSize()
                    .foregroundStyle(status.urgent ? Ink.warn : .secondary)
                    .transition(.move(edge: .trailing).combined(with: .opacity))
            }
        }
        .contentShape(.rect)
        .onHover { isInside in
            withAnimation(.spring(response: Self.resetRevealResponseSeconds, dampingFraction: Self.resetRevealDamping)) {
                isHoveringRow = isInside
            }
        }
        .clipped()
    }

    private func help(resetsAt: Date?, _ pace: Pace?) -> String {
        let formatDateTime = { (date: Date) in date.formatted(Date.FormatStyle(date: .abbreviated, time: .shortened).locale(L10n.locale)) }
        guard let resetsAt else { return "" }
        guard let runsOutAt = pace?.runsOut else {
            return L("Starts over \(formatDateTime(resetsAt))")
        }
        return L("Runs out around \(formatDateTime(runsOutAt)) at this pace; starts over \(formatDateTime(resetsAt))")
    }
}

private struct PanelGlassIconButton: View {
    private static let buttonSide: CGFloat = 26
    private static let hoverDurationSeconds = 0.14
    private static let symbolSizePoints: CGFloat = 12
    private static let restingSymbolOpacity = 0.68
    private static let rimLineWidthPoints: CGFloat = 0.6
    private static let darkFillOpacity = (hovered: 0.12, resting: 0.04)
    private static let lightFillOpacity = (hovered: 0.55, resting: 0.22)
    private static let darkRimHighlightOpacity = (hovered: 0.28, resting: 0.14)
    private static let lightRimHighlightOpacity = (hovered: 0.85, resting: 0.55)
    private static let rimShadeOpacity = (hovered: 0.12, resting: 0.06)

    let symbol: String
    var turns: Int = 0
    let tip: String
    let action: () -> Void
    @Environment(\.colorScheme) private var colorScheme
    @State private var isHovered = false

    private var fillOpacity: Double {
        let opacity = colorScheme == .dark ? Self.darkFillOpacity : Self.lightFillOpacity
        return isHovered ? opacity.hovered : opacity.resting
    }

    private var rimHighlightOpacity: Double {
        let opacity = colorScheme == .dark ? Self.darkRimHighlightOpacity : Self.lightRimHighlightOpacity
        return isHovered ? opacity.hovered : opacity.resting
    }

    private var rimShadeOpacity: Double {
        isHovered ? Self.rimShadeOpacity.hovered : Self.rimShadeOpacity.resting
    }

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: Self.symbolSizePoints, weight: .medium))
                .symbolEffect(.rotate, value: turns)
                .foregroundStyle(isHovered ? Color.primary : Color.primary.opacity(Self.restingSymbolOpacity))
                .frame(width: Self.buttonSide, height: Self.buttonSide)
                .background {
                    Circle().fill(Color.white.opacity(fillOpacity))
                }
                .overlay {
                    Circle()
                        .strokeBorder(
                            LinearGradient(
                                colors: [
                                    Color.white.opacity(rimHighlightOpacity),
                                    Color.primary.opacity(rimShadeOpacity),
                                ],
                                startPoint: .top,
                                endPoint: .bottom
                            ),
                            lineWidth: Self.rimLineWidthPoints
                        )
                }
                .contentShape(.circle)
        }
        .buttonStyle(.plain)
        .onHover { isInside in
            withAnimation(.easeOut(duration: Self.hoverDurationSeconds)) { isHovered = isInside }
        }
        .help(tip)
    }
}
