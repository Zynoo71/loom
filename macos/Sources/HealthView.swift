import SwiftUI

struct HealthView: View {
    @State private var error: String?
    @State private var lastLoadAt: ContinuousClock.Instant?
    @State private var callsSeenAtLastLoad = 0
    private var catalog: Catalog { Catalog.shared }

    private struct Metrics {
        let logo, rowGap, bar, success, calls, errors, ttfb, speed, lastOK, gap, state, test: CGFloat
    }

    private var columnWidths: Metrics {
        Metrics(logo: 32, rowGap: 10, bar: 28, success: 72, calls: 52, errors: 38, ttfb: 44, speed: 48, lastOK: 54, gap: 10, state: 76, test: 52)
    }

    private struct Row {
        let state: PillState, label: String, tip: String, error: String
    }

    var body: some View {
        let rows = catalog.providers.map { ($0, row($0)) }
        let failingCount = rows.filter { $0.1.state == .bad }.count
        let subtitle: String = {
            if rows.isEmpty { return " " }
            if failingCount > 0 {
                return L("\(failingCount) failing: the last request or test got an error")
            }
            return L("Every provider answered its last request")
        }()
        Page(subtitle: subtitle) {
            if let error { Notice(text: L("Could not load: \(error)"), state: .bad) }
            VStack(spacing: 0) {
                if rows.isEmpty {
                    EmptyNote(text: L("Nothing yet"))
                } else {
                    columnHeadings
                    Rectangle().fill(Ink.line).frame(height: 1)
                }
                ForEach(Array(rows.enumerated()), id: \.element.0.id) { index, row in
                    if index > 0 { RowDivider() }
                    providerRow(row.0, row.1)
                }
            }
            .wellClip()
            .card()
        }
        .whenShown(.health) { await load() }
        .whenShown(.health, id: "\(catalog.callsSeen)") {
            if let lastLoadAt { try? await Task.sleep(until: lastLoadAt + Self.shortestTimeBetweenLoadsForNewCalls) }
            if !Task.isCancelled && catalog.callsSeen != callsSeenAtLastLoad { await load() }
        }
        .whenShown(.health) { await checkCLIs() }
    }

    private static let shortestTimeBetweenLoadsForNewCalls = Duration.seconds(15)

    private func load() async {
        lastLoadAt = .now
        callsSeenAtLastLoad = catalog.callsSeen
        do { try await catalog.loadHealth(); error = nil } catch { if !Task.isCancelled { self.error = error.localizedDescription } }
    }

    private func row(_ provider: Provider) -> Row {
        var healthRow: Row
        switch healthOf(provider) {
        case .ok: healthRow = Row(state: .ok, label: L("OK"), tip: "", error: "")
        case .idle: healthRow = Row(state: .idle, label: L("No calls yet"), tip: "", error: "")
        case .failing: healthRow = Row(state: .bad, label: L("Failing"), tip: "", error: provider.last_error ?? "")
        case .missing(let what): return Row(state: .warn, label: what, tip: "", error: "")
        }
        let lastCall = max(parseTime(provider.last_ok) ?? .distantPast, parseTime(provider.last_fail) ?? .distantPast)
        if let verdict = catalog.verdict(provider.id), let test = catalog.tests[provider.id], test.at.map({ $0 >= lastCall }) ?? true {
            healthRow = Row(state: verdict.state, label: verdict.label, tip: verdict.tip, error: verdict.failures.joined(separator: "  ·  "))
        }
        return healthRow
    }

