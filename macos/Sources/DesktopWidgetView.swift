import AppKit
import SwiftUI

func desktopWidgetVendorFigures(_ vendor: DesktopWidgetVendorRow, size: DesktopWidgetSize) -> (spend: String?, balance: String?) {
    let hasActivity = vendor.calls > 0 || vendor.tokens.total > 0
    let balance = panelBalance(vendor.balance).map { L("Bal \($0)") }
    guard hasActivity else { return (nil, balance) }
    let hasCost = !Currency.sorted(vendor.cost).isEmpty
    let spend: String
    if size == .standard || balance != nil {
        spend = hasCost ? desktopWidgetCost(vendor.cost) : "\(compact(vendor.tokens.total)) tok"
    } else {
        spend = Panel.PeriodTotals(calls: vendor.calls, tokens: vendor.tokens, cost: vendor.cost).line
    }
    return (spend, balance)
}

private struct HiddenScroller: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView {
        let probe = ScrollerProbeView()
        return probe
    }

    func updateNSView(_ nsView: NSView, context: Context) {
        (nsView as? ScrollerProbeView)?.stripScrollers()
    }

    private final class ScrollerProbeView: NSView {
        override func viewDidMoveToSuperview() {
            super.viewDidMoveToSuperview()
            stripScrollers()
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            stripScrollers()
        }

        func stripScrollers() {
            var cursor: NSView? = self
            while let current = cursor {
                if let scrollView = current as? NSScrollView {
                    if scrollView.hasVerticalScroller { scrollView.hasVerticalScroller = false }
                    if scrollView.hasHorizontalScroller { scrollView.hasHorizontalScroller = false }
                    break
                }
                cursor = current.superview
            }
        }
    }
}

private struct WidgetGlassCardModifier: ViewModifier {
    let cornerRadius: CGFloat
    @Environment(\.colorScheme) private var colorScheme

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        let fillColor = Color.white.opacity(colorScheme == .dark ? 0.045 : 0.08)
        content
            .background {
                shape
                    .fill(fillColor)
                    .overlay {
                        shape.strokeBorder(Ink.line, lineWidth: 0.5)
                    }
            }
    }
}

extension View {
    func hideAppKitScrollers() -> some View {
        background(HiddenScroller().frame(width: 0, height: 0))
    }

    func widgetGlassCard(cornerRadius: CGFloat) -> some View {
        modifier(WidgetGlassCardModifier(cornerRadius: cornerRadius))
    }
}

private struct TrackedDesktopWidgetCard: ViewModifier {
    let id: String
    let controller: DesktopWidgetController

    func body(content: Content) -> some View {
        content
            .onGeometryChange(for: CGRect.self, of: { $0.frame(in: .global) }) { frame in
                controller.setCardFrame(frame, for: id)
            }
            .onDisappear {
                controller.clearCardFrame(for: id)
            }
    }
}

private extension View {
    @ViewBuilder
    func desktopWidgetCardFrame(id: String, tracked: Bool, in controller: DesktopWidgetController) -> some View {
        if tracked {
            modifier(TrackedDesktopWidgetCard(id: id, controller: controller))
        } else {
            self
        }
    }
}

@MainActor @Observable final class WidgetCardsState {
    var visibleAgents: [DesktopWidgetAgentRow] = []
    var visibleVendors: [DesktopWidgetVendorRow] = []
    var expandedAgentIDs: Set<String> = []
    var expandedVendorIDs: Set<String> = []
    var exitingIDs: Set<String> = []
    var exitGeneration = 0
    let agentReordering = Reordering<DesktopWidgetAgentRow>()
    let vendorReordering = Reordering<DesktopWidgetVendorRow>()

    var isDragging: Bool { agentReordering.isLifting || vendorReordering.isLifting }

    static func currentSnapshot() -> DesktopWidgetSnapshot {
        let config = DesktopWidgetConfig.shared
        let controller = DesktopWidgetController.shared
        let store = Store.shared
        let catalog = Catalog.shared
        return DesktopWidgetDataBuilder.buildSnapshot(
            limits: store.limits,
            balances: store.balances,
            usage: store.usage,
            providers: catalog.providers,
            info: controller.info ?? catalog.info,
            agentsShown: store.agentsShown,
            source: config.source,
            selectedAgents: config.selectedAgents,
            selectedVendors: config.selectedVendors,
            agentOrder: config.agentOrder,
            vendorOrder: config.vendorOrder,
            hasCustomAgents: config.hasCustomAgents,
            hasCustomVendors: config.hasCustomVendors,
            now: controller.updatedAt
        )
    }

    static func makeInitial() -> (state: WidgetCardsState, totals: DesktopWidgetTotals) {
        let snapshot = currentSnapshot()
        let state = WidgetCardsState()
        state.visibleAgents = snapshot.agents
        state.visibleVendors = snapshot.vendors
        return (state, snapshot.totals)
    }
}

private struct CappedScrollLayout: Layout {
    var maxHeight: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let subview = subviews.first else { return .zero }
        let ideal = subview.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return CGSize(width: ideal.width, height: min(ideal.height, maxHeight))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let subview = subviews.first else { return }
        subview.place(
            at: bounds.origin,
            anchor: .topLeading,
            proposal: ProposedViewSize(width: bounds.width, height: bounds.height)
        )
    }
}

struct FittingCardsViewport<Content: View>: View {
    let maxHeight: CGFloat
    let horizontalInset: CGFloat
    var topInset: CGFloat = 0
    let isDragging: Bool
    var onViewportFrame: ((CGRect) -> Void)? = nil
    @ViewBuilder let content: Content

    @State private var contentHeight: CGFloat = 0

    var body: some View {
        CappedScrollLayout(maxHeight: maxHeight) {
            ScrollView(.vertical, showsIndicators: false) {
                content
                    .padding(.horizontal, horizontalInset)
                    .padding(.top, topInset)
                    .hideAppKitScrollers()
                    .onGeometryChange(for: CGFloat.self, of: \.size.height) { height in
                        contentHeight = height
                    }
            }
            .onGeometryChange(for: CGRect.self, of: { $0.frame(in: .global) }) { rect in
                onViewportFrame?(rect)
            }
            .scrollIndicators(.never)
            .scrollDisabled(isDragging || contentHeight <= maxHeight + 0.5)
            .scrollBounceBehavior(.basedOnSize)
        }
        .padding(.horizontal, -horizontalInset)
    }
}

struct WidgetCardsSection: View {
    @Bindable var state: WidgetCardsState
    let size: DesktopWidgetSize
    let tracksDesktopCardFrames: Bool
    var maxVisibleVendors: Int? = nil
    @Binding var totals: DesktopWidgetTotals
    @Binding var isDraggingAnyCard: Bool
    let onOpenProviders: () -> Void
    let onCustomize: () -> Void

    private var config: DesktopWidgetConfig { DesktopWidgetConfig.shared }
    private var controller: DesktopWidgetController { DesktopWidgetController.shared }
    private var store: Store { Store.shared }
    private var catalog: Catalog { Catalog.shared }
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var isMotionAllowed: Bool { store.motion && !reduceMotion }
    private var dragging: Bool { state.isDragging }
    private var showsOnlyModelsAndNoneIsAdded: Bool {
        config.source == .models && catalog.providers.isEmpty && (controller.info ?? catalog.info)?.models.isEmpty != false
    }

    private struct DataSyncKey: Equatable {
        let updatedAt: Date
        let usagePeriod: UsagePeriod
        let limits: [Limit]
        let balances: [Limit]
        let usage: UsageReport?
        let agentsShown: [AgentShown]
        let providers: [Provider]
    }

