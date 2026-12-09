import AppKit
import QuartzCore
import SwiftUI

/// StatusItem is AppKit's NSStatusItem, not SwiftUI's MenuBarExtra, which has no right click. Its panel opens under
/// the mark that was clicked: each display has its menu bar, and its copy of the mark. Loom is not made the active
/// app for it: the system does not let a click in the menu bar do that.
@MainActor final class StatusItem: NSObject {
    static let shared = StatusItem()

    private static let panelMargin: CGFloat = 6
    private static let panelCornerRadius: CGFloat = 16
    private static let shadowHorizontalPad: CGFloat = 36
    private static let shadowTopPad: CGFloat = 20
    private static let shadowBottomPad: CGFloat = 48
    private static let panelChromeAllowance: CGFloat = 150
    private static let menuGap: CGFloat = 4
    private static let fallbackMarkWidth: CGFloat = 28
    private static let reopenGuardSeconds = 0.3
    private static let reassertDelay: Duration = .milliseconds(800)
    private static let visibilityToggleGap: Duration = .milliseconds(50)

    private var item: NSStatusItem?
    private var panel: PanelWindow?
    private weak var panelCanvas: PanelCanvasView?
    private weak var panelShadow: PanelShadowView?
    private weak var panelGlass: NSGlassEffectView?
    private weak var panelContainer: NSView?
    private weak var panelHost: NSView?
    private var isPlacingPanel = false
    private var pendingPanelSize: CGSize?
    private var clickedMarkFrame = NSRect.zero
    private var closedAt = Date.distantPast
    private var clickElsewhereMonitors: [Any] = []
    private var displayObservers: [NSObjectProtocol] = []
    private var reassertTask: Task<Void, Never>?

    var isPanelVisible: Bool { panel?.isVisible == true }

