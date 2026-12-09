import AppKit
import SwiftUI


enum PillState { case ok, warn, bad, idle }

extension PillState {
    var color: Color {
        switch self {
        case .ok: Ink.ok
        case .warn: Ink.warn
        case .bad: Ink.bad
        case .idle: Ink.fgSecondary
        }
    }

    var soft: Color {
        switch self {
        case .ok: Ink.okSoft
        case .warn: Ink.warnSoft
        case .bad: Ink.badSoft
        case .idle: Ink.well
        }
    }
}

struct Pill: View {
    let state: PillState
    let label: String
    var tip = ""

    var body: some View {
        let quiet = state == .ok || state == .idle
        HStack(spacing: 6) {
            Circle().fill(state.color).frame(width: 6, height: 6)
            Text(label).lineLimit(1).foregroundStyle(quiet ? Ink.fgSecondary : state.color)
        }
        .font(.ui(0.846, .medium))
        .padding(.leading, 8).padding(.trailing, 9)
        .frame(height: 22)
        .bg(quiet ? Color.clear : state.soft, in: .capsule)
        .help(tip)
    }
}

struct Tag: View {
    let text: String
    var accent = false
    var faint = false

    var body: some View {
        Text(text).font(.ui(0.808, .medium)).lineLimit(1)
            .foregroundStyle(accent ? Ink.tint : faint ? Ink.muted : Ink.fgSecondary)
            .padding(.horizontal, 7).frame(height: 19)
            .bg(accent ? Ink.tint.opacity(0.12) : Ink.well, in: .rect(cornerRadius: 5))
            .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(accent ? .clear : Ink.line, lineWidth: 0.5))
    }
}

extension View {
    func rolls<V: Equatable>(_ value: V) -> some View {
        modifier(RollingFigure(value: value))
    }

    func card(padding: CGFloat = 0) -> some View {
        self.padding(padding).well()
    }

    func well() -> some View {
        modifier(WellSurface())
    }

    func wellClip() -> some View {
        modifier(WellClip())
    }

    nonisolated func bg(_ style: some ShapeStyle, in shape: some Shape = Rectangle(), shadow: Shadow...) -> some View {
        background {
            if shadow.isEmpty {
                shape.fill(style)
            } else {
                ZStack {
                    ForEach(shadow.indices, id: \.self) { index in
                        shape.fill(style).shadow(color: shadow[index].color, radius: shadow[index].radius, y: shadow[index].y)
                    }
                }
            }
        }
    }

    func hoverFill(_ color: Color = Ink.well, radius: CGFloat = 0) -> some View { modifier(HoverFill(color: color, radius: radius)) }

    func rows<ID: Hashable>(_ map: RowMap<ID>, fill: Color = Ink.well, tap: @escaping (ID) -> Void) -> some View {
        modifier(Rows(map: map, fill: fill, tap: tap))
    }
}

struct Shadow {
    let color: Color
    let radius: CGFloat
    var y: CGFloat = 0
}

private let wellCornerRadius: CGFloat = 10

private struct WellClip: ViewModifier {
    func body(content: Content) -> some View {
        content.clipShape(.rect(cornerRadius: wellCornerRadius))
    }
}

private struct WellSurface: ViewModifier {

    func body(content: Content) -> some View {
        let cornerRadius = wellCornerRadius
        content
            .clipShape(.rect(cornerRadius: cornerRadius))
            .bg(Ink.well.opacity(0.55), in: .rect(cornerRadius: cornerRadius))
            .overlay(RoundedRectangle(cornerRadius: cornerRadius).strokeBorder(Ink.line, lineWidth: 1))
    }
}

struct RowMap<ID: Hashable> {
    private var rowTops: [CGFloat] = []
    private var rows: [(id: ID?, height: CGFloat)] = []
    private(set) var height: CGFloat = 0

    mutating func add(_ id: ID?, height: CGFloat) {
        rowTops.append(self.height)
        rows.append((id, height))
        self.height += height
    }

