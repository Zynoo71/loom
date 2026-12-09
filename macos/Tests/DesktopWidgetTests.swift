import AppKit
import Foundation
import SwiftUI
import Testing
@testable import Loom

@Test @MainActor func desktopWidgetConfigPersistenceAndAddRemove() throws {
    let suiteName = "io.github.zynoo71.loom.tests.\(UUID().uuidString)"
    let defaults = try #require(UserDefaults(suiteName: suiteName))
    defer { defaults.removePersistentDomain(forName: suiteName) }

    let config = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(DesktopWidgetSize.allCases == [.standard, .detailed])
    #expect(DesktopWidgetSize.standard.width == 292 && DesktopWidgetSize.detailed.width == 368)
    #expect(config.enabled == true)
    #expect(config.size == .standard)
    #expect(config.source == .both)
    #expect(config.selectedAgents.isEmpty)
    #expect(config.selectedVendors.isEmpty)

    #expect(DesktopWidgetSize(stored: "small") == .standard)
    #expect(DesktopWidgetSize(stored: "medium") == .standard)
    #expect(DesktopWidgetSize(stored: "large") == .detailed)

    let legacySuite = "io.github.zynoo71.loom.tests.legacy.\(UUID().uuidString)"
    let legacyDefaults = try #require(UserDefaults(suiteName: legacySuite))
    defer { legacyDefaults.removePersistentDomain(forName: legacySuite) }
    legacyDefaults.set(false, forKey: "desktopWidget")
    legacyDefaults.set([40.0, 820.0, 0.0], forKey: "widgetAnchor")
    let migrated = DesktopWidgetConfig(defaults: legacyDefaults, notifyLiveWidget: false)
    #expect(migrated.enabled == false)
    #expect(migrated.savedTopRight(forWidth: 336) == CGPoint(x: 376, y: 820))
    #expect(migrated.savedTopRight(forWidth: 292) == CGPoint(x: 332, y: 820))

    let defaultAgents = ["agent:antigravity", "agent:codex", "agent:grok"]
    let defaultVendors = ["vendor:deepseek", "vendor:openai"]

    #expect(config.shownAgentIDs(defaultActiveIDs: defaultAgents) == ["agent:antigravity", "agent:codex", "agent:grok"])
    config.removeAgent("agent:grok", defaultActiveIDs: defaultAgents)
    #expect(config.shownAgentIDs(defaultActiveIDs: defaultAgents) == ["agent:antigravity", "agent:codex"])
    config.addAgent("agent:pi", defaultActiveIDs: defaultAgents)
    #expect(config.shownAgentIDs(defaultActiveIDs: defaultAgents) == ["agent:antigravity", "agent:codex", "agent:pi"])

    config.removeVendor("vendor:openai", defaultActiveIDs: defaultVendors)
    #expect(config.shownVendorIDs(defaultActiveIDs: defaultVendors) == ["vendor:deepseek"])
    config.addVendor("vendor:gemini", defaultActiveIDs: defaultVendors)
    #expect(config.shownVendorIDs(defaultActiveIDs: defaultVendors) == ["vendor:deepseek", "vendor:gemini"])

    config.size = .detailed
    config.saveTopRight(CGPoint(x: 1420, y: 880))

    let reloaded = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(reloaded.size == .detailed)
    #expect(reloaded.source == .both)
    #expect(reloaded.selectedAgents == ["agent:antigravity", "agent:codex", "agent:pi"])
    #expect(reloaded.selectedVendors == ["vendor:deepseek", "vendor:gemini"])
    #expect(reloaded.savedTopRight() == CGPoint(x: 1420, y: 880))

    reloaded.clearVendorSelection()
    #expect(!reloaded.hasCustomVendors && reloaded.selectedVendors.isEmpty)
    #expect(reloaded.selectedAgents.count == 3)
}

