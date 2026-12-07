import SwiftUI

struct ProvidersView: View {
    @State private var configState: ConfigState?
    @State private var items: [Item] = []
    @State private var reordering = Reordering<Item>()
    @State private var flash: String?
    @State private var error: String?
    @State private var sheet: Sheet?
    @State private var quotaByProviderID: [String: Limit] = [:]

    struct Item: Identifiable, Equatable {
        let index: Int
        let json: JSON
        var id: String { json.id.isEmpty ? "#\(index)" : json.id }
    }

    @State private var expandedIDs: Set<String> = []

    enum Sheet: Identifiable, Hashable {
        case presets, raw, edit(Int), new(String)
        var id: Self { self }
    }

    var body: some View {
        let subtitle = configState.map { loaded in
            let providerCount = loaded.providers.count, modelCount = loaded.providers.reduce(0) { $0 + $1.modelList.count }
            return L("\(providerCount) providers · \(modelCount) models")
        } ?? " "
        VStack(alignment: .leading, spacing: 0) {
            StageHeading(title: Tab.providers.title, subtitle: subtitle) {
                Button { sheet = .raw } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "chevron.left.forwardslash.chevron.right")
                            .font(.system(size: 11.5, weight: .regular))
                        Text("providers.json")
                    }
                }
                .buttonStyle(Secondary())
                .help(L("Edit providers.json"))
                .disabled(configState == nil)

                Button { sheet = .presets } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "plus")
                            .font(.system(size: 11, weight: .semibold))
                        Text(L("Add provider"))
                    }
                }
                .primaryAction()
                .disabled(configState == nil)
            }
            RowDivider()
            PageScroll(showScroller: false) {
                VStack(alignment: .leading, spacing: 14) {
                    if flash != nil || error != nil || configState?.warnings.isEmpty == false {
                        VStack(alignment: .leading, spacing: 10) {
                            if let flash { Notice(text: flash) }
                            if let error { Notice(text: error, state: .bad) }
                            if let configState, !configState.warnings.isEmpty { Notice(text: configState.warnings.joined(separator: "\n"), state: .warn) }
                        }
                    }

                    if let configState {
                        if items.isEmpty {
                            VStack(spacing: 12) {
                                EmptyNote(text: L("Add a provider to start."))
                                Button(L("Add provider")) { sheet = .presets }
                                    .primaryAction()
                            }
                            .padding(.vertical, 28)
                            .frame(maxWidth: .infinity)
                            .well()
                        } else {
                            keyManagerTable(configState: configState)
                        }
                    }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .whenShown(.providers) { await load() }
        .whenShown(.providers) { await loadQuotas() }
        .sheet(item: $sheet) { presented in
            if let configState {
                switch presented {
                case .presets:
                    PresetsSheet(configState: configState) { index, preset in
                        sheet = index >= 0 && index < items.count ? .edit(index) : .new(preset ?? "")
                    }
                case .raw:
                    RawEditor(configState: configState) { saved in sheet = nil; Task { await load(flash: saved ? L("Saved.") : nil) } }
                case .edit(let index):
                    ProviderEditorSheet(
                        configState: configState,
                        index: index,
                        fromPreset: nil
                    ) { saved in
                        sheet = nil
                        Task { await load(flash: saved ? L("Saved.") : nil) }
                    }
                case .new(let preset):
                    ProviderEditorSheet(configState: configState, index: -1, fromPreset: preset) { saved in
                        sheet = nil
                        Task { await load(flash: saved ? L("Saved.") : nil) }
                    }
                }
            }
        }
    }

    private func keyManagerTable(configState: ConfigState) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Text(L("Provider"))
                    .frame(width: ProviderTableLayout.providerColumnWidth, alignment: .leading)
                Text(L("API key"))
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text(L("Models"))
                    .frame(width: ProviderTableLayout.modelsColumnWidth, alignment: .leading)
                Text(L("Balances"))
                    .frame(width: ProviderTableLayout.balanceColumnWidth, alignment: .trailing)
                    .padding(.trailing, ProviderTableLayout.balanceTrailingPadding)
                Color.clear
                    .frame(width: ProviderTableLayout.actionsColumnWidth, height: 1)
            }
            .font(.ui(0.808, .medium))
            .foregroundStyle(Ink.muted)
            .padding(.horizontal, ProviderTableLayout.horizontalPadding)
            .frame(height: ProviderTableLayout.headerHeight)
            .bg(Ink.well.opacity(0.75))

            RowDivider()

            ForEach(Array(items.enumerated()), id: \.element.id) { rowIndex, item in
                VStack(spacing: 0) {
                    if rowIndex > 0 { RowDivider() }
                    ProviderManagerRow(
                        provider: item.json,
                        configState: configState,
                        quota: quotaByProviderID[item.json.id],
                        isExpanded: expandedIDs.contains(item.id),
                        onToggleExpand: {
                            withAnimation(.easeInOut(duration: ProviderTableLayout.expandAnimationSeconds)) {
                                if expandedIDs.contains(item.id) {
                                    expandedIDs.remove(item.id)
                                } else {
                                    expandedIDs.insert(item.id)
                                }
                            }
                        },
                        onEdit: {
                            sheet = .edit(item.index)
                        }
                    )
                }
                .reorderable(item, of: $items, in: reordering) { order in
                    Task { await reorder(order) }
                }
            }
        }
        .wellClip()
        .well()
    }


    private func load(flash: String? = nil) async {
        do {
            let loaded = try await ConfigState.load()
            configState = loaded
            items = loaded.providers.enumerated().map { Item(index: $0.offset, json: $0.element) }
            self.flash = flash
            error = nil
            _ = try? await Catalog.shared.loadHealth()
            _ = try? await Catalog.shared.loadInfo()
            DesktopWidgetController.shared.updatedAt = .now
        } catch {
            if !Task.isCancelled { self.error = L("Could not load: \(error.localizedDescription)") }
        }
    }

    private func loadQuotas() async {
        guard let reply = try? await API.get("/limits", as: LimitsReply.self) else { return }
        quotaByProviderID = Self.quotaByProviderID(reply)
        if let again = try? await reply.again() {
            withAnimation(.smooth) { quotaByProviderID = Self.quotaByProviderID(again) }
        }
    }

    private static func quotaByProviderID(_ reply: LimitsReply) -> [String: Limit] {
        Dictionary(((reply.balances ?? []) + reply.limits.filter(\.isPlan)).map { ($0.name, $0) }, uniquingKeysWith: { first, _ in first })
    }

    private func reorder(_ order: [Item]) async {
        guard let configState, order.map(\.index) != Array(0..<order.count) else { return }
        do {
            try await configState.save(configState.with(providers: order.map(\.json)))
            await load()
        } catch {
            await load()
            self.error = error.localizedDescription
        }
    }
}