    func row(at y: CGFloat) -> ID? {
        guard y >= 0, y < height else { return nil }
        var lowest = 0, highest = rowTops.count - 1
        while lowest < highest {
            let middle = (lowest + highest + 1) / 2
            if rowTops[middle] <= y { lowest = middle } else { highest = middle - 1 }
        }
        return rows[lowest].id
    }

    func frame(of id: ID) -> (top: CGFloat, height: CGFloat)? {
        rows.firstIndex { $0.id == id }.map { (rowTops[$0], rows[$0].height) }
    }
}

struct Rows<ID: Hashable>: ViewModifier {
    let map: RowMap<ID>
    let fill: Color
    let tap: (ID) -> Void
    @State private var hoveredRow: ID?

    func body(content: Content) -> some View {
        content
            .background(alignment: .topLeading) {
                ZStack(alignment: .topLeading) {
                    if let hoveredRow, let rowFrame = map.frame(of: hoveredRow) {
                        fill.frame(height: rowFrame.height).offset(y: rowFrame.top).id(hoveredRow).transition(.opacity)
                    }
                }
                .animation(.easeOut(duration: 0.12), value: hoveredRow)
            }
            .contentShape(.rect)
            .onContinuousHover { phase in
                if case .active(let pointer) = phase { hoveredRow = map.row(at: pointer.y) } else { hoveredRow = nil }
            }
            .onTapGesture { click in if let id = map.row(at: click.y) { tap(id) } }
    }
}

struct HoverFill: ViewModifier {
    let color: Color
    let radius: CGFloat
    @State private var isHovered = false

    func body(content: Content) -> some View {
        content
            .bg(isHovered ? color : .clear, in: .rect(cornerRadius: radius))
            .contentShape(.rect)
            .onHover { hovering in withAnimation(.easeOut(duration: 0.12)) { isHovered = hovering } }
    }
}

struct RowDivider: View {
    var inset: CGFloat = 0
    var body: some View { Rectangle().fill(Ink.faintLine).frame(height: 1).padding(.leading, inset) }
}

struct Seg<V: Hashable>: View {
    private static var glideResponseSeconds: Double { 0.24 }
    private static var glideDamping: Double { 0.86 }

    let options: [(V, String)]
    @Binding var value: V
    var disabled: (V) -> Bool = { _ in false }
    @State private var valueGlidingTo: V?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var isMotionAllowed: Bool { Store.shared.motion && !reduceMotion }

    var body: some View {
        let activeText = Ink.onFg
        let shownValue = valueGlidingTo ?? value
        HStack(spacing: 2) {
            ForEach(options, id: \.0) { option, label in
                let isActive = option == shownValue
                let isDisabled = disabled(option)
                Button {
                    if !isDisabled && option != shownValue {
                        valueGlidingTo = option
                        onceTheGlideHasStarted {
                            value = option
                            valueGlidingTo = nil
                        }
                    }
                } label: {
                    Text(label)
                        .font(.ui(0.846, .medium))
                        .foregroundStyle(isDisabled ? Ink.faint : isActive ? activeText : Ink.muted)
                        .padding(.horizontal, 10)
                        .frame(height: 22)
                        .contentShape(.capsule)
                        .anchorPreference(key: ActiveSegmentAnchorKey.self, value: .bounds) { bounds in
                            isActive ? bounds : nil
                        }
                }
                .buttonStyle(.plain)
                .disabled(isDisabled)
            }
        }
        .backgroundPreferenceValue(ActiveSegmentAnchorKey.self) { anchor in
            GeometryReader { proxy in
                if let anchor {
                    let rect = proxy[anchor]
                    GlidingPill(
                        frame: rect, cornerRadius: rect.height / 2, fill: Ink.fg, selection: AnyHashable(shownValue),
                        glide: isMotionAllowed ? .init(responseSeconds: Self.glideResponseSeconds, damping: Self.glideDamping) : nil
                    )
                }
            }
            .allowsHitTesting(false)
        }
        .padding(2.5)
        .bg(Ink.well, in: .capsule)
        .overlay(Capsule().strokeBorder(Ink.line, lineWidth: 1))
        .fixedSize()
    }
}

