import AppKit
import CryptoKit
import Foundation
import Observation

struct SemanticVersion: Comparable, Equatable, Sendable {
    let major: Int
    let minor: Int
    let patch: Int
    let prerelease: [String]

    init?(_ raw: String) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let withoutPrefix = trimmed.hasPrefix("v") || trimmed.hasPrefix("V") ? String(trimmed.dropFirst()) : trimmed
        let withoutBuild = withoutPrefix.split(separator: "+", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
        let parts = withoutBuild.split(separator: "-", maxSplits: 1, omittingEmptySubsequences: false)
        let coreParts = parts[0].split(separator: ".", omittingEmptySubsequences: false)
        guard coreParts.count == 3,
              let major = Int(coreParts[0]), major >= 0,
              let minor = Int(coreParts[1]), minor >= 0,
              let patch = Int(coreParts[2]), patch >= 0 else { return nil }
        self.major = major
        self.minor = minor
        self.patch = patch
        if parts.count == 2 {
            let identifiers = parts[1].split(separator: ".", omittingEmptySubsequences: false).map(String.init)
            guard !identifiers.isEmpty, identifiers.allSatisfy({ !$0.isEmpty }) else { return nil }
            self.prerelease = identifiers
        } else {
            self.prerelease = []
        }
    }

    static func < (lhs: SemanticVersion, rhs: SemanticVersion) -> Bool {
        if lhs.major != rhs.major { return lhs.major < rhs.major }
        if lhs.minor != rhs.minor { return lhs.minor < rhs.minor }
        if lhs.patch != rhs.patch { return lhs.patch < rhs.patch }
        if lhs.prerelease.isEmpty && rhs.prerelease.isEmpty { return false }
        if lhs.prerelease.isEmpty { return false }
        if rhs.prerelease.isEmpty { return true }
        for (left, right) in zip(lhs.prerelease, rhs.prerelease) where left != right {
            if let leftNumber = Int(left), let rightNumber = Int(right) { return leftNumber < rightNumber }
            return left < right
        }
        return lhs.prerelease.count < rhs.prerelease.count
    }

    static func isDevelopmentBuild(_ raw: String) -> Bool {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty || trimmed == "dev" || trimmed.hasSuffix("-dirty") { return true }
        if trimmed.contains(/-\d+-g[0-9a-f]+/) { return true }
        return SemanticVersion(trimmed) == nil
    }
}

struct ReleaseManifest: Codable, Equatable, Sendable {
    let version: String
    let published_at: String?
    let min_macos: String?
    let url: String
    let sha256: String
    let notes: String?
    let release_url: String?

    var semanticVersion: SemanticVersion? { SemanticVersion(version) }

    var normalizedSHA256: String {
        sha256.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    func isValid(allowLocalHTTP: Bool = false) -> Bool {
        guard semanticVersion != nil,
              let downloadURL = URL(string: url),
              let scheme = downloadURL.scheme?.lowercased() else { return false }
        let isAllowedScheme: Bool
        if scheme == "https" {
            isAllowedScheme = true
        } else if allowLocalHTTP && scheme == "http" {
            let host = downloadURL.host()?.lowercased() ?? ""
            isAllowedScheme = host == "127.0.0.1" || host == "localhost"
        } else {
            isAllowedScheme = false
        }
        guard isAllowedScheme else { return false }
        let digest = normalizedSHA256
        return digest.count == 64 && digest.allSatisfy(\.isHexDigit)
    }

    func supportsOS(_ current: OperatingSystemVersion = ProcessInfo.processInfo.operatingSystemVersion) -> Bool {
        guard let minMacOS = min_macos?.trimmingCharacters(in: .whitespacesAndNewlines), !minMacOS.isEmpty else { return true }
        let components = minMacOS.split(separator: ".").compactMap { Int($0) }
        guard !components.isEmpty else { return true }
        let requiredMajor = components[0]
        let requiredMinor = components.count > 1 ? components[1] : 0
        let requiredPatch = components.count > 2 ? components[2] : 0
        if current.majorVersion != requiredMajor { return current.majorVersion > requiredMajor }
        if current.minorVersion != requiredMinor { return current.minorVersion > requiredMinor }
        return current.patchVersion >= requiredPatch
    }
}

enum UpdateStatus: Equatable {
    case idle
    case checking
    case upToDate
    case available(ReleaseManifest)
    case downloading(ReleaseManifest, progress: Double)
    case installing(ReleaseManifest)
    case failed(String)
}

enum UpdateError: LocalizedError {
    case invalidManifest
    case httpStatus(Int)
    case checksumMismatch
    case extractionFailed(String)
    case invalidBundle(String)
    case signatureInvalid
    case notWritable(String)

