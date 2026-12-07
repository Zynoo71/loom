import AppKit
import CryptoKit
import SwiftUI

/// The brand logos are bundled from internal/logos into Contents/Resources/logos. They come from LobeHub Icons (MIT,
/// internal/logos/LICENSE); the marks belong to their owners.
enum Logos {
    /// Each logo's name as the icon picker shows it.
    static let names: [String: String] = [
        "anthropic": "Anthropic", "antigravity": "Antigravity", "azure": "Azure", "claude": "Claude", "claudecode": "Claude Code",
        "cloudflare": "Cloudflare", "codex": "Codex", "cohere": "Cohere", "deepseek": "DeepSeek", "doubao": "Doubao", "flux": "FLUX", "gemini": "Gemini",
        "gemma": "Gemma", "google": "Google", "grok": "Grok", "groq": "Groq", "hailuo": "Hailuo", "hunyuan": "Hunyuan", "ibm": "IBM",
        "jimeng": "Jimeng", "kimi": "Kimi", "kling": "Kling", "meta": "Meta", "microsoft": "Microsoft", "midjourney": "Midjourney",
        "minimax": "MiniMax", "mistral": "Mistral", "moonshot": "Moonshot", "nova": "Amazon Nova", "nvidia": "NVIDIA",
        "ollama": "Ollama", "omp": "Oh My Pi", "openai": "OpenAI", "openrouter": "OpenRouter", "perplexity": "Perplexity", "pi": "Pi",
        "qwen": "Qwen", "siliconcloud": "SiliconCloud", "stability": "Stability AI", "stepfun": "StepFun", "typesafe": "TypeSafe", "vidu": "Vidu",
        "volcengine": "Volcengine", "wenxin": "ERNIE", "zhipu": "Zhipu",
    ]
    /// App icons with a background of their own, which fill their tile.
    static let tile: Set = ["claudecode", "codex", "omp"]

