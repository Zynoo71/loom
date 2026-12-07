import AppKit
import SwiftUI

private let sidebarRowCornerRadius: CGFloat = 8

struct Sidebar: View {
    @Binding var tab: Tab
    @State private var tabGlidingTo: Tab?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let sidebarWidth: CGFloat = 224
    private static let brandLevelWithPageTitle: CGFloat = 14
    private static let selectionGlideResponseSeconds = 0.25
    private static let selectionGlideDamping = 0.86

    private var catalog: Catalog { Catalog.shared }
    private var store: Store { Store.shared }
    private var updater: Updater { Updater.shared }

    private var isMotionAllowed: Bool { store.motion && !reduceMotion }
    private var shownTab: Tab { tabGlidingTo ?? tab }

    private func show(_ picked: Tab) {
        guard picked != shownTab else { return }
        tabGlidingTo = picked
        onceTheGlideHasStarted {
            tab = picked
            tabGlidingTo = nil
        }
    }

    private var sidebarGroups: [(id: String, title: String, tabs: [Tab])] {
        [
            (id: "activity", title: L("Activity"), tabs: [.usage, .calls, .health]),
            (id: "setup", title: L("Setup"), tabs: [.providers, .aliases, .agents, .connect]),
        ]
    }

    private var gatewayAddress: String {
        let base = Gateway.shared.base
        return "\(base.host() ?? ""):\(base.port ?? 0)"
    }

    private var statusTooltip: String {
        guard let isAnswering = store.answering else { return "" }
        var parts = [isAnswering ? L("The gateway is answering") : L("Gateway not answering"), gatewayAddress]
        if let modelCount = catalog.info?.models.count {
            parts.append(L("\(modelCount) models"))
        }
        if let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String {
            parts.append("v\(shortVersion(ofBuild: version))")
        }
        return parts.joined(separator: " · ")
    }

    private var gatewayStoppedNote: some View {
        VStack(alignment: .leading, spacing: 2) {
            Label(L("Gateway not answering"), systemImage: "exclamationmark.triangle.fill")
                .font(.ui(0.885, .medium))
                .foregroundStyle(Ink.bad)
            Text(Gateway.shared.stopReason ?? L("Nothing at \(Gateway.shared.base.host() ?? ""):\(Gateway.shared.base.port ?? 0)."))
                .font(.ui(0.808))
                .foregroundStyle(Ink.muted)
                .lineLimit(3)
                .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 10)
        .padding(.bottom, 10)
        .transition(.opacity)
    }

    var body: some View {
        let _ = L10n.shared.language
        VStack(alignment: .leading, spacing: 0) {
            brandHeader
                .padding(.bottom, 20)

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(sidebarGroups.enumerated()), id: \.element.id) { groupIndex, group in
                    if groupIndex > 0 {
                        Rectangle()
                            .fill(Ink.line)
                            .frame(height: 1)
                            .padding(.vertical, 10)
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        Text(group.title)
                            .font(.ui(0.769, .semibold))
                            .foregroundStyle(Ink.muted)
                            .padding(.horizontal, 10)
                            .padding(.bottom, 4)
                        ForEach(group.tabs) { groupTab in
                            SidebarRow(
                                tab: groupTab,
                                isSelected: shownTab == groupTab,
                                isMotionAllowed: isMotionAllowed
                            ) {
                                show(groupTab)
                            }
                        }
                    }
                }
            }

            Spacer(minLength: 0)

            if store.answering == false { gatewayStoppedNote }

            SidebarRow(
                tab: .settings,
                isSelected: shownTab == .settings,
                isMotionAllowed: isMotionAllowed,
                badge: updater.hasUnseenUpdate ? updater.availableRelease.map { "v\($0.version)" } : nil
            ) {
                show(.settings)
            }
        }
        .padding(.horizontal, 12)
        .padding(.top, Self.brandLevelWithPageTitle)
        .padding(.bottom, 14)
        .frame(width: Self.sidebarWidth)
        .frame(maxHeight: .infinity, alignment: .top)
        .backgroundPreferenceValue(SelectedTabAnchorKey.self) { anchor in
            GeometryReader { proxy in
                if let anchor {
                    GlidingPill(
                        frame: proxy[anchor], cornerRadius: sidebarRowCornerRadius, fill: Ink.press, selection: AnyHashable(shownTab),
                        glide: isMotionAllowed ? .init(responseSeconds: Self.selectionGlideResponseSeconds, damping: Self.selectionGlideDamping) : nil
                    )
                }
            }
            .allowsHitTesting(false)
        }
    }

    private var brandHeader: some View {
        HStack(spacing: 9) {
            Button {
                tab = .usage
            } label: {
                HStack(spacing: 6) {
                    BrandMark(size: 26, live: true)
                        .padding(.leading, 8)

                    LoomWordmark(scale: 1.15)
                        .frame(minWidth: 0, alignment: .leading)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .help(catalog.info.map { L("Gateway at ") + $0.base_url } ?? "Loom")

            Spacer(minLength: 4)

            Button {
                NSApp.orderFrontStandardAboutPanel(nil)
            } label: {
                Group {
                    if store.answering == false {
                        Circle()
                            .fill(Ink.bad)
                            .frame(width: 7, height: 7)
                    } else {
                        LiveDot(on: store.answering == true, breathes: store.motion)
                    }
                }
                .padding(8)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .help(statusTooltip)
        }
    }
}


private struct SidebarRow: View {
    private static let hoverFadeSeconds = 0.10

    let tab: Tab
    let isSelected: Bool
    let isMotionAllowed: Bool
    var badge: String? = nil
    let action: () -> Void

    @State private var isHovered = false

    var body: some View {
        let pillShape = RoundedRectangle(cornerRadius: sidebarRowCornerRadius, style: .continuous)

        Button(action: action) {
            HStack(spacing: 9) {
                Image(systemName: tab.symbol)
                    .font(.system(size: 14.5, weight: isSelected ? .semibold : .regular))
                    .foregroundStyle(isSelected ? Ink.fg : Ink.muted)
                    .frame(width: 18, alignment: .center)
                Text(tab.title)
                    .font(.ui(0.962, isSelected ? .semibold : .regular))
                    .foregroundStyle(isSelected ? Ink.fg : Ink.fgSecondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer(minLength: 4)
                if let badge {
                    Tag(text: badge, accent: true)
                }
            }
            .padding(.horizontal, 10)
            .frame(maxWidth: .infinity)
            .frame(height: 36)
            .background {
                if isHovered && !isSelected {
                    pillShape.fill(Ink.hover)
                }
            }
            .contentShape(pillShape)
            .anchorPreference(key: SelectedTabAnchorKey.self, value: .bounds) { bounds in
                isSelected ? bounds : nil
            }
        }
        .buttonStyle(.plain)
        .onHover { isHovering in
            if isMotionAllowed {
                withAnimation(.easeOut(duration: Self.hoverFadeSeconds)) { isHovered = isHovering }
            } else {
                isHovered = isHovering
            }
        }
    }
}

private struct SelectedTabAnchorKey: PreferenceKey {
    static let defaultValue: Anchor<CGRect>? = nil
    static func reduce(value: inout Anchor<CGRect>?, nextValue: () -> Anchor<CGRect>?) {
        if let next = nextValue() { value = next }
    }
}

struct LoomWordmark: View {
    var scale: CGFloat = 1.15

    var body: some View {
        Text("LOOM")
            .font(.ui(scale, .bold))
            .tracking(1.1)
            .foregroundStyle(Ink.fg)
            .lineLimit(1)
    }
}