    var errorDescription: String? {
        switch self {
        case .invalidManifest: L("Update metadata is invalid.")
        case .httpStatus(let code): L("Update server returned HTTP \(code).")
        case .checksumMismatch: L("Downloaded update failed SHA-256 verification.")
        case .extractionFailed(let detail): L("Could not unpack update: \(detail)")
        case .invalidBundle(let detail): L("Update package is incomplete: \(detail)")
        case .signatureInvalid: L("Update bundle failed code signature verification.")
        case .notWritable(let path): L("Move Loom.app to /Applications to update in place (\(path)).")
        }
    }
}

@MainActor @Observable final class Updater {
    static let shared = Updater()

    static let defaultManifestURL = URL(string: "https://github.com/Zynoo71/loom/releases/latest/download/latest.json")!
    static let releasesPageURL = URL(string: "https://github.com/Zynoo71/loom/releases/latest")!
    private static let launchAgentLabel = "io.github.zynoo71.loom"
    private static let initialCheckDelay = Duration.seconds(15)
    private static let periodicCheckInterval = Duration.seconds(86_400)
    private static let automaticCheckKey = "automaticallyChecksForUpdates"
    private static let skippedVersionKey = "skippedUpdateVersion"
    private static let lastCheckedKey = "lastUpdateCheckAt"

    var status: UpdateStatus = .idle
    var lastCheckedAt: Date? = UserDefaults.standard.object(forKey: Updater.lastCheckedKey) as? Date
    var automaticallyChecks: Bool = UserDefaults.standard.object(forKey: Updater.automaticCheckKey) as? Bool ?? true {
        didSet { UserDefaults.standard.set(automaticallyChecks, forKey: Self.automaticCheckKey) }
    }
    var skippedVersion: String? = UserDefaults.standard.string(forKey: Updater.skippedVersionKey) {
        didSet { UserDefaults.standard.set(skippedVersion, forKey: Self.skippedVersionKey) }
    }

    @ObservationIgnored private var backgroundTask: Task<Void, Never>?
    @ObservationIgnored private var activeInstallTask: Task<Void, Never>?

    var currentVersionString: String {
        (Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String) ?? "dev"
    }

    var isDevelopmentBuild: Bool {
        SemanticVersion.isDevelopmentBuild(currentVersionString)
    }

    var availableRelease: ReleaseManifest? {
        switch status {
        case .available(let release), .downloading(let release, _), .installing(let release):
            return release
        case .idle, .checking, .upToDate, .failed:
            return nil
        }
    }

    var hasUnseenUpdate: Bool {
        guard case .available(let release) = status else { return false }
        return release.version != skippedVersion
    }

    var canInstallInPlace: Bool {
        Self.isBundleWritable(at: Bundle.main.bundleURL)
    }

    var manifestURL: URL {
        if let override = ProcessInfo.processInfo.environment["LOOM_UPDATE_URL"], let url = URL(string: override) {
            return url
        }
        return Self.defaultManifestURL
    }

    private var allowsLocalHTTP: Bool {
        ProcessInfo.processInfo.environment["LOOM_UPDATE_URL"] != nil
    }

