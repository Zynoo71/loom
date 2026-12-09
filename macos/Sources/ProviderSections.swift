import AppKit
import SwiftUI

/// A FormSection is drawn as a card of labelled rows. The sections know no vendor: the editor gives each what
/// ProviderForm says it asks for.
protocol FormSection: View {}

extension FormSection {
    func formCard<C: View>(@ViewBuilder _ content: () -> C) -> some View {
        Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 9) { content() }
            .padding(.horizontal, 18).padding(.vertical, 16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .card()
    }

    func row<C: View>(_ label: String, top: Bool = false, @ViewBuilder _ content: () -> C) -> some View {
        GridRow(alignment: top ? .top : .center) {
            Text(label).font(.ui(0.962)).foregroundStyle(Ink.fgSecondary).frame(width: 84, alignment: .leading).padding(.top, top ? 3 : 0)
            content().frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    func hint(_ text: String) -> some View {
        GridRow {
            Color.clear.frame(width: 84, height: 1)
            Text(text).font(.ui(0.846)).foregroundStyle(Ink.muted).padding(.top, -4)
        }
    }
}

struct EndpointsCard: FormSection {
    let endpoints: [APIFormat]
    @Binding var urls: [APIFormat: String]
    let prompt: (APIFormat) -> String

    var body: some View {
        SectionTitle(text: endpoints.count == 1 ? L("Base URL") : L("Base URLs"))
        formCard {
            ForEach(endpoints) { format in
                row(format.label) {
                    TextField("", text: Binding(get: { urls[format] ?? "" }, set: { urls[format] = $0 }), prompt: Text(prompt(format))).textFieldStyle(Field(mono: true))
                }
            }
        }
    }
}

/// The keys are called tokens where the vendor calls them so; the account they belong to is asked for where the
/// preset's URLs are made from one.
struct KeysCard: FormSection {
    struct KeyRow: Identifiable {
        let id = UUID()
        var env: String
        var value = ""
        var note: String
        var shown = false
    }

    @Binding var keys: [KeyRow]
    let states: [String: ConfigState.KeyState]
    let token: Bool
    let account: (label: String, value: Binding<String>)?
    @State private var revealedSavedKeys: [String: String] = [:]
    @State private var revealingEnvs: Set<String> = []

    var body: some View {
        let addLabel = keys.isEmpty ? (token ? L("Add token") : L("Add key")) : (token ? L("Add backup token") : L("Add backup key"))
        let keyHint: String = {
            if keys.isEmpty { return token ? L("No token needed") : L("No key needed") }
            let kept = token ? L("Tokens are kept in the .env next to providers.json; leave one empty to keep it.")
                : L("Keys are kept in the .env next to providers.json; leave one empty to keep it.")
            guard keys.count > 1 else { return kept }
            return kept + (token
                ? L(" Backups are tried in order while the tokens above rest after a refusal (401, 402, 403) or a rate limit (429).")
                : L(" Backups are tried in order while the keys above rest after a refusal (401, 402, 403) or a rate limit (429)."))
        }()
        SectionTitle(text: account != nil ? L("Account") : token ? L("API token") : L("API key"))
        formCard {
            if let account {
                row(Self.accountLabel(account.label)) { TextField("", text: account.value).textFieldStyle(Field(mono: true)) }
            }
            ForEach(Array(keys.enumerated()), id: \.element.id) { index, key in
                row(index == 0 ? (token ? L("API token") : L("Key")) : index == 1 ? L("Backups") : "") { keyRow(key.id) }
            }
            row("") {
                VStack(alignment: .leading, spacing: 2) {
                    Button { keys.append(KeyRow(env: "", note: "")) } label: {
                        HStack(spacing: 5) { Image(systemName: "plus").font(.system(size: 11, weight: .semibold)); Text(addLabel) }
                    }
                    .buttonStyle(.borderless).padding(.leading, -6)
                    Text(keyHint)
                        .font(.ui(0.846)).foregroundStyle(Ink.muted).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .onChange(of: states) { revealedSavedKeys.removeAll() }
    }

    static func accountLabel(_ label: String) -> String {
        switch label {
        case "Account ID": L("Account ID")
        case "Resource name": L("Resource name")
        default: label
        }
    }

    private func changeKey(_ id: UUID, _ change: (inout KeyRow) -> Void) {
        if let index = keys.firstIndex(where: { $0.id == id }) { change(&keys[index]) }
    }

    private func keyRow(_ id: UUID) -> some View {
        let key = keys[keys.firstIndex { $0.id == id } ?? 0]
        let saved = key.env.isEmpty ? nil : states[key.env]
        let isSaved = saved != nil && saved?.source != "unset"
        let revealedSaved = key.value.isEmpty ? revealedSavedKeys[key.env] : nil
        let placeholder = saved?.hint ?? (saved?.source == "dotenv" ? L("in .env") : saved?.source == "env" ? L("from environment") : "sk-…")
        // A key has no whitespace: what is pasted with it (a line break, mostly) is dropped from the value, and the field
        // stays one line (lineLimit), as one being edited does not take the value back.
        let value = Binding(get: { keys.first { $0.id == id }?.value ?? "" }, set: { typed in
            changeKey(id) { $0.value = typed.filter { !$0.isWhitespace } }
        })
        let note = Binding(get: { keys.first { $0.id == id }?.note ?? "" }, set: { typed in changeKey(id) { $0.note = typed } })
        let isEyeOpen = revealedSaved != nil || (!key.value.isEmpty && key.shown)
        let eyeHelp = isEyeOpen
            ? (token ? L("Hide token") : L("Hide key"))
            : (token ? L("Show token") : L("Show key"))
        let canToggleEye = !key.value.isEmpty || isSaved
        return HStack(alignment: revealedSaved != nil ? .top : .center, spacing: 8) {
            if let revealedSaved {
                HStack(alignment: .top, spacing: 6) {
                    Text(revealedSaved)
                        .font(.code())
                        .foregroundStyle(Ink.fg)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 4)
                    CopyButton { revealedSaved }
                    Button { revealedSavedKeys.removeValue(forKey: key.env) } label: {
                        Image(systemName: "eye.slash").font(.system(size: 12))
                    }
                    .buttonStyle(.borderless).scaleEffect(0.86).help(eyeHelp)
                }
                .padding(.horizontal, 9).padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .leading)
                .controlSurface(radius: 7)
            } else {
                ZStack(alignment: .trailing) {
                    Group {
                        if key.shown { TextField("", text: value, prompt: Text(placeholder)) } else { SecureField("", text: value, prompt: Text(placeholder)) }
                    }
                    .lineLimit(1)
                    .textFieldStyle(Field(mono: true, trailingButtonClearance: canToggleEye ? 28 : 0))
                    if canToggleEye {
                        Button {
                            if !key.value.isEmpty {
                                changeKey(id) { $0.shown.toggle() }
                            } else {
                                revealSavedKey(key.env)
                            }
                        } label: {
                            Image(systemName: isEyeOpen ? "eye.slash" : "eye").font(.system(size: 12))
                        }
                        .buttonStyle(.borderless).scaleEffect(0.86).padding(.trailing, 6).help(eyeHelp)
                    }
                }
            }
            TextField("", text: note, prompt: Text(L("Note (optional)"))).textFieldStyle(Field()).frame(width: 150)
            Button { keys.removeAll { $0.id == id } } label: { Image(systemName: "xmark").font(.system(size: 10, weight: .semibold)) }
                .buttonStyle(.borderless).frame(width: 24).help(L("Remove"))
        }
    }

    private func revealSavedKey(_ env: String) {
        guard !env.isEmpty, !revealingEnvs.contains(env) else { return }
        revealingEnvs.insert(env)
        Task {
            defer { revealingEnvs.remove(env) }
            if let value = try? await ConfigState.revealKey(env), !value.isEmpty {
                revealedSavedKeys[env] = value
            }
        }
    }
}

struct CLICard: FormSection {
    let name: String // the CLI's, Dreamina's say
    @Binding var command: String
    let prompt: String
    let status: CLIStatus?
    let checking: Bool
    var readOnly = false
    let check: () async -> Void

    private var effectiveCommand: String { command.trimmingCharacters(in: .whitespaces).ifEmpty(prompt) }

    var body: some View {
        let effective = effectiveCommand
        SectionTitle(text: "CLI")
        formCard {
            row(L("Command")) {
                if readOnly {
                    HStack(spacing: 8) {
                        Text(effective).font(.code(0.923)).textSelection(.enabled).lineLimit(1)
                        Spacer(minLength: 0)
                        if !effective.isEmpty { CopyButton { effective } }
                    }
                } else {
                    TextField("", text: $command, prompt: Text(prompt)).textFieldStyle(Field(mono: true)).onSubmit { Task { await check() } }
                }
            }
            row(L("Status"), top: true) { statusView }
            hint(L("No API key: the CLI signs in on its own."))
        }
    }

    @ViewBuilder private var statusView: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                if let status {
                    if status.error != nil {
                        Pill(state: .bad, label: L("Failing"))
                    } else if status.logged_in == true {
                        let credits = (status.credits ?? 0).formatted()
                        Pill(state: .ok, label: L("Logged in · \(credits) credits"))
                    } else {
                        Pill(state: .warn, label: L("Not logged in"))
                    }
                } else if checking {
                    Pill(state: .idle, label: L("Checking…"))
                }
                if checking { ProgressView().controlSize(.mini).help(L("Checking…")) }
            }
            if let status {
                if let tool = status.tool, tool != "dreamina", !effectiveCommand.hasSuffix(tool) {
                    Text(L("Runs through \(tool): the Dreamina CLI is not installed or not logged in on this machine."))
                        .font(.ui(0.885)).foregroundStyle(Ink.muted).fixedSize(horizontal: false, vertical: true)
                }
                if let message = status.error { Text(message).font(.ui(0.885)).foregroundStyle(Ink.bad).textSelection(.enabled) }
                if let login = status.login, !login.isEmpty {
                    Text(L("Run this in a terminal to log in:")).font(.ui(0.885)).foregroundStyle(Ink.muted)
                    commandLine(login)
                }
                if let latest = status.latest, !latest.isEmpty {
                    let updateNotice = L("\(name) CLI \(latest) is out; this machine has \(status.version ?? L("an older one")). To update, run this in a terminal:")
                    Text(updateNotice)
                        .font(.ui(0.885)).foregroundStyle(Ink.muted).help(status.notes ?? "").fixedSize(horizontal: false, vertical: true)
                    if let updateCommand = status.update { commandLine(updateCommand) }
                }
                if !checking && (status.error != nil || status.logged_in != true || status.latest != nil) {
                    Button(L("Check again")) { Task { await check() } }.buttonStyle(.borderless).padding(.leading, -6)
                }
            }
        }
    }

