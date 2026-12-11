import Foundation

private typealias Turn = BodyPreview.Turn
private typealias Part = BodyPreview.Part

private struct StreamedBlock {
    var kind: String
    var name = ""
    var text = ""
}

private func index(_ json: JSON?) -> Int? { json?.number.flatMap { Int($0) } }

private func joinedText(_ content: JSON?) -> String {
    if let text = content?.string { return text }
    return (content?.array ?? []).compactMap { $0["text"]?.string }.joined(separator: "\n")
}

private func contentParts(_ content: JSON?, textTypes: Set<String>) -> [Part] {
    if let text = content?.string { return text.isEmpty ? [] : [.text(text)] }
    return (content?.array ?? []).map { part in
        let type = part["type"]?.string ?? "?"
        return textTypes.contains(type) ? .text(part["text"]?.string ?? part["refusal"]?.string ?? "") : .placeholder(type)
    }
}

struct ChatReader: BodyReader {
    func request(_ body: JSON) -> BodyPreview? {
        guard let messages = body["messages"]?.array else { return nil }
        return BodyPreview(turns: messages.map(turn), toolCount: body["tools"]?.array?.count ?? 0)
    }

    func response(_ body: JSON) -> BodyPreview? {
        guard let choice = body["choices"]?.array?.first, let message = choice["message"] else { return nil }
        return BodyPreview(turns: [turn(message)], finish: choice["finish_reason"]?.string)
    }

    func stream(_ events: [JSON]) -> BodyPreview? {
        var reasoning = "", text = "", finish: String?
        var calls: [StreamedBlock] = []
        for event in events {
            guard let choice = event["choices"]?.array?.first, let delta = choice["delta"] else { continue }
            reasoning += Self.reasoning(in: delta)
            text += delta["content"]?.string ?? ""
            for call in delta["tool_calls"]?.array ?? [] {
                let slot = index(call["index"]) ?? calls.count
                while calls.count <= slot { calls.append(StreamedBlock(kind: "function")) }
                calls[slot].name += call["function"]?["name"]?.string ?? ""
                calls[slot].text += call["function"]?["arguments"]?.string ?? ""
            }
            finish = choice["finish_reason"]?.string ?? finish
        }
        var parts: [Part] = []
        if !reasoning.isEmpty { parts.append(.reasoning(reasoning)) }
        if !text.isEmpty { parts.append(.text(text)) }
        parts += calls.map { .toolCall(name: $0.name, arguments: JSON.indented($0.text)) }
        return BodyPreview(turns: [Turn(role: "assistant", parts: parts)], finish: finish)
    }

    private static let reasoningFieldsOfLoomAndDeepSeekThenOpenRouter = ["reasoning_content", "reasoning"]

    private static func reasoning(in message: JSON) -> String {
        reasoningFieldsOfLoomAndDeepSeekThenOpenRouter.lazy.compactMap { message[$0]?.string }.first ?? ""
    }

    private func turn(_ message: JSON) -> Turn {
        let role = message["role"]?.string ?? "?"
        var parts: [Part] = []
        let reasoning = Self.reasoning(in: message)
        if !reasoning.isEmpty { parts.append(.reasoning(reasoning)) }
        if role == "tool" {
            parts.append(.toolResult(joinedText(message["content"])))
        } else {
            parts += contentParts(message["content"], textTypes: ["text"])
        }
        for call in message["tool_calls"]?.array ?? [] {
            parts.append(.toolCall(name: call["function"]?["name"]?.string ?? "?",
                                   arguments: JSON.indented(call["function"]?["arguments"]?.string ?? "")))
        }
        return Turn(role: role, parts: parts)
    }
}

struct ResponsesReader: BodyReader {
    private static let textTypes: Set<String> = ["input_text", "output_text", "text", "refusal"]

    func request(_ body: JSON) -> BodyPreview? {
        var turns: [Turn] = []
        if let instructions = body["instructions"]?.string { turns.append(Turn(role: "system", parts: [.text(instructions)])) }
        if let input = body["input"]?.string {
            turns.append(Turn(role: "user", parts: [.text(input)]))
        } else if let items = body["input"]?.array {
            turns += items.map(turn)
        } else {
            return nil
        }
        return BodyPreview(turns: turns, toolCount: body["tools"]?.array?.count ?? 0)
    }

    func response(_ body: JSON) -> BodyPreview? {
        guard let output = body["output"]?.array else { return nil }
        return BodyPreview(turns: [Turn(role: "assistant", parts: output.flatMap(parts))], finish: Self.finish(of: body))
    }

