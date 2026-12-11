import AppKit
@preconcurrency import CoreText
import SwiftUI

struct Hex: ExpressibleByIntegerLiteral {
    let rgb: UInt32
    let alpha: Double

    init(_ rgb: UInt32, _ alpha: Double = 1) { self.rgb = rgb; self.alpha = alpha }
    init(integerLiteral rgb: UInt32) { self.init(rgb) }

    var ns: NSColor {
        NSColor(srgbRed: CGFloat(rgb >> 16 & 0xff) / 255, green: CGFloat(rgb >> 8 & 0xff) / 255, blue: CGFloat(rgb & 0xff) / 255, alpha: alpha)
    }
}

/// A palette names its colours by their role, not their hue: the views ask Ink for a role, and another look is
/// another Theme in Themes.swift, nothing more.
struct Palette {
    var groundTop: Hex // the ground of the window, the sidebar and the page is a gradient
    var groundBottom: Hex // the same as groundTop for a plain one
    var page: Hex     // laid over the ground under a page's content, beside the sidebar
    var well: Hex     // a group set apart on the ground
    var card: Hex     // what floats: a tip, a popover's body
    var tile: Hex     // a small filled square: an icon's, a key's
    var control: Hex  // a field's, a menu button's face
    var hover: Hex    // laid over a row the pointer is on
    var press: Hex    // laid over a row being pressed
    var line: Hex     // a divider
    var faintLine: Hex // between rows
    var edge: Hex     // a control's or a floating card's hairline
    // Text, from the most to the least said.
    var fg: Hex
    var onFg: Hex     // ink on a fill of fg: the picked segment's label, a gauge's pace dot
    var fgSecondary: Hex
    var muted: Hex
    var faint: Hex
    var tint: Hex     // the frame's: controls, selection, the sidebar. Mirror it in Assets.xcassets' AccentColor.
    var data: Hex     // the data's: the curves, the share bars, what lights up
    var dataSecondary: Hex // input tokens
    var dataSoft: Hex // under the data: a curve's fill
    var blank: Hex    // a mark with no data: a heat-map hour with no calls
    var ok: Hex
    var okSoft: Hex
    var bad: Hex
    var badSoft: Hex
    var warn: Hex
    var warnSoft: Hex
    var codeHeader: Hex
    var codeCanvas: Hex
    var codeKeyword: Hex
    var codeSymbol: Hex
    var codeParameter: Hex
    var codeString: Hex
    var codeComment: Hex
}

struct Theme {
    let name: String
    let light: Palette
    let dark: Palette

    static let current = loom
}

enum Ink {
    private static func role(_ role: KeyPath<Palette, Hex>) -> Color {
        let theme = Theme.current
        return Color(nsColor: NSColor(name: nil) { appearance in
            let palette = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? theme.dark : theme.light
            return palette[keyPath: role].ns
        })
    }

    static let bg = Color(nsColor: .windowBackgroundColor)
    static var ground: LinearGradient {
        LinearGradient(colors: [role(\.groundTop), role(\.groundBottom)], startPoint: .top, endPoint: .bottom)
    }
    static let well = role(\.well)
    static let card = role(\.card)
    static let tile = role(\.tile)
    static let control = role(\.control)
    static let hover = role(\.hover)
    static let press = role(\.press)
    static let line = role(\.line)
    static let faintLine = role(\.faintLine)
    static let edge = role(\.edge)
    static let page = role(\.page)
    static let fg = role(\.fg)
    static let onFg = role(\.onFg)
    static let fgSecondary = role(\.fgSecondary)
    static let muted = role(\.muted)
    static let faint = role(\.faint)
    static let tint = role(\.tint)
    static let data = role(\.data)
    static let dataSecondary = role(\.dataSecondary)
    static let dataSoft = role(\.dataSoft)
    static let blank = role(\.blank)
    static let ok = role(\.ok)
    static let okSoft = role(\.okSoft)
    static let bad = role(\.bad)
    static let badSoft = role(\.badSoft)
    static let warn = role(\.warn)
    static let warnSoft = role(\.warnSoft)
    static let codeHeader = role(\.codeHeader)
    static let codeCanvas = role(\.codeCanvas)
    static let codeKeyword = role(\.codeKeyword)
    static let codeSymbol = role(\.codeSymbol)
    static let codeParameter = role(\.codeParameter)
    static let codeString = role(\.codeString)
    static let codeComment = role(\.codeComment)
}

enum Type {
    static let base: CGFloat = 13
    static func rem(_ rems: CGFloat) -> CGFloat { (base * rems).rounded(toPlaces: 2) }
}

extension CGFloat {
    func rounded(toPlaces places: Int) -> CGFloat {
        let scale = pow(10, CGFloat(places))
        return (self * scale).rounded() / scale
    }
}

enum GeistFont {
    private static let lock = NSLock()
    nonisolated(unsafe) private static var cache: [String: NSFont] = [:]
    nonisolated(unsafe) private static var fontBuffers: [CFData] = []

