import SwiftUI

struct CallsView: View {
    @State private var pickedCallID: Call.ID?
    /// Empty on the first page, the latest, where new calls come in live; the older pages stay as they were read.
    @State private var olderPages: [[Call]] = []
    @State private var isTurningPage = false
    @State private var rowLayout = CallRow.Layout(listWidth: 835)
    @Environment(\.pageShown) private var isPageShown
    private var catalog: Catalog { Catalog.shared }

    private static let dividerHeight: CGFloat = 1
    nonisolated private static let pageHorizontalPadding: CGFloat = 40

    private struct Day: Identifiable {
        let label: String
        var calls: [Call] = []
        var id: String { label }
    }

    /// A day's head holds no sums: a page holds a part of a day.
    private func groupedByDay(_ calls: [Call]) -> [Day] {
        var days: [Day] = []
        for call in calls {
            let label = parseTime(call.time).map { dayLabel($0) } ?? ""
            if days.last?.label != label { days.append(Day(label: label)) }
            days[days.count - 1].calls.append(call)
        }
        return days
    }

    var body: some View {
        let page = olderPages.last ?? catalog.calls
        let pageOffset = olderPages.count * Catalog.callsPerPage
        let isOnFirstPage = olderPages.isEmpty
        let turnToNewer: (() -> Void)? = isOnFirstPage || isTurningPage ? nil : { olderPages.removeLast() }
        let turnToOlder: (() -> Void)? = pageOffset + page.count >= catalog.keptCallCount || isTurningPage ? nil : { turnToOlderPage(from: page) }
        let rangeText = page.isEmpty
            ? L("No calls yet")
            : (L("\(pageOffset + 1)–\(pageOffset + page.count) of \(catalog.keptCallCount.formatted())"))
        Page(subtitle: isOnFirstPage ? L("Live · ") + rangeText : rangeText, scrollToTopTrigger: olderPages.count) {
            if catalog.keptCallCount > Catalog.callsPerPage {
                ControlGroup {
                    Button { turnToNewer?() } label: { Image(systemName: "chevron.left") }.disabled(turnToNewer == nil).help(L("Newer"))
                    Button { turnToOlder?() } label: { Image(systemName: "chevron.right") }.disabled(turnToOlder == nil).help(L("Older"))
                }
            }
        } content: {
            if page.isEmpty { EmptyNote(text: L("Calls through Loom show here as they come in.")).well() }
            ForEach(groupedByDay(page)) { day in
                VStack(alignment: .leading, spacing: 8) {
                    SectionTitle(text: day.label, note: callsText(day.calls.count)).padding(.leading, 4)
                    VStack(spacing: 0) {
                        ForEach(Array(day.calls.enumerated()), id: \.element.id) { index, call in
                            if index > 0 { RowDivider(inset: CallRow.inset) }
                            CallRow(call: call, layout: rowLayout, picked: call.id == pickedCallID, isNewlyArrived: isOnFirstPage && catalog.newlyArrivedCallIDs.contains(call.id))
                                .transition(.move(edge: .top).combined(with: .opacity))
                        }
                    }
                    .rows(rowMap(of: day), fill: Ink.hover) { id in pickedCallID = pickedCallID == id ? nil : id }
                    .wellClip()
                    .well()
                }
                .padding(.bottom, 10)
            }
        }
        .onGeometryChange(for: CallRow.Layout.self) { proxy in
            CallRow.Layout(listWidth: max(0, proxy.size.width - Self.pageHorizontalPadding))
        } action: { newLayout in
            rowLayout = newLayout
        }
        .ignoresSafeArea(.container, edges: .top)
        .inspector(isPresented: Binding(get: { isPageShown && pickedCallID != nil }, set: { isPresented in if !isPresented { pickedCallID = nil } })) {
            if let id = pickedCallID { CallDetail(id: id).id(id).inspectorColumnWidth(min: 340, ideal: 400, max: 560) }
        }
        .onChange(of: olderPages.count) { pickedCallID = nil }
        .onChange(of: isPageShown) { if !isPageShown { catalog.newlyArrivedCallIDs = [] } }
    }

