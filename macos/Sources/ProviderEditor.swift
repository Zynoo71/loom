import AppKit
import SwiftUI

/// ProviderEditor shows the provider at index of providers.json read only, unlocking its form only when Edit is
/// pressed; a new provider (index -1, from a preset or "" for one of your own) starts in the form. Fields the form
/// does not show (headers, forward_headers, rejects …) are kept as they were. A saved provider can still move to its
/// vendor's other site, which is another account: its keys are its own. Keys are written into the .env next to
/// providers.json before fetching models, testing in Edit mode or saving, so those see them.
struct ProviderEditor: FormSection {
    let configState: ConfigState
    let index: Int
    let fromPreset: String?
    var startEditing = false
    var dirty: Binding<Bool> = .constant(false)
    let done: (Bool) -> Void

    typealias KeyRow = KeysCard.KeyRow
    typealias ModelRow = ModelsCard.ModelRow

    /// The form's state is compared normalized, so Save and Revert light up only when something actually changed.
    struct EditorSnapshot: Equatable {
        struct KeySnap: Equatable {
            let env: String
            let value: String
            let note: String
        }

        struct ModelSnap: Equatable {
            let name: String
            let upstream: String
            let kind: String
        }

        let preset: String
        let name: String
        let icon: String
        let providerID: String
        let urls: [APIFormat: String]
        let resource: String
        let cliCommand: String
        let keys: [KeySnap]
        let models: [ModelSnap]
        let pickedFetched: Set<FetchedModel>

        static func make(
            preset: String,
            name: String,
            icon: String,
            providerID: String,
            urls: [APIFormat: String],
            resource: String,
            cliCommand: String,
            keys: [KeyRow],
            models: [ModelRow],
            fetched: ModelsCard.Fetched?
        ) -> EditorSnapshot {
            func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
            var normalizedURLs: [APIFormat: String] = [:]
            for format in APIFormat.urls {
                normalizedURLs[format] = (urls[format] ?? "").trimmingCharacters(in: .whitespaces)
            }
            let normalizedKeys = keys
                .filter { key in !key.env.isEmpty || !trimmed(key.value).isEmpty }
                .map { key in KeySnap(env: key.env, value: trimmed(key.value), note: trimmed(key.note)) }
            let normalizedModels = models
                .filter { !trimmed($0.name).isEmpty }
                .map { model in
                    let publicName = trimmed(model.name), upstreamName = trimmed(model.upstream)
                    return ModelSnap(name: publicName, upstream: upstreamName == publicName ? "" : upstreamName, kind: model.kind)
                }
            return EditorSnapshot(
                preset: preset,
                name: trimmed(name),
                icon: icon,
                providerID: trimmed(providerID),
                urls: normalizedURLs,
                resource: trimmed(resource),
                cliCommand: trimmed(cliCommand),
                keys: normalizedKeys,
                models: normalizedModels,
                pickedFetched: fetched?.picked ?? []
            )
        }