@Test @MainActor func desktopWidgetDefaultsToAgyCodexGrokAndGroupsVendorsWithTop3Models() throws {
    let limits = [
        Limit(
            name: "codex",
            kind: .agent,
            title: "Codex",
            logo: "codex",
            plan: "Pro",
            windows: [LimitWindow(minutes: 10080, monthly: false, used: 7, resets_at: nil)],
            balance: nil,
            error: nil,
            checked_at: nil
        ),
        Limit(
            name: "grok",
            kind: .agent,
            title: "Grok",
            logo: "grok",
            plan: "SuperGrok",
            windows: [LimitWindow(minutes: 10080, monthly: false, used: 1, resets_at: nil)],
            balance: nil,
            error: nil,
            checked_at: nil
        ),
        Limit(
            name: "antigravity",
            kind: .agent,
            title: "Antigravity",
            logo: "antigravity",
            plan: nil,
            windows: [
                LimitWindow(minutes: 300, monthly: false, used: 15, resets_at: nil, group: "Gemini"),
                LimitWindow(minutes: 10080, monthly: false, used: 38, resets_at: nil, group: "Gemini"),
                LimitWindow(minutes: 300, monthly: false, used: 0, resets_at: nil, group: "Claude and GPT"),
                LimitWindow(minutes: 10080, monthly: false, used: 50, resets_at: nil, group: "Claude and GPT"),
            ],
            balance: nil,
            error: nil,
            checked_at: nil
        ),
    ]
    let agentsShown = [
        AgentShown(name: "codex", title: "Codex", logo: "codex", hidden: false),
        AgentShown(name: "grok", title: "Grok", logo: "grok", hidden: false),
        AgentShown(name: "pi", title: "Pi", logo: "pi", hidden: false),
        AgentShown(name: "antigravity", title: "Antigravity", logo: "antigravity", hidden: false),
    ]

    let report = try JSONDecoder().decode(UsageReport.self, from: Data("""
    {
      "period": "today",
      "since": "2026-12-08T00:00:00Z",
      "bucket": "hour",
      "totals": {"calls": 18, "errors": 0, "in": 62000, "out": 28000, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 2.45}},
      "models": [
        {"name": "openai/gpt-5.4-mini", "provider": "openai", "calls": 3, "errors": 0, "in": 8000, "out": 4000, "cost": {"USD": 0.15}},
        {"name": "openai/gpt-5.4", "provider": "openai", "calls": 8, "errors": 0, "in": 30000, "out": 15000, "cost": {"USD": 1.60}},
        {"name": "openai/o4-pro", "provider": "openai", "calls": 5, "errors": 0, "in": 18000, "out": 7000, "cost": {"USD": 0.65}},
        {"name": "openai/gpt-4.1-nano", "provider": "openai", "calls": 2, "errors": 0, "in": 2000, "out": 1000, "cost": {"USD": 0.05}}
      ],
      "providers": [
        {"name": "openai", "calls": 18, "errors": 0, "in": 58000, "out": 27000, "cost": {"USD": 2.45}}
      ],
      "direct": [
        {
          "name": "Antigravity",
          "agent": "antigravity",
          "logo": "antigravity",
          "calls": 793,
          "errors": 0,
          "in": 5000000,
          "out": 4400000,
          "cost": {"USD": 37.88},
          "models": [
            {"name": "gemini-4-carbon", "calls": 793, "errors": 0, "in": 5000000, "out": 4400000, "cost": {"USD": 37.88}}
          ]
        }
      ],
      "series": []
    }
    """.utf8))

    let providers = try JSONDecoder().decode(
        [Provider].self,
        from: Data(#"[{"id": "deepseek", "name": "DeepSeek"}, {"id": "openai", "name": "OpenAI"}]"#.utf8)
    )
    let balances = [
        Limit(
            name: "deepseek",
            kind: .balance,
            title: "DeepSeek",
            logo: nil,
            plan: nil,
            windows: [],
            balance: Balance(currency: "CNY", amount: 71.94, parts: nil),
            error: nil,
            checked_at: nil
        ),
    ]

    let snapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        balances: balances,
        usage: report,
        providers: providers,
        agentsShown: agentsShown,
        source: .both,
        selectedAgents: [],
        selectedVendors: []
    )

    // Default agents show Antigravity, Codex, Grok in that exact order, leaving Pi in the bottom Add drawer.
    #expect(snapshot.agents.map(\.id) == ["agent:antigravity", "agent:codex", "agent:grok"])
    let agentChoices = DesktopWidgetDataBuilder.availableAgentChoices(
        limits: limits,
        agentsShown: agentsShown,
        usage: report,
        providers: providers
    )
    #expect(agentChoices.filter(\.defaultActive).map(\.id) == ["agent:antigravity", "agent:codex", "agent:grok"])
    #expect(agentChoices.first { $0.id == "agent:pi" }?.defaultActive == false)

    // Vendors group models by provider: DeepSeek has balance but 0 usage (not expandable), OpenAI has usage and Top 3 models.
    #expect(snapshot.vendors.map(\.id) == ["vendor:deepseek", "vendor:openai"])
    let deepseek = try #require(snapshot.vendors.first { $0.id == "vendor:deepseek" })
    #expect(!deepseek.hasUsage && deepseek.topModels.isEmpty)
    #expect(desktopWidgetVendorFigures(deepseek, size: .standard).spend == nil)
    #expect(desktopWidgetVendorFigures(deepseek, size: .standard).balance == "Bal ¥71.94")

    let openai = try #require(snapshot.vendors.first { $0.id == "vendor:openai" })
    #expect(openai.hasUsage)
    #expect(openai.topModels.count == 3)
    #expect(openai.topModels.map(\.name) == ["gpt-5.4", "o4-pro", "gpt-5.4-mini"])

    // Direct agent models never leak into vendor cards when no providers are configured.
    let emptyInfo = try JSONDecoder().decode(Info.self, from: Data("""
    {"version": "test", "base_url": "http://127.0.0.1:8489/v1", "apis": [], "models": []}
    """.utf8))
    let noneAddedSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        usage: report,
        providers: [],
        info: emptyInfo,
        source: .both,
        selectedAgents: [],
        selectedVendors: []
    )
    #expect(noneAddedSnapshot.vendors.isEmpty)

    #expect(DesktopWidgetCostCheck.verifyRounding())
    L10n.$testOverride.withValue(.zh) {
        #expect(DesktopWidgetSource.both.label == "代理与模型")
        #expect(DesktopWidgetSize.standard.label == "标准")
        #expect(DesktopWidgetSize.detailed.label == "详细")
    }
}

