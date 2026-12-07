import Foundation
import Observation
import os

enum AppLanguage: String, CaseIterable, Sendable {
    case auto, en, zh // auto: the Mac's, among the languages Loom has

    var label: String {
        switch self {
        case .auto: L("Auto")
        case .en: "English"
        case .zh: "简体中文"
        }
    }
}

/// The language picked in Settings, observable for views to follow at once and behind a lock for formatters off the
/// main actor to read. The text itself is in Localizable.xcstrings, keyed by the English; L looks it up.
final class L10n: Observable, Sendable {
    static let shared = L10n()

    /// Sets the language for a test's task, without UserDefaults or racing the tests run beside it.
    @TaskLocal static var testOverride: AppLanguage?

    private let registrar = ObservationRegistrar()
    private let pickedLanguage: OSAllocatedUnfairLock<AppLanguage>

    private init() {
        pickedLanguage = OSAllocatedUnfairLock(initialState: AppLanguage(rawValue: UserDefaults.standard.string(forKey: "lang") ?? "") ?? .auto)
    }

    var language: AppLanguage {
        get {
            registrar.access(self, keyPath: \.language)
            return pickedLanguage.withLock { $0 }
        }
        set {
            let hasChanged = pickedLanguage.withLock { current in
                defer { current = newValue }
                return current != newValue
            }
            guard hasChanged else { return }
            registrar.withMutation(of: self, keyPath: \.language) {}
            UserDefaults.standard.set(newValue.rawValue, forKey: "lang")
        }
    }

    /// Only the packaged app's Info.plist lists zh-Hans, so under Auto swift run and swift test stay in English on any
    /// Mac.
    static var isZh: Bool {
        switch testOverride ?? shared.language {
        case .zh: true
        case .en: false
        case .auto: Bundle.main.preferredLocalizations.first?.hasPrefix("zh") == true
        }
    }

    static var locale: Locale {
        Locale(identifier: (isZh ? "zh-Hans_" : "en_") + (Locale.current.region?.identifier ?? "US"))
    }

    /// The catalog's Chinese is in SwiftPM's resource bundle: in Contents/Resources once packaged and beside the
    /// binary when swift builds it; the tests find it through Bundle.module.
    static let zh: Bundle = {
        let resources = Bundle.main.url(forResource: "Loom_Loom", withExtension: "bundle").flatMap(Bundle.init(url:)) ?? .module
        return resources.path(forResource: "zh-Hans", ofType: "lproj").flatMap(Bundle.init(path:)) ?? resources
    }()
}

/// English is the key itself: Bundle.main has no strings, so the lookup falls back to it, whatever the Mac's own
/// language.
func L(_ english: String.LocalizationValue) -> String {
    String(localized: english, bundle: L10n.isZh ? L10n.zh : .main)
}
