import Foundation

/// Opening at login is the LaunchAgent `loom autostart` writes: it keeps the LOOM_* settings Loom runs with, which a
/// login item of the system's would not.
enum LoginItem {
    static var plist: URL {
        FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/LaunchAgents/io.github.zynoo71.loom.plist")
    }

    static var isOn: Bool { FileManager.default.fileExists(atPath: plist.path) }

    /// Returns what went wrong, if anything. Turned on, the LaunchAgent opens this app.
    static func set(_ on: Bool) -> String? {
        let autostart = Process()
        autostart.executableURL = Gateway.helper
        autostart.arguments = ["autostart", on ? "on" : "off"]
        let errorPipe = Pipe()
        autostart.standardError = errorPipe
        autostart.standardOutput = FileHandle.nullDevice
        do { try autostart.run() } catch { return error.localizedDescription }
        autostart.waitUntilExit()
        guard autostart.terminationStatus != 0 else { return nil }
        return String(decoding: errorPipe.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// A LaunchAgent written for the old app runs Contents/MacOS/loom tray; this points it at this app, keeping its
    /// settings. launchd reads it at the next login.
    static func migrate() {
        guard let data = try? Data(contentsOf: plist),
              var agent = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
              let arguments = agent["ProgramArguments"] as? [String], arguments.last == "tray",
              let executablePath = Bundle.main.executablePath else { return }
        agent["ProgramArguments"] = [executablePath]
        if let migrated = try? PropertyListSerialization.data(fromPropertyList: agent, format: .xml, options: 0) {
            try? migrated.write(to: plist)
        }
    }
}