    func install() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        item.button?.image = Store.shared.icon
        item.button?.target = self
        item.button?.action = #selector(clicked)
        item.button?.sendAction(on: [.leftMouseUp, .rightMouseUp])
        item.isVisible = Store.shared.inMenuBar
        self.item = item
        observeDisplayAndWake()
    }

    func show(_ icon: NSImage) { item?.button?.image = icon }

    func show(_ isVisible: Bool) {
        reassertTask?.cancel()
        reassertTask = nil
        item?.isVisible = isVisible
    }

    private func observeDisplayAndWake() {
        guard displayObservers.isEmpty else { return }
        let schedule: @Sendable (Notification) -> Void = { _ in
            Task { @MainActor in StatusItem.shared.scheduleReassert() }
        }
        let defaultCenter = NotificationCenter.default
        let workspaceCenter = NSWorkspace.shared.notificationCenter
        displayObservers = [
            defaultCenter.addObserver(forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main, using: schedule),
            workspaceCenter.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main, using: schedule),
            workspaceCenter.addObserver(forName: NSWorkspace.screensDidWakeNotification, object: nil, queue: .main, using: schedule),
        ]
    }

    private func scheduleReassert() {
        if let panel, panel.isVisible, !NSScreen.screens.contains(where: { $0.frame.intersects(panel.frame) }) {
            close()
        }
        reassertTask?.cancel()
        reassertTask = Task {
            try? await Task.sleep(for: Self.reassertDelay)
            guard !Task.isCancelled else { return }
            await reassertIfVisible()
        }
    }

    private func reassertIfVisible() async {
        guard let item, Store.shared.inMenuBar, panel?.isVisible != true else { return }
        item.isVisible = false
        try? await Task.sleep(for: Self.visibilityToggleGap)
        guard !Task.isCancelled, Store.shared.inMenuBar, panel?.isVisible != true else { return }
        item.button?.image = Store.shared.icon
        item.isVisible = true
    }

    @objc private func clicked() {
        clickedMarkFrame = frameOfClickedMark()
        let event = NSApp.currentEvent
        if let event, event.type == .rightMouseUp || event.modifierFlags.contains(.control) {
            close()
            popUpMenu()
        } else if panel?.isVisible == true {
            close()
        } else if !wasJustClosed {
            open()
        }
    }

    /// The click on the mark that closes the panel is first seen as a click elsewhere, which closes it: without this
    /// the same click would open it again.
    private var wasJustClosed: Bool { Date.now.timeIntervalSince(closedAt) <= Self.reopenGuardSeconds }

    private func frameOfClickedMark() -> NSRect {
        let mouse = NSEvent.mouseLocation
        let screen = NSScreen.screens.first { NSMouseInRect(mouse, $0.frame, false) } ?? NSScreen.main
        for window in [NSApp.currentEvent?.window, item?.button?.window] {
            if let window, window.screen == screen { return window.frame }
        }
        let screenTop = screen?.frame.maxY ?? mouse.y
        let menuBarHeight = max(NSStatusBar.system.thickness, screenTop - (screen?.visibleFrame.maxY ?? screenTop))
        return NSRect(x: mouse.x - Self.fallbackMarkWidth / 2, y: screenTop - menuBarHeight, width: Self.fallbackMarkWidth, height: menuBarHeight)
    }

    private func popUpMenu() {
        let menu = NSMenu()
        let widgetItem = NSMenuItem(
            title: DesktopWidgetConfig.shared.enabled
                ? L("Hide Desktop Widget")
                : L("Show Desktop Widget"),
            action: #selector(toggleWidget),
            keyEquivalent: ""
        )
        widgetItem.target = self
        menu.addItem(widgetItem)
        menu.addItem(.separator())
        menu.addItem(withTitle: L("Quit Loom"), action: #selector(NSApplication.quit(_:)), keyEquivalent: "q")
        menu.popUp(positioning: nil, at: NSPoint(x: clickedMarkFrame.minX, y: clickedMarkFrame.minY - Self.menuGap), in: nil)
    }

    @objc private func toggleWidget() { DesktopWidgetConfig.shared.enabled.toggle() }

    private func open() {
        reassertTask?.cancel()
        reassertTask = nil
        let panel = self.panel ?? PanelWindow()
        self.panel = panel
        let targetScreen = NSScreen.screens.first { $0.frame.intersects(clickedMarkFrame) } ?? NSScreen.main ?? NSScreen.screens.first
        let screenFrame = targetScreen?.frame ?? clickedMarkFrame
        let visibleFrame = targetScreen?.visibleFrame ?? screenFrame
        let topY = round(clickedMarkFrame.minY - Self.panelMargin)
        let availableBelowMark = max(420, topY - visibleFrame.minY - 12)
        let maxCardsHeight = min(max(360, availableBelowMark - Self.panelChromeAllowance), 680)

        let measureHost = NSHostingView(
            rootView: Panel(maxCardsHeight: maxCardsHeight, refreshOnOpen: false)
                .environment(Store.shared)
                .fixedSize()
        )
        measureHost.safeAreaRegions = []
        let rawInitial = measureHost.fittingSize
        let initialSize = CGSize(width: ceil(rawInitial.width), height: ceil(rawInitial.height))
        let maxGlassHeight = max(initialSize.height, maxCardsHeight + Self.panelChromeAllowance + 80)

        let host = NSHostingView(
            rootView: Panel(maxCardsHeight: maxCardsHeight)
                .environment(Store.shared)
                .fixedSize()
                .onGeometryChange(for: CGSize.self, of: \.size) { [weak self] size in
                    self?.resizeGlass(size)
                }
                .frame(width: initialSize.width, height: maxGlassHeight, alignment: .topLeading)
        )
        host.safeAreaRegions = []
        host.sizingOptions = []
        host.autoresizingMask = []
        host.frame = NSRect(x: 0, y: 0, width: initialSize.width, height: maxGlassHeight)

        let canvasSize = CGSize(
            width: initialSize.width + Self.shadowHorizontalPad * 2,
            height: Self.shadowTopPad + maxGlassHeight + Self.shadowBottomPad
        )
        let canvas = PanelCanvasView(frame: NSRect(origin: .zero, size: canvasSize))
        let shadow = PanelShadowView(frame: canvas.bounds)
        let initialPillRect = NSRect(
            x: Self.shadowHorizontalPad,
            y: Self.shadowTopPad,
            width: initialSize.width,
            height: initialSize.height
        )
        let container = TopPinnedHostContainer(frame: NSRect(origin: .zero, size: initialSize))
        container.autoresizingMask = []
        container.addSubview(host)

        let glass = NSGlassEffectView(frame: initialPillRect)
        glass.autoresizingMask = []
        glass.cornerRadius = Self.panelCornerRadius
        glass.style = .regular
        glass.tintColor = NSColor(name: nil) { a in
            a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
                ? NSColor.black.withAlphaComponent(0.08)
                : NSColor.white.withAlphaComponent(0.06)
        }
        glass.contentView = container
        shadow.updatePill(rect: initialPillRect, cornerRadius: Self.panelCornerRadius)

        canvas.addSubview(shadow)
        canvas.addSubview(glass)
        canvas.glassView = glass

        self.panelCanvas = canvas
        self.panelShadow = shadow
        self.panelGlass = glass
        self.panelContainer = container
        self.panelHost = host

        let glassX = round(min(max(clickedMarkFrame.minX, screenFrame.minX + Self.panelMargin), screenFrame.maxX - initialSize.width - Self.panelMargin))
        let windowFrame = NSRect(
            x: glassX - Self.shadowHorizontalPad,
            y: topY + Self.shadowTopPad - canvasSize.height,
            width: canvasSize.width,
            height: canvasSize.height
        )
        panel.contentView = canvas
        panel.setFrame(windowFrame, display: false)
        resizeGlass(initialSize)
        panel.displayIfNeeded()
        panel.makeKeyAndOrderFront(nil) // the keyboard (Escape) without making Loom active: it is a non-activating panel
        item?.button?.highlight(true)
        let mouseDown: NSEvent.EventTypeMask = [.leftMouseDown, .rightMouseDown]
        clickElsewhereMonitors = [
            NSEvent.addGlobalMonitorForEvents(matching: mouseDown) { _ in MainActor.assumeIsolated { StatusItem.shared.close() } } as Any,
            NSEvent.addLocalMonitorForEvents(matching: mouseDown) { event in
                if event.window !== StatusItem.shared.panel {
                    StatusItem.shared.close()
                } else if !StatusItem.shared.isPointInsideGlass(windowPoint: event.locationInWindow) {
                    StatusItem.shared.close()
                    return nil
                }
                return event
            } as Any,
        ]
    }

    private func isPointInsideGlass(windowPoint: NSPoint) -> Bool {
        guard let panelCanvas, let panelGlass else { return false }
        let local = panelCanvas.convert(windowPoint, from: nil)
        return panelGlass.frame.contains(local)
    }

    func close() {
        guard let panel, panel.isVisible else { return }
        panel.orderOut(nil)
        panel.contentView = nil
        panelCanvas = nil
        panelShadow = nil
        panelGlass = nil
        panelContainer = nil
        panelHost = nil
        clickElsewhereMonitors.forEach(NSEvent.removeMonitor)
        clickElsewhereMonitors = []
        item?.button?.highlight(false)
        closedAt = .now
    }

    private func resizeGlass(_ panelSize: CGSize) {
        guard let panelGlass, panelSize.width > 0, panelSize.height > 0 else { return }
        if isPlacingPanel {
            pendingPanelSize = panelSize
            return
        }
        isPlacingPanel = true
        defer { isPlacingPanel = false }
        var nextSize: CGSize? = panelSize
        while let target = nextSize {
            pendingPanelSize = nil
            let width = ceil(target.width)
            let height = ceil(target.height)
            let pillRect = NSRect(
                x: Self.shadowHorizontalPad,
                y: Self.shadowTopPad,
                width: width,
                height: height
            )
            if panelGlass.frame != pillRect {
                NSAnimationContext.beginGrouping()
                NSAnimationContext.current.allowsImplicitAnimation = false
                CATransaction.begin()
                CATransaction.setDisableActions(true)
                panelGlass.frame = pillRect
                panelGlass.layoutSubtreeIfNeeded()
                let containerBounds = panelContainer?.superview?.bounds ?? NSRect(origin: .zero, size: pillRect.size)
                if panelContainer?.frame != containerBounds { panelContainer?.frame = containerBounds }
                panelShadow?.updatePill(rect: pillRect, cornerRadius: Self.panelCornerRadius)
                CATransaction.commit()
                NSAnimationContext.endGrouping()
            }
            nextSize = pendingPanelSize
        }
    }
}