private enum DesktopWidgetCostCheck {
    static func verifyRounding() -> Bool {
        desktopWidgetCost(["USD": 0.00003]) == "<$0.01"
            && desktopWidgetCost(["USD": 0.126]) == "$0.13"
            && desktopWidgetCost(["CNY": 71.94]) == "¥71.94"
    }
}

@Test @MainActor func desktopWidgetDirectCardDragReordering() throws {
    let suiteName = "io.github.zynoo71.loom.tests.reorder.\(UUID().uuidString)"
    let defaults = try #require(UserDefaults(suiteName: suiteName))
    defer { defaults.removePersistentDomain(forName: suiteName) }

    let config = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(abs(config.opacity - 0.88) < 0.001)
    config.opacity = 0.05
    #expect(abs(config.opacity - 0.20) < 0.001)
    config.opacity = 0.65
    #expect(abs(config.opacity - 0.65) < 0.001)

    let limits = [
        Limit(name: "codex", kind: .agent, title: "Codex", logo: "codex", plan: "Pro",
              windows: [LimitWindow(minutes: 10080, monthly: false, used: 10, resets_at: nil)],
              balance: nil, error: nil, checked_at: nil),
        Limit(name: "grok", kind: .agent, title: "Grok", logo: "grok", plan: "SuperGrok",
              windows: [LimitWindow(minutes: 10080, monthly: false, used: 64, resets_at: nil)],
              balance: nil, error: nil, checked_at: nil),
        Limit(name: "antigravity", kind: .agent, title: "Antigravity", logo: "antigravity", plan: nil,
              windows: [LimitWindow(minutes: 300, monthly: false, used: 15, resets_at: nil, group: "Gemini")],
              balance: nil, error: nil, checked_at: nil),
    ]

    // Direct card drag on the widget swaps Codex ahead of Antigravity without touching checkboxes.
    config.reorderAgents(["agent:codex", "agent:antigravity", "agent:grok"])
    let reorderedSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        usage: nil,
        providers: [],
        source: .agents,
        selectedAgents: config.selectedAgents,
        agentOrder: config.agentOrder,
        hasCustomAgents: config.hasCustomAgents
    )
    #expect(reorderedSnapshot.agents.map(\.id) == ["agent:codex", "agent:antigravity", "agent:grok"])

    // Deleting Codex via the red minus button keeps the remaining agents in their dragged order.
    let defaultAgents = ["agent:antigravity", "agent:codex", "agent:grok"]
    config.removeAgent("agent:codex", defaultActiveIDs: defaultAgents)
    #expect(config.hasCustomAgents == true)
    #expect(config.selectedAgents == ["agent:antigravity", "agent:grok"])

    config.reorderAgents(["agent:grok", "agent:antigravity"])
    #expect(config.selectedAgents == ["agent:grok", "agent:antigravity"])

    let reloaded = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(abs(reloaded.opacity - 0.65) < 0.001)
    #expect(reloaded.selectedAgents == ["agent:grok", "agent:antigravity"])
}

