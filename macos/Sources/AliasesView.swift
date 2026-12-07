import SwiftUI

struct AliasesView: View {
    struct Row: Identifiable {
        let id = UUID()
        var alias: String
        var models: [Line] // the first serves; each next takes over when the one before fails before answering

        init(alias: String, models: [String]) {
            self.alias = alias
            self.models = (models.isEmpty ? [""] : models).map { Line(model: $0) }
        }
    }

    struct Line: Identifiable, Equatable {
        let id = UUID()
        var model: String
    }

    var body: some View {
        Page(subtitle: L("Short names any client can call, each for a model, or for several tried in turn")) {
            AliasesBody()
        }
    }
}

private struct AliasesBody: View {
    @State private var configState: ConfigState?
    @State private var rows: [AliasesView.Row] = []
    @State private var problem: SaveProblem?
    @State private var error: String?
    @State private var lastSave: Task<Void, Never>?
    @FocusState private var focus: UUID?
    private var catalog: Catalog { .shared }
    private var isPageShown: Bool { Shown.shared.page == .aliases }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if let error { Notice(text: error, state: .bad) }
            if let problem { SaveProblemView(problem: problem) { Task { await load() } } }
            if configState != nil { card }
        }
        .whenShown(.aliases) { await load() }
        .onChange(of: focus) { save() }
        .onChange(of: isPageShown) { if !isPageShown { save() } }
    }

    private var card: some View {
        VStack(spacing: 0) {
            ForEach($rows) { $row in
                if row.id != rows.first?.id { RowDivider() }
                AliasLine(row: $row, models: catalog.info?.models ?? [], providers: catalog.providers, focus: $focus, save: save) {
                    rows.removeAll { $0.id == row.id }
                    save()
                }
            }
            if !rows.isEmpty { RowDivider() }
            Button(action: addRow) {
                HStack(spacing: 7) {
                    Image(systemName: "plus").font(.system(size: 11, weight: .semibold))
                    Text(L("Add alias")).fontWeight(.medium)
                    Spacer(minLength: 0)
                }
                .foregroundStyle(Ink.muted)
                .padding(.horizontal, 16).frame(height: 40)
                .hoverFill()
            }
            .buttonStyle(.plain)
        }
        .wellClip()
        .card()
    }

    private func addRow() {
        if let empty = rows.last,
           empty.alias.trimmingCharacters(in: .whitespaces).isEmpty,
           empty.models.allSatisfy(\.model.isEmpty) {
            focus = empty.id
            return
        }
        rows.append(AliasesView.Row(alias: "", models: []))
    }

    private func load() async {
        do {
            configState = try await ConfigState.load()
            rows = configState?.aliases.map { AliasesView.Row(alias: $0.alias, models: $0.models) } ?? []
            problem = nil
            error = nil
            _ = try? await catalog.loadInfo()
        } catch {
            if !Task.isCancelled {
                self.error = L("Could not load: \(error.localizedDescription)")
            }
        }
    }

    private func save() {
        let saveBefore = lastSave
        lastSave = Task {
            await saveBefore?.value
            await writeCompleteRowsIfChanged()
        }
    }

    private func writeCompleteRowsIfChanged() async {
        guard let configState else { return }
        let completeAliases = rows.map { ($0.alias.trimmingCharacters(in: .whitespaces), $0.models.map(\.model).filter { !$0.isEmpty }) }
            .filter { !$0.0.isEmpty && !$0.1.isEmpty }
        guard !completeAliases.elementsEqual(configState.aliases, by: { $0.0 == $1.alias && $0.1 == $1.models }) else { return }
        do {
            try await configState.save(configState.with(aliases: completeAliases))
            self.configState = try await ConfigState.load()
            problem = nil
            _ = try? await catalog.loadInfo()
        } catch {
            problem = SaveProblem(error)
        }
    }
}

struct AliasLine: View {
    @Binding var row: AliasesView.Row
    let models: [Info.Model]
    let providers: [Provider]
    var focus: FocusState<UUID?>.Binding
    let save: () -> Void
    let remove: () -> Void
    @State private var hoveredLineID: UUID?
    @State private var isNameHovered = false
    @State private var nameBeforeEditing = ""
    @State private var isPickingPrimary = false
    @State private var isAddingFallback = false
    @State private var reordering = Reordering<AliasesView.Line>()

    private var kindOfFirstModel: ModelKind? { models.first { $0.id == row.models.first?.model }?.kind }

