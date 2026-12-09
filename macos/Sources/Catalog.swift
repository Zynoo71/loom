import Foundation
import Observation
import SwiftUI

/// Catalog is what the main window's pages and the menu bar panel share. A provider's logo is what its models' logos
/// fall back to; a key's note names the key in place of its variable.
@MainActor @Observable final class Catalog {
    static let shared = Catalog()

    var info: Info?
    var providers: [Provider] = []
    var logos: [String: String] = [:]
    var keyNotes: [String: [String: String]] = [:]

    var calls: [Call] = []
    var latestCallID = 0
    /// They came in while the Calls page was shown, and glow once.
    var newlyArrivedCallIDs: Set<Int> = []
    /// It bumps when new calls come in, so the pages that sum them read again.
    var callsSeen = 0

    var tests: [String: Test] = [:]
    /// The Dreamina CLI's last status, shown while the form checks it again.
    var cliStatusByCommand: [String: CLIStatus] = [:]

    func remember(_ providers: [Provider]) {
        guard providers != self.providers else { return }
        self.providers = providers
        logos = Dictionary(uniqueKeysWithValues: providers.map { ($0.id, Logos.provider($0) ?? "") })
        keyNotes = Dictionary(uniqueKeysWithValues: providers.map { provider in
            let notedKeys = (provider.keys ?? []).compactMap { key in
                key.note.flatMap { note in note.isEmpty ? nil : (key.env ?? "", note) }
            }
            return (provider.id, Dictionary(notedKeys, uniquingKeysWith: { first, _ in first }))
        })
    }

    /// A provider no longer configured is not in /healthz: its logo is guessed from its id.
    func logo(_ id: String) -> String? { logos[id].flatMap { $0.isEmpty ? nil : $0 } ?? Logos.match(Logos.providerRules, id) }

    func providerName(_ id: String) -> String {
        guard let provider = providers.first(where: { $0.id == id }) else { return id }
        return provider.displayName
    }

    @discardableResult
    func loadHealth() async throws -> [Provider] {
        let health = try await API.get("/healthz", as: Health.self)
        remember(health.providers)
        return health.providers
    }

    func loadInfo() async throws -> Info {
        let loaded = try await API.get("/", as: Info.self)
        info = loaded
        return loaded
    }

    /// calls holds the first page, the latest.
    static let callsPerPage = 50
    var keptCallCount = 0

    func loadCalls() async throws {
        let latest = try await API.get("/calls?limit=\(Catalog.callsPerPage)", as: CallList.self)
        calls = latest.calls
        keptCallCount = latest.total ?? latest.calls.count
        latestCallID = latest.calls.first?.id ?? 0
    }

    func older(than id: Int) async throws -> [Call] {
        try await API.get("/calls?limit=\(Catalog.callsPerPage)&before=\(id)", as: CallList.self).calls
    }

    private var latestPollID = 0

    /// pollCalls runs as the main window's task, cancelled when the window closes; the first poll after it opens
    /// again brings the calls made meanwhile. The latest call to it polls and an earlier one stops: the window's task
    /// starts twice as it opens, the first cancelled at once, and letting the first one keep the polling left none.
    func pollCalls() async {
        latestPollID += 1
        let pollID = latestPollID
        if calls.isEmpty { try? await loadCalls() }
        while !Task.isCancelled && pollID == latestPollID {
            do {
                let arrived = try await API.get("/calls?limit=\(Catalog.callsPerPage)&wait=25&after=\(latestCallID)", as: CallList.self)
                guard let newest = arrived.calls.first else { continue }
                let databaseStartedOver = newest.id < latestCallID
                if databaseStartedOver { calls = [] }
                if Shown.shared.page == .calls { newlyArrivedCallIDs.formUnion(arrived.calls.map(\.id)) }
                withAnimation(.smooth(duration: 0.45)) { calls = Array((arrived.calls + calls).prefix(Catalog.callsPerPage)) }
                keptCallCount = arrived.total ?? keptCallCount
                latestCallID = newest.id
                callsSeen += 1
            } catch {
                try? await Task.sleep(for: .seconds(3))
            }
        }
    }

    enum Test {
        case running
        case done(TestReply, at: Date)
        case failed(String, at: Date)

        var at: Date? {
            switch self {
            case .running: nil
            case .done(_, let at), .failed(_, let at): at
            }
        }
    }

    struct Verdict { let state: PillState; let label: String; var tip = ""; var failures: [String] = [] }

    /// The gateway sends one minimal request over the first text protocol the provider speaks, or reads the Dreamina
    /// CLI's status; the requests are recorded like any call. before runs first, to save a key just typed, say.
    func runTest(_ id: String, before: (() async throws -> Void)? = nil) async {
        tests[id] = .running
        do {
            try await before?()
            let reply = try JSONDecoder().decode(TestReply.self, from: try await API.send("POST", "/config/test", json: API.body(["provider": id])))
            tests[id] = .done(reply, at: .now)
        } catch {
            tests[id] = .failed(error.localizedDescription, at: .now)
        }
    }

    func verdict(_ id: String) -> Verdict? {
        switch tests[id] {
        case nil: return nil
        case .running: return Verdict(state: .idle, label: L("Testing…"))
        case .failed(let message, _): return Verdict(state: .bad, label: L("Failing"), failures: [message])
        case .done(let reply, _):
            if let cli = reply.cli {
                if let message = cli.error { return Verdict(state: .bad, label: L("Failing"), failures: [message]) }
                if cli.logged_in != true {
                    let howToLogIn = cli.login.map { L("Run \($0) in a terminal") } ?? L("Log in to the CLI")
                    return Verdict(state: .warn, label: L("Not logged in"), failures: [howToLogIn])
                }
                let credits = (cli.credits ?? 0).formatted()
                return Verdict(state: .ok, label: L("OK"), tip: L("Logged in · \(credits) credits"))
            }
            let results = reply.results ?? []
            // A provider without a text model is not tested (a media test would pay for an image): the note says so.
            if results.isEmpty { return Verdict(state: .idle, label: L("Not tested"), tip: reply.note ?? "") }
            let failures = results.filter { $0.status != 200 }.map { failed in "\(failed.protocol): \(failed.detail)" }
            let tip = results.map { result in
                "\(result.protocol) · \(result.status) · \(String(format: "%.1f", Double(result.took_ms) / 1000))s"
            }.joined(separator: "\n")
            return Verdict(state: failures.isEmpty ? .ok : .bad, label: failures.isEmpty ? L("OK") : L("Failing"), tip: tip, failures: failures)
        }
    }
}