@Suite(.serialized) @MainActor struct SharedAppStateTests {}

extension SharedAppStateTests {
    @Test @MainActor func desktopWidgetWindowGrowsCleanlyFromEmptyLaunchToPopulatedCards() throws {
        let savedLimits = Store.shared.limits
        let savedUsage = Store.shared.usage
        let savedProviders = Catalog.shared.providers
        defer {
            Store.shared.limits = savedLimits
            Store.shared.usage = savedUsage
            Catalog.shared.remember(savedProviders)
        }

        Store.shared.limits = []
        Store.shared.usage = nil
        Catalog.shared.remember([])

        let widgetWindow = DesktopWidgetWindow(contentRect: NSRect(x: 200, y: 200, width: 292, height: 160))
        var latestSize = CGSize.zero
        let host = NSHostingView(
            rootView: DesktopWidgetRootView()
                .fixedSize()
                .onGeometryChange(for: CGSize.self, of: \.size) { size in
                    latestSize = CGSize(width: ceil(size.width), height: ceil(size.height))
                    widgetWindow.setFrame(
                        NSRect(x: 200, y: 800 - latestSize.height, width: latestSize.width, height: latestSize.height),
                        display: true
                    )
                }
                .frame(maxHeight: .infinity, alignment: .top)
        )
        host.safeAreaRegions = []
        let fit0 = host.fittingSize
        host.sizingOptions = []
        let glass = NSGlassEffectView()
        glass.contentView = host
        widgetWindow.contentView = glass
        widgetWindow.setFrame(NSRect(x: 200, y: 800 - ceil(fit0.height), width: ceil(fit0.width), height: ceil(fit0.height)), display: true)
        widgetWindow.orderFrontRegardless()
        defer { widgetWindow.orderOut(nil) }

        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        let emptyHeight = widgetWindow.frame.height
        #expect(emptyHeight > 60 && emptyHeight < 200)

        Store.shared.limits = [
            Limit(name: "antigravity", kind: .agent, title: "Antigravity", logo: "antigravity", plan: nil, windows: [
                LimitWindow(minutes: 300, monthly: false, used: 15, resets_at: nil, group: "Gemini"),
                LimitWindow(minutes: 300, monthly: false, used: 17, resets_at: nil, group: "Claude and GPT"),
            ], balance: nil, error: nil, checked_at: nil),
            Limit(name: "codex", kind: .agent, title: "Codex", logo: "codex", plan: "Pro", windows: [
                LimitWindow(minutes: 10080, monthly: false, used: 14, resets_at: nil)
            ], balance: nil, error: nil, checked_at: nil),
            Limit(name: "grok", kind: .agent, title: "Grok", logo: "grok", plan: "SuperGrok", windows: [
                LimitWindow(minutes: 10080, monthly: false, used: 1, resets_at: nil)
            ], balance: nil, error: nil, checked_at: nil),
        ]
        Catalog.shared.remember([
            Provider(knownOnlyByID: "deepseek"),
            Provider(knownOnlyByID: "openai"),
            Provider(knownOnlyByID: "anthropic"),
            Provider(knownOnlyByID: "gemini"),
        ])
        Store.shared.usage = try JSONDecoder().decode(UsageReport.self, from: Data("""
        {
          "period": "today",
          "since": "2026-12-08T00:00:00Z",
          "bucket": "hour",
          "totals": {"calls": 30, "errors": 0, "in": 200000, "out": 60000, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 8.5}},
          "models": [],
          "providers": [
            {"name": "deepseek", "calls": 10, "errors": 0, "in": 60000, "out": 20000, "cost": {"CNY": 6.4}},
            {"name": "openai", "calls": 10, "errors": 0, "in": 60000, "out": 20000, "cost": {"USD": 4.2}},
            {"name": "anthropic", "calls": 6, "errors": 0, "in": 50000, "out": 10000, "cost": {"USD": 3.1}},
            {"name": "gemini", "calls": 4, "errors": 0, "in": 30000, "out": 10000, "cost": {"USD": 1.2}}
          ],
          "series": []
        }
        """.utf8))

        RunLoop.main.run(until: Date().addingTimeInterval(0.08))
        host.layoutSubtreeIfNeeded()
        #expect(widgetWindow.frame.height > 330 && abs(widgetWindow.frame.height - latestSize.height) <= 1)
        #expect(abs(host.frame.height - glass.bounds.height) <= 1)
    }
}