    func startBackgroundChecks() {
        guard backgroundTask == nil else { return }
        backgroundTask = Task {
            try? await Task.sleep(for: Self.initialCheckDelay)
            while !Task.isCancelled {
                if automaticallyChecks && !isDevelopmentBuild {
                    await checkForUpdates(userInitiated: false)
                }
                try? await Task.sleep(for: Self.periodicCheckInterval)
            }
        }
    }

    func checkForUpdates(userInitiated: Bool) async {
        switch status {
        case .checking, .downloading, .installing:
            return
        case .idle, .upToDate, .available, .failed:
            break
        }
        let previousStatus = status
        if userInitiated { status = .checking }
        do {
            let manifest = try await fetchManifest(from: manifestURL)
            lastCheckedAt = .now
            UserDefaults.standard.set(lastCheckedAt, forKey: Self.lastCheckedKey)
            if Self.isNewer(manifest, than: currentVersionString) && manifest.supportsOS() {
                if !userInitiated && manifest.version == skippedVersion {
                    status = previousStatus
                } else {
                    status = .available(manifest)
                }
            } else {
                status = userInitiated ? .upToDate : .idle
            }
        } catch {
            if Task.isCancelled { return }
            status = userInitiated ? .failed(error.localizedDescription) : previousStatus
        }
    }

    func installAvailableUpdate() {
        guard case .available(let manifest) = status else { return }
        guard canInstallInPlace else {
            status = .failed(UpdateError.notWritable(Bundle.main.bundleURL.path).localizedDescription)
            return
        }
        activeInstallTask?.cancel()
        activeInstallTask = Task {
            await performDownloadAndInstall(manifest)
        }
    }

    func cancelDownload() {
        activeInstallTask?.cancel()
        activeInstallTask = nil
        if case .downloading(let manifest, _) = status {
            status = .available(manifest)
        }
    }

    func skipAvailableVersion() {
        guard case .available(let manifest) = status else { return }
        skippedVersion = manifest.version
        status = .idle
    }

    func openReleasePage() {
        let targetURL = availableRelease?.release_url.flatMap(URL.init(string:)) ?? Self.releasesPageURL
        NSWorkspace.shared.open(targetURL)
    }

    private func fetchManifest(from url: URL) async throws -> ReleaseManifest {
        var request = URLRequest(url: url)
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.timeoutInterval = 15
        request.setValue("loom/\(currentVersionString)", forHTTPHeaderField: "User-Agent")
        let (data, response) = try await URLSession.shared.data(for: request)
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            throw UpdateError.httpStatus(http.statusCode)
        }
        let manifest = try JSONDecoder().decode(ReleaseManifest.self, from: data)
        guard manifest.isValid(allowLocalHTTP: allowsLocalHTTP) else {
            throw UpdateError.invalidManifest
        }
        return manifest
    }

    private func performDownloadAndInstall(_ manifest: ReleaseManifest) async {
        let fileManager = FileManager.default
        let stagingRoot = fileManager.temporaryDirectory.appending(path: "loom-update-\(UUID().uuidString)")
        do {
            try fileManager.createDirectory(at: stagingRoot, withIntermediateDirectories: true)
            let zipURL = stagingRoot.appending(path: "Loom-\(manifest.version).zip")
            guard let downloadURL = URL(string: manifest.url) else { throw UpdateError.invalidManifest }
            status = .downloading(manifest, progress: 0)
            let digest = try await downloadFile(from: downloadURL, to: zipURL) { [weak self] fraction in
                Task { @MainActor in
                    guard let self, case .downloading(let active, _) = self.status, active.version == manifest.version else { return }
                    self.status = .downloading(active, progress: fraction)
                }
            }
            guard digest == manifest.normalizedSHA256 else {
                try? fileManager.removeItem(at: stagingRoot)
                throw UpdateError.checksumMismatch
            }
            status = .installing(manifest)
            let unpackedDir = stagingRoot.appending(path: "unpacked")
            try fileManager.createDirectory(at: unpackedDir, withIntermediateDirectories: true)
            let stagedApp = try await Self.extractAndVerifyApp(
                zipURL: zipURL,
                unpackedDir: unpackedDir,
                expectedBundleID: Bundle.main.bundleIdentifier ?? Self.launchAgentLabel,
                expectedVersion: manifest.version
            )
            try Self.launchReplacementHelper(
                currentPID: getpid(),
                stagedApp: stagedApp,
                targetApp: Bundle.main.bundleURL,
                stagingRoot: stagingRoot,
                launchAgentPlist: LoginItem.plist,
                launchAgentLabel: Self.launchAgentLabel
            )
            NSApp.quit(nil)
        } catch is CancellationError {
            try? fileManager.removeItem(at: stagingRoot)
            status = .available(manifest)
        } catch {
            try? fileManager.removeItem(at: stagingRoot)
            status = .failed(error.localizedDescription)
        }
    }