    private struct ConfigSyncKey: Equatable {
        let source: DesktopWidgetSource
        let changeToken: Int
    }

    private var dataSyncKey: DataSyncKey {
        DataSyncKey(
            updatedAt: controller.updatedAt,
            usagePeriod: store.usagePeriod,
            limits: store.limits,
            balances: store.balances,
            usage: store.usage,
            agentsShown: store.agentsShown,
            providers: catalog.providers
        )
    }

    private var configSyncKey: ConfigSyncKey {
        ConfigSyncKey(source: config.source, changeToken: config.changeToken)
    }

    private func computeSnapshot() -> DesktopWidgetSnapshot {
        WidgetCardsState.currentSnapshot()
    }

    private func syncSnapshot(animated: Bool) {
        let snapshot = computeSnapshot()
        if totals != snapshot.totals { totals = snapshot.totals }
        let nextAgents = snapshot.agents
        let nextVendors = snapshot.vendors

        if animated {
            let nextAgentIDs = Set(nextAgents.map(\.id))
            let nextVendorIDs = Set(nextVendors.map(\.id))

            var mergedAgents = nextAgents
            for (oldIndex, existing) in state.visibleAgents.enumerated() where !nextAgentIDs.contains(existing.id) {
                mergedAgents.insert(existing, at: min(oldIndex, mergedAgents.count))
            }

            var mergedVendors = nextVendors
            for (oldIndex, existing) in state.visibleVendors.enumerated() where !nextVendorIDs.contains(existing.id) {
                mergedVendors.insert(existing, at: min(oldIndex, mergedVendors.count))
            }

            var nextExiting = Set<String>()
            for row in mergedAgents where !nextAgentIDs.contains(row.id) { nextExiting.insert(row.id) }
            for row in mergedVendors where !nextVendorIDs.contains(row.id) { nextExiting.insert(row.id) }

            state.exitGeneration &+= 1
            let generation = state.exitGeneration

            withAnimation(Panel.cardSlotSpring) {
                if state.visibleAgents != mergedAgents { state.visibleAgents = mergedAgents }
                if state.visibleVendors != mergedVendors { state.visibleVendors = mergedVendors }
                if state.exitingIDs != nextExiting { state.exitingIDs = nextExiting }
            } completion: {
                guard state.exitGeneration == generation, !state.exitingIDs.isEmpty else { return }
                pruneExitedCards()
            }
        } else {
            if !state.exitingIDs.isEmpty { state.exitingIDs.removeAll() }
            if state.visibleAgents != nextAgents { state.visibleAgents = nextAgents }
            if state.visibleVendors != nextVendors { state.visibleVendors = nextVendors }
        }
    }

    private func pruneExitedCards() {
        let snapshot = computeSnapshot()
        let activeAgentIDs = Set(snapshot.agents.map(\.id))
        let activeVendorIDs = Set(snapshot.vendors.map(\.id))
        var unanimated = Transaction()
        unanimated.disablesAnimations = true
        withTransaction(unanimated) {
            state.visibleAgents.removeAll { !activeAgentIDs.contains($0.id) }
            state.visibleVendors.removeAll { !activeVendorIDs.contains($0.id) }
            state.exitingIDs.removeAll()
        }
    }

    private func toggleAgentExpanded(_ agentID: String) {
        let toggle = {
            if state.expandedAgentIDs.contains(agentID) {
                state.expandedAgentIDs.remove(agentID)
            } else {
                state.expandedAgentIDs.insert(agentID)
            }
        }
        if isMotionAllowed {
            withAnimation(Panel.disclosureSpring, toggle)
        } else {
            toggle()
        }
    }

    private func toggleVendorExpanded(_ vendorID: String) {
        let toggle = {
            if state.expandedVendorIDs.contains(vendorID) {
                state.expandedVendorIDs.remove(vendorID)
            } else {
                state.expandedVendorIDs.insert(vendorID)
            }
        }
        if isMotionAllowed {
            withAnimation(Panel.disclosureSpring, toggle)
        } else {
            toggle()
        }
    }

    var body: some View {
        let _ = L10n.shared.language
        let isDetailed = size == .detailed
        let cardGap: CGFloat = isDetailed ? 8 : 6
        let hasActiveAgents = state.visibleAgents.contains { !state.exitingIDs.contains($0.id) }
        let hasActiveVendors = state.visibleVendors.contains { !state.exitingIDs.contains($0.id) }

        VStack(alignment: .leading, spacing: 0) {
            if !hasActiveAgents && !hasActiveVendors && state.visibleAgents.isEmpty && state.visibleVendors.isEmpty {
                Group {
                    if showsOnlyModelsAndNoneIsAdded {
                        DesktopWidgetEmptyAddedModelsBlock(onAddProvider: onOpenProviders)
                    } else {
                        DesktopWidgetEmptyActivityBlock(onCustomize: onCustomize)
                    }
                }
                .padding(.top, isDetailed ? 0 : cardGap)
            } else {
                if !state.visibleAgents.isEmpty {
                    let isAgentSectionExiting = state.visibleAgents.allSatisfy { state.exitingIDs.contains($0.id) }
                    VStack(alignment: .leading, spacing: 0) {
                        if isDetailed {
                            Text(L("Coding agents"))
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 4)
                                .padding(.bottom, -1)
                        }

                        let firstAgentID = state.visibleAgents.first?.id
                        ForEach(state.visibleAgents) { agent in
                            let isCardExiting = state.exitingIDs.contains(agent.id) && !(isDetailed && isAgentSectionExiting)
                            let topSpacing: CGFloat = (!isDetailed && agent.id == firstAgentID) ? 0 : cardGap
                            DesktopWidgetAgentCard(
                                agent: agent,
                                size: size,
                                now: controller.updatedAt,
                                isModelsExpanded: state.expandedAgentIDs.contains(agent.id),
                                onToggleModels: { toggleAgentExpanded(agent.id) }
                            )
                            .desktopWidgetCardFrame(id: agent.id, tracked: tracksDesktopCardFrames, in: controller)
                            .reorderable(agent, of: $state.visibleAgents, in: state.agentReordering) { order in
                                config.reorderAgents(order.map(\.id))
                            }
                            .padding(.top, topSpacing)
                            .panelCardSlot(isExiting: isCardExiting)
                            .zIndex(state.agentReordering.isLifted(agent) ? 1 : 0)
                        }
                    }
                    .panelCardSlot(isExiting: isDetailed && isAgentSectionExiting)
                }

                if !state.visibleVendors.isEmpty {
                    let isVendorSectionExiting = state.visibleVendors.allSatisfy { state.exitingIDs.contains($0.id) }
                    let showsVendorChevron = state.visibleVendors.contains { $0.hasUsage }
                    VStack(alignment: .leading, spacing: 0) {
                        if !state.visibleAgents.isEmpty || isDetailed {
                            HStack {
                                Text(L("Models"))
                                    .font(isDetailed ? .caption.weight(.semibold) : .system(size: 10.5, weight: .semibold))
                                    .foregroundStyle(.secondary)
                                Spacer()
                            }
                            .padding(.horizontal, 4)
                            .padding(.top, state.visibleAgents.isEmpty ? 0 : (isDetailed ? 12 : 9))
                            .padding(.bottom, -1)
                        }

                        let vendorVerticalPadding: CGFloat = isDetailed ? 5 : 4
                        let vendorHorizontalPadding: CGFloat = isDetailed ? 5 : 4
                        let vendorCornerRadius: CGFloat = isDetailed ? 11 : 10
                        let vendorRows = VStack(alignment: .leading, spacing: 0) {
                            ForEach(state.visibleVendors) { vendor in
                                let isCardExiting = state.exitingIDs.contains(vendor.id) && !isVendorSectionExiting
                                DesktopWidgetVendorCard(
                                    vendor: vendor,
                                    size: size,
                                    reservesChevronSlot: showsVendorChevron,
                                    isExpanded: vendor.hasUsage && state.expandedVendorIDs.contains(vendor.id),
                                    onToggle: { toggleVendorExpanded(vendor.id) }
                                )
                                .desktopWidgetCardFrame(id: vendor.id, tracked: tracksDesktopCardFrames, in: controller)
                                .reorderable(vendor, of: $state.visibleVendors, in: state.vendorReordering) { order in
                                    config.reorderVendors(order.map(\.id))
                                }
                                .panelCardSlot(isExiting: isCardExiting)
                                .zIndex(state.vendorReordering.isLifted(vendor) ? 1 : 0)
                            }
                        }

                        Group {
                            if let maxVisibleVendors {
                                let rowHeight = isDetailed
                                    ? DesktopWidgetVendorCard.detailedCollapsedRowHeight
                                    : DesktopWidgetVendorCard.standardCollapsedRowHeight
                                let cappedVendorsHeight = CGFloat(maxVisibleVendors) * rowHeight + vendorVerticalPadding * 2
                                let showsEveryVendor = state.vendorReordering.isLifting || !state.expandedVendorIDs.isEmpty
                                FittingCardsViewport(
                                    maxHeight: showsEveryVendor ? .infinity : cappedVendorsHeight,
                                    horizontalInset: 0,
                                    topInset: 0,
                                    isDragging: state.vendorReordering.isLifting
                                ) {
                                    vendorRows
                                        .padding(.horizontal, vendorHorizontalPadding)
                                        .padding(.vertical, vendorVerticalPadding)
                                }
                                .clipShape(.rect(cornerRadius: vendorCornerRadius))
                            } else {
                                vendorRows
                                    .padding(.horizontal, vendorHorizontalPadding)
                                    .padding(.vertical, vendorVerticalPadding)
                            }
                        }
                        .widgetGlassCard(cornerRadius: vendorCornerRadius)
                        .padding(.top, (!isDetailed && state.visibleAgents.isEmpty) ? 0 : cardGap)
                    }
                    .panelCardSlot(isExiting: isVendorSectionExiting)
                }
            }
        }
        .onAppear { syncSnapshot(animated: false) }
        .onDisappear {
            isDraggingAnyCard = false
            if tracksDesktopCardFrames { controller.clearAllCardFrames() }
        }
        .onChange(of: dragging) { _, isNowDragging in
            isDraggingAnyCard = isNowDragging
            if !isNowDragging { syncSnapshot(animated: false) }
        }
        .onChange(of: dataSyncKey) { oldKey, newKey in
            guard !dragging else { return }
            let periodChanged = oldKey.usagePeriod != newKey.usagePeriod
                || (oldKey.usage != nil && newKey.usage != nil && oldKey.usage?.period != newKey.usage?.period)
            syncSnapshot(animated: periodChanged && isMotionAllowed)
        }
        .onChange(of: configSyncKey) { oldKey, newKey in
            if oldKey.source != newKey.source || !dragging {
                syncSnapshot(animated: isMotionAllowed)
            }
        }
    }
}