extension SharedAppStateTests {
    @Test @MainActor func desktopWidgetCanvasResizesGlassWithoutMovingWindowFrame() throws {
        let canvas = PanelCanvasView(frame: NSRect(x: 0, y: 0, width: 424, height: 1016))
        let shadow = PanelShadowView(frame: canvas.bounds)
        let container = TopPinnedHostContainer(frame: NSRect(x: 0, y: 0, width: 292, height: 220))
        let glass = NSGlassEffectView(frame: NSRect(x: 28, y: 20, width: 292, height: 220))
        glass.cornerRadius = 16
        glass.contentView = container
        canvas.addSubview(shadow)
        canvas.addSubview(glass)
        canvas.glassView = glass

        let widgetWindow = DesktopWidgetWindow(contentRect: NSRect(x: 900, y: -120, width: 424, height: 1016))
        widgetWindow.contentView = canvas
        widgetWindow.glassView = glass
        widgetWindow.orderFrontRegardless()
        defer { widgetWindow.orderOut(nil) }

        let initialWindowFrame = widgetWindow.frame
        #expect(initialWindowFrame.minY == -120 && initialWindowFrame.height == 1016)

        for expandedHeight in stride(from: CGFloat(220), through: 410, by: 19) {
            let pillRect = NSRect(x: 28, y: 20, width: 292, height: expandedHeight)
            glass.frame = pillRect
            container.frame = NSRect(origin: .zero, size: pillRect.size)
            shadow.updatePill(rect: pillRect, cornerRadius: 16)
        }

        #expect(widgetWindow.frame == initialWindowFrame)
        #expect(glass.frame.height == 410)
        #expect(canvas.hitTest(NSPoint(x: 160, y: 1016 - 200)) != nil)
        #expect(canvas.hitTest(NSPoint(x: 160, y: 1016 - 600)) == nil)
    }
}

