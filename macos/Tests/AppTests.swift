import AppKit
import Foundation
import Observation
import QuartzCore
import SwiftUI
import Testing
@testable import Loom

// Logos.swift names every SVG in internal/logos, and its rules pick only logos that exist.
@Test func logosAgreeWithTheFiles() throws {
    let logosDirectory = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appending(path: "../../internal/logos")
    let files = try FileManager.default.contentsOfDirectory(atPath: logosDirectory.path).filter { $0.hasSuffix(".svg") }.map { String($0.dropLast(4)) }
    #expect(Set(files) == Set(Logos.names.keys))
    #expect(Logos.tile.isSubset(of: Set(files)))
    for (logo, _) in Logos.providerRules.list + Logos.modelRules.list { #expect(files.contains(logo), "a rule picks \(logo)") }
}

// providers.json is written back as it was read: members in order, numbers as written, strings escaped.
@Test func jsonKeepsItsOrder() throws {
    let text = #"{"providers": [{"id": "z", "name": "Zed \"Q\"", "prices": {"m": {"in": 0.50, "out": 1e-3}}, "models": ["a", {"id": "b", "kind": "image"}]}], "aliases": {}}"#
    var json = try JSON(parsing: text)
    #expect(json.text == """
    {
      "providers": [
        {
          "id": "z",
          "name": "Zed \\"Q\\"",
          "prices": {
            "m": {
              "in": 0.50,
              "out": 1e-3
            }
          },
          "models": [
            "a",
            {
              "id": "b",
              "kind": "image"
            }
          ]
        }
      ],
      "aliases": {}
    }
    """)
    #expect(try JSON(parsing: json.text) == json)
    json["aliases"] = nil
    json["defaults"] = .object([("text", .string("z/a"))])
    #expect(json.text.contains("\"providers\"") && !json.text.contains("aliases") && json.text.hasSuffix("\"defaults\": {\n    \"text\": \"z/a\"\n  }\n}"))
    let reordered = try JSON(parsing: #"{"chat": "u", "icon": "x", "id": "p", "name": "P"}"#).moving(["id", "name", "icon"])
    #expect(reordered.text.replacing(/\s/, with: "") == #"{"id":"p","name":"P","icon":"x","chat":"u"}"#)
    #expect(throws: JSON.ParseError.self) { try JSON(parsing: "{\"a\": }") }
    #expect(try JSON(parsing: #""é😀""#) == .string("é😀"))
}

@Test func providerFields() throws {
    let provider = try JSON(parsing: #"{"id": "k", "key_env": ["K", {"env": "K_2", "note": "spare"}], "models": ["m1", {"id": "m2", "upstream": "u2", "kind": "video"}]}"#)
    #expect(provider.keyVars.map(\.env) == ["K", "K_2"] && provider.keyVars[1].note == "spare")
    #expect(provider.modelList.map(\.id) == ["m1", "m2"] && provider.modelList[1].upstream == "u2" && provider.modelList[1].kind == "video")
    #expect(try JSON(parsing: #"{"key_env": "OLD"}"#).keyVars.map(\.env) == ["OLD"])
}

@Test func names() {
    #expect(vendors)
    #expect(ProviderNames.suggestId("Kimi Code!", taken: []) == "kimi-code")
    #expect(ProviderNames.suggestId("deepseek", taken: ["deepseek", "deepseek-2"]) == "deepseek-3")
    #expect(ProviderNames.suggestId("group", taken: []) == "group-1")
    #expect(ProviderNames.suggestId("—", taken: []) == "provider")
    #expect(ProviderNames.keyEnv("kimi-code") == "KIMI_CODE_API_KEY")
    #expect(Presets.siteName("moonshot-global") == "Kimi Global")
    #expect(Presets.siteName("kimi-code") == "Kimi Code")
    #expect(Presets.displayName(id: "deepseek", name: "deepseek", preset: "deepseek") == "DeepSeek")
    #expect(Presets.displayName(id: "relay", name: "Custom relay", preset: nil) == "Custom relay")
}

// A list finds the row under the pointer from its rows' heights: a heading or a line is no row, and nothing is past
// either end.
@Test func rowMapFindsRows() {
    var map = RowMap<Int>()
    let dayHeadHeight: CGFloat = 32
    map.add(nil, height: dayHeadHeight)
    map.add(nil, height: 1)
    map.add(1, height: 40)
    map.add(nil, height: 1)
    map.add(2, height: 40)
    #expect(map.height == 114)
    #expect(map.row(at: -1) == nil)
    #expect(map.row(at: 10) == nil)
    #expect(map.row(at: 32.5) == nil)
    #expect(map.row(at: 33) == 1)
    #expect(map.row(at: 72.9) == 1)
    #expect(map.row(at: 73.5) == nil)
    #expect(map.row(at: 74) == 2)
    #expect(map.row(at: 114) == nil)
    #expect(map.frame(of: 2)?.top == 74)
    #expect(map.frame(of: 2)?.height == 40)
    #expect(map.frame(of: 3) == nil)
}

// The editor asks each provider for what it speaks: the base URLs of its formats, or its account, or its CLI; its
// models' kinds, and the kind a model left without one has, as the gateway settles it.
@Test func providerForm() {
    #expect(vendors)
    let none: (String) -> String? = { _ in nil }
    let cloudflareBase = "https://api.cloudflare.com/client/v4/accounts/<resource>/ai"
    let typesafe = ProviderForm(preset: "typesafe", bases: ["systemone": "https://api.typesafe.ai"], saved: none)
    #expect(typesafe.connection == .urls([.typesafe]) && typesafe.kinds == [.decision])
    #expect(typesafe.autoKind("jev-latest", typed: []) == .decision && typesafe.asksKey)
    let ollama = ProviderForm(preset: "ollama", bases: ["chat": "o", "responses": "o", "systemone": "o"], saved: none)
    #expect(ollama.connection == .urls([.openai, .typesafe]) && !ollama.asksKey)
    let gemini = ProviderForm(preset: "gemini", bases: ["chat": "g"], saved: none)
    #expect(gemini.connection == .urls([.openai]) && gemini.kinds == [.text] && !gemini.token)
    #expect(ProviderForm(preset: "gemini", bases: ["chat": "g"], saved: { $0 == "anthropic" ? "a" : nil }).connection == .urls([.openai, .anthropic]))
    #expect(ProviderForm(preset: "deepseek", bases: ["chat": "d", "responses": "d", "anthropic": "a"], saved: none).connection == .urls([.openai, .anthropic]))

    let cloudflare = ProviderForm(preset: "cloudflare", bases: ["chat": cloudflareBase + "/v1", "systemone": cloudflareBase], saved: none)
    #expect(cloudflare.connection == .account("Account ID") && cloudflare.token && cloudflare.kinds == [.text, .decision])
    #expect(cloudflare.autoKind("@cf/cloudflare/clef", typed: []) == .decision && cloudflare.autoKind("@cf/meta/llama", typed: []) == .text)
    #expect(ProviderForm(preset: "azure", bases: ["chat": "https://<resource>.openai.azure.com/openai/v1", "anthropic": "a"], saved: none).connection == .account("Resource name"))

    let dreamina = ProviderForm(preset: "dreamina", bases: ["dreamina": "dreamina"], saved: none)
    #expect(dreamina.connection == .cli && dreamina.kinds == [.image, .video] && dreamina.autoKind("seedream", typed: []) == nil)
    // The Test button checks what it speaks as saved, a CLI aside; one of your own only once a base URL is saved.
    #expect(typesafe.testable && gemini.testable && !dreamina.testable && !ProviderForm(preset: "", bases: [:], saved: none).testable)

    let own = ProviderForm(preset: "", bases: [:], saved: none)
    #expect(own.connection == .urls([.openai, .anthropic, .typesafe]) && own.kinds == [.text, .image, .decision] && own.asksKey)
    #expect(own.autoKind("m", typed: []) == nil && own.autoKind("m", typed: [.openai]) == .text && own.autoKind("m", typed: [.typesafe]) == .decision)
    #expect(own.autoKind("typesafe/jev-1.13", typed: [.openai, .typesafe]) == .decision)
    // A relay's OpenAI base speaks chat and the rest, but not OpenAI's decisions: a jev it relays over chat is text.
    #expect(!own.speaks.contains(.decisions) && !own.speaks.contains(.ark) && own.autoKind("typesafe/jev-1.13", typed: [.openai]) == .text)
}

// Proto is Go's provider.Protocol: the same protocols, by name; and what the app says of them comes from it.
@Test func protocols() throws {
    let protocolSource = try String(contentsOf: URL(fileURLWithPath: #filePath).deletingLastPathComponent().appending(path: "../../internal/provider/protocol.go"), encoding: .utf8)
    let names = protocolSource.matches(of: /\s+\w+\s+Protocol = "(\w+)"/).map { String($0.1) }
    #expect(Set(names) == Set(Proto.allCases.map(\.rawValue)))
    #expect(Proto.dreamina.field == "cli" && Proto.chat.field == "chat")
    #expect(APIFormat.openai.protos == [.chat, .responses, .ark, .images, .decisions])
    #expect(Presets.protocolsText([.chat, .responses, .anthropic, .systemone]) == "OpenAI chat, responses · Anthropic · TypeSafe")
    #expect(Presets.protocolsText([.dreamina]) == "CLI")
    #expect(Presets.host(of: { $0 == "cli" ? "dreamina" : nil }, preset: [:]) == "dreamina CLI")
    #expect(Presets.host(of: { _ in nil }, preset: ["anthropic": "https://a.example/anthropic", "chat": "https://api.example/v1"]) == "api.example")
    #expect(Presets.host(of: { _ in nil }, preset: ["chat": "https://<resource>.x/v1", "anthropic": "https://b.example"]) == "b.example")
}

/// Decoding GET /config as the gateway gives it (Fixtures/config.json, written by Go's TestAppFixtures) sets the
/// tiles and kind words these tests use.
let vendors: Bool = {
    let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appending(path: "Fixtures/config.json")
    _ = try! ConfigState(Data(contentsOf: file))
    return true
}()

// GET /config's tiles and kind words reach Presets and ModelKind as the gateway orders them; GET /healthz names each
// provider and its vendor's logo.
// The Connect page shows what GET / says a model can use: its endpoints, and a snippet per protocol among them.
@Test func connectFollowsTheGateway() throws {
    let info = try JSONDecoder().decode(Info.self, from: Data("""
    {"version": "t", "base_url": "http://l/v1", "apis": [{"method": "GET", "path": "/v1/models"},
      {"method": "POST", "path": "/v1/chat/completions", "kinds": ["text"], "protocol": "chat"},
      {"method": "POST", "path": "/v1/decisions", "kinds": ["decision", "text"], "protocol": "decisions"}],
     "models": [{"id": "openai/gpt-6-luna", "kind": "text", "apis": ["/v1/models", "/v1/chat/completions", "/v1/decisions"]},
      {"id": "relay/gpt", "kind": "text", "apis": ["/v1/models", "/v1/chat/completions"]}]}
    """.utf8))
    let (luna, relay) = (info.models[0], info.models[1])
    #expect(info.serves(luna, .decisions) && info.serves(luna, .chat) && !info.serves(luna, .responses))
    #expect(!info.serves(relay, .decisions))
    #expect(Snippets.for(luna, base: info.base_url, mcpURL: info.mcpURL(for: luna), key: "k", serves: info.serves).map(\.0).contains("Decisions"))
}

// A model the gateway says is reached only through /mcp connects over MCP: its snippets register Loom at mcp_url,
// with the key only when Loom has one.
@Test func mediaModelsConnectOverMCP() throws {
    let info = try JSONDecoder().decode(Info.self, from: Data("""
    {"version": "t", "base_url": "http://l/v1", "mcp_url": "http://l/mcp",
     "apis": [{"method": "GET", "path": "/v1/models"}, {"method": "POST", "path": "/mcp", "kinds": ["image", "video"]}],
     "models": [{"id": "dm/v", "kind": "video", "apis": ["/mcp"]}, {"id": "relay/gpt", "kind": "text", "apis": ["/v1/models"]}]}
    """.utf8))
    let (video, text) = (info.models[0], info.models[1])
    #expect(info.mcpURL(for: video) == "http://l/mcp" && info.mcpURL(for: text) == nil)
    let snippets = Snippets.for(video, base: info.base_url, mcpURL: info.mcpURL(for: video), key: "", serves: info.serves)
    #expect(snippets.map(\.0) == ["Claude Code", "Codex", "JSON"])
    #expect(snippets[0].1 == "claude mcp add --transport http loom http://l/mcp")
    #expect(!snippets.contains { $0.1.contains("Authorization") })
    let withKey = Snippets.for(video, base: info.base_url, mcpURL: info.mcpURL(for: video), key: "k", serves: info.serves)
    #expect(withKey[0].1.contains("--header \"Authorization: Bearer k\"") && withKey[1].1.contains("tool_timeout_sec = 300"))
}

@Test func snippetsHighlightPreservesHashInsideStrings() {
    let sample = "# Generate\ncurl http://127.0.0.1:8488/v1 -H \"Authorization: Bearer my#secret\""
    let highlighted = Snippets.highlight(sample)
    let commentRun = highlighted.runs.first { String(highlighted[$0.range].characters) == "# Generate" }
    let secretRun = highlighted.runs.first { String(highlighted[$0.range].characters).contains("my#secret") }
    #expect(commentRun?.foregroundColor == Ink.codeComment)
    #expect(secretRun?.foregroundColor == Ink.codeString)
}

@Test func vendorsFromTheGateway() throws {
    #expect(vendors)
    func tile(_ id: String) -> Presets.Tile? { Presets.tiles.first { $0.id == id } }
    #expect(Presets.tiles.prefix(2).map(\.id) == ["deepseek", "moonshot"] && Presets.tiles.last?.id == "dreamina")
    #expect(tile("moonshot")?.hasPlans == true && tile("moonshot")?.plans[1].models == ["kimi-for-coding"] && tile("gemini")?.sub == "Google AI Studio")
    #expect(tile("azure")?.group == .official && tile("openrouter")?.group == .relay && tile("ollama")?.group == .local)
    #expect(Presets.logo("moonshot-global") == "kimi" && Presets.logo("dreamina") == "jimeng" && Presets.logo(nil) == nil)
    #expect(Presets.plan("cloudflare")?.0.token == true && Presets.plan("azure")?.0.resource == "Resource name")
    #expect(ModelKind.words[.decision] == ["clef", "gemini-decision", "jev-"] && ModelKind.words[.video]?.contains("veo-") == true)

    let health = try JSONDecoder().decode(Health.self, from: Data("""
    {"providers": [{"id": "kimi", "title": "Kimi Global", "provider": "moonshot-global", "logo": "kimi"},
                   {"id": "relay", "name": "My relay", "icon": "icons/r.png"}]}
    """.utf8))
    #expect(health.providers.map(\.displayName) == ["Kimi Global", "My relay"])
    #expect(health.providers.map(Logos.provider) == ["kimi", "icons/r.png"])
}

/// An agent's logo is the gateway's (GET /agents, /limits' agents, /usage's clients that are agents); a plan's or a
/// balance's is its provider's.
@Test func agentLogos() throws {
    let agents = try JSONDecoder().decode(AgentsView.AgentList.self, from: Data("""
    {"agents": [{"name": "claude-code", "title": "Claude Code", "logo": "claudecode", "protocol": "anthropic", "restart": true, "loom": false, "model": ""}]}
    """.utf8)).agents
    #expect(agents.map(\.logo) == ["claudecode"])

    let providers = try JSONDecoder().decode([Provider].self, from: Data(#"[{"id": "kimi", "provider": "kimi"}]"#.utf8))
    let limits = try JSONDecoder().decode([Limit].self, from: Data("""
    [{"name": "codex", "kind": "agent", "title": "Codex", "logo": "codex", "windows": []},
     {"name": "kimi", "kind": "plan", "title": "Kimi", "windows": []}]
    """.utf8))
    #expect(limits.map { $0.logo(providers) } == ["codex", "kimi"])

    let groups = try JSONDecoder().decode([UsageReport.Group].self, from: Data("""
    [{"name": "Grok", "agent": "grok", "logo": "grok", "calls": 2, "errors": 0, "in": 1, "out": 1},
     {"name": "curl", "calls": 1, "errors": 0, "in": 1, "out": 1}]
    """.utf8))
    #expect(groups.map(\.logo) == ["grok", nil])
}

// A provider renamed in the editor takes its models' names in the aliases and prices with it, and only its own.
@Test func renamingCarriesAliasesAndPrices() throws {
    let config = try JSON(parsing: #"{"providers": [], "aliases": {"sol": "custom/gpt-sol", "x": "customer/m", "two": {"models": ["customer/m", "custom/gpt-sol"]}}, "prices": {"custom/gpt-sol": {"in": 1}, "customer/m": {"in": 2}}}"#)
    let renamed = ConfigState.renaming(config, from: "custom", to: "oaipro")
    #expect(renamed["aliases"]?["sol"]?.string == "oaipro/gpt-sol")
    #expect(renamed["aliases"]?["x"]?.string == "customer/m")
    #expect(ConfigState.models(of: renamed["aliases"]!["two"]!) == ["customer/m", "oaipro/gpt-sol"])
    #expect(renamed["prices"]?["oaipro/gpt-sol"] != nil && renamed["prices"]?["custom/gpt-sol"] == nil && renamed["prices"]?["customer/m"] != nil)
}

// A provider deleted in the editor takes its models from the aliases with it, and the aliases and prices naming them
// alone, and only those.
@Test func removingTakesItsAliasesAndPrices() throws {
    let config = try JSON(parsing: #"{"providers": [{"id": "custom"}, {"id": "customer"}], "aliases": {"sol": "custom/gpt-sol", "x": "customer/m", "two": {"models": ["custom/gpt-sol", "customer/m"]}, "its": {"models": ["custom/a", "custom/b"]}}, "prices": {"custom/gpt-sol": {"in": 1}, "customer/m": {"in": 2}}}"#)
    let remaining = ConfigState.removing(config, provider: "custom")
    #expect(remaining["providers"]?.array?.map(\.id) == ["customer"])
    #expect(remaining["aliases"]?["sol"] == nil && remaining["aliases"]?["x"]?.string == "customer/m")
    #expect(remaining["aliases"]?["two"]?.string == "customer/m" && remaining["aliases"]?["its"] == nil) // an alias with one model left is written as its name
    #expect(remaining["prices"]?["custom/gpt-sol"] == nil && remaining["prices"]?["customer/m"] != nil)
}

// An alias names one model by its name, several as {"models": […]}, in the order they are tried.
@Test func aliasModels() throws {
    #expect(ConfigState.models(of: .string("a/m")) == ["a/m"])
    #expect(ConfigState.models(of: try JSON(parsing: #"{"models": ["a/m", "b/m"]}"#)) == ["a/m", "b/m"])
    #expect(ConfigState.alias(["a/m"]) == .string("a/m"))
    #expect(ConfigState.alias(["a/m", "b/m"]).text == "{\n  \"models\": [\n    \"a/m\",\n    \"b/m\"\n  ]\n}")
}

/// The gateway's answers, as Go's TestAppFixtures writes them to Fixtures, decode with the app's types: a field the
/// gateway renames or retypes fails here, not in the running app.
@Test func gatewayAnswersDecode() throws {
    let fixturesDirectory = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appending(path: "Fixtures")
    func fixture(_ name: String) throws -> Data { try Data(contentsOf: fixturesDirectory.appending(path: name + ".json")) }
    func decode<T: Decodable>(_ type: T.Type, _ name: String) throws -> T { try JSONDecoder().decode(type, from: fixture(name)) }

    let info = try decode(Info.self, "info")
    #expect(info.models.contains { info.serves($0, .anthropic) })
    #expect(try decode(Health.self, "healthz").providers.map(\.id) == ["relay", "ts", "dm"])
    #expect(try decode(UsageReport.self, "usage").clients?.isEmpty == false)
    #expect(try decode(CallList.self, "calls").calls.count == 2)
    #expect(try decode(Call.self, "call").id == 1)
    #expect(vendors && Presets.tiles.contains { $0.id == "typesafe" })
    #expect(try !decode(AgentsView.AgentList.self, "agents").agents.isEmpty)
    #expect(try !decode(AgentShown.List.self, "config-agents").agents.isEmpty)
    _ = try decode(Recording.self, "recording")
}

@Test func providerEditorSnapshotTracksRealChanges() {
    typealias KeyRow = KeysCard.KeyRow
    typealias ModelRow = ModelsCard.ModelRow

    func snapshot(
        urls: [APIFormat: String] = [.openai: "", .anthropic: ""],
        keys: [KeyRow] = [KeyRow(env: "DEEPSEEK_API_KEY", note: "")],
        models: [ModelRow] = [ModelRow(name: "deepseek-flash", upstream: "", kind: "")],
        fetched: ModelsCard.Fetched? = nil
    ) -> ProviderEditor.EditorSnapshot {
        ProviderEditor.EditorSnapshot.make(
            preset: "deepseek",
            name: "DeepSeek",
            icon: "",
            providerID: "deepseek",
            urls: urls,
            resource: "",
            cliCommand: "",
            keys: keys,
            models: models,
            fetched: fetched
        )
    }

    let unedited = snapshot()
    // Adding a blank model row or blank backup key row (ignored on save) or typing upstream == name does not mark dirty.
    #expect(snapshot(keys: [KeyRow(env: "DEEPSEEK_API_KEY", note: ""), KeyRow(env: "", note: "  ")]) == unedited)
    #expect(snapshot(models: [ModelRow(name: "deepseek-flash", upstream: "deepseek-flash", kind: ""), ModelRow(name: "  ", upstream: "", kind: "")]) == unedited)

    // Real edits to URL, key value/note/removal, model list, or ticked fetched models mark dirty.
    #expect(snapshot(urls: [.openai: "https://custom.example/v1", .anthropic: ""]) != unedited)
    #expect(snapshot(keys: [KeyRow(env: "DEEPSEEK_API_KEY", value: "sk-new", note: "")]) != unedited)
    #expect(snapshot(keys: [KeyRow(env: "DEEPSEEK_API_KEY", note: "primary")]) != unedited)
    #expect(snapshot(keys: []) != unedited)
    #expect(snapshot(models: [ModelRow(name: "deepseek-flash", upstream: "", kind: "text")]) != unedited)

    let fetchedModel = FetchedModel(id: "deepseek-reasoner", upstream: nil, kind: "text")
    var fetched = ModelsCard.Fetched([fetchedModel], have: [ModelRow(name: "deepseek-flash", upstream: "", kind: "")])
    #expect(snapshot(fetched: fetched) == unedited) // fetched but none ticked yet
    fetched.picked.insert(fetchedModel)
    #expect(snapshot(fetched: fetched) != unedited) // ticking a fetched model marks dirty

    // Writing a replacement key during Test or Fetch clears the text field (isDirty == false), yet Save stays enabled.
    #expect(ProviderEditor.canSave(isNew: false, providerID: "deepseek", isDirty: false, keysWritten: false) == false)
    #expect(ProviderEditor.canSave(isNew: false, providerID: "deepseek", isDirty: false, keysWritten: true) == true)
    #expect(ProviderEditor.canSave(isNew: true, providerID: "  ", isDirty: false, keysWritten: false) == false)
    #expect(ProviderEditor.canSave(isNew: true, providerID: "deepseek", isDirty: false, keysWritten: false) == true)
}

@Test func providerEditorSavesWhatTheFormHolds() throws {
    typealias KeyRow = KeysCard.KeyRow
    typealias ModelRow = ModelsCard.ModelRow

    // One of your own: the fields the form shows are written as typed (trimmed), the others kept, id, name and icon first.
    let own = try JSON(parsing: #"{"chat": "https://old.example/v1", "id": "relay", "headers": {"X-Team": "a"}, "key_env": "RELAY_KEY", "models": ["a"]}"#)
    let typed = ProviderEditor.EditorSnapshot.make(
        preset: "", name: " Relay ", icon: "openai", providerID: " relay2 ",
        urls: [.openai: " https://new.example/v1 "], resource: "", cliCommand: "",
        keys: [KeyRow(env: "RELAY_KEY", note: " work "), KeyRow(env: "", note: "")],
        models: [ModelRow(name: "a", upstream: "a", kind: ""), ModelRow(name: " b ", upstream: "up-b", kind: "text"), ModelRow(name: " ", upstream: "", kind: "")],
        fetched: nil
    )
    let speaks = ProviderForm(preset: "", bases: [:], saved: { own.nonEmptyString($0) }).speaks
    let saved = typed.provider(from: own, pre: [:], oldBase: "https://old.example/v1", speaks: speaks, account: false)
    guard case .object(let members) = saved else { Issue.record("not an object"); return }
    #expect(members.prefix(3).map(\.0) == ["id", "name", "icon"])
    #expect(saved.id == "relay2" && saved.nonEmptyString("name") == "Relay" && saved.nonEmptyString("icon") == "openai")
    #expect(saved.nonEmptyString("chat") == "https://new.example/v1")
    #expect(saved["headers"] == own["headers"])
    #expect(saved["key_env"] == .array([.object([("env", .string("RELAY_KEY")), ("note", .string("work"))])]))
    #expect(saved["models"] == .array([.string("a"), .object([("id", .string("b")), ("upstream", .string("up-b")), ("kind", .string("text"))])]))
    #expect(saved["preset"] == nil && saved["resource"] == nil)

    // From a preset: its base URLs need no line, until the base typed is your own.
    let presetBases = ["chat": "https://api.deepseek.com", "anthropic": "https://api.deepseek.com/anthropic"]
    let fromPreset = try JSON(parsing: #"{"id": "deepseek", "preset": "deepseek", "key_env": ["DEEPSEEK_API_KEY"], "models": ["deepseek-flash"]}"#)
    func savedWithBase(_ base: String) -> JSON {
        ProviderEditor.EditorSnapshot.make(
            preset: "deepseek", name: "", icon: "", providerID: "deepseek", urls: [.openai: base], resource: "", cliCommand: "",
            keys: [KeyRow(env: "DEEPSEEK_API_KEY", note: "")], models: [ModelRow(name: "deepseek-flash", upstream: "", kind: "")], fetched: nil
        ).provider(from: fromPreset, pre: presetBases, oldBase: "", speaks: ProviderForm(preset: "deepseek", bases: presetBases, saved: { fromPreset.nonEmptyString($0) }).speaks, account: false)
    }
    #expect(savedWithBase("") == fromPreset)
    #expect(savedWithBase("https://proxy.example/v1").nonEmptyString("chat") == "https://proxy.example/v1")
}

@Test func usageHidesLimitsWithoutLocalCalls() throws {
    let limits = try JSONDecoder().decode([Limit].self, from: Data("""
    [
      {"name": "grok", "kind": "agent", "title": "Grok", "windows": [{"minutes": 10080, "used": 0, "resets_at": "2026-12-04T00:00:00Z"}]},
      {"name": "claude-code", "kind": "agent", "title": "Claude Code", "windows": [{"minutes": 10080, "used": 18, "resets_at": "2026-11-30T00:00:00Z"}]},
      {"name": "antigravity", "kind": "agent", "title": "Antigravity", "windows": [{"minutes": 300, "used": 0, "resets_at": "2026-11-27T18:00:00Z"}]},
      {"name": "zhipu", "kind": "plan", "title": "GLM Coding Plan", "windows": [{"minutes": 300, "used": 1, "resets_at": "2026-11-27T18:00:00Z"}]},
      {"name": "kimi", "kind": "plan", "title": "Kimi Code", "windows": [{"minutes": 300, "used": 10, "resets_at": "2026-11-27T18:00:00Z"}]}
    ]
    """.utf8))
    let usage = try JSONDecoder().decode(UsageReport.self, from: Data("""
    {
      "period": "today",
      "since": "2026-11-27T00:00:00Z",
      "bucket": "hour",
      "totals": {"calls": 3, "errors": 0, "in": 60, "out": 30, "cache_read": 0, "reasoning": 0, "unpriced": 0},
      "models": [],
      "providers": [
        {"name": "kimi", "calls": 3, "errors": 0, "in": 60, "out": 30}
      ],
      "direct": [
        {"name": "Antigravity", "agent": "antigravity", "calls": 5, "errors": 0, "in": 100, "out": 50}
      ],
      "series": []
    }
    """.utf8))

    #expect(UsageView.shownLimits(limits, usage: usage).map(\.name) == ["antigravity", "kimi"])
    #expect(UsageView.shownLimits(limits, usage: nil).isEmpty)
}

@Test func callRowLayoutFitsAvailableWidth() {
    let wide = CallRow.Layout(listWidth: 835)
    #expect(wide.showsClient && wide.showsTokens && wide.showsLatency && wide.fixedModelWidth == 230)
    #expect(wide.minimumWidth <= 835 - 100)

    let minWindow = CallRow.Layout(listWidth: 695)
    #expect(minWindow.showsClient && minWindow.showsTokens && minWindow.showsLatency && minWindow.fixedModelWidth == 165)
    #expect(minWindow.minimumWidth <= 695 - 85)

    let noClient = CallRow.Layout(listWidth: 620)
    #expect(!noClient.showsClient && noClient.showsTokens && noClient.showsLatency && noClient.fixedModelWidth == nil)
    #expect(noClient.minimumWidth <= 620 - 160)

    let withInspector = CallRow.Layout(listWidth: 435)
    #expect(!withInspector.showsClient && !withInspector.showsTokens && withInspector.showsLatency && withInspector.fixedModelWidth == nil)
    #expect(withInspector.minimumWidth <= 435 - 140)

    let narrowInspector = CallRow.Layout(listWidth: 355)
    #expect(!narrowInspector.showsClient && !narrowInspector.showsTokens && !narrowInspector.showsLatency && narrowInspector.fixedModelWidth == nil)
    #expect(narrowInspector.minimumWidth <= 355 - 140)
}

@MainActor @Test func callDetailFormatsFactsAndModel() throws {
    func decodeCall(model: String, provider: String, upstream: String?, stream: Bool, status: Int, ttfb: Int?, priced: Bool) throws -> Call {
        let upstreamJSON = upstream.map { "\"\($0)\"" } ?? "null"
        let ttfbJSON = ttfb.map(String.init) ?? "null"
        let json = """
        {
          "id": 1, "time": "2026-11-30T17:12:55+08:00",
          "model": "\(model)", "provider": "\(provider)", "upstream_model": \(upstreamJSON),
          "from": "chat", "to": "chat", "stream": \(stream), "status": \(status),
          "ms": 6, "ttfb_ms": \(ttfbJSON),
          "usage": {"in": 0, "out": 0, "cache_read": 0, "cache_write": 0, "reasoning": 0},
          "cost": 0, "currency": "USD", "priced": \(priced)
        }
        """
        return try JSONDecoder().decode(Call.self, from: Data(json.utf8))
    }

    let failedStream = try decodeCall(model: "openrouter/~anthropic/claude-sonnet-latest", provider: "openrouter",
                                      upstream: "~anthropic/claude-sonnet-latest", stream: true, status: 502, ttfb: 0, priced: false)
    #expect(CallDetail.ttfbCaption(for: failedStream).isEmpty)
    #expect(CallDetail.costCaption(for: failedStream).isEmpty)
    #expect(CallDetail.modelDisplay(for: failedStream) == "openrouter/~anthropic/claude-sonnet-latest")

    let unpricedOK = try decodeCall(model: "myrelay/fast", provider: "myrelay",
                                    upstream: "gpt-4o-mini", stream: true, status: 200, ttfb: 320, priced: false)
    #expect(CallDetail.ttfbCaption(for: unpricedOK) == "TTFB 320ms")
    #expect(!CallDetail.costCaption(for: unpricedOK).isEmpty)
    #expect(CallDetail.modelDisplay(for: unpricedOK) == "myrelay/fast → gpt-4o-mini")

    let pricedNonStream = try decodeCall(model: "relay/flash", provider: "relay",
                                         upstream: "flash", stream: false, status: 200, ttfb: 250, priced: true)
    #expect(CallDetail.ttfbCaption(for: pricedNonStream).isEmpty)
    #expect(CallDetail.costCaption(for: pricedNonStream).isEmpty)
    #expect(CallDetail.modelDisplay(for: pricedNonStream) == "relay/flash")
}

@MainActor @Test func windowChromeRestsFocusOffTextFields() {
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 400, height: 200),
                          styleMask: [.titled], backing: .buffered, defer: false)
    let container = NSView(frame: window.contentLayoutRect)
    let chrome = WindowChrome.ChromeView(frame: container.bounds)
    let field = NSTextField(frame: NSRect(x: 10, y: 10, width: 120, height: 24))
    container.addSubview(chrome)
    container.addSubview(field)
    window.contentView = container

    #expect(chrome.acceptsFirstResponder)
    #expect(chrome.hitTest(.zero) == nil)
    #expect(window.initialFirstResponder === chrome)

    #expect(window.makeFirstResponder(field))
    #expect(window.firstResponder !== chrome)
    WindowChrome.restFocus(in: window)
    #expect(window.firstResponder === chrome)
}

@MainActor @Test func panelAndDesktopWidgetShareUnifiedConfigAndCardOrder() throws {
    let suiteName = "io.github.zynoo71.loom.unified.tests.\(UUID().uuidString)"
    let defaults = try #require(UserDefaults(suiteName: suiteName))
    defer { defaults.removePersistentDomain(forName: suiteName) }

    let config = DesktopWidgetConfig(defaults: defaults, notifyLiveWidget: false)
    let limits = [
        Limit(name: "antigravity", kind: .agent, title: "Antigravity", logo: "antigravity", plan: nil, windows: [], balance: nil, error: nil, checked_at: nil),
        Limit(name: "codex", kind: .agent, title: "Codex", logo: "codex", plan: "Pro", windows: [], balance: nil, error: nil, checked_at: nil),
        Limit(name: "grok", kind: .agent, title: "Grok", logo: "grok", plan: "SuperGrok", windows: [], balance: nil, error: nil, checked_at: nil),
    ]
    let agentsShown = [AgentShown(name: "pi", title: "Pi", logo: "pi", hidden: false)]
    let providers = try JSONDecoder().decode(
        [Provider].self,
        from: Data(#"[{"id": "deepseek", "name": "DeepSeek"}, {"id": "openrouter", "name": "OpenRouter"}]"#.utf8)
    )

    func currentSnapshot() -> DesktopWidgetSnapshot {
        DesktopWidgetDataBuilder.buildSnapshot(
            limits: limits,
            usage: nil,
            providers: providers,
            agentsShown: agentsShown,
            source: config.source,
            selectedAgents: config.selectedAgents,
            selectedVendors: config.selectedVendors,
            agentOrder: config.agentOrder,
            vendorOrder: config.vendorOrder,
            hasCustomAgents: config.hasCustomAgents,
            hasCustomVendors: config.hasCustomVendors
        )
    }

    // Out of the box, both Dropdown Panel and Desktop Widget show Antigravity, Codex, Grok and all configured vendors.
    let initial = currentSnapshot()
    #expect(initial.agents.map(\.id) == ["agent:antigravity", "agent:codex", "agent:grok"])
    #expect(initial.vendors.map(\.id) == ["vendor:deepseek", "vendor:openrouter"])

    // Dragging cards in either surface bumps changeToken and updates the shared order immediately.
    let tokenBeforeDrag = config.changeToken
    config.reorderAgents(["agent:codex", "agent:antigravity", "agent:grok"])
    config.reorderVendors(["vendor:openrouter", "vendor:deepseek"])
    #expect(config.changeToken == tokenBeforeDrag + 2)
    let afterDrag = currentSnapshot()
    #expect(afterDrag.agents.map(\.id) == ["agent:codex", "agent:antigravity", "agent:grok"])
    #expect(afterDrag.vendors.map(\.id) == ["vendor:openrouter", "vendor:deepseek"])

    // Removing Grok and adding idle Pi via Settings -> Customize updates both surfaces identically.
    let defaultAgents = ["agent:antigravity", "agent:codex", "agent:grok"]
    config.removeAgent("agent:grok", defaultActiveIDs: defaultAgents)
    config.addAgent("agent:pi", defaultActiveIDs: defaultAgents)
    #expect(currentSnapshot().agents.map(\.id) == ["agent:codex", "agent:antigravity", "agent:pi"])

    // Switching Content source filters both Dropdown Panel and Desktop Widget together, independent of widget enabled toggle.
    config.enabled = false
    config.source = .agents
    let agentsOnly = currentSnapshot()
    #expect(!agentsOnly.agents.isEmpty && agentsOnly.vendors.isEmpty)

    // Resetting restores default Antigravity -> Codex -> Grok order.
    config.source = .both
    config.clearAgentSelection()
    config.clearVendorSelection()
    let restored = currentSnapshot()
    #expect(restored.agents.map(\.id) == ["agent:antigravity", "agent:codex", "agent:grok"])
    #expect(restored.vendors.map(\.id) == ["vendor:deepseek", "vendor:openrouter"])
}

@MainActor @Observable private final class PanelSlotHarnessModel {
    var visibleCards = ["antigravity", "codex", "grok"]
    var exitingCards: Set<String> = []
    var isModelsExpanded = false
    var measuredHeight: CGFloat = 0
}

private struct PanelSlotHarnessView: View {
    let model: PanelSlotHarnessModel
    let spend: Spend

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(model.visibleCards, id: \.self) { id in
                VStack(alignment: .leading, spacing: 6) {
                    Text(id).font(.callout.weight(.semibold))
                    if id == "antigravity" {
                        PeriodSpend(spend: spend, isExpanded: model.isModelsExpanded)
                    }
                }
                .padding(10)
                .frame(width: 336, alignment: .leading)
                .padding(.top, 8)
                .panelCardSlot(isExiting: model.exitingCards.contains(id))
            }
        }
        .onGeometryChange(for: CGFloat.self, of: \.size.height) { model.measuredHeight = $0 }
    }
}

extension SharedAppStateTests {
    @MainActor @Test func panelSlotAndDisclosureInterpolateSmoothlyOnAddRemoveAndCollapse() throws {
        let full = CGSize(width: 336, height: 96)
        #expect(VerticalSlotLayout.revealedSize(of: full, progress: 0) == CGSize(width: 336, height: 0))
        #expect(VerticalSlotLayout.revealedSize(of: full, progress: 0.25) == CGSize(width: 336, height: 24))
        #expect(VerticalSlotLayout.revealedSize(of: full, progress: 0.5) == CGSize(width: 336, height: 48))
        #expect(VerticalSlotLayout.revealedSize(of: full, progress: 1) == full)

        let report = try JSONDecoder().decode(UsageReport.self, from: Data("""
        {
          "period": "today",
          "since": "2026-12-07T00:00:00Z",
          "bucket": "hour",
          "totals": {"calls": 10, "errors": 0, "in": 5000, "out": 3000, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 12.5}},
          "models": [],
          "providers": [],
          "direct": [
            {
              "name": "Antigravity",
              "agent": "antigravity",
              "calls": 10,
              "errors": 0,
              "in": 5000,
              "out": 3000,
              "cost": {"USD": 12.5},
              "models": [
                {"name": "gemini-4-neon", "calls": 4, "errors": 0, "in": 2000, "out": 1000, "cost": {"USD": 7.0}},
                {"name": "gemini-4-carbon", "calls": 3, "errors": 0, "in": 1500, "out": 1000, "cost": {"USD": 3.5}},
                {"name": "claude-opus-5.5", "calls": 2, "errors": 0, "in": 1000, "out": 500, "cost": {"USD": 1.5}},
                {"name": "gemini-4-hydrogen", "calls": 1, "errors": 0, "in": 500, "out": 500, "cost": {"USD": 0.5}}
              ]
            }
          ],
          "series": []
        }
        """.utf8))
        let spend = try #require(Spend.all(report, providers: [], logo: { _ in nil }).first)

        let model = PanelSlotHarnessModel()
        let pinnedTopY: CGFloat = 820
        let window = PanelWindow()
        var resizedFrames: [NSRect] = []
        nonisolated(unsafe) let observedWindow = window
        let resizeObserver = NotificationCenter.default.addObserver(
            forName: NSWindow.didResizeNotification,
            object: window,
            queue: .main
        ) { _ in
            MainActor.assumeIsolated {
                resizedFrames.append(observedWindow.frame)
            }
        }
        defer { NotificationCenter.default.removeObserver(resizeObserver) }

        let host = NSHostingView(
            rootView: FittingCardsViewport(maxHeight: 560, horizontalInset: 16, topInset: 0, isDragging: false) {
                PanelSlotHarnessView(model: model, spend: spend)
            }
            .padding(16)
            .fixedSize()
            .onGeometryChange(for: CGSize.self, of: \.size) { size in
                let width = ceil(size.width), height = ceil(size.height)
                guard width > 0, height > 0 else { return }
                let target = NSRect(x: 100, y: pinnedTopY - height, width: width, height: height)
                if window.frame != target { window.setFrame(target, display: true) }
            }
            .frame(maxHeight: .infinity, alignment: .top)
        )
        host.safeAreaRegions = []
        host.layerContentsPlacement = .topLeft
        let initialFit = host.fittingSize
        host.sizingOptions = []
        let glass = NSGlassEffectView()
        glass.contentView = host
        window.contentView = glass
        window.setFrame(
            NSRect(x: 100, y: pinnedTopY - ceil(initialFit.height), width: ceil(initialFit.width), height: ceil(initialFit.height)),
            display: true
        )
        window.orderFrontRegardless()
        defer { window.orderOut(nil) }

        let runnerDrawsAnimationFrames = ProcessInfo.processInfo.environment["CI"] == nil
        func sampleHeights(duration: TimeInterval = 0.42, step: TimeInterval = 0.015) -> [CGFloat] {
            var samples: [CGFloat] = []
            let deadline = Date().addingTimeInterval(duration)
            while Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(step))
                host.layoutSubtreeIfNeeded()
                samples.append(model.measuredHeight)
            }
            return samples
        }

        _ = sampleHeights(duration: 0.06)
        let initialHeight = model.measuredHeight
        #expect(initialHeight > 100)

        // 1. Expand PeriodSpend ("今天 · 4 个模型") -> smooth intermediate heights AND strictly monotonic window resizes (0 jitter reversals).
        resizedFrames.removeAll()
        withAnimation(Panel.disclosureSpring) { model.isModelsExpanded = true }
        let expandSamples = sampleHeights()
        let expandedHeight = model.measuredHeight
        #expect(expandedHeight > initialHeight + 40)
        #expect(!runnerDrawsAnimationFrames || expandSamples.contains { $0 > initialHeight + 4 && $0 < expandedHeight - 4 })
        let expandReversals = zip(resizedFrames, resizedFrames.dropFirst()).filter { $1.height < $0.height }.count
        #expect(expandReversals == 0 && resizedFrames.allSatisfy { $0.maxY == pinnedTopY })

        // 2. Collapse PeriodSpend -> smooth intermediate heights AND strictly monotonic window shrink (0 jitter reversals).
        resizedFrames.removeAll()
        withAnimation(Panel.disclosureSpring) { model.isModelsExpanded = false }
        let collapseSamples = sampleHeights()
        let collapsedAgainHeight = model.measuredHeight
        #expect(abs(collapsedAgainHeight - initialHeight) < 1)
        #expect(!runnerDrawsAnimationFrames || collapseSamples.contains { $0 > collapsedAgainHeight + 4 && $0 < expandedHeight - 4 })
        let collapseReversals = zip(resizedFrames, resizedFrames.dropFirst()).filter { $1.height > $0.height }.count
        #expect(collapseReversals == 0 && resizedFrames.allSatisfy { $0.maxY == pinnedTopY })

        // 3. Delete / extract two cards -> smooth intermediate shrinking heights, then clean prune at 0pt.
        withAnimation(Panel.cardSlotSpring) {
            model.exitingCards = ["codex", "grok"]
        } completion: {
            var unanimated = Transaction()
            unanimated.disablesAnimations = true
            withTransaction(unanimated) {
                model.visibleCards.removeAll { model.exitingCards.contains($0) }
                model.exitingCards.removeAll()
            }
        }
        let removeSamples = sampleHeights()
        let oneCardHeight = model.measuredHeight
        #expect(model.visibleCards == ["antigravity"] && model.exitingCards.isEmpty)
        #expect(oneCardHeight < initialHeight - 50)
        #expect(!runnerDrawsAnimationFrames || removeSamples.contains { $0 > oneCardHeight + 4 && $0 < initialHeight - 4 })

        // 4. Multi-select add / insert two cards back -> smooth intermediate growing heights.
        withAnimation(Panel.cardSlotSpring) { model.visibleCards = ["antigravity", "codex", "grok"] }
        let insertSamples = sampleHeights()
        let restoredHeight = model.measuredHeight
        #expect(abs(restoredHeight - initialHeight) < 1)
        #expect(!runnerDrawsAnimationFrames || insertSamples.contains { $0 > oneCardHeight + 4 && $0 < restoredHeight - 4 })
    }
}

@Test func activityGridAdaptsAxesAndMergesDirectAcrossPeriods() throws {
    let zero = Figures(calls: 0, errors: 0, in: 0, out: 0, cache_read: 0, reasoning: 0, unpriced: 0, cache_write: nil, cost: nil)
    func matrix(_ rows: Int, _ cols: Int, set row: Int, _ col: Int, to fig: Figures) -> [[Figures]] {
        var grid = Array(repeating: Array(repeating: zero, count: cols), count: rows)
        grid[row][col] = fig
        return grid
    }
    let loomCell = Figures(calls: 2, errors: 0, in: 200, out: 100, cache_read: 0, reasoning: 0, unpriced: 0, cache_write: nil, cost: ["USD": 0.4])
    let directCell = Figures(calls: 3, errors: 0, in: 800, out: 400, cache_read: 0, reasoning: 0, unpriced: 0, cache_write: nil, cost: ["USD": 1.6])

    var utc = Calendar(identifier: .gregorian)
    utc.timeZone = TimeZone(secondsFromGMT: 0)!
    let now = Date(timeIntervalSince1970: 1_796_742_000) // 2026-12-08 15:00:00 UTC

    let todayReport = UsageReport(
        period: "today",
        since: "2026-12-08T00:00:00Z",
        bucket: "hour",
        totals: loomCell,
        models: [],
        providers: [],
        clients: nil,
        direct: [
            UsageReport.Group(
                name: "Antigravity", provider: nil, agent: "antigravity", logo: "antigravity",
                calls: 3, errors: 0, in: 800, out: 400, cache_read: nil, cache_write: nil, reasoning: nil, unpriced: nil,
                cost: ["USD": 1.6], models: nil, series: nil,
                grid: matrix(7, 24, set: 5, 15, to: directCell)
            )
        ],
        series: [UsageReport.Point(time: "2026-12-08T15:00:00Z", calls: 2, in: 200, out: 100, cost: ["USD": 0.4])],
        hours: nil,
        grid: matrix(7, 24, set: 5, 15, to: loomCell)
    )
    let todayModel = try #require(ActivityGridModel.build(for: todayReport, now: now, calendar: utc))
    #expect(todayModel.showsRowLabels && todayModel.rowCount == 7 && todayModel.colCount == 24)
    #expect(todayModel.rowLabels == ["", "AM", "", "", "", "PM", ""] && todayModel.axisLabels == ["00:00", "06:00", "12:00", "18:00", "24:00"])
    #expect(todayModel.cells[5][15].calls == 5 && todayModel.averageTokens(row: 5, col: 15) == 1500)
    #expect(todayModel.cellTitles[5][15].hasSuffix("15:20–15:40"))

    let weekReport = UsageReport(
        period: "7d",
        since: "2026-12-02T00:00:00Z",
        bucket: "day",
        totals: loomCell,
        models: [],
        providers: [],
        clients: nil,
        direct: [
            UsageReport.Group(
                name: "Antigravity", provider: nil, agent: "antigravity", logo: "antigravity",
                calls: 3, errors: 0, in: 800, out: 400, cache_read: nil, cache_write: nil, reasoning: nil, unpriced: nil,
                cost: ["USD": 1.6], models: nil, series: nil,
                hours: matrix(7, 24, set: 0, 12, to: directCell)
            )
        ],
        series: (0..<7).map { offset in
            let date = utc.date(byAdding: .day, value: offset - 6, to: utc.startOfDay(for: now))!
            return UsageReport.Point(time: date.ISO8601Format(), calls: 0, in: 0, out: 0, cost: nil)
        },
        hours: matrix(7, 24, set: 0, 12, to: loomCell),
        grid: nil
    )
    let weekModel = try #require(ActivityGridModel.build(for: weekReport, now: now, calendar: utc))
    #expect(weekModel.showsRowLabels && weekModel.rowCount == 7 && weekModel.colCount == 24 && weekModel.rowLabels.count == 7)
    #expect(weekModel.cells[0][12].calls == 5 && weekModel.averageTokens(row: 0, col: 12) == 1500)

    let monthSeries = (0..<30).map { offset in
        let date = utc.date(byAdding: .day, value: offset - 29, to: utc.startOfDay(for: now))!
        return UsageReport.Point(time: date.ISO8601Format(), calls: 0, in: 0, out: 0, cost: nil)
    }
    let monthReport = UsageReport(
        period: "30d",
        since: "2026-11-09T00:00:00Z",
        bucket: "day",
        totals: loomCell,
        models: [],
        providers: [],
        clients: nil,
        direct: [
            UsageReport.Group(
                name: "Antigravity", provider: nil, agent: "antigravity", logo: "antigravity",
                calls: 3, errors: 0, in: 800, out: 400, cache_read: nil, cache_write: nil, reasoning: nil, unpriced: nil,
                cost: ["USD": 1.6], models: nil, series: nil,
                hours: matrix(7, 24, set: 1, 15, to: directCell)
            )
        ],
        series: monthSeries,
        hours: matrix(7, 24, set: 1, 15, to: loomCell),
        grid: nil
    )
    let monthModel = try #require(ActivityGridModel.build(for: monthReport, now: now, calendar: utc))
    #expect(monthModel.showsRowLabels && monthModel.rowCount == 7 && monthModel.colCount == 24 && monthModel.rowLabels.count == 7)
    #expect(monthModel.divisor(row: 1, col: 15) == 5 && monthModel.divisor(row: 1, col: 16) == 4)
    #expect(monthModel.averageTokens(row: 1, col: 15) == 1500 / 5)
}

extension SharedAppStateTests {
    @Test @MainActor func realPanelOpensAtFinalHeightAndCrossesMaxHeightWithoutRemountOrTopJitter() throws {
        let savedLimits = Store.shared.limits
        let savedBalances = Store.shared.balances
        let savedUsage = Store.shared.usage
        let savedAgents = Store.shared.agentsShown
        let savedError = Store.shared.error
        let savedProviders = Catalog.shared.providers
        defer {
            Store.shared.limits = savedLimits
            Store.shared.balances = savedBalances
            Store.shared.usage = savedUsage
            Store.shared.agentsShown = savedAgents
            Store.shared.error = savedError
            Catalog.shared.remember(savedProviders)
        }
        Store.shared.error = nil

        Store.shared.limits = [
            Limit(name: "antigravity", kind: .agent, title: "Antigravity", logo: "antigravity", plan: nil, windows: [
                LimitWindow(minutes: 300, monthly: false, used: 14, resets_at: nil, group: "Gemini"),
                LimitWindow(minutes: 10080, monthly: false, used: 28, resets_at: nil, group: "Gemini"),
            ], balance: nil, error: nil, checked_at: nil),
            Limit(name: "codex", kind: .agent, title: "Codex", logo: "codex", plan: "Pro", windows: [
                LimitWindow(minutes: 10080, monthly: false, used: 9, resets_at: nil)
            ], balance: nil, error: nil, checked_at: nil),
        ]
        Store.shared.balances = [
            Limit(name: "deepseek", kind: .balance, title: "DeepSeek", logo: "deepseek", plan: nil, windows: [], balance: Balance(currency: "CNY", amount: 55.18, parts: nil), error: nil, checked_at: nil)
        ]
        Store.shared.agentsShown = [
            AgentShown(name: "antigravity", title: "Antigravity", logo: "antigravity", hidden: false),
            AgentShown(name: "codex", title: "Codex", logo: "codex", hidden: false),
        ]
        Catalog.shared.remember([
            Provider(knownOnlyByID: "deepseek"),
            Provider(knownOnlyByID: "openai"),
            Provider(knownOnlyByID: "anthropic"),
            Provider(knownOnlyByID: "gemini"),
            Provider(knownOnlyByID: "xai"),
        ])
        Store.shared.usage = try JSONDecoder().decode(UsageReport.self, from: Data("""
        {
          "period": "today",
          "since": "2026-12-08T00:00:00Z",
          "bucket": "hour",
          "totals": {"calls": 90, "errors": 0, "in": 900000, "out": 240000, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 18.4}},
          "models": [
            {"name": "deepseek/deepseek-reasoner", "provider": "deepseek", "calls": 10, "errors": 0, "in": 120000, "out": 40000, "cost": {"CNY": 4.2}},
            {"name": "deepseek/deepseek-chat", "provider": "deepseek", "calls": 8, "errors": 0, "in": 80000, "out": 20000, "cost": {"CNY": 2.2}},
            {"name": "openai/gpt-5.4", "provider": "openai", "calls": 20, "errors": 0, "in": 240000, "out": 60000, "cost": {"USD": 6.4}},
            {"name": "openai/o4-pro", "provider": "openai", "calls": 12, "errors": 0, "in": 140000, "out": 30000, "cost": {"USD": 4.1}},
            {"name": "openai/gpt-5.4-mini", "provider": "openai", "calls": 8, "errors": 0, "in": 60000, "out": 15000, "cost": {"USD": 1.1}},
            {"name": "anthropic/claude-opus-5.5", "provider": "anthropic", "calls": 14, "errors": 0, "in": 120000, "out": 40000, "cost": {"USD": 4.8}},
            {"name": "anthropic/claude-sonnet-5", "provider": "anthropic", "calls": 8, "errors": 0, "in": 60000, "out": 15000, "cost": {"USD": 1.2}},
            {"name": "gemini/gemini-4-pro", "provider": "gemini", "calls": 6, "errors": 0, "in": 50000, "out": 12000, "cost": {"USD": 0.6}},
            {"name": "xai/grok-4", "provider": "xai", "calls": 4, "errors": 0, "in": 30000, "out": 8000, "cost": {"USD": 0.4}}
          ],
          "providers": [
            {"name": "deepseek", "calls": 18, "errors": 0, "in": 200000, "out": 60000, "cost": {"CNY": 6.4}},
            {"name": "openai", "calls": 40, "errors": 0, "in": 440000, "out": 105000, "cost": {"USD": 11.6}},
            {"name": "anthropic", "calls": 22, "errors": 0, "in": 180000, "out": 55000, "cost": {"USD": 6.0}},
            {"name": "gemini", "calls": 6, "errors": 0, "in": 50000, "out": 12000, "cost": {"USD": 0.6}},
            {"name": "xai", "calls": 4, "errors": 0, "in": 30000, "out": 8000, "cost": {"USD": 0.4}}
          ],
          "series": []
        }
        """.utf8))

        // 1. Real Panel() must pre-populate WidgetCardsState synchronously on Frame 0 (0pt jump between open measured size and settled size).
        let openPanelHost = TopAnchoredHostingView(content: Panel(maxCardsHeight: 600, refreshOnOpen: false).environment(Store.shared).fixedSize())
        openPanelHost.safeAreaRegions = []
        openPanelHost.sizingOptions = []
        openPanelHost.autoresizingMask = []
        let frameZeroSize = openPanelHost.measureInitialSize()
        let openWindow = PanelWindow()
        let openContainer = TopPinnedHostContainer(frame: NSRect(origin: .zero, size: frameZeroSize))
        openPanelHost.frame = openContainer.bounds
        openContainer.addSubview(openPanelHost)
        let openGlass = NSGlassEffectView()
        openGlass.contentView = openContainer
        openWindow.contentView = openGlass
        openWindow.setFrame(NSRect(x: 100, y: 840 - frameZeroSize.height, width: frameZeroSize.width, height: frameZeroSize.height), display: true)
        openWindow.orderFrontRegardless()
        defer { openWindow.orderOut(nil) }

        RunLoop.main.run(until: Date().addingTimeInterval(0.08))
        openPanelHost.layoutSubtreeIfNeeded()
        let settledOpenSize = openPanelHost.measuredSwiftUISize()
        #expect(frameZeroSize.height > 320 && settledOpenSize == frameZeroSize, "frame0=\(frameZeroSize) settled=\(settledOpenSize)")

        // 2. Crossing maxCardsHeight mid-spring must NEVER unmount/remount the content tree, must keep top edge pinned at topY, and must scroll when capped.
        final class LifecycleCounter {
            var disappearCount = 0
            var appearCount = 0
        }
        let thresholdModel = LifecycleCounter()
        let state = WidgetCardsState.makeInitial().state
        let capHeight: CGFloat = 460
        let shadowHPad: CGFloat = 36
        let shadowTopPad: CGFloat = 20
        let shadowBottomPad: CGFloat = 48
        let pinnedTopY: CGFloat = 860
        let testWindow = PanelWindow()
        var windowResizeCount = 0
        let observer = NotificationCenter.default.addObserver(forName: NSWindow.didResizeNotification, object: testWindow, queue: .main) { _ in
            MainActor.assumeIsolated { windowResizeCount += 1 }
        }
        defer { NotificationCenter.default.removeObserver(observer) }

        var shadowRef: PanelShadowView?
        var glassRef: NSGlassEffectView?
        var containerRef: NSView?
        var hostRef: NSView?
        var glassHeights: [CGFloat] = []
        var isPlacing = false
        let resizeGlassInCanvas: (CGSize) -> Void = { rawSize in
            guard !isPlacing, let glassRef, rawSize.width > 0, rawSize.height > 0 else { return }
            let width = ceil(rawSize.width), height = ceil(rawSize.height)
            let pillRect = NSRect(x: shadowHPad, y: shadowTopPad, width: width, height: height)
            guard glassRef.frame != pillRect || hostRef?.frame.size != pillRect.size else { return }
            isPlacing = true
            defer { isPlacing = false }
            NSAnimationContext.beginGrouping()
            NSAnimationContext.current.allowsImplicitAnimation = false
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            if glassRef.frame != pillRect {
                glassRef.frame = pillRect
                glassHeights.append(height)
            }
            glassRef.layoutSubtreeIfNeeded()
            let containerBounds = containerRef?.superview?.bounds ?? NSRect(origin: .zero, size: pillRect.size)
            if containerRef?.frame != containerBounds { containerRef?.frame = containerBounds }
            let hostBounds = NSRect(x: 0, y: 0, width: width, height: height)
            if hostRef?.frame != hostBounds { hostRef?.frame = hostBounds }
            hostRef?.layoutSubtreeIfNeeded()
            shadowRef?.updatePill(rect: pillRect, cornerRadius: 16)
            CATransaction.commit()
            NSAnimationContext.endGrouping()
        }

        let thresholdHost = TopAnchoredHostingView(
            content: FittingCardsViewport(maxHeight: capHeight, horizontalInset: 16, topInset: 0, isDragging: false) {
                WidgetCardsSection(
                    state: state,
                    size: .detailed,
                    tracksDesktopCardFrames: false,
                    totals: .constant(DesktopWidgetTotals()),
                    isDraggingAnyCard: .constant(false),
                    onOpenProviders: {},
                    onCustomize: {}
                )
                .onAppear { thresholdModel.appearCount += 1 }
                .onDisappear { thresholdModel.disappearCount += 1 }
            }
            .padding(16)
            .frame(width: 368)
            .fixedSize()
        )
        thresholdHost.safeAreaRegions = []
        thresholdHost.sizingOptions = []
        thresholdHost.autoresizingMask = []
        let fit0 = thresholdHost.measureInitialSize()
        thresholdHost.frame = NSRect(origin: .zero, size: fit0)
        thresholdHost.onLayoutSizeChange = { resizeGlassInCanvas($0) }

        let canvasSize = CGSize(width: fit0.width + shadowHPad * 2, height: shadowTopPad + 700 + shadowBottomPad)
        let canvas = PanelCanvasView(frame: NSRect(origin: .zero, size: canvasSize))
        let shadow = PanelShadowView(frame: canvas.bounds)
        let pill0 = NSRect(x: shadowHPad, y: shadowTopPad, width: fit0.width, height: fit0.height)
        let pinnedContainer = TopPinnedHostContainer(frame: NSRect(origin: .zero, size: fit0))
        pinnedContainer.addSubview(thresholdHost)
        let glass = NSGlassEffectView(frame: pill0)
        glass.autoresizingMask = []
        glass.cornerRadius = 16
        glass.contentView = pinnedContainer
        shadow.updatePill(rect: pill0, cornerRadius: 16)
        canvas.addSubview(shadow)
        canvas.addSubview(glass)
        canvas.glassView = glass

        shadowRef = shadow
        glassRef = glass
        containerRef = pinnedContainer
        hostRef = thresholdHost

        testWindow.contentView = canvas
        testWindow.setFrame(
            NSRect(x: 120 - shadowHPad, y: pinnedTopY + shadowTopPad - canvasSize.height, width: canvasSize.width, height: canvasSize.height),
            display: true
        )
        testWindow.orderFrontRegardless()
        defer { testWindow.orderOut(nil) }

        func pump(_ duration: TimeInterval = 0.36) {
            let deadline = Date().addingTimeInterval(duration)
            while Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.015))
                thresholdHost.layoutSubtreeIfNeeded()
                let topOnScreen = testWindow.convertPoint(toScreen: thresholdHost.convert(NSPoint.zero, to: nil)).y
                #expect(abs(topOnScreen - pinnedTopY) < 0.01)
            }
        }

        pump(0.06)
        let collapsedGlassHeight = glass.frame.height
        #expect(collapsedGlassHeight < capHeight + 32)
        #expect(thresholdModel.appearCount == 1 && thresholdModel.disappearCount == 0)
        // Transparent canvas region below glass pill returns nil from hitTest; inside glass returns non-nil.
        #expect(canvas.hitTest(NSPoint(x: shadowHPad + 40, y: canvasSize.height - (shadowTopPad + 40))) != nil)
        #expect(canvas.hitTest(NSPoint(x: shadowHPad + 40, y: 10)) == nil)

        // Expand 3 vendors crossing capHeight -> ZERO PanelWindow.setFrame calls (0 WindowServer resizes!), monotonic glass growth, 0 remounts!
        windowResizeCount = 0
        glassHeights.removeAll()
        withAnimation(Panel.disclosureSpring) {
            state.expandedVendorIDs = ["vendor:deepseek", "vendor:openai", "vendor:anthropic"]
        }
        pump(0.38)
        let cappedGlassHeight = glass.frame.height
        #expect(windowResizeCount == 0)
        #expect(!glassHeights.isEmpty)
        #expect(thresholdModel.disappearCount == 0 && thresholdModel.appearCount == 1)
        let growReversals = zip(glassHeights, glassHeights.dropFirst()).filter { $1 < $0 }.count
        #expect(growReversals == 0)

        func findScrollView(in root: NSView) -> NSScrollView? {
            if let scroll = root as? NSScrollView { return scroll }
            for child in root.subviews {
                if let found = findScrollView(in: child) { return found }
            }
            return nil
        }
        let scrollView = try #require(findScrollView(in: thresholdHost))
        let scrollViewFrame = scrollView.frame
        let docHeight = scrollView.documentView?.frame.height ?? 0
        #expect(abs(cappedGlassHeight - (capHeight + 32)) <= 1)
        #expect(docHeight > capHeight && abs(scrollViewFrame.height - capHeight) <= 1)

        // Collapse back below capHeight -> ZERO PanelWindow.setFrame calls, monotonic glass shrink, 0 remounts!
        windowResizeCount = 0
        glassHeights.removeAll()
        withAnimation(Panel.disclosureSpring) {
            state.expandedVendorIDs.removeAll()
        }
        pump(0.38)
        #expect(windowResizeCount == 0)
        #expect(!glassHeights.isEmpty)
        #expect(abs(glass.frame.height - collapsedGlassHeight) <= 1)
        #expect(thresholdModel.disappearCount == 0 && thresholdModel.appearCount == 1)
        let shrinkReversals = zip(glassHeights, glassHeights.dropFirst()).filter { $1 > $0 }.count
        #expect(shrinkReversals == 0)
    }

    @Test @MainActor func panelCapsModelsCardToThreeVisibleProvidersWithInnerScroll() throws {
        let savedError = Store.shared.error
        let savedLimits = Store.shared.limits
        let savedBalances = Store.shared.balances
        let savedUsage = Store.shared.usage
        let savedPeriod = Store.shared.usagePeriod
        let savedAgents = Store.shared.agentsShown
        let savedProviders = Catalog.shared.providers
        defer {
            Store.shared.error = savedError
            Store.shared.limits = savedLimits
            Store.shared.balances = savedBalances
            Store.shared.usagePeriod = savedPeriod
            Store.shared.usage = savedUsage
            Store.shared.agentsShown = savedAgents
            Catalog.shared.remember(savedProviders)
        }

        Store.shared.error = nil
        Store.shared.limits = []
        Store.shared.balances = []
        Store.shared.agentsShown = []
        Store.shared.usagePeriod = .month

        func measurePanelHeight(providerIDs: [String]) throws -> CGFloat {
            Catalog.shared.remember(providerIDs.map { Provider(knownOnlyByID: $0) })
            let providerJSON = providerIDs.map { id in
                #"{"name": "\#(id)", "calls": 10, "errors": 0, "in": 50000, "out": 15000, "cost": {"USD": 2.5}}"#
            }.joined(separator: ",")
            Store.shared.usage = try JSONDecoder().decode(UsageReport.self, from: Data("""
            {
              "period": "30d",
              "since": "2026-11-09T00:00:00Z",
              "bucket": "day",
              "totals": {"calls": \(providerIDs.count * 10), "errors": 0, "in": 100000, "out": 30000, "cache_read": 0, "reasoning": 0, "unpriced": 0, "cost": {"USD": 15.0}},
              "models": [],
              "providers": [\(providerJSON)],
              "series": []
            }
            """.utf8))
            let host = NSHostingView(rootView: Panel(maxCardsHeight: 680, refreshOnOpen: false).environment(Store.shared).fixedSize())
            host.safeAreaRegions = []
            return ceil(host.fittingSize.height)
        }

        let twoProvidersHeight = try measurePanelHeight(providerIDs: ["deepseek", "openai"])
        let threeProvidersHeight = try measurePanelHeight(providerIDs: ["deepseek", "openai", "anthropic"])
        let sevenProvidersHeight = try measurePanelHeight(providerIDs: ["deepseek", "openai", "anthropic", "gemini", "xai", "qwen", "siliconflow"])

        #expect(threeProvidersHeight > twoProvidersHeight + 25)
        #expect(abs(sevenProvidersHeight - threeProvidersHeight) <= 1)
    }

    @Test @MainActor func windowLineKeepsUrgentCountdownVisibleAndHidesNormalResetOffHover() {
        let now = Date(timeIntervalSince1970: 1_796_742_000)
        let urgentWindow = LimitWindow(minutes: 10080, monthly: false, used: 75, resets_at: now.addingTimeInterval(3 * 86_400).ISO8601Format(), group: "Gemini")
        let urgentStatus = WindowLine.statusText(window: urgentWindow, now: now)
        #expect(urgentStatus.urgent && !urgentStatus.text.isEmpty)
        #expect(WindowLine.showsStatusText(isHovering: false, status: urgentStatus))

        let normalWindow = LimitWindow(minutes: 10080, monthly: false, used: 20, resets_at: now.addingTimeInterval(3 * 86_400).ISO8601Format(), group: "Gemini")
        let normalStatus = WindowLine.statusText(window: normalWindow, now: now)
        #expect(!normalStatus.urgent && !normalStatus.text.isEmpty)
        #expect(WindowLine.showsStatusText(isHovering: true, status: normalStatus))
        #expect(!WindowLine.showsStatusText(isHovering: false, status: normalStatus))
    }
}
