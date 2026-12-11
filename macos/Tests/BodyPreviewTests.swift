import Foundation
import Testing
@testable import Loom

/// Bodies recorded from real providers through Loom (Fixtures/bodies), read as conversations.
private func body(_ name: String) throws -> String {
    let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appending(path: "Fixtures/bodies/\(name)")
    return try String(contentsOf: file, encoding: .utf8)
}

private func roles(_ preview: BodyPreview?) -> [String] { preview?.turns.map(\.role) ?? [] }

private func answer(_ preview: BodyPreview?) -> [BodyPreview.Part] { preview?.turns.last?.parts ?? [] }

private let weatherInTokyo = BodyPreview.Part.toolCall(name: "get_weather", arguments: "{\n  \"city\": \"Tokyo\"\n}")

@Test func chatRequest() throws {
    let preview = BodyPreview.request(try body("chat-request.json"), over: .chat)
    #expect(roles(preview) == ["system", "user", "assistant", "tool", "assistant", "user"])
    #expect(preview?.toolCount == 1)
    #expect(preview?.turns[0].parts == [.text("You are a concise assistant.\nAnswer in one short sentence.")])
    #expect(preview?.turns[2].parts == [.toolCall(name: "get_weather", arguments: "{\n  \"city\": \"Paris\"\n}")])
    #expect(preview?.turns[3].parts == [.toolResult("{\"temp_c\":18,\"sky\":\"cloudy\"}")])
    #expect(preview?.turns[5].parts == [.text("And Tokyo? Use the tool.")])
}

@Test func chatStreams() throws {
    let deepseek = BodyPreview.response(try body("chat-deepseek-stream.txt"), over: .chat)
    #expect(answer(deepseek) == [weatherInTokyo])
    #expect(deepseek?.finish == "tool_calls")

    let gemini = BodyPreview.response(try body("chat-gemini-stream.txt"), over: .chat)
    #expect(answer(gemini) == [weatherInTokyo])

    let geminiText = BodyPreview.response(try body("chat-gemini-text-stream.txt"), over: .chat)
    #expect(answer(geminiText) == [.text("请帮我列出这个代码库的核心目录结构。")])
    #expect(geminiText?.finish == "stop")
}

@Test func chatWholeResponse() throws {
    let preview = BodyPreview.response(try body("chat-gemini.json"), over: .chat)
    #expect(roles(preview) == ["assistant"])
    #expect(answer(preview) == [weatherInTokyo])
    #expect(preview?.finish == "tool_calls")
}

@Test func responsesRequest() throws {
    let preview = BodyPreview.request(try body("responses-request.json"), over: .responses)
    #expect(roles(preview) == ["system", "user", "assistant", "tool", "assistant", "user", "assistant", "tool"])
    #expect(preview?.turns[1].parts == [.text("What's the weather in Paris?")])
    #expect(preview?.turns[6].parts == [weatherInTokyo])
    #expect(preview?.turns[7].parts == [.toolResult("{\"temp_c\":24,\"sky\":\"sunny\"}")])
}

@Test func responsesStreams() throws {
    let gpt = BodyPreview.response(try body("responses-gpt-text-stream.txt"), over: .responses)
    #expect(answer(gpt) == [.text("Paris is cloudy at 18°C;\nTokyo is sunny and 6°C warmer at 24°C.")])
    #expect(gpt?.finish == "completed")

    let deepseek = BodyPreview.response(try body("responses-deepseek-stream.txt"), over: .responses)
    #expect(answer(deepseek) == [.reasoning("Tool call needed for Tokyo."), weatherInTokyo])
}

@Test func responsesWholeResponse() throws {
    let preview = BodyPreview.response(try body("responses-gpt.json"), over: .responses)
    #expect(answer(preview) == [weatherInTokyo])
}

@Test func anthropicRequest() throws {
    let preview = BodyPreview.request(try body("anthropic-request.json"), over: .anthropic)
    #expect(roles(preview) == ["system", "user", "assistant", "user", "assistant", "user", "assistant", "user"])
    #expect(preview?.turns[2].parts == [.text("Let me check."), .toolCall(name: "get_weather", arguments: "{\n  \"city\": \"Paris\"\n}")])
    #expect(preview?.turns[7].parts == [.toolResult("{\"temp_c\":24,\"sky\":\"sunny\"}")])
}

@Test func anthropicStreams() throws {
    let haiku = BodyPreview.response(try body("anthropic-haiku-text-stream.txt"), over: .anthropic)
    #expect(answer(haiku).count == 1)
    #expect(answer(haiku).first.map { if case .text(let text) = $0 { text.hasPrefix("Paris: 18°C and cloudy.\nTokyo") } else { false } } == true)
    #expect(haiku?.finish == "end_turn")

    let deepseek = BodyPreview.response(try body("anthropic-deepseek-stream.txt"), over: .anthropic)
    #expect(answer(deepseek).count == 2)
    #expect(answer(deepseek).last == weatherInTokyo)
    #expect(deepseek?.finish == "tool_use")
}

@Test func anthropicWholeResponse() throws {
    let preview = BodyPreview.response(try body("anthropic-haiku.json"), over: .anthropic)
    #expect(answer(preview) == [weatherInTokyo])
    #expect(preview?.finish == "tool_use")
}

@Test func unreadableBodiesHaveNoPreview() throws {
    #expect(BodyPreview.response(try body("anthropic-error.json"), over: .anthropic) == nil)
    let request = try body("chat-request.json")
    #expect(BodyPreview.request(String(request.prefix(request.count / 2)), over: .chat) == nil)
    #expect(BodyPreview.request(request, over: .systemone) == nil)
}

@Test func aStreamCutShortKeepsWhatCameBeforeTheCut() throws {
    let stream = try body("responses-gpt-text-stream.txt")
    let lastText = try #require(stream.range(of: "response.output_text.done", options: .backwards))
    let cutStream = String(stream[..<lastText.lowerBound]) + String(repeating: " ", count: RecordedBody.limitBytes)
    let preview = BodyPreview.response(cutStream, over: .responses)
    #expect(answer(preview) == [.text("Paris is cloudy at 18°C;\nTokyo is sunny and 6°C warmer at 24°C.")])
    #expect(preview?.isCut == true)
}