    func stream(_ events: [JSON]) -> BodyPreview? {
        var blocks: [Int: StreamedBlock] = [:]
        var finish: String?
        for event in events {
            let type = event["type"]?.string ?? ""
            if let slot = index(event["output_index"]) {
                if type == "response.output_item.added", let item = event["item"] {
                    blocks[slot] = StreamedBlock(kind: item["type"]?.string ?? "?", name: item["name"]?.string ?? "")
                } else if type.hasSuffix(".delta"), let delta = event["delta"]?.string {
                    blocks[slot]?.text += delta
                }
            }
            if let response = event["response"], ["response.completed", "response.incomplete", "response.failed"].contains(type) {
                finish = Self.finish(of: response)
            }
        }
        let parts = blocks.sorted { $0.key < $1.key }.compactMap { Self.part(of: $0.value) }
        return BodyPreview(turns: [Turn(role: "assistant", parts: parts)], finish: finish)
    }

    private static func finish(of response: JSON) -> String? {
        response["incomplete_details"]?["reason"]?.string ?? response["status"]?.string
    }

    private static func part(of block: StreamedBlock) -> Part? {
        switch block.kind {
        case "message": block.text.isEmpty ? nil : .text(block.text)
        case "reasoning": block.text.isEmpty ? nil : .reasoning(block.text)
        case "function_call": .toolCall(name: block.name, arguments: JSON.indented(block.text))
        default: .placeholder(block.kind)
        }
    }

    private func turn(_ item: JSON) -> Turn {
        switch item["type"]?.string {
        case "function_call": Turn(role: "assistant", parts: parts(item))
        case "function_call_output": Turn(role: "tool", parts: [.toolResult(joinedText(item["output"]))])
        case "reasoning": Turn(role: "assistant", parts: parts(item))
        default: Turn(role: item["role"]?.string ?? "?", parts: parts(item))
        }
    }

    private func parts(_ item: JSON) -> [Part] {
        switch item["type"]?.string {
        case "function_call":
            return [.toolCall(name: item["name"]?.string ?? "?", arguments: JSON.indented(item["arguments"]?.string ?? ""))]
        case "reasoning":
            let text = [joinedText(item["summary"]), joinedText(item["content"])].filter { !$0.isEmpty }.joined(separator: "\n")
            return text.isEmpty ? [] : [.reasoning(text)]
        case "message", nil:
            return contentParts(item["content"], textTypes: Self.textTypes)
        case let type?:
            return [.placeholder(type)]
        }
    }
}

struct AnthropicReader: BodyReader {
    func request(_ body: JSON) -> BodyPreview? {
        guard let messages = body["messages"]?.array else { return nil }
        var turns: [Turn] = []
        if body["system"] != nil { turns.append(Turn(role: "system", parts: parts(body["system"]))) }
        turns += messages.map { Turn(role: $0["role"]?.string ?? "?", parts: parts($0["content"])) }
        return BodyPreview(turns: turns, toolCount: body["tools"]?.array?.count ?? 0)
    }

    func response(_ body: JSON) -> BodyPreview? {
        guard body["content"] != nil else { return nil }
        return BodyPreview(turns: [Turn(role: "assistant", parts: parts(body["content"]))], finish: body["stop_reason"]?.string)
    }

    func stream(_ events: [JSON]) -> BodyPreview? {
        var blocks: [Int: StreamedBlock] = [:]
        var finish: String?
        for event in events {
            switch event["type"]?.string {
            case "content_block_start":
                guard let slot = index(event["index"]), let block = event["content_block"] else { continue }
                blocks[slot] = StreamedBlock(kind: block["type"]?.string ?? "?", name: block["name"]?.string ?? "",
                                             text: block["text"]?.string ?? block["thinking"]?.string ?? "")
            case "content_block_delta":
                guard let slot = index(event["index"]), let delta = event["delta"] else { continue }
                blocks[slot]?.text += delta["text"]?.string ?? delta["thinking"]?.string ?? delta["partial_json"]?.string ?? ""
            case "message_delta":
                finish = event["delta"]?["stop_reason"]?.string ?? finish
            default:
                continue
            }
        }
        let parts = blocks.sorted { $0.key < $1.key }.compactMap { Self.part(of: $0.value) }
        return BodyPreview(turns: [Turn(role: "assistant", parts: parts)], finish: finish)
    }

    private static func part(of block: StreamedBlock) -> Part? {
        switch block.kind {
        case "text": block.text.isEmpty ? nil : .text(block.text)
        case "thinking": block.text.isEmpty ? nil : .reasoning(block.text)
        case "tool_use", "server_tool_use": .toolCall(name: block.name, arguments: JSON.indented(block.text.isEmpty ? "{}" : block.text))
        default: .placeholder(block.kind)
        }
    }

    private func parts(_ content: JSON?) -> [Part] {
        if let text = content?.string { return [.text(text)] }
        return (content?.array ?? []).map { block in
            switch block["type"]?.string {
            case "text": .text(block["text"]?.string ?? "")
            case "thinking": .reasoning(block["thinking"]?.string ?? "")
            case "tool_use", "server_tool_use": .toolCall(name: block["name"]?.string ?? "?", arguments: block["input"]?.text ?? "{}")
            case "tool_result": .toolResult(joinedText(block["content"]))
            case let type: .placeholder(type ?? "?")
            }
        }
    }
}
