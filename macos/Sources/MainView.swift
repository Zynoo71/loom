import SwiftUI

enum Tab: String, CaseIterable, Identifiable {
    case usage, calls, health, providers, aliases, agents, connect, settings
    var id: String { rawValue }

    var title: String {
        switch self {
        case .usage: L("Usage")
        case .calls: L("Calls")
        case .health: L("Health")
        case .providers: L("Providers")
        case .aliases: L("Aliases")
        case .agents: L("Agents")
        case .connect: L("Connect")
        case .settings: L("Settings")
        }
    }

    var symbol: String {
        switch self {
        case .usage: "chart.xyaxis.line"
        case .calls: "list.bullet.rectangle"
        case .health: "waveform.path.ecg"
        case .providers: "square.stack.3d.up"
        case .aliases: "arrow.triangle.branch"
        case .agents: "apple.terminal"
        case .connect: "link"
        case .settings: "gearshape"
        }
    }
}

struct MainView: View {
    @AppStorage("tab") private var tab: Tab = .usage
    @State private var visitedTabs: [Tab] = []
    @State private var pageSize = Size()
    @State private var sizeWhenHidden: [Tab: CGSize] = [:]

    var body: some View {
        let builtTabs = visitedTabs.contains(tab) ? visitedTabs : visitedTabs + [tab]
        WorkspaceShell(tab: $tab, pages: builtTabs, size: pageSize, frozen: $sizeWhenHidden)
            .tint(Ink.tint)
            .containerBackground(AnyShapeStyle(Color.clear), for: .window)
        .onChange(of: tab, initial: true) { hiddenTab, shownTab in
            if hiddenTab != shownTab {
                sizeWhenHidden[hiddenTab] = pageSize.value
                if shownTab != .settings && DesktopWidgetController.shared.isCustomizationDialogPresented {
                    DesktopWidgetController.shared.dismissCustomizationDialog()
                }
            }
            Shown.shared.page = shownTab
            if !visitedTabs.contains(shownTab) { visitedTabs.append(shownTab) }
        }
        .task { await Catalog.shared.pollCalls() }
        .task {
            _ = try? await Catalog.shared.loadInfo()
            _ = try? await Catalog.shared.loadHealth()
        }
    }
}

/// Only the WhenShown modifiers watch it: a switch redraws none of the pages' bodies.
@MainActor @Observable final class Shown {
    static let shared = Shown()
    var page: Tab?
}

/// A hidden page stays built (MainView), so its loading runs each time it is shown, and again when id changes while
/// it is; what it repeats stops while it is hidden.
struct WhenShown: ViewModifier {
    let tab: Tab
    let id: String
    let action: @MainActor () async -> Void

    func body(content: Content) -> some View {
        let shown = Shown.shared.page == tab
        content.task(id: "\(shown) \(id)") { if shown { await action() } }
    }
}

extension View {
    func whenShown(_ tab: Tab, id: String = "", _ action: @escaping @MainActor () async -> Void) -> some View {
        modifier(WhenShown(tab: tab, id: id, action: action))
    }
}

private struct PageShownKey: EnvironmentKey { static let defaultValue = true }

extension EnvironmentValues {
    /// A page kept hidden hides its scroll view from AppKit too (PageScroll): hidden only by its opacity, AppKit kept
    /// laying it out, tracking the pointer over it and working out the window's drag regions through it, on every
    /// step of a scroll of the page shown (2 ms a step became 12 with the eight pages kept).
    var pageShown: Bool {
        get { self[PageShownKey.self] }
        set { self[PageShownKey.self] = newValue }
    }
}

/// A size that changes without redrawing the view that keeps it.
final class Size { var value = CGSize.zero }

@MainActor @ViewBuilder private func page(of tab: Tab) -> some View {
    switch tab {
    case .usage: UsageView()
    case .calls: CallsView()
    case .health: HealthView()
    case .providers: ProvidersView()
    case .aliases: AliasesView()
    case .agents: AgentsView()
    case .connect: ConnectView()
    case .settings: SettingsView()
    }
}

/// The breath is Core Animation's, run by the render server: as a SwiftUI animation, it had the main thread draw the
/// window again every frame, for as long as it was open (half a core on a 120 Hz display).
struct LiveDot: NSViewRepresentable {
    private static let diameter: CGFloat = 6
    private static let breathSeconds = 3.0, faintestOpacity = 0.6

    var on: Bool
    var breathes: Bool

