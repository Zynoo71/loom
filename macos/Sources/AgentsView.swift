import AppKit
import SwiftUI

private enum AgentTableLayout {
    static let horizontalPadding: CGFloat = 16
    static let headerHeight: CGFloat = 36
    static let editRowHeight: CGFloat = 54
    static let rowMinHeight: CGFloat = 58
    static let statusColumnWidth: CGFloat = 104
    static let modelColumnWidth: CGFloat = 340
    static let modelPickerWidth: CGFloat = 190
    static let aliasTrailingPadding: CGFloat = 54
    static let hoverAnimationSeconds = 0.12
}

struct AgentsView: View {
    private static let editToggleAnimationSeconds = 0.22
    private static let visibilityAnimationSeconds = 0.2
    private static let loadAnimationSeconds = 0.25
    private static let hiddenAgentOpacity = 0.45

    @State private var agents: [Agent] = []
    @State private var shown: [AgentShown] = []
    @State private var isEditing = false
    @State private var editOrder: [String] = [] // the rows' order when Edit was pressed, kept while editing
    @State private var editError: String?
    @State private var hiddenSaveTask: Task<Void, Never>?
    @State private var hiddenSaveVersion = 0
    @State private var isLoaded = false
    @State private var error: String?
    @State private var reordering = Reordering<Agent>()
    private var catalog: Catalog { Catalog.shared }

