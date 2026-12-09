import AppKit
import SwiftUI

struct VerticalSlotLayout: Layout {
    var progress: CGFloat
    var verticalSlide: CGFloat = 0

    static func revealedSize(of fullSize: CGSize, progress: CGFloat) -> CGSize {
        let clamped = min(1, max(0, progress))
        return CGSize(width: fullSize.width, height: fullSize.height * clamped)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let subview = subviews.first else { return .zero }
        let fullSize = subview.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return Self.revealedSize(of: fullSize, progress: progress)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let subview = subviews.first else { return }
        let fullSize = subview.sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
        subview.place(
            at: CGPoint(x: bounds.minX, y: bounds.minY + verticalSlide),
            anchor: .topLeading,
            proposal: ProposedViewSize(width: bounds.width, height: fullSize.height)
        )
    }
}

private struct ConditionalClipShape: Shape {
    let isActive: Bool

    func path(in rect: CGRect) -> Path {
        Path(isActive ? rect : rect.insetBy(dx: -120, dy: -1200))
    }
}

struct CardSlotEffect: ViewModifier, @MainActor Animatable {
    var progress: CGFloat
    var lateralOffset: CGFloat = 0
    var verticalOffset: CGFloat = 0
    var scale: CGFloat = 1
    var clipsWhenOpen = false

    var animatableData: AnimatablePair<CGFloat, AnimatablePair<CGFloat, AnimatablePair<CGFloat, CGFloat>>> {
        get { AnimatablePair(progress, AnimatablePair(lateralOffset, AnimatablePair(verticalOffset, scale))) }
        set {
            progress = newValue.first
            lateralOffset = newValue.second.first
            verticalOffset = newValue.second.second.first
            scale = newValue.second.second.second
        }
    }

    func body(content: Content) -> some View {
        let clamped = min(1, max(0, progress))
        let opacity = max(0, min(1, (clamped - 0.06) / 0.94))
        VerticalSlotLayout(progress: clamped, verticalSlide: verticalOffset) {
            content
                .scaleEffect(scale, anchor: .center)
                .offset(x: lateralOffset)
                .opacity(Double(opacity))
        }
        .clipShape(ConditionalClipShape(isActive: clipsWhenOpen || clamped < 0.999))
        .allowsHitTesting(clamped > 0.5)
        .accessibilityHidden(clamped < 0.5)
    }
}

struct CardSlotTransition: Transition {
    func body(content: Content, phase: TransitionPhase) -> some View {
        let lateralOffset: CGFloat = switch phase {
        case .willAppear: -14
        case .identity: 0
        case .didDisappear: 18
        }
        let verticalOffset: CGFloat = switch phase {
        case .willAppear: -8
        case .identity: 0
        case .didDisappear: -6
        }
        return content.modifier(
            CardSlotEffect(
                progress: phase.isIdentity ? 1 : 0,
                lateralOffset: lateralOffset,
                verticalOffset: verticalOffset,
                scale: phase.isIdentity ? 1 : 0.93,
                clipsWhenOpen: false
            )
        )
    }
}

extension View {
    @MainActor func panelCardSlot(isExiting: Bool = false) -> some View {
        modifier(
            CardSlotEffect(
                progress: isExiting ? 0 : 1,
                lateralOffset: isExiting ? 18 : 0,
                verticalOffset: isExiting ? -6 : 0,
                scale: isExiting ? 0.93 : 1,
                clipsWhenOpen: false
            )
        )
        .transition(CardSlotTransition())
    }
}

struct Panel: View {
    var maxCardsHeight: CGFloat? = nil
    var refreshOnOpen = true

    @Environment(Store.self) private var store
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private var catalog: Catalog { Catalog.shared }
    @Environment(\.openWindow) private var openWindow
    @State private var cardsState: WidgetCardsState
    @State private var refreshIconTurns = 0
    @State private var currentTotals: DesktopWidgetTotals
    @State private var isDraggingAnyCard = false
    @State private var noticesHeight: CGFloat = 0
    @State private var dismissedFailureTimeByProviderID = UserDefaults.standard.dictionary(forKey: Panel.dismissedDefaultsKey) as? [String: Double] ?? [:]

    init(maxCardsHeight: CGFloat? = nil, refreshOnOpen: Bool = true) {
        self.maxCardsHeight = maxCardsHeight
        self.refreshOnOpen = refreshOnOpen
        let initial = WidgetCardsState.makeInitial()
        _cardsState = State(initialValue: initial.state)
        _currentTotals = State(initialValue: initial.totals)
    }