private func mostUsedPercent(of limit: Limit) -> Double? {
    limit.windows.map { window in parseTime(window.resets_at).map { $0 <= .now } == true ? 0 : window.used }.max()
}

struct PresetsSheet: View {
    let configState: ConfigState
    let open: (Int, String?) -> Void // an index (-1: new) and, for a new one, its preset ("" for one of your own)
    @State private var search = ""

    var body: some View {
        SheetFrame(width: 800, height: 640) {
            Text(L("Add provider"))
        } extra: {
            TextField(L("Find a provider…"), text: $search).textFieldStyle(Field()).frame(width: 180)
        } content: {
            ForEach(Presets.Tile.Group.allCases, id: \.self) { group in
                let tiles = Presets.tiles.filter { $0.group == group && configState.presets[$0.plans[0].preset] != nil && matches($0) }
                if !tiles.isEmpty {
                    let groupTitle = switch group {
                    case .official: L("Providers")
                    case .relay: L("Relays · one key, many vendors")
                    case .local: L("This machine")
                    }
                    SectionTitle(text: groupTitle)
                    grid { ForEach(tiles) { tile($0) } }
                }
            }
            SectionTitle(text: L("Your own"))
            grid { button(logo: nil, title: L("Custom"), subtitle: L("Any base URL"), dashed: true) { open(-1, "") } }
        } foot: {
            EmptyView()
        }
    }

