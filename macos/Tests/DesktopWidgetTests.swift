import Foundation
import Testing
@testable import Loom

@Test @MainActor func desktopWidgetConfigPersistenceAndSelection() throws {
    let suiteName = "io.github.zynoo71.loom.tests.\(UUID().uuidString)"
    let defaults = try #require(UserDefaults(suiteName: suiteName))
    defer { defaults.removePersistentDomain(forName: suiteName) }

    let config = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(config.enabled == true) // defaults to enabled, matching legacy desktopWidget
    #expect(config.size == .medium)
    #expect(config.source == .both)
    #expect(config.displayMode == .both)
    #expect(config.period == .today)
    #expect(config.selectedAgents.isEmpty)
    #expect(config.selectedModels.isEmpty)

    // The legacy defaults migrate: desktopWidget, and widgetAnchor as [anchorX, anchorTop, rightAligned].
    let legacySuite = "io.github.zynoo71.loom.tests.legacy.\(UUID().uuidString)"
    let legacyDefaults = try #require(UserDefaults(suiteName: legacySuite))
    defer { legacyDefaults.removePersistentDomain(forName: legacySuite) }
    legacyDefaults.set(false, forKey: "desktopWidget")
    legacyDefaults.set([40.0, 820.0, 0.0], forKey: "widgetAnchor") // left-aligned at x=40, top=820
    let migrated = DesktopWidgetConfig(defaults: legacyDefaults, notifyLiveWidget: false)
    #expect(migrated.enabled == false)
    #expect(migrated.savedTopRight(forWidth: 336) == CGPoint(x: 376, y: 820))
    #expect(migrated.savedTopRight(forWidth: 292) == CGPoint(x: 332, y: 820)) // the left edge stays at x=40 across size changes

    config.toggle("agent:antigravity")
    config.toggle("plan:kimi-code")
    config.toggle("model:deepseek/deepseek-chat")
    #expect(config.selectedAgents == ["agent:antigravity", "plan:kimi-code"])
    #expect(config.selectedModels == ["model:deepseek/deepseek-chat"])
    #expect(config.isSelected("agent:antigravity") == true)
    #expect(config.isSelected("model:deepseek/deepseek-chat") == true)

    config.size = .large
    config.period = .sevenDays
    config.displayMode = .limits
    config.saveTopRight(CGPoint(x: 1420, y: 880))

    let reloaded = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(reloaded.size == .large)
    #expect(reloaded.source == .both)
    #expect(reloaded.period == .sevenDays)
    #expect(reloaded.displayMode == .limits)
    #expect(reloaded.selectedAgents == ["agent:antigravity", "plan:kimi-code"])
    #expect(reloaded.selectedModels == ["model:deepseek/deepseek-chat"])
    #expect(reloaded.savedTopRight() == CGPoint(x: 1420, y: 880))

    reloaded.clearModelSelection()
    #expect(reloaded.selectedModels.isEmpty)
    #expect(reloaded.selectedAgents.count == 2)
}

