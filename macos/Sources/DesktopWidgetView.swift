import AppKit
import SwiftUI

struct DesktopWidgetRootView: View {
    private var config: DesktopWidgetConfig { DesktopWidgetConfig.shared }
    private var controller: DesktopWidgetController { DesktopWidgetController.shared }
    private var catalog: Catalog { Catalog.shared }
    @Environment(\.openWindow) private var openWindow
    @State private var contentHeight: CGFloat = 0
    @State private var refreshIconTurns = 0

    private static let opacityChoices = [1.0, 0.88, 0.75, 0.60, 0.45, 0.30]

    var body: some View {
        let _ = L10n.shared.language
        let showsHeaderActions = controller.isHovering || controller.refreshing
        let snapshot = DesktopWidgetDataBuilder.buildSnapshot(
            limits: controller.limits,
            balances: controller.balances,
            usage: controller.usage,
            providers: catalog.providers,
            info: controller.info ?? catalog.info,
            agentsShown: controller.agentsShown,
            source: config.source,
            selectedAgents: config.selectedAgents,
            selectedModels: config.selectedModels,
            agentOrder: config.agentOrder,
            modelOrder: config.modelOrder,
            hasCustomAgents: config.hasCustomAgents,
            hasCustomModels: config.hasCustomModels,
            now: controller.updatedAt
        )

        VStack(alignment: .leading, spacing: 8) {
            header(totals: snapshot.totals, showsActions: showsHeaderActions)

            if controller.isOffline {
                DesktopWidgetOfflineBlock { openLoom(nil) }
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 6) {
                        widgetBody(snapshot: snapshot)
                    }
                    .padding(.horizontal, 10)
                    .onGeometryChange(for: CGFloat.self, of: \.size.height) { contentHeight = $0 }
                }
                .scrollIndicators(.hidden)
                .scrollBounceBehavior(.basedOnSize)
                .frame(height: min(max(contentHeight, 36), config.size.maxScrollHeight))
                .padding(.horizontal, -10)
            }
        }
        .padding(10)
        .frame(width: config.size.width)
        .frame(maxHeight: .infinity, alignment: .top)
        .background { Rectangle().fill(Ink.ground.opacity(0.56 * min(1.0, max(0.35, config.opacity)))).allowsHitTesting(false) }
        .contentShape(.rect)
        .onHover { isHovering in
            controller.setHovering(isHovering)
        }
        .onChange(of: controller.refreshing) { _, isRefreshing in
            if isRefreshing { turnRefreshIcon() }
        }
        .onChange(of: catalog.callsSeen) { _, _ in
            Task { await controller.refreshPeriodUsageIfNeeded() }
        }
        .contextMenu {
            Button(L("Refresh")) {
                triggerRefresh()
            }
            Divider()
            Menu(L("Style")) {
                ForEach(DesktopWidgetSize.allCases, id: \.self) { size in
                    Button {
                        config.size = size
                    } label: {
                        if config.size == size {
                            Label(size.label, systemImage: "checkmark")
                        } else {
                            Text(size.label)
                        }
                    }
                }
            }
            Menu(L("Content")) {
                ForEach(DesktopWidgetSource.allCases, id: \.self) { source in
                    Button {
                        config.source = source
                    } label: {
                        if config.source == source {
                            Label(source.label, systemImage: "checkmark")
                        } else {
                            Text(source.label)
                        }
                    }
                }
            }
            Menu(L("Opacity")) {
                ForEach(Self.opacityChoices, id: \.self) { opacity in
                    let percentText = "\(Int((opacity * 100).rounded()))%"
                    Button {
                        config.opacity = opacity
                    } label: {
                        if abs(config.opacity - opacity) < 0.03 {
                            Label(percentText, systemImage: "checkmark")
                        } else {
                            Text(percentText)
                        }
                    }
                }
            }
            Menu(L("Placement")) {
                ForEach(DesktopWidgetLevel.allCases, id: \.self) { placement in
                    Button {
                        config.placement = placement
                    } label: {
                        if config.placement == placement {
                            Label(placement.label, systemImage: "checkmark")
                        } else {
                            Text(placement.label)
                        }
                    }
                }
            }
            Divider()
            Button(L("Customize in Settings…")) {
                openLoom(.settings)
            }
            Button(L("Open Loom")) {
                openLoom(nil)
            }
            Divider()
            Button(L("Hide Desktop Widget")) {
                config.enabled = false
            }
        }
    }

    private func header(totals: DesktopWidgetTotals, showsActions: Bool) -> some View {
        let showsTotals = !controller.isOffline && !(config.source == .agents && config.displayMode == .limits)
        return HStack(spacing: 7) {
            HStack(spacing: 5) {
                BrandMark(size: 21)
                LoomWordmark(scale: 0.96)
            }
            Text(config.period.badgeText)
                .font(.system(size: 10, weight: .medium))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(Color.primary.opacity(0.06), in: .capsule)

            Spacer(minLength: 4)

            if showsTotals {
                Text(desktopWidgetHeaderTotalsText(totals, isCompact: config.size == .small))
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundStyle(totals.calls > 0 ? .primary : .tertiary)
                    .monospacedDigit()
                    .lineLimit(1)
                    .help(totals.tokens.kinds)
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
                        action: { openLoom(nil) }
                    )
                }
                .transition(.opacity)
            }
        }
        .frame(height: 21)
        .padding(.horizontal, 2)
        .animation(.easeOut(duration: 0.14), value: showsActions)
    }

    @ViewBuilder
    private func widgetBody(snapshot: DesktopWidgetSnapshot) -> some View {
        let hasAgents = !snapshot.agents.isEmpty
        let hasModels = !snapshot.models.isEmpty

        if !hasAgents && !hasModels {
            if showsOnlyModelsAndNoneIsAdded {
                DesktopWidgetEmptyAddedModelsBlock { openLoom(.providers) }
            } else {
                DesktopWidgetEmptyActivityBlock { openLoom(.settings) }
            }
        } else {
            if hasAgents {
                ForEach(snapshot.agents) { agent in
                    DesktopWidgetAgentCard(
                        agent: agent,
                        size: config.size,
                        mode: config.displayMode,
                        now: controller.updatedAt
                    )
                }
            }

            if hasModels {
                if hasAgents {
                    HStack {
                        Text(L("Added Models"))
                            .font(.system(size: 10.5, weight: .semibold))
                            .foregroundStyle(.secondary)
                        Spacer()
                    }
                    .padding(.horizontal, 4)
                    .padding(.top, 3)
                }

                VStack(spacing: 0) {
                    ForEach(Array(snapshot.models.enumerated()), id: \.element.id) { index, model in
                        if index > 0 {
                            Rectangle()
                                .fill(Color.primary.opacity(0.06))
                                .frame(height: 0.5)
                                .padding(.leading, 26)
                        }
                        DesktopWidgetAddedModelRow(model: model, size: config.size, mode: config.displayMode)
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(Color.primary.opacity(0.045), in: .rect(cornerRadius: 10))
                .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.primary.opacity(0.06), lineWidth: 0.5))
            }
        }
    }

    private var showsOnlyModelsAndNoneIsAdded: Bool {
        config.source == .models && (controller.info ?? catalog.info)?.models.isEmpty != false
    }

    private func triggerRefresh() {
        Task { await controller.refresh(fresh: true) }
    }

    private func openLoom(_ tab: Tab?) { openMain(tab, openWindow) }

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
    }
}

