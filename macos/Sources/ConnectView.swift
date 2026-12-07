import SwiftUI

struct ConnectView: View {
    private static let baseURLMinWidthPoints: CGFloat = 256
    private static let unframedRowHeadingGapTrimPoints: CGFloat = 8
    private static let cardHeaderHeightPoints: CGFloat = 42
    private static let endpointRowHeightPoints: CGFloat = 36
    private static let endpointMethodWidthPoints: CGFloat = 38

    @AppStorage("connectModel") private var pickedModelID = ""
    @AppStorage("snippet") private var pickedSnippetName = "curl"
    @State private var apiKey = ""
    @State private var error: String?
    private var catalog: Catalog { Catalog.shared }

    var body: some View {
        Page(subtitle: subtitle) {
            if let info = catalog.info, let shownModelID = shownModel(in: info)?.id, case let pickable = pickableModels(info.models), !pickable.isEmpty {
                ModelPicker(value: Binding(get: { shownModelID }, set: { pickedModelID = $0 }), groups: pickable,
                            placeholder: "", width: nil, size: .regular)
            }
        } content: {
            if let error { Notice(text: L("Could not load: \(error)"), state: .bad) }
            if let info = catalog.info {
                let model = shownModel(in: info)
                let mcpURL = model.flatMap { info.mcpURL(for: $0) }

                HStack(spacing: 0) {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(mcpURL == nil ? L("Base URL") : L("MCP server URL")).font(.ui(0.846, .medium)).foregroundStyle(Ink.muted)
                        HStack(spacing: 8) {
                            Text(mcpURL ?? info.base_url).font(.code(1)).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                            CopyButton { mcpURL ?? info.base_url }
                        }
                        .frame(minHeight: 28)
                    }
                    .padding(.trailing, 16)
                    .frame(minWidth: Self.baseURLMinWidthPoints, alignment: .leading)

                    Rectangle().fill(Ink.line).frame(width: 1)

                    APIKeyCell(key: $apiKey)
                        .padding(.leading, 20)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.top, -Self.unframedRowHeadingGapTrimPoints)
                .padding(.bottom, 2)
                .fixedSize(horizontal: false, vertical: true)

                if let model {
                    VStack(alignment: .leading, spacing: 0) {
                        CardHead(title: L("Endpoints"), note: model.kind.label) { EmptyView() }
                            .frame(height: Self.cardHeaderHeightPoints)
                        RowDivider()
                        endpointsRows(info: info, model: model)
                    }
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                    .wellClip()
                    .card()

                    let snippets = Snippets.for(model, base: info.base_url, mcpURL: mcpURL, key: apiKey, serves: info.serves)
                    let shownSnippet = snippets.first { $0.0 == pickedSnippetName } ?? snippets[0]
                    CodeBlock(
                        snippets: snippets,
                        current: shownSnippet.0,
                        headerHeightPoints: Self.cardHeaderHeightPoints
                    ) { pickedSnippetName = $0 }
                        .frame(maxWidth: .infinity)
                        .wellClip()
                        .card()
                    if mcpURL != nil {
                        Text(L("Register once: Loom serves every image and video model. The agent picks one with the tool's model argument, e.g. \(model.id)."))
                            .font(.ui(0.885)).foregroundStyle(Ink.muted)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        }
        .whenShown(.connect) {
            do {
                async let keyReply = API.get("/config/api-key", as: KeyReply.self)
                _ = try await catalog.loadInfo()
                try await catalog.loadHealth()
                apiKey = try await keyReply.key
                error = nil
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
    }

    private struct KeyReply: Decodable { let key: String }

    private func shownModel(in info: Info) -> Info.Model? {
        info.models.first { $0.id == pickedModelID } ?? info.models.first { $0.kind == .text } ?? info.models.first
    }

    private func modelsByProviderID(_ models: [Info.Model]) -> [(providerID: String, modelIDs: [String])] {
        var groups: [(providerID: String, modelIDs: [String])] = []
        for model in models {
            let providerID = String(model.id.prefix { $0 != "/" })
            if let groupIndex = groups.firstIndex(where: { $0.providerID == providerID }) {
                groups[groupIndex].modelIDs.append(model.id)
            } else {
                groups.append((providerID, [model.id]))
            }
        }
        return groups
    }

    private var subtitle: String {
        guard let info = catalog.info, let model = shownModel(in: info), info.mcpURL(for: model) != nil else {
            return L("Point any OpenAI-compatible client at Loom")
        }
        return L("Add Loom to a coding agent as an MCP server")
    }

    private func pickableModels(_ models: [Info.Model]) -> [(Provider, [String])] {
        modelsByProviderID(models).map { group in
            let provider = catalog.providers.first { $0.id == group.providerID } ?? Provider(knownOnlyByID: group.providerID)
            return (provider, group.modelIDs)
        }
    }

    private func endpointsRows(info: Info, model: Info.Model) -> some View {
        let rank = { (api: Info.API) in api.kinds == nil ? 0 : api.method == "POST" ? 1 : 2 }
        return VStack(spacing: 0) {
            ForEach(Array(info.apis.filter { model.apis.contains($0.path) }
                .sorted { rank($0) < rank($1) }.enumerated()), id: \.element) { index, api in
                if index > 0 { RowDivider() }
                HStack(spacing: 10) {
                    Text(api.method).font(.code(0.731, .semibold)).tracking(0.2)
                        .foregroundStyle(api.method == "POST" ? Ink.data : Ink.muted)
                        .frame(width: Self.endpointMethodWidthPoints, alignment: .leading)
                    Text(api.path).font(.code()).textSelection(.enabled).lineLimit(1)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 16)
                .frame(minHeight: Self.endpointRowHeightPoints)
            }
        }
    }
}

private struct CodeBlock: View {
    private static let codeFontScale: CGFloat = 0.885
    private static let codeLineSpacingPoints: CGFloat = 3.5
    private static let verticalCodePaddingPoints: CGFloat = 14

    let snippets: [(String, String)]
    let current: String
    let headerHeightPoints: CGFloat
    let pick: (String) -> Void

    var body: some View {
        let code = snippets.first { $0.0 == current }?.1 ?? ""

        VStack(spacing: 0) {
            HStack(spacing: 4) {
                ForEach(snippets, id: \.0) { name, _ in
                    let isSelected = name == current
                    Button { pick(name) } label: {
                        Text(name)
                            .font(.ui(0.846, isSelected ? .medium : .regular))
                            .foregroundStyle(isSelected ? Ink.fg : Ink.muted)
                            .padding(.horizontal, 9)
                            .frame(height: 24)
                            .bg(isSelected ? Ink.control : .clear, in: .rect(cornerRadius: 6))
                            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(isSelected ? Ink.line : .clear, lineWidth: 0.75))
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                }
                Spacer(minLength: 8)
                CopyButton { code }
            }
            .padding(.leading, 14)
            .padding(.trailing, 10)
            .frame(height: headerHeightPoints)
            .background(Ink.codeHeader)

            Rectangle().fill(Ink.line).frame(height: 1)

            Text(Snippets.highlight(code))
                .font(.code(Self.codeFontScale))
                .lineSpacing(Self.codeLineSpacingPoints)
                .foregroundStyle(Ink.fg)
                .textSelection(.enabled)
                .padding(.horizontal, 16)
                .padding(.vertical, Self.verticalCodePaddingPoints)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .background(Ink.codeCanvas)
        }
    }
}

private struct APIKeyCell: View {
    @Binding var key: String
    @State private var isRevealed = false
    @State private var draftKey: String?
    @State private var isConfirmingRemoval = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(L("API key")).font(.ui(0.846, .medium)).foregroundStyle(Ink.muted)
            HStack(spacing: 6) {
                if let draft = draftKey {
                    TextField("", text: Binding(get: { draft }, set: { draftKey = $0 })).textFieldStyle(Field(mono: true))
                        .onSubmit { Task { await save(draft) } }
                    Button(L("Save")) { Task { await save(draft) } }.primaryAction()
                    Button(L("Cancel")) { draftKey = nil }.buttonStyle(Secondary()).keyboardShortcut(.cancelAction)
                } else if key.isEmpty {
                    Text(L("Not required: any value works")).foregroundStyle(Ink.fgSecondary)
                    Spacer()
                    Button(L("Set a key")) { draftKey = Self.newKey() }.buttonStyle(Secondary())
                } else {
                    Text(isRevealed ? key : key.count < 12 ? String(repeating: "•", count: 8) : key.prefix(3) + "…" + key.suffix(4))
                        .font(.code(1)).textSelection(.enabled).lineLimit(1)
                    Spacer(minLength: 4)
                    Button { isRevealed.toggle() } label: { Image(systemName: isRevealed ? "eye.slash" : "eye").font(.system(size: 12.5)) }
                        .buttonStyle(.borderless).help(isRevealed ? L("Hide key") : L("Show key"))
                    CopyButton { key }
                    Button(L("Change")) { draftKey = Self.newKey() }.buttonStyle(.borderless)
                    Button(L("Remove")) { isConfirmingRemoval = true }.buttonStyle(.borderless).foregroundStyle(Ink.muted)
                }
            }
            .frame(minHeight: 28)
            .confirm(isPresented: $isConfirmingRemoval, title: L("Remove Loom's API key?"), action: L("Remove")) { Task { await save("") } } content: {
                Text(L("Clients can then call Loom with any key, or none."))
            }
            if let error { Text(error).font(.ui(0.885)).foregroundStyle(Ink.bad) }
        }
    }

    static func newKey() -> String {
        "sk-loom-" + (0..<16).map { _ in String(format: "%02x", UInt8.random(in: 0...255)) }.joined()
    }

    private func save(_ value: String) async {
        do {
            try await API.send("PUT", "/config/api-key", json: API.body(["key": value.trimmingCharacters(in: .whitespaces)]))
            key = value.trimmingCharacters(in: .whitespaces)
            draftKey = nil
            isConfirmingRemoval = false
            error = nil
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

enum Snippets {
    private static let placeholderKey = "loom"

    static func `for`(_ model: Info.Model, base: String, mcpURL: String?, key: String, serves: (Info.Model, Proto) -> Bool) -> [(String, String)] {
        if let mcpURL { return mcpRegistration(mcpURL, key: key) }
        let lines = { (parts: [String]) in parts.joined(separator: "\n") }
        let key = key.isEmpty ? placeholderKey : key
        let curl = { (path: String, body: [String]) in
            lines(["curl \(base)\(path) \\", "  -H \"Authorization: Bearer \(key)\" \\", "  -H \"Content-Type: application/json\" \\", "  -d '{"]
                + body.map { "    " + $0 } + ["  }'"])
        }
        let python = { (rest: [String]) in
            lines(["from openai import OpenAI", "", "client = OpenAI(", "    base_url=\"\(base)\",", "    api_key=\"\(key)\",", ")", ""] + rest)
        }
        let kind = model.kind
        let root = base.hasSuffix("/v1") ? String(base.dropLast(3)) : base // for SDKs that add /v1 themselves
        let decide = python(["r = client.decisions.create(", "    model=\"\(model.id)\",", "    input=\"I was charged twice. Please help ASAP.\",",
                             "    questions=[{\"type\": \"predicate\", \"name\": \"billing\", \"instructions\": \"Is this about billing?\"}],",
                             ")", "print(r.answers[0].probability)"])
        if kind == .decision && serves(model, .decisions) {
            return [
                ("curl", curl("/decisions", ["\"model\": \"\(model.id)\",", "\"input\": \"I was charged twice. Please help ASAP.\",", "\"questions\": [",
                                             "  {\"type\": \"predicate\", \"name\": \"billing\", \"instructions\": \"Is this about billing?\"}", "]"])),
                ("Python", decide),
            ]
        }
        if kind == .decision {
            return [
                ("curl", curl("/systemone", ["\"model\": \"\(model.id)\",", "\"state\": \"I was charged twice. Please help ASAP.\",", "\"questions\": {",
                                             "  \"billing\": {\"type\": \"noul\", \"instructions\": \"Is this about billing?\"}", "}"])),
                ("Python", lines(["from typesafe_sdk import Noul, TypeSafeClient", "", "client = TypeSafeClient(", "    base_url=\"\(root)\",",
                                  "    api_key=\"\(key)\",", "    model=\"\(model.id)\",", ")", "",
                                  "r = client.system_one(", "    \"I was charged twice. Please help ASAP.\",",
                                  "    {\"billing\": Noul(instructions=\"Is this about billing?\")},", ")", "print(r.nouls[\"billing\"].noul)"])),
                ("env", lines(["export TYPESAFE_BASE_URL=\(root)", "export TYPESAFE_API_KEY=\(key)", "export TYPESAFE_DEFAULT_MODEL=\(model.id)"])),
            ]
        }
        var snippets: [(String, String)] = []
        if serves(model, .chat) {
            snippets += [
                ("curl", curl("/chat/completions", ["\"model\": \"\(model.id)\",", "\"messages\": [", "  {\"role\": \"user\", \"content\": \"Hello\"}", "]"])),
                ("Python", python(["r = client.chat.completions.create(", "    model=\"\(model.id)\",", "    messages=[{\"role\": \"user\", \"content\": \"Hello\"}],",
                                   ")", "print(r.choices[0].message.content)"])),
                ("Node", lines(["import OpenAI from \"openai\";", "", "const client = new OpenAI({", "  baseURL: \"\(base)\",", "  apiKey: \"\(key)\",", "});", "",
                                "const r = await client.chat.completions.create({", "  model: \"\(model.id)\",", "  messages: [{ role: \"user\", content: \"Hello\" }],",
                                "});", "console.log(r.choices[0].message.content);"])),
            ]
        }
        if serves(model, .responses) {
            snippets.append(("Responses", python(["r = client.responses.create(", "    model=\"\(model.id)\",", "    input=\"Hello\",", ")", "print(r.output_text)"])))
        }
        if serves(model, .decisions) {
            snippets.append(("Decisions", decide))
        }
        if serves(model, .anthropic) {
            snippets.append(("Anthropic", lines(["from anthropic import Anthropic", "", "client = Anthropic(",
                                            "    base_url=\"\(root)\",", "    api_key=\"\(key)\",", ")", "",
                                            "r = client.messages.create(", "    model=\"\(model.id)\",", "    max_tokens=1024,",
                                            "    messages=[{\"role\": \"user\", \"content\": \"Hello\"}],", ")", "print(r.content[-1].text)"])))
        }
        snippets.append(("env", lines(["export OPENAI_BASE_URL=\(base)", "export OPENAI_API_KEY=\(key)", "export OPENAI_MODEL=\(model.id)"])))
        return snippets
    }

    private static func mcpRegistration(_ mcpURL: String, key: String) -> [(String, String)] {
        let authorization = "Bearer \(key)"
        let claude = ["claude mcp add --transport http loom \(mcpURL)"] + (key.isEmpty ? [] : ["  --header \"Authorization: \(authorization)\""])
        let codex = ["# ~/.codex/config.toml: a generation can take minutes, longer than Codex's default tool timeout",
                     "[mcp_servers.loom]", "url = \"\(mcpURL)\""]
            + (key.isEmpty ? [] : ["http_headers = { Authorization = \"\(authorization)\" }"]) + ["tool_timeout_sec = 300"]
        let server = ["      \"type\": \"http\",", "      \"url\": \"\(mcpURL)\"" + (key.isEmpty ? "" : ",")]
            + (key.isEmpty ? [] : ["      \"headers\": { \"Authorization\": \"\(authorization)\" }"])
        return [("Claude Code", claude.joined(separator: " \\\n")),
                ("Codex", codex.joined(separator: "\n")),
                ("JSON", (["{", "  \"mcpServers\": {", "    \"loom\": {"] + server + ["    }", "  }", "}"]).joined(separator: "\n"))]
    }

    private static let highlightRules: [(regex: NSRegularExpression, color: Color)] = [
        (#"(?:-[HdF]\b|\b(?:OPENAI|TYPESAFE)_[A-Z0-9_]+\b|\b[a-zA-Z_][a-zA-Z0-9_]*(?==))"#, Ink.codeParameter),
        (#"\b(?:OpenAI|TypeSafeClient|Anthropic|Noul|print|console|open|save|create|generate|edit|system_one|b64decode|urlopen|read|write|log)\b"#, Ink.codeSymbol),
        (#"\b(?:from|import|const|await|export|def|if|else|new|curl)\b"#, Ink.codeKeyword),
        (#""[^"\n]*"|'[^'\n]*'"#, Ink.codeString),
        (#"(?m)^[ \t]*#[^\n]*$"#, Ink.codeComment),
    ].map { pattern, color in
        (try! NSRegularExpression(pattern: pattern), color)
    }

    static func highlight(_ code: String) -> AttributedString {
        var highlighted = AttributedString(code)
        let codeAsNSString = code as NSString
        for rule in highlightRules {
            for match in rule.regex.matches(in: code, range: NSRange(location: 0, length: codeAsNSString.length)) {
                if let codeRange = Range(match.range, in: code), let highlightedRange = Range(codeRange, in: highlighted) {
                    highlighted[highlightedRange].foregroundColor = rule.color
                }
            }
        }
        return highlighted
    }
}