extension SharedAppStateTests {
    @Test @MainActor func desktopWidgetWindowDragsFromHeaderAndLeavesCardAreaForReordering() throws {
        let controller = DesktopWidgetController.shared
        controller.clearAllCardFrames()
        controller.clearAllHeaderControlFrames()
        defer {
            controller.clearAllCardFrames()
            controller.clearAllHeaderControlFrames()
        }

        let canvas = PanelCanvasView(frame: NSRect(x: 0, y: 0, width: 424, height: 1016))
        let container = TopPinnedHostContainer(frame: NSRect(x: 0, y: 0, width: 292, height: 320))
        let host = NSHostingView(rootView: Color.clear.frame(width: 292, height: 320))
        host.frame = NSRect(x: 0, y: 0, width: 292, height: 320)
        container.addSubview(host)

        let glass = NSGlassEffectView(frame: NSRect(x: 28, y: 20, width: 292, height: 320))
        glass.contentView = container
        canvas.addSubview(glass)
        canvas.glassView = glass

        let screen = NSScreen.main?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        let startOrigin = NSPoint(x: round(screen.minX + 200), y: round(screen.maxY - 120 - 1016 + 20))
        let widgetWindow = DesktopWidgetWindow(contentRect: NSRect(origin: startOrigin, size: canvas.frame.size))
        widgetWindow.contentView = canvas
        widgetWindow.glassView = glass
        widgetWindow.hostView = host
        widgetWindow.orderFrontRegardless()
        defer { widgetWindow.orderOut(nil) }

        var dragFinishedCount = 0
        widgetWindow.onWindowDragFinished = { dragFinishedCount += 1 }
        controller.scrollViewport = CGRect(x: 0, y: 60, width: 292, height: 260)
        controller.setCardFrame(CGRect(x: 10, y: 70, width: 272, height: 120), for: "agent:antigravity")

        func mouse(_ type: NSEvent.EventType, windowPoint: NSPoint) throws -> NSEvent {
            try #require(NSEvent.mouseEvent(
                with: type,
                location: windowPoint,
                modifierFlags: [],
                timestamp: 1,
                windowNumber: widgetWindow.windowNumber,
                context: nil,
                eventNumber: 1,
                clickCount: 1,
                pressure: type == .leftMouseUp ? 0 : 1
            ))
        }

        let headerPoint = NSPoint(x: 120, y: 1016 - 40)
        widgetWindow.sendEvent(try mouse(.leftMouseDown, windowPoint: headerPoint))
        widgetWindow.sendEvent(try mouse(.leftMouseDragged, windowPoint: NSPoint(x: headerPoint.x + 48, y: headerPoint.y - 36)))
        widgetWindow.sendEvent(try mouse(.leftMouseUp, windowPoint: headerPoint))

        #expect(widgetWindow.frame.origin == NSPoint(x: startOrigin.x + 48, y: startOrigin.y - 36))
        #expect(dragFinishedCount == 1)

        let originAfterHeaderDrag = widgetWindow.frame.origin
        let cardPoint = NSPoint(x: 120, y: 1016 - 140)
        widgetWindow.sendEvent(try mouse(.leftMouseDown, windowPoint: cardPoint))
        widgetWindow.sendEvent(try mouse(.leftMouseDragged, windowPoint: NSPoint(x: cardPoint.x + 40, y: cardPoint.y - 25)))
        widgetWindow.sendEvent(try mouse(.leftMouseUp, windowPoint: cardPoint))

        #expect(widgetWindow.frame.origin == originAfterHeaderDrag)
        #expect(dragFinishedCount == 1)

        let outsideGlassPoint = NSPoint(x: 120, y: 1016 - 600)
        widgetWindow.sendEvent(try mouse(.leftMouseDown, windowPoint: outsideGlassPoint))
        widgetWindow.sendEvent(try mouse(.leftMouseDragged, windowPoint: NSPoint(x: outsideGlassPoint.x + 40, y: outsideGlassPoint.y - 25)))
        widgetWindow.sendEvent(try mouse(.leftMouseUp, windowPoint: outsideGlassPoint))

        #expect(widgetWindow.frame.origin == originAfterHeaderDrag)
        #expect(dragFinishedCount == 1)
    }
}

