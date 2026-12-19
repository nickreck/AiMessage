import AgentKit
import AppKit
import SwiftUI

/// Title row shared by sheets, with an optional close button.
struct SheetHeader: View {
    let title: String
    var subtitle: String = ""
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        HStack(alignment: .firstTextBaseline) {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                Text(title).font(AppFont.title)
                if !subtitle.isEmpty { Text(subtitle).font(AppFont.meta).foregroundStyle(.secondary) }
            }
            Spacer()
            Button { dismiss() } label: { Image(systemName: "xmark.circle.fill").imageScale(.large) }
                .buttonStyle(IconButtonStyle())
                .help("Close")
                .keyboardShortcut(.cancelAction)
        }
    }
}

/// Wizard progress: a capsule per step (filled up to the current one), then "Step 2 of 5 · Model"
/// with what was chosen so far underneath.
struct StepProgress: View {
    let names: [String]
    let index: Int
    /// What was chosen at each earlier step, shown small under the capsules; empty entries are left out.
    var chosen: [String] = []
    @Environment(\.appTheme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(spacing: AppSpacing.xs) {
                ForEach(names.indices, id: \.self) { i in
                    Capsule()
                        .fill(i <= index ? theme.accent : Color.primary.opacity(0.12))
                        .frame(height: 4)
                }
            }
            .appAnimation(AppMotion.expand, value: index)
            HStack(spacing: AppSpacing.sm) {
                Text("Step \(index + 1) of \(names.count)").foregroundStyle(.secondary)
                if index < names.count { Text("·").foregroundStyle(.tertiary); Text(names[index]).fontWeight(.semibold) }
                Spacer()
            }
            .font(AppFont.meta)
            let done = chosen.filter { !$0.isEmpty }
            if !done.isEmpty {
                Text(done.joined(separator: "  ·  ")).font(AppFont.note).foregroundStyle(.tertiary).lineLimit(1)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Step \(index + 1) of \(names.count): \(index < names.count ? names[index] : "")")
    }
}

/// A red error line that shows only when there is a message.
struct ErrorLine: View {
    let text: String
    var body: some View {
        if !text.isEmpty {
            Label(text, systemImage: "exclamationmark.triangle.fill")
                .foregroundStyle(.red)
                .font(AppFont.body)
                .textSelection(.enabled)
        }
    }
}

struct WarningLine: View {
    let text: String
    var body: some View {
        if !text.isEmpty {
            Label(text, systemImage: "exclamationmark.circle")
                .foregroundStyle(.orange)
                .font(AppFont.body)
                .textSelection(.enabled)
        }
    }
}

/// Monospaced, selectable, scrollable text.
struct MonoText: View {
    let text: String
    var body: some View {
        ScrollView([.vertical, .horizontal]) {
            Text(text)
                .font(AppFont.code)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .padding(AppSpacing.md)
        }
        .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: AppRadius.control))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.control).stroke(.separator))
    }
}

func copyToPasteboard(_ text: String) {
    NSPasteboard.general.clearContents()
    NSPasteboard.general.setString(text, forType: .string)
}

func errorText(_ error: Error) -> String {
    (error as? DaemonError)?.description ?? error.localizedDescription
}

/// A small key cap, like the one in a hint bar.
/// Hidden for a domain expert, who sees no key hints (the keys still work).
struct KeyChip: View {
    let text: String
    @ObservedObject private var model = AppModel.shared
    var body: some View {
        if model.isEngineer, !text.isEmpty {
            Text(text)
                .font(AppFont.codeMeta)
                .padding(.horizontal, 5)
                .padding(.vertical, 1)
                .background(.quaternary, in: RoundedRectangle(cornerRadius: AppRadius.small))
                .foregroundStyle(.secondary)
        }
    }
}

