import AppKit
import Observation
import SwiftUI

@MainActor @Observable final class DesktopWidgetController {
    static let shared = DesktopWidgetController()

    var limits: [Limit] { Store.shared.limits }
    var balances: [Limit] { Store.shared.balances }
    var usage: UsageReport? { Store.shared.usage }
    var info: Info? { Catalog.shared.info }
    var isCustomizationDialogPresented = false
    var isOffline: Bool {
        Store.shared.answering == false || (Store.shared.error != nil && Store.shared.limits.isEmpty && Store.shared.usage == nil)
    }
    var refreshing = false
    var isHovering = false
    var updatedAt = Date.now

    @ObservationIgnored var scrollViewport: CGRect = .null
    @ObservationIgnored private var cardFrames: [String: CGRect] = [:]
    @ObservationIgnored private var headerControlFrames: [String: CGRect] = [:]
    @ObservationIgnored private var window: DesktopWidgetWindow?
    @ObservationIgnored private weak var widgetCanvas: PanelCanvasView?
    @ObservationIgnored private weak var widgetShadow: PanelShadowView?
    @ObservationIgnored private weak var glassView: DraggableGlassView?
    @ObservationIgnored private weak var widgetContainer: TopPinnedHostContainer?
    @ObservationIgnored private var refreshLoop: Task<Void, Never>?
    @ObservationIgnored var refreshesWhileVisible = true
    @ObservationIgnored private var hoverExitTask: Task<Void, Never>?
    @ObservationIgnored private var moveObserver: NSObjectProtocol?
    @ObservationIgnored private var screenObserver: NSObjectProtocol?
    @ObservationIgnored private var isPlacingFrame = false
    @ObservationIgnored private var isResizingGlass = false
    @ObservationIgnored private var pendingGlassSize: CGSize?
    @ObservationIgnored private var lastFittedSize: CGSize = .zero

    private static let screenMargin: CGFloat = 8
    private static let defaultInsetFromScreenCorner: CGFloat = 20
    private static let screenWithoutDisplays = NSRect(x: 0, y: 0, width: 1440, height: 900)
    private static let widgetCornerRadius: CGFloat = 16
    private static let shadowHorizontalPad: CGFloat = 28
    private static let shadowTopPad: CGFloat = 20
    private static let shadowBottomPad: CGFloat = 36
    private static let maxGlassWidth: CGFloat = DesktopWidgetSize.detailed.width
    private static let maxGlassHeight: CGFloat = 960
    private static let canvasSize = CGSize(
        width: maxGlassWidth + shadowHorizontalPad * 2,
        height: shadowTopPad + maxGlassHeight + shadowBottomPad
    )

    var visibleGlassScreenFrame: NSRect {
        guard let window else { return .zero }
        let pillSize = lastFittedSize.width > 0
            ? lastFittedSize
            : CGSize(width: DesktopWidgetConfig.shared.size.width, height: 160)
        let pillMinX = window.frame.minX + Self.shadowHorizontalPad
        let pillMaxY = window.frame.maxY - Self.shadowTopPad
        return NSRect(x: pillMinX, y: pillMaxY - pillSize.height, width: pillSize.width, height: pillSize.height)
    }

