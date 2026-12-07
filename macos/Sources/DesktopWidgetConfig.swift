import AppKit
import Observation
import SwiftUI

enum DesktopWidgetSize: String, CaseIterable, Sendable {
    case small
    case medium
    case large

    var label: String {
        switch self {
        case .small: L("Compact")
        case .medium: L("Standard")
        case .large: L("Detailed")
        }
    }

    var width: CGFloat {
        switch self {
        case .small: 292
        case .medium: 336
        case .large: 392
        }
    }

    @MainActor var maxScrollHeight: CGFloat {
        let screenHeight = NSScreen.main?.visibleFrame.height ?? 860
        switch self {
        case .small: return min(320, screenHeight * 0.48)
        case .medium: return min(460, screenHeight * 0.62)
        case .large: return max(400, screenHeight * 0.70 - 90)
        }
    }
}

enum DesktopWidgetLevel: String, CaseIterable, Sendable {
    case desktop
    case floating

    var label: String {
        switch self {
        case .desktop: L("On desktop")
        case .floating: L("Float on top")
        }
    }

    var windowLevel: NSWindow.Level {
        switch self {
        case .desktop:
            NSWindow.Level(rawValue: Int(CGWindowLevelForKey(.desktopIconWindow)) + 1)
        case .floating:
            .floating
        }
    }
}

enum DesktopWidgetSource: String, CaseIterable, Sendable {
    case both
    case agents
    case models

    var label: String {
        switch self {
        case .both: L("Agents & Models")
        case .agents: L("Agents only")
        case .models: L("Models only")
        }
    }

    var includesAgents: Bool { self == .both || self == .agents }
    var includesModels: Bool { self == .both || self == .models }
}

enum DesktopWidgetDisplayMode: String, CaseIterable, Sendable {
    case both
    case limits
    case spend

    var label: String {
        switch self {
        case .both: L("Limits & Spend")
        case .limits: L("Limits only")
        case .spend: L("Spend only")
        }
    }
}

enum DesktopWidgetPeriod: String, CaseIterable, Sendable {
    case today = "today"
    case sevenDays = "7d"
    case thirtyDays = "30d"

    var label: String {
        switch self {
        case .today: L("Today")
        case .sevenDays: L("7 days")
        case .thirtyDays: L("30 days")
        }
    }

    var badgeText: String {
        switch self {
        case .today: L("Today")
        case .sevenDays: L("7 Days")
        case .thirtyDays: L("30 Days")
        }
    }
}

@MainActor @Observable final class DesktopWidgetConfig {
    static let shared = DesktopWidgetConfig()

    nonisolated static let opacityRange = 0.20...1.0
    nonisolated private static let defaultOpacity = 0.88

    nonisolated static func clampedOpacity(_ opacity: Double) -> Double {
        min(opacityRange.upperBound, max(opacityRange.lowerBound, opacity))
    }

    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let notifyLiveWidget: Bool
    @ObservationIgnored private var isReloading = false

    var enabled: Bool {
        didSet {
            guard enabled != oldValue else { return }
            save(enabled, "desktopWidget")
            if enabled { refetchPeriodUsage() }
            tellWidget { $0.syncVisibility() }
        }
    }

    var size: DesktopWidgetSize {
        didSet {
            guard size != oldValue else { return }
            save(size.rawValue, "widgetSize")
            tellWidget { $0.repositionForSizeChange() }
        }
    }

    var placement: DesktopWidgetLevel {
        didSet {
            guard placement != oldValue else { return }
            save(placement.rawValue, "widgetLevel")
            tellWidget { $0.applyWindowLevel() }
        }
    }

    var opacity: Double {
        didSet {
            let clamped = Self.clampedOpacity(opacity)
            if clamped != opacity {
                opacity = clamped
                return
            }
            guard abs(opacity - oldValue) > 0.001 else { return }
            save(opacity, "widgetOpacity")
            tellWidget { $0.applyOpacity() }
        }
    }

    var source: DesktopWidgetSource {
        didSet { if source != oldValue { save(source.rawValue, "widgetSource") } }
    }

    var displayMode: DesktopWidgetDisplayMode {
        didSet { if displayMode != oldValue { save(displayMode.rawValue, "widgetDisplayMode") } }
    }

    var period: DesktopWidgetPeriod {
        didSet {
            guard period != oldValue else { return }
            save(period.rawValue, "widgetPeriod")
            if enabled { refetchPeriodUsage() }
        }
    }