    /// For a provider the gateway knows no vendor of (a relay, a host of its own), by the brand its id or name says,
    /// else its base URLs do; and for one no longer configured, by its id. The vendors Loom has presets for the
    /// gateway knows itself, by their preset or host (Provider.logo).
    static let providerRules = Rules(
        [("azure", #"azure"#), ("deepseek", #"deepseek"#), ("openrouter", #"openrouter"#), ("jimeng", #"dreamina|jimeng"#),
         ("volcengine", #"\bark\b|volcengine"#), ("kimi", #"moonshot|kimi"#), ("qwen", #"qwen"#), ("ollama", #"ollama"#),
         ("anthropic", #"anthropic"#), ("gemini", #"gemini"#), ("zhipu", #"zhipu"#), ("minimax", #"minimax"#), ("siliconcloud", #"silicon"#),
         ("grok", #"\bxai\b"#), ("mistral", #"mistral"#), ("groq", #"groq"#), ("hunyuan", #"hunyuan|tencent"#), ("stepfun", #"stepfun"#),
         ("wenxin", #"qianfan|baidu"#), ("nvidia", #"nvidia"#), ("perplexity", #"perplexity"#), ("cohere", #"cohere"#),
         ("cloudflare", #"cloudflare"#), ("typesafe", #"typesafe"#), ("openai", #"^openai\b"#)])

    /// A model is known by its family's name, vendor/ prefixes included, as relays write them: the common ones on
    /// OpenRouter and the Chinese vendors.
    static let modelRules = Rules(
        [("claude", #"claude"#), ("gemini", #"gemini"#), ("gemma", #"gemma"#), ("google", #"imagen|(^|\/)veo|lyria"#),
         ("grok", #"grok"#), ("kimi", #"kimi|moonshot"#), ("zhipu", #"glm|cogview|cogvideo"#), ("deepseek", #"deepseek"#),
         ("qwen", #"qwen|qwq|qvq"#), ("doubao", #"seedream|seedance|doubao|bytedance"#), ("minimax", #"minimax"#),
         ("hailuo", #"hailuo"#), ("hunyuan", #"hunyuan|tencent"#), ("mistral", #"mistral|mixtral|codestral|devstral|magistral"#),
         ("meta", #"llama|(^|\/)meta\/"#), ("nvidia", #"nemotron|nvidia"#), ("cohere", #"cohere|(^|\/)(command-|aya)"#),
         ("nova", #"amazon|(^|\/)nova-"#), ("perplexity", #"perplexity|(^|\/)sonar"#),
         ("stepfun", #"stepfun|(^|\/)step-?\d"#), ("ibm", #"granite|ibm"#), ("microsoft", #"microsoft|(^|\/)phi-?\d|wizardlm"#),
         ("wenxin", #"ernie|baidu"#), ("kling", #"(^|\/)(kling|kolors)"#), ("flux", #"flux"#), ("vidu", #"vidu"#), ("midjourney", #"midjourney"#),
         ("stability", #"stable-diffusion|stability|sdxl|(^|\/)sd3"#), ("cloudflare", #"(^|\/)clef"#), ("typesafe", #"(^|\/)jev"#),
         ("openai", #"(^|\/)(gpt|o\d|chatgpt|dall-e|sora|codex)"#)])

    static func match(_ rules: Rules, _ text: String) -> String? { rules.match(text) }

    /// The rules are compiled once and remember what they found for each text: the pages ask for the same model's
    /// logo on every redraw, and trying thirty patterns each time slowed them (a tenth of the Connect page's switch).
    final class Rules: @unchecked Sendable {
        let list: [(logo: String, pattern: Regex<AnyRegexOutput>)]
        private var logoByText: [String: String?] = [:]
        private let lock = NSLock()

        init(_ rules: [(String, String)]) { list = rules.map { logo, pattern in (logo, try! Regex(pattern)) } }

        func match(_ text: String) -> String? {
            lock.lock()
            defer { lock.unlock() }
            if let remembered = logoByText[text] { return remembered }
            let lowercased = text.lowercased()
            let logo = list.first { lowercased.contains($0.pattern) }?.logo
            logoByText[text] = logo
            return logo
        }
    }

    /// The base URLs are tried last: they can name another vendor (a relay's Anthropic base ends in /anthropic).
    static func provider(id: String, name: String? = nil, icon: String? = nil, logo: String? = nil, bases: [String] = []) -> String? {
        if let icon, !icon.isEmpty { return icon }
        if let logo, !logo.isEmpty { return logo }
        return match(providerRules, [id, name ?? ""].joined(separator: " "))
            ?? match(providerRules, bases.filter { $0.contains("://") }.sorted().joined(separator: " "))
    }

    static func provider(_ p: Provider) -> String? {
        provider(id: p.id, name: p.name, icon: p.icon, logo: p.logo, bases: Array((p.bases ?? [:]).values))
    }

    @MainActor static func model(_ model: String, provider: String) -> String? {
        match(modelRules, model) ?? Catalog.shared.logo(provider)
    }

    /// An image of the provider's own (an uploaded file or a URL), not a bundled logo.
    static func isImage(_ icon: String) -> Bool { icon.hasPrefix("icons/") || icon.hasPrefix("http://") || icon.hasPrefix("https://") }

    /// mono: the SVG draws in currentColor, so the logo takes the text colour.
    struct Image { let image: NSImage; let mono: Bool }

    @MainActor private static var cache: [String: Image] = [:]

    /// Draws every bundled logo once, at launch: the first drawing of an SVG parses it (about 1.5 ms each), and a
    /// menu or page showing a dozen for the first time would stall its opening on that.
    @MainActor static func warm() {
        guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 32, pixelsHigh: 32, bitsPerSample: 8, samplesPerPixel: 4,
                                         hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0) else { return }
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
        for name in names.keys { image(name)?.image.draw(in: NSRect(x: 0, y: 0, width: 16, height: 16)) }
        NSGraphicsContext.restoreGraphicsState()
    }

    @MainActor static func image(_ name: String) -> Image? {
        if let cached = cache[name] { return cached }
        guard let url = Bundle.main.url(forResource: name, withExtension: "svg", subdirectory: "logos"),
              let data = try? Data(contentsOf: url), let image = NSImage(data: data) else { return nil }
        image.size = NSSize(width: 24, height: 24) // the SVGs say 1em
        let logo = Image(image: image, mono: String(decoding: data, as: UTF8.self).contains("currentColor"))
        cache[name] = logo
        return logo
    }
}

enum Brand {
    /// The colour of the letter that stands for a name without a logo, the same for the same name.
    static func letter(_ name: String) -> Color {
        let colours: [UInt32] = [0x6366f1, 0x0ea5e9, 0x14b8a6, 0x22c55e, 0xf59e0b, 0xf43f5e, 0xa855f7, 0x64748b]
        var hash: UInt32 = 0
        for scalar in name.unicodeScalars { hash = hash &* 31 &+ scalar.value }
        let rgb = colours[Int(hash % UInt32(colours.count))]
        return Color(red: Double(rgb >> 16 & 0xff) / 255, green: Double(rgb >> 8 & 0xff) / 255, blue: Double(rgb & 0xff) / 255)
    }
}

/// The gateway names the program a call came from (store.Client): "loom" for Loom's own tests, "unknown" for calls
/// it cannot tell, else a known agent's logo.
struct ClientLogo: View {
    let name: String
    let logo: String?
    var size: CGFloat = 15

    var body: some View {
        switch logo {
        case "loom":
            let markSquare = size * 1.5 // the mark fills two thirds of its square
            Image(nsImage: Mark.image(points: markSquare)).resizable().renderingMode(.template).foregroundStyle(Ink.fg)
                .frame(width: markSquare, height: markSquare).frame(width: size, height: size)
        case "unknown":
            Image(systemName: "questionmark.circle").font(.system(size: size - 1)).foregroundStyle(Ink.muted).frame(width: size, height: size)
        default:
            Logo(icon: logo, title: name, size: size, bare: true)
        }
    }
}

/// The tile's colours are fixed, so glass behind them changes nothing.
struct Logo: View {
    let icon: String?
    let title: String
    var size: CGFloat = 28
    var bare = false // the icon alone, without the tile, as a list's small icon
    var ink = Ink.fg
    @State private var remoteImage: NSImage?
    @State private var hasFailedToLoad = false
    private static let glyphShareOfTile: CGFloat = 0.64

    var body: some View {
        let radius = size * 0.265
        Group {
            if let icon, Logos.isImage(icon), let url = imageURL(icon) {
                Group {
                    if let image = remoteImage ?? IconCache.cached(url) {
                        if bare {
                            SwiftUI.Image(nsImage: image).resizable().interpolation(.high).scaledToFit().clipShape(.rect(cornerRadius: size * 0.22))
                        } else {
                            // On a tile as the bundled logos are, whatever the image's own shape (a circle, a square to the edge).
                            ZStack {
                                RoundedRectangle(cornerRadius: radius).fill(Ink.tile)
                                RoundedRectangle(cornerRadius: radius).strokeBorder(Ink.fg.opacity(0.08), lineWidth: 0.5)
                                SwiftUI.Image(nsImage: image).resizable().interpolation(.high).scaledToFit()
                                    .clipShape(.rect(cornerRadius: size * 0.12)).frame(width: size * Self.glyphShareOfTile, height: size * Self.glyphShareOfTile)
                            }
                        }
                    } else if hasFailedToLoad {
                        letter
                    } else {
                        Color.clear
                    }
                }
                .task(id: url) {
                    remoteImage = await IconCache.load(url)
                    hasFailedToLoad = remoteImage == nil
                }
            } else if let icon, let logo = Logos.image(icon) {
                if Logos.tile.contains(icon) {
                    SwiftUI.Image(nsImage: logo.image).resizable().interpolation(.high).clipShape(.rect(cornerRadius: bare ? size * 0.22 : radius))
                        .overlay { if !bare { RoundedRectangle(cornerRadius: radius).strokeBorder(Ink.line, lineWidth: 0.5) } }
                } else if bare {
                    SwiftUI.Image(nsImage: logo.image).resizable().renderingMode(logo.mono ? .template : .original).foregroundStyle(ink)
                } else {
                    ZStack {
                        RoundedRectangle(cornerRadius: radius).fill(Ink.tile)
                        RoundedRectangle(cornerRadius: radius).strokeBorder(Ink.fg.opacity(0.08), lineWidth: 0.5)
                        SwiftUI.Image(nsImage: logo.image).resizable().renderingMode(logo.mono ? .template : .original)
                            .foregroundStyle(Ink.fg).frame(width: size * Self.glyphShareOfTile, height: size * Self.glyphShareOfTile)
                    }
                }
            } else {
                letter
            }
        }
        .frame(width: size, height: size)
    }

    private var letter: some View {
        let colour = Brand.letter(title), radius = bare ? size * 0.25 : size * 0.265
        return ZStack {
            RoundedRectangle(cornerRadius: radius).fill(bare ? colour : colour.opacity(0.13))
            if !bare { RoundedRectangle(cornerRadius: radius).strokeBorder(colour.opacity(0.25), lineWidth: 0.5) }
            Text(String(title.trimmingCharacters(in: .whitespaces).first ?? "?").uppercased())
                .font(.ui(bare ? size / 22 : size / 30, .semibold))
                .foregroundStyle(bare ? .white : colour)
        }
    }

    @MainActor private func imageURL(_ icon: String) -> URL? {
        guard icon.hasPrefix("icons/") else { return URL(string: icon) }
        return Gateway.shared.base.appending(path: "config/icons/" + icon.dropFirst("icons/".count))
    }
}

/// The providers' own images are kept in memory and on disk in ~/Library/Caches, and never fetched again: uploaded
/// files are named by their content and never change, and an image at a URL changes only when the provider's icon
/// names another URL.
@MainActor enum IconCache {
    private static var images: [URL: NSImage] = [:]
    private static var fetchByURL: [URL: Task<NSImage?, Never>] = [:]
    private static let directory = URL.cachesDirectory.appending(path: (Bundle.main.bundleIdentifier ?? "io.github.zynoo71.loom") + "/icons")

    static func cached(_ url: URL) -> NSImage? {
        if let image = images[url] { return image }
        guard let data = try? Data(contentsOf: cacheFile(for: url)), let image = NSImage(data: data) else { return nil }
        images[url] = image
        return image
    }

    /// Views asking for the same image together share the one request.
    static func load(_ url: URL) async -> NSImage? {
        if let image = cached(url) { return image }
        if let fetchUnderWay = fetchByURL[url] { return await fetchUnderWay.value }
        let fetch = Task { () -> NSImage? in
            guard let (data, response) = try? await URLSession.shared.data(from: url),
                  (response as? HTTPURLResponse)?.statusCode == 200, let image = NSImage(data: data) else { return nil }
            try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            try? data.write(to: cacheFile(for: url))
            images[url] = image
            return image
        }
        fetchByURL[url] = fetch
        let image = await fetch.value
        fetchByURL[url] = nil
        return image
    }

    private static func cacheFile(for url: URL) -> URL {
        directory.appending(path: SHA256.hash(data: Data(url.absoluteString.utf8)).map { String(format: "%02x", $0) }.joined())
    }
}

struct BrandMark: View {
    var size: CGFloat = 26
    var live = false // the light runs along it while requests pass (Store.glow)

    var body: some View {
        let glow = live ? Store.shared.glow : nil
        SwiftUI.Image(nsImage: Mark.image(points: size, lit: glow.map { Mark.lit(seconds: $0.seconds, dim: $0.dim) }))
            .renderingMode(.template)
            .foregroundStyle(Ink.fg)
            .frame(width: size, height: size)
    }
}