struct DesktopWidgetRootView: View {
    private var config: DesktopWidgetConfig { DesktopWidgetConfig.shared }
    private var controller: DesktopWidgetController { DesktopWidgetController.shared }
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.openWindow) private var openWindow
    @State private var cardsState: WidgetCardsState
    @State private var currentTotals: DesktopWidgetTotals
    @State private var isDraggingAnyCard = false

    init() {
        let initial = WidgetCardsState.makeInitial()
        _cardsState = State(initialValue: initial.state)
        _currentTotals = State(initialValue: initial.totals)
    }

    var body: some View {
        let _ = L10n.shared.language
        let isDetailed = config.size == .detailed
        let outerPadding: CGFloat = isDetailed ? 16 : 10

        VStack(alignment: .leading, spacing: isDetailed ? 12 : 8) {
            DesktopWidgetHeader(
                totals: currentTotals,
                isDetailed: isDetailed,
                isOffline: controller.isOffline,
                onOpenLoom: openLoom
            )

            if controller.isOffline {
                DesktopWidgetOfflineBlock { openLoom(nil) }
            } else {
                FittingCardsViewport(
                    maxHeight: config.size.maxScrollHeight,
                    horizontalInset: outerPadding,
                    topInset: 0,
                    isDragging: isDraggingAnyCard,
                    onViewportFrame: { controller.scrollViewport = $0 }
                ) {
                    WidgetCardsSection(
                        state: cardsState,
                        size: config.size,
                        tracksDesktopCardFrames: true,
                        totals: $currentTotals,
                        isDraggingAnyCard: $isDraggingAnyCard,
                        onOpenProviders: { openLoom(.providers) },
                        onCustomize: {
                            openLoom(.settings)
                            controller.requestCustomizationPopover()
                        }
                    )
                }
            }
        }
        .padding(outerPadding)
        .frame(width: config.size.width)
        .background {
            if colorScheme == .dark {
                Rectangle().fill(Ink.ground.opacity(0.56 * min(1.0, max(0.35, config.opacity)))).allowsHitTesting(false)
            }
        }
        .contentShape(.rect)
        .onHover { isHovering in
            controller.setHovering(isHovering)
        }
        .contextMenu {
            Button(L("Customize in Settings…")) {
                openLoom(.settings)
                controller.requestCustomizationPopover()
            }
            Button(L("Reset position")) {
                controller.resetPosition()
            }
            Divider()
            Button(L("Hide Desktop Widget")) {
                config.enabled = false
            }
        }
    }

    private func openLoom(_ tab: Tab?) { openMain(tab, openWindow) }
}

private struct DesktopWidgetHeader: View {
    let totals: DesktopWidgetTotals
    let isDetailed: Bool
    let isOffline: Bool
    let onOpenLoom: (Tab?) -> Void

    private var controller: DesktopWidgetController { DesktopWidgetController.shared }
    private var store: Store { Store.shared }
    @State private var refreshIconTurns = 0

