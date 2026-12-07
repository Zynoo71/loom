import Foundation

func desktopWidgetCost(_ cost: [String: Double]?) -> String {
    guard let (currency, amount) = Currency.sorted(cost).first else { return "—" }
    return twoDecimalMoney(currency, amount)
}

struct DesktopWidgetSubModel: Identifiable, Equatable {
    let id: String
    let name: String
    let tokens: Int
    let cost: [String: Double]
}

struct DesktopWidgetAgentRow: Identifiable, Equatable {
    let id: String
    let title: String
    var planNote: String? = nil
    let logo: String?
    let isPlan: Bool
    var windows: [LimitWindow] = []
    var error: String? = nil
    var calls = 0
    var tokens = Tokens()
    var cost: [String: Double] = [:]
    var subModels: [DesktopWidgetSubModel] = []
}

struct DesktopWidgetModelRow: Identifiable, Equatable {
    let id: String
    let modelId: String
    let displayName: String
    let providerName: String
    let logo: String?
    let calls: Int
    let tokens: Tokens
    let cost: [String: Double]
    let balance: Balance?
}

struct DesktopWidgetTotals: Equatable {
    var calls: Int = 0
    var tokens: Tokens = Tokens()
    var cost: [String: Double] = [:]
}

struct DesktopWidgetSnapshot: Equatable {
    var totals: DesktopWidgetTotals
    var agents: [DesktopWidgetAgentRow]
    var models: [DesktopWidgetModelRow]
}

struct DesktopWidgetChoice: Identifiable, Equatable {
    let id: String
    let title: String
    let subtitle: String
    let logo: String?
    let badge: String?
    var defaultActive: Bool = true
}

enum DesktopWidgetDataBuilder {
    static func mergedOrder(primary: [String], allIDs: [String]) -> [String] {
        var seen: Set<String> = []
        var result: [String] = []
        for id in primary where seen.insert(id).inserted {
            result.append(id)
        }
        for id in allIDs where seen.insert(id).inserted {
            result.append(id)
        }
        return result
    }

    static func sortedIDs(_ ids: [String], by order: [String]) -> [String] {
        sorted(ids, by: order) { $0 }
    }

    static func sortedItems<T: Identifiable>(_ items: [T], by order: [String]) -> [T] where T.ID == String {
        sorted(items, by: order, id: \.id)
    }

    private static func sorted<T>(_ items: [T], by order: [String], id: (T) -> String) -> [T] {
        guard !order.isEmpty else { return items }
        var rankByID: [String: Int] = [:]
        for (rank, id) in order.enumerated() where rankByID[id] == nil {
            rankByID[id] = rank
        }
        let firstRankAfterOrdered = order.count
        func rank(_ item: EnumeratedSequence<[T]>.Element) -> Int {
            rankByID[id(item.element)] ?? (firstRankAfterOrdered + item.offset)
        }
        return items.enumerated().sorted { rank($0) < rank($1) }.map(\.element)
    }

    static func buildSnapshot(
        limits: [Limit],
        balances: [Limit] = [],
        usage: UsageReport?,
        providers: [Provider],
        info: Info?,
        agentsShown: [AgentShown] = [],
        source: DesktopWidgetSource,
        selectedAgents: [String],
        selectedModels: [String],
        agentOrder: [String] = [],
        modelOrder: [String] = [],
        hasCustomAgents: Bool? = nil,
        hasCustomModels: Bool? = nil,
        now: Date = .now
    ) -> DesktopWidgetSnapshot {
        let allTotals = usage?.allTotals
        let totals = DesktopWidgetTotals(
            calls: allTotals?.calls ?? 0,
            tokens: allTotals?.tokens ?? Tokens(),
            cost: allTotals?.cost ?? [:]
        )

        let hasCustomAgents = hasCustomAgents ?? !selectedAgents.isEmpty
        let hasCustomModels = hasCustomModels ?? !selectedModels.isEmpty

        let balanceByProvider = balanceByProviderID(balances)

        var agentRows: [DesktopWidgetAgentRow] = []
        if source.includesAgents {
            let pool = buildAgentPool(
                limits: limits,
                usage: usage,
                providers: providers,
                agentsShown: agentsShown,
                now: now
            )
            if !hasCustomAgents {
                let active = pool.filter { !$0.windows.isEmpty || $0.error != nil || $0.calls > 0 }
                agentRows = sortedItems(active.isEmpty ? pool : active, by: agentOrder)
            } else {
                let orderedSelected = sortedIDs(
                    selectedAgents.filter { $0.hasPrefix("agent:") || $0.hasPrefix("plan:") },
                    by: agentOrder
                )
                var rowByID: [String: DesktopWidgetAgentRow] = [:]
                for row in pool { rowByID[row.id] = row }
                agentRows = orderedSelected.map { id in rowByID[id] ?? agentRowNamedByID(id) }
            }
        }

        var modelRows: [DesktopWidgetModelRow] = []
        if source.includesModels {
            let pool = buildAddedModelPool(
                usage: usage,
                providers: providers,
                info: info,
                balanceByProvider: balanceByProvider
            )
            if !hasCustomModels {
                // None when none was called, not the first few configured: those would be rows of models never
                // called, the first provider's, whatever it is.
                let called = pool.filter { $0.calls > 0 || $0.tokens.total > 0 }
                modelRows = sortedItems(called, by: modelOrder)
            } else {
                let orderedSelected = sortedIDs(selectedModels, by: modelOrder)
                var rowByID: [String: DesktopWidgetModelRow] = [:]
                for row in pool { rowByID[row.id] = row }
                modelRows = orderedSelected.map { id in
                    let modelID = id.hasPrefix("model:") ? String(id.dropFirst("model:".count)) : id
                    return rowByID[id] ?? modelRow(modelID, providers: providers, balances: balanceByProvider)
                }
            }
        }

        return DesktopWidgetSnapshot(totals: totals, agents: agentRows, models: modelRows)
    }

