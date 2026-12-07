import AppKit
import Observation
import SwiftUI

@MainActor @Observable final class DesktopWidgetController {
    static let shared = DesktopWidgetController()

    var limits: [Limit] { Store.shared.limits }
    var balances: [Limit] { Store.shared.balances }
    var usage: UsageReport? {
        DesktopWidgetConfig.shared.period == .today ? Store.shared.usage : customPeriodUsage
    }
    var info: Info? { Catalog.shared.info }
    var agentsShown: [AgentShown] = []
    var isOffline: Bool {
        Store.shared.answering == false || (Store.shared.error != nil && Store.shared.limits.isEmpty && Store.shared.usage == nil)
    }
    var refreshing = false
    var isHovering = false
    var updatedAt = Date.now

    private var customPeriodUsage: UsageReport?

    @ObservationIgnored private var window: DesktopWidgetWindow?
    @ObservationIgnored private weak var glassView: DraggableGlassView?
    @ObservationIgnored private var refreshLoop: Task<Void, Never>?
    @ObservationIgnored private var hoverExitTask: Task<Void, Never>?
    @ObservationIgnored private var moveObserver: NSObjectProtocol?
    @ObservationIgnored private var screenObserver: NSObjectProtocol?
    @ObservationIgnored private var isPlacingFrame = false
    @ObservationIgnored private var lastFittedSize: CGSize = .zero

    private static let screenMargin: CGFloat = 8
    private static let defaultInsetFromScreenCorner: CGFloat = 20
    private static let screenWithoutDisplays = NSRect(x: 0, y: 0, width: 1440, height: 900)

    func startIfEnabled() {
        syncVisibility()
    }

    func syncVisibility() {
        if DesktopWidgetConfig.shared.enabled {
            showWindow()
        } else {
            hideWindow()
        }
    }

    func applyWindowLevel() {
        guard let window else { return }
        window.level = DesktopWidgetConfig.shared.placement.windowLevel
        if window.isVisible {
            window.orderFrontRegardless()
        }
    }

    func repositionForSizeChange() {
        guard let window, window.isVisible else { return }
        let targetWidth = DesktopWidgetConfig.shared.size.width
        let height = lastFittedSize.height > 0 ? lastFittedSize.height : window.frame.height
        place(CGSize(width: targetWidth, height: height), force: true)
    }