    nonisolated(unsafe) private static let descriptors: [String: CTFontDescriptor] = {
        var fontDirectories: [URL] = []
        if let resourceURL = Bundle.main.resourceURL {
            fontDirectories.append(resourceURL.appending(path: "fonts"))
        }
        let sourceFontsDirectory = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appending(path: "Resources/Fonts")
        fontDirectories.append(sourceFontsDirectory)

        var seen = Set<String>()
        var buffers: [CFData] = []
        var descriptorsByPostScriptName: [String: CTFontDescriptor] = [:]
        for directory in fontDirectories {
            guard let found = try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)
                .filter({ $0.pathExtension.lowercased() == "ttf" }) else { continue }
            for url in found where seen.insert(url.lastPathComponent).inserted {
                guard let data = try? Data(contentsOf: url) else { continue }
                let fontBuffer = data as CFData
                let fontDescriptors = CTFontManagerCreateFontDescriptorsFromData(fontBuffer)
                let count = CFArrayGetCount(fontDescriptors)
                guard count > 0 else { continue }
                buffers.append(fontBuffer)
                for index in 0..<count {
                    let descriptor = unsafeBitCast(CFArrayGetValueAtIndex(fontDescriptors, index), to: CTFontDescriptor.self)
                    if let postScriptName = CTFontDescriptorCopyAttribute(descriptor, kCTFontNameAttribute) as? String {
                        descriptorsByPostScriptName[postScriptName] = descriptor
                    }
                }
            }
        }
        fontBuffers = buffers
        return descriptorsByPostScriptName
    }()

    static func register() { _ = descriptors }

    private static func pair(for weight: Font.Weight, size: CGFloat) -> (latin: String, cjk: String) {
        switch weight {
        case .ultraLight, .thin, .light:
            ("Geist-Light", "PingFangSC-Light")
        case .bold, .heavy, .black:
            ("Geist-SemiBold", "PingFangSC-Medium")
        case .semibold:
            ("Geist-Medium", size >= 16 ? "PingFangSC-Regular" : "PingFangSC-Medium")
        case .medium:
            ("Geist-Medium", "PingFangSC-Regular")
        default:
            ("Geist-Regular", size >= 18 ? "PingFangSC-Light" : "PingFangSC-Regular")
        }
    }

    private static func hasUsableGlyphs(_ font: NSFont) -> Bool {
        var latinCapitalA: UniChar = 0x0041
        var glyph: CGGlyph = 0
        return CTFontGetGlyphsForCharacters(font as CTFont, &latinCapitalA, &glyph, 1) && glyph != 0
    }

    private static func cachedFont(latin: String, cjk: String, size: CGFloat, tabular: Bool) -> NSFont? {
        guard let baseDescriptor = descriptors[latin] else { return nil }
        let key = "\(latin)|\(cjk)|\(size)|\(tabular ? 1 : 0)"
        lock.lock()
        if let cached = cache[key] {
            lock.unlock()
            return cached
        }
        lock.unlock()

        let baseFont = CTFontCreateWithFontDescriptor(baseDescriptor, size, nil)
        let cjkDescriptor = CTFontDescriptorCreateWithNameAndSize(cjk as CFString, size)
        var attributes: [CFString: Any] = [
            kCTFontCascadeListAttribute: [cjkDescriptor],
        ]
        if tabular {
            attributes[kCTFontFeatureSettingsAttribute] = [[
                kCTFontFeatureTypeIdentifierKey: kNumberSpacingType,
                kCTFontFeatureSelectorIdentifierKey: kMonospacedNumbersSelector,
            ]]
        }
        let extra = CTFontDescriptorCreateWithAttributes(attributes as CFDictionary)
        let font = CTFontCreateCopyWithAttributes(baseFont, size, nil, extra) as NSFont
        guard hasUsableGlyphs(font) else { return nil }

        lock.lock()
        cache[key] = font
        lock.unlock()
        return font
    }

    static func ui(size: CGFloat, weight: Font.Weight = .regular) -> Font {
        let fontNames = pair(for: weight, size: size)
        guard let font = cachedFont(latin: fontNames.latin, cjk: fontNames.cjk, size: size, tabular: true) else {
            return .system(size: size, weight: weight)
        }
        return Font(font)
    }

    static func display(_ size: CGFloat) -> Font {
        ui(size: size, weight: .light)
    }

    static func mono(size: CGFloat, weight: Font.Weight = .regular) -> Font {
        let latin = switch weight {
        case .semibold, .bold, .heavy, .black: "GeistMono-SemiBold"
        case .medium: "GeistMono-Medium"
        default: "GeistMono-Regular"
        }
        guard let font = cachedFont(latin: latin, cjk: "PingFangSC-Regular", size: size, tabular: true) else {
            return .system(size: size, weight: weight, design: .monospaced)
        }
        return Font(font)
    }

    static func nsUI(size: CGFloat, weight: Font.Weight = .regular) -> NSFont {
        let fontNames = pair(for: weight, size: size)
        return cachedFont(latin: fontNames.latin, cjk: fontNames.cjk, size: size, tabular: true) ?? .systemFont(ofSize: size)
    }

    static func nsMono(size: CGFloat) -> NSFont {
        cachedFont(latin: "GeistMono-Regular", cjk: "PingFangSC-Regular", size: size, tabular: true)
            ?? .monospacedSystemFont(ofSize: size, weight: .regular)
    }
}

extension Font {
    static func ui(_ rem: CGFloat = 1, _ weight: Font.Weight = .regular) -> Font {
        GeistFont.ui(size: Type.rem(rem), weight: weight)
    }

    static func code(_ rem: CGFloat = 0.885, _ weight: Font.Weight = .regular) -> Font {
        GeistFont.mono(size: Type.rem(rem), weight: weight)
    }
}

enum Appearance: String, CaseIterable {
    case auto, light, dark

    @MainActor static var current: Appearance {
        get { Appearance(rawValue: UserDefaults.standard.string(forKey: "theme") ?? "") ?? .auto }
        set {
            UserDefaults.standard.set(newValue.rawValue, forKey: "theme")
            apply()
        }
    }

    @MainActor static func apply() {
        switch current {
        case .auto: NSApp.appearance = nil
        case .light: NSApp.appearance = NSAppearance(named: .aqua)
        case .dark: NSApp.appearance = NSAppearance(named: .darkAqua)
        }
    }
}

enum GlassSurface {
    static let panelOpacity = 0.45
}