    private func downloadFile(from url: URL, to destination: URL, onProgress: @escaping @Sendable (Double) -> Void) async throws -> String {
        var request = URLRequest(url: url)
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.timeoutInterval = 300
        request.setValue("loom/\(currentVersionString)", forHTTPHeaderField: "User-Agent")
        let progressDelegate = DownloadProgressDelegate(onProgress: onProgress)
        let (tempURL, response) = try await URLSession.shared.download(for: request, delegate: progressDelegate)
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            try? FileManager.default.removeItem(at: tempURL)
            throw UpdateError.httpStatus(http.statusCode)
        }
        try FileManager.default.moveItem(at: tempURL, to: destination)
        onProgress(1.0)
        return try await Task.detached(priority: .userInitiated) {
            try Self.sha256Hex(ofFileAt: destination)
        }.value
    }

    nonisolated static func sha256Hex(ofFileAt url: URL) throws -> String {
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }
        var hasher = SHA256()
        while let chunk = try handle.read(upToCount: 65_536), !chunk.isEmpty {
            hasher.update(data: chunk)
        }
        return hasher.finalize().map { String(format: "%02x", $0) }.joined()
    }

    nonisolated static func isNewer(_ manifest: ReleaseManifest, than currentRaw: String) -> Bool {
        guard let remote = manifest.semanticVersion else { return false }
        guard let current = SemanticVersion(currentRaw) else { return true }
        return remote > current
    }

    nonisolated static func isBundleWritable(at bundleURL: URL) -> Bool {
        guard bundleURL.pathExtension == "app" else { return false }
        let resolvedPath = bundleURL.resolvingSymlinksInPath().path
        if resolvedPath.contains("/AppTranslocation/") || resolvedPath.hasPrefix("/Volumes/") { return false }
        let parentDir = bundleURL.deletingLastPathComponent().path
        return FileManager.default.isWritableFile(atPath: parentDir) && FileManager.default.isWritableFile(atPath: bundleURL.path)
    }

    nonisolated static func sha256Hex(of data: Data) -> String {
        SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }

    nonisolated private static func extractAndVerifyApp(
        zipURL: URL,
        unpackedDir: URL,
        expectedBundleID: String,
        expectedVersion: String
    ) async throws -> URL {
        try await Task.detached(priority: .userInitiated) {
            let dittoOutput = try runTool("/usr/bin/ditto", arguments: ["-x", "-k", zipURL.path, unpackedDir.path])
            if dittoOutput.status != 0 {
                throw UpdateError.extractionFailed(dittoOutput.stderr.isEmpty ? "ditto exited \(dittoOutput.status)" : dittoOutput.stderr)
            }
            let stagedApp = unpackedDir.appending(path: "Loom.app")
            let fileManager = FileManager.default
            let mainExecutable = stagedApp.appending(path: "Contents/MacOS/Loom").path
            let helperExecutable = stagedApp.appending(path: "Contents/Helpers/loom").path
            guard fileManager.isExecutableFile(atPath: mainExecutable),
                  fileManager.isExecutableFile(atPath: helperExecutable) else {
                throw UpdateError.invalidBundle("missing Loom executable or gateway helper")
            }
            let plistURL = stagedApp.appending(path: "Contents/Info.plist")
            guard let plistData = try? Data(contentsOf: plistURL),
                  let plist = try? PropertyListSerialization.propertyList(from: plistData, format: nil) as? [String: Any],
                  let bundleID = plist["CFBundleIdentifier"] as? String,
                  bundleID == expectedBundleID else {
                throw UpdateError.invalidBundle("bundle identifier mismatch")
            }
            if let shortVersion = plist["CFBundleShortVersionString"] as? String,
               let packaged = SemanticVersion(shortVersion),
               let expected = SemanticVersion(expectedVersion),
               packaged != expected {
                throw UpdateError.invalidBundle("version mismatch (\(shortVersion) vs \(expectedVersion))")
            }
            let verify = try runTool("/usr/bin/codesign", arguments: ["--verify", "--deep", "--strict", stagedApp.path])
            guard verify.status == 0 else {
                throw UpdateError.signatureInvalid
            }
            return stagedApp
        }.value
    }

    nonisolated private static func runTool(_ path: String, arguments: [String]) throws -> (status: Int32, stderr: String) {
        let process = Process()
        process.executableURL = URL(filePath: path)
        process.arguments = arguments
        let stderrPipe = Pipe()
        process.standardOutput = FileHandle.nullDevice
        process.standardError = stderrPipe
        try process.run()
        let stderrData = stderrPipe.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        let stderr = String(decoding: stderrData, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        return (process.terminationStatus, stderr)
    }

    nonisolated private static func launchReplacementHelper(
        currentPID: pid_t,
        stagedApp: URL,
        targetApp: URL,
        stagingRoot: URL,
        launchAgentPlist: URL,
        launchAgentLabel: String
    ) throws {
        let script = """
        pid="$1"
        staged="$2"
        target="$3"
        staging_root="$4"
        plist="$5"
        label="$6"
        i=0
        while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 150 ]; do
          sleep 0.1
          i=$((i + 1))
        done
        backup="${target}.previous.$$"
        if ! mv "$target" "$backup"; then
          rm -rf "$staging_root"
          exit 1
        fi
        if mv "$staged" "$target"; then
          rm -rf "$backup"
        else
          mv "$backup" "$target"
          rm -rf "$staging_root"
          exit 1
        fi
        rm -rf "$staging_root"
        if [ -f "$plist" ]; then
          launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
          launchctl bootstrap "gui/$(id -u)" "$plist"
        else
          open "$target"
        fi
        """
        let process = Process()
        process.executableURL = URL(filePath: "/bin/sh")
        process.arguments = [
            "-c",
            script,
            "loom-updater",
            String(currentPID),
            stagedApp.path,
            targetApp.path,
            stagingRoot.path,
            launchAgentPlist.path,
            launchAgentLabel,
        ]
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        try process.run()
    }
}

private final class DownloadProgressDelegate: NSObject, URLSessionDownloadDelegate, Sendable {
    private let onProgress: @Sendable (Double) -> Void

    init(onProgress: @escaping @Sendable (Double) -> Void) {
        self.onProgress = onProgress
    }

    func urlSession(
        _ session: URLSession,
        downloadTask: URLSessionDownloadTask,
        didWriteData bytesWritten: Int64,
        totalBytesWritten: Int64,
        totalBytesExpectedToWrite: Int64
    ) {
        guard totalBytesExpectedToWrite > 0 else { return }
        onProgress(min(1.0, Double(totalBytesWritten) / Double(totalBytesExpectedToWrite)))
    }

    func urlSession(_ session: URLSession, downloadTask: URLSessionDownloadTask, didFinishDownloadingTo location: URL) {}
}
