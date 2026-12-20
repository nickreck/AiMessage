import SwiftUI

// The shared surfaces of the app. Anything you type into, anything that sends, and any page with
// nothing on it yet is drawn from here, so the chat, Home, the sidebar and every page look like one app.

// MARK: Input surface

/// The one surface you type on: the chat composer's glass pill, with a hairline that firms up while
/// you type and turns blue when something is dragged over it. The chat composer, the Home start box,
/// the sidebar quick fix and the search fields all wear it.
private struct InputSurface: ViewModifier {
    @Environment(\.appTheme) private var theme
    let focused: Bool
    let highlighted: Bool
    let radius: CGFloat

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        content
            .glassEffect(.regular, in: shape)
            // The whole surface is a click target, not just the text line inside it.
            .contentShape(shape)
            .overlay(shape.strokeBorder(highlighted ? senderBlue : theme.text.opacity(focused ? 0.3 : 0.12),
                                        lineWidth: highlighted ? 2 : 1))
            .appAnimation(AppMotion.hover, value: focused)
            .appAnimation(AppMotion.hover, value: highlighted)
    }
}

extension View {
    /// Draws the view on the app's input surface. `radius` defaults to the composer's; a surface in the
    /// sidebar uses `AppRadius.field` so it matches the rows and button around it.
    func inputSurface(focused: Bool, highlighted: Bool = false, radius: CGFloat = ChatMetrics.radius) -> some View {
        modifier(InputSurface(focused: focused, highlighted: highlighted, radius: radius))
    }
}

// MARK: Send

/// The send disc of the chat composer: solid blue when there is something to send, a quiet grey disc
/// while there is not, a spinner while it goes. Everything that starts work uses it.
struct SendButton: View {
    @Environment(\.appTheme) private var theme
    let enabled: Bool
    var busy = false
    var glyph: CGFloat = 26
    var help = "Send"
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            ZStack {
                if busy {
                    ProgressView().controlSize(.small).tint(.white)
                } else {
                    Image(systemName: "arrow.up").font(AppFont.system(size: glyph * 0.54, weight: .bold))
                }
            }
            .frame(width: glyph, height: glyph)
        }
        .buttonStyle(IconButtonStyle(tint: enabled ? .white : theme.muted, fill: enabled || busy ? senderBlue : theme.text.opacity(0.12)))
        .disabled(!enabled || busy)
        .help(help)
        .accessibilityLabel(help)
    }
}

// MARK: Icon tile

/// A symbol on a softly tinted rounded square, as System Settings draws its rows. The Home steps and
/// every empty page use it, so a page's picture always looks the same.
struct IconTile: View {
    @Environment(\.appTheme) private var theme
    let symbol: String
    var size: CGFloat = 40

    var body: some View {
        Image(systemName: symbol)
            .font(AppFont.system(size: size * 0.45, weight: .medium))
            .foregroundStyle(theme.accent)
            .frame(width: size, height: size)
            .background(theme.accent.opacity(0.12), in: RoundedRectangle(cornerRadius: size * 0.28, style: .continuous))
            .accessibilityHidden(true)
    }
}

// MARK: Empty state

/// A page with nothing on it yet: one tile, one title, one line, centred where the content would be.
struct EmptyState<Actions: View>: View {
    let symbol: String
    let title: String
    let message: String
    @ViewBuilder var actions: Actions

    var body: some View {
        VStack(spacing: AppSpacing.xl) {
            IconTile(symbol: symbol, size: 52)
            VStack(spacing: AppSpacing.sm) {
                Text(title).font(AppFont.style(.title3).weight(.semibold))
                Text(message).font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            actions
        }
        .frame(maxWidth: 380)
        .frame(maxWidth: .infinity)
        .padding(.vertical, 56)
    }
}

extension EmptyState where Actions == EmptyView {
    init(symbol: String, title: String, message: String) {
        self.init(symbol: symbol, title: title, message: message) { EmptyView() }
    }
}