        /// The provider as saving this form writes it: the fields the form does not show (headers, forward_headers,
        /// rejects …) stay as they were, and so does resource unless the preset asks for an account's id. Only the
        /// keys that have a variable already are written.
        func provider(from saved: JSON, pre presetBases: [String: String], oldBase openedOpenAIBase: String,
                      speaks: Set<Proto>, account asksAccountID: Bool) -> JSON {
            var edited = saved
            edited["id"] = .string(providerID)
            edited["name"] = name.isEmpty ? nil : .string(name)
            edited["preset"] = preset.isEmpty ? nil : .string(preset)
            // Each OpenAI protocol the provider speaks gets the OpenAI base: one the preset has needs no line unless the
            // base is your own (not the preset's), and an address written by hand that differs from the others (Zhipu's
            // Responses, say) is kept.
            let presetOpenAIBase = APIFormat.openai.protos.compactMap { presetBases[$0.rawValue] }.first ?? ""
            let typedOpenAIBase = urls[.openai] ?? ""
            let isOwnBase = !typedOpenAIBase.isEmpty && typedOpenAIBase != presetOpenAIBase
            for proto in APIFormat.openai.protos {
                var written = ""
                if speaks.contains(proto) && (isOwnBase || presetBases[proto.rawValue] == nil) {
                    if let handWritten = saved.nonEmptyString(proto.field), handWritten != openedOpenAIBase {
                        written = handWritten
                    } else {
                        written = typedOpenAIBase.ifEmpty(presetOpenAIBase)
                    }
                }
                edited[proto.field] = written.isEmpty ? nil : .string(written)
            }
            // Each other format has one protocol, and its field the URL typed.
            for format in APIFormat.urls where format != .openai {
                let typedURL = urls[format] ?? ""
                edited[format.protos[0].field] = typedURL.isEmpty ? nil : .string(typedURL)
            }
            if asksAccountID { edited["resource"] = resource.isEmpty ? nil : .string(resource) }
            edited[Proto.dreamina.field] = cliCommand.isEmpty ? nil : .string(cliCommand)
            // key_env is always a list: a name, or {env, note} for a key with a note.
            let keysWithVariable = keys.filter { !$0.env.isEmpty }
            edited["key_env"] = keysWithVariable.isEmpty ? nil : .array(keysWithVariable.map { key in
                key.note.isEmpty ? .string(key.env) : .object([("env", .string(key.env)), ("note", .string(key.note))])
            })
            edited["models"] = .array(models.map { model in
                var fields: [(String, JSON)] = [("id", .string(model.name))]
                if !model.upstream.isEmpty { fields.append(("upstream", .string(model.upstream))) }
                if !model.kind.isEmpty { fields.append(("kind", .string(model.kind))) }
                return fields.count == 1 ? .string(model.name) : .object(fields)
            })
            edited["icon"] = icon.isEmpty ? nil : .string(icon)
            return edited.moving(["id", "name", "icon"])
        }
    }

    @State private var provider: JSON = .object([])
    @State private var preset = ""
    @State private var name = ""
    @State private var icon = ""
    @State private var providerID = ""
    @State private var idTouched = false
    @State private var urls: [APIFormat: String] = [:]
    @State private var openedOpenAIBase = ""
    @State private var resource = ""
    @State private var cliCommand = ""
    @State private var keys: [KeyRow] = []
    @State private var keyStates: [String: ConfigState.KeyState] = [:]
    @State private var models: [ModelRow] = []
    @State private var planModels: [String] = []
    @State private var fetched: ModelsCard.Fetched?
    @State private var isFetching = false
    @State private var fetchError: String?
    @State private var problem: SaveProblem?
    @State private var isConfirmingDelete = false
    @State private var isConfirmingRename = false
    @State private var isConfirmingDiscard = false
    @State private var isSaving = false
    @State private var isEditing = false
    @State private var baseline: EditorSnapshot?
    @State private var keysWritten = false
    @State private var cliStatus: CLIStatus?
    @State private var isCheckingCLI = false
    @State private var isReady = false
    private var catalog: Catalog { Catalog.shared }

    private var isNew: Bool { index < 0 }
    private var renamedID: String? {
        let typedID = providerID.trimmingCharacters(in: .whitespacesAndNewlines)
        return !isNew && !typedID.isEmpty && typedID != provider.id ? typedID : nil
    }
    private var takenIDs: [String] { configState.providers.enumerated().filter { $0.offset != index }.map { $0.element.id } }
    private var presetBases: [String: String] { configState.presets[preset] ?? [:] }
    private var filledPresetBases: [String: String] {
        presetBases.mapValues { Presets.filled($0, resource.trimmingCharacters(in: .whitespaces)) }
    }
    private var shape: ProviderForm { ProviderForm(preset: preset, bases: presetBases, saved: { provider.nonEmptyString($0) }) }
    private var asksAccountID: Bool { if case .account = shape.connection { true } else { false } }
    /// The bases are looked up by the format's protocols' names: the preset's keys and, for OpenAI's protocols,
    /// their providers.json fields too.
    private func firstBase(of format: APIFormat = .openai, _ baseNamed: (String) -> String?) -> String {
        format.protos.compactMap { baseNamed($0.rawValue) }.first ?? ""
    }
    private func trimmedURL(_ format: APIFormat) -> String { (urls[format] ?? "").trimmingCharacters(in: .whitespaces) }
    private var isTestRunning: Bool { if case .running = catalog.tests[provider.id] { true } else { false } }

    private var currentSnapshot: EditorSnapshot {
        EditorSnapshot.make(
            preset: preset,
            name: name,
            icon: icon,
            providerID: providerID,
            urls: urls,
            resource: resource,
            cliCommand: cliCommand,
            keys: keys,
            models: models,
            fetched: fetched
        )
    }