    private func pickableGroups(forLineAt lineIndex: Int) -> [(Provider, [String])] {
        let modelsOnOtherLines = Set(row.models.indices.filter { $0 != lineIndex }.map { row.models[$0].model })
        let requiredKind = lineIndex > 0 || row.models.count > 1 ? kindOfFirstModel : nil
        var groups: [(Provider, [String])] = []
        for model in models where (requiredKind == nil || model.kind == requiredKind) && !modelsOnOtherLines.contains(model.id) {
            let providerID = String(model.id.prefix { $0 != "/" })
            let provider = providers.first { $0.id == providerID } ?? Provider(knownOnlyByID: providerID)
            if let groupIndex = groups.firstIndex(where: { $0.0.id == providerID }) { groups[groupIndex].1.append(model.id) } else { groups.append((provider, [model.id])) }
        }
        return groups
    }

    private var canAddFallback: Bool {
        guard kindOfFirstModel?.triedInTurn == true else { return false }
        return !pickableGroups(forLineAt: row.models.count).isEmpty
    }

    var body: some View {
        let editing = focus.wrappedValue == row.id
        let emptyName = row.alias.trimmingCharacters(in: .whitespaces).isEmpty
        let incomplete = emptyName || row.models.first?.model.isEmpty == true
        ZStack(alignment: .topLeading) {
            VStack(spacing: Self.spaceBetweenLines) {
                ForEach(Array(row.models.enumerated()), id: \.element.id) { index, line in
                    DraggedIntoOrder(line: line, lines: $row.models, reordering: reordering, save: save) {
                        modelAndItsTools(line, at: index, editing: editing, incomplete: incomplete)
                            .frame(height: Self.lineHeight)
                            .contentShape(.rect)
                    }
                    .padding(.leading, Self.sideInset + Self.nameWidth + Self.arrowWidth + 2 * Self.spaceBetweenColumns)
                    .padding(.trailing, Self.sideInset)
                    .onHover { isInside in
                        guard !reordering.isLifting else { return }
                        withAnimation(.easeOut(duration: 0.12)) { hoveredLineID = isInside ? line.id : hoveredLineID == line.id ? nil : hoveredLineID }
                    }
                    .zIndex(reordering.isLifted(line) ? 1 : 0)
                }
            }
            VStack(spacing: Self.spaceBetweenLines) {
                ForEach(row.models.indices, id: \.self) { index in
                    HStack(spacing: Self.spaceBetweenColumns) {
                        if index == 0 {
                            nameField(editing: editing, emptyName: emptyName)
                            Image(systemName: "arrow.right").font(.system(size: 10, weight: .semibold)).foregroundStyle(Ink.faint)
                                .frame(width: Self.arrowWidth)
                        } else {
                            Color.clear.frame(width: Self.nameWidth, height: Self.lineHeight)
                            Image(systemName: "arrow.turn.down.right").font(.system(size: 10, weight: .semibold)).foregroundStyle(Ink.faint)
                                .frame(width: Self.arrowWidth)
                                .help(L("Tried when the one above fails before answering"))
                        }
                    }
                }
            }
            .padding(.leading, Self.sideInset)
        }
        .padding(.vertical, 6)
    }

    private static let nameWidth: CGFloat = 200
    private static let arrowWidth: CGFloat = 14
    private static let lineHeight: CGFloat = 28
    private static let spaceBetweenColumns: CGFloat = 6
    private static let sideInset: CGFloat = 8
    private static let spaceBetweenLines: CGFloat = 2

    private struct DraggedIntoOrder<Content: View>: View {
        let line: AliasesView.Line
        @Binding var lines: [AliasesView.Line]
        let reordering: Reordering<AliasesView.Line>
        let save: () -> Void
        @ViewBuilder var content: Content

        var body: some View {
            content.reorderable(line, of: $lines, in: reordering) { _ in save() }
        }
    }

    private func nameField(editing: Bool, emptyName: Bool) -> some View {
        TextField("", text: $row.alias, prompt: Text(L("short name")))
            .textFieldStyle(.plain).font(.code())
            .focused(focus, equals: row.id)
            .task { if row.alias.isEmpty && row.models.allSatisfy(\.model.isEmpty) { focus.wrappedValue = row.id } }
            .onSubmit { advanceOrSave() }
            .onKeyPress(.tab) {
                guard !emptyName && row.models.first?.model.isEmpty == true else { return .ignored }
                advanceOrSave()
                return .handled
            }
            .onChange(of: editing) { if editing { nameBeforeEditing = row.alias } }
            .onKeyPress(.escape) {
                abandonNameEdit()
                return .handled
            }
            .padding(.horizontal, 8).frame(width: Self.nameWidth, height: Self.lineHeight)
            .controlSurface(lit: editing, radius: 7,
                            fill: editing ? Ink.control : emptyName ? (isNameHovered ? Ink.hover : Ink.control) : isNameHovered ? Ink.hover : .clear,
                            edge: emptyName ? Ink.edge : .clear)
            .onHover { isInside in withAnimation(.easeOut(duration: 0.12)) { isNameHovered = isInside } }
    }

