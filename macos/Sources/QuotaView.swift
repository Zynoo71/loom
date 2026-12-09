import Observation
import SwiftUI


func ordered(_ limits: [Limit], order: [String] = AgentOrder.names) -> [Limit] {
    let rank = { (limit: Limit) in order.firstIndex(of: limit.name) ?? order.count }
    return limits.filter { !$0.isPlan }.sorted { rank($0) < rank($1) } + limits.filter(\.isPlan)
}

struct LimitTable: View {
    let limits: [Limit]
    let logo: (Limit) -> String?
    let usage: UsageReport?

    @State private var agentRows: [Limit] = []
    @State private var reordering = Reordering<Limit>()

    var body: some View {
        let plans = limits.filter(\.isPlan)
        VStack(spacing: 0) {
            agentsGroup(isLast: plans.isEmpty)
            group(plans, isLast: true)
        }
        .wellClip()
        .card()
        .onAppear { syncAgents() }
        .onChange(of: limits) { syncAgents() }
        .onChange(of: AgentOrder.tracker.revision) { syncAgents() }
    }

    private func syncAgents() {
        let orderedAgents = ordered(limits).filter { !$0.isPlan }
        if agentRows != orderedAgents { agentRows = orderedAgents }
    }

    @ViewBuilder private func agentsGroup(isLast: Bool) -> some View {
        if !agentRows.isEmpty {
            ForEach(Array(agentRows.enumerated()), id: \.element.id) { index, limit in
                VStack(spacing: 0) {
                    if index > 0 { RowDivider() }
                    LimitRowView(limit: limit, logo: logo(limit), usage: usage)
                }
                .reorderable(limit, of: $agentRows, in: reordering) { order in
                    AgentOrder.merge(order.map(\.name))
                }
            }
            if !isLast { RowDivider() }
        }
    }

    @ViewBuilder private func group(_ rows: [Limit], isLast: Bool) -> some View {
        if !rows.isEmpty {
            ForEach(Array(rows.enumerated()), id: \.element.id) { index, limit in
                if index > 0 { RowDivider() }
                LimitRowView(limit: limit, logo: logo(limit), usage: usage)
            }
            if !isLast { RowDivider() }
        }
    }
}

func balanceTip(_ limit: Limit) -> String {
    let parts = limit.balance.map { balance in (balance.parts ?? []).map { "\($0.name) \(money(balance.currency, $0.amount))" }.joined(separator: " · ") } ?? ""
    let read = parseTime(limit.checked_at).map { L("Read \(timeAgo($0))") } ?? ""
    let failed = limit.balance != nil ? limit.error.map { L("Could not read it again: \($0)") } ?? "" : ""
    return [parts, read, failed].filter { !$0.isEmpty }.joined(separator: "\n")
}

struct LimitRowView: View {
    let limit: Limit
    let logo: String?
    let usage: UsageReport?

    static let horizontalInset: CGFloat = 18
    private static let columnSpacing: CGFloat = 24
    private static let windowCellSpacing: CGFloat = 20
    private static let leadingColumnShare: CGFloat = 0.28
    private static let narrowestLeadingColumn: CGFloat = 268

    static func leadingColumnWidth(inRowOfWidth rowWidth: CGFloat) -> CGFloat {
        max(narrowestLeadingColumn, (rowWidth - horizontalInset * 2) * leadingColumnShare)
    }

    static func widthBesideLeadingColumn(inRowOfWidth rowWidth: CGFloat) -> CGFloat {
        rowWidth - horizontalInset * 2 - leadingColumnWidth(inRowOfWidth: rowWidth) - columnSpacing
    }

    static func longWindowCellWidth(inRowOfWidth rowWidth: CGFloat) -> CGFloat {
        (widthBesideLeadingColumn(inRowOfWidth: rowWidth) - windowCellSpacing) / 2
    }

    @State private var rowWidth: CGFloat = 0

    private var leadingColumnWidth: CGFloat {
        rowWidth > 0 ? Self.leadingColumnWidth(inRowOfWidth: rowWidth) : Self.narrowestLeadingColumn
    }
    private static let minutesPerDay = 1440

    private var spent: UsageReport.Group? {
        limit.kind == .agent ? usage?.direct?.first { $0.agent == limit.name } : usage?.providers.first { $0.name == limit.name }
    }

    private var spentNote: String {
        limit.kind == .agent
            ? L("Called directly, not through Loom, from the agent's own logs, at list price")
            : L("Through Loom")
    }