    /// An agent or plan chosen that is no longer there keeps its row.
    private static func agentRowNamedByID(_ id: String) -> DesktopWidgetAgentRow {
        let isPlan = id.hasPrefix("plan:")
        let slug = String(id.dropFirst((isPlan ? "plan:" : "agent:").count))
        return DesktopWidgetAgentRow(id: id, title: slug, logo: Logos.provider(id: slug, name: slug), isPlan: isPlan)
    }

    static func availableAgentChoices(
        limits: [Limit],
        agentsShown: [AgentShown],
        usage30d: UsageReport?,
        providers: [Provider],
        selectedIDs: [String] = [],
        order: [String] = []
    ) -> [DesktopWidgetChoice] {
        var results: [DesktopWidgetChoice] = []
        var seen: Set<String> = []

        func add(_ choice: DesktopWidgetChoice) {
            guard seen.insert(choice.id).inserted else { return }
            results.append(choice)
        }

        var directSpendByID: [String: UsageReport.Group] = [:]
        for group in usage30d?.direct ?? [] where group.calls > 0 {
            directSpendByID["agent:" + (group.agent ?? group.name)] = group
        }
        var planSpendByID: [String: UsageReport.Group] = [:]
        for group in usage30d?.providers ?? [] where group.calls > group.errors {
            planSpendByID["plan:" + group.name] = group
        }

        for limit in ordered(limits) where limit.kind != .balance {
            let spend = limit.isPlan ? planSpendByID[limit.id] : directSpendByID[limit.id]
            let isActive = !limit.windows.isEmpty || limit.error != nil || spend != nil
            let subtitleParts = [
                limit.plan,
                spend.map(spendSummary),
            ].compactMap { $0 }
            let kindLabel = limit.isPlan ? L("Coding plan") : L("Coding agent")
            add(DesktopWidgetChoice(
                id: limit.id,
                title: limit.title,
                subtitle: subtitleParts.isEmpty ? kindLabel : subtitleParts.joined(separator: " · "),
                logo: limit.logo(providers) ?? Logos.provider(id: limit.name, name: limit.title),
                badge: limit.isPlan ? L("Plan") : L("Agent"),
                defaultActive: isActive
            ))
        }

        for agent in agentsShown where !agent.hidden {
            let id = "agent:" + agent.name
            let spend = directSpendByID[id]
            add(DesktopWidgetChoice(
                id: id,
                title: agent.title,
                subtitle: spend.map(spendSummary) ?? L("Coding agent"),
                logo: agent.logo,
                badge: L("Agent"),
                defaultActive: spend != nil
            ))
        }

        for group in usage30d?.direct ?? [] where group.calls > 0 {
            let slug = group.agent ?? group.name
            add(DesktopWidgetChoice(
                id: "agent:" + slug,
                title: group.name,
                subtitle: spendSummary(group),
                logo: group.logo ?? Logos.provider(id: slug, name: group.name),
                badge: L("Agent"),
                defaultActive: true
            ))
        }

        for id in selectedIDs where id.hasPrefix("agent:") || id.hasPrefix("plan:") {
            let isPlan = id.hasPrefix("plan:")
            let slug = String(id.dropFirst((isPlan ? "plan:" : "agent:").count))
            add(DesktopWidgetChoice(
                id: id,
                title: slug,
                subtitle: L("Saved selection"),
                logo: Logos.provider(id: slug, name: slug),
                badge: isPlan ? L("Plan") : L("Agent"),
                defaultActive: false
            ))
        }

        if !results.isEmpty && !results.contains(where: \.defaultActive) {
            results = results.map { choice in
                var activeChoice = choice
                activeChoice.defaultActive = true
                return activeChoice
            }
        }

        return sortedItems(results, by: order)
    }