    var hasCustomAgents: Bool {
        didSet { if hasCustomAgents != oldValue { save(hasCustomAgents, "widgetCustomAgents") } }
    }

    var hasCustomModels: Bool {
        didSet { if hasCustomModels != oldValue { save(hasCustomModels, "widgetCustomModels") } }
    }

    var agentOrder: [String] {
        didSet { if agentOrder != oldValue { save(agentOrder, "widgetAgentOrder") } }
    }

    var modelOrder: [String] {
        didSet { if modelOrder != oldValue { save(modelOrder, "widgetModelOrder") } }
    }

    var selectedAgents: [String] {
        didSet { if selectedAgents != oldValue { save(selectedAgents, "widgetSelectedAgents") } }
    }

    var selectedModels: [String] {
        didSet { if selectedModels != oldValue { save(selectedModels, "widgetSelectedModels") } }
    }

    private struct SavedSettings {
        let enabled: Bool
        let size: DesktopWidgetSize
        let placement: DesktopWidgetLevel
        let opacity: Double
        let source: DesktopWidgetSource
        let displayMode: DesktopWidgetDisplayMode
        let period: DesktopWidgetPeriod

        init(_ defaults: UserDefaults) {
            enabled = defaults.object(forKey: "desktopWidget") as? Bool ?? true
            size = DesktopWidgetSize(rawValue: defaults.string(forKey: "widgetSize") ?? "") ?? .medium
            placement = DesktopWidgetLevel(rawValue: defaults.string(forKey: "widgetLevel") ?? "") ?? .desktop
            opacity = DesktopWidgetConfig.clampedOpacity(defaults.object(forKey: "widgetOpacity") as? Double ?? DesktopWidgetConfig.defaultOpacity)
            source = DesktopWidgetSource(rawValue: defaults.string(forKey: "widgetSource") ?? "") ?? .both
            displayMode = DesktopWidgetDisplayMode(rawValue: defaults.string(forKey: "widgetDisplayMode") ?? "") ?? .both
            period = DesktopWidgetPeriod(rawValue: defaults.string(forKey: "widgetPeriod") ?? "") ?? .today
        }
    }

    /// A config of its own defaults, as the tests make, leaves the widget on screen alone: notifyLiveWidget false.
    init(defaults: UserDefaults = .standard, notifyLiveWidget: Bool = true) {
        self.defaults = defaults
        self.notifyLiveWidget = notifyLiveWidget
        let saved = SavedSettings(defaults)
        self.enabled = saved.enabled
        self.size = saved.size
        self.placement = saved.placement
        self.opacity = saved.opacity
        self.source = saved.source
        self.displayMode = saved.displayMode
        self.period = saved.period
        let savedAgents = defaults.stringArray(forKey: "widgetSelectedAgents") ?? []
        let savedModels = defaults.stringArray(forKey: "widgetSelectedModels") ?? []
        self.selectedAgents = savedAgents
        self.selectedModels = savedModels
        self.hasCustomAgents = defaults.object(forKey: "widgetCustomAgents") as? Bool ?? !savedAgents.isEmpty
        self.hasCustomModels = defaults.object(forKey: "widgetCustomModels") as? Bool ?? !savedModels.isEmpty
        self.agentOrder = defaults.stringArray(forKey: "widgetAgentOrder") ?? savedAgents
        self.modelOrder = defaults.stringArray(forKey: "widgetModelOrder") ?? savedModels
    }

    /// What it reads may be Snapshot.pretend's, in the argument domain: nothing read back is written to the defaults.
    func reloadFromDefaults() {
        isReloading = true
        defer { isReloading = false }
        let saved = SavedSettings(defaults)
        enabled = saved.enabled
        size = saved.size
        placement = saved.placement
        opacity = saved.opacity
        source = saved.source
        displayMode = saved.displayMode
        period = saved.period
    }

    func isSelected(_ id: String, defaultActiveIDs: [String] = []) -> Bool {
        if id.hasPrefix("model:") {
            if hasCustomModels { return selectedModels.contains(id) }
            return defaultActiveIDs.contains(id)
        }
        if hasCustomAgents { return selectedAgents.contains(id) }
        return defaultActiveIDs.contains(id)
    }