    private func modelAndItsTools(_ line: AliasesView.Line, at index: Int, editing: Bool, incomplete: Bool) -> some View {
        let isHovered = hoveredLineID == line.id && !reordering.isLifting
        return HStack(spacing: 6) {
            ModelPicker(value: $row.models[index].model, groups: pickableGroups(forLineAt: index),
                        placeholder: index == 0 ? L("Choose a model") : L("Choose one to fall back on"),
                        width: nil, bare: true, hint: isHovered,
                        opened: index == 0 ? $isPickingPrimary : nil)
                .onChange(of: line.model) {
                    save()
                    guard index == 0 && !line.model.isEmpty && row.alias.trimmingCharacters(in: .whitespaces).isEmpty else { return }
                    Task { focus.wrappedValue = row.id }
                }
            if index == row.models.count - 1 && canAddFallback {
                fallbackButton(editing: editing).opacity(reordering.isLifting ? 0 : 1)
            }
            Spacer(minLength: 0)
            if row.models.count > 1 {
                Image(systemName: "line.3.horizontal").font(.system(size: 10, weight: .semibold)).frame(width: 24, height: 28)
                    .foregroundStyle(Ink.muted)
                    .help(L("Drag to change the order they are tried in"))
                    .opacity(isHovered ? 1 : 0)
            }
            if index == 0 {
                tool("xmark", L("Remove"), remove)
                    .opacity(reordering.isLifting ? 0 : isHovered || editing || incomplete ? 1 : 0)
            } else {
                tool("xmark", L("Remove")) {
                    row.models.remove(at: index)
                    save()
                }
                .opacity(isHovered ? 1 : 0)
            }
        }
    }

    private func abandonNameEdit() {
        row.alias = nameBeforeEditing
        if nameBeforeEditing.trimmingCharacters(in: .whitespaces).isEmpty && row.models.allSatisfy(\.model.isEmpty) {
            remove()
        } else {
            focus.wrappedValue = nil
        }
    }

    private func advanceOrSave() {
        let emptyName = row.alias.trimmingCharacters(in: .whitespaces).isEmpty
        if !emptyName && row.models.first?.model.isEmpty == true {
            focus.wrappedValue = nil
            WindowChrome.restFocus()
            Task { isPickingPrimary = true }
        } else {
            focus.wrappedValue = nil
            save()
        }
    }

    private func fallbackButton(editing: Bool) -> some View {
        Button {
            WindowChrome.restFocus()
            isAddingFallback = true
        } label: {
            HStack(spacing: 4) {
                Image(systemName: "plus").font(.system(size: 9.5, weight: .semibold))
                Text(L("Fallback")).font(.ui(0.846, .medium))
            }
            .foregroundStyle(isAddingFallback ? Ink.fg : Ink.muted)
        }
        .buttonStyle(Quiet(fill: isAddingFallback ? Ink.control : .clear))
        .controlEdge(lit: isAddingFallback, radius: 7, edge: .clear)
        .opacity(hoveredLineID != nil || editing || isAddingFallback ? 1 : 0)
        .help(L("Add a model to fall back on when the one before fails before answering"))
        .popover(isPresented: $isAddingFallback, arrowEdge: .bottom) {
            let fallbackGroups = pickableGroups(forLineAt: row.models.count)
            ModelMenu(value: "", groups: fallbackGroups, first: nil, face: { ModelPicker.face($0, in: fallbackGroups) }) { picked in
                isAddingFallback = false
                if !picked.isEmpty {
                    row.models.append(AliasesView.Line(model: picked))
                    save()
                }
            }
        }
    }

    private func tool(_ symbol: String, _ help: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Image(systemName: symbol).font(.system(size: 10, weight: .semibold)).frame(width: 24, height: 28) }
            .buttonStyle(.borderless).foregroundStyle(Ink.muted).help(help)
    }
}

extension ConfigState {
    var aliases: [(alias: String, models: [String])] {
        guard case .object(let members)? = config["aliases"] else { return [] }
        return members.map { ($0.0, Self.models(of: $0.1)) }
    }

    static func models(of alias: JSON) -> [String] {
        alias.string.map { [$0] } ?? (alias["models"]?.array ?? []).compactMap(\.string)
    }

    static func alias(_ models: [String]) -> JSON {
        models.count == 1 ? .string(models[0]) : .object([("models", .array(models.map { .string($0) }))])
    }

    func with(aliases: [(String, [String])]) -> JSON {
        var edited = config
        if case .null = edited { edited = .object([]) }
        edited["aliases"] = aliases.isEmpty ? nil : .object(aliases.map { ($0.0, Self.alias($0.1)) })
        return edited
    }
}