private func desktopWidgetHeaderTotalsText(_ totals: DesktopWidgetTotals, isCompact: Bool) -> String {
    guard totals.calls > 0 || totals.tokens.total > 0 else {
        return L("No calls")
    }
    let hasCost = !Currency.sorted(totals.cost).isEmpty
    if isCompact {
        return hasCost ? desktopWidgetCost(totals.cost) : compact(totals.tokens.total)
    }
    var parts: [String] = []
    if hasCost { parts.append(desktopWidgetCost(totals.cost)) }
    parts.append(compact(totals.tokens.total))
    return parts.joined(separator: " · ")
}

private func desktopWidgetInlineAgentSpend(_ agent: DesktopWidgetAgentRow, size: DesktopWidgetSize) -> String? {
    guard agent.calls > 0 || agent.tokens.total > 0 else { return nil }
    let hasCost = !Currency.sorted(agent.cost).isEmpty
    switch size {
    case .small:
        return hasCost ? desktopWidgetCost(agent.cost) : compact(agent.tokens.total)
    case .medium:
        if hasCost {
            return "\(desktopWidgetCost(agent.cost)) · \(compact(agent.tokens.total))"
        }
        return "\(compact(agent.tokens.total)) · \(callsText(agent.calls))"
    case .large:
        var parts: [String] = []
        if hasCost { parts.append(desktopWidgetCost(agent.cost)) }
        parts.append(compact(agent.tokens.total))
        if agent.calls > 0 { parts.append(callsText(agent.calls)) }
        return parts.joined(separator: " · ")
    }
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
            if let runsOutAt = pace?.runsOut {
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
    let mode: DesktopWidgetDisplayMode
    let now: Date

    private static let maxSubModels = 3

    var body: some View {
        VStack(alignment: .leading, spacing: size == .small ? 5 : 6.5) {
            header
            if mode != .spend {
                quotaWindows
            }
            if size == .large, mode != .limits, !agent.subModels.isEmpty {
                subModelRows
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.primary.opacity(0.045), in: .rect(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.primary.opacity(0.06), lineWidth: 0.5))
    }

    private var header: some View {
        let periodSpend = mode != .limits ? desktopWidgetInlineAgentSpend(agent, size: size) : nil
        return HStack(alignment: .firstTextBaseline, spacing: 6) {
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
            if let periodSpend {
                Text(periodSpend)
                    .font(.system(size: 11, weight: .medium))
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .lineLimit(1)
                    .help(agent.tokens.kinds)
            } else if mode == .spend {
                Text(L("No calls"))
                    .font(.system(size: 10.5))
                    .foregroundStyle(.tertiary)
            }
        }
    }

    @ViewBuilder private var quotaWindows: some View {
        if agent.windows.isEmpty, let error = agent.error {
            Text(error)
                .font(.system(size: 10.5))
                .foregroundStyle(Ink.bad)
                .lineLimit(2)
        } else if !agent.windows.isEmpty {
            let groups = windowGroups(agent.windows)
            if size == .large {
                VStack(alignment: .leading, spacing: 5) {
                    ForEach(groups) { group in
                        if let name = group.name {
                            Text(name)
                                .font(.system(size: 10.5, weight: .medium))
                                .foregroundStyle(.secondary)
                                .padding(.top, group.id == agent.windows.first?.group ? 0 : 2)
                        }
                        ForEach(group.windows, id: \.self) { window in
                            DesktopWidgetDetailedWindowRow(window: window, now: now)
                        }
                    }
                }
            } else {
                VStack(alignment: .leading, spacing: 5.5) {
                    ForEach(groups) { group in
                        DesktopWidgetBalancedGroupRow(group: group, size: size, now: now)
                    }
                }
            }
        } else if mode == .limits {
            Text(L("No quota windows"))
                .font(.system(size: 10.5))
                .foregroundStyle(.tertiary)
        }
    }

    private var subModelRows: some View {
        VStack(alignment: .leading, spacing: 3) {
            ForEach(agent.subModels.prefix(Self.maxSubModels)) { subModel in
                let cost = desktopWidgetCost(subModel.cost)
                HStack(spacing: 8) {
                    Text(subModel.name)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 6)
                    Text(compact(subModel.tokens))
                        .foregroundStyle(.tertiary)
                    Text(cost)
                        .foregroundStyle(cost == "—" ? .tertiary : .secondary)
                        .frame(minWidth: 48, alignment: .trailing)
                }
                .font(.system(size: 10.5))
                .monospacedDigit()
                .padding(.leading, 21)
            }
        }
        .padding(.top, 1)
    }
}

/// A group's first two windows go side by side: an agent with four windows in two groups takes two rows.
private struct DesktopWidgetBalancedGroupRow: View {
    let group: WindowGroup
    let size: DesktopWidgetSize
    let now: Date

    private static let windowsSideBySide = 2

    var body: some View {
        if group.windows.count == 1, let onlyWindow = group.windows.first {
            let metrics = DesktopWidgetWindowMetrics(onlyWindow, now: now)
            HStack(spacing: 7) {
                if let groupName = group.name {
                    Text("\(desktopWidgetShortGroupName(groupName, isCompact: size == .small)) · \(desktopWidgetShortWindowLabel(onlyWindow))")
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
                    Text(desktopWidgetShortGroupName(groupName, isCompact: size == .small))
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .frame(width: size == .small ? 62 : 72, alignment: .leading)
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

private struct DesktopWidgetDetailedWindowRow: View {
    let window: LimitWindow
    let now: Date

    var body: some View {
        let metrics = DesktopWidgetWindowMetrics(window, now: now)
        HStack(spacing: 8) {
            Text(windowName(window))
                .font(.system(size: 11))
                .foregroundStyle(.secondary)
                .frame(width: 44, alignment: .leading)
            UsageGauge(usedPercent: metrics.used, height: 4.5, evenPacePercent: metrics.pace?.expected)
            Text(metrics.percentText)
                .font(.system(size: 11, weight: metrics.used > 0 ? .semibold : .regular))
                .foregroundStyle(UsageGauge.tint(metrics.used) ?? (metrics.used > 0 ? .primary : .secondary))
                .monospacedDigit()
                .frame(width: 34, alignment: .trailing)
        }
        .help(metrics.tip)
    }
}

/// The balance is the provider's account's, the same on each of its models, and is no spend: Spend only leaves it
/// out. A model that was called but has no price says its tokens for its spend.
func desktopWidgetModelFigures(_ model: DesktopWidgetModelRow, mode: DesktopWidgetDisplayMode) -> (spend: String?, balance: String?) {
    let hasActivity = model.calls > 0 || model.tokens.total > 0
    let spend: String? = !Currency.sorted(model.cost).isEmpty
        ? desktopWidgetCost(model.cost)
        : (hasActivity ? "\(compact(model.tokens.total)) tok" : nil)
    let balance = mode == .spend ? nil : panelBalance(model.balance).map { L("Bal \($0)") }
    return (spend, balance)
}

private struct DesktopWidgetAddedModelRow: View {
    let model: DesktopWidgetModelRow
    let size: DesktopWidgetSize
    let mode: DesktopWidgetDisplayMode

    var body: some View {
        let wasCalled = model.calls > 0 || model.tokens.total > 0
        let (spendText, balanceText) = desktopWidgetModelFigures(model, mode: mode)
        let tipParts: [String] = [
            wasCalled ? model.tokens.kinds : nil,
            panelBalance(model.balance).map { L("Remaining balance: \($0)") },
        ].compactMap { $0 }

        HStack(spacing: 6) {
            Logo(icon: model.logo, title: model.displayName, size: 15, bare: true)
            Text(model.displayName)
                .font(.system(size: 11.5, weight: .medium))
                .lineLimit(1)
                .truncationMode(.middle)
            if size != .small {
                Text(model.providerName)
                    .font(.system(size: 10))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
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
            } else {
                Text(L("Idle"))
                    .font(.system(size: 10))
                    .foregroundStyle(.tertiary)
            }
        }
        .padding(.vertical, 5)
        .help(tipParts.joined(separator: "\n"))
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
            Button(L("Add a provider & models in Loom →")) {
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
            Button(L("Customize in Settings →")) {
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

struct DesktopWidgetSettingsSection: View {
    let agentsShown: [AgentShown]

    private var config: DesktopWidgetConfig { DesktopWidgetConfig.shared }
    private var catalog: Catalog { Catalog.shared }

    @State private var limits: [Limit] = []
    @State private var balances: [Limit] = []
    @State private var usage30d: UsageReport?
    @State private var agentSearch = ""
    @State private var modelSearch = ""

    var body: some View {
        let _ = L10n.shared.language
        VStack(alignment: .leading, spacing: 14) {
            SectionTitle(text: L("Desktop widget"))

            VStack(spacing: 0) {
                masterToggleRow
                if config.enabled {
                    RowDivider()
                    placementRow
                    RowDivider()
                    opacityRow
                }
                RowDivider()
                sizeRow
                RowDivider()
                sourceRow
                if config.source.includesAgents {
                    RowDivider()
                    metricsRow
                }
                RowDivider()
                periodRow
                if config.source.includesAgents {
                    RowDivider()
                    customAgentsBlock
                }
                if config.source.includesModels {
                    RowDivider()
                    customModelsBlock
                }
            }
            .card()
        }
        .whenShown(.settings, id: "\(Store.shared.answering == true)") {
            await loadChoicesCatalog()
        }
    }

    private var masterToggleRow: some View {
        let subtitle = config.enabled
            ? L("Shown on desktop — drag anywhere to move, right-click for quick actions.")
            : L("Pin a live Liquid Glass usage widget directly onto your desktop.")
        return widgetSettingRow(
            title: L("Show on desktop"),
            subtitle: subtitle
        ) {
            HStack(spacing: 10) {
                if config.enabled {
                    Button(L("Reset position")) {
                        DesktopWidgetController.shared.resetPosition()
                    }
                    .buttonStyle(Secondary())
                    .controlSize(.small)
                }
                Toggle("", isOn: Binding(
                    get: { config.enabled },
                    set: { config.enabled = $0 }
                ))
                .labelsHidden()
                .toggleStyle(.switch)
            }
        }
    }

    private var placementRow: some View {
        let options: [(DesktopWidgetLevel, String)] = DesktopWidgetLevel.allCases.map { ($0, $0.label) }
        return widgetSettingRow(
            title: L("Placement"),
            subtitle: L("Sit on the wallpaper behind windows, or float above apps.")
        ) {
            Seg(
                options: options,
                value: Binding(get: { config.placement }, set: { config.placement = $0 })
            )
        }
    }

    private var opacityRow: some View {
        let opacityPercent = Int((config.opacity * 100).rounded())
        return widgetSettingRow(
            title: L("Opacity"),
            subtitle: L("Let your desktop wallpaper show through (brightens automatically on hover).")
        ) {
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
        return widgetSettingRow(
            title: L("Style"),
            subtitle: L("Standard pairs quota bars neatly side-by-side; Detailed uses full-width bars & sub-models.")
        ) {
            Seg(
                options: options,
                value: Binding(get: { config.size }, set: { config.size = $0 })
            )
        }
    }

    private var sourceRow: some View {
        let options: [(DesktopWidgetSource, String)] = DesktopWidgetSource.allCases.map { ($0, $0.label) }
        return widgetSettingRow(
            title: L("Content"),
            subtitle: L("Display coding agents and your added models together, or either alone.")
        ) {
            Seg(
                options: options,
                value: Binding(get: { config.source }, set: { config.source = $0 })
            )
        }
    }

    private var metricsRow: some View {
        let options: [(DesktopWidgetDisplayMode, String)] = DesktopWidgetDisplayMode.allCases.map { ($0, $0.label) }
        return widgetSettingRow(
            title: L("Agent metrics"),
            subtitle: L("Quota gauges (all model groups), API spend, or both together.")
        ) {
            Seg(
                options: options,
                value: Binding(get: { config.displayMode }, set: { config.displayMode = $0 })
            )
        }
    }

    private var periodRow: some View {
        let options: [(DesktopWidgetPeriod, String)] = DesktopWidgetPeriod.allCases.map { ($0, $0.label) }
        return widgetSettingRow(
            title: L("Period"),
            subtitle: L("Time window for token counts and API spend.")
        ) {
            Seg(
                options: options,
                value: Binding(get: { config.period }, set: { config.period = $0 })
            )
        }
    }

    private var customAgentsBlock: some View {
        let activeLimits = !DesktopWidgetController.shared.limits.isEmpty
            ? DesktopWidgetController.shared.limits
            : (!Store.shared.limits.isEmpty ? Store.shared.limits : limits)
        let choices = DesktopWidgetDataBuilder.availableAgentChoices(
            limits: activeLimits,
            agentsShown: agentsShown,
            usage30d: usage30d,
            providers: catalog.providers,
            selectedIDs: config.selectedAgents,
            order: config.agentOrder
        )
        let defaultActiveIDs = choices.filter(\.defaultActive).map(\.id)
        let checkedCount = choices.filter { config.isSelected($0.id, defaultActiveIDs: defaultActiveIDs) }.count
        let isCustomized = config.hasCustomAgents || !config.agentOrder.isEmpty
        let statusNote = L("\(checkedCount) shown · Drag ≡ up or down to change display order")

        return DesktopWidgetReorderableChecklistSection(
            title: L("Agents order"),
            statusNote: statusNote,
            isCustomized: isCustomized,
            searchPrompt: L("Filter coding agents…"),
            emptyText: L("No coding agents detected yet."),
            choices: choices,
            searchText: $agentSearch,
            isChecked: { id in config.isSelected(id, defaultActiveIDs: defaultActiveIDs) },
            onToggle: { id, rowOrder in
                config.toggle(id, defaultActiveIDs: defaultActiveIDs, currentRowOrder: rowOrder)
            },
            onReorder: { newOrder in
                config.reorderAgents(newOrder)
            },
            onReset: {
                config.clearAgentSelection()
            }
        )
    }

    private var customModelsBlock: some View {
        let activeBalances = !DesktopWidgetController.shared.balances.isEmpty
            ? DesktopWidgetController.shared.balances
            : balances
        let choices = DesktopWidgetDataBuilder.availableModelChoices(
            balances: activeBalances,
            usage30d: usage30d,
            providers: catalog.providers,
            info: catalog.info,
            selectedIDs: config.selectedModels,
            order: config.modelOrder
        )
        let defaultActiveIDs = choices.filter(\.defaultActive).map(\.id)
        let checkedCount = choices.filter { config.isSelected($0.id, defaultActiveIDs: defaultActiveIDs) }.count
        let isCustomized = config.hasCustomModels || !config.modelOrder.isEmpty
        let statusNote = choices.isEmpty
            ? L("Add models on the Providers page to display them here")
            : L("\(checkedCount) models shown · Drag ≡ up or down to change display order")

        return DesktopWidgetReorderableChecklistSection(
            title: L("Added models order"),
            statusNote: statusNote,
            isCustomized: isCustomized,
            searchPrompt: L("Filter added models…"),
            emptyText: L("No custom models added yet. Add a provider and its models on the Providers page first."),
            choices: choices,
            searchText: $modelSearch,
            isChecked: { id in config.isSelected(id, defaultActiveIDs: defaultActiveIDs) },
            onToggle: { id, rowOrder in
                config.toggle(id, defaultActiveIDs: defaultActiveIDs, currentRowOrder: rowOrder)
            },
            onReorder: { newOrder in
                config.reorderModels(newOrder)
            },
            onReset: {
                config.clearModelSelection()
            }
        )
    }

    private func widgetSettingRow<Control: View>(
        title: String,
        subtitle: String,
        @ViewBuilder control: () -> Control
    ) -> some View {
        HStack(alignment: .center, spacing: 16) {
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.ui(1, .medium)).foregroundStyle(Ink.fg)
                Text(subtitle).font(.ui(0.846)).foregroundStyle(Ink.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 12)
            control()
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    private func loadChoicesCatalog() async {
        async let storeRefresh: Void = Store.shared.refresh()
        async let usageFetch = try? API.get("/usage?period=30d", as: UsageReport.self)
        let (_, usageReport) = await (storeRefresh, usageFetch)
        if Task.isCancelled { return }
        if catalog.info == nil {
            _ = try? await catalog.loadInfo()
        }
        limits = Store.shared.limits
        balances = Store.shared.balances
        if let usageReport { usage30d = usageReport }
    }
}

private struct DesktopWidgetReorderableChecklistSection: View {
    let title: String
    let statusNote: String
    let isCustomized: Bool
    let searchPrompt: String
    let emptyText: String
    let choices: [DesktopWidgetChoice]
    @Binding var searchText: String
    let isChecked: (String) -> Bool
    let onToggle: (String, [String]) -> Void
    let onReorder: ([String]) -> Void
    let onReset: () -> Void

    @State private var items: [DesktopWidgetChoice] = []
    @State private var reordering = Reordering<DesktopWidgetChoice>()

    private static let maxListedItems = 24
    private static let itemCountNeedingSearch = 6

    private var query: String {
        searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private var displayRankByCheckedID: [String: Int] {
        var rankByID: [String: Int] = [:]
        for item in items where isChecked(item.id) {
            rankByID[item.id] = rankByID.count + 1
        }
        return rankByID
    }

    var body: some View {
        let isFiltering = !query.isEmpty
        let displayed: [DesktopWidgetChoice] = isFiltering
            ? items.filter { item in
                item.title.lowercased().contains(query)
                    || item.subtitle.lowercased().contains(query)
                    || item.id.lowercased().contains(query)
            }
            : Array(items.prefix(Self.maxListedItems))
        let rankByID = displayRankByCheckedID

        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 12) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(title).font(.ui(1, .medium)).foregroundStyle(Ink.fg)
                    Text(statusNote)
                        .font(.ui(0.846))
                        .foregroundStyle(isCustomized ? Ink.data : Ink.muted)
                }
                Spacer(minLength: 8)
                if isCustomized {
                    Button(L("Reset default")) {
                        onReset()
                    }
                    .buttonStyle(Secondary())
                    .controlSize(.small)
                }
            }

            if items.count > Self.itemCountNeedingSearch {
                TextField(searchPrompt, text: $searchText)
                    .textFieldStyle(Field())
            }

            if choices.isEmpty {
                Text(emptyText)
                    .font(.ui(0.846))
                    .foregroundStyle(Ink.muted)
                    .padding(.vertical, 4)
            } else if displayed.isEmpty {
                Text(L("No matching items."))
                    .font(.ui(0.846))
                    .foregroundStyle(Ink.muted)
                    .padding(.vertical, 4)
            } else if isFiltering {
                VStack(spacing: 0) {
                    ForEach(Array(displayed.prefix(Self.maxListedItems).enumerated()), id: \.element.id) { index, item in
                        if index > 0 { RowDivider(inset: 38) }
                        DesktopWidgetReorderRow(
                            item: item,
                            checked: isChecked(item.id),
                            rank: rankByID[item.id],
                            canDrag: false,
                            onToggle: { onToggle(item.id, items.map(\.id)) }
                        )
                    }
                }
                .bg(Ink.control, in: .rect(cornerRadius: 9))
                .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Ink.edge, lineWidth: 0.5))
            } else {
                VStack(spacing: 0) {
                    ForEach(Array(items.prefix(Self.maxListedItems).enumerated()), id: \.element.id) { index, item in
                        VStack(spacing: 0) {
                            if index > 0 { RowDivider(inset: 38) }
                            DesktopWidgetReorderRow(
                                item: item,
                                checked: isChecked(item.id),
                                rank: rankByID[item.id],
                                canDrag: items.count > 1,
                                onToggle: { onToggle(item.id, items.map(\.id)) }
                            )
                        }
                        .reorderable(item, of: $items, in: reordering) { newOrder in
                            onReorder(newOrder.map(\.id))
                        }
                    }
                }
                .bg(Ink.control, in: .rect(cornerRadius: 9))
                .clipShape(.rect(cornerRadius: 9))
                .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Ink.edge, lineWidth: 0.5))

                if items.count > Self.maxListedItems {
                    let more = items.count - Self.maxListedItems
                    Text(L("\(more) more items — use the filter above to narrow down"))
                        .font(.ui(0.808))
                        .foregroundStyle(Ink.muted)
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .onAppear {
            items = choices
        }
        .onChange(of: choices) { _, newChoices in
            if items != newChoices {
                items = newChoices
            }
        }
    }
}

private struct DesktopWidgetReorderRow: View {
    let item: DesktopWidgetChoice
    let checked: Bool
    let rank: Int?
    let canDrag: Bool
    let onToggle: () -> Void

    var body: some View {
        HStack(spacing: 9) {
            Button(action: onToggle) {
                HStack(spacing: 7) {
                    Image(systemName: checked ? "checkmark.circle.fill" : "circle")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(checked ? Ink.data : Ink.muted)
                        .frame(width: 18)

                    if let rank {
                        Text("\(rank)")
                            .font(.system(size: 10.5, weight: .bold))
                            .monospacedDigit()
                            .foregroundStyle(Ink.data)
                            .frame(width: 18, height: 18)
                            .bg(Ink.data.opacity(0.14), in: .rect(cornerRadius: 5))
                    } else {
                        Text("–")
                            .font(.system(size: 10.5, weight: .medium))
                            .foregroundStyle(Ink.faint)
                            .frame(width: 18, height: 18)
                    }
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)

            Logo(icon: item.logo, title: item.title, size: 18, bare: true)
                .opacity(checked ? 1.0 : 0.55)

            VStack(alignment: .leading, spacing: 1.5) {
                Text(item.title)
                    .font(.ui(0.923, .medium))
                    .foregroundStyle(checked ? Ink.fg : Ink.muted)
                    .lineLimit(1)
                Text(item.subtitle)
                    .font(.ui(0.808))
                    .foregroundStyle(Ink.muted)
                    .lineLimit(1)
            }
            .contentShape(.rect)
            .onTapGesture(perform: onToggle)

            Spacer(minLength: 8)

            if let badge = item.badge {
                Tag(text: badge, accent: checked, faint: !checked)
            }

            if canDrag {
                Image(systemName: "line.3.horizontal")
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(Ink.muted)
                    .frame(width: 24, height: 24)
                    .contentShape(.rect)
                    .help(L("Drag up or down to change order"))
            }
        }
        .padding(.horizontal, 11)
        .padding(.vertical, 8)
        .contentShape(.rect)
        .hoverFill(Ink.hover, radius: 7)
    }
}
