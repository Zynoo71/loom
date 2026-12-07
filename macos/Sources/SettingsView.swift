import SwiftUI

struct SettingsView: View {
    private static let themeGlideResponseSeconds = 0.24
    private static let themeGlideDamping = 0.86

    @State private var opensAtLogin = LoginItem.isOn
    @State private var loginError: String?
    @State private var appearance = Appearance.current
    @State private var recording: Recording?
    @State private var recordingError: String?
    @State private var isCustomizingWidget = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private var store: Store { Store.shared }
    private var l10n: L10n { L10n.shared }
    private var widgetConfig: DesktopWidgetConfig { DesktopWidgetConfig.shared }
    private var updater: Updater { Updater.shared }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            StageHeading(title: L("Settings"), subtitle: "") {}
            RowDivider()
            GeometryReader { viewport in
                ScrollView(showsIndicators: false) {
                    lightHairlineSettings
                        .padding(.horizontal, 20)
                        .padding(.vertical, 16)
                        .frame(minHeight: viewport.size.height, alignment: .center)
                }
            }
        }
        .whenShown(.settings, id: "\(store.answering == true)") {
            opensAtLogin = LoginItem.isOn
            appearance = Appearance.current
            do { recording = try await API.get("/config/recording", as: Recording.self); recordingError = nil } catch {
                if !Task.isCancelled && store.answering != nil { recordingError = error.localizedDescription }
            }
        }
    }


    private var lightHairlineSettings: some View {
        VStack(alignment: .leading, spacing: 18) {
            lightGeneralPane
            lightDesktopPane
            lightCallsPane
            lightUpdatesPane
        }
        .frame(maxWidth: 640, alignment: .leading)
        .frame(maxWidth: .infinity, alignment: .center)
    }

    private var lightGeneralPane: some View {
        lightHairlineGroup(title: L("General")) {
            lightHairlineRow(
                title: L("Appearance"),
                subtitle: appearanceHint(appearance)
            ) {
                lightThemeIconSegmented
            }
            RowDivider()
            lightHairlineRow(
                title: L("Language"),
                subtitle: L("Applies to the main window, menu bar panel and desktop widget.")
            ) {
                MenuPicker(
                    options: AppLanguage.allCases.map { ($0, $0.label) },
                    value: Binding(get: { l10n.language }, set: { l10n.language = $0 })
                )
            }
            RowDivider()
            lightHairlineRow(
                title: L("Open at Login"),
                subtitle: loginError ?? L("Starts Loom and its gateway when you log in."),
                isError: loginError != nil
            ) {
                MonoSettingsSwitch(isOn: Binding(get: { opensAtLogin }, set: { isOn in
                    loginError = LoginItem.set(isOn)
                    opensAtLogin = LoginItem.isOn
                }))
            }
            RowDivider()
            lightHairlineRow(
                title: L("Animate logo"),
                subtitle: L("Lights up while requests pass through, in the menu bar and the sidebar.")
            ) {
                MonoSettingsSwitch(isOn: Binding(get: { store.motion }, set: { store.motion = $0 }))
            }
        }
    }

    private var lightDesktopPane: some View {
        let opacityPercent = Int((widgetConfig.opacity * 100).rounded())
        let widgetSubtitle = widgetConfig.enabled
            ? "\(widgetConfig.size.label) · \(widgetConfig.source.label) · \(widgetConfig.period.label) · \(opacityPercent)%"
            : L("Pin a live Liquid Glass usage widget directly onto your desktop.")

        return lightHairlineGroup(title: L("Menu bar & Desktop")) {
            lightHairlineRow(
                title: L("Show in menu bar"),
                subtitle: store.inMenuBar
                    ? L("The logo, opening the panel.")
                    : L("Hidden: loom open, in a terminal, brings back the window.")
            ) {
                MonoSettingsSwitch(isOn: Binding(get: { store.inMenuBar }, set: { store.inMenuBar = $0 }))
            }
            RowDivider()
            lightHairlineRow(
                title: L("Desktop widget"),
                subtitle: widgetSubtitle
            ) {
                HStack(spacing: 10) {
                    Button(L("Customize…")) {
                        isCustomizingWidget.toggle()
                    }
                    .buttonStyle(Secondary())
                    .popover(isPresented: $isCustomizingWidget, arrowEdge: .bottom) {
                        ScrollView {
                            DesktopWidgetSettingsSection(agentsShown: DesktopWidgetController.shared.agentsShown)
                                .padding(14)
                        }
                        .frame(width: 440, height: 460)
                        .task { await DesktopWidgetController.shared.reloadAgentsShown() }
                    }

                    MonoSettingsSwitch(isOn: Binding(
                        get: { widgetConfig.enabled },
                        set: { widgetConfig.enabled = $0 }
                    ))
                }
            }
        }
    }

    private var lightCallsPane: some View {
        lightHairlineGroup(title: L("Calls")) {
            lightHairlineRow(
                title: L("Record bodies"),
                subtitle: recordingError ?? L("Keeps each request and response in full, to read on its call."),
                isError: recordingError != nil
            ) {
                HStack(spacing: 10) {
                    if let recording, recording.on {
                        MenuPicker(
                            options: [1, 3, 7, 30].map { ($0, daysLabel($0)) },
                            value: Binding(get: { recording.days }, set: { days in saveRecording { $0.days = days } })
                        )
                        .help(L("Keep bodies for"))
                    }
                    MonoSettingsSwitch(
                        isOn: Binding(get: { recording?.on ?? false }, set: { isOn in saveRecording { $0.on = isOn } }),
                        disabled: recording == nil
                    )
                }
            }
        }
    }

    private var lightUpdatesPane: some View {
        let currentLabel = "Loom v\(shortVersion(ofBuild: updater.currentVersionString))"
        let isErrorStatus: Bool = if case .failed = updater.status { true } else { false }
        return lightHairlineGroup(title: L("Updates")) {
            lightHairlineRow(
                title: currentLabel,
                subtitle: updateSubtitle,
                isError: isErrorStatus
            ) {
                updateControls
            }
            if let release = updater.availableRelease, let notes = release.notes?.trimmingCharacters(in: .whitespacesAndNewlines), !notes.isEmpty {
                RowDivider()
                HStack(alignment: .top, spacing: 12) {
                    Text(notes)
                        .font(.ui(0.808))
                        .foregroundStyle(Ink.muted)
                        .lineLimit(3)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Button(L("Release notes")) {
                        updater.openReleasePage()
                    }
                    .buttonStyle(Secondary())
                    .controlSize(.small)
                }
                .padding(.vertical, 10)
            }
            RowDivider()
            lightHairlineRow(
                title: L("Check automatically"),
                subtitle: L("Checks GitHub Releases daily and lets you install updates in place.")
            ) {
                MonoSettingsSwitch(isOn: Binding(
                    get: { updater.automaticallyChecks },
                    set: { updater.automaticallyChecks = $0 }
                ))
            }
        }
    }

    private var updateSubtitle: String {
        switch updater.status {
        case .idle:
            if updater.isDevelopmentBuild { return L("Development build.") }
            if let checkedAt = updater.lastCheckedAt { return L("Last checked \(timeAgo(checkedAt)).") }
            return L("Checks GitHub Releases for newer versions.")
        case .checking:
            return L("Checking for updates…")
        case .upToDate:
            return L("You're up to date.")
        case .available(let release):
            if updater.canInstallInPlace { return L("Version \(release.version) is ready to install.") }
            return L("Version \(release.version) is out. Move Loom.app to /Applications to update in place.")
        case .downloading(let release, let progress):
            let percent = Int((progress * 100).rounded())
            return L("Downloading v\(release.version)… \(percent)%")
        case .installing(let release):
            return L("Installing v\(release.version) and restarting…")
        case .failed(let message):
            return message
        }
    }

    @ViewBuilder
    private var updateControls: some View {
        switch updater.status {
        case .idle, .upToDate, .failed:
            Button(L("Check Now")) {
                Task { await updater.checkForUpdates(userInitiated: true) }
            }
            .buttonStyle(Secondary())
        case .checking:
            Button(L("Checking…")) {}
                .buttonStyle(Secondary())
                .disabled(true)
        case .available:
            HStack(spacing: 8) {
                Button(L("Skip")) {
                    updater.skipAvailableVersion()
                }
                .buttonStyle(Secondary())
                if updater.canInstallInPlace {
                    Button(L("Install Update")) {
                        updater.installAvailableUpdate()
                    }
                    .primaryAction()
                } else {
                    Button(L("Open Release")) {
                        updater.openReleasePage()
                    }
                    .primaryAction()
                }
            }
        case .downloading(_, let progress):
            HStack(spacing: 8) {
                ProgressView(value: progress)
                    .progressViewStyle(.linear)
                    .frame(width: 84)
                Button(L("Cancel")) {
                    updater.cancelDownload()
                }
                .buttonStyle(Secondary())
            }
        case .installing:
            ProgressView()
                .controlSize(.small)
        }
    }

    private var lightThemeIconSegmented: some View {
        let items: [(mode: Appearance, symbol: String, label: String)] = [
            (.light, "sun.max", L("Light")),
            (.dark, "moon", L("Dark")),
            (.auto, "desktopcomputer", L("Auto")),
        ]
        return HStack(spacing: 2) {
            ForEach(items, id: \.mode) { item in
                let isActive = appearance == item.mode
                Button {
                    appearance = item.mode
                    Appearance.current = item.mode
                } label: {
                    Image(systemName: item.symbol)
                        .font(.system(size: 13, weight: isActive ? .medium : .regular))
                        .foregroundStyle(isActive ? Ink.fg : Ink.muted)
                        .frame(width: 32, height: 28)
                        .contentShape(.rect(cornerRadius: 6))
                        .anchorPreference(key: ActiveThemeAnchorKey.self, value: .bounds) { bounds in
                            isActive ? bounds : nil
                        }
                }
                .buttonStyle(.plain)
                .help(item.label)
            }
        }
        .backgroundPreferenceValue(ActiveThemeAnchorKey.self) { anchor in
            GeometryReader { proxy in
                if let anchor {
                    let rect = proxy[anchor]
                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                        .fill(Ink.control)
                        .overlay(
                            RoundedRectangle(cornerRadius: 6, style: .continuous)
                                .strokeBorder(Ink.line, lineWidth: 0.75)
                        )
                        .frame(width: rect.width, height: rect.height)
                        .position(x: rect.midX, y: rect.midY)
                        .animation(
                            store.motion && !reduceMotion
                                ? .spring(response: Self.themeGlideResponseSeconds, dampingFraction: Self.themeGlideDamping)
                                : nil,
                            value: appearance
                        )
                }
            }
            .allowsHitTesting(false)
        }
        .padding(2)
        .background(Ink.well, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
    }

    private func appearanceHint(_ mode: Appearance) -> String {
        switch mode {
        case .auto: L("Follow the system or stay in Light or Dark.")
        case .light: L("Light")
        case .dark: L("Dark")
        }
    }

    private func lightHairlineGroup<Content: View>(title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
                .font(.ui(0.885, .medium))
                .foregroundStyle(Ink.muted)
            VStack(spacing: 0) {
                RowDivider()
                content()
            }
        }
    }

    private func lightHairlineRow<Control: View>(
        title: String,
        subtitle: String,
        isError: Bool = false,
        @ViewBuilder control: () -> Control
    ) -> some View {
        HStack(alignment: .center, spacing: 18) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.ui(0.962, .medium))
                    .foregroundStyle(Ink.fg)
                Text(subtitle)
                    .font(.ui(0.808))
                    .foregroundStyle(isError ? Ink.bad : Ink.muted)
                    .lineLimit(1)
            }
            Spacer(minLength: 12)
            control()
        }
        .padding(.vertical, 10)
        .frame(minHeight: 48)
    }

    private func daysLabel(_ days: Int) -> String {
        days == 1 ? L("1 day") : L("\(days) days")
    }

    private func saveRecording(_ change: (inout Recording) -> Void) {
        guard let old = recording else { return }
        var changed = old
        change(&changed)
        withAnimation(.smooth(duration: 0.25)) { recording = changed }
        Task {
            do {
                try await API.send("PUT", "/config/recording", json: API.body(["on": changed.on, "days": changed.days]))
                recordingError = nil
            } catch {
                withAnimation(.smooth(duration: 0.25)) { recording = old }
                recordingError = error.localizedDescription
            }
        }
    }
}

private struct MonoSettingsSwitch: View {
    @Binding var isOn: Bool
    var disabled = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Button {
            guard !disabled else { return }
            if reduceMotion {
                isOn.toggle()
            } else {
                withAnimation(.easeOut(duration: 0.15)) {
                    isOn.toggle()
                }
            }
        } label: {
            ZStack(alignment: isOn ? .trailing : .leading) {
                Capsule()
                    .fill(isOn ? Ink.tint : Ink.fg.opacity(0.16))
                    .frame(width: 32, height: 18)
                Circle()
                    .fill(Color.white)
                    .frame(width: 14, height: 14)
                    .padding(2)
            }
            .opacity(disabled ? 0.45 : 1.0)
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .disabled(disabled)
    }
}

private struct ActiveThemeAnchorKey: PreferenceKey {
    static let defaultValue: Anchor<CGRect>? = nil
    static func reduce(value: inout Anchor<CGRect>?, nextValue: () -> Anchor<CGRect>?) {
        if let next = nextValue() { value = next }
    }
}