final class PanelWindow: NSPanel {
    init() {
        super.init(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        isMovable = false
        isOpaque = false
        backgroundColor = .clear
        hasShadow = false
        level = .popUpMenu
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient, .ignoresCycle]
        isReleasedWhenClosed = false
    }

    override var canBecomeKey: Bool { true }
    override func cancelOperation(_ sender: Any?) { StatusItem.shared.close() }
    override func keyDown(with event: NSEvent) {
        if event.keyCode == 53 {
            StatusItem.shared.close()
            return
        }
        super.keyDown(with: event)
    }
}

final class PanelCanvasView: NSView {
    override var isFlipped: Bool { true }
    weak var glassView: NSView?

    override func hitTest(_ point: NSPoint) -> NSView? {
        let local = convert(point, from: superview)
        guard let glassView, glassView.frame.contains(local) else { return nil }
        return super.hitTest(point)
    }
}

final class PanelShadowView: NSView {
    override var isFlipped: Bool { true }
    private let shadowCaster = CALayer()
    private let cutoutMask = CAShapeLayer()

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
        guard let root = layer else { return }
        shadowCaster.shadowColor = NSColor.black.cgColor
        shadowCaster.shadowOpacity = 0.24
        shadowCaster.shadowRadius = 20
        cutoutMask.fillRule = .evenOdd
        root.addSublayer(shadowCaster)
        root.mask = cutoutMask
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    func updatePill(rect: NSRect, cornerRadius: CGFloat) {
        guard let root = layer else { return }
        let dy: CGFloat = root.isGeometryFlipped ? 8 : -8
        shadowCaster.frame = bounds
        shadowCaster.shadowOffset = CGSize(width: 0, height: dy)
        let pillPath = CGPath(roundedRect: rect, cornerWidth: cornerRadius, cornerHeight: cornerRadius, transform: nil)
        shadowCaster.shadowPath = pillPath
        let maskPath = CGMutablePath()
        maskPath.addRect(bounds)
        maskPath.addPath(pillPath)
        cutoutMask.frame = bounds
        cutoutMask.path = maskPath
    }
}