@Test @MainActor func desktopWidgetShowsBothGroupsAndOnlyUserAddedModels() throws {
    let limits = [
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
        Limit(
            name: "codex",
            kind: .agent,
            title: "Codex",
            logo: "codex",
            plan: "Pro",
            windows: [LimitWindow(minutes: 10080, monthly: false, used: 0, resets_at: nil)],
            balance: nil,
            error: nil,
            checked_at: nil
        ),
        Limit(
            name: "kimi-code",
            kind: .plan,
            title: "Kimi Code",
            logo: nil,
            plan: nil,
            windows: [
                LimitWindow(minutes: 300, monthly: false, used: 22, resets_at: nil),
                LimitWindow(minutes: 10080, monthly: false, used: 45, resets_at: nil),
            ],
            balance: nil,
            error: nil,
            checked_at: nil
        ),
    ]

    // The report holds both the models called through Loom and an agent's own (gemini-4-carbon).
    let report = try JSONDecoder().decode(UsageReport.self, from: Data("""
    {
      "period": "today",
      "since": "2026-11-13T00:00:00Z",
      "bucket": "hour",
      "totals": {"calls": 10, "errors": 0, "in": 4000, "out": 2000, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 1.5}},
      "models": [
        {"name": "deepseek/deepseek-chat", "provider": "deepseek", "calls": 6, "errors": 0, "in": 2000, "out": 1000, "cost": {"USD": 0.3}},
        {"name": "openai/gpt-5.4", "provider": "openai", "calls": 4, "errors": 0, "in": 2000, "out": 1000, "cost": {"USD": 1.2}}
      ],
      "providers": [
        {"name": "deepseek", "calls": 6, "errors": 0, "in": 2000, "out": 1000, "cost": {"USD": 0.3}},
        {"name": "openai", "calls": 4, "errors": 0, "in": 2000, "out": 1000, "cost": {"USD": 1.2}}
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

    let infoWithUserModels = try JSONDecoder().decode(Info.self, from: Data("""
    {
      "version": "test",
      "base_url": "http://127.0.0.1:8489/v1",
      "apis": [],
      "models": [
        {"id": "deepseek/deepseek-chat", "kind": "text", "apis": ["/v1/chat/completions"]},
        {"id": "openai/gpt-5.4", "kind": "text", "apis": ["/v1/chat/completions"]}
      ]
    }
    """.utf8))

    let emptyInfo = try JSONDecoder().decode(Info.self, from: Data("""
    {"version": "test", "base_url": "http://127.0.0.1:8489/v1", "apis": [], "models": []}
    """.utf8))

    // Source .both shows the coding agents and the coding plans (kind .plan: Kimi Code) alongside the models the
    // user added; the pay-as-you-go providers (DeepSeek, OpenAI) never show among the agents.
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
    let bothSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        balances: balances,
        usage: report,
        providers: providers,
        info: infoWithUserModels,
        source: .both,
        selectedAgents: [],
        selectedModels: []
    )
    #expect(bothSnapshot.agents.map(\.id) == ["agent:antigravity", "agent:codex", "plan:kimi-code"])
    #expect(!bothSnapshot.agents.contains { $0.id == "plan:deepseek" || $0.id == "plan:openai" })
    let kimiPlan = try #require(bothSnapshot.agents.first { $0.id == "plan:kimi-code" })
    #expect(kimiPlan.isPlan == true && kimiPlan.windows.count == 2)
    let agentChoices = DesktopWidgetDataBuilder.availableAgentChoices(
        limits: limits,
        agentsShown: [],
        usage30d: report,
        providers: providers
    )
    #expect(agentChoices.map(\.id) == ["agent:antigravity", "agent:codex", "plan:kimi-code"])

    #expect(bothSnapshot.models.map(\.id) == ["model:openai/gpt-5.4", "model:deepseek/deepseek-chat"])
    let deepseekModel = try #require(bothSnapshot.models.first { $0.id == "model:deepseek/deepseek-chat" })
    #expect(deepseekModel.balance == Balance(currency: "CNY", amount: 71.94, parts: nil))
    #expect(panelBalance(deepseekModel.balance) == "¥71.94")
    let openaiModel = try #require(bothSnapshot.models.first { $0.id == "model:openai/gpt-5.4" })
    #expect(openaiModel.balance == nil)

    // The widget's money has two decimals: under a cent is <$0.01 (never <$0.0001), and a third digit rounds.
    #expect(desktopWidgetCost(["USD": 0.00003]) == "<$0.01")
    // A model's row: what it cost and its provider's balance; Spend only leaves the balance (the account's, no spend) out.
    #expect(desktopWidgetModelFigures(deepseekModel, mode: .both).balance == "Bal ¥71.94")
    #expect(desktopWidgetModelFigures(deepseekModel, mode: .limits).balance == "Bal ¥71.94")
    #expect(desktopWidgetModelFigures(deepseekModel, mode: .spend).balance == nil)
    #expect(desktopWidgetModelFigures(deepseekModel, mode: .spend).spend == desktopWidgetModelFigures(deepseekModel, mode: .both).spend)
    #expect(desktopWidgetCost(["USD": 0.126]) == "$0.13")
    #expect(desktopWidgetCost(["CNY": 71.94]) == "¥71.94")

    // Antigravity keeps both its window groups (Gemini, Claude and GPT) and its own models.
    let antigravity = try #require(bothSnapshot.agents.first { $0.id == "agent:antigravity" })
    #expect(windowGroups(antigravity.windows).map { $0.name ?? "" } == ["Gemini", "Claude and GPT"])
    #expect(antigravity.windows.count == 4)
    #expect(antigravity.subModels.map(\.name) == ["gemini-4-carbon"])

    // An agent's own models (gemini-4-carbon) never show among the models the user added: with none added in Loom
    // (emptyInfo), the list of models is empty.
    let noneAddedSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        usage: report,
        providers: providers,
        info: emptyInfo,
        source: .both,
        selectedAgents: [],
        selectedModels: []
    )
    #expect(noneAddedSnapshot.models.isEmpty)
    #expect(DesktopWidgetDataBuilder.availableModelChoices(
        usage30d: report,
        providers: providers,
        info: emptyInfo
    ).isEmpty)

    // Models added but none called in the period: none shown until the user picks, and none ticked in Settings.
    let unusedSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        usage: nil,
        providers: providers,
        info: infoWithUserModels,
        source: .both,
        selectedAgents: [],
        selectedModels: []
    )
    #expect(unusedSnapshot.models.isEmpty)
    let unusedChoices = DesktopWidgetDataBuilder.availableModelChoices(usage30d: nil, providers: providers, info: infoWithUserModels)
    #expect(unusedChoices.count == 2 && !unusedChoices.contains(where: \.defaultActive))
    // One the user picked is shown, called or not.
    let pickedSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        usage: nil,
        providers: providers,
        info: infoWithUserModels,
        source: .both,
        selectedAgents: [],
        selectedModels: ["model:openai/gpt-5.4"]
    )
    #expect(pickedSnapshot.models.map(\.id) == ["model:openai/gpt-5.4"])

    #expect(DesktopWidgetSource.both.label == "Agents & Models")
    L10n.$testOverride.withValue(.zh) {
        #expect(DesktopWidgetSource.both.label == "代理与模型")
        #expect(DesktopWidgetSize.medium.label == "标准")
        #expect(DesktopWidgetSize.large.label == "详细")
    }
}

@Test @MainActor func desktopWidgetOpacityAndAlipayStyleReordering() throws {
    let suiteName = "io.github.zynoo71.loom.tests.reorder.\(UUID().uuidString)"
    let defaults = try #require(UserDefaults(suiteName: suiteName))
    defer { defaults.removePersistentDomain(forName: suiteName) }

    let config = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(abs(config.opacity - 0.88) < 0.001)

    // Opacity is clamped to its floor, and persists (checked on reload below).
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

    // Dragging reorders at once, even before any checkbox is toggled (Automatic mode).
    config.reorderAgents(["agent:antigravity", "agent:codex", "agent:grok"])
    let autoOrderedSnapshot = DesktopWidgetDataBuilder.buildSnapshot(
        limits: limits,
        usage: nil,
        providers: [],
        info: nil,
        source: .agents,
        selectedAgents: config.selectedAgents,
        selectedModels: config.selectedModels,
        agentOrder: config.agentOrder,
        hasCustomAgents: config.hasCustomAgents
    )
    #expect(autoOrderedSnapshot.agents.map(\.id) == ["agent:antigravity", "agent:codex", "agent:grok"])

    // Unchecking the middle agent keeps the others in the dragged order.
    let defaultActive = ["agent:antigravity", "agent:codex", "agent:grok"]
    config.toggle("agent:codex", defaultActiveIDs: defaultActive, currentRowOrder: config.agentOrder)
    #expect(config.hasCustomAgents == true)
    #expect(config.selectedAgents == ["agent:antigravity", "agent:grok"])

    // Dragging Grok above Antigravity updates both agentOrder and selectedAgents.
    config.reorderAgents(["agent:grok", "agent:antigravity", "agent:codex"])
    #expect(config.selectedAgents == ["agent:grok", "agent:antigravity"])

    let reloaded = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    #expect(abs(reloaded.opacity - 0.65) < 0.001)
    #expect(reloaded.agentOrder == ["agent:grok", "agent:antigravity", "agent:codex"])
    #expect(reloaded.selectedAgents == ["agent:grok", "agent:antigravity"])
}