    func setHovering(_ hovering: Bool) {
        hoverExitTask?.cancel()
        hoverExitTask = nil
        if hovering {
            guard !isHovering else { return }
            isHovering = true
            applyOpacity(animated: true)
        } else {
            guard isHovering else { return }
            hoverExitTask = Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(90))
                guard !Task.isCancelled, let self else { return }
                if let window = self.window, window.isVisible {
                    if NSEvent.pressedMouseButtons != 0 || NSMouseInRect(NSEvent.mouseLocation, window.frame, false) {
                        return
                    }
                }
                self.isHovering = false
                self.applyOpacity(animated: true)
            }
        }
    }

    func applyOpacity(animated: Bool = false) {
        guard let window else { return }
        let opacity = DesktopWidgetConfig.clampedOpacity(DesktopWidgetConfig.shared.opacity)
        if let glass = glassView {
            if opacity >= 0.85 {
                glass.style = .regular
                let lightAlpha = 0.16 + ((opacity - 0.85) / 0.15) * 0.28
                glass.tintColor = NSColor(name: nil) { a in
                    a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
                        ? NSColor.black.withAlphaComponent(0.08)
                        : NSColor.windowBackgroundColor.withAlphaComponent(lightAlpha)
                }
            } else {
                glass.style = .clear
                let lightAlpha = max(0, (opacity - 0.30) * 0.26)
                glass.tintColor = NSColor(name: nil) { a in
                    if a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua {
                        return .clear
                    }
                    return lightAlpha > 0.005 ? NSColor.windowBackgroundColor.withAlphaComponent(lightAlpha) : .clear
                }
            }
        }
        let targetAlpha = isHovering ? max(opacity, 0.94) : opacity
        if animated {
            NSAnimationContext.runAnimationGroup { animation in
                animation.duration = 0.16
                window.animator().alphaValue = targetAlpha
            }
        } else {
            window.alphaValue = targetAlpha
        }
    }

    func resetPosition() {
        DesktopWidgetConfig.shared.clearSavedPosition()
        guard let window else { return }
        let size = window.frame.size
        let topRight = defaultTopRight()
        DesktopWidgetConfig.shared.saveTopRight(topRight)
        let origin = CGPoint(x: topRight.x - size.width, y: topRight.y - size.height)
        isPlacingFrame = true
        NSAnimationContext.runAnimationGroup { animation in
            animation.duration = 0.22
            window.animator().setFrame(NSRect(origin: origin, size: size), display: true)
        } completionHandler: {
            MainActor.assumeIsolated { self.isPlacingFrame = false }
        }
        window.orderFrontRegardless()
    }

    func place(_ size: CGSize, force: Bool = false) {
        guard let window, size.width > 0, size.height > 0 else { return }
        guard force || abs(size.width - lastFittedSize.width) > 0.5 || abs(size.height - lastFittedSize.height) > 0.5 else {
            return
        }
        lastFittedSize = size

        let anchor = resolvedTopRight(for: size)
        let center = NSPoint(x: anchor.x - size.width / 2, y: anchor.y - size.height / 2)
        let screen = (NSScreen.screens.first { $0.frame.insetBy(dx: -40, dy: -40).contains(center) }
            ?? NSScreen.main)?.visibleFrame
            ?? Self.screenWithoutDisplays

        let margin = Self.screenMargin
        let x = min(max(anchor.x - size.width, screen.minX + margin), max(screen.minX + margin, screen.maxX - size.width - margin))
        let y = min(max(anchor.y - size.height, screen.minY + margin), max(screen.minY + margin, screen.maxY - size.height - margin))
        let target = NSRect(x: x, y: y, width: size.width, height: size.height)
        isPlacingFrame = true
        if !force && window.isVisible && abs(window.frame.height - size.height) > 0.5 && abs(window.frame.width - size.width) < 1.0 {
            NSAnimationContext.runAnimationGroup { ctx in
                ctx.duration = 0.34
                ctx.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
                window.animator().setFrame(target, display: true)
            } completionHandler: {
                MainActor.assumeIsolated { self.isPlacingFrame = false }
            }
        } else {
            window.setFrame(target, display: true)
            isPlacingFrame = false
        }
    }

    func refreshPeriodUsageIfNeeded() async {
        let period = DesktopWidgetConfig.shared.period
        guard period != .today else { return }
        if let report = try? await API.get("/usage?period=\(period.rawValue)", as: UsageReport.self), !Task.isCancelled {
            customPeriodUsage = report
            updatedAt = .now
        }
    }

    func refresh(fresh: Bool = false) async {
        if fresh { refreshing = true }
        defer { if fresh { refreshing = false } }

        await Store.shared.refresh(fresh: fresh)
        if Task.isCancelled { return }

        if fresh || Catalog.shared.info == nil {
            _ = try? await Catalog.shared.loadInfo()
        }
        if fresh || agentsShown.isEmpty { await reloadAgentsShown() }
        await refreshPeriodUsageIfNeeded()
        updatedAt = .now
    }

    func reloadAgentsShown() async {
        if let shownAgents = try? await API.get("/config/agents", as: AgentShown.List.self), !Task.isCancelled {
            agentsShown = shownAgents.agents
            updatedAt = .now
        }
    }

    private func showWindow() {
        let initialWidth = DesktopWidgetConfig.shared.size.width
        let initialSize = CGSize(width: initialWidth, height: 160)
        let anchor = resolvedTopRight(for: initialSize)
        let initialRect = NSRect(x: anchor.x - initialSize.width, y: anchor.y - initialSize.height, width: initialSize.width, height: initialSize.height)

        let widgetWindow = window ?? DesktopWidgetWindow(contentRect: initialRect)
        if window == nil {
            let root = DesktopWidgetRootView()
                .fixedSize()
                .onGeometryChange(for: CGSize.self, of: \.size) { [weak self] contentSize in
                    self?.place(contentSize)
                }
            let host = DraggableHostingView(rootView: root)
            host.safeAreaRegions = []
            let glass = DraggableGlassView()
            glass.contentView = host
            widgetWindow.contentView = glass
            self.glassView = glass
            window = widgetWindow
            place(host.fittingSize, force: true)

            moveObserver = NotificationCenter.default.addObserver(
                forName: NSWindow.didMoveNotification,
                object: widgetWindow,
                queue: .main
            ) { [weak self, weak widgetWindow] _ in
                MainActor.assumeIsolated {
                    guard let self, !self.isPlacingFrame, let widgetWindow else { return }
                    DesktopWidgetConfig.shared.saveFrame(widgetWindow.frame, screen: widgetWindow.screen)
                }
            }
        }

        if screenObserver == nil {
            screenObserver = NotificationCenter.default.addObserver(
                forName: NSApplication.didChangeScreenParametersNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self, let window = self.window, window.isVisible else { return }
                    let currentSize = self.lastFittedSize.width > 0 ? self.lastFittedSize : window.frame.size
                    self.place(currentSize, force: true)
                }
            }
        }

        widgetWindow.level = DesktopWidgetConfig.shared.placement.windowLevel
        applyOpacity()
        widgetWindow.orderFrontRegardless()

        refreshLoop?.cancel()
        refreshLoop = Task { [weak self] in
            guard let self else { return }
            await self.refresh()
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                if Task.isCancelled { break }
                await self.refresh()
            }
        }
    }

    private func hideWindow() {
        refreshLoop?.cancel()
        refreshLoop = nil
        if let screenObserver {
            NotificationCenter.default.removeObserver(screenObserver)
            self.screenObserver = nil
        }
        window?.orderOut(nil)
    }

    private func defaultTopRight() -> CGPoint {
        let screen = NSScreen.main?.visibleFrame ?? Self.screenWithoutDisplays
        return CGPoint(x: screen.maxX - Self.defaultInsetFromScreenCorner, y: screen.maxY - Self.defaultInsetFromScreenCorner)
    }

    private func resolvedTopRight(for size: CGSize) -> CGPoint {
        if let saved = DesktopWidgetConfig.shared.savedTopRight(forWidth: size.width) {
            return saved
        }
        let topRight = defaultTopRight()
        DesktopWidgetConfig.shared.saveTopRight(topRight)
        return topRight
    }
}