private let timeForAGlideToStart = Duration.milliseconds(20)

@MainActor func onceTheGlideHasStarted(_ showTheSelection: @escaping @MainActor () -> Void) {
    Task {
        try? await Task.sleep(for: timeForAGlideToStart)
        showTheSelection()
    }
}

struct GlidingPill: NSViewRepresentable {
    struct Glide: Equatable { let responseSeconds, damping: Double }

    let frame: CGRect
    let cornerRadius: CGFloat
    let fill: Color
    let selection: AnyHashable
    let glide: Glide?

    func makeNSView(context: Context) -> PillView { PillView() }
    func updateNSView(_ pillView: PillView, context: Context) { pillView.show(self) }

    final class PillView: NSView {
        private let pill = CALayer()
        private var fill = Color.clear
        private var selectionAtItsFrame: AnyHashable?

        init() {
            super.init(frame: .zero)
            wantsLayer = true
            pill.cornerCurve = .continuous
            layer?.addSublayer(pill)
        }

        required init?(coder: NSCoder) { fatalError() }

        override var isFlipped: Bool { true }
        override func hitTest(_ point: NSPoint) -> NSView? { nil }
        override func viewDidChangeEffectiveAppearance() { paint() }

        func show(_ coming: GlidingPill) {
            fill = coming.fill
            paint()
            guard coming.frame != pill.frame || coming.cornerRadius != pill.cornerRadius else { return }
            let pillOnScreen = pill.presentation() ?? pill
            let (positionOnScreen, boundsOnScreen) = (pillOnScreen.position, pillOnScreen.bounds)
            let glidesToANewSelection = selectionAtItsFrame != nil && selectionAtItsFrame != coming.selection
            selectionAtItsFrame = coming.selection
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            pill.frame = coming.frame
            pill.cornerRadius = coming.cornerRadius
            CATransaction.commit()
            guard glidesToANewSelection, let glide = coming.glide else { return }
            for (keyPath, valueOnScreen, value) in [("position", NSValue(point: positionOnScreen), NSValue(point: pill.position)),
                                                    ("bounds", NSValue(rect: boundsOnScreen), NSValue(rect: pill.bounds))] {
                let spring = CASpringAnimation(perceptualDuration: glide.responseSeconds, bounce: 1 - glide.damping)
                spring.keyPath = keyPath
                spring.fromValue = valueOnScreen
                spring.toValue = value
                spring.duration = spring.settlingDuration
                pill.add(spring, forKey: keyPath)
            }
        }

        private func paint() {
            effectiveAppearance.performAsCurrentDrawingAppearance { pill.backgroundColor = NSColor(fill).cgColor }
        }
    }
}

private struct ActiveSegmentAnchorKey: PreferenceKey {
    static let defaultValue: Anchor<CGRect>? = nil
    static func reduce(value: inout Anchor<CGRect>?, nextValue: () -> Anchor<CGRect>?) {
        if let next = nextValue() { value = next }
    }
}

struct MenuPicker<V: Hashable>: View {
    let options: [(V, String)]
    @Binding var value: V
    var disabled: (V) -> Bool = { _ in false }

    var body: some View {
        let current = options.first { $0.0 == value }?.1 ?? ""
        Menu {
            ForEach(options, id: \.0) { option, label in
                Button {
                    if !disabled(option) { value = option }
                } label: {
                    if option == value {
                        Label(label, systemImage: "checkmark")
                    } else {
                        Text(label)
                    }
                }
                .disabled(disabled(option))
            }
        } label: {
            HStack(spacing: 5) {
                Text(current).lineLimit(1)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(Ink.muted)
            }
        }
        .menuStyle(.button)
        .menuIndicator(.hidden)
        .buttonStyle(Secondary())
        .fixedSize()
    }
}

struct Field: TextFieldStyle {
    var mono = false
    var trailingButtonClearance: CGFloat = 0
    @FocusState private var isFocused: Bool

