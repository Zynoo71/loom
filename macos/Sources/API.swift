import Foundation

// These types mirror the gateway's JSON answers (doc/api.md): their stored properties are its JSON keys.

/// The gateway's answer to GET /.
struct Info: Decodable {
    struct API: Decodable, Hashable { let method: String, path: String; let kinds: [ModelKind]?; let `protocol`: Proto? }
    /// apis holds the paths of the endpoints the model can be used over, as the gateway decides.
    struct Model: Decodable, Hashable { let id: String, kind: ModelKind, apis: [String] }
    let version: String
    let base_url: String
    let mcp_url: String?
    let apis: [API]
    let models: [Model]

    func serves(_ model: Model, _ proto: Proto) -> Bool {
        apis.contains { $0.protocol == proto && model.apis.contains($0.path) }
    }

    func mcpURL(for model: Model) -> String? {
        guard let mcp_url, let mcpPath = URL(string: mcp_url)?.path, model.apis.contains(mcpPath) else { return nil }
        return mcp_url
    }
}

struct Figures: Decodable, Equatable, Sendable {
    let calls: Int, errors: Int, `in`: Int, out: Int, cache_read: Int, reasoning: Int, unpriced: Int
    let cache_write: Int?
    let cost: [String: Double]?

    var tokens: Tokens { Tokens(in: `in`, out: out, cacheRead: cache_read, cacheWrite: cache_write ?? 0) }

    func merging(_ other: Figures) -> Figures {
        var combinedCost = cost ?? [:]
        for (currency, amount) in other.cost ?? [:] { combinedCost[currency, default: 0] += amount }
        let combinedCacheWrite = (cache_write ?? 0) + (other.cache_write ?? 0)
        return Figures(
            calls: calls + other.calls,
            errors: errors + other.errors,
            in: `in` + other.in,
            out: out + other.out,
            cache_read: cache_read + other.cache_read,
            reasoning: reasoning + other.reasoning,
            unpriced: unpriced + other.unpriced,
            cache_write: (cache_write != nil || other.cache_write != nil) ? combinedCacheWrite : nil,
            cost: combinedCost.isEmpty ? nil : combinedCost
        )
    }
}

/// The gateway's answer to GET /usage.
struct UsageReport: Decodable, Equatable, Sendable {
    struct Group: Decodable, Identifiable, Equatable, Sendable {
        let name: String
        let provider: String?
        let agent: String? // a client's, when it is a known agent (GET /agents' name)
        let logo: String?  // that agent's bundled logo
        let calls: Int, errors: Int, `in`: Int, out: Int
        let cache_read: Int?, cache_write: Int?, reasoning: Int?, unpriced: Int?
        let cost: [String: Double]?
        let models: [Group]?    // a direct agent's, the dearest first
        let series: [Figures]?  // a direct agent's, in the report's series' hours or days
        var hours: [[Figures]]? = nil
        var grid: [[Figures]]? = nil
        var id: String { name }
        var tokens: Tokens { Tokens(in: `in`, out: out, cacheRead: cache_read ?? 0, cacheWrite: cache_write ?? 0) }
        var cacheHitShare: Double? { tokens.cacheHitShare }
    }
    struct Point: Decodable, Identifiable, Equatable, Sendable {
        let time: String
        let calls: Int, `in`: Int, out: Int
        let cost: [String: Double]?
        var id: String { time }
    }
    let period: String
    let since: String
    let bucket: String // hour or day
    let totals: Figures
    let models: [Group]
    let providers: [Group]
    let clients: [Group]? // by the program that called (store.Client)
    let direct: [Group]? // by agent: what the agents called their own services for, not through Loom
    let series: [Point]
    let hours: [[Figures]]? // 7d and 30d: by weekday, Monday first, then by hour of the day
    var grid: [[Figures]]? = nil

    /// Through Loom and directly to the agents' own services together.
    var allTotals: Figures {
        var calls = totals.calls, errors = totals.errors, input = totals.in, output = totals.out
        var cacheRead = totals.cache_read, cacheWrite = totals.cache_write ?? 0
        var reasoning = totals.reasoning, unpriced = totals.unpriced
        var cost = totals.cost ?? [:]
        for agent in direct ?? [] {
            calls += agent.calls; errors += agent.errors; input += agent.in; output += agent.out
            cacheRead += agent.cache_read ?? 0; cacheWrite += agent.cache_write ?? 0
            reasoning += agent.reasoning ?? 0; unpriced += agent.unpriced ?? 0
            for (currency, amount) in agent.cost ?? [:] { cost[currency, default: 0] += amount }
        }
        return Figures(calls: calls, errors: errors, in: input, out: output, cache_read: cacheRead, reasoning: reasoning,
                       unpriced: unpriced, cache_write: cacheWrite, cost: cost.isEmpty ? nil : cost)
    }

