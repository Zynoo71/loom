import AppKit
import Foundation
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
