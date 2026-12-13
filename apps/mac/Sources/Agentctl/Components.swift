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
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.title3.bold())
                if !subtitle.isEmpty { Text(subtitle).font(.caption).foregroundStyle(.secondary) }
            }
            Spacer()
            Button { dismiss() } label: { Image(systemName: "xmark.circle.fill") }
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
                .help("Close")
                .keyboardShortcut(.cancelAction)
        }
    }
}

/// A red error line that shows only when there is a message.
struct ErrorLine: View {
    let text: String
    var body: some View {
        if !text.isEmpty {
            Label(text, systemImage: "exclamationmark.triangle.fill")
                .foregroundStyle(.red)
                .font(.callout)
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
                .font(.callout)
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
                .font(.system(.callout, design: .monospaced))
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .padding(8)
        }
        .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: 6))
        .overlay(RoundedRectangle(cornerRadius: 6).stroke(.separator))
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
struct KeyChip: View {
    let text: String
    var body: some View {
        Text(text)
            .font(.caption.monospaced())
            .padding(.horizontal, 5)
            .padding(.vertical, 1)
            .background(.quaternary, in: RoundedRectangle(cornerRadius: 4))
            .foregroundStyle(.secondary)
    }
}

/// A button with its key shown as a chip. Empty key shows just the label.
struct KeyButtonStyle: ButtonStyle {
    let key: String
    var prominent = false
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        Inner(configuration: configuration, key: key, prominent: prominent, enabled: enabled)
    }

    private struct Inner: View {
        let configuration: ButtonStyle.Configuration
        let key: String
        let prominent: Bool
        let enabled: Bool
        @State private var hover = false
        @Environment(\.appTheme) private var theme

        var body: some View {
            HStack(spacing: 8) {
                configuration.label
                if !key.isEmpty {
                    if prominent {
                        Text(key)
                            .font(.caption.monospaced())
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(theme.onAccent.opacity(0.2), in: RoundedRectangle(cornerRadius: 4))
                    } else {
                        KeyChip(text: key)
                    }
                }
            }
            .foregroundStyle(prominent ? theme.onAccent : Color.primary)
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background(fill, in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).stroke(prominent ? Color.clear : Color(nsColor: .separatorColor)))
            .opacity(enabled ? (configuration.isPressed ? 0.8 : 1) : 0.5)
            .onHover { hover = $0 }
            .animation(.easeOut(duration: 0.12), value: hover)
            .contentShape(RoundedRectangle(cornerRadius: 8))
        }

        private var fill: Color {
            if prominent { return theme.accent.opacity(hover ? 0.85 : 1) }
            return hover ? Color.accentColor.opacity(0.25) : Color(nsColor: .controlBackgroundColor)
        }
    }
}

/// The coloured status glyph of a session.
struct StatusDot: View {
    let status: String
    @Environment(\.appTheme) private var theme

    var body: some View {
        Text(StatusGlyph.symbol(status))
            .foregroundStyle(theme.tone(StatusGlyph.tone(status)))
            .accessibilityLabel(StatusGlyph.words(status))
    }
}