    var body: some View {
        let hiddenCount = shown.filter(\.hidden).count
        Page(subtitle: L("Point the coding agents on this machine at Loom, or list its models in them")) {
            if !shown.isEmpty {
                Button {
                    if !isEditing { editOrder = ordered(shown).map(\.name) }
                    withAnimation(.smooth(duration: Self.editToggleAnimationSeconds)) { isEditing.toggle() }
                } label: {
                    let suffix = (!isEditing && hiddenCount > 0) ? L(" · \(hiddenCount) hidden") : ""
                    HStack(spacing: 5) {
                        Image(systemName: isEditing ? "checkmark" : "slider.horizontal.3")
                            .font(.system(size: 11, weight: .medium))
                        Text((isEditing ? L("Done") : L("Edit")) + suffix)
                    }
                }
                .buttonStyle(Secondary(primary: isEditing))
            }
        } content: {
            if let error { Notice(text: L("Could not load: \(error)"), state: .bad) }
            agentsTable
        }
        .whenShown(.agents) {
            do {
                _ = try await catalog.loadInfo()
                try await catalog.loadHealth()
                try await load()
                isLoaded = true
                error = nil
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
    }

    private var shownInEditOrder: [AgentShown] {
        shown.sorted { left, right in
            editOrder.firstIndex(of: left.name) ?? 0 < editOrder.firstIndex(of: right.name) ?? 0
        }
    }

    private var agentsTable: some View {
        VStack(spacing: 0) {
            if isEditing {
                HStack(spacing: 12) {
                    Text(editError ?? L("Hidden agents are left out of Agents and Usage, and Loom stops reading their limits and logs. Their calls through Loom are still counted."))
                        .font(.ui(0.808))
                        .foregroundStyle(editError != nil ? Ink.bad : Ink.muted)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, AgentTableLayout.horizontalPadding)
                .padding(.vertical, 10)
                .bg(Ink.well.opacity(0.75))
                RowDivider()

                ForEach(Array(shownInEditOrder.enumerated()), id: \.element.id) { index, agent in
                    if index > 0 { RowDivider() }
                    HStack(spacing: 12) {
                        Logo(icon: agent.logo, title: agent.title, size: 28)
                        Text(agent.title)
                            .font(.ui(0.962, .medium))
                            .foregroundStyle(Ink.fg)
                        Spacer(minLength: 0)
                        Toggle("", isOn: Binding(get: { !agent.hidden }, set: { setAgent(named: agent.name, isShown: $0) }))
                            .toggleStyle(.switch).tint(Ink.data).labelsHidden()
                    }
                    .opacity(agent.hidden ? Self.hiddenAgentOpacity : 1)
                    .padding(.horizontal, AgentTableLayout.horizontalPadding)
                    .frame(height: AgentTableLayout.editRowHeight)
                }
            } else {
                if isLoaded && agents.isEmpty {
                    EmptyNote(text: shown.contains(where: \.hidden)
                        ? L("Every agent is hidden.")
                        : L("No coding agents found. Loom looks for Pi, Oh My Pi, Claude Code, Codex and Grok."))
                } else {
                    HStack(spacing: 12) {
                        Text(L("Coding agents"))
                            .frame(maxWidth: .infinity, alignment: .leading)
                        Text(L("Status"))
                            .frame(width: AgentTableLayout.statusColumnWidth, alignment: .leading)
                        Text(L("Model"))
                            .frame(width: AgentTableLayout.modelColumnWidth, alignment: .trailing)
                    }
                    .font(.ui(0.808, .medium))
                    .foregroundStyle(Ink.muted)
                    .padding(.horizontal, AgentTableLayout.horizontalPadding)
                    .frame(height: AgentTableLayout.headerHeight)
                    .bg(Ink.well.opacity(0.75))

                    RowDivider()

                    ForEach(Array(agents.enumerated()), id: \.element.id) { index, agent in
                        VStack(spacing: 0) {
                            if index > 0 { RowDivider() }
                            AgentTableRow(agent: agent, groups: Self.groups(for: agent.protocol)) { updated in
                                if let existingIndex = agents.firstIndex(where: { $0.id == updated.id }) {
                                    agents[existingIndex] = updated
                                }
                            }
                        }
                        .reorderable(agent, of: $agents, in: reordering) { AgentOrder.merge($0.map(\.name)) }
                    }
                }
            }
        }
        .wellClip()
        .well()
    }

    private func ordered(_ all: [AgentShown]) -> [AgentShown] {
        let order = agents.map(\.name)
        return all.enumerated().sorted { left, right in
            (order.firstIndex(of: left.element.name) ?? order.count, left.offset)
                < (order.firstIndex(of: right.element.name) ?? order.count, right.offset)
        }.map(\.element)
    }

    private func setAgent(named name: String, isShown: Bool) {
        withAnimation(.smooth(duration: Self.visibilityAnimationSeconds)) {
            if let index = shown.firstIndex(where: { $0.name == name }) {
                shown[index].hidden = !isShown
            }
        }
        let hidden = shown.filter(\.hidden).map(\.name)
        hiddenSaveVersion += 1
        let version = hiddenSaveVersion
        let previousTask = hiddenSaveTask
        hiddenSaveTask = Task {
            await previousTask?.value
            do {
                try await API.send("PUT", "/config/agents", json: API.body(["hidden": hidden]))
                guard hiddenSaveVersion == version else { return }
                editError = nil
                try await load()
                guard hiddenSaveVersion == version else { return }
                await DesktopWidgetController.shared.refresh(fresh: false)
                await DesktopWidgetController.shared.reloadAgentsShown()
            } catch {
                guard hiddenSaveVersion == version else { return }
                editError = error.localizedDescription
                try? await load()
            }
        }
    }

    private func load() async throws {
        async let visibleList = API.get("/agents", as: AgentList.self)
        async let allConfig = API.get("/config/agents", as: AgentShown.List.self)
        let order = AgentOrder.names
        let sorted = try await visibleList.agents.sorted {
            (order.firstIndex(of: $0.name) ?? order.count) < (order.firstIndex(of: $1.name) ?? order.count)
        }
        let everyone = try await allConfig.agents
        withAnimation(.smooth(duration: Self.loadAnimationSeconds)) {
            agents = sorted
            shown = everyone
        }
    }

    struct AgentList: Decodable { let agents: [Agent] }

    static func groups(for proto: Proto) -> [(Provider, [String])] {
        let catalog = Catalog.shared
        guard let info = catalog.info else { return [] }
        var result: [(Provider, [String])] = []
        for model in info.models where model.kind == .text && info.serves(model, proto) {
            let providerID = String(model.id.prefix { $0 != "/" })
            guard let provider = catalog.providers.first(where: { $0.id == providerID }) else { continue }
            if let existingIndex = result.firstIndex(where: { $0.0.id == providerID }) {
                result[existingIndex].1.append(model.id)
            } else {
                result.append((provider, [model.id]))
            }
        }
        return result
    }
}

struct AgentTableRow: View {
    let agent: Agent
    let groups: [(Provider, [String])]
    let applied: (Agent) -> Void

    @State private var model = ""
    @State private var aliases: [String: String] = [:]
    @State private var error: String?
    @State private var isBusy = false
    @State private var isHovered = false

    private var slots: [String] { agent.alias_slots ?? [] }
    private var currentModel: String { agent.loom ? agent.model : "" }
    private func alias(for slot: String) -> String { agent.loom ? agent.aliases?[slot] ?? "" : "" }
    private var canRestoreDirect: Bool { agent.direct == true && (!agent.loom || agent.can_restore == true) }
    private var listsModels: Bool { agent.lists == true }
    private var hasChanges: Bool {
        model != currentModel || (!model.isEmpty && slots.contains { (aliases[$0] ?? "") != alias(for: $0) })
    }

    private var directLabel: String {
        let own = agent.own.flatMap { $0.isEmpty ? nil : $0 } ?? L("default model")
        return L("Direct · \(own)")
    }

    private var subtitleText: String {
        if listsModels {
            guard let listedCount = agent.listed, listedCount > 0 else {
                return L("Off: only its own models in /model")
            }
            return listedCount == 1 ? L("1 Loom model in /model") : L("\(listedCount) Loom models in /model")
        }
        let applyWhen = agent.restart ? L("applies when \(agent.title) restarts") : L("applies to new sessions")
        return [agent.protocol.title, applyWhen].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var statusText: String {
        if agent.loom { return "Loom" }
        if agent.direct == true { return L("Direct") }
        return L("Off")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 12) {
                HStack(spacing: 10) {
                    Logo(icon: agent.logo, title: agent.title, size: 28)
                    VStack(alignment: .leading, spacing: 1.5) {
                        Text(agent.title)
                            .font(.ui(0.962, .medium))
                            .foregroundStyle(Ink.fg)
                            .lineLimit(1)
                        Text(subtitleText)
                            .font(.ui(0.769))
                            .foregroundStyle(Ink.muted)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 6) {
                    Circle()
                        .fill(agent.loom ? Ink.ok : Ink.faint)
                        .frame(width: 6, height: 6)
                    Text(statusText)
                        .font(.code(0.78, .medium))
                        .foregroundStyle(agent.loom ? Ink.fg : Ink.muted)
                        .lineLimit(1)
                }
                .padding(.horizontal, 9)
                .frame(height: 24)
                .bg(Ink.control, in: .rect(cornerRadius: 6))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Ink.line, lineWidth: 0.85))
                .frame(width: AgentTableLayout.statusColumnWidth, alignment: .leading)

                HStack(spacing: 10) {
                    Spacer(minLength: 0)
                    if listsModels {
                        Text(L("Loom models"))
                            .font(.ui(0.885))
                            .foregroundStyle(Ink.fgSecondary)
                            .lineLimit(1)
                            .fixedSize()
                        Toggle("", isOn: Binding(get: { agent.loom }, set: { isListed in Task { await setListed(isListed: isListed) } }))
                            .toggleStyle(.switch)
                            .tint(Ink.data)
                            .labelsHidden()
                            .fixedSize()
                            .disabled(isBusy)
                    } else {
                        ModelPicker(
                            value: $model,
                            groups: groups,
                            first: canRestoreDirect ? (directLabel, agent.logo) : nil,
                            placeholder: L("Choose a model"),
                            width: AgentTableLayout.modelPickerWidth,
                            size: .regular
                        )
                        Button(L("Apply")) { Task { await apply() } }
                            .primaryAction()
                            .controlSize(.regular)
                            .fixedSize()
                            .disabled(!hasChanges || isBusy || (model.isEmpty && !canRestoreDirect))
                    }
                }
                .frame(width: AgentTableLayout.modelColumnWidth, alignment: .trailing)
            }

            if !listsModels && !model.isEmpty && !slots.isEmpty {
                VStack(alignment: .trailing, spacing: 6) {
                    ForEach(slots, id: \.self) { slot in
                        HStack(spacing: 8) {
                            Spacer(minLength: 0)
                            Text(slot)
                                .font(.code(0.808))
                                .foregroundStyle(Ink.muted)
                            ModelPicker(
                                value: Binding(get: { aliases[slot] ?? "" }, set: { aliases[slot] = $0 }),
                                groups: groups,
                                first: (L("Same as the model"), nil),
                                placeholder: "",
                                width: AgentTableLayout.modelPickerWidth,
                                size: .regular
                            )
                        }
                    }
                }
                .padding(.trailing, AgentTableLayout.aliasTrailingPadding)
            }

            if let error {
                Text(error)
                    .font(.ui(0.808))
                    .foregroundStyle(Ink.bad)
                    .textSelection(.enabled)
            }
        }
        .padding(.horizontal, AgentTableLayout.horizontalPadding)
        .padding(.vertical, 12)
        .frame(minHeight: AgentTableLayout.rowMinHeight)
        .bg(isHovered ? Ink.hover : .clear)
        .onHover { isInside in withAnimation(.easeOut(duration: AgentTableLayout.hoverAnimationSeconds)) { isHovered = isInside } }
        .onAppear { reset() }
        .onChange(of: agent) { reset() }
    }