    var body: some View {
        let reading = limit.windows.isEmpty && limit.error == nil
        let hasDetail = (spent?.calls ?? 0) > 0 && spent?.models != nil && usage != nil

        return VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top, spacing: Self.columnSpacing) {
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 11) {
                        Logo(icon: logo, title: limit.title, size: 30)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(limit.title).font(.ui(1.037, .semibold)).tracking(-0.2).lineLimit(1)
                            if let note = planNote(limit) { Text(note).font(.ui(0.846)).foregroundStyle(Ink.muted).lineLimit(1) }
                        }
                    }

                    SpentCell(group: spent, note: spentNote, alignment: .leading, subtitleSize: 0.78)
                }
                .frame(width: leadingColumnWidth, alignment: .leading)

                VStack(alignment: .leading, spacing: 10) {
                    if limit.windows.isEmpty, let error = limit.error {
                        Text(error).font(.ui(0.885)).foregroundStyle(Ink.bad).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        VStack(spacing: 14) {
                            ForEach(windowGroups(limit.windows)) { group in
                                let short = group.windows.first { $0.minutes <= Self.minutesPerDay }
                                let longWindows = group.windows.filter { $0.minutes > Self.minutesPerDay }
                                HStack(spacing: Self.windowCellSpacing) {
                                    LimitCell(window: short, kind: group.name.map(localizedWindowGroup) ?? short.map(windowName),
                                              reading: reading, none: L("No 5-hour limit"), horizontalPadding: 0)
                                    LimitCell(window: longWindows.first, kind: longWindows.first.map(windowName), reading: reading, none: L("No weekly limit"), horizontalPadding: 0)
                                }
                                ForEach(Array(longWindows.dropFirst().enumerated()), id: \.offset) { _, furtherLongWindow in
                                    HStack(spacing: Self.windowCellSpacing) {
                                        Color.clear.frame(maxWidth: .infinity)
                                        LimitCell(window: furtherLongWindow, kind: windowName(furtherLongWindow), reading: reading, none: "", horizontalPadding: 0)
                                    }
                                }
                            }
                        }
                        if !limit.windows.isEmpty, let error = limit.error {
                            Text(error).font(.ui(0.846)).foregroundStyle(Ink.bad).lineLimit(1)
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }

            if let spent, hasDetail, let usage {
                HStack(alignment: .top, spacing: Self.columnSpacing) {
                    SpendModelsList(agent: spent, defaultLimit: 3, expandable: true)
                        .frame(width: leadingColumnWidth, alignment: .leading)

                    SpendBarChart(agent: spent, report: usage, height: 86)
                        .frame(maxWidth: .infinity)
                }
            }
        }
        .padding(.horizontal, Self.horizontalInset)
        .padding(.vertical, 16)
        .frame(minHeight: 68)
        .onGeometryChange(for: CGFloat.self, of: \.size.width) { rowWidth = $0 }
    }

}

struct SpentCell: View {
    let group: UsageReport.Group?
    let note: String
    var alignment: HorizontalAlignment = .trailing
    var subtitleSize: CGFloat = 0.852

    var body: some View {
        VStack(alignment: alignment, spacing: 3) {
            if let group, group.calls > 0 {
                let line = "\(compact(group.in + group.out)) tokens · " + callsText(group.calls)
                Text(costToTheCent(group.cost)).font(.ui(1.11, .semibold)).tracking(-0.3).rolls(costToTheCent(group.cost))
                Text(line).font(.ui(subtitleSize)).foregroundStyle(Ink.muted).rolls(line)
            } else {
                Text("—").foregroundStyle(Ink.faint)
            }
        }
        .monospacedDigit().lineLimit(1)
        .help(group.map { $0.tokens.kinds + "\n\n" + note } ?? "")
    }
}

func periodName(_ period: String) -> String {
    if period == "today" { return L("Today") }
    return Int(period.dropLast()).map { L("\($0) days") } ?? period
}

struct LimitCell: View {
    let window: LimitWindow?
    let kind: String?
    let reading: Bool
    let none: String
    var horizontalPadding: CGFloat = 20