    private func rowMap(of day: Day) -> RowMap<Int> {
        var map = RowMap<Int>()
        for (index, call) in day.calls.enumerated() {
            if index > 0 { map.add(nil, height: Self.dividerHeight) }
            map.add(call.id, height: CallRow.height)
        }
        return map
    }

    private func turnToOlderPage(from shown: [Call]) {
        guard let oldestShown = shown.last else { return }
        isTurningPage = true
        Task {
            if let page = try? await catalog.older(than: oldestShown.id), !page.isEmpty { olderPages.append(page) }
            isTurningPage = false
        }
    }
}

struct CallRow: View {
    struct Layout: Equatable {
        static let horizontalPadding: CGFloat = 14
        static let timeColumnWidth: CGFloat = 40
        static let logoSize: CGFloat = 26
        static let columnSpacing: CGFloat = 12
        static let latencyColumnWidth: CGFloat = 72
        static let tokensColumnWidth: CGFloat = 120
        static let outcomeColumnWidth: CGFloat = 72

        private static let wideModelThreshold: CGFloat = 760
        private static let clientThreshold: CGFloat = 680
        private static let tokensThreshold: CGFloat = 580
        private static let latencyThreshold: CGFloat = 430
        private static let wideModelWidth: CGFloat = 230
        private static let compactModelWidth: CGFloat = 165

        let showsClient: Bool
        let showsTokens: Bool
        let showsLatency: Bool
        let fixedModelWidth: CGFloat?

        init(listWidth: CGFloat) {
            showsClient = listWidth >= Self.clientThreshold
            showsTokens = listWidth >= Self.tokensThreshold
            showsLatency = listWidth >= Self.latencyThreshold
            fixedModelWidth = showsClient ? (listWidth >= Self.wideModelThreshold ? Self.wideModelWidth : Self.compactModelWidth) : nil
        }

        var minimumWidth: CGFloat {
            let gapCount = 3 + (showsClient ? 1 : 0) + (showsLatency ? 1 : 0) + (showsTokens ? 1 : 0)
            let base = 2 * Self.horizontalPadding + Self.timeColumnWidth + Self.logoSize + Self.outcomeColumnWidth
                + CGFloat(gapCount) * Self.columnSpacing
            return base
                + (fixedModelWidth ?? 0)
                + (showsLatency ? Self.latencyColumnWidth : 0)
                + (showsTokens ? Self.tokensColumnWidth : 0)
        }
    }

    private static let glowSeconds = 1.8

    static let height: CGFloat = 54 // fixed: the list finds its rows by it (RowMap)
    static let inset = Layout.horizontalPadding + Layout.timeColumnWidth + Layout.columnSpacing // the lines between rows start at the logo
    let call: Call
    let layout: Layout
    let picked: Bool
    let isNewlyArrived: Bool
    @State private var isGlowing = false

    var body: some View {
        let usage = call.usage
        let inputTokens = usage.in + usage.cache_read + usage.cache_write
        HStack(spacing: Layout.columnSpacing) {
            column(parseTime(call.time).map(twentyFourHourClock) ?? "", "", width: Layout.timeColumnWidth, alignment: .leading, ink: Ink.muted)
            Logo(icon: Logos.model(call.upstream_model ?? call.model, provider: call.provider), title: call.model, size: Layout.logoSize)
            if let modelWidth = layout.fixedModelWidth {
                modelSummary.frame(width: modelWidth, alignment: .leading)
            } else {
                modelSummary.frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            }
            if layout.showsClient {
                HStack(spacing: 6) {
                    if let client = call.client, !client.isEmpty {
                        ClientLogo(name: client, logo: call.client_logo, size: 14)
                        Text(client).font(.ui(0.962)).foregroundStyle(Ink.fgSecondary).lineLimit(1)
                    }
                }
                .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            }
            if layout.showsLatency {
                column(durationLabel(milliseconds: call.ms), CallDetail.ttfbCaption(for: call), width: Layout.latencyColumnWidth)
            }
            if layout.showsTokens {
                column(inputTokens > 0 || usage.out > 0 ? "\(compact(inputTokens)) → \(compact(usage.out))" : "—",
                       inputTokens > 0 && usage.cache_read > 0 ? (L("\(usage.cache_read * 100 / inputTokens)% cached")) : "", width: Layout.tokensColumnWidth)
            }
            if call.status >= 400 {
                column(String(call.status), "", width: Layout.outcomeColumnWidth, ink: Ink.bad)
            } else {
                column(call.priced ? money(call.currency, call.cost) : "—", "", width: Layout.outcomeColumnWidth, ink: call.priced ? Ink.fgSecondary : Ink.faint)
            }
        }
        .monospacedDigit()
        .padding(.horizontal, Layout.horizontalPadding)
        .frame(height: CallRow.height)
        .bg(picked ? Ink.press : isGlowing ? Ink.dataSoft : .clear)
        .onAppear {
            guard isNewlyArrived else { return }
            isGlowing = true
            withAnimation(.easeOut(duration: Self.glowSeconds)) { isGlowing = false }
        }
    }