    static let disclosureSpring = Animation.spring(duration: 0.26, bounce: 0)
    static let cardSlotSpring = Animation.spring(duration: 0.32, bounce: 0)

    private static let dismissedDefaultsKey = "dismissed"
    private static let maxProviderItems = 8
    private static let panelWidthPoints: CGFloat = 368
    private static let wordmarkScale: CGFloat = 1.12
    private static let statusDotSidePoints: CGFloat = 7
    private static let groundOpacity = 0.56
    private static let refreshSpinInterval: Duration = .seconds(1)
    private static let minCardsHeightBesideNotices: CGFloat = 160
    private static let sectionSpacing: CGFloat = 12

    private var isMotionAllowed: Bool { store.motion && !reduceMotion }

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
        let applyDismiss = {
            dismissedFailureTimeByProviderID[provider.id] = lastFailureTime(provider)
            UserDefaults.standard.set(dismissedFailureTimeByProviderID, forKey: Self.dismissedDefaultsKey)
        }
        if isMotionAllowed {
            withAnimation(Self.disclosureSpring, applyDismiss)
        } else {
            applyDismiss()
        }
    }

    var body: some View {
        let _ = L10n.shared.language
        let maxHeight = maxCardsHeight ?? DesktopWidgetSize.detailed.panelMaxCardsHeight
        let showsCards = store.error == nil || !store.limits.isEmpty || store.usage != nil

        VStack(alignment: .leading, spacing: Self.sectionSpacing) {
            header
            if hasNotices {
                notices
                    .onGeometryChange(for: CGFloat.self, of: \.size.height) { noticesHeight = $0 }
            }
            if showsCards {
                totalsCard(store.usagePeriod, store.usage)
                FittingCardsViewport(
                    maxHeight: hasNotices ? max(Self.minCardsHeightBesideNotices, maxHeight - noticesHeight - Self.sectionSpacing) : maxHeight,
                    horizontalInset: 16,
                    topInset: 0,
                    isDragging: isDraggingAnyCard
                ) {
                    WidgetCardsSection(
                        state: cardsState,
                        size: .detailed,
                        tracksDesktopCardFrames: false,
                        maxVisibleVendors: 3,
                        totals: $currentTotals,
                        isDraggingAnyCard: $isDraggingAnyCard,
                        onOpenProviders: { open(.providers) },
                        onCustomize: {
                            open(.settings)
                            DesktopWidgetController.shared.requestCustomizationPopover()
                        }
                    )
                }
            }
        }
        .padding(16)
        .frame(width: Self.panelWidthPoints)
        .background {
            if colorScheme == .dark {
                Rectangle().fill(Ink.ground.opacity(Self.groundOpacity)).allowsHitTesting(false)
            }
        }
        .task {
            if refreshOnOpen { await store.refresh() }
        }
        .onChange(of: store.refreshing) { _, isRefreshing in if isRefreshing { turnRefreshIcon() } }
    }

    private var hasNotices: Bool { store.error != nil || !problems.isEmpty }

    private var notices: some View {
        VStack(alignment: .leading, spacing: Self.sectionSpacing) {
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
        }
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

    struct ProviderItem: Identifiable, Equatable {
        let id: String
        let providerId: String
        let name: String
        let logo: String?
        let spend: Spend?
        let balanceLimit: Limit?
        var defaultActive = true
    }

    static func providerItems(
        spends: [Spend],
        balances: [Limit],
        plans: [Limit],
        providers configured: [Provider],
        logo: (String) -> String?,
        includeIdleConfigured: Bool = false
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
                    balanceLimit: balanceByName[providerID],
                    defaultActive: true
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
                    balanceLimit: balance,
                    defaultActive: true
                )
            )
        }

        var activeItems = Array(items.prefix(maxProviderItems))
        guard includeIdleConfigured else { return activeItems }

        let activeIDs = Set(activeItems.map(\.providerId))
        for provider in configured where !activeIDs.contains(provider.id) && !planIDs.contains("plan:" + provider.id) {
            activeItems.append(
                ProviderItem(
                    id: "plan:" + provider.id,
                    providerId: provider.id,
                    name: provider.displayName,
                    logo: logo(provider.id) ?? Logos.provider(provider),
                    spend: nil,
                    balanceLimit: nil,
                    defaultActive: false
                )
            )
        }
        return activeItems
    }

    struct PeriodTotals {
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

        var costLine: String {
            guard calls > 0 || tokens.total > 0 else { return L("No calls yet") }
            return panelTotalUSD(cost, tokens: tokens, calls: calls)
        }
    }

    private func totalsCard(_ period: UsagePeriod, _ report: UsageReport?) -> some View {
        let loom = PeriodTotals(calls: report?.totals.calls ?? 0, tokens: report?.totals.tokens ?? Tokens(), cost: report?.totals.cost ?? [:])
        let own = (report?.direct ?? []).reduce(into: PeriodTotals()) { day, group in
            day.calls += group.calls
            day.tokens = day.tokens + group.tokens
            for (currency, amount) in group.cost ?? [:] { day.cost[currency, default: 0] += amount }
        }
        var all = PeriodTotals(calls: loom.calls + own.calls, tokens: loom.tokens + own.tokens, cost: loom.cost)
        for (currency, amount) in own.cost { all.cost[currency, default: 0] += amount }
        let breakdown = L("\(all.tokens.kinds)\n\nThrough Loom: \(loom.line)\nDirect, the agents to their own services: \(own.line)")
        let costLine = all.costLine
        return VStack(spacing: 8) {
            HStack(spacing: 8) {
                PanelPeriodCycleButton(period: period, font: .callout.weight(.medium)) {
                    store.cycleUsagePeriod()
                }
                Spacer(minLength: 8)
                Text(costLine)
                    .font(.callout.weight(.semibold))
                    .monospacedDigit()
                    .lineLimit(1)
                    .rolls(costLine)
            }
            .padding(.horizontal, 4)
            .help(breakdown)
            PanelHairline()
        }
        .contentShape(.rect)
    }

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