    var body: some View {
        Group {
            if let window {
                let resets = parseTime(window.resets_at)
                let over = resets.map { $0 <= .now } ?? false
                let used = over ? 0 : min(100, max(0, window.used))
                VStack(alignment: .leading, spacing: 8) {
                    ViewThatFits(in: .horizontal) {
                        heading(window: window, used: used, resets: resets, over: over, full: true)
                        heading(window: window, used: used, resets: resets, over: over, full: false)
                    }
                    PaceBar(usedPercent: used, timeGonePercent: over ? nil : resets.flatMap { gone(window, until: $0) }, span: span(window))
                }
            } else if reading {
                VStack(alignment: .leading, spacing: 8) {
                    HStack { Text("00%").font(.ui(1.11, .semibold)); Spacer(); Text(L("Resets in 0h 0m")).font(.ui(0.852)) }
                    PaceBar(usedPercent: 0, timeGonePercent: nil, span: "")
                }
                .redacted(reason: .placeholder)
            } else {
                Text(none).font(.ui(0.889)).foregroundStyle(Ink.faint)
            }
        }
        .padding(.horizontal, horizontalPadding)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func heading(window: LimitWindow, used: Double, resets: Date?, over: Bool, full: Bool) -> some View {
        let resetText: String = {
            if over { return L("Started over") }
            guard let resets else { return "" }
            let timeLeft = localizedTimeLeft(resets)
            if window.paused == true {
                return full ? L("Resets with weekly · \(timeLeft)") : L("Resets in \(timeLeft)")
            }
            guard full else { return timeLeft }
            return L("Resets in \(timeLeft)")
        }()
        return HStack(alignment: .firstTextBaseline, spacing: 7) {
            Text("\(Int(used.rounded()))%").font(.ui(1.11, .semibold)).tracking(-0.3).monospacedDigit()
                .foregroundStyle(UsageGauge.tint(used) ?? Ink.fg).rolls(used).frame(minWidth: 36, alignment: .leading)
            if let kind { Text(kind).font(.ui(0.889, .medium)).foregroundStyle(Ink.fgSecondary).lineLimit(1) }
            Spacer(minLength: 8)
            Text(resetText)
                .font(.ui(0.852)).foregroundStyle(Ink.muted).monospacedDigit().lineLimit(1)
                .help(resets.map { $0.formatted(Date.FormatStyle(date: .abbreviated, time: .shortened).locale(L10n.locale)) } ?? "")
        }
    }

    private func gone(_ window: LimitWindow, until: Date) -> Double? {
        let remainingMinutes = until.timeIntervalSinceNow / 60
        guard window.paused != true, remainingMinutes <= Double(window.minutes) else { return nil }
        return min(100, max(0, 100 - remainingMinutes / Double(window.minutes) * 100))
    }

    private func span(_ window: LimitWindow) -> String {
        if window.monthly == true { return L("the month") }
        if window.minutes == 10080 { return L("the week") }
        return L("the \(windowName(window))")
    }
}

struct PaceBar: View {
    let usedPercent: Double
    let timeGonePercent: Double?
    let span: String

    static let tick = Ink.fg.opacity(0.55)

    var body: some View {
        UsageGauge(usedPercent: usedPercent, height: 4.5, accent: true, evenPacePercent: timeGonePercent)
            .help(timeGonePercent.map { L("\(Int($0.rounded()))% into \(span)") } ?? "")
    }
}

func planNote(_ limit: Limit, now: Date = .now) -> String? {
    let note = [limit.plan, readAge(limit, now: now)].compactMap { $0 }.joined(separator: " · ")
    return note.isEmpty ? nil : note
}

func readAge(_ limit: Limit, now: Date = .now) -> String? {
    parseTime(limit.checked_at).flatMap {
        guard now.timeIntervalSince($0) > 86400 else { return nil }
        return L("Read \(timeAgo($0, now: now))")
    }
}

enum AgentOrder {
    @MainActor @Observable final class Tracker {
        var revision = 0
    }

    @MainActor static let tracker = Tracker()

    static var names: [String] {
        get { UserDefaults.standard.stringArray(forKey: "agentOrder") ?? [] }
        set {
            UserDefaults.standard.set(newValue, forKey: "agentOrder")
            Task { @MainActor in tracker.revision &+= 1 }
        }
    }

    static func merged(_ movedNames: [String], into existing: [String]) -> [String] {
        let movedSet = Set(movedNames)
        var result: [String] = []
        var movedNamesInNewOrder = movedNames.makeIterator()
        for name in existing {
            if movedSet.contains(name) {
                if let next = movedNamesInNewOrder.next() { result.append(next) }
            } else {
                result.append(name)
            }
        }
        while let next = movedNamesInNewOrder.next() {
            result.append(next)
        }
        return result
    }

    @MainActor static func merge(_ movedNames: [String], defaults: UserDefaults = .standard) {
        let existing = defaults.stringArray(forKey: "agentOrder") ?? []
        defaults.set(merged(movedNames, into: existing), forKey: "agentOrder")
        if defaults === UserDefaults.standard {
            tracker.revision &+= 1
        }
    }

    @MainActor static func reset(defaults: UserDefaults = .standard) {
        defaults.removeObject(forKey: "agentOrder")
        if defaults === UserDefaults.standard {
            tracker.revision &+= 1
        }
    }
}
