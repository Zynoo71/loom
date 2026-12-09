import Foundation

func desktopWidgetCost(_ cost: [String: Double]?) -> String {
    guard let (currency, amount) = Currency.sorted(cost).first else { return "—" }
    return twoDecimalMoney(currency, amount)
}

struct DesktopWidgetSubModel: Identifiable, Equatable {
    let id: String
    let name: String
    let calls: Int
    let tokens: Int
    let cost: [String: Double]

    init(id: String, name: String, calls: Int = 0, tokens: Int, cost: [String: Double]) {
        self.id = id
        self.name = name
        self.calls = calls
        self.tokens = tokens
        self.cost = cost
    }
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
    var spend: Spend? = nil
}

struct DesktopWidgetVendorRow: Identifiable, Equatable {
    static let maxTopModels = 3

    let id: String
    let providerId: String
    let title: String
    let logo: String?
    var calls = 0
    var tokens = Tokens()
    var cost: [String: Double] = [:]
    var balance: Balance? = nil
    var balanceError: String? = nil
    var topModels: [DesktopWidgetSubModel] = []

    var hasUsage: Bool {
        (calls > 0 || tokens.total > 0) && !topModels.isEmpty
    }
}

struct DesktopWidgetTotals: Equatable {
    var calls: Int = 0
    var tokens: Tokens = Tokens()
    var cost: [String: Double] = [:]
}

