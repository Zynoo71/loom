import SwiftUI

/// ProviderOverview is a saved provider read only, as its window opens, with what is missing (a key not set, a test
/// that failed) said first. ProviderEditor hands it the fields as it holds them, which until Edit are the saved ones.
struct ProviderOverview: FormSection {
    let provider: JSON
    let displayName: String
    let shape: ProviderForm
    let preset: String
    let resource: String
    /// url gives the base URL saved for a format ("" for none), presetURL the preset's for it.
    let url: (APIFormat) -> String
    let presetURL: (APIFormat) -> String
    let keyStates: [String: ConfigState.KeyState]
    let cliName: String
    let cliCommand: String
    let cliPrompt: String
    let cliStatus: CLIStatus?
    let cliChecking: Bool
    let checkCLI: () async -> Void
    let edit: () -> Void

    @State private var revealedKeys: [String: String] = [:]
    @State private var revealingEnvs: Set<String> = []
    private var catalog: Catalog { Catalog.shared }
    private func isUnset(_ key: ConfigState.KeyState?) -> Bool { key == nil || key?.source == "unset" }

    private var isFirstKeyUnset: Bool {
        guard let env = provider.keyVars.first?.env else { return shape.asksKey }
        return isUnset(keyStates[env])
    }

    var body: some View {
        if shape.testable, let verdict = catalog.verdict(provider.id), !verdict.failures.isEmpty {
            Notice(text: verdict.failures.joined(separator: "\n"), state: .bad)
        }
        if shape.asksKey && isFirstKeyUnset {
            HStack(spacing: 12) {
                Circle().fill(Ink.warn).frame(width: 7, height: 7)
                Text(shape.token ? L("API token is not set yet.") : L("API key is not set yet."))
                    .font(.ui(0.923, .medium))
                    .foregroundStyle(Ink.warn)
                Spacer(minLength: 8)
                Button(shape.token ? L("Set token…") : L("Set key…")) { edit() }
                    .buttonStyle(Secondary())
            }
            .padding(.horizontal, 14).padding(.vertical, 10)
            .bg(Ink.warnSoft, in: .rect(cornerRadius: 10))
        }

        formCard {
            if !preset.isEmpty {
                row(L("Preset")) {
                    HStack(spacing: 9) {
                        Logo(icon: Presets.logo(preset), title: Presets.siteName(preset), size: 24)
                        Text(Presets.siteName(preset)).fontWeight(.medium)
                        Spacer(minLength: 0)
                        Text("\(provider.id)/<model>").font(.code(0.846)).foregroundStyle(Ink.muted)
                    }
                }
                if let note = Presets.plan(preset)?.0.note { hint(ProviderEditor.localizedPlanNote(note)) }
            } else {
                row(L("Display name")) { Text(displayName).fontWeight(.medium) }
                row("ID") {
                    HStack(spacing: 8) {
                        Text(provider.id).font(.code(0.923)).textSelection(.enabled)
                        CopyButton { provider.id }
                    }
                }
                hint(L("Models are named \(provider.id)/<model>."))
            }
        }

        switch shape.connection {
        case .cli:
            CLICard(
                name: cliName,
                command: .constant(cliCommand),
                prompt: cliPrompt,
                status: cliStatus,
                checking: cliChecking,
                readOnly: true,
                check: checkCLI
            )
        case .account(let label):
            readOnlyKeysCard(shape: shape, accountLabel: label)
        case .urls(let endpoints):
            readOnlyEndpointsCard(endpoints: endpoints)
            readOnlyKeysCard(shape: shape, accountLabel: nil)
        }

        readOnlyModelsCard(shape: shape)
    }

