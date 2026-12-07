import Foundation

/// The Loom the app talks to: one already answering at LOOM_ADDR, else the bundled loom, which the app starts and
/// stops when it quits. The child inherits the app's environment: at login, the LOOM_* settings of its LaunchAgent;
/// loom serve finds the login shell's PATH itself.
@MainActor final class Gateway {
    static let shared = Gateway()

    private static let defaultAddress = "127.0.0.1:8488"
    private static let startupWaitSeconds = 5, startupPollMilliseconds = 100
    /// Time for the requests under way to finish.
    private static let shutdownGraceSeconds: TimeInterval = 5

    let base: URL
    private var process: Process?
    private var lastLoggedLine = ""

    init() {
        var address = ProcessInfo.processInfo.environment["LOOM_ADDR"] ?? Self.defaultAddress
        if address.hasPrefix(":") { address = "127.0.0.1" + address }
        if address.hasPrefix("0.0.0.0:") { address = "127.0.0.1" + address.dropFirst("0.0.0.0".count) }
        base = URL(string: "http://" + address)!
    }

    nonisolated static var helper: URL { Bundle.main.bundleURL.appending(path: "Contents/Helpers/loom") }

    /// Why the gateway the app started is not running; nil while it runs, or when the app did not start it.
    var stopReason: String? {
        guard let process, !process.isRunning else { return nil }
        return lastLoggedLine.isEmpty
            ? L("The gateway stopped (exit status \(process.terminationStatus)).")
            : gatewayError(lastLoggedLine)
    }

    func start() async {
        if await answers() { return }
        let child = Process()
        child.executableURL = Gateway.helper
        child.arguments = ["serve"]
        // Given LOOM_PARENT_PID, loom stops by itself once the app is gone, however it went (a crash, a kill): never a
        // gateway left to itself.
        child.environment = ProcessInfo.processInfo.environment.merging(["LOOM_PARENT_PID": String(getpid())]) { $1 }
        let pipe = Pipe()
        child.standardError = pipe
        pipe.fileHandleForReading.readabilityHandler = { handle in
            let data = handle.availableData
            guard !data.isEmpty else {
                handle.readabilityHandler = nil
                return
            }
            FileHandle.standardError.write(data)
            if let line = String(decoding: data, as: UTF8.self).split(separator: "\n").last {
                Task { @MainActor in Gateway.shared.lastLoggedLine = String(line) }
            }
        }
        do {
            try child.run()
            process = child
        } catch {
            lastLoggedLine = L("Could not start the gateway: \(error.localizedDescription)")
            return
        }
        // Returning only once it answers, what is read first finds it: the panel opens whole the first time.
        let startupPolls = Self.startupWaitSeconds * 1000 / Self.startupPollMilliseconds
        for _ in 0..<startupPolls where child.isRunning {
            if await answers() { return }
            try? await Task.sleep(for: .milliseconds(Self.startupPollMilliseconds))
        }
    }

    func stop() {
        guard let process, process.isRunning else { return }
        process.terminate()
        let deadline = Date.now.addingTimeInterval(Self.shutdownGraceSeconds)
        while process.isRunning && Date.now < deadline { usleep(50_000) }
    }

    /// GET / names a Loom, which tells it from some other server on the port.
    private func answers() async -> Bool {
        var request = URLRequest(url: base)
        request.timeoutInterval = 1
        guard let (data, _) = try? await URLSession.shared.data(for: request),
              let json = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return false }
        return json["name"] as? String == "loom"
    }
}