    static func availableModelChoices(
        balances: [Limit] = [],
        usage30d: UsageReport?,
        providers: [Provider],
        info: Info?,
        selectedIDs: [String] = [],
        order: [String] = []
    ) -> [DesktopWidgetChoice] {
        var results: [DesktopWidgetChoice] = []
        var seen: Set<String> = []

        func add(_ choice: DesktopWidgetChoice) {
            guard seen.insert(choice.id).inserted else { return }
            results.append(choice)
        }

        let pool = buildAddedModelPool(
            usage: usage30d,
            providers: providers,
            info: info,
            balanceByProvider: balanceByProviderID(balances)
        )
        for model in pool {
            let wasCalled = model.calls > 0 || model.tokens.total > 0
            var subtitleParts: [String] = [model.providerName]
            if wasCalled {
                if !Currency.sorted(model.cost).isEmpty {
                    subtitleParts.append(desktopWidgetCost(model.cost))
                }
                if let balance = panelBalance(model.balance) {
                    subtitleParts.append(L("Bal \(balance)"))
                }
                subtitleParts.append("\(compact(model.tokens.total)) tokens")
            } else if let balance = panelBalance(model.balance) {
                subtitleParts.append(L("Bal \(balance)"))
            } else {
                subtitleParts.append(L("Added model"))
            }
            add(DesktopWidgetChoice(
                id: model.id,
                title: model.displayName,
                subtitle: subtitleParts.joined(separator: " · "),
                logo: model.logo,
                badge: model.providerName,
                defaultActive: wasCalled
            ))
        }

        for id in selectedIDs where id.hasPrefix("model:") {
            let modelID = String(id.dropFirst("model:".count))
            add(DesktopWidgetChoice(
                id: id,
                title: modelID,
                subtitle: L("Saved selection"),
                logo: Logos.match(Logos.modelRules, modelID),
                badge: nil,
                defaultActive: false
            ))
        }

        return sortedItems(results, by: order)
    }

    private static func spendSummary(_ group: UsageReport.Group) -> String {
        let tokens = "\(compact(group.tokens.total)) tokens"
        return Currency.sorted(group.cost).isEmpty ? tokens : "\(desktopWidgetCost(group.cost)) · \(tokens)"
    }

    private static func balanceByProviderID(_ balanceLimits: [Limit]) -> [String: Balance] {
        var balanceByID: [String: Balance] = [:]
        for limit in balanceLimits {
            if let balance = limit.balance { balanceByID[limit.name] = balance }
        }
        return balanceByID
    }

    private static func buildAgentPool(
        limits: [Limit],
        usage: UsageReport?,
        providers: [Provider],
        agentsShown: [AgentShown],
        now: Date
    ) -> [DesktopWidgetAgentRow] {
        let spends = Spend.all(usage, providers: providers) { id in
            providers.first { $0.id == id }.flatMap(Logos.provider)
        }
        let spendByID = Dictionary(spends.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })

        func logoOrAgentNameLogo(_ spend: Spend) -> String? {
            guard spend.logo == nil, spend.id.hasPrefix("agent:") else { return spend.logo }
            return Logos.provider(id: String(spend.id.dropFirst("agent:".count)), name: spend.name)
        }
        func subModels(_ spend: Spend) -> [DesktopWidgetSubModel] {
            spend.models.filter { $0.calls > 0 }.map { model in
                DesktopWidgetSubModel(
                    id: model.name,
                    name: bareModel(model.name, provider: model.provider),
                    tokens: model.tokens.total,
                    cost: model.cost ?? [:]
                )
            }
        }

        var rows: [DesktopWidgetAgentRow] = []
        var includedIDs: Set<String> = []