    /// Through Loom and directly to the agents' own services together.
    var allSeries: [Point] {
        series.enumerated().map { index, point in
            var calls = point.calls, input = point.in, output = point.out, cost = point.cost ?? [:]
            for agent in direct ?? [] {
                guard let agentSeries = agent.series, index < agentSeries.count else { continue }
                let agentFigures = agentSeries[index]
                calls += agentFigures.calls; input += agentFigures.in; output += agentFigures.out
                for (currency, amount) in agentFigures.cost ?? [:] { cost[currency, default: 0] += amount }
            }
            return Point(time: point.time, calls: calls, in: input, out: output, cost: cost.isEmpty ? nil : cost)
        }
    }

    var allHours: [[Figures]]? {
        Self.mergeMatrices(base: hours, direct: direct ?? [], pick: \.hours)
    }

    var allGrid: [[Figures]]? {
        Self.mergeMatrices(base: grid, direct: direct ?? [], pick: \.grid)
    }

    private static func mergeMatrices(
        base: [[Figures]]?,
        direct: [Group],
        pick: (Group) -> [[Figures]]?
    ) -> [[Figures]]? {
        guard var merged = base, !merged.isEmpty else { return nil }
        for agent in direct {
            guard let matrix = pick(agent) else { continue }
            for row in 0..<min(merged.count, matrix.count) {
                for col in 0..<min(merged[row].count, matrix[row].count) {
                    merged[row][col] = merged[row][col].merging(matrix[row][col])
                }
            }
        }
        return merged
    }
}

/// A call as GET /calls lists it; GET /calls/{id} adds its bodies.
struct Call: Decodable, Identifiable {
    struct Tokens: Decodable { let `in`: Int, out: Int, cache_read: Int, cache_write: Int, reasoning: Int } // in leaves the cache out
    let id: Int
    let time: String
    let model: String
    let provider: String
    let upstream_model: String?
    let from: String, to: String
    let stream: Bool
    let status: Int
    let ms: Int
    let ttfb_ms: Int?
    let usage: Tokens
    let cost: Double
    let currency: String
    let priced: Bool
    let error: String?
    let task: String?
    let notice: String?
    let key_env: String?
    let client: String?, client_logo: String?, user_agent: String?
    let req_body: String?
    let resp_body: String?
}

struct CallList: Decodable {
    let calls: [Call]
    let total: Int? // how many calls the gateway keeps
}

struct LimitsReply: Decodable {
    let limits: [Limit]
    let balances: [Limit]? // kind "balance": what is left on a provider's account
    let reading: Bool?

    /// The gateway answers /limits?wait=1 once the reading under way ends, and /limits?fresh=1 after reading anew;
    /// nil when it is not reading and no fresh reading is asked for.
    func again(fresh: Bool = false) async throws -> LimitsReply? {
        guard reading == true || fresh else { return nil }
        return try await API.get(fresh ? "/limits?fresh=1" : "/limits?wait=1", as: LimitsReply.self)
    }
}

/// An entry of GET /limits: an agent's plan or a provider's with its windows, or a provider's balance.
struct Limit: Decodable, Identifiable, Equatable {
    enum Kind: String, Decodable, Equatable { case agent, plan, balance }

    let name: String, kind: Kind, title: String
    let logo: String? // an agent's bundled logo
    let plan: String?
    let windows: [LimitWindow]
    let balance: Balance?
    let error: String?
    let checked_at: String?
    var id: String { kind.rawValue + ":" + name }

    var isPlan: Bool { kind == .plan }

    func logo(_ providers: [Provider]) -> String? {
        if kind == .agent { return logo }
        return providers.first { $0.id == name }.flatMap(Logos.provider)
    }
}

struct Balance: Decodable, Hashable {
    let currency: String
    let amount: Double
    let parts: [Part]? // what it is made of: topped up and granted, cash and vouchers

    struct Part: Decodable, Hashable {
        let name: String
        let amount: Double
    }

    /// Dreamina counts in credits, which are no money.
    var isInCredits: Bool { currency == Currency.credits }

    var figure: (symbol: String?, amount: String) { isInCredits ? (nil, Int(amount.rounded()).formatted()) : moneyParts(currency, amount) }
}

/// GET and PUT /config/recording: whether calls' bodies are recorded, and for how many days they are kept.
struct Recording: Codable, Equatable {
    var on: Bool
    var days: Int
}

/// An agent of GET /config/agents.
struct AgentShown: Decodable, Identifiable, Equatable, Sendable {
    struct List: Decodable, Sendable { let agents: [AgentShown] }
    let name: String, title: String, logo: String
    var hidden: Bool
    var id: String { name }
}

struct LimitWindow: Decodable, Hashable {
    let minutes: Int
    let monthly: Bool?
    let used: Double
    let resets_at: String?
    var group: String? = nil // the models it is for, when a plan has limits for each (Antigravity)
    var paused: Bool? = nil
}

struct Health: Decodable {
    let providers: [Provider]
}

