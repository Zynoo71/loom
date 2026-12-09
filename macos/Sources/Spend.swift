import Foundation

/// Where some of a period's calls went: an agent calling its own service, or a provider through Loom.
struct Spend: Identifiable, Equatable {
    let id: String // the same as its plan's Limit.id, the agent's or the provider's
    let name: String
    let logo: String?
    let group: UsageReport.Group
    let models: [UsageReport.Group]
    let help: String

    /// Sorting by it puts the dearest first: by the cost in the first currency there is one in (dollars before yuan),
    /// what has no price after, by its tokens; then by name.
    static func rank(cost: [String: Double]?, tokens: Int, name: String) -> (Int, Double, String) {
        guard let (currency, amount) = Currency.sorted(cost).first else { return (Int.max, -Double(tokens), name) }
        return (Currency.order.firstIndex(of: currency) ?? Currency.order.count, -amount, name)
    }

    static func all(_ report: UsageReport?, providers configured: [Provider], logo: (String) -> String?) -> [Spend] {
        let help = { (group: UsageReport.Group, models: [UsageReport.Group], source: String) -> String in
            var lines = [group.tokens.kinds]
            if !models.isEmpty {
                lines.append("")
                lines.append(contentsOf: models.map { model in
                    "\(bareModel(model.name, provider: model.provider))   \(compact(model.tokens.total)) tokens · \(panelCents(model.cost))"
                })
            }
            lines.append("")
            lines.append(source)
            return lines.joined(separator: "\n")
        }
        let rank = { (group: UsageReport.Group) in Spend.rank(cost: group.cost, tokens: group.tokens.total, name: group.name) }
        let agents = (report?.direct ?? []).filter { $0.calls > 0 }.map { agent in
            let models = agent.models ?? []
            return Spend(
                id: "agent:" + (agent.agent ?? agent.name),
                name: agent.name,
                logo: agent.logo,
                group: agent,
                models: models,
                help: help(agent, models, L("Called directly, not through Loom, from the agent's own logs, at list price"))
            )
        }
        let providers = (report?.providers ?? []).filter(\.hasSpent).map { provider in
            let configuredProvider = configured.first { $0.id == provider.name }
            let models = (report?.models ?? []).filter { ($0.provider ?? "") == provider.name && $0.hasSpent }.sorted { rank($0) < rank($1) }
            return Spend(
                id: "plan:" + provider.name,
                name: configuredProvider?.displayName ?? (provider.name.isEmpty ? L("No provider") : provider.name),
                logo: logo(provider.name),
                group: provider,
                models: models,
                help: help(provider, models, L("Through Loom"))
            )
        }
        return (agents + providers).sorted { rank($0.group) < rank($1.group) }
    }
}

private extension UsageReport.Group {
    /// One whose every call failed spent nothing.
    var hasSpent: Bool { calls > errors }
}