    var body: some View {
        let showsActions = controller.isHovering || controller.refreshing
        let showsTotals = !isOffline
        Group {
            if isDetailed {
                VStack(spacing: 12) {
                    HStack(spacing: 8) {
                        HStack(spacing: 6) {
                            BrandMark(live: true)
                            LoomWordmark(scale: 1.12)
                        }
                        Spacer(minLength: 4)
                        if showsActions {
                            HStack(spacing: 5) {
                                DesktopWidgetCircleIconButton(
                                    symbol: "arrow.clockwise",
                                    tip: L("Refresh"),
                                    turns: refreshIconTurns,
                                    prominent: true,
                                    action: triggerRefresh
                                )
                                DesktopWidgetCircleIconButton(
                                    symbol: "macwindow",
                                    tip: L("Open Loom"),
                                    turns: 0,
                                    prominent: true,
                                    action: { onOpenLoom(nil) }
                                )
                            }
                            .transition(.opacity)
                        }
                    }
                    .frame(height: 24)
                    .animation(.easeOut(duration: 0.14), value: showsActions)

                    if showsTotals {
                        let costLine = Panel.PeriodTotals(calls: totals.calls, tokens: totals.tokens, cost: totals.cost).costLine
                        VStack(spacing: 8) {
                            HStack(spacing: 8) {
                                PanelPeriodCycleButton(
                                    period: store.usagePeriod,
                                    font: .callout.weight(.medium),
                                    trackHeaderControlID: "period-detailed"
                                ) {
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
                            .help(desktopWidgetTotalsHelp(totals))
                            PanelHairline()
                        }
                    }
                }
            } else {
                let compactTotalsText = desktopWidgetHeaderTotalsText(totals)
                HStack(spacing: 7) {
                    HStack(spacing: 5) {
                        BrandMark(size: 21)
                        LoomWordmark(scale: 0.96)
                    }
                    PanelPeriodCycleButton(
                        period: store.usagePeriod,
                        font: .system(size: 11, weight: .medium),
                        compact: true,
                        trackHeaderControlID: "period-standard"
                    ) {
                        store.cycleUsagePeriod()
                    }

                    Spacer(minLength: 4)

                    if showsTotals {
                        Text(compactTotalsText)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(totals.calls > 0 ? .primary : .tertiary)
                            .monospacedDigit()
                            .lineLimit(1)
                            .rolls(compactTotalsText)
                            .help(desktopWidgetTotalsHelp(totals))
                    }

                    if showsActions {
                        HStack(spacing: 4) {
                            DesktopWidgetCircleIconButton(
                                symbol: "arrow.clockwise",
                                tip: L("Refresh"),
                                turns: refreshIconTurns,
                                prominent: true,
                                action: triggerRefresh
                            )
                            DesktopWidgetCircleIconButton(
                                symbol: "macwindow",
                                tip: L("Open Loom"),
                                turns: 0,
                                prominent: true,
                                action: { onOpenLoom(nil) }
                            )
                        }
                        .transition(.opacity)
                    }
                }
                .frame(height: 21)
                .padding(.horizontal, 2)
                .animation(.easeOut(duration: 0.14), value: showsActions)
            }
        }
        .onChange(of: controller.refreshing) { _, isRefreshing in
            if isRefreshing { turnRefreshIcon() }
        }
    }

    private func triggerRefresh() {
        Task { await controller.refresh(fresh: true) }
    }

    private func turnRefreshIcon() {
        refreshIconTurns += 1
        Task {
            try? await Task.sleep(for: .seconds(1))
            if controller.refreshing { turnRefreshIcon() }
        }
    }
}

private struct DesktopWidgetCircleIconButton: View {
    let symbol: String
    let tip: String
    let turns: Int
    let prominent: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 10.5, weight: .medium))
                .symbolEffect(.rotate, value: turns)
                .frame(width: 21, height: 21)
                .background(Color.primary.opacity(prominent ? 0.09 : 0.045), in: .circle)
                .overlay(Circle().strokeBorder(Color.primary.opacity(prominent ? 0.12 : 0.05), lineWidth: 0.5))
        }
        .buttonStyle(.plain)
        .opacity(prominent ? 1.0 : 0.65)
        .help(tip)
        .modifier(TrackedHeaderControlModifier(id: "icon-" + symbol, hitPadding: .zero))
    }
}

private func desktopWidgetHeaderTotalsText(_ totals: DesktopWidgetTotals) -> String {
    guard totals.calls > 0 || totals.tokens.total > 0 else {
        return L("No calls")
    }
    return panelTotalUSD(totals.cost, tokens: totals.tokens, calls: totals.calls)
}

private func desktopWidgetTotalsHelp(_ totals: DesktopWidgetTotals) -> String {
    let sorted = Currency.sorted(totals.cost)
    guard sorted.contains(where: { $0.key != "USD" }) else {
        return totals.tokens.kinds
    }
    return "\(panelCents(totals.cost))\n\(totals.tokens.kinds)"
}

private func desktopWidgetShortGroupName(_ groupName: String, isCompact: Bool) -> String {
    if groupName == "Claude and GPT" {
        return isCompact ? "Claude/GPT" : "Claude · GPT"
    }
    return groupName
}

private let minutesPerDay = 1440
private let minutesPerWeek = 7 * minutesPerDay

private func desktopWidgetShortWindowLabel(_ window: LimitWindow) -> String {
    if window.monthly == true { return L("Mo") }
    if window.minutes == minutesPerWeek { return L("Wk") }
    if window.minutes % minutesPerDay == 0 {
        let days = window.minutes / minutesPerDay
        return L("\(days)d")
    }
    let hours = max(1, Int((Double(window.minutes) / 60).rounded()))
    return "\(hours)h"
}

private struct DesktopWidgetWindowMetrics {
    let used: Double
    let percentText: String
    let pace: Pace?
    let tip: String

    init(_ window: LimitWindow, now: Date) {
        let resetsAt = parseTime(window.resets_at)
        let hasStartedOver = resetsAt.map { $0 <= now } ?? false
        let used = hasStartedOver ? 0 : min(100, max(0, window.used))
        let pace = hasStartedOver ? nil : Pace(window, now: now)
        self.used = used
        self.percentText = (used > 0 && used < 0.5) ? "<1%" : "\(Int(used.rounded()))%"
        self.pace = pace

        let at = { (date: Date) in
            date.formatted(Date.FormatStyle(date: .abbreviated, time: .shortened).locale(L10n.locale))
        }
        if let resetsAt {
            if window.paused == true {
                self.tip = L("Paused while weekly limit is full; starts over \(at(resetsAt))")
            } else if let runsOutAt = pace?.runsOut {
                self.tip = L("Runs out around \(at(runsOutAt)) at this pace; starts over \(at(resetsAt))")
            } else {
                self.tip = L("Starts over \(at(resetsAt))")
            }
        } else {
            self.tip = ""
        }
    }
}

private struct DesktopWidgetAgentCard: View {
    let agent: DesktopWidgetAgentRow
    let size: DesktopWidgetSize
    let now: Date
    var isModelsExpanded = false
    var onToggleModels: () -> Void = {}

    var body: some View {
        if size == .detailed {
            detailedBody
        } else {
            standardBody
        }
    }

    private var detailedBody: some View {
        VStack(alignment: .leading, spacing: 8) {
            PlanHead(title: agent.title, logo: agent.logo, note: agent.planNote)
            if agent.windows.isEmpty, let error = agent.error {
                Text(error).font(.caption).foregroundStyle(.red)
            } else if !agent.windows.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(windowGroups(agent.windows)) { group in
                        if let name = group.name {
                            Text(localizedWindowGroup(name))
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                                .padding(.top, group.id == agent.windows.first?.group ? 0 : 3)
                        }
                        ForEach(group.windows, id: \.self) { window in
                            WindowLine(window: window)
                        }
                    }
                }
            }
            if let spend = agent.spend {
                PanelHairline()
                PeriodSpend(spend: spend, isExpanded: isModelsExpanded, onToggle: onToggleModels)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .widgetGlassCard(cornerRadius: 11)
    }

    private var standardBody: some View {
        VStack(alignment: .leading, spacing: 5) {
            standardHeader
            standardQuotaWindows
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .widgetGlassCard(cornerRadius: 10)
    }

    private var standardHeader: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Logo(icon: agent.logo, title: agent.title, size: 15, bare: true)
                .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 3.5 }
            Text(agent.title)
                .font(.system(size: 12.5, weight: .semibold))
                .lineLimit(1)
            if let note = agent.planNote {
                Text(note)
                    .font(.system(size: 10.5))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 6)
        }
    }

    @ViewBuilder private var standardQuotaWindows: some View {
        if agent.windows.isEmpty, let error = agent.error {
            Text(error)
                .font(.system(size: 10.5))
                .foregroundStyle(Ink.bad)
                .lineLimit(2)
        } else if !agent.windows.isEmpty {
            VStack(alignment: .leading, spacing: 5.5) {
                ForEach(windowGroups(agent.windows)) { group in
                    DesktopWidgetBalancedGroupRow(group: group, now: now)
                }
            }
        }
    }
}