    func _body(configuration: TextField<Self._Label>) -> some View {
        configuration
            .textFieldStyle(.plain)
            .font(mono ? .code() : .ui(0.962))
            .focused($isFocused)
            .padding(.leading, 10).padding(.trailing, 10 + trailingButtonClearance).frame(height: 30)
            .controlSurface(lit: isFocused)
    }
}

extension View {
    nonisolated func controlSurface(lit: Bool = false, radius: CGFloat = 8, fill: Color = Ink.control, edge: Color = Ink.edge) -> some View {
        bg(fill, in: .rect(cornerRadius: radius)).controlEdge(lit: lit, radius: radius, edge: edge)
    }

    nonisolated func controlEdge(lit: Bool = false, radius: CGFloat = 8, edge: Color = Ink.edge) -> some View {
        overlay(RoundedRectangle(cornerRadius: radius).strokeBorder(lit ? Ink.data : edge, lineWidth: lit ? 1.5 : 0.5))
    }

    func primaryAction(_ fill: Color? = nil) -> some View { buttonStyle(Secondary(primary: true, fill: fill)) }
}

struct Secondary: ButtonStyle {
    var ink = Ink.fg
    var primary = false
    var fill: Color? = nil

    func makeBody(configuration: Configuration) -> some View {
        Face(configuration: configuration, ink: ink, primary: primary, fill: fill)
    }

    private struct Face: View {
        private static let darkGlassFill = (resting: 0.19, hovered: 0.24, pressed: 0.14)
        private static let darkGlassRimTop = (resting: 0.34, hovered: 0.42)
        private static let darkGlassRimBottom = (resting: 0.12, hovered: 0.16)

        let configuration: Configuration
        let ink: Color
        let primary: Bool
        let fill: Color?
        @Environment(\.isEnabled) private var enabled
        @Environment(\.controlSize) private var size
        @Environment(\.colorScheme) private var colorScheme
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @State private var isHovered = false

        var body: some View {
            let (height, horizontalPadding): (CGFloat, CGFloat) = switch size {
            case .mini, .small: (22, 11)
            case .large, .extraLarge: (30, 16)
            default: (26, 13)
            }
            let isLit = primary && enabled
            let isDarkGlassPrimary = isLit && fill == nil && colorScheme == .dark
            let solidFill = fill ?? Ink.fg
            let restingBg = Ink.control
            let bgColor: Color = if isDarkGlassPrimary {
                Color.white.opacity(configuration.isPressed ? Self.darkGlassFill.pressed : isHovered ? Self.darkGlassFill.hovered : Self.darkGlassFill.resting)
            } else if isLit {
                configuration.isPressed ? solidFill.opacity(0.82) : (isHovered ? solidFill.opacity(0.9) : solidFill)
            } else {
                configuration.isPressed ? Ink.press : (isHovered && enabled ? Ink.well : restingBg)
            }
            let labelInk: Color = if isDarkGlassPrimary {
                Ink.fg
            } else if isLit {
                Ink.onFg
            } else {
                enabled ? ink : Ink.faint
            }
            return configuration.label
                .font(.ui(0.923, isLit ? .medium : .regular))
                .foregroundStyle(labelInk)
                .padding(.horizontal, horizontalPadding)
                .frame(minHeight: height)
                .bg(bgColor, in: .capsule)
                .overlay {
                    if isDarkGlassPrimary {
                        Capsule().strokeBorder(
                            LinearGradient(
                                colors: [
                                    Color.white.opacity(isHovered ? Self.darkGlassRimTop.hovered : Self.darkGlassRimTop.resting),
                                    Color.white.opacity(isHovered ? Self.darkGlassRimBottom.hovered : Self.darkGlassRimBottom.resting),
                                ],
                                startPoint: .top,
                                endPoint: .bottom
                            ),
                            lineWidth: 0.75
                        )
                    } else if !isLit {
                        Capsule().strokeBorder(isHovered && enabled ? Ink.edge : Ink.line, lineWidth: 1)
                    }
                }
                .contentShape(.capsule)
                .onHover { isInside in withAnimation(.easeOut(duration: 0.14)) { isHovered = isInside } }
        }
    }
}

