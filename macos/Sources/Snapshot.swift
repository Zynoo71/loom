import AppKit
import SwiftUI

/// `Loom --snapshot <dir> [page…]` draws the main window, page by page, in light and dark, into PNGs, with the data
/// of the Loom running. It checks the design without screen recording: the window is drawn in this process, never
/// shown (system materials draw flat).
@MainActor enum Snapshot {
    /// The names of the sheets it can draw on their own:
    /// editor-new=<preset> is a new provider from any preset ("" for one of your own), editor=<id> a provider saved, being
    /// edited, overview=<id> the same as it opens, read only, delete=<id> what deleting it asks, models=<id> its Models
    /// card with the model list fetched; call=<id> a call's detail, bodies=<id> its bodies opened larger;
    /// agent=<name> an agent's row as if pointed at Loom's first model, its aliases at the next ones (drawn only:
    /// nothing is applied).
    static func sheet(_ name: String) async -> AnyView? {
        if let (kind, target) = name.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false).map(String.init).pair {
            if kind == "agent" {
                guard let agent = try? await API.get("/agents", as: AgentsView.AgentList.self).agents.first(where: { $0.name == target }) else { return nil }
                let groups = AgentsView.groups(for: agent.protocol), models = groups.flatMap(\.1)
                guard let firstModel = models.first else { return nil }
                let aliases = Dictionary(uniqueKeysWithValues: zip(agent.alias_slots ?? [], models.dropFirst()))
                let agentOnLoom = Agent(name: agent.name, title: agent.title, protocol: agent.protocol, logo: agent.logo, restart: agent.restart,
                                        direct: agent.direct, loom: true, model: firstModel, alias_slots: agent.alias_slots, aliases: aliases,
                                        own: agent.own, can_restore: true, lists: agent.lists, listed: agent.listed)
                return AnyView(AgentTableRow(agent: agentOnLoom, groups: groups) { _ in }.padding(20))
            }
            if kind == "call", let id = Int(target) { return AnyView(CallDetail(id: id).frame(width: 400, height: 1100)) }
            if kind == "bodies", let id = Int(target), let call = try? await API.get("/calls/\(id)", as: Call.self) {
                return AnyView(BodySheet(title: call.model, bodies: CallBodies(call), mode: .constant(.preview)))
            }
            guard let config = try? await ConfigState.load() else { return nil }
            if kind == "models", let provider = config.providers.first(where: { $0.id == target }) {
                struct Reply: Decodable { let models: [FetchedModel] }
                guard let replyBody = try? await API.send("POST", "/config/fetch-models", json: API.body(["provider": target])),
                      let reply = try? JSONDecoder().decode(Reply.self, from: replyBody) else { return nil }
                let rows = provider.modelList.map { ModelsCard.ModelRow(name: $0.id, upstream: $0.upstream, kind: $0.kind) }
                return AnyView(ModelsCard(models: .constant(rows), fetched: .constant(ModelsCard.Fetched(reply.models, have: rows)), kinds: [],
                                          autoKind: { _ in nil }, fetching: false, fetchError: nil) {}
                    .frame(width: 680).padding(20).background(Ink.ground))
            }
            if kind == "editor-new" { return AnyView(ProviderEditor(configState: config, index: -1, fromPreset: target) { _ in }) }
            if kind == "delete", let provider = config.providers.first(where: { $0.id == target }) {
                let display = Presets.displayName(id: target, name: provider.nonEmptyString("name"), preset: provider.preset)
                return AnyView(Confirm(title: L("Delete \(display)?"), action: L("Delete"),
                                       destructive: true, perform: {}, content: DeleteNote(configState: config, id: target)))
            }
            guard kind == "editor" || kind == "overview", let index = config.providers.firstIndex(where: { $0.id == target }) else { return nil }
            return AnyView(ProviderEditor(configState: config, index: index, fromPreset: nil, startEditing: kind == "editor") { _ in })
        }
        switch name {
        case "editor", "editor-new", "editor-custom", "presets":
            guard let config = try? await ConfigState.load() else { return nil }
            if name == "presets" { return AnyView(PresetsSheet(configState: config) { _, _ in }) }
            let fromPreset = name == "editor-new" ? "kimi-code" : name == "editor-custom" ? "" : nil
            let index = name == "editor" ? config.providers.firstIndex { !$0.keyVars.isEmpty } ?? 0 : -1
            return AnyView(ProviderEditor(configState: config, index: index, fromPreset: fromPreset, startEditing: true) { _ in })
        case "clients": // Usage's By client card for 7 days, whole: on the page it is below the window's fold
            guard let report = try? await API.get("/usage?period=7d", as: UsageReport.self), let clients = report.clients else { return nil }
            return AnyView(GroupCard(title: L("By client"), groups: clients, total: report.totals.calls, kind: .client).frame(width: 560).padding(20))
        case "call":
            guard let id = Catalog.shared.calls.first?.id else { return nil }
            return AnyView(CallDetail(id: id).frame(width: 400, height: 760))
        case "panel":
            await Store.shared.refresh()
            return AnyView(Panel().environment(Store.shared).fixedSize())
        case "widget-small", "widget-medium", "widget-large":
            let widgetSize = switch name {
            case "widget-large": "detailed"
            default: "standard"
            }
            pretend("widgetSize", widgetSize)
            DesktopWidgetConfig.shared.reloadFromDefaults()
            await DesktopWidgetController.shared.refresh(fresh: false)
            return AnyView(DesktopWidgetRootView()
                .well().overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Ink.edge, lineWidth: 0.5)).fixedSize())
        default:
            return nil
        }
    }

    /// A window being drawn is ordered front: this keeps it from showing and from taking the clicks and hovers meant
    /// for the windows under it.
    static func hide(_ window: NSWindow, dark: Bool) {
        window.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
        window.alphaValue = 0
        window.ignoresMouseEvents = true
        window.setFrameOrigin(NSPoint(x: -20000, y: -20000))
    }

    /// The argument domain wins over the saved preferences and is never saved: written to the saved ones, the
    /// preference would reach the Loom running, whose window would follow page by page.
    static func pretend(_ key: String, _ value: String) {
        var arguments = UserDefaults.standard.volatileDomain(forName: UserDefaults.argumentDomain)
        arguments[key] = value
        UserDefaults.standard.setVolatileDomain(arguments, forName: UserDefaults.argumentDomain)
    }

    /// With no window on screen, App Nap would stretch the waits for each drawing to minutes.
    private static var activityKeepingAppNapOff: NSObjectProtocol?
    private static let drawingTime: Duration = .seconds(3)

    static func run(dir: String, tabs: [Tab], sheets: [String] = []) {
        activityKeepingAppNapOff = ProcessInfo.processInfo.beginActivity(options: .userInitiated, reason: "Drawing snapshots")
        Task {
            await Gateway.shared.start()
            _ = try? await Catalog.shared.loadInfo()
            _ = try? await Catalog.shared.loadHealth()
            try? await Catalog.shared.loadCalls()
            for tab in tabs.isEmpty && sheets.isEmpty ? Tab.allCases : tabs {
                for dark in [false, true] {
                    pretend("tab", tab.rawValue)
                    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1180, height: 760),
                                          styleMask: [.titled, .closable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
                    hide(window, dark: dark)
                    let host = NSHostingView(rootView: MainView())
                    host.sceneBridgingOptions = .all
                    window.contentView = host
                    window.orderFront(nil)
                    try? await Task.sleep(for: drawingTime)
                    let contentView = window.contentView!
                    if let bitmap = contentView.bitmapImageRepForCachingDisplay(in: contentView.bounds) {
                        contentView.cacheDisplay(in: contentView.bounds, to: bitmap)
                        try? bitmap.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(dir)/\(tab.rawValue)-\(dark ? "dark" : "light").png"))
                    }
                    window.orderOut(nil)
                }
            }
            for name in sheets {
                guard let sheetView = await sheet(name) else { continue }
                for dark in [false, true] {
                    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 780, height: 760), styleMask: [.titled], backing: .buffered, defer: false)
                    hide(window, dark: dark)
                    let host = NSHostingView(rootView: sheetView.background(Color(nsColor: .windowBackgroundColor)))
                    window.contentView = host
                    let fittingSize = host.fittingSize // the panel is taller than the window
                    window.setContentSize(NSSize(width: max(780, fittingSize.width), height: max(760, fittingSize.height)))
                    window.orderFront(nil)
                    try? await Task.sleep(for: drawingTime)
                    let contentView = window.contentView!
                    if let bitmap = contentView.bitmapImageRepForCachingDisplay(in: contentView.bounds) {
                        contentView.cacheDisplay(in: contentView.bounds, to: bitmap)
                        try? bitmap.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(dir)/\(name)-\(dark ? "dark" : "light").png"))
                    }
                    window.orderOut(nil)
                }
            }
            exit(0)
        }
    }
}

private extension Array {
    var pair: (Element, Element)? { count == 2 ? (self[0], self[1]) : nil }
}