private struct PanelCard<Content: View>: View {
    var verticalPadding: CGFloat = 10
    @ViewBuilder let content: Content

    var body: some View {
        content
            .padding(.horizontal, 12)
            .padding(.vertical, verticalPadding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .widgetGlassCard(cornerRadius: 11)
    }
}

struct PanelHairline: View {
    var body: some View {
        Rectangle()
            .fill(Ink.line)
            .frame(height: 0.5)
    }
}

struct PanelPeriodCycleButton: View {
    let period: UsagePeriod
    let font: Font
    var compact = false
    var trackHeaderControlID: String? = nil
    let action: () -> Void

    @State private var isHovering = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var motionAllowed: Bool { Store.shared.motion && !reduceMotion }

    var body: some View {
        let hPad: CGFloat = compact ? 5 : 6
        let vPad: CGFloat = compact ? 2 : 2.5
        let radius: CGFloat = compact ? 5 : 5.5
        let label = period.label

        Button {
            if motionAllowed {
                withAnimation(.spring(response: 0.24, dampingFraction: 0.88)) {
                    action()
                }
            } else {
                action()
            }
        } label: {
            Text(label)
                .font(font)
                .foregroundStyle(isHovering ? .primary : .secondary)
                .lineLimit(1)
                .fixedSize()
                .contentTransition(.numericText())
                .animation(motionAllowed ? .spring(response: 0.24, dampingFraction: 0.88) : nil, value: label)
                .padding(.horizontal, hPad)
                .padding(.vertical, vPad)
                .background {
                    RoundedRectangle(cornerRadius: radius, style: .continuous)
                        .fill(isHovering ? Ink.hover : .clear)
                }
                .contentShape(.rect)
                .padding(.horizontal, -hPad)
                .padding(.vertical, -vPad)
        }
        .buttonStyle(PeriodCyclePressStyle(motionAllowed: motionAllowed))
        .onHover { inside in
            if motionAllowed {
                withAnimation(.easeOut(duration: 0.12)) { isHovering = inside }
            } else {
                isHovering = inside
            }
        }
        .help(L("Click to switch period"))
        .modifier(TrackedHeaderControlModifier(id: trackHeaderControlID, hitPadding: CGSize(width: hPad, height: vPad)))
    }
}

private struct PeriodCyclePressStyle: ButtonStyle {
    let motionAllowed: Bool

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(motionAllowed && configuration.isPressed ? 0.96 : 1)
            .animation(motionAllowed ? .easeOut(duration: 0.1) : nil, value: configuration.isPressed)
    }
}

struct TrackedHeaderControlModifier: ViewModifier {
    let id: String?
    let hitPadding: CGSize