final class DesktopWidgetWindow: NSPanel {
    private var wasDragged = false

    init(contentRect: NSRect) {
        super.init(
            contentRect: contentRect,
            styleMask: [.titled, .fullSizeContentView, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        isFloatingPanel = false
        hidesOnDeactivate = false
        titleVisibility = .hidden
        titlebarAppearsTransparent = true
        for button in [NSWindow.ButtonType.closeButton, .miniaturizeButton, .zoomButton] {
            standardWindowButton(button)?.isHidden = true
        }
        isMovable = true
        isMovableByWindowBackground = true
        isOpaque = false
        backgroundColor = .clear
        hasShadow = true
        level = DesktopWidgetConfig.shared.placement.windowLevel
        collectionBehavior = [.canJoinAllSpaces, .stationary, .ignoresCycle]
        isReleasedWhenClosed = false
    }

    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }

    override func sendEvent(_ event: NSEvent) {
        switch event.type {
        case .leftMouseDown:
            wasDragged = false
        case .leftMouseDragged:
            wasDragged = true
        case .leftMouseUp where event.clickCount == 2 && !wasDragged:
            let isOnControl = contentView?.hitTest(event.locationInWindow) is NSControl
            super.sendEvent(event)
            if !isOnControl {
                MainActor.assumeIsolated { openMain() }
            }
            return
        default:
            break
        }
        super.sendEvent(event)
    }
}

private final class DraggableHostingView<Content: View>: NSHostingView<Content> {
    override var mouseDownCanMoveWindow: Bool { true }
}

private final class DraggableGlassView: NSGlassEffectView {
    override var mouseDownCanMoveWindow: Bool { true }
    private var hoverTrackingArea: NSTrackingArea?

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let hoverTrackingArea {
            removeTrackingArea(hoverTrackingArea)
        }
        let area = NSTrackingArea(
            rect: .zero,
            options: [.mouseEnteredAndExited, .activeAlways, .inVisibleRect],
            owner: self,
            userInfo: nil
        )
        addTrackingArea(area)
        hoverTrackingArea = area
    }

    override func mouseEntered(with event: NSEvent) {
        super.mouseEntered(with: event)
        MainActor.assumeIsolated {
            DesktopWidgetController.shared.setHovering(true)
        }
    }

    override func mouseExited(with event: NSEvent) {
        super.mouseExited(with: event)
        MainActor.assumeIsolated {
            DesktopWidgetController.shared.setHovering(false)
        }
    }
}
