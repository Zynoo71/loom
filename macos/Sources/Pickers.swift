import AppKit
import SwiftUI

/// ChoicePicker is the system's menu, opened from a face like the fields beside it.
struct ChoicePicker: View {
    @Binding var value: String
    let options: [(String, String)]

    var body: some View {
        Menu {
            Picker("", selection: $value) {
                ForEach(options, id: \.0) { optionValue, label in Text(label).tag(optionValue) }
            }
            .pickerStyle(.inline).labelsHidden()
        } label: {
            HStack(spacing: 6) {
                Text(options.first { $0.0 == value }?.1 ?? value).lineLimit(1)
                Spacer(minLength: 0)
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(Ink.muted)
            }
            .font(.ui(0.962)).foregroundStyle(Ink.fg)
            .padding(.leading, 10).padding(.trailing, 9).frame(height: 30)
            .controlSurface()
            .contentShape(.rect)
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
    }
}

/// An image uploaded is kept next to providers.json at once; the provider points at it only once saved.
struct IconPicker: View {
    @Binding var icon: String
    let auto: String?
    let title: String
    let icons: [String]
    @State private var isGridOpen = false
    @State private var typedURL = ""
    @State private var isURLFieldOpen = false
    @State private var message = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button { withAnimation(.easeOut(duration: 0.15)) { isGridOpen.toggle() } } label: {
                HStack(spacing: 9) {
                    Logo(icon: icon.isEmpty ? auto : icon, title: title, size: 28)
                    Text(icon.isEmpty ? L("Automatic") : Logos.isImage(icon) ? L("Custom image") : Logos.names[icon] ?? icon).font(.ui(0.962))
                    Text(icon.isEmpty ? L("from the name and URL") : Logos.isImage(icon) ? icon : "").font(.ui(0.846)).foregroundStyle(Ink.muted).lineLimit(1)
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.right").font(.system(size: 10, weight: .semibold)).foregroundStyle(Ink.muted).rotationEffect(.degrees(isGridOpen ? -90 : 90))
                }
                .padding(.leading, 4).padding(.trailing, 8).frame(height: 36)
                .bg(Ink.control, in: .rect(cornerRadius: 8), shadow: Shadow(color: .black.opacity(0.06), radius: 0.75, y: 1))
                .controlEdge()
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            if isGridOpen { grid }
        }
    }

    private var grid: some View {
        VStack(alignment: .leading, spacing: 8) {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 78), spacing: 4)], spacing: 4) {
                option("", logo: auto, label: L("Automatic"))
                if Logos.isImage(icon) { option(icon, logo: icon, label: L("Custom image")) }
                ForEach(icons, id: \.self) { option($0, logo: $0, label: Logos.names[$0] ?? $0) }
            }
            Rectangle().fill(Ink.line).frame(height: 1)
            HStack(spacing: 4) {
                Button { upload() } label: { HStack(spacing: 5) { Image(systemName: "square.and.arrow.up").font(.system(size: 11)); Text(L("Upload image…")) } }
                    .buttonStyle(.borderless)
                Button { isURLFieldOpen.toggle() } label: { HStack(spacing: 5) { Image(systemName: "link").font(.system(size: 11)); Text(L("Use a URL…")) } }
                    .buttonStyle(.borderless)
                Spacer()
                Text("PNG, JPEG, WebP, GIF, SVG · 1 MB").font(.ui(0.846)).foregroundStyle(Ink.muted)
            }
            if isURLFieldOpen {
                HStack {
                    TextField("", text: $typedURL, prompt: Text("https://example.com/logo.png")).textFieldStyle(Field(mono: true)).onSubmit(useURL)
                    Button(L("Use"), action: useURL).buttonStyle(Secondary())
                }
            }
            if !message.isEmpty { Text(message).font(.ui(0.846)).foregroundStyle(Ink.bad) }
        }
        .padding(8)
        .bg(Ink.well, in: .rect(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Ink.line, lineWidth: 1))
    }

    private func option(_ value: String, logo: String?, label: String) -> some View {
        Button {
            icon = value
            isGridOpen = false
            isURLFieldOpen = false
        } label: {
            VStack(spacing: 5) {
                Logo(icon: logo, title: title, size: 28)
                Text(label).font(.ui(0.769)).foregroundStyle(value == icon ? Ink.fg : Ink.fgSecondary).lineLimit(1)
            }
            .padding(.top, 8).padding(.bottom, 6).padding(.horizontal, 2).frame(maxWidth: .infinity)
            .bg(value == icon ? Ink.control : .clear, in: .rect(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(value == icon ? Ink.tint : .clear, lineWidth: 1.5))
            .contentShape(.rect)
            .hoverFill(Ink.hover, radius: 8)
        }
        .buttonStyle(.plain)
    }

    private func useURL() {
        let imageURL = typedURL.trimmingCharacters(in: .whitespaces)
        guard imageURL.firstMatch(of: /^https?:\/\/[^\/\s]+/) != nil else { message = L("Enter an http:// or https:// image URL."); return }
        message = ""
        icon = imageURL
        isGridOpen = false
        isURLFieldOpen = false
    }

    private static let maxImageBytes = 1 << 20

    private func upload() {
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.png, .jpeg, .webP, .gif, .svg]
        guard panel.runModal() == .OK, let file = panel.url, let data = try? Data(contentsOf: file) else { return }
        guard data.count <= Self.maxImageBytes else { message = L("The image is over 1 MB."); return }
        Task {
            struct Reply: Decodable { let icon: String }
            do {
                let reply = try JSONDecoder().decode(Reply.self, from: try await API.send("POST", "/config/icons", json: API.body(["data": data.base64EncodedString()])))
                icon = reply.icon
                isGridOpen = false
                message = ""
            } catch {
                message = error.localizedDescription
            }
        }
    }
}
