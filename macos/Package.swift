// swift-tools-version: 6.2
// Loom.app: the menu bar panel and the main window, a client of the gateway's JSON (make package builds and
// bundles it with the gateway, Contents/Helpers/loom).
import PackageDescription

let package = Package(
    name: "Loom",
    defaultLocalization: "en",
    platforms: [.macOS(.v26)],
    targets: [
        // Localizable.xcstrings: the app's Chinese, keyed by the English in the code's L("…") (make strings).
        .executableTarget(name: "Loom", path: "Sources", resources: [.process("Localizable.xcstrings")]),
        // Fixtures are the gateway's answers (Go's TestAppFixtures writes them), which the tests read by path.
        .testTarget(name: "LoomTests", dependencies: ["Loom"], path: "Tests", exclude: ["Fixtures"]),
    ]
)