final class TopPinnedHostContainer: NSView {
    override var isFlipped: Bool { true }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        clipsToBounds = true
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }
}

final class MeasuredSizeBox: @unchecked Sendable {
    var latest: CGSize = .zero
}

struct RootSizeReporterLayout: Layout {
    let box: MeasuredSizeBox

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let subview = subviews.first else { return .zero }
        let size = subview.sizeThatFits(ProposedViewSize(width: nil, height: nil))
        box.latest = size
        return size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let subview = subviews.first else { return }
        subview.place(
            at: bounds.origin,
            anchor: .topLeading,
            proposal: ProposedViewSize(width: bounds.width, height: bounds.height)
        )
    }
}

final class TopAnchoredHostingView<Inner: View>: NSHostingView< AnyView > {
    var onLayoutSizeChange: ((CGSize) -> Void)?
    private let sizeBox = MeasuredSizeBox()
    private var isReportingSize = false

    init(content: Inner) {
        let box = sizeBox
        super.init(rootView: AnyView(RootSizeReporterLayout(box: box) { content }))
    }

    @MainActor @preconcurrency required dynamic init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    @MainActor @preconcurrency required init(rootView: AnyView) {
        super.init(rootView: rootView)
    }

    func measureInitialSize() -> CGSize {
        frame = NSRect(x: 0, y: 0, width: 400, height: 800)
        layoutSubtreeIfNeeded()
        return measuredSwiftUISize()
    }

    func measuredSwiftUISize() -> CGSize {
        CGSize(width: ceil(sizeBox.latest.width), height: ceil(sizeBox.latest.height))
    }

    override func layout() {
        super.layout()
        guard !isReportingSize, let onLayoutSizeChange else { return }
        let target = measuredSwiftUISize()
        guard target.width > 0, target.height > 0, frame.size != target else { return }
        isReportingSize = true
        onLayoutSizeChange(target)
        isReportingSize = false
    }
}
