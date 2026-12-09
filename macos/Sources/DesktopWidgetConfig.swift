import AppKit
import Observation
import SwiftUI

enum DesktopWidgetSize: String, CaseIterable, Sendable {
    case standard
    case detailed

    init(stored: String?) {
        switch stored {
        case "detailed", "large":
            self = .detailed
        default:
            self = .standard
        }
    }

    var label: String {
        switch self {
        case .standard: L("Standard")
        case .detailed: L("Detailed")
        }
    }

    var width: CGFloat {
        switch self {
        case .standard: 292
        case .detailed: 368
        }
    }

    @MainActor var maxScrollHeight: CGFloat {
        let screenHeight = (NSScreen.screens.first ?? NSScreen.main)?.visibleFrame.height ?? 860
        return max(480, min(screenHeight - 140, 720))
    }

    @MainActor var panelMaxCardsHeight: CGFloat {
        let screenHeight = (NSScreen.screens.first ?? NSScreen.main)?.visibleFrame.height ?? 860
        return min(max(360, (screenHeight * 0.78) - 120), 680)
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

    var hasCustomAgents: Bool {
        didSet { if hasCustomAgents != oldValue { save(hasCustomAgents, "widgetCustomAgents") } }
    }

    var hasCustomVendors: Bool {
        didSet { if hasCustomVendors != oldValue { save(hasCustomVendors, "widgetCustomVendors") } }
    }

    var agentOrder: [String] {
        didSet { if agentOrder != oldValue { save(agentOrder, "widgetAgentOrder") } }
    }

    var vendorOrder: [String] {
        didSet { if vendorOrder != oldValue { save(vendorOrder, "widgetVendorOrder") } }
    }

    var selectedAgents: [String] {
        didSet { if selectedAgents != oldValue { save(selectedAgents, "widgetSelectedAgents") } }
    }

    var selectedVendors: [String] {
        didSet { if selectedVendors != oldValue { save(selectedVendors, "widgetSelectedVendors") } }
    }

    private(set) var changeToken = 0

    private struct SavedSettings {
        let enabled: Bool
        let size: DesktopWidgetSize
        let placement: DesktopWidgetLevel
        let opacity: Double
        let source: DesktopWidgetSource

        init(_ defaults: UserDefaults) {
            enabled = defaults.object(forKey: "desktopWidget") as? Bool ?? true
            size = DesktopWidgetSize(stored: defaults.string(forKey: "widgetSize"))
            placement = DesktopWidgetLevel(rawValue: defaults.string(forKey: "widgetLevel") ?? "") ?? .desktop
            opacity = DesktopWidgetConfig.clampedOpacity(defaults.object(forKey: "widgetOpacity") as? Double ?? DesktopWidgetConfig.defaultOpacity)
            source = DesktopWidgetSource(rawValue: defaults.string(forKey: "widgetSource") ?? "") ?? .both
        }
    }

    init(defaults: UserDefaults = .standard, notifyLiveWidget: Bool = true) {
        self.defaults = defaults
        self.notifyLiveWidget = notifyLiveWidget
        let saved = SavedSettings(defaults)
        self.enabled = saved.enabled
        self.size = saved.size
        self.placement = saved.placement
        self.opacity = saved.opacity
        self.source = saved.source
        let savedAgents = defaults.stringArray(forKey: "widgetSelectedAgents") ?? []
        let savedVendors = defaults.stringArray(forKey: "widgetSelectedVendors") ?? []
        self.selectedAgents = savedAgents
        self.selectedVendors = savedVendors
        self.hasCustomAgents = defaults.object(forKey: "widgetCustomAgents") as? Bool ?? !savedAgents.isEmpty
        self.hasCustomVendors = defaults.object(forKey: "widgetCustomVendors") as? Bool ?? !savedVendors.isEmpty
        self.agentOrder = defaults.stringArray(forKey: "widgetAgentOrder") ?? savedAgents
        self.vendorOrder = defaults.stringArray(forKey: "widgetVendorOrder") ?? savedVendors
    }

    func reloadFromDefaults() {
        isReloading = true
        defer { isReloading = false }
        let saved = SavedSettings(defaults)
        enabled = saved.enabled
        size = saved.size
        placement = saved.placement
        opacity = saved.opacity
        source = saved.source
    }

    func shownAgentIDs(defaultActiveIDs: [String]) -> [String] {
        let base = hasCustomAgents ? selectedAgents : defaultActiveIDs
        return DesktopWidgetDataBuilder.sortedIDs(base, by: agentOrder)
    }

    func shownVendorIDs(defaultActiveIDs: [String]) -> [String] {
        let base = hasCustomVendors ? selectedVendors : defaultActiveIDs
        return DesktopWidgetDataBuilder.sortedIDs(base, by: vendorOrder)
    }

    func isAgentShown(_ id: String, defaultActiveIDs: [String]) -> Bool {
        hasCustomAgents ? selectedAgents.contains(id) : defaultActiveIDs.contains(id)
    }

    func isVendorShown(_ id: String, defaultActiveIDs: [String]) -> Bool {
        hasCustomVendors ? selectedVendors.contains(id) : defaultActiveIDs.contains(id)
    }

    func addAgent(_ id: String, defaultActiveIDs: [String]) {
        var current = shownAgentIDs(defaultActiveIDs: defaultActiveIDs)
        guard !current.contains(id) else { return }
        current.append(id)
        var updatedOrder = agentOrder.filter { $0 != id }
        updatedOrder = DesktopWidgetDataBuilder.mergedOrder(primary: updatedOrder, allIDs: current)
        agentOrder = updatedOrder
        hasCustomAgents = true
        selectedAgents = current
        changeToken &+= 1
    }

    func removeAgent(_ id: String, defaultActiveIDs: [String]) {
        var current = shownAgentIDs(defaultActiveIDs: defaultActiveIDs)
        guard let index = current.firstIndex(of: id) else { return }
        current.remove(at: index)
        hasCustomAgents = true
        selectedAgents = current
        changeToken &+= 1
    }

    func addVendor(_ id: String, defaultActiveIDs: [String]) {
        var current = shownVendorIDs(defaultActiveIDs: defaultActiveIDs)
        guard !current.contains(id) else { return }
        current.append(id)
        var updatedOrder = vendorOrder.filter { $0 != id }
        updatedOrder = DesktopWidgetDataBuilder.mergedOrder(primary: updatedOrder, allIDs: current)
        vendorOrder = updatedOrder
        hasCustomVendors = true
        selectedVendors = current
        changeToken &+= 1
    }

    func removeVendor(_ id: String, defaultActiveIDs: [String]) {
        var current = shownVendorIDs(defaultActiveIDs: defaultActiveIDs)
        guard let index = current.firstIndex(of: id) else { return }
        current.remove(at: index)
        hasCustomVendors = true
        selectedVendors = current
        changeToken &+= 1
    }

    func reorderAgents(_ orderedIDs: [String]) {
        let merged = AgentOrder.merged(orderedIDs, into: agentOrder)
        guard merged != agentOrder else { return }
        agentOrder = merged
        if hasCustomAgents {
            selectedAgents = DesktopWidgetDataBuilder.sortedIDs(selectedAgents, by: agentOrder)
        }
        changeToken &+= 1
    }

    func reorderVendors(_ orderedIDs: [String]) {
        let merged = AgentOrder.merged(orderedIDs, into: vendorOrder)
        guard merged != vendorOrder else { return }
        vendorOrder = merged
        if hasCustomVendors {
            selectedVendors = DesktopWidgetDataBuilder.sortedIDs(selectedVendors, by: vendorOrder)
        }
        changeToken &+= 1
    }

    func clearAgentSelection() {
        hasCustomAgents = false
        selectedAgents = []
        agentOrder = []
        changeToken &+= 1
    }

    func clearVendorSelection() {
        hasCustomVendors = false
        selectedVendors = []
        vendorOrder = []
        changeToken &+= 1
    }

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
}