struct Quiet: ButtonStyle {
    var fill: Color = .clear

    func makeBody(configuration: Configuration) -> some View {
        Face(configuration: configuration, fill: fill)
    }

    private struct Face: View {
        let configuration: Configuration
        let fill: Color
        @State private var isHovered = false

        var body: some View {
            configuration.label
                .padding(.horizontal, 8).frame(minHeight: 28)
                .bg(configuration.isPressed ? Ink.press : isHovered ? Ink.hover : fill, in: .rect(cornerRadius: 7))
                .contentShape(.rect(cornerRadius: 7))
                .onHover { hovering in withAnimation(.easeOut(duration: 0.12)) { isHovered = hovering } }
        }
    }
}

struct CopyButton: View {
    let text: () -> String
    @State private var hasJustCopied = false

    var body: some View {
        Button {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text(), forType: .string)
            hasJustCopied = true
            Task { try? await Task.sleep(for: .seconds(1.1)); hasJustCopied = false }
        } label: {
            Image(systemName: hasJustCopied ? "checkmark" : "doc.on.doc").font(.system(size: 12.5)).frame(width: 15, height: 15)
                .contentTransition(.symbolEffect(.replace))
        }
        .buttonStyle(.borderless)
        .help(L("Copy"))
    }
}

struct Notice: View {
    let text: String
    var state: PillState = .idle

    var body: some View {
        Text(text).font(.ui(0.923)).textSelection(.enabled)
            .foregroundStyle(state == .idle ? Ink.fg : state.color)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12).padding(.vertical, 9)
            .bg(state == .idle ? Ink.well : state.soft, in: .rect(cornerRadius: 9))
    }
}

struct StatusCode: View {
    let code: Int

    var body: some View {
        Text(String(code)).font(.code(0.808, .medium)).foregroundStyle(Ink.bad)
            .padding(.horizontal, 6).padding(.vertical, 1)
            .bg(Ink.badSoft, in: .rect(cornerRadius: 5))
    }
}

struct EmptyNote: View {
    let text: String

    var body: some View {
        Text(text).font(.ui()).foregroundStyle(Ink.muted).frame(maxWidth: .infinity).padding(.vertical, 28).padding(.horizontal, 14)
    }
}

private struct WorkspaceTitleKey: EnvironmentKey { static let defaultValue: String? = nil }

extension EnvironmentValues {
    var workspaceTitle: String? {
        get { self[WorkspaceTitleKey.self] }
        set { self[WorkspaceTitleKey.self] = newValue }
    }
}

struct StageHeading<Tools: View>: View {
    let title: String
    let subtitle: String
    @ViewBuilder var tools: Tools

    private static var titleSizePoints: CGFloat { 20 }
    private static var titleTracking: CGFloat { -0.5 }
    private static var separatorHeightPoints: CGFloat { 14 }
    private static var horizontalPaddingPoints: CGFloat { 20 }
    private static var headingHeightPoints: CGFloat { 54 }

    var body: some View {
        HStack(alignment: .center, spacing: 12) {
            Text(title)
                .font(GeistFont.display(Self.titleSizePoints))
                .tracking(Self.titleTracking)
                .foregroundStyle(Ink.fg)
                .lineLimit(1)
            if !subtitle.isEmpty && subtitle != " " {
                Rectangle()
                    .fill(Ink.line)
                    .frame(width: 1, height: Self.separatorHeightPoints)
                Text(subtitle)
                    .font(.ui(0.846))
                    .foregroundStyle(Ink.muted)
                    .monospacedDigit()
                    .lineLimit(1)
            }
            Spacer(minLength: 12)
            HStack(spacing: 8) {
                tools
            }
        }
        .padding(.horizontal, Self.horizontalPaddingPoints)
        .frame(height: Self.headingHeightPoints)
    }
}