struct DesktopWidgetSnapshot: Equatable {
    var totals: DesktopWidgetTotals
    var agents: [DesktopWidgetAgentRow]
    var vendors: [DesktopWidgetVendorRow]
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
    static let preferredDefaultAgentIDs = [
        "agent:antigravity",
        "agent:codex",
        "agent:grok",
    ]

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
        for (rank, itemID) in order.enumerated() where rankByID[itemID] == nil {
            rankByID[itemID] = rank
        }
        let firstRankAfterOrdered = order.count
        func rank(_ item: EnumeratedSequence<[T]>.Element) -> Int {
            rankByID[id(item.element)] ?? (firstRankAfterOrdered + item.offset)
        }
        return items.enumerated().sorted { rank($0) < rank($1) }.map(\.element)
    }

    static func defaultActiveAgentIDs(in pool: [DesktopWidgetAgentRow]) -> [String] {
        let active = pool.filter { !$0.windows.isEmpty || $0.error != nil || $0.calls > 0 }.map(\.id)
        if !active.isEmpty {
            return sortedIDs(active, by: preferredDefaultAgentIDs)
        }
        let poolIDs = Set(pool.map(\.id))
        let preferredInPool = preferredDefaultAgentIDs.filter { poolIDs.contains($0) }
        return preferredInPool.isEmpty ? pool.map(\.id) : preferredInPool
    }

    static let maxDefaultVendors = 8

    static func defaultActiveVendorIDs(in pool: [DesktopWidgetVendorRow]) -> [String] {
        let active = pool.filter { $0.calls > 0 || $0.tokens.total > 0 || $0.balance != nil || $0.balanceError != nil }
        return (active.isEmpty ? pool : active).prefix(maxDefaultVendors).map(\.id)
    }

    static func buildSnapshot(
        limits: [Limit],
        balances: [Limit] = [],
        usage: UsageReport?,
        providers: [Provider],
        info: Info? = nil,
        agentsShown: [AgentShown] = [],
        source: DesktopWidgetSource,
        selectedAgents: [String],
        selectedVendors: [String] = [],
        agentOrder: [String] = [],
        vendorOrder: [String] = [],
        hasCustomAgents: Bool? = nil,
        hasCustomVendors: Bool? = nil,
        now: Date = .now
    ) -> DesktopWidgetSnapshot {
        let allTotals = usage?.allTotals
        let totals = DesktopWidgetTotals(
            calls: allTotals?.calls ?? 0,
            tokens: allTotals?.tokens ?? Tokens(),
            cost: allTotals?.cost ?? [:]
        )

        let customAgents = hasCustomAgents ?? !selectedAgents.isEmpty
        let customVendors = hasCustomVendors ?? !selectedVendors.isEmpty

        var agentRows: [DesktopWidgetAgentRow] = []
        if source.includesAgents {
            let pool = buildAgentPool(
                limits: limits,
                usage: usage,
                providers: providers,
                agentsShown: agentsShown,
                now: now
            )
            var rowByID: [String: DesktopWidgetAgentRow] = [:]
            for row in pool { rowByID[row.id] = row }

            if !customAgents {
                let defaultIDs = defaultActiveAgentIDs(in: pool)
                let effectiveOrder = mergedOrder(primary: agentOrder, allIDs: defaultIDs)
                let orderedIDs = sortedIDs(defaultIDs, by: effectiveOrder)
                agentRows = orderedIDs.compactMap { rowByID[$0] }
            } else {
                let orderedSelected = sortedIDs(
                    selectedAgents.filter { $0.hasPrefix("agent:") || $0.hasPrefix("plan:") },
                    by: agentOrder
                )
                agentRows = orderedSelected.map { id in rowByID[id] ?? agentRowNamedByID(id) }
            }
        }

        var vendorRows: [DesktopWidgetVendorRow] = []
        if source.includesModels {
            let pool = buildVendorPool(
                limits: limits,
                balances: balances,
                usage: usage,
                providers: providers,
                info: info
            )
            var rowByID: [String: DesktopWidgetVendorRow] = [:]
            for row in pool { rowByID[row.id] = row }

            if !customVendors {
                let defaultIDs = Set(defaultActiveVendorIDs(in: pool))
                vendorRows = sortedItems(pool.filter { defaultIDs.contains($0.id) }, by: vendorOrder)
            } else {
                let orderedSelected = sortedIDs(
                    selectedVendors.filter { $0.hasPrefix("vendor:") },
                    by: vendorOrder
                )
                vendorRows = orderedSelected.map { id in rowByID[id] ?? vendorRowNamedByID(id, providers: providers) }
            }
        }

        return DesktopWidgetSnapshot(totals: totals, agents: agentRows, vendors: vendorRows)
    }

    private static func agentRowNamedByID(_ id: String) -> DesktopWidgetAgentRow {
        let isPlan = id.hasPrefix("plan:")
        let slug = String(id.dropFirst((isPlan ? "plan:" : "agent:").count))
        return DesktopWidgetAgentRow(id: id, title: slug, logo: Logos.provider(id: slug, name: slug), isPlan: isPlan)
    }

    private static func vendorRowNamedByID(_ id: String, providers: [Provider]) -> DesktopWidgetVendorRow {
        let providerID = id.hasPrefix("vendor:") ? String(id.dropFirst("vendor:".count)) : id
        let configured = providers.first { $0.id == providerID }
        let title = configured?.displayName ?? providerID
        let logo = configured.flatMap(Logos.provider) ?? Logos.provider(id: providerID, name: title)
        return DesktopWidgetVendorRow(id: "vendor:" + providerID, providerId: providerID, title: title, logo: logo)
    }

    static func availableAgentChoices(
        limits: [Limit],
        agentsShown: [AgentShown],
        usage: UsageReport?,
        providers: [Provider],
        selectedIDs: [String] = [],
        order: [String] = []
    ) -> [DesktopWidgetChoice] {
        let pool = buildAgentPool(
            limits: limits,
            usage: usage,
            providers: providers,
            agentsShown: agentsShown,
            now: .now
        )
        let defaultIDs = Set(defaultActiveAgentIDs(in: pool))
        var results: [DesktopWidgetChoice] = []
        var seen: Set<String> = []

        for row in pool where seen.insert(row.id).inserted {
            let hasSpend = row.calls > 0 || row.tokens.total > 0
            let spendText: String? = hasSpend
                ? (Currency.sorted(row.cost).isEmpty ? "\(compact(row.tokens.total)) tokens" : "\(desktopWidgetCost(row.cost)) · \(compact(row.tokens.total)) tokens")
                : nil
            let subtitleParts = [row.planNote, spendText].compactMap { $0 }
            let fallbackKind = row.isPlan ? L("Coding plan") : L("Coding agent")
            results.append(
                DesktopWidgetChoice(
                    id: row.id,
                    title: row.title,
                    subtitle: subtitleParts.isEmpty ? fallbackKind : subtitleParts.joined(separator: " · "),
                    logo: row.logo,
                    badge: row.isPlan ? L("Plan") : L("Agent"),
                    defaultActive: defaultIDs.contains(row.id)
                )
            )
        }

        for id in selectedIDs where (id.hasPrefix("agent:") || id.hasPrefix("plan:")) && seen.insert(id).inserted {
            let isPlan = id.hasPrefix("plan:")
            let slug = String(id.dropFirst((isPlan ? "plan:" : "agent:").count))
            results.append(
                DesktopWidgetChoice(
                    id: id,
                    title: slug,
                    subtitle: L("Saved selection"),
                    logo: Logos.provider(id: slug, name: slug),
                    badge: isPlan ? L("Plan") : L("Agent"),
                    defaultActive: false
                )
            )
        }

        let effectiveOrder = mergedOrder(primary: order, allIDs: preferredDefaultAgentIDs + results.map(\.id))
        return sortedItems(results, by: effectiveOrder)
    }

    static func availableVendorChoices(
        limits: [Limit] = [],
        balances: [Limit] = [],
        usage: UsageReport?,
        providers: [Provider],
        info: Info? = nil,
        selectedIDs: [String] = [],
        order: [String] = []
    ) -> [DesktopWidgetChoice] {
        let pool = buildVendorPool(
            limits: limits,
            balances: balances,
            usage: usage,
            providers: providers,
            info: info
        )
        let defaultIDs = Set(defaultActiveVendorIDs(in: pool))
        var results: [DesktopWidgetChoice] = []
        var seen: Set<String> = []

        for vendor in pool where seen.insert(vendor.id).inserted {
            var subtitleParts: [String] = []
            if vendor.calls > 0 || vendor.tokens.total > 0 {
                if !Currency.sorted(vendor.cost).isEmpty {
                    subtitleParts.append(desktopWidgetCost(vendor.cost))
                }
                subtitleParts.append("\(compact(vendor.tokens.total)) tokens")
            }
            if let balanceText = panelBalance(vendor.balance) {
                subtitleParts.append(L("Bal \(balanceText)"))
            }
            if subtitleParts.isEmpty {
                subtitleParts.append(L("No calls yet"))
            }
            results.append(
                DesktopWidgetChoice(
                    id: vendor.id,
                    title: vendor.title,
                    subtitle: subtitleParts.joined(separator: " · "),
                    logo: vendor.logo,
                    badge: nil,
                    defaultActive: defaultIDs.contains(vendor.id)
                )
            )
        }

        for id in selectedIDs where id.hasPrefix("vendor:") && seen.insert(id).inserted {
            let fallback = vendorRowNamedByID(id, providers: providers)
            results.append(
                DesktopWidgetChoice(
                    id: fallback.id,
                    title: fallback.title,
                    subtitle: L("Saved selection"),
                    logo: fallback.logo,
                    badge: nil,
                    defaultActive: false
                )
            )
        }

        return sortedItems(results, by: order)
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
                    calls: model.calls,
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
                subModels: spend.map(subModels) ?? [],
                spend: spend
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
                subModels: subModels(spend),
                spend: spend
            ))
        }

        for agent in agentsShown where !agent.hidden && includedIDs.insert("agent:" + agent.name).inserted {
            rows.append(DesktopWidgetAgentRow(id: "agent:" + agent.name, title: agent.title, logo: agent.logo, isPlan: false))
        }

        return rows
    }

    private static func providerIDNamed(in modelId: String) -> String? {
        let idParts = modelId.split(separator: "/", maxSplits: 1).map(String.init)
        return idParts.count > 1 ? idParts[0] : nil
    }

    private static func buildVendorPool(
        limits: [Limit],
        balances: [Limit],
        usage: UsageReport?,
        providers: [Provider],
        info: Info?
    ) -> [DesktopWidgetVendorRow] {
        if let info, info.models.isEmpty, providers.isEmpty, balances.isEmpty {
            return []
        }

        let planNames = Set(limits.filter(\.isPlan).map(\.name))
        let balanceLimitByName = Dictionary(balances.map { ($0.name, $0) }, uniquingKeysWith: { first, _ in first })

        var modelsByVendor: [String: [String: DesktopWidgetSubModel]] = [:]
        for model in usage?.models ?? [] where model.calls > model.errors {
            let providerID = (model.provider?.isEmpty == false ? model.provider : nil)
                ?? providerIDNamed(in: model.name)
                ?? ""
            guard !providerID.isEmpty, !planNames.contains(providerID) else { continue }
            var vendorModels = modelsByVendor[providerID] ?? [:]
            let displayName = bareModel(model.name, provider: providerID)
            if var existing = vendorModels[model.name] {
                var mergedCost = existing.cost
                for (currency, amount) in model.cost ?? [:] { mergedCost[currency, default: 0] += amount }
                existing = DesktopWidgetSubModel(
                    id: existing.id,
                    name: existing.name,
                    calls: existing.calls + model.calls,
                    tokens: existing.tokens + model.tokens.total,
                    cost: mergedCost
                )
                vendorModels[model.name] = existing
            } else {
                vendorModels[model.name] = DesktopWidgetSubModel(
                    id: model.name,
                    name: displayName,
                    calls: model.calls,
                    tokens: model.tokens.total,
                    cost: model.cost ?? [:]
                )
            }
            modelsByVendor[providerID] = vendorModels
        }

        var providerGroupByID: [String: UsageReport.Group] = [:]
        for group in usage?.providers ?? [] where group.calls > group.errors && !group.name.isEmpty && !planNames.contains(group.name) {
            providerGroupByID[group.name] = group
        }

        var orderedVendorIDs: [String] = []
        var seenVendorIDs: Set<String> = []
        func includeVendor(_ id: String) {
            guard !id.isEmpty, !planNames.contains(id), seenVendorIDs.insert(id).inserted else { return }
            orderedVendorIDs.append(id)
        }

        for provider in providers {
            includeVendor(provider.id)
        }
        for balance in balances where balance.balance != nil || balance.error != nil {
            includeVendor(balance.name)
        }
        for group in usage?.providers ?? [] where group.calls > group.errors {
            includeVendor(group.name)
        }
        for vendorID in modelsByVendor.keys.sorted() {
            includeVendor(vendorID)
        }

        return orderedVendorIDs.map { providerID in
            let configured = providers.first { $0.id == providerID }
            let balanceLimit = balanceLimitByName[providerID]
            let title = configured?.displayName ?? balanceLimit?.title ?? providerID
            let logo = configured.flatMap(Logos.provider)
                ?? balanceLimit?.logo(providers)
                ?? Logos.provider(id: providerID, name: title)

            let sortedModels = Array((modelsByVendor[providerID] ?? [:]).values).sorted { left, right in
                if left.tokens != right.tokens {
                    return left.tokens > right.tokens
                }
                if left.calls != right.calls {
                    return left.calls > right.calls
                }
                return Spend.rank(cost: left.cost, tokens: left.tokens, name: left.id)
                    < Spend.rank(cost: right.cost, tokens: right.tokens, name: right.id)
            }
            let topModels = Array(sortedModels.prefix(DesktopWidgetVendorRow.maxTopModels))

            var calls = providerGroupByID[providerID]?.calls ?? 0
            var tokens = providerGroupByID[providerID]?.tokens ?? Tokens()
            var cost = providerGroupByID[providerID]?.cost ?? [:]
            if calls == 0 && !sortedModels.isEmpty {
                calls = sortedModels.reduce(0) { $0 + $1.calls }
                let totalTokens = sortedModels.reduce(0) { $0 + $1.tokens }
                tokens = Tokens(in: totalTokens, out: 0, cacheRead: 0, cacheWrite: 0)
                for model in sortedModels {
                    for (currency, amount) in model.cost { cost[currency, default: 0] += amount }
                }
            }

            return DesktopWidgetVendorRow(
                id: "vendor:" + providerID,
                providerId: providerID,
                title: title,
                logo: logo,
                calls: calls,
                tokens: tokens,
                cost: cost,
                balance: balanceLimit?.balance,
                balanceError: balanceLimit?.error,
                topModels: topModels
            )
        }
    }
}