extension SharedAppStateTests {
    @Test @MainActor func desktopWidgetSwitchesBetweenStandardAndDetailedSizesWithoutStaleGlassHeight() throws {
        let config = DesktopWidgetConfig.shared
        let controller = DesktopWidgetController.shared
        let savedEnabled = config.enabled
        let savedSize = config.size
        let savedSource = config.source
        let savedLimits = Store.shared.limits
        let savedBalances = Store.shared.balances
        let savedUsage = Store.shared.usage
        let savedAgents = Store.shared.agentsShown
        let savedProviders = Catalog.shared.providers
        let savedAnchor = UserDefaults.standard.object(forKey: "widgetAnchor")
        controller.refreshesWhileVisible = false
        defer {
            config.enabled = savedEnabled
            config.size = savedSize
            config.source = savedSource
            Store.shared.limits = savedLimits
            Store.shared.balances = savedBalances
            Store.shared.usage = savedUsage
            Store.shared.agentsShown = savedAgents
            Catalog.shared.remember(savedProviders)
            controller.hideWindow()
            controller.refreshesWhileVisible = true
            UserDefaults.standard.set(savedAnchor, forKey: "widgetAnchor")
        }

        Store.shared.agentsShown = []
        Store.shared.limits = [
            Limit(name: "antigravity", kind: .agent, title: "Antigravity", logo: "antigravity", plan: nil, windows: [
                LimitWindow(minutes: 300, monthly: false, used: 8, resets_at: nil, group: "Gemini"),
                LimitWindow(minutes: 10080, monthly: false, used: 45, resets_at: nil, group: "Gemini"),
                LimitWindow(minutes: 300, monthly: false, used: 0, resets_at: nil, group: "Claude & GPT"),
                LimitWindow(minutes: 10080, monthly: false, used: 100, resets_at: nil, group: "Claude & GPT"),
            ], balance: nil, error: nil, checked_at: nil),
            Limit(name: "codex", kind: .agent, title: "Codex", logo: "codex", plan: "Pro", windows: [
                LimitWindow(minutes: 10080, monthly: false, used: 15, resets_at: nil)
            ], balance: nil, error: nil, checked_at: nil),
            Limit(name: "grok", kind: .agent, title: "Grok", logo: "grok", plan: "SuperGrok", windows: [
                LimitWindow(minutes: 10080, monthly: false, used: 2, resets_at: nil)
            ], balance: nil, error: nil, checked_at: nil),
        ]
        Catalog.shared.remember([
            Provider(knownOnlyByID: "deepseek"),
            Provider(knownOnlyByID: "openai"),
            Provider(knownOnlyByID: "anthropic"),
            Provider(knownOnlyByID: "gemini"),
        ])
        Store.shared.usage = nil

        config.source = .both
        config.size = .standard
        config.enabled = true
        controller.syncVisibility()
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))

        let standardGlass = controller.currentGlassFrameInCanvas
        #expect(abs(standardGlass.width - DesktopWidgetSize.standard.width) <= 1)
        #expect(standardGlass.height > 200 && standardGlass.height < 520)

        config.size = .detailed
        RunLoop.main.run(until: Date().addingTimeInterval(0.15))

        let detailedGlass = controller.currentGlassFrameInCanvas
        #expect(abs(detailedGlass.width - DesktopWidgetSize.detailed.width) <= 1)
        #expect(detailedGlass.height > standardGlass.height + 60)

        config.size = .standard
        RunLoop.main.run(until: Date().addingTimeInterval(0.15))

        let restoredStandardGlass = controller.currentGlassFrameInCanvas
        #expect(abs(restoredStandardGlass.width - DesktopWidgetSize.standard.width) <= 1)
        #expect(abs(restoredStandardGlass.height - standardGlass.height) <= 2)
    }

    @Test @MainActor func storeCyclesUsagePeriodsTodayWeekMonthAndUsesCachedReports() throws {
        let store = Store.shared
        let savedPeriod = store.usagePeriod
        let savedUsage = store.usage
        defer {
            store.usagePeriod = savedPeriod
            store.setUsage(nil, for: .today)
            store.setUsage(nil, for: .week)
            store.setUsage(nil, for: .month)
            store.usage = savedUsage
        }

        func report(period: String, cost: Double) throws -> UsageReport {
            try JSONDecoder().decode(UsageReport.self, from: Data("""
            {
              "period": "\(period)",
              "since": "2026-12-08T00:00:00Z",
              "bucket": "day",
              "totals": {"calls": 10, "errors": 0, "in": 1000, "out": 500, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": \(cost)}},
              "models": [],
              "providers": [],
              "series": []
            }
            """.utf8))
        }

        let todayReport = try report(period: "today", cost: 12.5)
        let weekReport = try report(period: "7d", cost: 88.25)
        let monthReport = try report(period: "30d", cost: 340.0)

        store.usagePeriod = .today
        store.setUsage(todayReport, for: .today)
        store.setUsage(weekReport, for: .week)
        store.setUsage(monthReport, for: .month)

        #expect(store.usagePeriod == .today)
        #expect(store.usage?.period == "today")

        store.cycleUsagePeriod(fetch: false)
        #expect(store.usagePeriod == .week)
        #expect(store.usage?.period == "7d")
        #expect(store.usage?.totals.cost?["USD"] == 88.25)

        store.cycleUsagePeriod(fetch: false)
        #expect(store.usagePeriod == .month)
        #expect(store.usage?.period == "30d")
        #expect(store.usage?.totals.cost?["USD"] == 340.0)

        store.cycleUsagePeriod(fetch: false)
        #expect(store.usagePeriod == .today)
        #expect(store.usage?.period == "today")
        #expect(store.usage?.totals.cost?["USD"] == 12.5)

        store.setUsage(nil, for: .week)
        store.cycleUsagePeriod(fetch: false)
        #expect(store.usagePeriod == .today)
        #expect(store.usage?.period == "today")
        store.setUsage(weekReport, for: .week)
        #expect(store.usagePeriod == .week)
        #expect(store.usage?.period == "7d")
    }

    @Test @MainActor func desktopWidgetHeaderControlAreaBlocksWindowDrag() throws {
        let controller = DesktopWidgetController.shared
        controller.clearAllCardFrames()
        controller.clearAllHeaderControlFrames()
        defer { controller.clearAllCardFrames() }

        let canvas = PanelCanvasView(frame: NSRect(x: 0, y: 0, width: 424, height: 1016))
        let container = TopPinnedHostContainer(frame: NSRect(x: 0, y: 0, width: 292, height: 320))
        let host = NSHostingView(rootView: Color.clear.frame(width: 292, height: 320))
        host.frame = NSRect(x: 0, y: 0, width: 292, height: 320)
        container.addSubview(host)

        let glass = NSGlassEffectView(frame: NSRect(x: 28, y: 20, width: 292, height: 320))
        glass.contentView = container
        canvas.addSubview(glass)
        canvas.glassView = glass

        let screen = NSScreen.main?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        let startOrigin = NSPoint(x: round(screen.minX + 200), y: round(screen.maxY - 120 - 1016 + 20))
        let widgetWindow = DesktopWidgetWindow(contentRect: NSRect(origin: startOrigin, size: canvas.frame.size))
        widgetWindow.contentView = canvas
        widgetWindow.glassView = glass
        widgetWindow.hostView = host
        widgetWindow.orderFrontRegardless()
        defer { widgetWindow.orderOut(nil) }

        controller.setHeaderControlFrame(CGRect(x: 16, y: 40, width: 48, height: 22), for: "period-detailed")

        func mouse(_ type: NSEvent.EventType, windowPoint: NSPoint) throws -> NSEvent {
            try #require(NSEvent.mouseEvent(
                with: type,
                location: windowPoint,
                modifierFlags: [],
                timestamp: 1,
                windowNumber: widgetWindow.windowNumber,
                context: nil,
                eventNumber: 1,
                clickCount: 1,
                pressure: type == .leftMouseUp ? 0 : 1
            ))
        }

        let periodButtonPoint = NSPoint(x: 28 + 30, y: 1016 - (20 + 50))
        widgetWindow.sendEvent(try mouse(.leftMouseDown, windowPoint: periodButtonPoint))
        widgetWindow.sendEvent(try mouse(.leftMouseDragged, windowPoint: NSPoint(x: periodButtonPoint.x + 30, y: periodButtonPoint.y - 20)))
        widgetWindow.sendEvent(try mouse(.leftMouseUp, windowPoint: periodButtonPoint))

        #expect(widgetWindow.frame.origin == startOrigin)
        #expect(controller.isHeaderControlArea(at: CGPoint(x: 30, y: 50)))

        // Going offline clears the card frames; the period button stays put and is not measured again.
        controller.clearAllCardFrames()
        #expect(controller.isHeaderControlArea(at: CGPoint(x: 30, y: 50)))
    }
}
