import Foundation

/// Presets are the add-provider tiles as GET /config gives them (from the gateway's vendors). A vendor that sells
/// subscriptions apart from its API (coding plans, Ark's Agent Plan) has them on its tile as plans: each is a preset
/// of its own, so the API and a plan can both be added, each with its key.
enum Presets {
    struct Plan: Hashable, Decodable {
        let preset: String, label: String, name: String
        let models: [String]? // the ones its vendor documents for coding tools
        let note: String? // what to know before adding it: a key it shares with the API, say
        // resource names what fills in its template base URLs (resource in providers.json), where they are fixed but
        // for it (Cloudflare's account, Azure's resource).
        let resource: String?
        let token: Bool? // its key is what the vendor calls an API token (Cloudflare's), and the form says so
    }

    struct Tile: Hashable, Identifiable, Decodable {
        enum Group: String, CaseIterable, Decodable { case official, relay, local }
        let id: String // its first plan's preset
        let name: String
        let sub: String?
        let group: Group
        let logo: String?
        let plans: [Plan] // one, the vendor's API, for a vendor without plans
        var hasPlans: Bool { plans.count > 1 }
    }

    /// A vendor's global site is its preset with this suffix (moonshot-global); the others are China's.
    static let global = "-global"

    /// GET /config's tiles in its order, set on the main actor each time it loads; none before it first does.
    nonisolated(unsafe) static var tiles: [Tile] = []

    static func vendor(_ preset: String) -> String { preset.hasSuffix(global) ? String(preset.dropLast(global.count)) : preset }

    /// The plan a preset (or its global site) is, and the tile that plan is on.
    static func plan(_ preset: String) -> (Plan, Tile)? {
        let vendorPreset = vendor(preset)
        for tile in tiles {
            if let plan = tile.plans.first(where: { $0.preset == vendorPreset }) { return (plan, tile) }
        }
        return nil
    }

    static func logo(_ preset: String?) -> String? { plan(preset ?? "")?.1.logo }

    /// It reads as Kimi, Kimi Global or Kimi Code.
    static func siteName(_ preset: String) -> String {
        guard let (plan, _) = plan(preset) else { return preset }
        return plan.name + (preset.hasSuffix(global) ? " Global" : "")
    }

    /// A provider left unnamed in providers.json (its name is then its id) borrows its preset's name. GET /healthz
    /// has the same as the provider's title.
    static func displayName(id: String, name: String?, preset: String?) -> String {
        if let name, !name.isEmpty, name != id { return name }
        let presetOrID = preset ?? id
        return plan(presetOrID) != nil ? siteName(presetOrID) : (name ?? id)
    }

    /// It reads as "OpenAI chat, responses · Anthropic · TypeSafe": only a format of several protocols (OpenAI's)
    /// names those spoken.
    static func protocolsText(_ speaks: [Proto]) -> String {
        return APIFormat.allCases.compactMap { format in
            let spoken = speaks.filter { $0.format == format }
            if spoken.isEmpty { return nil }
            return format.protos.count > 1 ? format.label + " " + spoken.map(\.rawValue).joined(separator: ", ") : format.label
        }.joined(separator: " · ")
    }

    /// A preset's template base URL has a part each account has its own (Azure's resource name).
    static func isTemplate(_ base: String) -> Bool { base.contains(placeholder) }
    static let placeholder = "<resource>"

    static func filled(_ base: String, _ resource: String) -> String {
        resource.isEmpty ? base : base.replacingOccurrences(of: placeholder, with: resource)
    }

    static func host(of savedField: (String) -> String?, preset: [String: String]) -> String {
        let cliFirst = Proto.allCases.filter { $0.format == .cli } + Proto.allCases.filter { $0.format != .cli }
        for proto in cliFirst {
            guard let base = savedField(proto.field) ?? preset[proto.rawValue], !isTemplate(base) else { continue }
            return proto.format == .cli ? base + " CLI" : URL(string: base)?.host() ?? base
        }
        return ""
    }
}
