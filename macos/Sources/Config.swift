import Foundation

/// The gateway's answer to GET /config. config is providers.json in its own order, so a save changes only what the
/// form changes. Decoding an answer also sets Presets.tiles and ModelKind.words, where the pages read them.
struct ConfigState {
    struct KeyState: Decodable, Equatable { let source: String; let hint: String? }

    static func revealKey(_ env: String) async throws -> String {
        struct Reply: Decodable { let value: String }
        let encoded = env.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? env
        return try await API.get("/config/keys/" + encoded, as: Reply.self).value
    }

    var version: String
    var path: String
    var config: JSON // .null when the file is not valid JSON
    var keys: [String: KeyState]
    var presets: [String: [String: String]]
    var icons: [String]
    var warnings: [String]

    var providers: [JSON] { config["providers"]?.array ?? [] }

    /// On the main actor, where the pages read the tiles and kind words that decoding sets.
    @MainActor static func load() async throws -> ConfigState {
        try ConfigState(try await API.send("GET", "/config"))
    }

    init(_ data: Data) throws {
        struct KindWords: Decodable { let kind: String, words: [String] }
        struct Rest: Decodable {
            let version: String, path: String
            let keys: [String: KeyState]?
            let presets: [String: [String: String]]?
            let icons: [String]?
            let warnings: [String]?
            let tiles: [Presets.Tile]?
            let kind_words: [KindWords]?
        }
        let rest = try JSONDecoder().decode(Rest.self, from: data)
        let whole = try JSON(parsing: String(decoding: data, as: UTF8.self))
        (version, path, config, keys) = (rest.version, rest.path, whole["config"] ?? .null, rest.keys ?? [:])
        (presets, icons, warnings) = (rest.presets ?? [:], rest.icons ?? [], rest.warnings ?? [])
        Presets.tiles = rest.tiles ?? []
        let wordsByKind = (rest.kind_words ?? []).compactMap { entry in ModelKind(rawValue: entry.kind).map { ($0, entry.words) } }
        ModelKind.words = Dictionary(wordsByKind, uniquingKeysWith: { first, _ in first })
    }

    /// PUT /config writes the whole of providers.json; the version sent back catches a file changed elsewhere (409).
    /// With rename, a provider's id has changed in config, and the gateway has the rest follow: its calls, and the
    /// agents using its models.
    func save(_ config: JSON, rename: (from: String, to: String)? = nil) async throws {
        let renameMember = rename.map { ", \"rename\": {\"from\": \(JSON.quote($0.from)), \"to\": \(JSON.quote($0.to))}" } ?? ""
        try await API.send("PUT", "/config", json: "{\"version\": \(JSON.quote(version)), \"config\": \(config.text)\(renameMember)}")
    }

    static func renaming(_ config: JSON, from: String, to: String) -> JSON {
        let renamed = { (model: String) in model.hasPrefix(from + "/") ? to + model.dropFirst(from.count) : model }
        var updated = config
        if case .object(let aliases)? = updated["aliases"] {
            updated["aliases"] = .object(aliases.map { name, target in (name, alias(models(of: target).map(renamed))) })
        }
        if case .object(let prices)? = updated["prices"] {
            updated["prices"] = .object(prices.map { model, price in (renamed(model), price) })
        }
        return updated
    }

    /// The provider's models go from the aliases, an alias with none left with them; and the prices naming them, which
    /// would name nothing: the gateway refuses those.
    static func removing(_ config: JSON, provider id: String) -> JSON {
        let isOfProvider = { (model: String) in model.hasPrefix(id + "/") }
        var updated = config
        updated["providers"] = .array((updated["providers"]?.array ?? []).filter { $0.id != id })
        if case .object(let aliases)? = updated["aliases"] {
            updated["aliases"] = .object(aliases.compactMap { name, target in
                let remainingModels = models(of: target).filter { !isOfProvider($0) }
                return remainingModels.isEmpty ? nil : (name, alias(remainingModels))
            })
        }
        if case .object(let prices)? = updated["prices"] { updated["prices"] = .object(prices.filter { !isOfProvider($0.0) }) }
        return updated
    }

    /// An alias that names no other provider's models is removed with the provider.
    func aliases(of id: String) -> [(alias: String, models: [String], namesNoOtherProvider: Bool)] {
        guard case .object(let aliases)? = config["aliases"] else { return [] }
        return aliases.compactMap { name, target in
            let allModels = Self.models(of: target), providerModels = allModels.filter { $0.hasPrefix(id + "/") }
            return providerModels.isEmpty ? nil : (name, providerModels, providerModels.count == allModels.count)
        }
    }

    func prices(of id: String) -> [String] {
        guard case .object(let prices)? = config["prices"] else { return [] }
        return prices.map(\.0).filter { $0.hasPrefix(id + "/") }
    }

    func with(providers: [JSON]) -> JSON {
        var updated = config
        if case .null = updated { updated = .object([]) }
        updated["providers"] = .array(providers)
        return updated
    }
}

/// These read a provider of providers.json.
extension JSON {
    func nonEmptyString(_ key: String) -> String? { self[key]?.string.flatMap { $0.isEmpty ? nil : $0 } }
    var id: String { nonEmptyString("id") ?? "" }
    var preset: String? { nonEmptyString("preset") }

    /// key_env is a list of names or {env, note}, or one name in older files.
    var keyVars: [(env: String, note: String)] {
        let entries = self["key_env"]?.array ?? (self["key_env"].map { [$0] } ?? [])
        return entries.compactMap { entry in
            if let env = entry.string { return (env, "") }
            if let env = entry.nonEmptyString("env") { return (env, entry.nonEmptyString("note") ?? "") }
            return nil
        }
    }

    /// A model is a name, or {id, upstream, kind}.
    var modelList: [(id: String, upstream: String, kind: String)] {
        (self["models"]?.array ?? []).compactMap { entry in
            if let id = entry.string { return (id, "", "") }
            guard let id = entry.nonEmptyString("id") else { return nil }
            return (id, entry.nonEmptyString("upstream") ?? "", entry.nonEmptyString("kind") ?? "")
        }
    }
}

enum ProviderNames {
    static func suggestId(_ name: String, taken: [String]) -> String {
        var base = name.lowercased().replacing(/[^a-z0-9._-]+/, with: "-")
        base = base.replacing(/^[^a-z0-9]+|-+$/, with: "")
        if base.isEmpty { base = "provider" }
        if base == "group" { base = "group-1" }
        var id = base, suffix = 2
        while taken.contains(id) { id = "\(base)-\(suffix)"; suffix += 1 }
        return id
    }

    static func keyEnv(_ id: String) -> String {
        id.uppercased().replacing(/[^A-Z0-9]+/, with: "_") + "_API_KEY"
    }
}