struct Page<Tools: View, Content: View>: View {
    var subtitle: String = ""
    var scrollToTopTrigger: AnyHashable = 0
    @ViewBuilder var tools: Tools
    @ViewBuilder var content: Content
    @Environment(\.workspaceTitle) private var workspaceTitle

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            StageHeading(title: workspaceTitle ?? "", subtitle: subtitle) { tools }
            RowDivider()
            PageScroll(scrollToTopTrigger: scrollToTopTrigger, showScroller: false) {
                VStack(alignment: .leading, spacing: 14) {
                    content
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }
}

struct PageScroll<Content: View>: NSViewRepresentable {
    var scrollToTopTrigger: AnyHashable = 0
    var showScroller: Bool = true
    @ViewBuilder var content: Content

    func makeCoordinator() -> Coordinator { Coordinator(scrollToTopTrigger: scrollToTopTrigger) }

    final class Coordinator {
        var scrollToTopTrigger: AnyHashable
        init(scrollToTopTrigger: AnyHashable) { self.scrollToTopTrigger = scrollToTopTrigger }
    }

    func makeNSView(context: Context) -> Scroll {
        let scroll = Scroll()
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = showScroller
        scroll.autohidesScrollers = true
        scroll.verticalScrollElasticity = showScroller ? .automatic : .none
        let host = NSHostingView(rootView: root(scroll, context))
        host.sizingOptions = [] // sized by the scroll view, not by constraints
        scroll.documentView = host
        scroll.isHidden = !context.environment.pageShown
        return scroll
    }

    func updateNSView(_ scroll: Scroll, context: Context) {
        let isPageShown = context.environment.pageShown
        scroll.isHidden = !isPageShown
        guard isPageShown else { return }
        scroll.hasVerticalScroller = showScroller
        scroll.verticalScrollElasticity = showScroller ? .automatic : .none
        (scroll.documentView as? NSHostingView<AnyView>)?.rootView = root(scroll, context)
        if scrollToTopTrigger != context.coordinator.scrollToTopTrigger {
            context.coordinator.scrollToTopTrigger = scrollToTopTrigger
            scroll.contentView.scroll(to: NSPoint(x: 0, y: -scroll.contentInsets.top))
            scroll.reflectScrolledClipView(scroll.contentView)
        }
    }

    private func root(_ scroll: Scroll, _ context: Context) -> AnyView {
        AnyView(content
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self, of: \.size.height) { [weak scroll] pageHeight in scroll?.height = pageHeight }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .font(.ui())
            .foregroundStyle(Ink.fg))
    }

    final class Scroll: NSScrollView {
        var height: CGFloat = 0 { didSet { if height != oldValue { tile() } } }

        override func tile() {
            super.tile()
            let size = NSSize(width: contentView.bounds.width, height: ceil(height))
            if let documentView, documentView.frame.size != size { documentView.setFrameSize(size) }
        }
    }
}

extension Page where Tools == EmptyView {
    init(subtitle: String = "", @ViewBuilder content: () -> Content) {
        self.init(subtitle: subtitle, tools: { EmptyView() }, content: content)
    }
}

struct SectionTitle: View {
    let text: String
    var note = ""
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        let isASCII = text.unicodeScalars.allSatisfy { $0.value < 128 }
        let dashInk = colorScheme == .dark ? Ink.faint : Ink.data
        let titleInk = colorScheme == .dark ? Ink.fgSecondary : Ink.data
        HStack(spacing: 8) {
            Capsule()
                .fill(dashInk)
                .frame(width: 12, height: 1.5)
            if isASCII {
                Text(text.uppercased())
                    .font(.code(0.808, .medium))
                    .tracking(1.4)
                    .foregroundStyle(titleInk)
            } else {
                Text(text)
                    .font(.ui(0.885, .regular))
                    .tracking(0.8)
                    .foregroundStyle(titleInk)
            }
            if !note.isEmpty {
                Text(note)
                    .font(.code(0.78))
                    .foregroundStyle(Ink.muted)
            }
        }
        .padding(.top, 6).padding(.horizontal, 4)
    }
}