    private var isDirty: Bool {
        guard isReady, let baseline else { return false }
        return currentSnapshot != baseline
    }

    nonisolated static func canSave(isNew: Bool, providerID: String, isDirty: Bool, keysWritten: Bool) -> Bool {
        let trimmedID = providerID.trimmingCharacters(in: .whitespacesAndNewlines)
        return isNew ? !trimmedID.isEmpty : (isDirty || keysWritten)
    }

    var body: some View {
        let displayName = Presets.displayName(id: provider.id, name: provider.nonEmptyString("name"), preset: provider.preset)
        let inEditMode = isNew || isEditing
        VStack(spacing: 0) {
            header(displayName: displayName, inEditMode: inEditMode)
                .padding(.horizontal, 24).padding(.top, 18).padding(.bottom, 12)
            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: 12) {
                    if isReady {
                        if inEditMode {
                            form
                        } else {
                            ProviderOverview(
                                provider: provider, displayName: displayName, shape: shape, preset: preset, resource: resource,
                                url: trimmedURL, presetURL: { format in firstBase(of: format) { filledPresetBases[$0] } }, keyStates: keyStates,
                                cliName: name.ifEmpty(providerID), cliCommand: cliCommand, cliPrompt: presetBases[Proto.dreamina.rawValue] ?? "",
                                cliStatus: cliStatus, cliChecking: isCheckingCLI, checkCLI: checkCLI, edit: enterEdit
                            )
                        }
                    }
                }
                .padding(.horizontal, 24).padding(.top, 4).padding(.bottom, 24)
                .frame(maxWidth: 760, alignment: .leading)
                .frame(maxWidth: .infinity, alignment: .leading)
                .hideAppKitScrollers()
            }
            .scrollIndicators(.never)
            if inEditMode {
                Rectangle().fill(Ink.line).frame(height: 1)
                if let problem { SaveProblemView(problem: problem) { done(false) }.padding(.horizontal, 24).padding(.top, 12) }
                HStack(spacing: 8) { footer }.padding(.horizontal, 24).padding(.vertical, 12)
            }
        }
        .onAppear {
            isEditing = isNew || startEditing
            setUp()
        }
        .onDisappear { dirty.wrappedValue = false }
        .onChange(of: name) { suggestID() }
        .onChange(of: isDirty) { _, isDirtyNow in dirty.wrappedValue = (isNew || isEditing) && isDirtyNow }
        .onChange(of: isEditing) { _, isEditingNow in dirty.wrappedValue = isEditingNow && isDirty }
        .confirm(isPresented: $isConfirmingDelete, title: L("Delete \(displayName)?"),
                 action: L("Delete")) { Task { await delete() } } content: { DeleteNote(configState: configState, id: provider.id) }
        .confirm(isPresented: $isConfirmingRename, title: L("Rename \(provider.id) to \(renamedID ?? "")?"),
                 action: L("Rename"), destructive: false) {
            Task { await save() }
        } content: { Text(renameNote(renamedID ?? "")) }
        .confirm(isPresented: $isConfirmingDiscard, title: L("Discard unsaved changes?"),
                 action: L("Discard")) {
            discardAndExit()
        } content: {
            Text(isNew
                 ? L("Your unsaved provider configuration will be lost.")
                 : L("Your unsaved edits to \(displayName) will be lost."))
        }
    }

    @ViewBuilder private func header(displayName: String, inEditMode: Bool) -> some View {
        let shape = shape
        HStack(spacing: 12) {
            Logo(icon: icon.isEmpty ? autoIcon : icon, title: name.ifEmpty(providerID).ifEmpty("?"), size: 36)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    Text(isNew ? name.ifEmpty(L("Add provider")) : displayName)
                        .font(.ui(1.23, .semibold)).lineLimit(1)
                    if !isNew && inEditMode {
                        if isDirty || keysWritten {
                            Pill(state: .warn, label: L("Unsaved changes"))
                        } else {
                            Tag(text: L("Editing"), accent: true)
                        }
                    }
                }
                Text(isNew ? L("New provider") : Presets.host(of: { provider.nonEmptyString($0) }, preset: filledPresetBases).ifEmpty(provider.id))
                    .font(.ui(0.885)).foregroundStyle(Ink.muted).lineLimit(1)
            }
            Spacer(minLength: 12)
            if !isNew && !inEditMode {
                if shape.testable {
                    if let verdict = catalog.verdict(provider.id), !isTestRunning {
                        Pill(state: verdict.state, label: verdict.label, tip: verdict.tip)
                    }
                    Button(isTestRunning ? L("Testing…") : L("Test")) {
                        Task { await catalog.runTest(provider.id) }
                    }
                    .buttonStyle(Secondary())
                    .controlSize(.large)
                    .disabled(isTestRunning)
                }
                Button { enterEdit() } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "pencil").font(.system(size: 11.5, weight: .semibold))
                        Text(L("Edit"))
                    }
                }
                .buttonStyle(Secondary())
                .controlSize(.large)
            }
        }
    }

    @ViewBuilder private var form: some View {
        let shape = shape
        formCard {
            if !preset.isEmpty {
                row(L("Preset")) {
                    HStack(spacing: 9) {
                        Logo(icon: Presets.logo(preset), title: Presets.siteName(preset), size: 28)
                        Text(Presets.siteName(preset))
                        Spacer(minLength: 0)
                        Text(Presets.host(of: { typedBase($0) }, preset: filledPresetBases)).font(.ui(0.846)).foregroundStyle(Ink.muted)
                    }
                }
                if tilePlans.count > 1 {
                    row(L("Plan")) {
                        Seg(options: tilePlans.map { plan in (plan.preset, plan.label + (isEverySiteAdded(of: plan) ? L(" · added") : "")) },
                            value: Binding(get: { Presets.vendor(preset) }, set: { pickPlan($0) }),
                            disabled: { planPreset in Presets.plan(planPreset).map { isEverySiteAdded(of: $0.0) } ?? false })
                    }
                }
                if let (plan, _) = Presets.plan(preset), sites(plan).count == 2 {
                    row(L("Region")) {
                        Seg(options: sites(plan).map { site in
                                (site, (site.hasSuffix(Presets.global) ? L("Global") : L("China")) + (isSiteAdded(site) ? L(" · added") : ""))
                            },
                            value: Binding(get: { preset }, set: { site in if !isSiteAdded(site) { setPreset(site) } }),
                            disabled: { isSiteAdded($0) })
                    }
                }
                if !isNew && preset != (provider.preset ?? "") { hint(L("The other site is another account: its keys are its own.")) }
                if let note = Presets.plan(preset)?.0.note { hint(Self.localizedPlanNote(note)) }
                hint(L("Models are named \(providerID)/<model>."))
            } else {
                row(L("Display name")) { TextField("", text: $name).textFieldStyle(Field()) }
                row(L("Icon")) { IconPicker(icon: $icon, auto: autoIcon, title: name.ifEmpty(providerID).ifEmpty("?"), icons: configState.icons) }
                row("ID") {
                    TextField("", text: Binding(get: { providerID }, set: { providerID = $0; idTouched = true })).textFieldStyle(Field(mono: true))
                }
                if let renamedID {
                    hint(renameNote(renamedID))
                } else {
                    hint(isNew
                         ? L("Used in model names (id/model).")
                         : L("Used in model names (id/model). Changing it renames them wherever Loom keeps them."))
                }
            }
        }

        switch shape.connection {
        case .cli:
            CLICard(name: name.ifEmpty(providerID), command: $cliCommand, prompt: presetBases[Proto.dreamina.rawValue] ?? "", status: cliStatus, checking: isCheckingCLI) { await checkCLI() }
        case .account(let label):
            // No base URLs are asked for: the preset's are fixed but for the account (a URL written by hand in
            // providers.json is kept).
            KeysCard(keys: $keys, states: keyStates, token: shape.token, account: (label, $resource))
        case .urls(let endpoints):
            EndpointsCard(endpoints: endpoints, urls: $urls) { format in firstBase(of: format) { filledPresetBases[$0] } }
            KeysCard(keys: $keys, states: keyStates, token: shape.token, account: nil)
        }

        let typed = Set(APIFormat.urls.filter { !trimmedURL($0).isEmpty })
        ModelsCard(models: $models, fetched: $fetched, kinds: shape.kinds,
                   autoKind: { model in shape.autoKind(model.upstream + " " + model.name, typed: typed) },
                   fetching: isFetching, fetchError: fetchError) { await fetch() }

        if !isNew, shape.testable, let verdict = catalog.verdict(provider.id), !verdict.failures.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(verdict.failures, id: \.self) { Text($0).font(.ui(0.885)).foregroundStyle(Ink.bad).textSelection(.enabled) }
            }
        }
    }

    @ViewBuilder private var footer: some View {
        if !isNew { Button(L("Delete")) { isConfirmingDelete = true }.buttonStyle(Secondary(ink: Ink.bad)) }
        if !isNew && shape.testable {
            Button(isTestRunning ? L("Testing…") : L("Test")) { Task { await catalog.runTest(provider.id, before: writeKeys) } }.buttonStyle(Secondary()).disabled(isTestRunning)
            if let verdict = catalog.verdict(provider.id), !isTestRunning { Pill(state: verdict.state, label: verdict.label, tip: verdict.tip) }
        }
        Spacer()
        if !isNew {
            Button(L("Revert")) { setUp(keepWrittenKeys: true) }
                .buttonStyle(Secondary())
                .disabled(!isDirty || isSaving)
        }
        Button(L("Cancel")) { requestCancel() }
            .buttonStyle(Secondary())
            .keyboardShortcut(.cancelAction)
            .disabled(isSaving)
        Button(L("Save")) { if renamedID != nil { isConfirmingRename = true } else { Task { await save() } } }
            .primaryAction()
            .keyboardShortcut("s", modifiers: .command)
            .disabled(!Self.canSave(isNew: isNew, providerID: providerID, isDirty: isDirty, keysWritten: keysWritten) || isSaving)
    }

    private func enterEdit() {
        keysWritten = false
        setUp()
        withAnimation(.smooth(duration: 0.2)) { isEditing = true }
    }

    private func requestCancel() {
        if isDirty {
            isConfirmingDiscard = true
        } else {
            discardAndExit()
        }
    }

    private func discardAndExit() {
        dirty.wrappedValue = false
        if isNew || startEditing || keysWritten {
            keysWritten = false
            // done reloads /config, so the caller has the keys written during Test or Fetch.
            done(false)
        } else {
            setUp()
            withAnimation(.smooth(duration: 0.2)) { isEditing = false }
        }
    }

    static func localizedPlanNote(_ note: String) -> String {
        switch note {
        case "Same key as the API: the base URL decides which one is billed.":
            L("Same key as the API: the base URL decides which one is billed.")
        case "Use your deployments' names as model names.":
            L("Use your deployments' names as model names.")
        case "The API token needs Workers AI permission.":
            L("The API token needs Workers AI permission.")
        default:
            note
        }
    }

    private func renameNote(_ newID: String) -> String {
        L("Its models become \(newID)/<model>. Loom renames them in its aliases, prices, calls and agents; anything else calling \(provider.id)/<model> needs the new name.")
    }

    private func setUp(keepWrittenKeys: Bool = false) {
        if !keepWrittenKeys { keysWritten = false }
        if !isNew {
            provider = configState.providers[index]
        } else if let fromPreset, !fromPreset.isEmpty {
            provider["preset"] = .string(fromPreset)
            provider["name"] = .string(Presets.siteName(fromPreset))
        }
        preset = provider.preset ?? ""
        name = provider.nonEmptyString("name") ?? ""
        icon = provider.nonEmptyString("icon") ?? ""
        providerID = provider.id
        idTouched = !isNew
        openedOpenAIBase = firstBase { provider.nonEmptyString($0) }
        urls = Dictionary(uniqueKeysWithValues: APIFormat.urls.map { format in (format, savedURL(format)) })
        resource = provider.nonEmptyString("resource") ?? ""
        cliCommand = provider.nonEmptyString(Proto.dreamina.field) ?? ""
        keys = provider.keyVars.map { KeyRow(env: $0.env, note: $0.note) }
        if (isNew || isEditing) && keys.isEmpty && shape.asksKey { keys.append(KeyRow(env: "", note: "")) }
        if !keepWrittenKeys { keyStates = configState.keys }
        models = provider.modelList.map { ModelRow(name: $0.id, upstream: $0.upstream, kind: $0.kind) }
        fetched = nil
        fetchError = nil
        problem = nil
        takePlanModels()
        suggestID()
        baseline = currentSnapshot
        isReady = true
        if shape.connection == .cli { Task { await checkCLI() } }
    }

    /// The OpenAI base is the one the form opened with; each other format has one protocol, whose field holds its URL.
    private func savedURL(_ format: APIFormat) -> String {
        format == .openai ? openedOpenAIBase : provider.nonEmptyString(format.protos[0].field) ?? ""
    }

    private var autoIcon: String? {
        let gatewayLogo = isNew ? nil : catalog.providers.first { $0.id == provider.id }?.logo
        return Logos.provider(id: providerID, name: name, logo: Presets.logo(preset) ?? gatewayLogo,
                              bases: Array(presetBases.values) + Array(urls.values))
    }

    private func typedBase(_ protocolName: String) -> String? {
        guard let format = Proto(rawValue: protocolName)?.format, format != .cli, !trimmedURL(format).isEmpty else { return nil }
        return trimmedURL(format)
    }

    private var tilePlans: [Presets.Plan] {
        guard isNew, let (_, tile) = Presets.plan(preset) else { return [] }
        return tile.plans.filter { configState.presets[$0.preset] != nil }
    }

    private func sites(_ plan: Presets.Plan) -> [String] { [plan.preset, plan.preset + Presets.global].filter { configState.presets[$0] != nil } }

    private func isSiteAdded(_ site: String) -> Bool {
        configState.providers.enumerated().contains { other in
            other.offset != index && (other.element.preset == site || (other.element.preset == nil && other.element.id == site))
        }
    }

    private func isEverySiteAdded(of plan: Presets.Plan) -> Bool { sites(plan).allSatisfy(isSiteAdded) }

    private func pickPlan(_ planPreset: String) {
        guard let (plan, _) = Presets.plan(planPreset), !isEverySiteAdded(of: plan) else { return }
        let planSites = sites(plan)
        let sameRegionSite = preset.hasSuffix(Presets.global) ? planPreset + Presets.global : planPreset
        let canKeepRegion = planSites.contains(sameRegionSite) && !isSiteAdded(sameRegionSite)
        setPreset(canKeepRegion ? sameRegionSite : planSites.first { !isSiteAdded($0) } ?? planSites[0])
    }

    /// A provider whose name was typed keeps it; a saved one only moves between its vendor's sites.
    private func setPreset(_ site: String) {
        if isNew || name == Presets.siteName(preset) { name = Presets.siteName(site) }
        preset = site
        takePlanModels()
        suggestID()
    }

    /// A new provider on a plan starts with the plan's models, and follows the plan picked until they are changed here.
    private func takePlanModels() {
        guard isNew, models.map(\.name) == planModels else { return }
        planModels = Presets.plan(preset)?.0.models ?? []
        models = planModels.map { ModelRow(name: $0, upstream: "", kind: "") }
    }

    private func suggestID() {
        if !idTouched { providerID = ProviderNames.suggestId(preset.isEmpty ? name : preset, taken: takenIDs) }
    }

    /// A key gets its variable the first time it is written or saved, named after the first key's variable (_2, _3 …,
    /// as loom provider key does), or after the id when there is none yet.
    private func variable(ofKeyAt index: Int) -> String {
        if keys[index].env.isEmpty {
            let firstVariable = index != 0 && !keys[0].env.isEmpty
                ? keys[0].env
                : ProviderNames.keyEnv(providerID.trimmingCharacters(in: .whitespaces).ifEmpty("provider"))
            let usedVariables = Set(keys.map(\.env).filter { !$0.isEmpty })
            var variable = firstVariable, suffix = 2
            while usedVariables.contains(variable) { variable = "\(firstVariable)_\(suffix)"; suffix += 1 }
            keys[index].env = variable
        }
        return keys[index].env
    }

    /// The keys typed go into .env, so fetching models, a test and the saved config all see them.
    private func writeKeys() async throws {
        struct Reply: Decodable { let key: ConfigState.KeyState }
        for index in keys.indices {
            let typedKey = keys[index].value.trimmingCharacters(in: .whitespacesAndNewlines)
            if typedKey.isEmpty { continue }
            let env = variable(ofKeyAt: index)
            let reply = try JSONDecoder().decode(Reply.self, from: try await API.send("PUT", "/config/keys/" + (env.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? env), json: API.body(["value": typedKey])))
            keyStates[env] = reply.key
            keys[index].value = ""
            keys[index].shown = false
            keysWritten = true
        }
    }

    private func fetch() async {
        isFetching = true
        fetchError = nil
        fetched = nil
        defer { isFetching = false }
        do {
            try await writeKeys()
            let savedPresetBases = configState.presets[provider.preset ?? ""] ?? [:]
            let typedResource = resource.trimmingCharacters(in: .whitespaces)
            let basesNow = usableBases(urlOf: trimmedURL, fallback: presetBases, command: cliCommand.trimmingCharacters(in: .whitespaces))
            let basesAsSaved = usableBases(urlOf: savedURL, fallback: savedPresetBases, command: provider.nonEmptyString(Proto.dreamina.field) ?? "")
            let isAsSaved = !isNew && basesNow == basesAsSaved && typedResource == (provider.nonEmptyString("resource") ?? "")
            let body = isAsSaved ? API.body(["provider": provider.id])
                : API.body(["preset": preset, "resource": typedResource, "key_env": keys.first?.env ?? "", "bases": basesNow])
            struct Reply: Decodable { let models: [FetchedModel] }
            let reply = try JSONDecoder().decode(Reply.self, from: try await API.send("POST", "/config/fetch-models", json: body))
            fetched = ModelsCard.Fetched(reply.models, have: models)
        } catch {
            fetchError = error.localizedDescription
        }
    }

    /// The Dreamina CLI's last status shows at once (from this window, else the one Loom has cached), while it is
    /// checked again.
    private func checkCLI() async {
        let command = cliCommand.trimmingCharacters(in: .whitespaces).ifEmpty(presetBases[Proto.dreamina.rawValue] ?? "")
        guard !command.isEmpty else { return }
        if let lastStatus = catalog.cliStatusByCommand[command] {
            cliStatus = lastStatus
        } else if let cachedReply = try? JSONDecoder().decode(TestReply.self, from: await API.send("POST", "/config/test", json: API.body(["cli": command, "cached": true]))) {
            cliStatus = cachedReply.cli
        }
        isCheckingCLI = true
        var checkedStatus: CLIStatus
        do {
            checkedStatus = try JSONDecoder().decode(TestReply.self, from: try await API.send("POST", "/config/test", json: API.body(["cli": command]))).cli
                ?? CLIStatus(error: L("No status"))
        } catch {
            checkedStatus = CLIStatus(error: error.localizedDescription)
        }
        catalog.cliStatusByCommand[command] = checkedStatus
        cliStatus = checkedStatus
        isCheckingCLI = false
    }

    private func usableBases(urlOf: (APIFormat) -> String, fallback: [String: String], command: String) -> [String: String] {
        var bases = Dictionary(uniqueKeysWithValues: APIFormat.urls.map { format in
            (format.protos[0].field, urlOf(format).ifEmpty(firstBase(of: format) { fallback[$0] }))
        })
        bases[Proto.dreamina.field] = command.ifEmpty(fallback[Proto.dreamina.rawValue] ?? "")
        return bases.filter { !$0.value.isEmpty && !Presets.isTemplate($0.value) }
    }

    private func save() async {
        if let fetched {
            models += fetched.rows // The models ticked in the fetched list count as added.
            self.fetched = nil
        }
        isSaving = true
        defer { isSaving = false }
        problem = nil
        do {
            // A new row left empty is no key; one typed gets its variable as it is written.
            try await writeKeys()
            for index in keys.indices where !keys[index].value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                _ = variable(ofKeyAt: index)
            }
            let edited = currentSnapshot.provider(from: provider, pre: presetBases, oldBase: openedOpenAIBase, speaks: shape.speaks, account: asksAccountID)
            var providers = configState.providers
            if isNew { providers.append(edited) } else { providers[index] = edited }
            if let renamedID {
                try await configState.save(ConfigState.renaming(configState.with(providers: providers), from: provider.id, to: renamedID), rename: (provider.id, renamedID))
            } else {
                try await configState.save(configState.with(providers: providers))
            }
            dirty.wrappedValue = false
            done(true)
        } catch {
            problem = SaveProblem(error)
        }
    }

    private func delete() async {
        do {
            try await configState.save(ConfigState.removing(configState.config, provider: provider.id))
            dirty.wrappedValue = false
            done(true)
        } catch {
            problem = SaveProblem(error)
        }
    }
}

extension CLIStatus {
    init(error: String) {
        self.init(logged_in: nil, credits: nil, login: nil, error: error, version: nil, latest: nil, notes: nil, update: nil, checked_at: nil)
    }
}