    var currentGlassFrameInCanvas: NSRect {
        glassView?.frame ?? .zero
    }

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
        glassView?.layoutSubtreeIfNeeded()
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
                    if NSEvent.pressedMouseButtons != 0 || NSMouseInRect(NSEvent.mouseLocation, self.visibleGlassScreenFrame, false) {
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
            glass.style = .regular
            glass.tintColor = NSColor(name: nil) { a in
                a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
                    ? NSColor.black.withAlphaComponent(0.08)
                    : NSColor.white.withAlphaComponent(0.06)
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
        let pillWidth = lastFittedSize.width > 0 ? lastFittedSize.width : DesktopWidgetConfig.shared.size.width
        let topRight = defaultTopRight()
        DesktopWidgetConfig.shared.saveTopRight(topRight)
        let target = windowFrame(forPillLeft: round(topRight.x - pillWidth), pillTop: round(topRight.y))
        isPlacingFrame = true
        NSAnimationContext.runAnimationGroup { animation in
            animation.duration = 0.22
            window.animator().setFrame(target, display: true)
        } completionHandler: {
            MainActor.assumeIsolated { self.isPlacingFrame = false }
        }
        window.orderFrontRegardless()
    }

    func presentCustomizationDialog() {
        isCustomizationDialogPresented = true
    }

    func dismissCustomizationDialog() {
        isCustomizationDialogPresented = false
    }

    func requestCustomizationPopover() {
        presentCustomizationDialog()
    }

    func setCardFrame(_ frame: CGRect, for id: String) {
        if frame.width > 0 && frame.height > 0 {
            cardFrames[id] = frame
        } else {
            cardFrames.removeValue(forKey: id)
        }
    }

    func clearCardFrame(for id: String) {
        cardFrames.removeValue(forKey: id)
    }

    func clearAllCardFrames() {
        cardFrames.removeAll()
        scrollViewport = .null
    }

    func setHeaderControlFrame(_ frame: CGRect, for id: String) {
        if frame.width > 0 && frame.height > 0 {
            headerControlFrames[id] = frame
        } else {
            headerControlFrames.removeValue(forKey: id)
        }
    }

    func clearAllHeaderControlFrames() {
        headerControlFrames.removeAll()
    }

    func clearHeaderControlFrame(for id: String) {
        headerControlFrames.removeValue(forKey: id)
    }

    func isHeaderControlArea(at topLeftPoint: CGPoint) -> Bool {
        headerControlFrames.values.contains { $0.contains(topLeftPoint) }
    }

    func isCardArea(at topLeftPoint: CGPoint) -> Bool {
        if !scrollViewport.isNull && !scrollViewport.contains(topLeftPoint) {
            return false
        }
        return cardFrames.values.contains { $0.contains(topLeftPoint) }
    }

    func updateContentSize(_ size: CGSize, forceWindowPlacement: Bool = false) {
        guard let window, size.width > 0, size.height > 0 else { return }
        let scale = max(1, window.backingScaleFactor)
        let width = (size.width * scale).rounded() / scale
        let height = min((size.height * scale).rounded() / scale, Self.maxGlassHeight)
        let snappedSize = CGSize(width: width, height: height)
        let widthChanged = lastFittedSize.width <= 0 || abs(snappedSize.width - lastFittedSize.width) > 0.5
        let heightGrew = snappedSize.height > lastFittedSize.height
        let glassSizeDiffers = glassView.map { $0.frame.size != snappedSize } ?? false
        guard forceWindowPlacement || snappedSize != lastFittedSize || glassSizeDiffers else { return }
        lastFittedSize = snappedSize
        resizeGlass(snappedSize)

        if forceWindowPlacement || widthChanged {
            placeWindow(forPillSize: snappedSize, force: true)
        } else if heightGrew {
            let pillFrame = visibleGlassScreenFrame
            let screen = activeScreenVisibleFrame(for: pillFrame)
            if pillFrame.minY < screen.minY + Self.screenMargin {
                placeWindow(forPillSize: snappedSize, force: true)
            }
        }
    }

    private func resizeGlass(_ pillSize: CGSize) {
        guard let glassView, pillSize.width > 0, pillSize.height > 0 else { return }
        if isResizingGlass {
            pendingGlassSize = pillSize
            return
        }
        isResizingGlass = true
        defer { isResizingGlass = false }
        var nextSize: CGSize? = pillSize
        while let target = nextSize {
            pendingGlassSize = nil
            let pillRect = NSRect(
                x: Self.shadowHorizontalPad,
                y: Self.shadowTopPad,
                width: target.width,
                height: target.height
            )
            if glassView.frame != pillRect {
                NSAnimationContext.beginGrouping()
                NSAnimationContext.current.allowsImplicitAnimation = false
                CATransaction.begin()
                CATransaction.setDisableActions(true)
                glassView.frame = pillRect
                glassView.layoutSubtreeIfNeeded()
                let containerBounds = widgetContainer?.superview?.bounds ?? NSRect(origin: .zero, size: pillRect.size)
                if widgetContainer?.frame != containerBounds { widgetContainer?.frame = containerBounds }
                widgetShadow?.updatePill(rect: pillRect, cornerRadius: Self.widgetCornerRadius)
                CATransaction.commit()
                NSAnimationContext.endGrouping()
            }
            nextSize = pendingGlassSize
        }
    }

    private func windowFrame(forPillLeft pillLeft: CGFloat, pillTop: CGFloat) -> NSRect {
        NSRect(
            x: pillLeft - Self.shadowHorizontalPad,
            y: pillTop + Self.shadowTopPad - Self.canvasSize.height,
            width: Self.canvasSize.width,
            height: Self.canvasSize.height
        )
    }

    private func activeScreen(for pillRect: NSRect) -> NSScreen? {
        let center = NSPoint(x: pillRect.midX, y: pillRect.midY)
        return NSScreen.screens.first { $0.frame.insetBy(dx: -40, dy: -40).contains(center) }
            ?? NSScreen.main ?? NSScreen.screens.first
    }

    private func activeScreenVisibleFrame(for pillRect: NSRect) -> NSRect {
        activeScreen(for: pillRect)?.visibleFrame ?? Self.screenWithoutDisplays
    }

    private func placeWindow(forPillSize pillSize: CGSize, force: Bool = false) {
        guard let window, pillSize.width > 0, pillSize.height > 0 else { return }
        let width = ceil(pillSize.width)
        let height = ceil(pillSize.height)
        let anchor = resolvedTopRight(for: CGSize(width: width, height: height))
        let provisionalRect = NSRect(x: anchor.x - width, y: anchor.y - height, width: width, height: height)
        let screen = activeScreenVisibleFrame(for: provisionalRect)

        let margin = Self.screenMargin
        let pillLeft = round(min(max(anchor.x - width, screen.minX + margin), max(screen.minX + margin, screen.maxX - width - margin)))
        let pillBottom = round(min(max(round(anchor.y) - height, screen.minY + margin), max(screen.minY + margin, screen.maxY - height - margin)))
        let pillTop = pillBottom + height
        let target = windowFrame(forPillLeft: pillLeft, pillTop: pillTop)
        guard force || window.frame != target else { return }
        isPlacingFrame = true
        window.setFrame(target, display: true)
        isPlacingFrame = false
    }

    func refresh(fresh: Bool = false) async {
        if fresh { refreshing = true }
        defer { if fresh { refreshing = false } }

        await Store.shared.refresh(fresh: fresh)
    }

    private func showWindow() {
        let measureHost = NSHostingView(rootView: DesktopWidgetRootView().fixedSize())
        measureHost.safeAreaRegions = []
        let rawInitial = measureHost.fittingSize
        let initialPillSize = CGSize(
            width: max(DesktopWidgetConfig.shared.size.width, ceil(rawInitial.width)),
            height: max(72, ceil(rawInitial.height))
        )
        let anchor = resolvedTopRight(for: initialPillSize)
        let initialWindowRect = windowFrame(
            forPillLeft: round(anchor.x - initialPillSize.width),
            pillTop: round(anchor.y)
        )

        let widgetWindow = window ?? DesktopWidgetWindow(contentRect: initialWindowRect)
        if window == nil {
            let root = DesktopWidgetRootView()
                .fixedSize()
                .onGeometryChange(for: CGSize.self, of: \.size) { [weak self] contentSize in
                    self?.updateContentSize(contentSize)
                }
                .frame(width: Self.maxGlassWidth, height: Self.maxGlassHeight, alignment: .topLeading)
            let host = NSHostingView(rootView: root)
            host.safeAreaRegions = []
            host.sizingOptions = []
            host.autoresizingMask = []
            host.frame = NSRect(x: 0, y: 0, width: Self.maxGlassWidth, height: Self.maxGlassHeight)

            let canvas = PanelCanvasView(frame: NSRect(origin: .zero, size: Self.canvasSize))
            let shadow = PanelShadowView(frame: canvas.bounds)
            let initialPillRect = NSRect(
                x: Self.shadowHorizontalPad,
                y: Self.shadowTopPad,
                width: initialPillSize.width,
                height: initialPillSize.height
            )
            let container = TopPinnedHostContainer(frame: NSRect(origin: .zero, size: initialPillSize))
            container.autoresizingMask = []
            container.addSubview(host)

            let glass = DraggableGlassView(frame: initialPillRect)
            glass.autoresizingMask = []
            glass.cornerRadius = Self.widgetCornerRadius
            glass.style = .regular
            glass.contentView = container
            shadow.updatePill(rect: initialPillRect, cornerRadius: Self.widgetCornerRadius)

            canvas.addSubview(shadow)
            canvas.addSubview(glass)
            canvas.glassView = glass

            widgetWindow.contentView = canvas
            widgetWindow.glassView = glass
            widgetWindow.hostView = host
            widgetWindow.onWindowDragFinished = { [weak self, weak widgetWindow] in
                guard let self, let widgetWindow else { return }
                let pillFrame = self.visibleGlassScreenFrame
                let screen = self.activeScreen(for: pillFrame) ?? widgetWindow.screen
                DesktopWidgetConfig.shared.saveFrame(pillFrame, screen: screen)
            }

            self.widgetCanvas = canvas
            self.widgetShadow = shadow
            self.glassView = glass
            self.widgetContainer = container
            window = widgetWindow
            updateContentSize(initialPillSize, forceWindowPlacement: true)

            moveObserver = NotificationCenter.default.addObserver(
                forName: NSWindow.didMoveNotification,
                object: widgetWindow,
                queue: .main
            ) { [weak self, weak widgetWindow] _ in
                MainActor.assumeIsolated {
                    guard let self, !self.isPlacingFrame, let widgetWindow, !widgetWindow.isDraggingWindow else { return }
                    let pillFrame = self.visibleGlassScreenFrame
                    let screen = self.activeScreen(for: pillFrame) ?? widgetWindow.screen
                    DesktopWidgetConfig.shared.saveFrame(pillFrame, screen: screen)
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
                    let currentSize = self.lastFittedSize.width > 0
                        ? self.lastFittedSize
                        : CGSize(width: DesktopWidgetConfig.shared.size.width, height: 160)
                    self.placeWindow(forPillSize: currentSize, force: true)
                }
            }
        }

        widgetWindow.level = DesktopWidgetConfig.shared.placement.windowLevel
        applyOpacity()
        widgetWindow.orderFrontRegardless()

        refreshLoop?.cancel()
        guard refreshesWhileVisible else { return }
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

    func hideWindow() {
        refreshLoop?.cancel()
        refreshLoop = nil
        if let screenObserver {
            NotificationCenter.default.removeObserver(screenObserver)
            self.screenObserver = nil
        }
        window?.cancelWindowDrag()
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
    private static let dragThreshold: CGFloat = 3
    private static let minimumVisibleHeaderHeight: CGFloat = 44

    private var wasDragged = false
    private var isWindowDragCandidate = false
    private(set) var isDraggingWindow = false
    private var dragStartScreenPoint: NSPoint = .zero
    private var dragStartWindowOrigin: NSPoint = .zero

    weak var glassView: NSView?
    weak var hostView: NSView?
    var onWindowDragFinished: (() -> Void)?

    init(contentRect: NSRect) {
        super.init(
            contentRect: contentRect,
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        isFloatingPanel = false
        hidesOnDeactivate = false
        isMovable = true
        isMovableByWindowBackground = false
        isOpaque = false
        backgroundColor = .clear
        hasShadow = false
        level = DesktopWidgetConfig.shared.placement.windowLevel
        collectionBehavior = [.canJoinAllSpaces, .stationary, .ignoresCycle]
        isReleasedWhenClosed = false
    }

    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }

    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect {
        frameRect
    }

    func cancelWindowDrag() {
        isDraggingWindow = false
        isWindowDragCandidate = false
        wasDragged = false
    }

    private func isInsideGlass(_ windowPoint: NSPoint) -> Bool {
        guard let glass = glassView else { return true }
        return glass.bounds.contains(glass.convert(windowPoint, from: nil))
    }

    private func clampedDragOrigin(_ proposed: NSPoint, pointerScreenPoint: NSPoint) -> NSPoint {
        guard let glass = glassView,
              let screen = NSScreen.screens.first(where: { $0.frame.contains(pointerScreenPoint) }) else {
            return proposed
        }
        var origin = proposed
        let maxY = screen.visibleFrame.maxY + glass.frame.minY - frame.height
        let minY = screen.visibleFrame.minY + Self.minimumVisibleHeaderHeight + glass.frame.minY - frame.height
        if origin.y > maxY { origin.y = maxY }
        if origin.y < minY { origin.y = minY }
        return origin
    }

    private func topLeftHostPoint(for windowPoint: NSPoint) -> CGPoint? {
        guard let view = hostView ?? contentView else { return nil }
        let loc = view.convert(windowPoint, from: nil)
        let topLeftY = view.isFlipped ? loc.y : (view.bounds.height - loc.y)
        return CGPoint(x: loc.x, y: topLeftY)
    }

    override func sendEvent(_ event: NSEvent) {
        switch event.type {
        case .leftMouseDown:
            wasDragged = false
            isWindowDragCandidate = false
            isDraggingWindow = false
            guard isInsideGlass(event.locationInWindow) else {
                super.sendEvent(event)
                return
            }
            let hitsNonDragRegion: Bool
            if let point = topLeftHostPoint(for: event.locationInWindow) {
                hitsNonDragRegion = MainActor.assumeIsolated {
                    DesktopWidgetController.shared.isCardArea(at: point)
                        || DesktopWidgetController.shared.isHeaderControlArea(at: point)
                }
            } else {
                hitsNonDragRegion = false
            }
            let isOnControl = contentView?.hitTest(event.locationInWindow) is NSControl
            if !hitsNonDragRegion && !isOnControl {
                isWindowDragCandidate = true
                dragStartScreenPoint = convertPoint(toScreen: event.locationInWindow)
                dragStartWindowOrigin = frame.origin
            }
        case .leftMouseDragged:
            wasDragged = true
            if isWindowDragCandidate {
                let currentScreenPoint = convertPoint(toScreen: event.locationInWindow)
                let dx = currentScreenPoint.x - dragStartScreenPoint.x
                let dy = currentScreenPoint.y - dragStartScreenPoint.y
                if !isDraggingWindow && hypot(dx, dy) >= Self.dragThreshold {
                    isDraggingWindow = true
                }
                if isDraggingWindow {
                    let proposed = NSPoint(
                        x: round(dragStartWindowOrigin.x + dx),
                        y: round(dragStartWindowOrigin.y + dy)
                    )
                    let target = clampedDragOrigin(proposed, pointerScreenPoint: currentScreenPoint)
                    if frame.origin != target {
                        setFrameOrigin(target)
                    }
                    return
                }
            }
        case .leftMouseUp:
            if isDraggingWindow {
                isDraggingWindow = false
                isWindowDragCandidate = false
                if let cancelUp = NSEvent.mouseEvent(
                    with: .leftMouseUp,
                    location: NSPoint(x: -10_000, y: -10_000),
                    modifierFlags: event.modifierFlags,
                    timestamp: event.timestamp,
                    windowNumber: windowNumber,
                    context: nil,
                    eventNumber: event.eventNumber,
                    clickCount: 1,
                    pressure: 0
                ) {
                    super.sendEvent(cancelUp)
                }
                onWindowDragFinished?()
                return
            }
            isWindowDragCandidate = false
            if event.clickCount == 2 && !wasDragged {
                guard isInsideGlass(event.locationInWindow) else {
                    super.sendEvent(event)
                    return
                }
                let hitsHeaderControl: Bool
                if let point = topLeftHostPoint(for: event.locationInWindow) {
                    hitsHeaderControl = MainActor.assumeIsolated {
                        DesktopWidgetController.shared.isHeaderControlArea(at: point)
                    }
                } else {
                    hitsHeaderControl = false
                }
                let isOnControl = hitsHeaderControl || contentView?.hitTest(event.locationInWindow) is NSControl
                super.sendEvent(event)
                if !isOnControl {
                    MainActor.assumeIsolated { openMain() }
                }
                return
            }
        default:
            break
        }
        super.sendEvent(event)
    }
}

private final class DraggableGlassView: NSGlassEffectView {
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