    func body(content: Content) -> some View {
        if let id {
            content
                .onGeometryChange(for: CGRect.self, of: { $0.frame(in: .global) }) { frame in
                    let expanded = frame.insetBy(dx: -hitPadding.width, dy: -hitPadding.height)
                    DesktopWidgetController.shared.setHeaderControlFrame(expanded, for: id)
                }
                .onDisappear {
                    DesktopWidgetController.shared.clearHeaderControlFrame(for: id)
                }
        } else {
            content
        }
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

struct PeriodSpend: View {
    let spend: Spend?
    var isExpanded: Bool = false
    var onToggle: (() -> Void)? = nil

    private static let maxExpandedModels = 10
    private static let hoverDurationSeconds = 0.12

    @State private var isHoveringToggle = false

    var body: some View {
        if let spend {
            let models = spend.models
            let summaryLine = Panel.PeriodTotals(calls: spend.group.calls, tokens: spend.group.tokens, cost: spend.group.cost ?? [:]).line

            let periodLabel = Store.shared.usagePeriod.label
            if models.count <= 1 {
                // The only model's figures are the total's: one row says both, not the same numbers on two lines.
                HStack(spacing: 6) {
                    HStack(spacing: 4) {
                        Text(periodLabel).foregroundStyle(.secondary).fixedSize()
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
                VStack(alignment: .leading, spacing: 0) {
                    Button {
                        onToggle?()
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "chevron.right")
                                .font(.system(size: 9, weight: .semibold))
                                .foregroundStyle(isHoveringToggle ? .secondary : .tertiary)
                                .rotationEffect(.degrees(isExpanded ? 90 : 0))
                                .frame(width: 10)
                            Text(periodLabel).foregroundStyle(.secondary).fixedSize()
                            Text("·").foregroundStyle(.tertiary)
                            Text(L("\(models.count) models"))
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                            Spacer(minLength: 8)
                            Text(summaryLine)
                                .foregroundStyle(.primary.opacity(isHoveringToggle ? 1 : 0.9))
                                .lineLimit(1)
                                .layoutPriority(1)
                        }
                        .padding(.horizontal, 6)
                        .padding(.vertical, 3)
                        .background {
                            RoundedRectangle(cornerRadius: 5.5, style: .continuous)
                                .fill(isHoveringToggle ? Ink.hover : .clear)
                        }
                        .padding(.horizontal, -6)
                        .padding(.vertical, -3)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .onHover { isInside in
                        withAnimation(.easeOut(duration: Self.hoverDurationSeconds)) {
                            isHoveringToggle = isInside
                        }
                    }
                    .help(spend.help)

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
                    .padding(.top, 6)
                    .modifier(
                        CardSlotEffect(
                            progress: isExpanded ? 1 : 0,
                            lateralOffset: 0,
                            verticalOffset: isExpanded ? 0 : -4,
                            scale: 1,
                            clipsWhenOpen: true
                        )
                    )
                }
                .font(.caption)
                .monospacedDigit()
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
        let left = localizedTimeLeft(resetsAt, now: now)
        if window.paused == true {
            return (L("Resets with weekly · \(left)"), false)
        }
        return (L("Resets in \(left)"), false)
    }

    static func showsStatusText(isHovering: Bool, status: (text: String, urgent: Bool)) -> Bool {
        (isHovering || status.urgent) && !status.text.isEmpty
    }

    var body: some View {
        let resetsAt = parseTime(window.resets_at)
        let hasStartedOver = resetsAt.map { $0 <= .now } ?? false
        let used = hasStartedOver ? 0 : min(100, max(0, window.used))
        let pace = hasStartedOver ? nil : Pace(window)
        let status = Self.statusText(window: window)
        let showsResetCountdown = Self.showsStatusText(isHovering: isHoveringRow, status: status)

        HStack(spacing: 8) {
            Text(windowName(window))
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .frame(width: Self.nameColumnWidthPoints, alignment: .leading)
            UsageGauge(usedPercent: used, evenPacePercent: pace?.expected)
                .frame(minWidth: 56)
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
                    .minimumScaleFactor(0.85)
                    .layoutPriority(1)
                    .foregroundStyle(status.urgent ? Ink.warn : .secondary)
                    .transition(.move(edge: .trailing).combined(with: .opacity))
            }
        }
        .frame(minHeight: 16)
        .contentShape(.rect)
        .onContinuousHover { phase in
            let inside: Bool
            if case .active = phase { inside = true } else { inside = false }
            guard inside != isHoveringRow else { return }
            withAnimation(.spring(response: Self.resetRevealResponseSeconds, dampingFraction: Self.resetRevealDamping)) {
                isHoveringRow = inside
            }
        }
        .onDisappear {
            isHoveringRow = false
        }
        .clipped()
    }

    private func help(resetsAt: Date?, _ pace: Pace?) -> String {
        let formatDateTime = { (date: Date) in date.formatted(Date.FormatStyle(date: .abbreviated, time: .shortened).locale(L10n.locale)) }
        guard let resetsAt else { return "" }
        if window.paused == true {
            return L("Paused while weekly limit is full; starts over \(formatDateTime(resetsAt))")
        }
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