struct CardHead<Trailing: View>: View {
    let title: String
    var note = ""
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack(spacing: 10) {
            HStack(spacing: 6) {
                Text(title).font(.ui(0.962, .medium)).foregroundStyle(Ink.fg).lineLimit(1)
                if !note.isEmpty { Text(note).font(.ui(0.962)).foregroundStyle(Ink.muted).lineLimit(1) }
            }
            .fixedSize(horizontal: true, vertical: false)
            Spacer(minLength: 0)
            trailing.font(.ui(0.808, .medium)).foregroundStyle(Ink.faint)
        }
        .padding(.horizontal, 16).padding(.top, 13).padding(.bottom, 9)
    }
}

struct TextBox: NSViewRepresentable {
    let text: String

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSTextView.scrollableTextView()
        scroll.hasHorizontalScroller = true
        scroll.drawsBackground = false
        guard let view = scroll.documentView as? NSTextView else { return scroll }
        view.isEditable = false
        view.isSelectable = true
        view.drawsBackground = false
        view.font = GeistFont.nsMono(size: Type.rem(0.846))
        view.textColor = .labelColor
        view.textContainerInset = NSSize(width: 12, height: 11)
        view.textContainer?.lineFragmentPadding = 0
        view.isHorizontallyResizable = true
        view.textContainer?.widthTracksTextView = false
        view.textContainer?.containerSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        view.string = text
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let view = scroll.documentView as? NSTextView else { return }
        if view.string != text { view.string = text }
    }
}

struct BodyBlock: View {
    let title: String
    let raw: String?

    var body: some View {
        HStack(alignment: .bottom) {
            SectionTitle(text: title)
            Spacer()
            CopyButton { raw ?? "" }.disabled((raw ?? "").isEmpty).padding(.vertical, -6) // no taller than the title
        }
        TextBox(text: pretty(raw))
            .frame(height: 260)
            .bg(Ink.well, in: .rect(cornerRadius: 9))
            .clipShape(.rect(cornerRadius: 9))
            .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Ink.line, lineWidth: 1))
    }
}

struct UsageGauge: View {
    private static let alertPercent = 90.0
    private static let warningPercent = 70.0

    let usedPercent: Double
    var height: CGFloat = 4
    var accent = false
    var evenPacePercent: Double? = nil

    static func tint(_ usedPercent: Double) -> Color? {
        usedPercent >= alertPercent ? Ink.bad : usedPercent >= warningPercent ? Ink.warn : nil
    }

    private var barFill: Color {
        if let alert = UsageGauge.tint(usedPercent) { return alert }
        return accent ? Ink.data : Ink.fg
    }

    private var isFilledWithInk: Bool { !accent && UsageGauge.tint(usedPercent) == nil }

    var body: some View {
        let clampedPercent = min(100, max(0, usedPercent))
        let trackFill = Ink.fg.opacity(0.12)
        let dotSize = max(2.5, height - 1.5)

        GeometryReader { geometry in
            let trackWidth = geometry.size.width
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(trackFill)
                    .frame(height: height)

                if clampedPercent > 0 {
                    Capsule()
                        .fill(barFill)
                        .frame(width: max(height, trackWidth * clampedPercent / 100), height: height)
                }

                if let evenPacePercent {
                    let pacePercent = min(100, max(0, evenPacePercent))
                    let isOnFill = clampedPercent > 0 && pacePercent <= clampedPercent
                    let dotColor = isOnFill
                        ? (isFilledWithInk ? Ink.onFg : Color.white.opacity(0.95))
                        : Ink.fg.opacity(0.45)
                    Circle()
                        .fill(dotColor)
                        .frame(width: dotSize, height: dotSize)
                        .offset(x: min(trackWidth - dotSize - 0.75, max(0.75, trackWidth * CGFloat(pacePercent) / 100 - dotSize / 2)))
                }
            }
            .clipShape(Capsule())
        }
        .frame(height: height)
        .animation(.smooth(duration: 0.5), value: usedPercent)
    }
}