    private func providerRow(_ provider: Provider, _ row: Row) -> some View {
        let calls = provider.calls_24h ?? 0, errors = provider.errors_24h ?? 0
        let isTestable = (provider.protocols ?? []).contains(where: \.testable)
        let cliStatus: CLIStatus? = { if case .done(let reply, _) = catalog.tests[provider.id] { reply.cli } else { nil } }()
        let modelCount = provider.models ?? 0
        let modelsLabel = modelCount == 1 ? L("1 model") : L("\(modelCount) models")
        let cliNote = cliStatus?.latest.map { L("CLI \($0) is out") } ?? ""
        let coolingNotes: [String] = (provider.keys ?? []).filter { $0.cooling == true }.map { key in
            let keyName = key.note ?? key.env ?? ""
            return L("\(keyName) resting")
        }
        let details: [String] = [Presets.protocolsText(provider.protocols ?? []), modelsLabel, cliNote] + coolingNotes
        let widths = columnWidths
        return HStack(spacing: widths.rowGap) {
            Logo(icon: Logos.provider(provider), title: provider.displayName, size: widths.logo)
            VStack(alignment: .leading, spacing: 1) {
                Text(provider.displayName).fontWeight(.medium).lineLimit(1)
                Group {
                    if row.error.isEmpty {
                        Text(details.filter { !$0.isEmpty }.joined(separator: " · ")).foregroundStyle(Ink.muted)
                    } else {
                        Text(row.error).foregroundStyle(row.state == .warn ? Ink.warn : Ink.bad).textSelection(.enabled)
                    }
                }
                .font(.ui(0.885)).lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: widths.gap) {
                cell(widths.success) {
                    if calls > 0 {
                        HStack(spacing: 6) {
                            HStack(spacing: 0) {
                                Rectangle().fill(Ink.ok).frame(width: widths.bar * Double(calls - errors) / Double(calls))
                                if errors > 0 { Rectangle().fill(Ink.bad) }
                            }
                            .frame(width: widths.bar, height: 4).bg(Ink.fg.opacity(0.07)).clipShape(.capsule)
                            Text(errors > 0 ? "\((Double(calls - errors) / Double(calls) * 1000).rounded(.down) / 10, specifier: "%g")%" : "100%")
                                .frame(minWidth: 38, alignment: .trailing)
                        }
                    } else {
                        Text("—")
                    }
                }
                cell(widths.calls) { Text("\(calls)") }
                cell(widths.errors) { Text("\(errors)").foregroundStyle(errors > 0 ? Ink.bad : Ink.fg) }
                cell(widths.ttfb) { provider.ttfb_ms.map { Text(durationLabel(milliseconds: $0)) } ?? Text("—").foregroundStyle(Ink.faint) }
                    .help(L("Median time to the first token over its streamed calls of 24 hours"))
                cell(widths.speed) { provider.out_per_s.map { Text("\(Int($0.rounded()))\(Text(" t/s").foregroundStyle(Ink.faint))") } ?? Text("—").foregroundStyle(Ink.faint) }
                    .help(L("Median output tokens a second, after the first, over its streamed calls of 24 hours"))
                cell(widths.lastOK) { Text(provider.last_ok.flatMap(parseTime).map { timeAgo($0) } ?? "—") }
            }
            HStack {
                if isTestRunning(provider.id) {
                    HStack(spacing: 6) {
                        PhysicsLoader(size: 13, color: Ink.fg, alwaysAnimates: true)
                        Text(row.label).font(.ui(0.846, .medium)).foregroundStyle(Ink.fgSecondary).lineLimit(1)
                    }
                } else {
                    Pill(state: row.state, label: row.label, tip: row.tip)
                }
            }
            .frame(width: widths.state)
            HStack {
                if isTestable {
                    Button(L("Test")) { Task { await catalog.runTest(provider.id) } }.buttonStyle(Secondary()).disabled(isTestRunning(provider.id))
                }
            }
            .frame(width: widths.test, alignment: .trailing)
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
        .frame(minHeight: 60)
    }

    private var columnHeadings: some View {
        let widths = columnWidths
        return HStack(spacing: widths.rowGap) {
            Color.clear.frame(width: widths.logo, height: 1)
            Text(L("Provider")).frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: widths.gap) {
                Text(L("Success")).frame(width: widths.success, alignment: .trailing)
                Text(L("Calls 24h")).frame(width: widths.calls, alignment: .trailing)
                Text(L("Errors")).frame(width: widths.errors, alignment: .trailing)
                Text("TTFB").frame(width: widths.ttfb, alignment: .trailing)
                Text(L("Output")).frame(width: widths.speed, alignment: .trailing)
                Text(L("Last OK")).frame(width: widths.lastOK, alignment: .trailing)
            }
            Color.clear.frame(width: widths.state + widths.rowGap + widths.test, height: 1)
        }
        .font(.ui(0.808, .medium)).foregroundStyle(Ink.muted).lineLimit(1)
        .padding(.horizontal, 16)
        .frame(height: 34).bg(Ink.well)
    }

    private func cell<Content: View>(_ width: CGFloat, @ViewBuilder _ content: () -> Content) -> some View {
        content().font(.ui(0.962, .medium)).monospacedDigit().lineLimit(1).frame(width: width, alignment: .trailing)
    }

    private func isTestRunning(_ id: String) -> Bool { if case .running = catalog.tests[id] { true } else { false } }

    private func checkCLIs() async {
        if catalog.providers.isEmpty { _ = try? await catalog.loadHealth() }
        for provider in catalog.providers where (provider.protocols ?? []).contains(where: { $0.format == .cli }) && provider.cli_missing != true && catalog.tests[provider.id] == nil {
            let cached = try? JSONDecoder().decode(TestReply.self, from: await API.send("POST", "/config/test", json: API.body(["provider": provider.id, "cached": true])))
            if let cached, let cachedStatus = cached.cli {
                catalog.tests[provider.id] = .done(cached, at: parseTime(cachedStatus.checked_at) ?? .now)
                Task {
                    if let checkedAgain = try? JSONDecoder().decode(TestReply.self, from: await API.send("POST", "/config/test", json: API.body(["provider": provider.id]))) {
                        catalog.tests[provider.id] = .done(checkedAgain, at: .now)
                    }
                }
            } else {
                Task { await catalog.runTest(provider.id) }
            }
        }
    }
}