/// A button with its key shown as a chip. Empty key shows just the label, and so does a domain expert's
/// button: they see no key hints.
struct KeyButtonStyle: ButtonStyle {
    let key: String
    var prominent = false
    /// The corner radius; a full-width button in the sidebar uses `AppRadius.field` to match the rows.
    var radius: CGFloat = AppRadius.control
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        Inner(configuration: configuration, key: key, prominent: prominent, radius: radius, enabled: enabled)
    }

    private struct Inner: View {
        let configuration: ButtonStyle.Configuration
        let key: String
        let prominent: Bool
        let radius: CGFloat
        let enabled: Bool
        @State private var hover = false
        @Environment(\.appTheme) private var theme
        @ObservedObject private var model = AppModel.shared

        var body: some View {
            HStack(spacing: AppSpacing.md) {
                configuration.label
                if !key.isEmpty, model.isEngineer {
                    if prominent {
                        Text(key)
                            .font(AppFont.codeMeta)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(theme.onAccent.opacity(0.2), in: RoundedRectangle(cornerRadius: AppRadius.small))
                    } else {
                        KeyChip(text: key)
                    }
                }
            }
            .foregroundStyle(prominent ? theme.onAccent : Color.primary)
            .font(AppFont.style(.body).weight(prominent ? .medium : .regular))
            .padding(.horizontal, AppSpacing.xxl)
            .padding(.vertical, 5)
            .background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: radius, style: .continuous).strokeBorder(prominent ? Color.clear : Color(nsColor: .separatorColor)))
            .shadow(color: .black.opacity(prominent || !enabled ? 0 : 0.06), radius: 0.5, y: 0.5)
            .opacity(enabled ? 1 : 0.45)
            .onHover { hover = $0 }
            .appAnimation(AppMotion.hover, value: hover)
            .appAnimation(AppMotion.press, value: configuration.isPressed)
            .contentShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
        }

        // Pressed buttons darken, as in AppKit; hovering alone changes nothing on the default button.
        private var fill: Color {
            let pressed = configuration.isPressed
            if prominent { return theme.accent.opacity(pressed ? 0.72 : 1) }
            if pressed { return Color.primary.opacity(0.14) }
            return hover ? Color.primary.opacity(0.07) : Color(nsColor: .controlBackgroundColor)
        }
    }
}

/// The coloured status glyph of a session.
struct StatusDot: View {
    let status: String
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var dim = false

    /// A working session breathes gently, so a glance at the list shows what is alive.
    private var pulses: Bool { status == "working" && !reduceMotion }

    var body: some View {
        Text(StatusGlyph.symbol(status))
            .foregroundStyle(theme.tone(StatusGlyph.tone(status)))
            // The repeating animation is scoped to the opacity alone. Applied to the whole view it captured any
            // position change in the same transaction (a disclosure opening, a re-layout) and replayed it forever,
            // so the dot bounced out of its row.
            .animation(pulses ? .easeInOut(duration: 1.0).repeatForever(autoreverses: true) : .default) { view in
                view.opacity(pulses && dim ? 0.35 : 1)
            }
            .onAppear { dim = pulses }
            .onChange(of: pulses) { _, on in dim = on }
            .contentTransition(.symbolEffect(.replace))
            .accessibilityLabel(StatusGlyph.words(status))
    }
}

/// A compact status word on a tinted capsule, for PR state, CI and review. Kept small so it never outweighs a title.
struct TonePill: View {
    let text: String
    let tone: Tone
    @Environment(\.appTheme) private var theme

    var body: some View {
        Text(text)
            .font(AppFont.style(.caption).weight(.medium))
            .lineLimit(1)
            .padding(.horizontal, 6).padding(.vertical, 1)
            .foregroundStyle(theme.tone(tone))
            .background(theme.tone(tone).opacity(0.15), in: Capsule())
            .fixedSize()
    }
}

/// A small copy button for a value shown in a details row.
struct CopyIconButton: View {
    let text: String
    let help: String

    var body: some View {
        Button { copyToPasteboard(text) } label: { Image(systemName: "doc.on.doc") }
            .buttonStyle(IconButtonStyle())
            .font(AppFont.style(.caption))
            .help(help)
            .accessibilityLabel(help)
    }
}