    private func grid<Tiles: View>(@ViewBuilder _ tiles: () -> Tiles) -> some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 176), spacing: 8)], spacing: 8) { tiles() }
    }

    private func matches(_ tile: Presets.Tile) -> Bool {
        let query = search.trimmingCharacters(in: .whitespaces).lowercased()
        return query.isEmpty || ([tile.name] + tile.plans.flatMap { [$0.preset, $0.name] }).joined(separator: " ").lowercased().contains(query)
    }

    private func providerIndex(addedFrom site: String) -> Int? {
        configState.providers.firstIndex { $0.preset == site || ($0.preset == nil && $0.id == site) }
    }

    private func sites(_ tile: Presets.Tile) -> [String] {
        tile.plans.flatMap { [$0.preset, $0.preset + Presets.global] }.filter { configState.presets[$0] != nil }
    }

    private func siteLabel(_ tile: Presets.Tile, _ site: String, full: Bool = false) -> String {
        let isGlobal = site.hasSuffix(Presets.global), hasRegions = configState.presets[Presets.vendor(site) + Presets.global] != nil
        let plan = tile.hasPlans ? Presets.plan(site)?.0.label ?? "" : ""
        if !full && !plan.isEmpty { return plan + (isGlobal ? L(" Global") : "") }
        return [plan, hasRegions ? (isGlobal ? L("Global") : L("China")) : ""].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func tile(_ tile: Presets.Tile) -> some View {
        let allSites = sites(tile), addedSites = allSites.filter { providerIndex(addedFrom: $0) != nil }, freeSite = allSites.first { providerIndex(addedFrom: $0) == nil }
        let separator = L(", ")
        let subtitle: String = {
            if freeSite == nil { return L("Added") }
            if !addedSites.isEmpty {
                let list = addedSites.map { siteLabel(tile, $0) }.joined(separator: separator)
                return L("\(list) added")
            }
            return tile.hasPlans ? tile.plans.map(\.label).joined(separator: " · ") : tile.sub ?? ""
        }()
        let addedInFull: String = {
            guard freeSite != nil && !addedSites.isEmpty else { return "" }
            let list = addedSites.map { siteLabel(tile, $0, full: true) }.joined(separator: separator)
            return L("\(list) added")
        }()
        let firstPreset = tile.plans[0].preset
        return button(logo: tile.logo, title: tile.name, subtitle: subtitle, help: addedInFull == subtitle ? "" : addedInFull, dashed: false) {
            if let freeSite { open(-1, freeSite) } else if let index = providerIndex(addedFrom: firstPreset) { open(index, nil) }
        }
    }

    private func button(logo: String?, title: String, subtitle: String, help: String = "", dashed: Bool, action: @escaping () -> Void) -> some View {
        PresetTile(logo: logo, title: title, subtitle: subtitle, help: help, dashed: dashed, action: action)
    }
}

struct PresetTile: View {
    let logo: String?
    let title: String
    let subtitle: String
    var help = "" // the sites added in full, when subtitle leaves China out
    let dashed: Bool
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 10) {
                if dashed {
                    Image(systemName: "plus").font(.system(size: 13, weight: .medium)).foregroundStyle(Ink.muted)
                        .frame(width: 28, height: 28).bg(Ink.tile, in: .rect(cornerRadius: 7))
                } else {
                    Logo(icon: logo, title: title, size: 28)
                }
                VStack(alignment: .leading, spacing: 1) {
                    Text(title).font(.ui(0.962, .medium)).lineLimit(1)
                    if !subtitle.isEmpty { Text(subtitle).font(.ui(0.808)).foregroundStyle(Ink.muted).lineLimit(1) }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10).frame(height: 52)
            .bg(dashed ? .clear : Ink.well, in: .rect(cornerRadius: 10), shadow: Shadow(color: .black.opacity(isHovered ? 0.05 : 0), radius: 5, y: 3))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(isHovered ? Ink.fg.opacity(0.2) : Ink.line, style: StrokeStyle(lineWidth: 1, dash: dashed ? [5, 4] : [])))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .help(help)
        .onHover { isInside in withAnimation(.easeOut(duration: 0.15)) { isHovered = isInside } }
    }
}

struct RawEditor: View {
    let configState: ConfigState
    let done: (Bool) -> Void
    @State private var text = ""
    @State private var problem: SaveProblem?

    init(configState: ConfigState, done: @escaping (Bool) -> Void) {
        self.configState = configState
        self.done = done
    }

