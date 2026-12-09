import AppKit
import Observation
import SwiftUI

enum UsagePeriod: String, CaseIterable, Sendable {
    case today
    case week = "7d"
    case month = "30d"

    var next: UsagePeriod {
        switch self {
        case .today: .week
        case .week: .month
        case .month: .today
        }
    }

    var label: String {
        switch self {
        case .today: L("Today")
        case .week: L("7 days")
        case .month: L("30 days")
        }
    }
}

/// What the panel shows, and the menu bar icon with its light. The providers it reads are kept in Catalog, which the
/// main window shares.
@MainActor @Observable final class Store {
    static let shared = Store()

    var limits: [Limit] = []
    var balances: [Limit] = []
    var agentsShown: [AgentShown] = []
    var usagePeriod: UsagePeriod = .today
    var usage: UsageReport?
    @ObservationIgnored private var usageByPeriod: [UsagePeriod: LoadedUsage] = [:]
    @ObservationIgnored private var pendingUsagePeriod: UsagePeriod?
    @ObservationIgnored private var periodFetchTask: Task<Void, Never>?
    var error: String?
    /// Only a refresh the user asked for: that one turns the refresh icon.
    var refreshing = false
    var icon = Mark.image(points: NSStatusBar.system.thickness) {
        didSet { StatusItem.shared.show(icon) }
    }
    /// Mark.lit's arguments while the light runs along the mark, for the menu bar's icon and the sidebar's brand alike;
    /// nil while it is still.
    var glow: (seconds: Double, dim: Double)?
    /// Whether the gateway answers GET /activity, the long poll that runs all along; nil until it first does or fails.
    var answering: Bool?
    /// Whether the light runs on the mark while requests pass.
    var motion = UserDefaults.standard.object(forKey: "motion") as? Bool
        ?? !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
        didSet { UserDefaults.standard.set(motion, forKey: "motion") }
    }
    var inMenuBar = UserDefaults.standard.object(forKey: "inMenuBar") as? Bool ?? true {
        didSet {
            UserDefaults.standard.set(inMenuBar, forKey: "inMenuBar")
            StatusItem.shared.show(inMenuBar)
        }
    }

    private struct LoadedUsage {
        let report: UsageReport
        let requestedAt: Date
    }

    private static let cachedUsageShownAtOnceSeconds: TimeInterval = 120

    func setUsage(_ report: UsageReport?, for period: UsagePeriod) {
        if let report {
            usageByPeriod[period] = LoadedUsage(report: report, requestedAt: .now)
        } else {
            usageByPeriod.removeValue(forKey: period)
        }
        if let report, pendingUsagePeriod == period {
            pendingUsagePeriod = nil
            show(report, for: period)
        } else if usagePeriod == period && usage != report {
            usage = report
        }
    }

    func cycleUsagePeriod(fetch: Bool = true) {
        let next = (pendingUsagePeriod ?? usagePeriod).next
        if let cached = usageByPeriod[next], -cached.requestedAt.timeIntervalSinceNow < Self.cachedUsageShownAtOnceSeconds {
            pendingUsagePeriod = nil
            show(cached.report, for: next)
        } else {
            pendingUsagePeriod = next
        }
        guard fetch else { return }
        periodFetchTask?.cancel()
        periodFetchTask = Task { [weak self] in
            guard let self else { return }
            await self.loadUsage(for: next)
        }
    }

    func loadUsage(for period: UsagePeriod) async {
        let requestedAt = Date.now
        do {
            let loaded = try await API.get("/usage?period=\(period.rawValue)", as: UsageReport.self)
            guard !Task.isCancelled else { return }
            let isNewest = remember(loaded, for: period, requestedAt: requestedAt)
            if pendingUsagePeriod == period {
                pendingUsagePeriod = nil
                show(usageByPeriod[period]?.report ?? loaded, for: period)
            } else if isNewest && usagePeriod == period && usage != loaded {
                usage = loaded
                DesktopWidgetController.shared.updatedAt = .now
            }
        } catch {
            if !Task.isCancelled && pendingUsagePeriod == period { pendingUsagePeriod = nil }
        }
    }

    private func show(_ report: UsageReport, for period: UsagePeriod) {
        if usagePeriod != period { usagePeriod = period }
        if usage != report {
            usage = report
            DesktopWidgetController.shared.updatedAt = .now
        }
    }

    private func remember(_ report: UsageReport, for period: UsagePeriod, requestedAt: Date) -> Bool {
        if let cached = usageByPeriod[period], cached.requestedAt > requestedAt { return false }
        usageByPeriod[period] = LoadedUsage(report: report, requestedAt: requestedAt)
        return true
    }

    /// Opening the panel reads quietly, and Loom's re-read of limits five minutes old lands in place when it ends;
    /// fresh (the refresh button) has Loom read the limits now.
    func refresh(fresh: Bool = false) async {
        if fresh { refreshing = true }
        defer { if fresh { refreshing = false } }
        let requestedPeriod = usagePeriod
        let requestedAt = Date.now
        do {
            async let limitsRequest = API.get("/limits", as: LimitsReply.self)
            async let healthRequest = API.get("/healthz", as: Health.self)
            async let usageRequest = API.get("/usage?period=\(requestedPeriod.rawValue)", as: UsageReport.self)
            async let agentsRequest = try? API.get("/config/agents", as: AgentShown.List.self)
            let (limitsReply, health, usageReport) = try await (limitsRequest, healthRequest, usageRequest)
            var changed = false
            if let agentsList = await agentsRequest, agentsShown != agentsList.agents {
                agentsShown = agentsList.agents
                changed = true
            }
            if limits != limitsReply.limits {
                limits = limitsReply.limits
                changed = true
            }
            let nextBalances = limitsReply.balances ?? []
            if balances != nextBalances {
                balances = nextBalances
                changed = true
            }
            Catalog.shared.remember(health.providers)
            if fresh || Catalog.shared.info == nil {
                _ = try? await Catalog.shared.loadInfo()
            }
            let isNewest = remember(usageReport, for: requestedPeriod, requestedAt: requestedAt)
            if isNewest && usagePeriod == requestedPeriod && usage != usageReport {
                usage = usageReport
                changed = true
            }
            if error != nil {
                error = nil
                changed = true
            }
            let now = Date.now
            if changed || fresh || now.timeIntervalSince(DesktopWidgetController.shared.updatedAt) >= 30 {
                DesktopWidgetController.shared.updatedAt = now
            }
            if let again = try await limitsReply.again(fresh: fresh) {
                let againBalances = again.balances ?? []
                if limits != again.limits || balances != againBalances {
                    withAnimation(.smooth) {
                        if limits != again.limits { limits = again.limits }
                        if balances != againBalances { balances = againBalances }
                        DesktopWidgetController.shared.updatedAt = .now
                    }
                }
            }
        } catch {
            if Task.isCancelled { return } // the panel closed while it read: nothing is wrong
            let host = Gateway.shared.base.host() ?? "", port = Gateway.shared.base.port ?? 0
            self.error = Gateway.shared.stopReason ?? L("Loom isn't answering at \(host):\(port).")
        }
    }

    private enum Light {
        static let framesPerSecond = 15.0
        /// The light runs one way along the mark, at least, for each request.
        static let shortestRunSeconds = 1.0
        static let dimInSeconds = 0.35, dimOutSeconds = 0.5
        /// The more requests at once, the faster: a lap in 2 s for one, 1.4 s for two, 1 s for three or more.
        static let speedByInflight = [1.0, 1.0, 1.43, 2.0]
        static let speedEasing = 0.12
    }

    private static let widgetRefreshDelay = Duration.milliseconds(600)
    private static let retryDelay = Duration.seconds(3)

    @ObservationIgnored private var inflightCount = 0
    @ObservationIgnored private var lastBusyAt = Date.distantPast
    @ObservationIgnored private var isLightRunning = false

    func watchActivity() async {
        var lastSeq: Int?, lastStartedCount: Int?
        var widgetRefresh: Task<Void, Never>?
        while !Task.isCancelled {
            do {
                let activity = try await API.get(lastSeq.map { "/activity?seq=\($0)&wait=30" } ?? "/activity", as: Activity.self)
                if answering != true { answering = true }
                let wasBusy = inflightCount > 0
                inflightCount = activity.inflight
                let haveMoreStarted = lastStartedCount.map { activity.started > $0 } ?? false
                if motion && (activity.inflight > 0 || haveMoreStarted) { keepLightRunning() }
                if (DesktopWidgetConfig.shared.enabled || StatusItem.shared.isPanelVisible)
                    && activity.inflight == 0
                    && (wasBusy || haveMoreStarted) {
                    widgetRefresh?.cancel()
                    widgetRefresh = Task {
                        try? await Task.sleep(for: Self.widgetRefreshDelay)
                        if !Task.isCancelled {
                            await refresh()
                        }
                    }
                }
                lastSeq = activity.seq
                lastStartedCount = activity.started
            } catch {
                if Task.isCancelled { return }
                if answering != false { answering = false }
                try? await Task.sleep(for: Self.retryDelay)
            }
        }
    }

    private func keepLightRunning() {
        lastBusyAt = .now
        guard !isLightRunning else { return }
        isLightRunning = true
        Task {
            let markPoints = NSStatusBar.system.thickness
            let dimStepIn = 1.0 / Light.framesPerSecond / Light.dimInSeconds
            let dimStepOut = 1.0 / Light.framesPerSecond / Light.dimOutSeconds
            var dim = 0.0, lightTime = 0.0, speed = 1.0, lastFrameAt = Date.now
            while true {
                let isBusy = inflightCount > 0 || Date.now.timeIntervalSince(lastBusyAt) < Light.shortestRunSeconds
                dim = isBusy ? min(1.0, dim + dimStepIn) : max(0.0, dim - dimStepOut)
                if !isBusy && dim == 0 { break }
                // The light has its own clock, whose speed eases towards its target and never jumps.
                let targetSpeed = Light.speedByInflight[min(inflightCount, Light.speedByInflight.count - 1)]
                speed += (targetSpeed - speed) * Light.speedEasing
                lightTime += Date.now.timeIntervalSince(lastFrameAt) * speed
                lastFrameAt = .now
                glow = (lightTime, dim)
                if inMenuBar { icon = Mark.image(points: markPoints, glow: (lightTime, dim)) }
                try? await Task.sleep(for: .milliseconds(Int(1000 / Light.framesPerSecond)))
            }
            glow = nil
            icon = Mark.image(points: markPoints)
            isLightRunning = false
        }
    }
}