private struct DesktopWidgetBalancedGroupRow: View {
    let group: WindowGroup
    let now: Date

    private static let windowsSideBySide = 2

    var body: some View {
        if group.windows.count == 1, let onlyWindow = group.windows.first {
            let metrics = DesktopWidgetWindowMetrics(onlyWindow, now: now)
            HStack(spacing: 7) {
                if let groupName = group.name {
                    Text("\(desktopWidgetShortGroupName(groupName, isCompact: true)) · \(desktopWidgetShortWindowLabel(onlyWindow))")
                        .font(.system(size: 10.5))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                } else {
                    Text(desktopWidgetShortWindowLabel(onlyWindow))
                        .font(.system(size: 10.5))
                        .foregroundStyle(.secondary)
                        .frame(width: 30, alignment: .leading)
                }
                UsageGauge(usedPercent: metrics.used, height: 4.5, evenPacePercent: metrics.pace?.expected)
                Text(metrics.percentText)
                    .font(.system(size: 11, weight: metrics.used > 0 ? .semibold : .regular))
                    .foregroundStyle(UsageGauge.tint(metrics.used) ?? (metrics.used > 0 ? .primary : .secondary))
                    .monospacedDigit()
                    .frame(minWidth: 30, alignment: .trailing)
            }
            .help(metrics.tip)
        } else {
            HStack(alignment: .center, spacing: 8) {
                if let groupName = group.name {
                    Text(desktopWidgetShortGroupName(groupName, isCompact: true))
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .frame(width: 62, alignment: .leading)
                }
                HStack(spacing: 10) {
                    ForEach(Array(group.windows.prefix(Self.windowsSideBySide)), id: \.self) { window in
                        DesktopWidgetMiniGaugeCell(window: window, now: now)
                    }
                }
            }
        }
    }
}

private struct DesktopWidgetMiniGaugeCell: View {
    let window: LimitWindow
    let now: Date

    var body: some View {
        let metrics = DesktopWidgetWindowMetrics(window, now: now)
        VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline, spacing: 3) {
                Text(desktopWidgetShortWindowLabel(window))
                    .font(.system(size: 10))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 2)
                Text(metrics.percentText)
                    .font(.system(size: 10.5, weight: metrics.used > 0 ? .semibold : .regular))
                    .foregroundStyle(UsageGauge.tint(metrics.used) ?? (metrics.used > 0 ? .primary : .secondary))
                    .monospacedDigit()
            }
            UsageGauge(usedPercent: metrics.used, height: 4.5, evenPacePercent: metrics.pace?.expected)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .help(metrics.tip)
    }
}

private struct DesktopWidgetVendorCard: View {
    static let detailedCollapsedRowHeight: CGFloat = 34
    static let standardCollapsedRowHeight: CGFloat = 28

    let vendor: DesktopWidgetVendorRow
    let size: DesktopWidgetSize
    let reservesChevronSlot: Bool
    let isExpanded: Bool
    let onToggle: () -> Void

    @Environment(\.colorScheme) private var colorScheme
    @State private var isHoveringHeader = false

    var body: some View {
        if size == .detailed {
            detailedBody
        } else {
            standardBody
        }
    }

    private var detailedBody: some View {
        let balanceText = panelBalance(vendor.balance).map { L("Bal \($0)") }
        let vendorCost = desktopWidgetCost(vendor.cost)
        let topModels = Array(vendor.topModels.prefix(DesktopWidgetVendorRow.maxTopModels))
        let tipParts: [String] = [
            vendor.hasUsage ? "\(callsText(vendor.calls)) · \(vendor.tokens.kinds)" : nil,
            panelBalance(vendor.balance).map { L("Remaining balance: \($0)") },
            vendor.balanceError,
        ].compactMap { $0 }

        return VStack(alignment: .leading, spacing: 0) {
            if vendor.hasUsage {
                Button(action: onToggle) {
                    detailedHeaderContent(balanceText: balanceText, vendorCost: vendorCost, expandable: true)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 4)
                        .background {
                            RoundedRectangle(cornerRadius: 6.5, style: .continuous)
                                .fill(isHoveringHeader ? Ink.hover : .clear)
                        }
                        .padding(.horizontal, -6)
                        .padding(.vertical, -4)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .onHover { isInside in
                    withAnimation(.easeOut(duration: 0.12)) {
                        isHoveringHeader = isInside
                    }
                }

                VStack(alignment: .leading, spacing: 4) {
                    ForEach(topModels) { model in
                        let cost = desktopWidgetCost(model.cost)
                        HStack(spacing: 10) {
                            Text(model.name)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Spacer(minLength: 8)
                            Text(compact(model.tokens))
                                .foregroundStyle(.secondary)
                            Text(cost)
                                .foregroundStyle(cost == "—" ? .tertiary : .primary)
                                .frame(minWidth: 52, alignment: .trailing)
                        }
                        .padding(.leading, reservesChevronSlot ? 24 : 16)
                    }
                }
                .font(.caption)
                .monospacedDigit()
                .padding(.top, 5)
                .padding(.bottom, 2)
                .modifier(
                    CardSlotEffect(
                        progress: isExpanded ? 1 : 0,
                        lateralOffset: 0,
                        verticalOffset: isExpanded ? 0 : -4,
                        scale: 1,
                        clipsWhenOpen: true
                    )
                )
            } else {
                detailedHeaderContent(balanceText: balanceText, vendorCost: vendorCost, expandable: false)
            }
        }
        .padding(.horizontal, 7)
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .help(tipParts.joined(separator: "\n"))
    }

    private func detailedHeaderContent(balanceText: String?, vendorCost: String, expandable: Bool) -> some View {
        HStack(spacing: 7) {
            if reservesChevronSlot {
                if expandable {
                    Image(systemName: "chevron.right")
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(isHoveringHeader ? .secondary : .tertiary)
                        .rotationEffect(.degrees(isExpanded ? 90 : 0))
                        .frame(width: 10)
                } else {
                    Color.clear.frame(width: 10, height: 10)
                }
            }
            Logo(icon: vendor.logo, title: vendor.title, size: 16, bare: true)
            Text(vendor.title)
                .font(.callout.weight(.semibold))
                .lineLimit(1)
            Spacer(minLength: 8)
            if expandable {
                HStack(spacing: 10) {
                    if let balanceText {
                        balanceBadge(balanceText)
                    }
                    Text(compact(vendor.tokens.total))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Text(vendorCost)
                        .font(.caption.weight(.medium))
                        .foregroundStyle(vendorCost == "—" ? .tertiary : .primary)
                        .frame(minWidth: 52, alignment: .trailing)
                }
                .monospacedDigit()
                .lineLimit(1)
            } else if let balanceText {
                balanceBadge(balanceText)
            } else if let error = vendor.balanceError, !error.isEmpty {
                Image(systemName: "exclamationmark.circle")
                    .font(.caption)
                    .foregroundStyle(Ink.warn)
            } else {
                Text(L("No calls yet"))
                    .font(.caption)
                    .foregroundStyle(.tertiary)
            }
        }
        .frame(minHeight: 22)
    }