    var body: some View {
        SheetFrame(width: 800, height: 700) {
            Text("providers.json")
        } extra: {
            EmptyView()
        } content: {
            Text(L("The whole providers.json: aliases, prices, headers and everything else live here.  \(configState.path)"))
                .font(.ui(0.846)).foregroundStyle(Ink.muted).textSelection(.enabled)
            TextEditor(text: $text).font(.code()).autocorrectionDisabled().scrollContentBackground(.hidden)
                .padding(.horizontal, 7).padding(.vertical, 6)
                .frame(minHeight: 460)
                .controlSurface(radius: 7)
            if let problem { SaveProblemView(problem: problem) { done(false) } }
        } foot: {
            Spacer()
            Button(L("Cancel")) { done(false) }.buttonStyle(Secondary())
            Button(L("Save")) { Task { await save() } }.primaryAction().keyboardShortcut(.defaultAction)
        }
        .onAppear { text = (configState.config == .null ? .object([("providers", .array([]))]) : configState.config).text }
    }

    private func save() async {
        do {
            try await configState.save(try JSON(parsing: text))
            done(true)
        } catch {
            problem = SaveProblem(error)
        }
    }
}

struct SaveProblem {
    let conflict: Bool
    let message: String
    let problems: [String]

    init(_ error: Error) {
        let apiError = error as? APIError
        conflict = apiError?.status == 409
        problems = apiError?.problems ?? []
        message = error.localizedDescription
    }
}

struct SaveProblemView: View {
    let problem: SaveProblem
    let reload: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if problem.conflict {
                HStack {
                    Text(L("providers.json changed elsewhere. Reload and try again."))
                    Button(L("Reload"), action: reload).buttonStyle(Secondary())
                }
            } else if !problem.problems.isEmpty {
                Text(L("Not saved:"))
                ForEach(problem.problems, id: \.self) { Text("•  " + $0).textSelection(.enabled) }
            } else {
                Text(problem.message).textSelection(.enabled)
            }
        }
        .font(.ui(0.923))
        .foregroundStyle(Ink.bad)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12).padding(.vertical, 9)
        .bg(Ink.badSoft, in: .rect(cornerRadius: 9))
    }
}


private enum ProviderTableLayout {
    static let providerColumnWidth: CGFloat = 210
    static let modelsColumnWidth: CGFloat = 190
    static let balanceColumnWidth: CGFloat = 100
    static let balanceTrailingPadding: CGFloat = 8
    static let actionsColumnWidth: CGFloat = 68
    static let horizontalPadding: CGFloat = 16
    static let headerHeight: CGFloat = 36
    static let rowHeight: CGFloat = 58
    static let expandAnimationSeconds = 0.2
}

private struct ProviderManagerRow: View {
    let provider: JSON
    let configState: ConfigState
    let quota: Limit?
    let isExpanded: Bool
    let onToggleExpand: () -> Void
    let onEdit: () -> Void

    private static let copyFeedbackSeconds = 1.2
    private static let hoverAnimationSeconds = 0.12
    private static let maxProtocolTagCount = 2
    private static let maxEndpointCount = 2
    private static let modelGridMinimumWidth: CGFloat = 185

    @State private var isHovered = false
    @State private var copiedModelID: String?
    @State private var revealedKeys: [String: String] = [:]
    @State private var revealingEnvs: Set<String> = []

    private var presetMap: [String: String] {
        (configState.presets[provider.preset ?? ""] ?? [:]).mapValues { Presets.filled($0, provider.stringValue("resource") ?? "") }
    }

    private var displayName: String {
        Presets.displayName(id: provider.id, name: provider.stringValue("name"), preset: provider.preset)
    }

    private var hostText: String {
        Presets.host(of: { provider.stringValue($0) }, preset: presetMap).ifEmpty(provider.id)
    }

    private var gatewayLogo: String? {
        Catalog.shared.providers.first { $0.id == provider.id }?.logo
    }

    private func base(of proto: Proto) -> String {
        provider.stringValue(proto.field) ?? presetMap[proto.rawValue] ?? ""
    }

    private var protocolTags: [String] {
        APIFormat.allCases.filter { format in format.protos.contains { !base(of: $0).isEmpty } }.map(\.label)
    }

    private var endpointURLs: [(label: String, url: String)] {
        var endpoints: [(String, String)] = []
        var seen = Set<String>()
        for proto in Proto.allCases {
            let raw = base(of: proto)
            guard !raw.isEmpty, seen.insert(raw).inserted else { continue }
            endpoints.append((proto.format == .cli ? APIFormat.cli.label : proto.rawValue, raw))
        }
        return endpoints
    }