struct SheetFrame<Title: View, Extra: View, Content: View, Foot: View>: View {
    var width: CGFloat = 620
    var height: CGFloat = 640
    @ViewBuilder var title: Title
    @ViewBuilder var extra: Extra
    @ViewBuilder var content: Content
    @ViewBuilder var foot: Foot
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                HStack(spacing: 10) { title }.font(.ui(1.074, .semibold)).tracking(-0.2)
                Spacer(minLength: 0)
                extra
                Button { dismiss() } label: { Image(systemName: "xmark").font(.system(size: 12, weight: .medium)) }
                    .buttonStyle(.borderless).keyboardShortcut(.cancelAction).help(L("Close"))
            }
            .padding(.leading, 18).padding(.trailing, 12).frame(height: 52)
            .background(Ink.card.opacity(0.32))
            Rectangle().fill(Ink.line).frame(height: 1)
            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: 12) { content }
                    .padding(.horizontal, 18).padding(.top, 16).padding(.bottom, 20)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .hideAppKitScrollers()
            }
            .scrollIndicators(.never)
            if Foot.self != EmptyView.self {
                Rectangle().fill(Ink.line).frame(height: 1)
                HStack(spacing: 8) { foot }
                    .padding(.horizontal, 14).padding(.vertical, 11)
                    .background(Ink.card.opacity(0.32))
            }
        }
        .background(Ink.ground.overlay(Ink.card.opacity(GlassSurface.panelOpacity)))
        .frame(width: width, height: height)
        .font(.ui())
        .tracking(-0.04)
        .foregroundStyle(Ink.fg)
    }
}

struct Confirm<Content: View>: View {
    let title: String
    let action: String
    let destructive: Bool
    let perform: () -> Void
    let content: Content
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 10) {
                Text(title).font(.ui(1.074, .semibold)).tracking(-0.2).foregroundStyle(Ink.fg)
                content.foregroundStyle(Ink.fgSecondary).fixedSize(horizontal: false, vertical: true)
            }
            .padding(.horizontal, 20).padding(.top, 18).padding(.bottom, 16)
            HStack(spacing: 8) {
                Spacer()
                Button(L("Cancel")) { dismiss() }.buttonStyle(Secondary()).keyboardShortcut(.cancelAction)
                Button(action) { dismiss(); perform() }.primaryAction(destructive ? Ink.bad : nil).keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, 20).padding(.bottom, 16)
        }
        .frame(width: 440, alignment: .leading)
        .background(Ink.bg)
        .font(.ui())
        .tracking(-0.04)
    }
}

extension View {
    func confirm<C: View>(isPresented: Binding<Bool>, title: String, action: String, destructive: Bool = true,
                          perform: @escaping () -> Void, @ViewBuilder content: () -> C) -> some View {
        let message = content()
        return sheet(isPresented: isPresented) { Confirm(title: title, action: action, destructive: destructive, perform: perform, content: message) }
    }
}

struct BehindWindowBlur: NSViewRepresentable {
    var material: NSVisualEffectView.Material = .hudWindow
    var blendingMode: NSVisualEffectView.BlendingMode = .behindWindow
    var alpha: CGFloat = 1

    func makeNSView(context: Context) -> NSVisualEffectView {
        let effectView = NSVisualEffectView()
        updateNSView(effectView, context: context)
        return effectView
    }

    func updateNSView(_ effectView: NSVisualEffectView, context: Context) {
        effectView.material = material
        effectView.blendingMode = blendingMode
        effectView.state = .followsWindowActiveState
        effectView.alphaValue = alpha
    }
}

private struct RollingFigure<V: Equatable>: ViewModifier {
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        let motionAllowed = Store.shared.motion && !reduceMotion
        content
            .contentTransition(.numericText())
            .animation(motionAllowed ? .smooth(duration: 0.5) : nil, value: value)
    }
}