    private var modelSummary: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(bareModel(call.model, provider: call.provider)).font(.ui(0.962, .medium)).lineLimit(1).truncationMode(.middle)
            if let error = call.error, !error.isEmpty {
                Text(error).font(.ui(0.846)).foregroundStyle(Ink.bad).lineLimit(1)
            } else {
                Text(call.provider.isEmpty ? " " : Catalog.shared.providerName(call.provider)).font(.ui(0.846)).foregroundStyle(Ink.muted).lineLimit(1)
            }
        }
    }

    /// In the model's lines' type and spacing, so every column shares their two baselines.
    private func column(_ figure: String, _ qualifier: String, width: CGFloat, alignment: HorizontalAlignment = .trailing,
                        ink: Color = Ink.fgSecondary) -> some View {
        VStack(alignment: alignment, spacing: 3) {
            Text(figure).font(.ui(0.962)).foregroundStyle(ink)
            if !qualifier.isEmpty {
                Text(qualifier).font(.ui(0.846)).foregroundStyle(Ink.faint)
            }
        }
        .lineLimit(1)
        .frame(width: width, alignment: Alignment(horizontal: alignment, vertical: .center))
    }
}

struct CallDetail: View {
    let id: Int
    @State private var call: Call?
    @State private var bodies: CallBodies?
    @State private var bodyMode = BodyMode.preview
    @State private var isShowingBodies = false
    @State private var error: String?
    private var catalog: Catalog { Catalog.shared }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if let call {
                    HStack(spacing: 10) {
                        Logo(icon: Logos.model(call.upstream_model ?? call.model, provider: call.provider), title: call.model, size: 28)
                        Text(call.model).font(.ui(1.08, .semibold)).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: 0)
                        Pill(state: call.status >= 400 ? .bad : .ok, label: String(call.status))
                    }
                    content(call)
                }
                if let error { Notice(text: L("Could not load: \(error)"), state: .bad) }
            }
            .padding(16)
        }
        .task {
            do {
                let loaded = try await API.get("/calls/\(id)", as: Call.self)
                call = loaded
                bodies = CallBodies(loaded)
            } catch {
                self.error = error.localizedDescription
            }
        }
        .sheet(isPresented: $isShowingBodies) {
            if let call, let bodies { BodySheet(title: call.model, bodies: bodies, mode: $bodyMode) }
        }
    }

    @ViewBuilder private func content(_ call: Call) -> some View {
        let usage = call.usage
        if let error = call.error, !error.isEmpty { Notice(text: error, state: .bad) }
        let cachedPart = usage.cache_read > 0 ? (L("\(compact(usage.cache_read)) cached")) : ""
        let writtenPart = usage.cache_write > 0 ? (L("\(compact(usage.cache_write)) written")) : ""
        let cacheParts = [cachedPart, writtenPart].filter { !$0.isEmpty }
        let reasoningPart = usage.reasoning > 0 ? (L("\(compact(usage.reasoning)) reasoning")) : ""
        Grid(horizontalSpacing: 0, verticalSpacing: 0) {
            GridRow {
                fact(L("Latency"), durationLabel(milliseconds: call.ms), Self.ttfbCaption(for: call))
                fact(L("Cost"), call.priced ? money(call.currency, call.cost) : "—", Self.costCaption(for: call))
            }
            GridRow {
                fact(L("Input"), compact(usage.in), cacheParts.joined(separator: " · "))
                fact(L("Output"), compact(usage.out), reasoningPart)
            }
        }
        .card()
        let rows = detailRows(call)
        Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 7) {
            ForEach(rows, id: \.0) { label, value in
                GridRow {
                    Text(label).foregroundStyle(Ink.muted)
                    Text(value).monospacedDigit().textSelection(.enabled)
                }
            }
        }
        .font(.ui(0.923))
        .padding(.horizontal, 16).padding(.vertical, 14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
        if call.req_body == nil && call.resp_body == nil {
            SectionTitle(text: L("Bodies"))
            Text(L("Not kept. Loom records them only while Record bodies is on in Settings, for the days set there."))
                .font(.ui(0.923)).foregroundStyle(Ink.muted)
                .padding(.horizontal, 16).padding(.vertical, 14)
                .frame(maxWidth: .infinity, alignment: .leading)
                .card()
        } else if let bodies {
            BodyBlock(recorded: bodies.request, mode: bodies.shownMode(bodyMode)) {
                BodyModePicker(bodies: bodies, mode: $bodyMode)
                Button { isShowingBodies = true } label: {
                    Image(systemName: "arrow.up.left.and.arrow.down.right").font(.system(size: 12, weight: .medium)).frame(width: 15, height: 15)
                }
                .buttonStyle(.borderless).help(L("Open larger"))
            }
            BodyBlock(recorded: bodies.response, mode: bodies.shownMode(bodyMode))
        }
    }

    static func ttfbCaption(for call: Call) -> String {
        guard call.stream, let ttfb = call.ttfb_ms, ttfb > 0 else { return "" }
        return "TTFB " + durationLabel(milliseconds: ttfb)
    }

    static func costCaption(for call: Call) -> String {
        guard !call.priced, call.status < 400 else { return "" }
        return L("no price set")
    }

    static func modelDisplay(for call: Call) -> String {
        let bare = bareModel(call.model, provider: call.provider)
        guard let upstream = call.upstream_model, !upstream.isEmpty, upstream != call.model, upstream != bare else {
            return call.model
        }
        return call.model + " → " + upstream
    }

    private func detailRows(_ call: Call) -> [(String, String)] {
        let keySuffix = call.key_env.flatMap { env in env.isEmpty ? nil : " · " + (catalog.keyNotes[call.provider]?[env] ?? env) } ?? ""
        let timeText = parseTime(call.time)?.formatted(Date.FormatStyle(date: .abbreviated, time: .standard).locale(L10n.locale)) ?? call.time
        var rows: [(String, String)] = [
            (L("Time"), timeText),
            (L("Model"), Self.modelDisplay(for: call)),
            (L("Provider"), call.provider + keySuffix),
        ]
        if let client = call.client {
            rows.append((L("Client"), client + (call.user_agent.map { " · " + $0 } ?? "")))
        }
        rows.append((L("Protocol"), "\(call.from) → \(call.to)" + (call.stream ? L(" · stream") : "")))
        rows.append((L("Cache read"), compact(call.usage.cache_read)))
        rows.append((L("Cache write"), compact(call.usage.cache_write)))
        rows.append((L("Reasoning"), compact(call.usage.reasoning)))
        if let task = call.task, !task.isEmpty { rows.append((L("Task"), task)) }
        if let notice = call.notice, !notice.isEmpty { rows.append((L("Notice"), notice)) }
        return rows
    }

    private func fact(_ label: String, _ value: String, _ caption: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(label).font(.ui(0.885, .medium)).foregroundStyle(Ink.muted)
            Text(value).font(.ui(1.3, .semibold)).tracking(-0.5).monospacedDigit().padding(.top, 4)
            Text(caption.isEmpty ? " " : caption).font(.ui(0.846)).foregroundStyle(Ink.muted).padding(.top, 3)
        }
        .padding(.horizontal, 16).padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }
}