    var body: some View {
        let keyVars = provider.keyVars
        let models = provider.modelList
        let firstKey = keyVars.first
        let firstState = firstKey.flatMap { configState.keys[$0.env] }
        let isSet = firstState != nil && firstState?.source != "unset"
        let needsKey = !keyVars.isEmpty

        VStack(spacing: 0) {
            HStack(spacing: 12) {
                HStack(spacing: 10) {
                    Logo(
                        icon: Logos.provider(
                            id: provider.id,
                            name: provider.stringValue("name"),
                            icon: provider.stringValue("icon"),
                            logo: Presets.logo(provider.preset) ?? gatewayLogo,
                            bases: Array(presetMap.values) + APIFormat.openai.protos.compactMap { provider.stringValue($0.field) }
                        ),
                        title: displayName,
                        size: 28
                    )
                    VStack(alignment: .leading, spacing: 1.5) {
                        Text(displayName)
                            .font(.ui(0.962, .medium))
                            .foregroundStyle(Ink.fg)
                            .lineLimit(1)
                        Text(hostText)
                            .font(.code(0.75))
                            .foregroundStyle(Ink.muted)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
                .frame(width: ProviderTableLayout.providerColumnWidth, alignment: .leading)

                HStack(spacing: 6) {
                    if needsKey, let firstKeyVar = firstKey {
                        HStack(spacing: 6) {
                            Circle()
                                .fill(isSet ? Ink.ok : Ink.warn)
                                .frame(width: 6, height: 6)
                            Text(isSet ? (firstState?.hint ?? "\(firstKeyVar.env) · ••••") : firstKeyVar.env)
                                .font(.code(0.78))
                                .foregroundStyle(isSet ? Ink.fgSecondary : Ink.warn)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            if !isSet {
                                Text(L("Unset"))
                                    .font(.ui(0.73, .medium))
                                    .foregroundStyle(Ink.warn)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .bg(Ink.warnSoft, in: .rect(cornerRadius: 4))
                            }
                        }
                        .padding(.horizontal, 8)
                        .frame(height: 24)
                        .bg(Ink.control, in: .rect(cornerRadius: 6))
                        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(isSet ? Ink.line : Ink.warn.opacity(0.35), lineWidth: 0.85))
                        .help(firstKeyVar.env)

                        if isSet {
                            let isFirstRevealed = revealedKeys[firstKeyVar.env] != nil
                            Button { toggleReveal(firstKeyVar.env, expandIfNeeded: true) } label: {
                                Image(systemName: isFirstRevealed ? "eye.slash" : "eye")
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(Ink.muted)
                                    .frame(width: 22, height: 22)
                                    .contentShape(.rect(cornerRadius: 5))
                            }
                            .buttonStyle(.plain)
                            .help(isFirstRevealed ? L("Hide key") : L("Show key"))
                        }

                        if keyVars.count > 1 {
                            Text("+\(keyVars.count - 1)")
                                .font(.code(0.73, .medium))
                                .foregroundStyle(Ink.muted)
                                .padding(.horizontal, 5)
                                .frame(height: 22)
                                .bg(Ink.well, in: .rect(cornerRadius: 5))
                                .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(Ink.line, lineWidth: 0.6))
                        }
                    } else {
                        Text("—")
                            .font(.code(0.808))
                            .foregroundStyle(Ink.faint)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 5) {
                    Tag(text: models.count == 1 ? L("1 model") : L("\(models.count) models"))
                    ForEach(protocolTags.prefix(Self.maxProtocolTagCount), id: \.self) { proto in
                        Tag(text: proto, faint: true)
                    }
                }
                .frame(width: ProviderTableLayout.modelsColumnWidth, alignment: .leading)

                Group {
                    if let balance = quota?.balance {
                        let (currencySymbol, amount) = balance.figure
                        let parts = amount.split(separator: ".", maxSplits: 1)
                        HStack(alignment: .firstTextBaseline, spacing: 1.5) {
                            if let currencySymbol, !currencySymbol.isEmpty {
                                Text(currencySymbol)
                                    .font(.ui(0.80, .medium))
                                    .foregroundStyle(Ink.muted)
                            }
                            Text(String(parts.first ?? Substring(amount)))
                                .font(.ui(0.96, .semibold))
                                .foregroundStyle(Ink.fg)
                            if parts.count == 2 {
                                Text(".\(parts[1])")
                                    .font(.ui(0.80, .medium))
                                    .foregroundStyle(Ink.muted)
                            }
                        }
                        .help(quota.map(balanceTip) ?? "")
                    } else if let quota, let used = mostUsedPercent(of: quota) {
                        Text("\(Int(used.rounded()))%")
                            .font(.ui(0.885, .medium))
                            .foregroundStyle(UsageGauge.tint(used) ?? Ink.fgSecondary)
                    } else {
                        Text("—")
                            .font(.ui(0.846))
                            .foregroundStyle(Ink.faint)
                    }
                }
                .monospacedDigit()
                .lineLimit(1)
                .frame(width: ProviderTableLayout.balanceColumnWidth, alignment: .trailing)
                .padding(.trailing, ProviderTableLayout.balanceTrailingPadding)

                HStack(spacing: 4) {
                    Button(action: onEdit) {
                        Image(systemName: "pencil")
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(Ink.fgSecondary)
                            .frame(width: 28, height: 28)
                            .bg(Ink.control, in: .rect(cornerRadius: 7))
                            .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(Ink.line, lineWidth: 0.75))
                            .contentShape(.rect(cornerRadius: 7))
                    }
                    .buttonStyle(.plain)
                    .help(L("Edit"))

                    Button(action: onToggleExpand) {
                        Image(systemName: "chevron.down")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(Ink.muted)
                            .rotationEffect(.degrees(isExpanded ? 180 : 0))
                            .frame(width: 28, height: 28)
                            .contentShape(.rect(cornerRadius: 7))
                    }
                    .buttonStyle(.plain)
                }
                .frame(width: ProviderTableLayout.actionsColumnWidth, alignment: .trailing)
            }
            .padding(.horizontal, ProviderTableLayout.horizontalPadding)
            .frame(height: ProviderTableLayout.rowHeight)
            .bg(isHovered ? Ink.hover : .clear)
            .contentShape(.rect)
            .onTapGesture(perform: onToggleExpand)
            .onHover { isInside in withAnimation(.easeOut(duration: Self.hoverAnimationSeconds)) { isHovered = isInside } }

            if isExpanded {
                VStack(alignment: .leading, spacing: 12) {
                    RowDivider(inset: 16)

                    if !keyVars.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(L("API keys"))
                                .font(.ui(0.769, .semibold))
                                .foregroundStyle(Ink.muted)
                            ForEach(Array(keyVars.enumerated()), id: \.offset) { _, keyVar in
                                let keyState = configState.keys[keyVar.env]
                                let isKeySet = keyState != nil && keyState?.source != "unset"
                                let revealed = revealedKeys[keyVar.env]
                                VStack(alignment: .leading, spacing: 6) {
                                    HStack(spacing: 10) {
                                        Circle()
                                            .fill(isKeySet ? Ink.ok : Ink.warn)
                                            .frame(width: 6, height: 6)
                                        Text(keyVar.env)
                                            .font(.code(0.808, .medium))
                                            .foregroundStyle(Ink.fg)
                                        if revealed == nil, let hint = keyState?.hint, !hint.isEmpty {
                                            Text(hint)
                                                .font(.code(0.78))
                                                .foregroundStyle(Ink.muted)
                                        }
                                        if !keyVar.note.isEmpty {
                                            Text("· \(keyVar.note)")
                                                .font(.ui(0.78))
                                                .foregroundStyle(Ink.faint)
                                                .lineLimit(1)
                                        }
                                        Spacer(minLength: 8)
                                        if isKeySet {
                                            Button { toggleReveal(keyVar.env) } label: {
                                                Image(systemName: revealed != nil ? "eye.slash" : "eye")
                                                    .font(.system(size: 11.5))
                                                    .foregroundStyle(Ink.muted)
                                                    .frame(width: 20, height: 20)
                                                    .contentShape(.rect(cornerRadius: 4))
                                            }
                                            .buttonStyle(.plain)
                                            .help(revealed != nil ? L("Hide key") : L("Show key"))
                                        }
                                        if let revealed {
                                            CopyButton { revealed }
                                        }
                                        Text(isKeySet ? (keyState?.source ?? ".env") : L("Unset"))
                                            .font(.code(0.73))
                                            .foregroundStyle(isKeySet ? Ink.muted : Ink.warn)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .bg(isKeySet ? Ink.control : Ink.warnSoft, in: .rect(cornerRadius: 5))
                                            .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(isKeySet ? Ink.line : .clear, lineWidth: 0.6))
                                    }
                                    if let revealed {
                                        Text(revealed)
                                            .font(.code(0.808))
                                            .foregroundStyle(Ink.fg)
                                            .textSelection(.enabled)
                                            .fixedSize(horizontal: false, vertical: true)
                                            .padding(.leading, 16)
                                    }
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .bg(Ink.control, in: .rect(cornerRadius: 7))
                                .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(Ink.line, lineWidth: 0.6))
                            }
                        }
                    }

                    if !models.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(L("Models"))
                                .font(.ui(0.769, .semibold))
                                .foregroundStyle(Ink.muted)
                            LazyVGrid(columns: [GridItem(.adaptive(minimum: Self.modelGridMinimumWidth), spacing: 6)], alignment: .leading, spacing: 6) {
                                ForEach(models, id: \.id) { model in
                                    let fullId = "\(provider.id)/\(model.id)"
                                    let isCopied = copiedModelID == fullId
                                    Button {
                                        NSPasteboard.general.clearContents()
                                        NSPasteboard.general.setString(fullId, forType: .string)
                                        copiedModelID = fullId
                                        Task {
                                            try? await Task.sleep(for: .seconds(Self.copyFeedbackSeconds))
                                            if copiedModelID == fullId { copiedModelID = nil }
                                        }
                                    } label: {
                                        HStack(spacing: 6) {
                                            Text(model.id)
                                                .font(.code(0.78))
                                                .foregroundStyle(Ink.fg)
                                                .lineLimit(1)
                                                .truncationMode(.middle)
                                            Spacer(minLength: 4)
                                            Image(systemName: isCopied ? "checkmark" : "doc.on.doc")
                                                .font(.system(size: 10, weight: .medium))
                                                .foregroundStyle(isCopied ? Ink.ok : Ink.faint)
                                        }
                                        .padding(.horizontal, 9)
                                        .frame(height: 28)
                                        .bg(Ink.control, in: .rect(cornerRadius: 6))
                                        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Ink.line, lineWidth: 0.7))
                                        .contentShape(.rect(cornerRadius: 6))
                                    }
                                    .buttonStyle(.plain)
                                    .help(fullId)
                                }
                            }
                        }
                    }

                    if !endpointURLs.isEmpty {
                        HStack(spacing: 12) {
                            ForEach(endpointURLs.prefix(Self.maxEndpointCount), id: \.url) { endpoint in
                                HStack(spacing: 5) {
                                    Text(endpoint.label.uppercased())
                                        .font(.code(0.68, .semibold))
                                        .foregroundStyle(Ink.faint)
                                    Text(endpoint.url)
                                        .font(.code(0.75))
                                        .foregroundStyle(Ink.muted)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                        .textSelection(.enabled)
                                }
                            }
                            Spacer(minLength: 0)
                            Button(L("Edit")) { onEdit() }
                                .buttonStyle(Secondary())
                                .controlSize(.small)
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 14)
                .bg(Ink.well.opacity(0.35))
                .transition(.opacity)
            }
        }
        .onChange(of: isExpanded) { _, expanded in
            if !expanded { revealedKeys.removeAll() }
        }
    }

    private func toggleReveal(_ env: String, expandIfNeeded: Bool = false) {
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
                if expandIfNeeded && !isExpanded {
                    onToggleExpand()
                }
            }
        }
    }
}

private struct ProviderEditorSheet: View {
    let configState: ConfigState
    let index: Int
    let fromPreset: String?
    let done: (Bool) -> Void

    @State private var dirty = false

    var body: some View {
        ProviderEditor(
            configState: configState,
            index: index,
            fromPreset: fromPreset,
            startEditing: true,
            dirty: $dirty,
            done: done
        )
        .frame(width: 720, height: 700)
        .background(Ink.ground)
    }
}

private extension JSON {
    func stringValue(_ key: String) -> String? { self[key]?.string }
}
