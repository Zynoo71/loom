import Foundation

struct BodyPreview: Equatable {
    struct Turn: Equatable {
        let role: String
        var parts: [Part]
    }

    enum Part: Equatable {
        case text(String)
        case reasoning(String)
        case toolCall(name: String, arguments: String)
        case toolResult(String)
        case placeholder(String)
    }

    var turns: [Turn] = []
    var toolCount = 0
    var finish: String?
    var isCut = false

    static func request(_ raw: String, over proto: Proto) -> BodyPreview? {
        guard let reader = proto.bodyReader, let body = try? JSON(parsing: raw) else { return nil }
        return reader.request(body).flatMap(\.nonEmpty)
    }

    static func response(_ raw: String, over proto: Proto) -> BodyPreview? {
        guard let reader = proto.bodyReader else { return nil }
        var preview: BodyPreview?
        if ServerSentEvents.looksLikeStream(raw) {
            preview = reader.stream(ServerSentEvents.jsonData(in: raw))
        } else if let body = try? JSON(parsing: raw), (body["error"] ?? .null) == .null {
            preview = reader.response(body)
        }
        preview?.isCut = RecordedBody.isCut(raw)
        return preview.flatMap(\.nonEmpty)
    }

    private var nonEmpty: BodyPreview? { turns.contains { !$0.parts.isEmpty } ? self : nil }
}

protocol BodyReader {
    func request(_ body: JSON) -> BodyPreview?
    func response(_ body: JSON) -> BodyPreview?
    func stream(_ events: [JSON]) -> BodyPreview?
}

extension Proto {
    var bodyReader: BodyReader? {
        switch self {
        case .chat: ChatReader()
        case .responses: ResponsesReader()
        case .anthropic: AnthropicReader()
        case .ark, .images, .dreamina, .systemone, .decisions: nil
        }
    }
}

enum ServerSentEvents {
    static func looksLikeStream(_ raw: String) -> Bool {
        let head = raw.drop { $0.isWhitespace }
        return head.hasPrefix("data:") || head.hasPrefix("event:") || head.hasPrefix(":")
    }

    static func jsonData(in raw: String) -> [JSON] {
        var events: [JSON] = []
        var dataLines: [Substring] = []
        func endEvent() {
            if !dataLines.isEmpty, let data = try? JSON(parsing: dataLines.joined(separator: "\n")) { events.append(data) }
            dataLines = []
        }
        for line in raw.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline) {
            if line.isEmpty { endEvent() } else if line.hasPrefix("data:") { dataLines.append(line.dropFirst(5)) }
        }
        endEvent()
        return events
    }
}

extension JSON {
    var number: String? { if case .number(let number) = self { number } else { nil } }

    static func indented(_ text: String) -> String {
        (try? JSON(parsing: text))?.text ?? text
    }
}
