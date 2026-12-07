import Foundation
import Testing
@testable import Loom

@Test func semanticVersionParsingAndOrder() {
    #expect(SemanticVersion("0.1.0") == SemanticVersion("v0.1.0"))
    #expect(SemanticVersion("0.1.0")! < SemanticVersion("0.1.1")!)
    #expect(SemanticVersion("0.1.9")! < SemanticVersion("0.2.0")!)
    #expect(SemanticVersion("0.9.9")! < SemanticVersion("1.0.0")!)
    #expect(SemanticVersion("0.2.0-beta.1")! < SemanticVersion("0.2.0-beta.2")!)
    #expect(SemanticVersion("0.2.0-beta.2")! < SemanticVersion("0.2.0-beta.10")!)
    #expect(SemanticVersion("0.2.0-rc.1")! < SemanticVersion("0.2.0")!)
    #expect(SemanticVersion("0.2.0+build.42") == SemanticVersion("0.2.0"))
    #expect(SemanticVersion("dev") == nil)
    #expect(SemanticVersion("0.1") == nil)
    #expect(SemanticVersion("0.1.0-") == nil)
}

@Test func developmentBuildDetection() {
    #expect(SemanticVersion.isDevelopmentBuild("dev"))
    #expect(SemanticVersion.isDevelopmentBuild("d3c52a3"))
    #expect(SemanticVersion.isDevelopmentBuild("0.1.0-dirty"))
    #expect(SemanticVersion.isDevelopmentBuild("0.1.0-12-gd3c52a3"))
    #expect(!SemanticVersion.isDevelopmentBuild("0.1.0"))
    #expect(!SemanticVersion.isDevelopmentBuild("v1.2.3"))
}

@Test func releaseManifestValidationAndOSCheck() {
    let validHash = String(repeating: "a", count: 64)
    let valid = ReleaseManifest(
        version: "0.2.0",
        published_at: "2026-12-07T12:00:00Z",
        min_macos: "26.0",
        url: "https://github.com/Zynoo71/loom/releases/download/v0.2.0/Loom-0.2.0-arm64.zip",
        sha256: validHash,
        notes: "Auto updates",
        release_url: "https://github.com/Zynoo71/loom/releases/tag/v0.2.0"
    )
    #expect(valid.isValid())
    #expect(Updater.isNewer(valid, than: "0.1.0"))
    #expect(!Updater.isNewer(valid, than: "0.2.0"))
    #expect(!Updater.isNewer(valid, than: "0.3.0"))

    let insecure = ReleaseManifest(
        version: "0.2.0", published_at: nil, min_macos: nil,
        url: "http://127.0.0.1:9999/Loom.zip", sha256: validHash, notes: nil, release_url: nil
    )
    #expect(!insecure.isValid())
    #expect(insecure.isValid(allowLocalHTTP: true))

    let badHash = ReleaseManifest(
        version: "0.2.0", published_at: nil, min_macos: nil,
        url: "https://example.com/Loom.zip", sha256: "not-a-sha256", notes: nil, release_url: nil
    )
    #expect(!badHash.isValid())

    let macOS26 = OperatingSystemVersion(majorVersion: 26, minorVersion: 0, patchVersion: 0)
    let macOS25 = OperatingSystemVersion(majorVersion: 25, minorVersion: 4, patchVersion: 0)
    #expect(valid.supportsOS(macOS26))
    #expect(!valid.supportsOS(macOS25))
}

@Test func fileSHA256MatchesDataDigest() throws {
    let payload = Data("loom-update-payload".utf8)
    let tempFile = FileManager.default.temporaryDirectory.appending(path: "loom-sha-\(UUID().uuidString)")
    defer { try? FileManager.default.removeItem(at: tempFile) }
    try payload.write(to: tempFile)
    #expect(try Updater.sha256Hex(ofFileAt: tempFile) == Updater.sha256Hex(of: payload))
}