    private func balanceBadge(_ text: String) -> some View {
        Text(text)
            .font(.caption.weight(.medium))
            .monospacedDigit()
            .foregroundStyle(.primary.opacity(0.85))
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(
                Capsule().fill(colorScheme == .dark ? Ink.tile : Color.primary.opacity(0.06))
            )
    }

    private var standardBody: some View {
        let (spendText, balanceText) = desktopWidgetVendorFigures(vendor, size: size)
        let tipParts: [String] = [
            vendor.hasUsage ? "\(callsText(vendor.calls)) · \(vendor.tokens.kinds)" : nil,
            panelBalance(vendor.balance).map { L("Remaining balance: \($0)") },
            vendor.balanceError,
        ].compactMap { $0 }

        return VStack(alignment: .leading, spacing: 0) {
            if vendor.hasUsage {
                Button(action: onToggle) {
                    standardHeaderContent(spendText: spendText, balanceText: balanceText, expandable: true)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 3)
                        .background {
                            RoundedRectangle(cornerRadius: 5.5, style: .continuous)
                                .fill(isHoveringHeader ? Color.primary.opacity(0.06) : .clear)
                        }
                        .padding(.horizontal, -5)
                        .padding(.vertical, -3)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .onHover { isInside in
                    withAnimation(.easeOut(duration: 0.12)) {
                        isHoveringHeader = isInside
                    }
                }
            } else {
                standardHeaderContent(spendText: spendText, balanceText: balanceText, expandable: false)
            }

            if vendor.hasUsage {
                VStack(alignment: .leading, spacing: 3.5) {
                    ForEach(vendor.topModels.prefix(DesktopWidgetVendorRow.maxTopModels)) { model in
                        let cost = desktopWidgetCost(model.cost)
                        HStack(spacing: 8) {
                            Text(model.name)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Spacer(minLength: 6)
                            Text(compact(model.tokens))
                                .foregroundStyle(.tertiary)
                            Text(cost)
                                .foregroundStyle(cost == "—" ? .tertiary : .primary)
                                .frame(minWidth: 48, alignment: .trailing)
                        }
                        .font(.system(size: 10.5))
                        .monospacedDigit()
                        .padding(.leading, reservesChevronSlot ? 20 : 14)
                    }
                }
                .padding(.top, 5)
                .padding(.bottom, 2)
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
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 5)
        .frame(maxWidth: .infinity, alignment: .leading)
        .help(tipParts.joined(separator: "\n"))
    }

    private func standardHeaderContent(spendText: String?, balanceText: String?, expandable: Bool) -> some View {
        HStack(spacing: 6) {
            if reservesChevronSlot {
                if expandable {
                    Image(systemName: "chevron.right")
                        .font(.system(size: 8.5, weight: .semibold))
                        .foregroundStyle(isHoveringHeader ? .secondary : .tertiary)
                        .rotationEffect(.degrees(isExpanded ? 90 : 0))
                        .frame(width: 9)
                } else {
                    Color.clear.frame(width: 9, height: 9)
                }
            }
            Logo(icon: vendor.logo, title: vendor.title, size: 15, bare: true)
            Text(vendor.title)
                .font(.system(size: 12, weight: .semibold))
                .lineLimit(1)
            Spacer(minLength: 6)
            if let spendText, let balanceText {
                HStack(spacing: 4) {
                    Text(spendText)
                        .font(.system(size: 11, weight: .medium))
                        .foregroundStyle(.primary)
                    Text("·")
                        .font(.system(size: 10.5))
                        .foregroundStyle(.tertiary)
                    Text(balanceText)
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(.secondary)
                }
                .monospacedDigit()
                .lineLimit(1)
            } else if let spendText {
                Text(spendText)
                    .font(.system(size: 11, weight: .medium))
                    .foregroundStyle(.primary)
                    .monospacedDigit()
                    .lineLimit(1)
            } else if let balanceText {
                Text(balanceText)
                    .font(.system(size: 10.5, weight: .medium))
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .lineLimit(1)
            } else if let error = vendor.balanceError, !error.isEmpty {
                Image(systemName: "exclamationmark.circle")
                    .font(.system(size: 11))
                    .foregroundStyle(Ink.warn)
            } else {
                Text(L("No calls"))
                    .font(.system(size: 10.5))
                    .foregroundStyle(.tertiary)
            }
        }
    }
}

private struct DesktopWidgetOfflineBlock: View {
    let onOpen: () -> Void

    var body: some View {
        VStack(spacing: 6) {
            Text(L("Loom gateway isn't answering."))
                .font(.callout)
                .foregroundStyle(.secondary)
            Button(L("Open Loom")) { onOpen() }
                .buttonStyle(.plain)
                .font(.caption.weight(.medium))
                .foregroundStyle(Ink.data)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 12)
    }
}

private struct DesktopWidgetEmptyAddedModelsBlock: View {
    let onAddProvider: () -> Void

    var body: some View {
        VStack(spacing: 6) {
            Text(L("No custom models added yet"))
                .font(.callout.weight(.medium))
                .foregroundStyle(.secondary)
            Button(L("Add provider")) {
                onAddProvider()
            }
            .buttonStyle(.plain)
            .font(.caption.weight(.medium))
            .foregroundStyle(Ink.data)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 12)
    }
}

private struct DesktopWidgetEmptyActivityBlock: View {
    let onCustomize: () -> Void

    var body: some View {
        VStack(spacing: 5) {
            Text(L("No usage data yet"))
                .font(.callout)
                .foregroundStyle(.secondary)
            Button(L("Customize…")) {
                onCustomize()
            }
            .buttonStyle(.plain)
            .font(.caption.weight(.medium))
            .foregroundStyle(Ink.data)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 12)
    }
}

struct PanelWidgetSettingsDialog: View {
    let onClose: () -> Void

    @Environment(\.colorScheme) private var colorScheme
    @State private var contentHeight: CGFloat = 380
    @State private var isCloseHovered = false

