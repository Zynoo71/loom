import AppKit
import SwiftUI

/// StatusItem is AppKit's NSStatusItem, not SwiftUI's MenuBarExtra, which has no right click. Its panel opens under
/// the mark that was clicked: each display has its menu bar, and its copy of the mark. Loom is not made the active
/// app for it: the system does not let a click in the menu bar do that.
@MainActor final class StatusItem: NSObject {
    static let shared = StatusItem()

    private static let panelMargin: CGFloat = 6
    private static let menuGap: CGFloat = 4
    private static let fallbackMarkWidth: CGFloat = 28
    private static let reopenGuardSeconds = 0.3
    private static let reassertDelay: Duration = .milliseconds(800)
    private static let visibilityToggleGap: Duration = .milliseconds(50)

    private var item: NSStatusItem?
    private var panel: PanelWindow?
    private var clickedMarkFrame = NSRect.zero
    private var closedAt = Date.distantPast
    private var clickElsewhereMonitors: [Any] = []
    private var displayObservers: [NSObjectProtocol] = []
    private var reassertTask: Task<Void, Never>?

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
        let host = NSHostingView(
            rootView: Panel()
                .environment(Store.shared)
                .fixedSize()
                .onGeometryChange(for: CGSize.self, of: \.size) { [weak self] size in self?.placeUnderMark(size) }
                .frame(maxHeight: .infinity, alignment: .top)
        )
        host.safeAreaRegions = []
        let glass = NSGlassEffectView()
        glass.tintColor = NSColor(name: nil) { a in
            a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
                ? NSColor.black.withAlphaComponent(0.08)
                : NSColor.white.withAlphaComponent(0.16)
        }
        glass.contentView = host
        panel.contentView = glass
        placeUnderMark(host.fittingSize, animated: false)
        panel.makeKeyAndOrderFront(nil) // the keyboard (Escape) without making Loom active: it is a non-activating panel
        item?.button?.highlight(true)
        let mouseDown: NSEvent.EventTypeMask = [.leftMouseDown, .rightMouseDown]
        clickElsewhereMonitors = [
            NSEvent.addGlobalMonitorForEvents(matching: mouseDown) { _ in MainActor.assumeIsolated { StatusItem.shared.close() } } as Any,
            NSEvent.addLocalMonitorForEvents(matching: mouseDown) { event in
                if event.window !== StatusItem.shared.panel { StatusItem.shared.close() }
                return event
            } as Any,
        ]
    }

    func close() {
        guard let panel, panel.isVisible else { return }
        panel.orderOut(nil)
        panel.contentView = nil
        clickElsewhereMonitors.forEach(NSEvent.removeMonitor)
        clickElsewhereMonitors = []
        item?.button?.highlight(false)
        closedAt = .now
    }

    private func placeUnderMark(_ panelSize: CGSize, animated: Bool = true) {
        guard let panel, panelSize.width > 0 else { return }
        let mark = clickedMarkFrame, margin = Self.panelMargin
        let screen = (NSScreen.screens.first { $0.frame.intersects(mark) } ?? NSScreen.main)?.frame ?? mark
        let x = min(max(mark.minX, screen.minX + margin), screen.maxX - panelSize.width - margin)
        let target = NSRect(x: x, y: mark.minY - margin - panelSize.height, width: panelSize.width, height: panelSize.height)
        if animated && panel.isVisible && abs(panel.frame.height - target.height) > 0.5 {
            NSAnimationContext.runAnimationGroup { ctx in
                ctx.duration = 0.22
                ctx.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
                panel.animator().setFrame(target, display: true)
            }
        } else {
            panel.setFrame(target, display: true)
        }
    }
}

/// PanelWindow is a titled window with its title bar hidden, so the system rounds its corners and shapes its shadow
/// by them, as it does a menu's: borderless, the window server took the glass's rectangle for the window's shape, a
/// square shadow and edge around the rounded glass.
final class PanelWindow: NSPanel {
    init() {
        super.init(contentRect: .zero, styleMask: [.titled, .fullSizeContentView, .nonactivatingPanel], backing: .buffered, defer: true)
        titleVisibility = .hidden
        titlebarAppearsTransparent = true
        for button in [NSWindow.ButtonType.closeButton, .miniaturizeButton, .zoomButton] { standardWindowButton(button)?.isHidden = true }
        isMovable = false
        isOpaque = false
        backgroundColor = .clear
        hasShadow = true
        level = .popUpMenu
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient, .ignoresCycle]
        isReleasedWhenClosed = false
    }

    override var canBecomeKey: Bool { true }
    override func cancelOperation(_ sender: Any?) { StatusItem.shared.close() }
}