    func toggle(_ id: String, defaultActiveIDs: [String] = [], currentRowOrder: [String] = []) {
        let isModel = id.hasPrefix("model:")
        let hasCustomSelection = isModel ? hasCustomModels : hasCustomAgents
        let customSelection = isModel ? selectedModels : selectedAgents
        var selectedIDs = hasCustomSelection ? customSelection : defaultActiveIDs
        if let index = selectedIDs.firstIndex(of: id) {
            selectedIDs.remove(at: index)
        } else {
            selectedIDs.append(id)
        }
        var order = currentRowOrder.isEmpty ? (isModel ? modelOrder : agentOrder) : currentRowOrder
        if !order.isEmpty {
            order = DesktopWidgetDataBuilder.mergedOrder(primary: order, allIDs: selectedIDs)
            selectedIDs = DesktopWidgetDataBuilder.sortedIDs(selectedIDs, by: order)
        }
        if isModel {
            modelOrder = order
            hasCustomModels = true
            selectedModels = selectedIDs
        } else {
            agentOrder = order
            hasCustomAgents = true
            selectedAgents = selectedIDs
        }
    }

    func reorderAgents(_ orderedIDs: [String]) {
        agentOrder = orderedIDs
        if hasCustomAgents {
            selectedAgents = DesktopWidgetDataBuilder.sortedIDs(selectedAgents, by: orderedIDs)
        }
    }

    func reorderModels(_ orderedIDs: [String]) {
        modelOrder = orderedIDs
        if hasCustomModels {
            selectedModels = DesktopWidgetDataBuilder.sortedIDs(selectedModels, by: orderedIDs)
        }
    }

    func clearAgentSelection() {
        hasCustomAgents = false
        selectedAgents = []
        agentOrder = []
    }

    func clearModelSelection() {
        hasCustomModels = false
        selectedModels = []
        modelOrder = []
    }

    /// widgetAnchor holds the widget's edge on the side of the screen it is nearer to, so that edge stays put when
    /// the widget's width changes.
    func savedTopRight(forWidth width: CGFloat? = nil) -> CGPoint? {
        if let anchor = defaults.array(forKey: "widgetAnchor") as? [Double], anchor.count == 3 {
            let anchorX = CGFloat(anchor[0])
            let anchorTop = CGFloat(anchor[1])
            let rightAligned = anchor[2] != 0
            let widgetWidth = width ?? size.width
            return CGPoint(x: rightAligned ? anchorX : anchorX + widgetWidth, y: anchorTop)
        }
        guard defaults.object(forKey: "widgetMaxX") != nil,
              defaults.object(forKey: "widgetMaxY") != nil else { return nil }
        return CGPoint(x: defaults.double(forKey: "widgetMaxX"), y: defaults.double(forKey: "widgetMaxY"))
    }

    func saveTopRight(_ point: CGPoint) {
        defaults.set([Double(point.x), Double(point.y), 1.0], forKey: "widgetAnchor")
        defaults.set(point.x, forKey: "widgetMaxX")
        defaults.set(point.y, forKey: "widgetMaxY")
    }

    func saveFrame(_ frame: NSRect, screen: NSScreen?) {
        let rightAligned = screen.map { frame.midX > $0.visibleFrame.midX } ?? true
        let anchorX = rightAligned ? frame.maxX : frame.minX
        defaults.set([Double(anchorX), Double(frame.maxY), rightAligned ? 1.0 : 0.0], forKey: "widgetAnchor")
        defaults.set(frame.maxX, forKey: "widgetMaxX")
        defaults.set(frame.maxY, forKey: "widgetMaxY")
    }

    func clearSavedPosition() {
        defaults.removeObject(forKey: "widgetAnchor")
        defaults.removeObject(forKey: "widgetMaxX")
        defaults.removeObject(forKey: "widgetMaxY")
        defaults.removeObject(forKey: "widgetX")
        defaults.removeObject(forKey: "widgetY")
    }

    private func save(_ value: Any, _ key: String) {
        guard !isReloading else { return }
        defaults.set(value, forKey: key)
    }

    private func tellWidget(_ change: (DesktopWidgetController) -> Void) {
        guard !isReloading, notifyLiveWidget else { return }
        change(DesktopWidgetController.shared)
    }

    private func refetchPeriodUsage() {
        tellWidget { widget in Task { await widget.refreshPeriodUsageIfNeeded() } }
    }
}
