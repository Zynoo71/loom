import Foundation

/// ProviderForm is what the provider editor asks of one provider, worked out from what it speaks. The editor draws it
/// and knows no vendor: where a vendor differs from what its protocols say, its plan says so (Presets.Plan), not the
/// editor.
struct ProviderForm {
    enum Connection: Equatable {
        case urls([APIFormat]) // base URLs, the preset's as placeholders
        case account(String) // an account's id (Cloudflare's), the preset's URLs fixed but for it
        case cli // a command run on this machine, signed in on its own (Dreamina)
    }

    let connection: Connection
    /// The key is what the vendor calls an API token.
    let token: Bool
    /// A new provider starts with a key to fill in; one run on this machine (Ollama) needs none.
    let asksKey: Bool
    let kinds: [ModelKind]
    private let protocolsWithKnownBase: Set<Proto>
    /// What it can speak: a base URL typed for a format reaches that format's protocols among these.
    let speaks: Set<Proto>
    /// The Test button checks it over a protocol it speaks as saved; a CLI's status is checked in its card instead.
    var testable: Bool { connection != .cli && protocolsWithKnownBase.contains(where: \.testable) }

    /// A provider of your own (preset "") can speak every format, and of each the protocols relays speak (Proto.relayed).
    init(preset: String, bases: [String: String], saved: (String) -> String?) {
        protocolsWithKnownBase = Set(Proto.allCases.filter { bases[$0.rawValue] != nil || saved($0.field) != nil })
        let speaks = preset.isEmpty
            ? protocolsWithKnownBase.union(APIFormat.urls.flatMap(\.protos).filter(\.relayed))
            : protocolsWithKnownBase
        self.speaks = speaks
        let (plan, tile) = (Presets.plan(preset)?.0, Presets.plan(preset)?.1)
        if speaks.contains(where: { $0.format == .cli }) {
            connection = .cli
        } else if let label = plan?.resource, bases.values.contains(where: Presets.isTemplate) {
            connection = .account(label)
        } else {
            connection = .urls(APIFormat.urls.filter { !speaks.isDisjoint(with: $0.protos) })
        }
        token = plan?.token == true
        asksKey = tile?.group != .local
        kinds = ModelKind.allCases.filter { kind in speaks.contains { $0.kinds.contains(kind) } }
    }

    /// The kind a model left without one has, as provider.kindOf settles it; nil where it must be said. OpenAI
    /// decides with its text models' names, so only TypeSafe's format lets a model's name say it is a decision one
    /// (ModelKind.words, as provider.GuessKind).
    func autoKind(_ model: String, typed: Set<APIFormat>) -> ModelKind? {
        let spokenNow = protocolsWithKnownBase.union(speaks.intersection(typed.flatMap(\.protos)))
        let decisionWords = ModelKind.words[.decision] ?? []
        let nameSaysDecision = decisionWords.contains(where: model.lowercased().contains)
        if spokenNow.contains(.systemone) && nameSaysDecision { return .decision }
        if spokenNow.contains(where: \.carriesTextModels) { return .text }
        let speaksDecisions = spokenNow.contains { $0.kinds.contains(.decision) }
        let speaksImages = spokenNow.contains { $0.kinds.contains(.image) }
        return speaksDecisions && !speaksImages ? .decision : nil
    }
}
