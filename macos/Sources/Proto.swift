import Foundation

/// Proto mirrors Go's provider.Protocol, which a test pins it against: a protocol new to Loom is a case in both.
enum Proto: String, CaseIterable, Decodable {
    case chat, responses, anthropic, ark, images, dreamina, systemone, decisions

    /// The providers.json field that holds its base URL; for the Dreamina CLI, its command.
    var field: String { self == .dreamina ? "cli" : rawValue }

    var format: APIFormat {
        switch self {
        case .chat, .responses, .ark, .images, .decisions: .openai
        case .anthropic: .anthropic
        case .systemone: .typesafe
        case .dreamina: .cli
        }
    }

    var carriesTextModels: Bool { self == .chat || self == .responses || self == .anthropic }

    /// Mirrors provider.Protocol.Kinds.
    var kinds: [ModelKind] {
        switch self {
        case .chat, .responses, .anthropic: [.text]
        case .images: [.image]
        case .ark, .dreamina: [.image, .video]
        case .systemone: [.decision]
        case .decisions: [.decision, .text] // OpenAI decides with a model under the name it chats under (gpt-6-luna)
        }
    }

    /// POST /config/test can check a provider over it: one request over a text protocol or a decision format, or
    /// whether a CLI is logged in.
    var testable: Bool { carriesTextModels || kinds.contains(.decision) || self == .dreamina }

    /// A relay speaks it alongside its format's other protocols, so a provider of your own gets it with its format's
    /// base URL. Ark's task API and OpenAI's decisions are their makers' own: a relay that has them says so in
    /// providers.json.
    var relayed: Bool { self != .ark && self != .decisions }

    var title: String {
        switch self {
        case .chat: "OpenAI Chat Completions"
        case .responses: "OpenAI Responses"
        case .anthropic: "Anthropic Messages"
        case .ark: "Volcengine Ark"
        case .images: "OpenAI Images"
        case .dreamina: "Dreamina CLI"
        case .systemone: "TypeSafe"
        case .decisions: "OpenAI Decisions"
        }
    }
}

/// Each API format has a base URL of its own: OpenAI's endpoints are served at one and differ only by path; a CLI's
/// "base" is its command.
enum APIFormat: String, CaseIterable, Identifiable {
    case openai, anthropic, typesafe, cli
    var id: String { rawValue }
    var label: String {
        switch self {
        case .openai: "OpenAI"
        case .anthropic: "Anthropic"
        case .typesafe: "TypeSafe"
        case .cli: "CLI"
        }
    }
    var protos: [Proto] { Proto.allCases.filter { $0.format == self } }
    /// The formats the provider editor asks a base URL for.
    static let urls: [APIFormat] = [.openai, .anthropic, .typesafe]
}

/// ModelKind mirrors Go's provider.Kind.
enum ModelKind: String, CaseIterable, Decodable {
    case text, image, video, decision

    /// What a model's name has in it to be of a kind, as provider.GuessKind reads it: GET /config's kind_words, set
    /// on the main actor each time it loads.
    nonisolated(unsafe) static var words: [ModelKind: [String]] = [:]

    /// An alias can name several models of this kind, tried in turn. An image or video job submitted may already be
    /// charged, so an alias names only one of those (provider.checkAlias).
    var triedInTurn: Bool { self == .text || self == .decision }

    var label: String {
        switch self {
        case .text: L("text")
        case .image: L("image")
        case .video: L("video")
        case .decision: L("decision")
        }
    }
}