    func makeNSView(context: Context) -> DotView { DotView() }
    func updateNSView(_ dotView: DotView, context: Context) { dotView.state = (on, breathes) }
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: DotView, context: Context) -> CGSize? {
        CGSize(width: Self.diameter, height: Self.diameter)
    }

    final class DotView: NSView {
        var state = (on: false, breathes: false) { didSet { if state != oldValue { showState() } } }
        private let dot = CAShapeLayer()

        init() {
            super.init(frame: NSRect(x: 0, y: 0, width: LiveDot.diameter, height: LiveDot.diameter))
            wantsLayer = true
            dot.frame = bounds
            dot.path = CGPath(ellipseIn: bounds, transform: nil)
            layer?.addSublayer(dot)
            showState()
        }

        required init?(coder: NSCoder) { fatalError() }

        override func viewDidChangeEffectiveAppearance() { showState() }

        private func showState() {
            effectiveAppearance.performAsCurrentDrawingAppearance {
                dot.fillColor = NSColor(state.on ? Ink.ok : Ink.faint).cgColor
            }
            dot.removeAllAnimations()
            guard state.on && state.breathes else { return }
            let breath = CABasicAnimation(keyPath: "opacity")
            breath.fromValue = 1
            breath.toValue = LiveDot.faintestOpacity
            breath.duration = LiveDot.breathSeconds / 2
            breath.autoreverses = true
            breath.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
            breath.repeatCount = .infinity
            dot.add(breath, forKey: "breath")
        }
    }
}

struct WindowChrome: NSViewRepresentable {
    func makeNSView(context: Context) -> ChromeView { ChromeView() }
    func updateNSView(_ nsView: ChromeView, context: Context) { nsView.apply() }

    @MainActor static func restFocus(in window: NSWindow? = NSApp.keyWindow) {
        guard let window, let resting = window.initialFirstResponder as? ChromeView else { return }
        window.makeFirstResponder(resting)
    }

    final class ChromeView: NSView {
        override var acceptsFirstResponder: Bool { true }
        override var focusRingType: NSFocusRingType {
            get { .none }
            set {}
        }
        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            apply()
            fadeWindowButtons(to: 0, on: NSWindow.willBeginSheetNotification)
            fadeWindowButtons(to: 1, on: NSWindow.didEndSheetNotification)
        }

        private func fadeWindowButtons(to opacity: CGFloat, on sheetEvent: Notification.Name) {
            guard let window else { return }
            NotificationCenter.default.addObserver(forName: sheetEvent, object: window, queue: .main) { [weak window] _ in
                MainActor.assumeIsolated {
                    for button in [NSWindow.ButtonType.closeButton, .miniaturizeButton, .zoomButton] {
                        window?.standardWindowButton(button)?.animator().alphaValue = opacity
                    }
                }
            }
        }

        func apply() {
            guard let window else { return }
            window.titlebarAppearsTransparent = true
            window.titleVisibility = .hidden
            window.styleMask.insert(.fullSizeContentView)
            window.isOpaque = true
            window.backgroundColor = .windowBackgroundColor
            if window.initialFirstResponder !== self { window.initialFirstResponder = self }
        }
    }
}

private struct WorkspaceShell: View {
    @Binding var tab: Tab
    let pages: [Tab]
    let size: Size
    @Binding var frozen: [Tab: CGSize]

    var body: some View {
        let _ = L10n.shared.language
        ZStack {
            HStack(alignment: .top, spacing: 0) {
                Sidebar(tab: $tab)
                Rectangle().fill(Ink.line).frame(width: 1)
                ZStack(alignment: .topLeading) {
                    ForEach(pages) { pageTab in
                        let isShown = pageTab == tab
                        let sizeKeptWhileHidden = frozen[pageTab] ?? size.value
                        page(of: pageTab)
                            .environment(\.pageShown, isShown)
                            .environment(\.workspaceTitle, pageTab.title)
                            .frame(width: isShown ? nil : sizeKeptWhileHidden.width, height: isShown ? nil : sizeKeptWhileHidden.height)
                            .frame(width: isShown ? nil : 0, height: isShown ? nil : 0, alignment: .topLeading)
                            .opacity(isShown ? 1 : 0)
                            .allowsHitTesting(isShown)
                            .accessibilityHidden(!isShown)
                    }
                }
                .transaction(value: tab) { $0.animation = nil }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .background(Ink.page)
                .onGeometryChange(for: CGSize.self, of: \.size) { size.value = $0 }
            }

            PanelWidgetSettingsOverlay()
                .zIndex(10)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Ink.ground)
        .background(WindowChrome())
        .ignoresSafeArea(.container, edges: .top)
        .toolbarVisibility(.hidden, for: .windowToolbar)
        .font(.ui())
        .foregroundStyle(Ink.fg)
    }
}

private struct PanelWidgetSettingsOverlay: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private var widgetController: DesktopWidgetController { DesktopWidgetController.shared }

    var body: some View {
        let motionAllowed = Store.shared.motion && !reduceMotion
        ZStack {
            if widgetController.isCustomizationDialogPresented {
                PanelWidgetSettingsDialog {
                    widgetController.dismissCustomizationDialog()
                }
            }
        }
        .allowsHitTesting(widgetController.isCustomizationDialogPresented)
        .animation(motionAllowed ? .spring(duration: 0.22, bounce: 0) : nil, value: widgetController.isCustomizationDialogPresented)
    }
}
