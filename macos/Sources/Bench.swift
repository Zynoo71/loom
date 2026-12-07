import AppKit
import QuartzCore
import SwiftUI

/// `Loom --scroll-bench <tab>` opens the main window on screen, visits every page (so all are kept, as in use), then
/// scrolls the page from top to bottom and back, a step each 120 Hz frame, and reports the main thread's CPU time per
/// step. `Loom --control-bench` scrolls a plain AppKit window the same way: under Instruments' Animation Hitches, the
/// two tell what is Loom's from what any app gets while the window server is busy. `Loom --switch-bench` shows each
/// page, then each period of Usage, and reports what the main thread does while the selection glides.
@MainActor enum Bench {
    private static var openWindowAction: OpenWindowAction?
    private static var windowKeptAlive: NSWindow?

    private struct OpenWindowActionReader: View {
        @Environment(\.openWindow) private var openWindow
        var body: some View { Color.clear.frame(width: 1, height: 1).onAppear { Bench.openWindowAction = openWindow } }
    }

    static func control() {
        let window = NSWindow(contentRect: NSRect(x: 80, y: 80, width: 1180, height: 760), styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        let text = NSTextView(frame: .zero)
        text.string = (1...400).map { "\($0)  kimi-code/k3   stream   3.2s   96 / 31   $0.0044   a plain line of text in a plain window" }.joined(separator: "\n")
        text.font = .systemFont(ofSize: 13)
        let scrollView = NSScrollView(frame: NSRect(x: 0, y: 0, width: 1180, height: 760))
        scrollView.hasVerticalScroller = true
        scrollView.documentView = text
        text.minSize = NSSize(width: 1180, height: 0); text.maxSize = NSSize(width: 1180, height: 1e7); text.isVerticallyResizable = true
        text.textContainer?.widthTracksTextView = true; text.frame = NSRect(x: 0, y: 0, width: 1180, height: 760); text.sizeToFit()
        window.contentView = scrollView
        NSApp.activate(); window.makeKeyAndOrderFront(nil)
        windowKeptAlive = window
        Task {
            try? await Task.sleep(for: .seconds(2))
            print("control: document \(Int(text.frame.height)) pt")
            for _ in 1...20 { await scrollDownAndBack(scrollView, step: 8) }
            exit(0)
        }
    }

    private static func openMainWindow() async -> NSWindow {
        setvbuf(stdout, nil, _IOLBF, 0)
        _ = ProcessInfo.processInfo.beginActivity(options: .userInitiated, reason: "bench")
        let readerWindow = NSWindow(contentRect: NSRect(x: -20000, y: -20000, width: 10, height: 10), styleMask: [.borderless], backing: .buffered, defer: false)
        readerWindow.contentView = NSHostingView(rootView: OpenWindowActionReader())
        readerWindow.orderFront(nil)
        windowKeptAlive = readerWindow
        await Gateway.shared.start()
        try? await Task.sleep(for: .milliseconds(300))
        _ = try? await Catalog.shared.loadInfo() // as in the app running a while
        openWindowAction?(id: "main")
        try? await Task.sleep(for: .seconds(3))
        guard let mainWindow = NSApp.windows.first(where: { $0 !== windowKeptAlive && $0.isVisible && $0.className != "NSStatusBarWindow" }) else { print("no window"); exit(1) }
        // On screen and taking the mouse: off screen, AppKit skips pointer tracking and drag regions.
        mainWindow.setFrameOrigin(NSPoint(x: 80, y: 80)); NSApp.activate(); mainWindow.makeKeyAndOrderFront(nil)
        return mainWindow
    }

    private static let roundsOfSwitches = 3
    private static let watchedAfterASwitch = Duration.milliseconds(700)
    private static let stallCheckInterval = Duration.milliseconds(2)

    static func switches() {
        Task {
            _ = await openMainWindow()
            let defaults = UserDefaults.standard
            let tabBefore = defaults.string(forKey: "tab"), periodBefore = defaults.string(forKey: "period")
            for round in 1...roundsOfSwitches {
                for tab in Tab.allCases { await reportMainThread("round \(round), tab \(tab.rawValue)") { defaults.set(tab.rawValue, forKey: "tab") } }
            }
            defaults.set(Tab.usage.rawValue, forKey: "tab"); try? await Task.sleep(for: .seconds(1))
            for round in 1...roundsOfSwitches {
                for period in ["7d", "30d", "today"] { await reportMainThread("round \(round), period \(period)") { defaults.set(period, forKey: "period") } }
            }
            defaults.set(tabBefore, forKey: "tab"); defaults.set(periodBefore, forKey: "period")
            CFPreferencesAppSynchronize(kCFPreferencesCurrentApplication)
            exit(0)
        }
    }

    private static func reportMainThread(_ switchName: String, after makeSwitch: () -> Void) async {
        let clock = ContinuousClock()
        let cpuSecondsAtStart = mainThreadCPUSeconds(), start = clock.now
        makeSwitch()
        var lastCheck = start, longestStall = Duration.zero
        while clock.now - start < watchedAfterASwitch {
            try? await Task.sleep(for: stallCheckInterval)
            longestStall = max(longestStall, clock.now - lastCheck - stallCheckInterval)
            lastCheck = clock.now
        }
        let stallMilliseconds = Double(longestStall.components.attoseconds) / 1e15 + Double(longestStall.components.seconds) * 1000
        print(String(format: "  %@: main thread %.1f ms of CPU, longest stall %.1f ms", switchName, (mainThreadCPUSeconds() - cpuSecondsAtStart) * 1000, stallMilliseconds))
    }

    static func run(tab: String) {
        Task {
            let mainWindow = await openMainWindow()
            for visited in Tab.allCases { UserDefaults.standard.set(visited.rawValue, forKey: "tab"); try? await Task.sleep(for: .milliseconds(700)) }
            UserDefaults.standard.set(tab, forKey: "tab"); try? await Task.sleep(for: .seconds(1))
            let pages = descendants(of: mainWindow.contentView, ofType: NSScrollView.self).filter { !$0.className.contains("List") && !$0.isHidden }
            let documentHeight = { (page: NSScrollView) in page.documentView?.frame.height ?? 0 }
            guard let page = pages.max(by: { documentHeight($0) < documentHeight($1) }) else { print("no scroll"); exit(1) }
            print("page \(tab): document \(Int(documentHeight(page))) pt, visible \(Int(page.contentView.bounds.height)) pt")
            if documentHeight(page) - page.contentView.bounds.height < 48 { print("  does not scroll"); exit(0) }
            for pass in 1...2 {
                let stepMilliseconds = await scrollDownAndBack(page, step: 24).sorted()
                func percentile(_ fraction: Double) -> Double {
                    stepMilliseconds[min(stepMilliseconds.count - 1, Int(Double(stepMilliseconds.count) * fraction))]
                }
                print(String(format: "  pass %d: %d steps, median %.2f ms, p90 %.2f, p99 %.2f, max %.2f; over 8.3 ms: %d, over 16.7 ms: %d",
                             pass, stepMilliseconds.count, percentile(0.5), percentile(0.9), percentile(0.99), stepMilliseconds.last ?? 0,
                             stepMilliseconds.filter { $0 > 8.33 }.count, stepMilliseconds.filter { $0 > 16.7 }.count))
            }
            exit(0)
        }
    }

    /// Gives the main thread's CPU time for each step, in milliseconds.
    @discardableResult
    private static func scrollDownAndBack(_ scrollView: NSScrollView, step: Double) async -> [Double] {
        let clipView = scrollView.contentView
        let bottomY = (scrollView.documentView?.frame.height ?? 0) - clipView.bounds.height
        var stepMilliseconds: [Double] = []
        for y in Array(stride(from: 0.0, through: bottomY, by: step)) + Array(stride(from: bottomY, through: 0, by: -step)) {
            let startSeconds = mainThreadCPUSeconds()
            clipView.scroll(to: NSPoint(x: 0, y: y))
            scrollView.reflectScrolledClipView(clipView)
            CATransaction.flush() // the display cycle: SwiftUI takes the new offset, lays out, draws
            stepMilliseconds.append((mainThreadCPUSeconds() - startSeconds) * 1000)
            try? await Task.sleep(for: .milliseconds(8))
        }
        return stepMilliseconds
    }

    /// The thread's own CPU time, not the wall clock: what other processes take from it does not count.
    private static func mainThreadCPUSeconds() -> Double {
        var time = timespec()
        clock_gettime(CLOCK_THREAD_CPUTIME_ID, &time)
        return Double(time.tv_sec) + Double(time.tv_nsec) / 1e9
    }

    private static func descendants<T: NSView>(of view: NSView?, ofType type: T.Type) -> [T] {
        guard let view else { return [] }
        return (view is T ? [view as! T] : []) + view.subviews.flatMap { descendants(of: $0, ofType: type) }
    }
}