/// An icon-only button that responds to the pointer: a soft round wash on hover and a small
/// spring on press, like toolbar buttons in system apps. `tint` colours the glyph. `fill` makes
/// the circle solid instead, for a primary action; it darkens a little on hover and press.
struct IconButtonStyle: ButtonStyle {
    var tint: Color? = nil
    var fill: Color? = nil
    @Environment(\.isEnabled) private var enabled
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
        Inner(configuration: configuration, tint: tint, fill: fill, enabled: enabled, reduceMotion: reduceMotion)
    }

    private struct Inner: View {
        let configuration: ButtonStyle.Configuration
        let tint: Color?
        let fill: Color?
        let enabled: Bool
        let reduceMotion: Bool
        @State private var hover = false

        var body: some View {
            configuration.label
                .foregroundStyle(tint ?? Color.secondary)
                .padding(3)
                .background(background)
                .scaleEffect(configuration.isPressed && !reduceMotion ? 0.88 : 1)
                .appAnimation(AppMotion.press, value: configuration.isPressed)
                .appAnimation(AppMotion.hover, value: hover)
                .contentShape(Circle())
                .onHover { hover = $0 }
        }

        @ViewBuilder
        private var background: some View {
            if let fill {
                Circle().fill(fill.opacity(enabled && configuration.isPressed ? 0.75 : (enabled && hover ? 0.88 : 1)))
            } else {
                Circle().fill(Color.primary.opacity(hover && enabled ? (configuration.isPressed ? 0.14 : 0.08) : 0))
            }
        }
    }
}

/// A labeled path text field with a Finder picker and a reveal-in-Finder button.
struct PathField: View {
    enum Kind { case folder, file }

    let label: String
    @Binding var text: String
    var prompt: String? = nil
    let kind: Kind
    let panelMessage: String

    private var expanded: String { (text.trimmingCharacters(in: .whitespaces) as NSString).expandingTildeInPath }
    private var exists: Bool { !expanded.isEmpty && FileManager.default.fileExists(atPath: expanded) }

    var body: some View {
        LabeledContent(label) {
            HStack {
                TextField("", text: $text, prompt: prompt.map { Text($0) })
                    .labelsHidden()
                Button { choose() } label: { Label("Choose…", systemImage: "folder") }
                    .buttonStyle(.bordered)
                    .help(kind == .folder ? "Choose a folder in Finder" : "Choose a file in Finder")
                if exists {
                    Button {
                        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: expanded)])
                    } label: { Image(systemName: "folder") }
                        .buttonStyle(.borderless)
                        .help("Show in Finder")
                }
            }
        }
    }

    private func startDirectory() -> URL {
        var url = URL(fileURLWithPath: expanded)
        var isDir: ObjCBool = false
        if exists, FileManager.default.fileExists(atPath: expanded, isDirectory: &isDir) {
            if kind == .file || !isDir.boolValue { url = url.deletingLastPathComponent() }
            if FileManager.default.fileExists(atPath: url.path) { return url }
        }
        return FileManager.default.homeDirectoryForCurrentUser
    }

    private func choose() {
        let panel = NSOpenPanel()
        switch kind {
        case .folder:
            panel.canChooseDirectories = true
            panel.canChooseFiles = false
            panel.canCreateDirectories = true
        case .file:
            panel.canChooseFiles = true
            panel.canChooseDirectories = false
            panel.treatsFilePackagesAsDirectories = false
            panel.showsHiddenFiles = true
        }
        panel.allowsMultipleSelection = false
        panel.prompt = "Choose"
        panel.message = panelMessage
        panel.directoryURL = startDirectory()
        let done: (NSApplication.ModalResponse) -> Void = { r in
            if r == .OK, let url = panel.url { text = url.path }
        }
        if let window = NSApp.keyWindow {
            panel.beginSheetModal(for: window, completionHandler: done)
        } else {
            done(panel.runModal())
        }
    }
}

/// Puts a "copy the whole thing" button in the top-right corner of a block (code, table), shown
/// while the pointer is over it, like the code blocks in other apps.
struct CopyCorner: ViewModifier {
    let text: String
    @State private var hovering = false
    @State private var copied = false

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .topTrailing) {
                if hovering || copied {
                    Button {
                        copyToPasteboard(text)
                        copied = true
                        Task {
                            try? await Task.sleep(for: .seconds(1.5))
                            copied = false
                        }
                    } label: {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(AppFont.style(.caption).weight(.semibold))
                            .padding(5)
                            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: AppRadius.control, style: .continuous))
                    }
                    .buttonStyle(.plain)
                    .help(copied ? "Copied" : "Copy")
                    .padding(AppSpacing.xs)
                    .transition(.opacity)
                }
            }
            .onHover { hovering = $0 }
    }
}

extension View {
    func copyCorner(_ text: String) -> some View { modifier(CopyCorner(text: text)) }
}