    var body: some View {
        let _ = L10n.shared.language
        GeometryReader { viewport in
            let maxBodyHeight = min(max(240, viewport.size.height - 132), 560)
            ZStack {
                Color.black.opacity(colorScheme == .dark ? 0.58 : 0.42)
                    .ignoresSafeArea()
                    .contentShape(.rect)
                    .onTapGesture {
                        onClose()
                    }
                    .transition(.opacity)

                VStack(alignment: .leading, spacing: 0) {
                    HStack(alignment: .center, spacing: 12) {
                        Text(L("Panel & Widget"))
                            .font(.ui(1.154, .semibold))
                            .foregroundStyle(Ink.fg)
                        Spacer(minLength: 8)
                        Button(action: onClose) {
                            Image(systemName: "xmark")
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(isCloseHovered ? Ink.fg : Ink.muted)
                                .frame(width: 28, height: 28)
                                .background(
                                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                                        .fill(isCloseHovered ? Ink.well : .clear)
                                )
                                .contentShape(.rect(cornerRadius: 7))
                        }
                        .buttonStyle(.plain)
                        .keyboardShortcut(.cancelAction)
                        .onHover { inside in
                            withAnimation(.easeOut(duration: 0.12)) {
                                isCloseHovered = inside
                            }
                        }
                        .help(L("Close"))
                    }
                    .padding(.horizontal, 18)
                    .padding(.top, 16)
                    .padding(.bottom, 12)

                    ScrollView(.vertical, showsIndicators: false) {
                        DesktopWidgetSettingsSection()
                            .padding(.horizontal, 16)
                            .padding(.bottom, 16)
                            .hideAppKitScrollers()
                            .onGeometryChange(for: CGFloat.self, of: \.size.height) { height in
                                if height > 0 { contentHeight = height }
                            }
                    }
                    .scrollIndicators(.never)
                    .scrollDisabled(contentHeight <= maxBodyHeight)
                    .frame(height: min(max(contentHeight, 120), maxBodyHeight))
                }
                .frame(width: 448)
                .background {
                    Group {
                        if colorScheme == .dark {
                            Ink.ground.overlay(Ink.card.opacity(GlassSurface.panelOpacity))
                        } else {
                            Ink.card
                        }
                    }
                    .contentShape(.rect(cornerRadius: 16))
                    .onTapGesture {}
                }
                .clipShape(.rect(cornerRadius: 16))
                .overlay(
                    RoundedRectangle(cornerRadius: 16, style: .continuous)
                        .strokeBorder(colorScheme == .dark ? Ink.edge : Ink.line, lineWidth: 1)
                )
                .shadow(color: .black.opacity(colorScheme == .dark ? 0.5 : 0.18), radius: 28, y: 12)
                .shadow(color: .black.opacity(0.06), radius: 4, y: 2)
                .transition(.scale(scale: 0.96).combined(with: .opacity))
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

struct DesktopWidgetSettingsSection: View {
    private var config: DesktopWidgetConfig { DesktopWidgetConfig.shared }
    private var catalog: Catalog { Catalog.shared }

    @State private var limits: [Limit] = []
    @State private var balances: [Limit] = []

    var body: some View {
        let _ = L10n.shared.language
        VStack(alignment: .leading, spacing: 12) {
            VStack(spacing: 0) {
                enabledRow
                Group {
                    placementRow
                    sizeRow
                    opacityRow
                }
                .opacity(config.enabled ? 1 : 0.45)
                .disabled(!config.enabled)
            }

            RowDivider()
                .padding(.horizontal, 2)

            VStack(spacing: 0) {
                sourceRow
                if config.source.includesAgents {
                    managedAgentsBlock
                }
                if config.source.includesModels {
                    managedVendorsBlock
                }
            }
        }
        .task {
            await loadChoicesCatalog()
        }
    }

    private var enabledRow: some View {
        widgetSettingRow(title: L("Desktop widget")) {
            MonoSettingsSwitch(isOn: Binding(
                get: { config.enabled },
                set: { config.enabled = $0 }
            ))
        }
    }

    private var placementRow: some View {
        let options: [(DesktopWidgetLevel, String)] = DesktopWidgetLevel.allCases.map { ($0, $0.label) }
        return widgetSettingRow(title: L("Placement")) {
            InlineChoiceSelector(
                options: options,
                value: Binding(get: { config.placement }, set: { config.placement = $0 })
            )
        }
    }

    private var opacityRow: some View {
        let opacityPercent = Int((config.opacity * 100).rounded())
        return widgetSettingRow(title: L("Opacity")) {
            HStack(spacing: 10) {
                Slider(
                    value: Binding(get: { config.opacity }, set: { config.opacity = $0 }),
                    in: DesktopWidgetConfig.opacityRange
                )
                .frame(width: 148)
                Text("\(opacityPercent)%")
                    .font(.ui(0.885, .medium))
                    .foregroundStyle(Ink.fgSecondary)
                    .monospacedDigit()
                    .frame(width: 38, alignment: .trailing)
            }
        }
    }

    private var sizeRow: some View {
        let options: [(DesktopWidgetSize, String)] = DesktopWidgetSize.allCases.map { ($0, $0.label) }
        return widgetSettingRow(title: L("Style")) {
            InlineChoiceSelector(
                options: options,
                value: Binding(get: { config.size }, set: { config.size = $0 })
            )
        }
    }

    private var sourceRow: some View {
        let options: [(DesktopWidgetSource, String)] = DesktopWidgetSource.allCases.map { ($0, $0.label) }
        return widgetSettingRow(title: L("Content")) {
            InlineChoiceSelector(
                options: options,
                value: Binding(get: { config.source }, set: { config.source = $0 })
            )
        }
    }

    private var managedAgentsBlock: some View {
        let activeLimits = !DesktopWidgetController.shared.limits.isEmpty
            ? DesktopWidgetController.shared.limits
            : (!Store.shared.limits.isEmpty ? Store.shared.limits : limits)
        let choices = DesktopWidgetDataBuilder.availableAgentChoices(
            limits: activeLimits,
            agentsShown: Store.shared.agentsShown,
            usage: Store.shared.usage,
            providers: catalog.providers,
            selectedIDs: config.selectedAgents,
            order: config.agentOrder
        )
        let defaultActiveIDs = choices.filter(\.defaultActive).map(\.id)
        let shownIDs = config.shownAgentIDs(defaultActiveIDs: defaultActiveIDs)
        let choiceByID = Dictionary(choices.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let shownItems = shownIDs.compactMap { choiceByID[$0] }
        let shownSet = Set(shownIDs)
        let availableToAdd = choices.filter { !shownSet.contains($0.id) }
        let isCustomized = config.hasCustomAgents || !config.agentOrder.isEmpty

        return DesktopWidgetManagedListSection(
            title: L("Coding agents"),
            emptyText: L("No coding agents detected yet."),
            isCustomized: isCustomized,
            shownItems: shownItems,
            availableToAdd: availableToAdd,
            onRemove: { id in config.removeAgent(id, defaultActiveIDs: defaultActiveIDs) },
            onAdd: { id in config.addAgent(id, defaultActiveIDs: defaultActiveIDs) },
            onReset: { config.clearAgentSelection() }
        )
    }

    private var managedVendorsBlock: some View {
        let activeLimits = !DesktopWidgetController.shared.limits.isEmpty
            ? DesktopWidgetController.shared.limits
            : (!Store.shared.limits.isEmpty ? Store.shared.limits : limits)
        let activeBalances = !DesktopWidgetController.shared.balances.isEmpty
            ? DesktopWidgetController.shared.balances
            : (!Store.shared.balances.isEmpty ? Store.shared.balances : balances)
        let choices = DesktopWidgetDataBuilder.availableVendorChoices(
            limits: activeLimits,
            balances: activeBalances,
            usage: Store.shared.usage,
            providers: catalog.providers,
            info: catalog.info,
            selectedIDs: config.selectedVendors,
            order: config.vendorOrder
        )
        let defaultActiveIDs = choices.filter(\.defaultActive).map(\.id)
        let shownIDs = config.shownVendorIDs(defaultActiveIDs: defaultActiveIDs)
        let choiceByID = Dictionary(choices.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let shownItems = shownIDs.compactMap { choiceByID[$0] }
        let shownSet = Set(shownIDs)
        let availableToAdd = choices.filter { !shownSet.contains($0.id) }
        let isCustomized = config.hasCustomVendors || !config.vendorOrder.isEmpty

        return DesktopWidgetManagedListSection(
            title: L("Models"),
            emptyText: L("No custom models added yet"),
            isCustomized: isCustomized,
            shownItems: shownItems,
            availableToAdd: availableToAdd,
            onRemove: { id in config.removeVendor(id, defaultActiveIDs: defaultActiveIDs) },
            onAdd: { id in config.addVendor(id, defaultActiveIDs: defaultActiveIDs) },
            onReset: { config.clearVendorSelection() }
        )
    }

    private func widgetSettingRow<Control: View>(
        title: String,
        @ViewBuilder control: () -> Control
    ) -> some View {
        HStack(alignment: .center, spacing: 14) {
            Text(title)
                .font(.ui(0.962, .medium))
                .foregroundStyle(Ink.fg)
            Spacer(minLength: 10)
            control()
        }
        .padding(.horizontal, 2)
        .padding(.vertical, 7.5)
    }

    private func loadChoicesCatalog() async {
        await Store.shared.refresh()
        if Task.isCancelled { return }
        if catalog.info == nil {
            _ = try? await catalog.loadInfo()
        }
        limits = Store.shared.limits
        balances = Store.shared.balances
    }
}

private struct InlineChoiceSelector<V: Hashable>: View {
    let options: [(V, String)]
    @Binding var value: V

    @State private var hoveredValue: V?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.isEnabled) private var isEnabled

    private var motionAllowed: Bool { Store.shared.motion && !reduceMotion }

    var body: some View {
        let inactiveOpacity = colorScheme == .dark ? 0.36 : 0.34
        let hoverOpacity = colorScheme == .dark ? 0.68 : 0.62

        HStack(spacing: 14) {
            ForEach(options, id: \.0) { option, label in
                let isActive = option == value
                let isHovered = isEnabled && hoveredValue == option
                let targetOpacity = isActive ? 1.0 : (isHovered ? hoverOpacity : inactiveOpacity)

                Button {
                    guard option != value else { return }
                    value = option
                } label: {
                    Text(label)
                        .font(.ui(0.885, .medium))
                        .foregroundStyle(Ink.fg)
                        .opacity(targetOpacity)
                        .padding(.vertical, 3)
                        .contentShape(.rect)
                        .animation(motionAllowed ? .easeInOut(duration: 0.28) : nil, value: isActive)
                        .animation(motionAllowed ? .easeOut(duration: 0.14) : nil, value: isHovered)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(isActive ? .isSelected : [])
                .onHover { inside in
                    if inside {
                        hoveredValue = option
                    } else if hoveredValue == option {
                        hoveredValue = nil
                    }
                }
            }
        }
        .fixedSize()
        .onChange(of: isEnabled) { _, enabled in
            if !enabled { hoveredValue = nil }
        }
    }
}

private struct DesktopWidgetManagedListSection: View {
    let title: String
    let emptyText: String
    let isCustomized: Bool
    let shownItems: [DesktopWidgetChoice]
    let availableToAdd: [DesktopWidgetChoice]
    let onRemove: (String) -> Void
    let onAdd: (String) -> Void
    let onReset: () -> Void

    @State private var isAddExpanded = false
    @State private var isAddHovered = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var motionAllowed: Bool { Store.shared.motion && !reduceMotion }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 10) {
                Text(title)
                    .font(.ui(0.962, .medium))
                    .foregroundStyle(Ink.fg)
                Spacer(minLength: 8)
                if isCustomized {
                    Button(L("Reset default")) {
                        withAnimation(Panel.disclosureSpring) {
                            onReset()
                            if availableToAdd.isEmpty { isAddExpanded = false }
                        }
                    }
                    .buttonStyle(Secondary())
                    .controlSize(.small)
                }
            }

            if shownItems.isEmpty && availableToAdd.isEmpty {
                Text(emptyText)
                    .font(.ui(0.846))
                    .foregroundStyle(Ink.muted)
                    .padding(.vertical, 2)
            } else {
                VStack(spacing: 1) {
                    ForEach(shownItems) { item in
                        DesktopWidgetManagedRow(
                            item: item,
                            actionSymbol: "minus.circle.fill",
                            actionTip: L("Remove \(item.title)")
                        ) {
                            withAnimation(Panel.disclosureSpring) {
                                onRemove(item.id)
                            }
                        }
                    }

                    if !availableToAdd.isEmpty {
                        Button {
                            withAnimation(Panel.disclosureSpring) {
                                isAddExpanded.toggle()
                            }
                        } label: {
                            HStack(spacing: 10) {
                                Image(systemName: "plus.circle.fill")
                                    .symbolRenderingMode(.hierarchical)
                                    .font(.system(size: 14.5, weight: .medium))
                                    .foregroundStyle(isAddHovered ? Ink.fg : Ink.fgSecondary)
                                    .frame(width: 17)
                                Text(L("Add…"))
                                    .font(.ui(0.923, .medium))
                                    .foregroundStyle(isAddHovered ? Ink.fg : Ink.fgSecondary)
                                Spacer(minLength: 8)
                                Text("\(availableToAdd.count)")
                                    .font(.ui(0.808, .medium))
                                    .monospacedDigit()
                                    .foregroundStyle(Ink.muted)
                                Image(systemName: "chevron.right")
                                    .font(.system(size: 10, weight: .semibold))
                                    .foregroundStyle(isAddHovered ? Ink.fgSecondary : Ink.muted)
                                    .rotationEffect(.degrees(isAddExpanded ? 90 : 0))
                            }
                            .padding(.horizontal, 8)
                            .padding(.vertical, 6.5)
                            .contentShape(.rect)
                            .hoverFill(Ink.hover, radius: 6)
                            .animation(motionAllowed ? .easeOut(duration: 0.14) : nil, value: isAddHovered)
                        }
                        .buttonStyle(.plain)
                        .onHover { inside in
                            isAddHovered = inside
                        }

                        VStack(spacing: 1) {
                            ForEach(availableToAdd) { candidate in
                                DesktopWidgetManagedRow(
                                    item: candidate,
                                    actionSymbol: "plus.circle.fill",
                                    actionTip: L("Add \(candidate.title)")
                                ) {
                                    withAnimation(Panel.disclosureSpring) {
                                        onAdd(candidate.id)
                                    }
                                }
                            }
                        }
                        .modifier(
                            CardSlotEffect(
                                progress: isAddExpanded ? 1 : 0,
                                lateralOffset: 0,
                                verticalOffset: isAddExpanded ? 0 : -4,
                                scale: 1,
                                clipsWhenOpen: true
                            )
                        )
                    }
                }
                .padding(3)
                .bg(Ink.control, in: .rect(cornerRadius: 9))
                .clipShape(.rect(cornerRadius: 9))
                .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Ink.edge, lineWidth: 0.5))
                .onChange(of: availableToAdd.isEmpty) { _, isEmpty in
                    if isEmpty && isAddExpanded {
                        isAddExpanded = false
                    }
                }
            }
        }
        .padding(.horizontal, 2)
        .padding(.vertical, 7.5)
    }
}

private struct DesktopWidgetManagedRow: View {
    let item: DesktopWidgetChoice
    let actionSymbol: String
    let actionTip: String
    let onAction: () -> Void

    @State private var isActionHovered = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var motionAllowed: Bool { Store.shared.motion && !reduceMotion }

    var body: some View {
        HStack(spacing: 10) {
            Logo(icon: item.logo, title: item.title, size: 17, bare: true)

            Text(item.title)
                .font(.ui(0.923, .medium))
                .foregroundStyle(Ink.fg)
                .lineLimit(1)

            Spacer(minLength: 8)

            Button(action: onAction) {
                Image(systemName: actionSymbol)
                    .symbolRenderingMode(.hierarchical)
                    .font(.system(size: 15, weight: .medium))
                    .foregroundStyle(isActionHovered ? Ink.fg : Ink.muted)
                    .frame(width: 24, height: 24)
                    .contentShape(.rect)
                    .animation(motionAllowed ? .easeOut(duration: 0.14) : nil, value: isActionHovered)
            }
            .buttonStyle(.plain)
            .onHover { inside in
                isActionHovered = inside
            }
            .help(actionTip)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 5.5)
        .contentShape(.rect)
        .hoverFill(Ink.hover, radius: 6)
    }
}