    @ViewBuilder private func readOnlyEndpointsCard(endpoints: [APIFormat]) -> some View {
        SectionTitle(text: endpoints.count == 1 ? L("Base URL") : L("Base URLs"))
        formCard {
            ForEach(endpoints) { format in
                let custom = url(format)
                let effective = custom.ifEmpty(presetURL(format))
                row(format.label) {
                    if effective.isEmpty {
                        Text(L("Not set")).font(.ui(0.923)).foregroundStyle(Ink.muted)
                    } else {
                        HStack(spacing: 8) {
                            Text(effective)
                                .font(.code(0.923))
                                .foregroundStyle(Ink.fg)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                            if custom.isEmpty && !preset.isEmpty {
                                Tag(text: L("Default"), faint: true)
                            }
                            Spacer(minLength: 0)
                            CopyButton { effective }
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private func readOnlyKeysCard(shape: ProviderForm, accountLabel: String?) -> some View {
        let savedKeys = provider.keyVars
        SectionTitle(text: accountLabel != nil ? L("Account") : shape.token ? L("API token") : L("API key"))
        formCard {
            if let accountLabel {
                let accountID = resource.trimmingCharacters(in: .whitespacesAndNewlines)
                row(KeysCard.accountLabel(accountLabel)) {
                    if accountID.isEmpty {
                        Text(L("Not set")).font(.ui(0.923)).foregroundStyle(Ink.warn)
                    } else {
                        HStack(spacing: 8) {
                            Text(accountID).font(.code(0.923)).textSelection(.enabled)
                            Spacer(minLength: 0)
                            CopyButton { accountID }
                        }
                    }
                }
            }
            if savedKeys.isEmpty {
                row(shape.token ? L("API token") : L("Key")) {
                    Text(shape.asksKey ? L("Not set") : (shape.token ? L("No token needed") : L("No key needed")))
                        .font(.ui(0.923))
                        .foregroundStyle(shape.asksKey ? Ink.warn : Ink.muted)
                }
            } else {
                ForEach(Array(savedKeys.enumerated()), id: \.offset) { index, savedKey in
                    let state = keyStates[savedKey.env]
                    let unset = isUnset(state)
                    let revealed = revealedKeys[savedKey.env]
                    let masked = unset ? L("Not set") : (state?.hint ?? "••••••••")
                    let sourceLabel: String? = state?.source == "dotenv" ? ".env" : state?.source == "env" ? L("from environment") : nil
                    let eyeHelp = revealed != nil
                        ? (shape.token ? L("Hide token") : L("Hide key"))
                        : (shape.token ? L("Show token") : L("Show key"))
                    row(index == 0 ? (shape.token ? L("API token") : L("Key")) : index == 1 ? L("Backups") : "", top: revealed != nil) {
                        HStack(alignment: revealed != nil ? .top : .center, spacing: 8) {
                            Text(revealed ?? masked)
                                .font(unset ? .ui(0.923) : .code(0.923))
                                .foregroundStyle(unset ? Ink.warn : Ink.fg)
                                .textSelection(.enabled)
                                .fixedSize(horizontal: false, vertical: revealed != nil)
                            if let sourceLabel {
                                Tag(text: sourceLabel, faint: true)
                            }
                            if !savedKey.note.isEmpty {
                                Text(savedKey.note).font(.ui(0.885)).foregroundStyle(Ink.muted).lineLimit(1)
                            }
                            Spacer(minLength: 0)
                            if !unset {
                                Button { toggleReveal(savedKey.env) } label: {
                                    Image(systemName: revealed != nil ? "eye.slash" : "eye").font(.system(size: 12.5))
                                }
                                .buttonStyle(.borderless)
                                .help(eyeHelp)
                            }
                            if let revealed {
                                CopyButton { revealed }
                            }
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private func readOnlyModelsCard(shape: ProviderForm) -> some View {
        let savedModels = provider.modelList
        let typed = Set(APIFormat.urls.filter { !url($0).isEmpty })
        SectionTitle(text: L("Models"), note: savedModels.isEmpty ? "" : "\(savedModels.count)")
        VStack(spacing: 0) {
            if savedModels.isEmpty {
                EmptyNote(text: L("No models configured. Click Edit to add or fetch models."))
            } else {
                ForEach(Array(savedModels.enumerated()), id: \.offset) { index, model in
                    if index > 0 { RowDivider(inset: 44) }
                    let fullID = "\(provider.id)/\(model.id)"
                    let explicitKind = ModelKind(rawValue: model.kind)
                    let inferredKind = shape.autoKind(model.upstream + " " + model.id, typed: typed)
                    let kindText = explicitKind?.label ?? inferredKind.map { L("auto (\($0.label))") } ?? L("auto")
                    HStack(spacing: 10) {
                        Logo(icon: Logos.model(model.id, provider: provider.id), title: model.id, size: 18, bare: true)
                        Text("\(Text(provider.id + "/").foregroundStyle(Ink.muted))\(model.id)")
                            .font(.code(0.923))
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .textSelection(.enabled)
                        if !model.upstream.isEmpty && model.upstream != model.id {
                            Text("→ \(model.upstream)")
                                .font(.code(0.846))
                                .foregroundStyle(Ink.muted)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                        Spacer(minLength: 8)
                        Tag(text: kindText, faint: explicitKind == nil)
                        CopyButton { fullID }
                    }
                    .padding(.horizontal, 16).padding(.vertical, 10)
                }
            }
        }
        .card()
        .clipShape(.rect(cornerRadius: 12))
    }

    private func toggleReveal(_ env: String) {
        if revealedKeys[env] != nil {
            revealedKeys.removeValue(forKey: env)
            return
        }
        guard !revealingEnvs.contains(env) else { return }
        revealingEnvs.insert(env)
        Task {
            defer { revealingEnvs.remove(env) }
            if let value = try? await ConfigState.revealKey(env), !value.isEmpty {
                revealedKeys[env] = value
            }
        }
    }
}