/// A provider of GET /healthz.
struct Provider: Decodable, Identifiable, Equatable {
    struct Key: Decodable, Equatable { let env: String?; let note: String?; let source: String; let hint: String?; let cooling: Bool? }
    let id: String
    let name: String?
    let title: String? // its name as the gateway settles it: its own, else its preset's site's (Kimi Global), else its id
    let icon: String?
    let logo: String? // its vendor's bundled logo, known by its preset or host; its icon, when it has one, goes first
    let provider: String? // its preset
    let protocols: [Proto]?
    let serves: [Proto]? // what callers reach it over: what it speaks, and responses over chat (provider.Serves)
    let bases: [String: String]?
    let models: Int?
    let keys: [Key]?
    let cli_missing: Bool?
    let last_ok: String?
    let last_fail: String?
    let last_error: String?
    let calls_24h: Int?
    let errors_24h: Int?
    let ttfb_ms: Int?, out_per_s: Double? // medians over its successful streamed calls of 24 hours

    var displayName: String { title ?? name ?? id }
}

extension Provider {
    init(knownOnlyByID id: String) {
        self.init(id: id, name: nil, title: nil, icon: nil, logo: nil, provider: nil, protocols: nil, serves: nil, bases: nil, models: nil,
                  keys: nil, cli_missing: nil, last_ok: nil, last_fail: nil, last_error: nil, calls_24h: nil, errors_24h: nil,
                  ttfb_ms: nil, out_per_s: nil)
    }
}

struct Activity: Decodable {
    let seq: Int, inflight: Int, started: Int
}

/// The gateway's answer to POST /config/test: one request's result, or for the Dreamina CLI its status.
struct TestReply: Decodable {
    struct Result: Decodable { let `protocol`: String, status: Int, took_ms: Int, detail: String }
    let results: [Result]?
    let note: String?
    let cli: CLIStatus?
}

struct CLIStatus: Decodable {
    var tool: String? = nil // the CLI that answered: dreamina, or jimeng-novel in its place
    let logged_in: Bool?
    let credits: Int?
    let login: String?
    let error: String?
    let version: String?
    let latest: String?
    let notes: String?
    let update: String?
    let checked_at: String?
}

struct FetchedModel: Decodable, Hashable { let id: String; let upstream: String?; let kind: String? }

/// An agent of GET /agents.
struct Agent: Decodable, Identifiable {
    let name: String, title: String, `protocol`: Proto
    let logo: String? // its bundled logo
    let restart: Bool
    let direct: Bool?
    let loom: Bool
    let model: String
    let alias_slots: [String]? // the model aliases it pins, each to a Loom model (Claude Code's opus, sonnet …)
    let aliases: [String: String]?
    let own: String?
    let can_restore: Bool?
    let lists: Bool?  // Loom's models are listed in its /model, not switched to (pi, Grok)
    let listed: Int?  // how many of them it lists now
    var id: String { name }
}

struct APIError: LocalizedError {
    let status: Int
    let message: String
    var problems: [String] = [] // why a configuration was not saved
    var errorDescription: String? { message }
}

enum API {
    /// Above the 60 s the gateway's long polls wait at most.
    private static let requestTimeoutSeconds: TimeInterval = 90

    static func get<T: Decodable & Sendable>(_ path: String, as: T.Type) async throws -> T {
        let data = try await send("GET", path)
        return try await Task.detached(priority: .userInitiated) {
            try JSONDecoder().decode(T.self, from: data)
        }.value
    }

    @discardableResult
    static func send(_ method: String, _ path: String, json: String? = nil) async throws -> Data {
        var request = URLRequest(url: URL(string: path, relativeTo: await Gateway.shared.base)!)
        request.httpMethod = method
        request.timeoutInterval = requestTimeoutSeconds
        if method != "GET" {
            // The gateway's CSRF guard asks writes for these headers (doc/api.md).
            request.setValue("1", forHTTPHeaderField: "X-Loom-UI")
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = Data((json ?? "{}").utf8)
        }
        let (data, response) = try await URLSession.shared.data(for: request)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            struct Refusal: Decodable { struct Reason: Decodable { let message: String }; let error: Reason?; let problems: [String]? }
            let refusal = try? JSONDecoder().decode(Refusal.self, from: data)
            throw APIError(status: status, message: refusal?.error?.message ?? HTTPURLResponse.localizedString(forStatusCode: status),
                           problems: refusal?.problems ?? [])
        }
        return data
    }

    /// fields must hold plain values (strings, numbers, booleans, string maps, arrays of strings): anything else crashes.
    static func body(_ fields: [String: Any]) -> String {
        String(decoding: try! JSONSerialization.data(withJSONObject: fields), as: UTF8.self)
    }
}

extension Agent: Equatable {
    static func == (a: Agent, b: Agent) -> Bool { a.name == b.name && a.model == b.model && a.loom == b.loom && a.aliases == b.aliases }
}