    private func commandLine(_ line: String) -> some View {
        HStack(spacing: 4) {
            Text(line).font(.code()).textSelection(.enabled).lineLimit(1)
            Spacer(minLength: 0)
            CopyButton { line }
        }
        .padding(.leading, 10).padding(.trailing, 2).padding(.vertical, 2)
        .controlSurface(radius: 7)
    }
}

struct ModelsCard: View {
    struct ModelRow: Identifiable {
        let id = UUID()
        var name: String
        var upstream: String
        var kind: String
    }

    struct Fetched {
        var models: [FetchedModel]
        var picked: Set<FetchedModel> = []
        var filter = ""

        /// It leaves out what is here already, by public or upstream name: adding it again would repeat a public
        /// name, or expose one upstream model twice.
        init(_ fetched: [FetchedModel], have: [ModelRow]) {
            let publicNames = Set(have.map(\.name))
            let upstreamNames = Set(have.map { row in row.upstream.ifEmpty(row.name) })
            models = fetched.filter { model in
                let upstreamName = model.upstream.flatMap { $0.isEmpty ? nil : $0 } ?? model.id
                return !publicNames.contains(model.id) && !upstreamNames.contains(upstreamName)
            }
        }
        var rows: [ModelRow] {
            models.filter { picked.contains($0) }.map { model in ModelRow(name: model.id, upstream: model.upstream ?? "", kind: model.kind ?? "") }
        }
    }

