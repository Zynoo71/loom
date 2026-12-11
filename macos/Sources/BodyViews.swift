import AppKit
import SwiftUI

enum BodyMode: Hashable { case preview, raw }

struct RecordedBody {
    static let limitBytes = 256 << 10 // Go's store.MaxBodyBytes

    static func isCut(_ raw: String) -> Bool { raw.utf8.count >= limitBytes }

    let title: String
    let raw: String?
    let isCut: Bool
    private let rawText: NSAttributedString
    private let previewText: NSAttributedString?

    init(title: String, raw: String?, preview: BodyPreview?) {
        self.title = title
        self.raw = raw
        isCut = raw.map(Self.isCut) ?? false
        rawText = BodyText.raw(pretty(raw))
        previewText = preview.map(BodyText.preview)
    }

    var hasPreview: Bool { previewText != nil }

    func text(_ mode: BodyMode) -> NSAttributedString { mode == .preview ? previewText ?? rawText : rawText }

    func note(_ mode: BodyMode) -> String {
        let isShownRawInstead = mode == .preview && !hasPreview && !(raw ?? "").isEmpty
        switch (isShownRawInstead, isCut) {
        case (true, true): return L("Cut at 256 KiB, shown as recorded")
        case (true, false): return L("No preview, shown as recorded")
        case (false, true): return L("Cut at 256 KiB")
        case (false, false): return ""
        }
    }
}

struct CallBodies {
    let request: RecordedBody
    let response: RecordedBody

    init(_ call: Call) {
        let proto = Proto(rawValue: call.from)
        func preview(_ raw: String?, _ read: (String, Proto) -> BodyPreview?) -> BodyPreview? {
            guard let raw, let proto else { return nil }
            return read(raw, proto)
        }
        request = RecordedBody(title: L("Request body"), raw: call.req_body, preview: preview(call.req_body, BodyPreview.request))
        response = RecordedBody(title: L("Response body"), raw: call.resp_body, preview: preview(call.resp_body, BodyPreview.response))
    }

    var hasPreview: Bool { request.hasPreview || response.hasPreview }

    func shownMode(_ picked: BodyMode) -> BodyMode { hasPreview ? picked : .raw }
}

struct BodyModePicker: View {
    let bodies: CallBodies
    @Binding var mode: BodyMode

    var body: some View {
        Seg(options: [(.preview, L("Preview")), (.raw, L("Raw"))],
            value: Binding(get: { bodies.shownMode(mode) }, set: { mode = $0 }),
            disabled: { $0 == .preview && !bodies.hasPreview })
    }
}

struct BodyBlock<Accessory: View>: View {
    let recorded: RecordedBody
    let mode: BodyMode
    var height: CGFloat = 260
    @ViewBuilder var accessory: Accessory

    var body: some View {
        HStack(alignment: .bottom, spacing: 10) {
            SectionTitle(text: recorded.title, note: recorded.note(mode))
            Spacer()
            accessory.padding(.vertical, -6)
            CopyButton { recorded.raw ?? "" }.disabled((recorded.raw ?? "").isEmpty).padding(.vertical, -6) // no taller than the title
        }
        TextBox(text: recorded.text(mode))
            .frame(height: height)
            .bg(Ink.well, in: .rect(cornerRadius: 9))
            .clipShape(.rect(cornerRadius: 9))
            .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Ink.line, lineWidth: 1))
    }
}

extension BodyBlock where Accessory == EmptyView {
    init(recorded: RecordedBody, mode: BodyMode, height: CGFloat = 260) {
        self.init(recorded: recorded, mode: mode, height: height) { EmptyView() }
    }
}

struct BodySheet: View {
    let title: String
    let bodies: CallBodies
    @Binding var mode: BodyMode

    var body: some View {
        SheetFrame(width: 1100, height: 760) {
            Text(title).lineLimit(1).truncationMode(.middle)
        } extra: {
            BodyModePicker(bodies: bodies, mode: $mode)
        } content: {
            HStack(alignment: .top, spacing: 16) {
                ForEach([bodies.request, bodies.response], id: \.title) { recorded in
                    VStack(alignment: .leading, spacing: 14) {
                        BodyBlock(recorded: recorded, mode: bodies.shownMode(mode), height: 650)
                    }
                }
            }
        } foot: {
            EmptyView()
        }
    }
}

enum BodyText {
    private static var proseFont: NSFont { GeistFont.nsUI(size: Type.rem(0.885)) }
    private static var codeFont: NSFont { GeistFont.nsMono(size: Type.rem(0.846)) }
    private static var labelFont: NSFont { GeistFont.nsMono(size: Type.rem(0.769)) }

    static func raw(_ text: String) -> NSAttributedString {
        NSAttributedString(string: text, attributes: [.font: codeFont, .foregroundColor: NSColor(Ink.fg)])
    }

    static func preview(_ preview: BodyPreview) -> NSAttributedString {
        let text = NSMutableAttributedString()
        let facts = [preview.toolCount > 0 ? L("Tools: \(preview.toolCount)") : nil, preview.finish.map { L("Finish: \($0)") }].compactMap { $0 }
        if !facts.isEmpty { text.append(line(facts.joined(separator: "  ·  "), font: labelFont, color: Ink.muted)) }
        for turn in preview.turns {
            text.append(line(turn.role.uppercased(), font: labelFont, color: Ink.muted, kern: 1.2, spaceBefore: text.length == 0 ? 0 : 14))
            for (index, part) in turn.parts.enumerated() { text.append(self.text(of: part, spaceBefore: index == 0 ? 2 : 8)) }
        }
        return text
    }

    private static func text(of part: BodyPreview.Part, spaceBefore: CGFloat) -> NSAttributedString {
        switch part {
        case .text(let prose): line(prose, font: proseFont, color: Ink.fg, spaceBefore: spaceBefore)
        case .reasoning(let thought): line(thought, font: proseFont, color: Ink.faint, indent: 10, spaceBefore: spaceBefore)
        case .toolCall(let name, let arguments):
            [line("→ " + name, font: codeFont, color: Ink.data, spaceBefore: spaceBefore),
             line(arguments, font: codeFont, color: Ink.fgSecondary, indent: 14)].joined
        case .toolResult(let result): line(result, font: codeFont, color: Ink.fgSecondary, spaceBefore: spaceBefore)
        case .placeholder(let kind): line("[\(kind)]", font: codeFont, color: Ink.faint, spaceBefore: spaceBefore)
        }
    }

    private static func line(_ string: String, font: NSFont, color: Color, kern: CGFloat = 0, indent: CGFloat = 0,
                             spaceBefore: CGFloat = 0) -> NSAttributedString {
        let paragraph = NSMutableParagraphStyle()
        paragraph.lineSpacing = 2
        paragraph.paragraphSpacingBefore = spaceBefore
        paragraph.firstLineHeadIndent = indent
        paragraph.headIndent = indent
        return NSAttributedString(string: string + "\n", attributes: [
            .font: font, .foregroundColor: NSColor(color), .kern: kern, .paragraphStyle: paragraph,
        ])
    }
}

private extension Array where Element == NSAttributedString {
    var joined: NSAttributedString {
        reduce(into: NSMutableAttributedString()) { $0.append($1) }
    }
}