    private func setListed(isListed: Bool) async {
        isBusy = true
        defer { isBusy = false }
        error = nil
        do {
            let updated = try JSONDecoder().decode(Agent.self, from: try await API.send("PUT", "/agents/\(agent.name)", json: API.body(["list": isListed])))
            withAnimation(.smooth) { applied(updated) }
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    private func reset() {
        model = currentModel
        aliases = Dictionary(uniqueKeysWithValues: slots.map { ($0, alias(for: $0)) })
    }

    private func apply() async {
        isBusy = true
        defer { isBusy = false }
        error = nil
        let body = model.isEmpty ? API.body(["restore": true]) : API.body(["model": model, "aliases": aliases.filter { !$0.value.isEmpty }])
        do {
            applied(try JSONDecoder().decode(Agent.self, from: try await API.send("PUT", "/agents/\(agent.name)", json: body)))
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

struct ModelPicker: View {
    @Binding var value: String
    let groups: [(Provider, [String])]
    var first: (String, String?)?
    var placeholder: String
    var width: CGFloat? = 300
    var size: ControlSize = .large
    var bare = false
    var hint = true
    var opened: Binding<Bool>? = nil
    @State private var open = false

    private var isOpen: Binding<Bool> { opened ?? $open }
    private var isUnfilled: Bool { value.isEmpty && first == nil }

    static func face(_ id: String, in groups: [(Provider, [String])]) -> (name: String, logo: String?, provider: String) {
        guard let (provider, _) = groups.first(where: { id.hasPrefix($0.0.id + "/") }) else {
            return (id, Logos.match(Logos.modelRules, id), "")
        }
        let name = String(id.dropFirst(provider.id.count + 1))
        return (name, Logos.model(name, provider: provider.id), provider.displayName)
    }

    private func face(_ id: String) -> (name: String, logo: String?, provider: String) {
        Self.face(id, in: groups)
    }

    var body: some View {
        let openNow = isOpen.wrappedValue
        Group {
            if bare {
                button
                    .buttonStyle(Quiet(fill: isUnfilled || openNow ? Ink.control : .clear))
                    .controlEdge(lit: openNow, radius: 7, edge: isUnfilled ? Ink.edge : .clear)
            } else {
                button.buttonStyle(Secondary()).controlSize(size)
            }
        }
        .popover(isPresented: isOpen, arrowEdge: .bottom) {
            ModelMenu(value: value, groups: groups, first: first, face: face) { pickedValue in
                value = pickedValue
                isOpen.wrappedValue = false
            }
        }
    }

    private var button: some View {
        let openNow = isOpen.wrappedValue
        return Button {
            if !openNow { WindowChrome.restFocus() }
            isOpen.wrappedValue.toggle()
        } label: {
            HStack(spacing: 7) {
                if value.isEmpty {
                    if let first {
                        if let logo = first.1 { Logo(icon: logo, title: first.0, size: 15, bare: true) }
                        Text(first.0).foregroundStyle(first.1 == nil ? Ink.muted : Ink.fg).lineLimit(1)
                    } else {
                        Text(placeholder).foregroundStyle(Ink.muted).lineLimit(1)
                    }
                    if width != nil { Spacer(minLength: 0) } else { Spacer(minLength: 18) }
                } else {
                    let modelFace = face(value)
                    Logo(icon: modelFace.logo, title: modelFace.name, size: 15, bare: true)
                    Text(modelFace.name).lineLimit(1)
                    if width != nil { Spacer(minLength: 4) }
                    Text(modelFace.provider).font(.ui(0.846)).foregroundStyle(Ink.muted).lineLimit(1)
                }
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(Ink.muted)
                    .opacity(hint || openNow || isUnfilled ? 1 : 0)
            }
            .font(.ui(0.962))
            .frame(width: width)
            .fixedSize(horizontal: width == nil, vertical: false)
            .contentShape(.rect)
        }
    }
}

struct ModelMenu: View {
    private static let menuWidth: CGFloat = 300
    private static let menuHeight: CGFloat = 356
    private static let searchBarHeight: CGFloat = 38
    private static let searchFieldHeight: CGFloat = 20
    private static let rowHeight: CGFloat = 29
    private static let headerHeight: CGFloat = 26
    private static let connectorWidth: CGFloat = 24
    private static let pillCornerRadius: CGFloat = 7
    private static let selectedFillOpacity = 0.055
    private static let scrollAnimationSeconds = 0.14
    private static let hoverPillID = "modelMenuHoverPill"
    private static let hoverGlideSpring = Animation.spring(response: 0.26, dampingFraction: 0.84)
    private static let collapseSpring = Animation.spring(response: 0.30, dampingFraction: 0.86)

    let value: String
    let groups: [(Provider, [String])]
    let first: (String, String?)?
    let pick: (String) -> Void
    private let faces: [String: (name: String, logo: String?)]

    @State private var query = ""
    @State private var hoveredID: String?
    @State private var keyboardTargetID: String?
    @State private var collapsedProviders: Set<String> = []
    @FocusState private var isSearchFocused: Bool
    @Namespace private var hoverPillNamespace

    private var shownGroups: [(id: String, name: String, modelIDs: [String])] {
        let trimmed = query.trimmingCharacters(in: .whitespaces).lowercased()
        return groups.compactMap { provider, modelIDs in
            let name = provider.displayName
            let matching = modelIDs.filter { trimmed.isEmpty || $0.lowercased().contains(trimmed) || name.lowercased().contains(trimmed) }
            return matching.isEmpty ? nil : (provider.id, name, matching)
        }
    }

    init(value: String, groups: [(Provider, [String])], first: (String, String?)?,
         face: (String) -> (name: String, logo: String?, provider: String), pick: @escaping (String) -> Void) {
        self.value = value
        self.groups = groups
        self.first = first
        self.pick = pick
        var faceByID: [String: (name: String, logo: String?)] = [:]
        for id in groups.flatMap(\.1) {
            let resolved = face(id)
            faceByID[id] = (resolved.name, resolved.logo)
        }
        self.faces = faceByID
        let initial = value.isEmpty && first == nil ? groups.first?.1.first : value
        _hoveredID = State(initialValue: initial)
    }

    private var visibleOptions: [String] {
        let isSearching = !query.trimmingCharacters(in: .whitespaces).isEmpty
        var result: [String] = []
        if first != nil && query.isEmpty {
            result.append("")
        }
        for group in shownGroups where isSearching || !collapsedProviders.contains(group.id) {
            result.append(contentsOf: group.modelIDs)
        }
        return result
    }

    var body: some View {
        let isSearching = !query.trimmingCharacters(in: .whitespaces).isEmpty
        VStack(spacing: 0) {
            HStack(spacing: 7) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 12))
                    .foregroundStyle(Ink.muted)
                TextField(L("Search models"), text: $query)
                    .textFieldStyle(.plain)
                    .font(.ui(0.923))
                    .frame(height: Self.searchFieldHeight)
                    .focused($isSearchFocused)
                    .onSubmit {
                        if let hoveredID, !hoveredID.isEmpty || first != nil {
                            pick(hoveredID)
                        }
                    }
            }
            .padding(.horizontal, 12)
            .frame(height: Self.searchBarHeight)
            Rectangle().fill(Ink.faintLine).frame(height: 1)

            ScrollViewReader { proxy in
                ScrollView(.vertical, showsIndicators: false) {
                    VStack(alignment: .leading, spacing: 2) {
                        if let first, query.isEmpty {
                            topOptionRow(id: "", label: first.0, logo: first.1)
                            Rectangle()
                                .fill(Ink.faintLine)
                                .frame(height: 1)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 4)
                        }

                        ForEach(shownGroups, id: \.id) { group in
                            let isExpanded = isSearching || !collapsedProviders.contains(group.id)
                            providerTreeSection(group: group, isExpanded: isExpanded, isSearching: isSearching)
                        }

                        if shownGroups.isEmpty && isSearching {
                            Text(L("No model matches"))
                                .font(.ui(0.885))
                                .foregroundStyle(Ink.muted)
                                .frame(maxWidth: .infinity)
                                .padding(.vertical, 16)
                        }
                    }
                    .background(ScrollBarHider())
                    .padding(.horizontal, 6)
                    .padding(.vertical, 6)
                }
                .scrollIndicators(.hidden)
                .onAppear {
                    guard !value.isEmpty else { return }
                    var transaction = Transaction()
                    transaction.disablesAnimations = true
                    withTransaction(transaction) {
                        proxy.scrollTo(value, anchor: .center)
                    }
                }
                .onChange(of: keyboardTargetID) { _, target in
                    if let target {
                        withAnimation(.easeOut(duration: Self.scrollAnimationSeconds)) {
                            proxy.scrollTo(target, anchor: .center)
                        }
                    }
                }
            }
        }
        .frame(width: Self.menuWidth, height: Self.menuHeight)
        .background(Ink.ground.overlay(Ink.card.opacity(GlassSurface.panelOpacity)))
        .font(.ui())
        .tracking(-0.04)
        .defaultFocus($isSearchFocused, true)
        .onChange(of: query) { hoveredID = visibleOptions.first }
        .onKeyPress(.downArrow) { moveSelection(by: 1); return .handled }
        .onKeyPress(.upArrow) { moveSelection(by: -1); return .handled }
    }

    private func providerTreeSection(
        group: (id: String, name: String, modelIDs: [String]),
        isExpanded: Bool,
        isSearching: Bool
    ) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                guard !isSearching else { return }
                withAnimation(Self.collapseSpring) {
                    if collapsedProviders.contains(group.id) {
                        collapsedProviders.remove(group.id)
                    } else {
                        collapsedProviders.insert(group.id)
                    }
                }
            } label: {
                HStack(spacing: 6) {
                    Text(group.name.uppercased())
                        .font(.ui(0.75, .semibold))
                        .tracking(0.65)
                        .foregroundStyle(Ink.muted)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.right")
                        .font(.system(size: 9.5, weight: .semibold))
                        .foregroundStyle(Ink.faint)
                        .rotationEffect(.degrees(isExpanded ? 90 : 0))
                }
                .padding(.horizontal, 10)
                .frame(height: Self.headerHeight)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(group.modelIDs.enumerated()), id: \.element) { index, modelID in
                    treeOptionRow(
                        id: modelID,
                        label: faces[modelID]?.name ?? modelID,
                        logo: faces[modelID]?.logo,
                        isLastInGroup: index == group.modelIDs.count - 1
                    )
                }
            }
            .frame(height: isExpanded ? CGFloat(group.modelIDs.count) * Self.rowHeight : 0, alignment: .top)
            .opacity(isExpanded ? 1 : 0)
            .clipped()
            .allowsHitTesting(isExpanded)
        }
        .padding(.bottom, 2)
    }

    @ViewBuilder
    private func rowHighlight(isHovered: Bool, isSelected: Bool) -> some View {
        if isHovered {
            RoundedRectangle(cornerRadius: Self.pillCornerRadius, style: .continuous)
                .fill(Ink.hover)
                .matchedGeometryEffect(id: Self.hoverPillID, in: hoverPillNamespace)
        } else if isSelected {
            RoundedRectangle(cornerRadius: Self.pillCornerRadius, style: .continuous)
                .fill(Ink.fg.opacity(Self.selectedFillOpacity))
        }
    }

    private func topOptionRow(id: String, label: String, logo: String?) -> some View {
        let isHovered = hoveredID == id
        let isSelected = value == id
        return Button { pick(id) } label: {
            HStack(spacing: 8) {
                if let logo { Logo(icon: logo, title: label, size: 15, bare: true) }
                Text(label)
                    .font(.ui(0.923, isSelected ? .medium : .regular))
                    .foregroundStyle(isSelected ? Ink.fg : Ink.fgSecondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                if isSelected {
                    Image(systemName: "checkmark")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(Ink.fg)
                }
            }
            .padding(.horizontal, 10)
            .frame(height: Self.rowHeight)
            .background { rowHighlight(isHovered: isHovered, isSelected: isSelected) }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .onHover { isOver in
            guard isOver, hoveredID != id else { return }
            withAnimation(Self.hoverGlideSpring) { hoveredID = id }
        }
        .id(id)
    }

    private func treeOptionRow(id: String, label: String, logo: String?, isLastInGroup: Bool) -> some View {
        let isHovered = hoveredID == id
        let isSelected = value == id
        let isHighlighted = isHovered || isSelected
        return Button { pick(id) } label: {
            HStack(spacing: 0) {
                TreeBranchConnector(isLastInGroup: isLastInGroup, isHighlighted: isHighlighted)
                    .frame(width: Self.connectorWidth, height: Self.rowHeight)

                HStack(spacing: 8) {
                    if let logo { Logo(icon: logo, title: label, size: 15, bare: true) }
                    Text(label)
                        .font(.ui(0.923, isSelected ? .medium : .regular))
                        .foregroundStyle(isHighlighted ? Ink.fg : Ink.fgSecondary)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    if isSelected {
                        Image(systemName: "checkmark")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(Ink.fg)
                    }
                }
                .padding(.horizontal, 8)
                .frame(height: Self.rowHeight - 2)
                .background { rowHighlight(isHovered: isHovered, isSelected: isSelected) }
            }
            .padding(.trailing, 4)
            .frame(height: Self.rowHeight)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .onHover { isOver in
            guard isOver, hoveredID != id else { return }
            withAnimation(Self.hoverGlideSpring) { hoveredID = id }
        }
        .id(id)
    }

    private func moveSelection(by delta: Int) {
        let all = visibleOptions
        guard !all.isEmpty else { return }
        let currentIndex = all.firstIndex(of: hoveredID ?? "") ?? -1
        let nextIndex = min(max(currentIndex + delta, 0), all.count - 1)
        withAnimation(Self.hoverGlideSpring) {
            hoveredID = all[nextIndex]
        }
        keyboardTargetID = hoveredID
    }
}

private struct ScrollBarHider: NSViewRepresentable {
    func makeNSView(context: Context) -> AnchorView { AnchorView() }
    func updateNSView(_ view: AnchorView, context: Context) { view.hideScrollers() }

    final class AnchorView: NSView {
        override func viewDidMoveToSuperview() {
            super.viewDidMoveToSuperview()
            hideScrollers()
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            hideScrollers()
        }

        func hideScrollers() {
            guard let scrollView = enclosingScrollView else { return }
            let areAlreadyHidden = scrollView.scrollerStyle == .overlay && !scrollView.hasVerticalScroller && !scrollView.hasHorizontalScroller
            guard !areAlreadyHidden else { return }
            scrollView.scrollerStyle = .overlay
            scrollView.hasVerticalScroller = false
            scrollView.hasHorizontalScroller = false
        }
    }
}

private enum TreeBranchGeometry {
    static let trunkX: CGFloat = 12
    static let curveRadius: CGFloat = 6
    static let trailingInset: CGFloat = 2
    static let lineOpacity = 0.14
    static let highlightedOpacity = 0.45
    static let lineWidth: CGFloat = 1.0
    static let highlightedLineWidth: CGFloat = 1.25
}

private struct TreeBranchConnector: View {
    let isLastInGroup: Bool
    let isHighlighted: Bool

    var body: some View {
        Canvas { context, size in
            let trunkX = TreeBranchGeometry.trunkX
            let curveRadius = TreeBranchGeometry.curveRadius
            let midY = size.height * 0.5
            let endX = size.width - TreeBranchGeometry.trailingInset
            let baseLineColor = Ink.fg.opacity(TreeBranchGeometry.lineOpacity)

            if !isLastInGroup {
                var trunk = Path()
                trunk.move(to: CGPoint(x: trunkX, y: 0))
                trunk.addLine(to: CGPoint(x: trunkX, y: size.height))
                context.stroke(trunk, with: .color(baseLineColor), lineWidth: TreeBranchGeometry.lineWidth)
            } else {
                var topStem = Path()
                topStem.move(to: CGPoint(x: trunkX, y: 0))
                topStem.addLine(to: CGPoint(x: trunkX, y: max(0, midY - curveRadius)))
                context.stroke(topStem, with: .color(baseLineColor), lineWidth: TreeBranchGeometry.lineWidth)
            }

            var branch = Path()
            branch.move(to: CGPoint(x: trunkX, y: max(0, midY - curveRadius)))
            branch.addQuadCurve(
                to: CGPoint(x: trunkX + curveRadius, y: midY),
                control: CGPoint(x: trunkX, y: midY)
            )
            branch.addLine(to: CGPoint(x: endX, y: midY))

            let branchColor = isHighlighted ? Ink.fg.opacity(TreeBranchGeometry.highlightedOpacity) : baseLineColor
            context.stroke(
                branch,
                with: .color(branchColor),
                style: StrokeStyle(
                    lineWidth: isHighlighted ? TreeBranchGeometry.highlightedLineWidth : TreeBranchGeometry.lineWidth,
                    lineCap: .round,
                    lineJoin: .round
                )
            )
        }
        .allowsHitTesting(false)
    }
}