        for limit in ordered(limits.filter { $0.kind != .balance }) {
            includedIDs.insert(limit.id)
            let spend = spendByID[limit.id]
            rows.append(DesktopWidgetAgentRow(
                id: limit.id,
                title: limit.title,
                planNote: planNote(limit, now: now),
                logo: limit.logo(providers) ?? spend.flatMap(logoOrAgentNameLogo) ?? Logos.provider(id: limit.name, name: limit.title),
                isPlan: limit.isPlan,
                windows: limit.windows,
                error: limit.error,
                calls: spend?.group.calls ?? 0,
                tokens: spend?.group.tokens ?? Tokens(),
                cost: spend?.group.cost ?? [:],
                subModels: spend.map(subModels) ?? []
            ))
        }

        for spend in spends where spend.id.hasPrefix("agent:") && includedIDs.insert(spend.id).inserted {
            rows.append(DesktopWidgetAgentRow(
                id: spend.id,
                title: spend.name,
                logo: logoOrAgentNameLogo(spend),
                isPlan: false,
                calls: spend.group.calls,
                tokens: spend.group.tokens,
                cost: spend.group.cost ?? [:],
                subModels: subModels(spend)
            ))
        }

        for agent in agentsShown where !agent.hidden && includedIDs.insert("agent:" + agent.name).inserted {
            rows.append(DesktopWidgetAgentRow(id: "agent:" + agent.name, title: agent.title, logo: agent.logo, isPlan: false))
        }

        return rows
    }

    private struct UsageThroughLoom {
        var providerId: String?
        var calls = 0
        var tokens = Tokens()
        var cost: [String: Double] = [:]
    }

    private static func providerIDNamed(in modelId: String) -> String? {
        let idParts = modelId.split(separator: "/", maxSplits: 1).map(String.init)
        return idParts.count > 1 ? idParts[0] : nil
    }

    private static func modelRow(
        _ modelId: String,
        provider givenProviderID: String? = nil,
        providers: [Provider],
        balances: [String: Balance],
        used: UsageThroughLoom? = nil
    ) -> DesktopWidgetModelRow {
        let providerID = givenProviderID ?? providerIDNamed(in: modelId)
        let provider = providerID.flatMap { id in providers.first { $0.id == id } }
        let providerName = provider?.displayName ?? (providerID.flatMap { $0.isEmpty ? nil : $0 }) ?? "Loom"
        return DesktopWidgetModelRow(
            id: "model:" + modelId,
            modelId: modelId,
            displayName: bareModel(modelId, provider: providerID),
            providerName: providerName,
            logo: Logos.match(Logos.modelRules, modelId)
                ?? provider.flatMap(Logos.provider)
                ?? Logos.provider(id: providerID ?? "", name: providerName),
            calls: used?.calls ?? 0,
            tokens: used?.tokens ?? Tokens(),
            cost: used?.cost ?? [:],
            balance: providerID.flatMap { balances[$0] }
        )
    }

    /// Only the models added in Loom: usage.direct, the coding agents' own logs, is never among them.
    private static func buildAddedModelPool(
        usage: UsageReport?,
        providers: [Provider],
        info: Info?,
        balanceByProvider: [String: Balance] = [:]
    ) -> [DesktopWidgetModelRow] {
        var usageByModel: [String: UsageThroughLoom] = [:]
        for model in usage?.models ?? [] where model.calls > model.errors {
            var modelUsage = usageByModel[model.name] ?? UsageThroughLoom(providerId: model.provider)
            modelUsage.calls += model.calls
            modelUsage.tokens = modelUsage.tokens + model.tokens
            for (currency, amount) in model.cost ?? [:] { modelUsage.cost[currency, default: 0] += amount }
            usageByModel[model.name] = modelUsage
        }
        func dearer(_ a: DesktopWidgetModelRow, _ b: DesktopWidgetModelRow) -> Bool {
            Spend.rank(cost: a.cost, tokens: a.tokens.total, name: a.modelId)
                < Spend.rank(cost: b.cost, tokens: b.tokens.total, name: b.modelId)
        }

        if let info {
            let rows = info.models.map { configuredModel in
                modelRow(configuredModel.id, providers: providers, balances: balanceByProvider, used: usageByModel[configuredModel.id])
            }
            let calledRows = rows.filter { $0.calls > 0 || $0.tokens.total > 0 }.sorted(by: dearer)
            let uncalledRows = rows.filter { $0.calls == 0 && $0.tokens.total == 0 }
            return calledRows + uncalledRows
        }

        // Without the configured models (a test passing a UsageReport alone), the models called are the pool.
        return usageByModel.map { modelID, used in
            modelRow(modelID, provider: used.providerId, providers: providers, balances: balanceByProvider, used: used)
        }.sorted(by: dearer)
    }
}