    @Binding var models: [ModelRow]
    @Binding var fetched: Fetched?
    let kinds: [ModelKind]
    let autoKind: (ModelRow) -> ModelKind?
    let fetching: Bool
    let fetchError: String?
    let fetch: () async -> Void

    var body: some View {
        SectionTitle(text: L("Models"))
        VStack(alignment: .leading, spacing: 10) {
            if !models.isEmpty {
                VStack(spacing: 6) {
                    HStack(spacing: 6) {
                        Text(L("Public name")).padding(.leading, 9).frame(maxWidth: .infinity, alignment: .leading)
                        Text(L("Upstream name")).padding(.leading, 9).frame(maxWidth: .infinity, alignment: .leading)
                        Text(L("Kind")).padding(.leading, 9).frame(width: 140, alignment: .leading)
                        Color.clear.frame(width: 24, height: 1)
                    }
                    .font(.ui(0.808, .medium)).foregroundStyle(Ink.muted)
                    ForEach($models) { $model in
                        let autoLabel = autoKind(model).map { L("auto (\($0.label))") } ?? L("auto")
                        let kindOptions = [("", autoLabel)] + kinds.map { ($0.rawValue, $0.label) }
                        HStack(spacing: 6) {
                            TextField("", text: Self.trimmed($model.name)).textFieldStyle(Field(mono: true))
                            TextField("", text: Self.trimmed($model.upstream), prompt: Text(model.name)).textFieldStyle(Field(mono: true))
                            ChoicePicker(value: $model.kind, options: kindOptions)
                                .frame(width: 140)
                            Button { models.removeAll { $0.id == model.id } } label: { Image(systemName: "xmark").font(.system(size: 10, weight: .semibold)) }
                                .buttonStyle(.borderless).frame(width: 24).help(L("Remove"))
                        }
                    }
                }
            }
            HStack(spacing: 8) {
                Button { models.append(ModelRow(name: "", upstream: "", kind: "")) } label: {
                    HStack(spacing: 6) { Image(systemName: "plus").font(.system(size: 11, weight: .semibold)); Text(L("Add model")) }
                }
                .buttonStyle(Secondary())
                Button(fetching ? L("Fetching…") : L("Fetch model list")) { Task { await fetch() } }.buttonStyle(Secondary()).disabled(fetching)
            }
            if let fetchError { Notice(text: fetchError, state: .bad) }
            if let fetched { pickList(fetched) }
        }
        .padding(.horizontal, 18).padding(.vertical, 16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
    }

    /// A line copied from a terminal or a page ends in a newline, and a one-line field being edited then shows the
    /// empty line after it: the name is taken without the blanks around it.
    private static func trimmed(_ text: Binding<String>) -> Binding<String> {
        Binding(get: { text.wrappedValue }, set: { text.wrappedValue = $0.trimmingCharacters(in: .whitespacesAndNewlines) })
    }

    private static let filterFieldThresholdCount = 12
    private static let pickColumnMinimumWidth: CGFloat = 220
    private static let pickColumnSpacing: CGFloat = 12
    private static let checkboxClearanceWidth: CGFloat = 28
    private static let pickListMaximumHeight: CGFloat = 220

    private static func pickLabel(_ model: FetchedModel) -> AttributedString {
        var label = AttributedString(model.id)
        let kindLabel = model.kind.flatMap { kind in kind.isEmpty ? nil : (ModelKind(rawValue: kind)?.label ?? kind) }
        let upstreamSuffix = model.upstream.map { $0.isEmpty ? "" : " → " + $0 } ?? ""
        let kindSuffix = kindLabel.map { " · " + $0 } ?? ""
        var mutedSuffix = AttributedString(upstreamSuffix + kindSuffix)
        mutedSuffix.foregroundColor = Ink.muted
        label.append(mutedSuffix)
        return label
    }

    private func pickList(_ candidates: Fetched) -> some View {
        let matching = candidates.models.filter { candidates.filter.isEmpty || $0.id.lowercased().contains(candidates.filter.lowercased()) }
        let filter = Binding(get: { fetched?.filter ?? "" }, set: { fetched?.filter = $0 })
        // Columns as wide as the widest label, so none wraps: fewer columns, down to one, when they are long.
        let font = GeistFont.nsMono(size: Type.rem(0.885))
        let widestLabel = matching.map { String(Self.pickLabel($0).characters).size(withAttributes: [.font: font]).width }.max() ?? 0
        return VStack(alignment: .leading, spacing: 8) {
            SectionTitle(text: L("Pick the models to expose")).padding(.top, -6)
            if candidates.models.count > Self.filterFieldThresholdCount {
                TextField(L("Filter \(candidates.models.count) models…"), text: filter).textFieldStyle(Field())
            }
            ScrollView(showsIndicators: false) {
                let columnMinimumWidth = max(Self.pickColumnMinimumWidth, widestLabel.rounded(.up) + Self.checkboxClearanceWidth)
                LazyVGrid(columns: [GridItem(.adaptive(minimum: columnMinimumWidth), spacing: Self.pickColumnSpacing, alignment: .leading)], alignment: .leading, spacing: 1) {
                    if candidates.models.isEmpty { Text(L("Nothing new to add")).foregroundStyle(Ink.muted) }
                    ForEach(matching, id: \.self) { model in
                        Toggle(isOn: Binding(get: { fetched?.picked.contains(model) == true },
                                             set: { isPicked in if isPicked { fetched?.picked.insert(model) } else { fetched?.picked.remove(model) } })) {
                            Text(Self.pickLabel(model)).font(.code()).lineLimit(1).truncationMode(.middle)
                        }
                        .toggleStyle(.checkbox).padding(.vertical, 2)
                    }
                }
                .padding(.horizontal, 10).padding(.vertical, 6)
                .hideAppKitScrollers()
            }
            .scrollIndicators(.never)
            .frame(maxHeight: Self.pickListMaximumHeight)
            .bg(Ink.well, in: .rect(cornerRadius: 9))
            .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Ink.line, lineWidth: 1))
            Button(L("Add selected")) { models += candidates.rows; fetched = nil }.buttonStyle(Secondary()).disabled(candidates.picked.isEmpty)
        }
    }
}
