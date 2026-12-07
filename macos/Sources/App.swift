import AppKit
import SwiftUI

@main
struct LoomApp: App {
    @NSApplicationDelegateAdaptor private var delegate: AppDelegate
    @Environment(\.openWindow) private var openWindow

    var body: some Scene {
        Window("Loom", id: "main") {
            MainView().frame(minWidth: 960, minHeight: 620)
        }
        .windowBackgroundDragBehavior(.enabled)
        .defaultSize(width: 1100, height: 710)
        .defaultLaunchBehavior(.suppressed)
        .restorationBehavior(.disabled)
        // loom://open (loom open) opens the main window, starting the app if it isn't running: the way back when the
        // mark is hidden from the menu bar.
        .handlesExternalEvents(matching: ["open"])
        .commands {
            CommandGroup(replacing: .appSettings) {
                Button(L("Settings…")) {
                    openMain(.settings, openWindow)
                }
                .keyboardShortcut(",", modifiers: .command)
            }
        }
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    private var sigtermSource: DispatchSourceSignal?

    func applicationDidFinishLaunching(_ note: Notification) {
        GeistFont.register()
        let arguments = CommandLine.arguments
        if let flag = arguments.firstIndex(of: "--snapshot"), flag + 1 < arguments.count {
            let names = arguments[(flag + 2)...]
            MainActor.assumeIsolated {
                Snapshot.run(dir: arguments[flag + 1], tabs: names.compactMap(Tab.init(rawValue:)), sheets: names.filter { Tab(rawValue: $0) == nil })
            }
            return
        }
        if arguments.contains("--control-bench") { MainActor.assumeIsolated { Bench.control() }; return }
        if arguments.contains("--switch-bench") { MainActor.assumeIsolated { Bench.switches() }; return }
        if let flag = arguments.firstIndex(of: "--scroll-bench"), flag + 1 < arguments.count {
            MainActor.assumeIsolated { Bench.run(tab: arguments[flag + 1]) }
            return
        }
        if ProcessInfo.processInfo.environment["LOOM_ADDR"] == nil, isAnotherLoomRunning {
            NSApp.terminate(nil)
            return
        }
        Appearance.apply()
        LoginItem.migrate()
        MainActor.assumeIsolated {
            StatusItem.shared.install()
        }
        Task { @MainActor in
            await Gateway.shared.start()
            Logos.warm()
            DesktopWidgetController.shared.startIfEnabled()
            Updater.shared.startBackgroundChecks()
            Task { await Store.shared.refresh() } // so the panel opens whole the first time too
            await Store.shared.watchActivity()
        }
        // launchctl kickstart and pkill end the app with SIGTERM, which skips applicationWillTerminate.
        signal(SIGTERM, SIG_IGN)
        let source = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
        source.setEventHandler { NSApp.quit(nil) }
        source.resume()
        sigtermSource = source
    }

    /// launchd still holding an old login item, say, starts a second Loom.
    private var isAnotherLoomRunning: Bool {
        let ownProcessID = getpid()
        return NSRunningApplication.runningApplications(withBundleIdentifier: Bundle.main.bundleIdentifier ?? "")
            .contains { $0.processIdentifier != ownProcessID }
    }

    /// SwiftUI's own answer is to quit with the last window closed, and the menu bar panel does not count as one; the
    /// app, and the gateway, live on in the menu bar.
    func applicationShouldTerminateAfterLastWindowClosed(_ app: NSApplication) -> Bool { false }

    func applicationWillTerminate(_ note: Notification) {
        MainActor.assumeIsolated { Gateway.shared.stop() }
    }
}

extension NSApplication {
    /// AppKit silently refuses to terminate with a sheet up (a call's details, the provider editor), without asking
    /// the delegate, so the sheets close first, an edit in one with them. SIGTERM and the menu bar's Quit come when
    /// the window may not be in sight.
    @objc func quit(_ sender: Any?) {
        for window in windows { if let sheet = window.attachedSheet { window.endSheet(sheet) } }
        terminate(sender)
    }
}

/// A view passes its own openWindow; outside a view (the widget's window, double-clicked) there is the default one.
@MainActor func openMain(_ tab: Tab? = nil, _ openWindow: OpenWindowAction = EnvironmentValues().openWindow) {
    if let tab { UserDefaults.standard.set(tab.rawValue, forKey: "tab") }
    StatusItem.shared.close()
    NSApp.activate()
    openWindow(id: "main")
}
