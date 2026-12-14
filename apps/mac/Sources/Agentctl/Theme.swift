import AgentKit
import AppKit
import SwiftUI

/// Window colours from the active colour scheme. "System" schemes (background that doesn't parse) set none.
struct AppTheme: Equatable {
    var isSystem = true
    var isDark = false
    var background = Color(nsColor: .windowBackgroundColor)
    var surface = Color(nsColor: .controlBackgroundColor)
    /// Hairline between regions that share a colour (sidebar and header).
    var border = Color(nsColor: .separatorColor)
    var text = Color.primary
    var muted = Color.secondary
    var accent = Color.accentColor
    var wait = Color.orange
    var bad = Color.red
    var good = Color.green
    /// Label colour on accent-filled controls (selected row, prominent button).
    var onAccent = Color.white

    init(_ scheme: JSON? = nil) {
        guard let scheme, let bg = NSColor(hex: scheme.str("background")) else { return }
        isSystem = false
        let fg = NSColor(hex: scheme.str("foreground")) ?? .labelColor
        background = Color(nsColor: bg)
        text = Color(nsColor: fg)
        if let c = NSColor(hex: scheme.str("accent")) { accent = Color(nsColor: c) }
        if let c = NSColor(hex: scheme.str("muted")) { muted = Color(nsColor: c) }
        if let c = NSColor(hex: scheme.str("warning")) { wait = Color(nsColor: c) }
        if let c = NSColor(hex: scheme.str("danger")) { bad = Color(nsColor: c) }
        if let accentHex = Palette.normalizedHex(scheme.str("accent")),
           let bgHex = Palette.normalizedHex(scheme.str("background")),
           let c = NSColor(hex: Palette.labelHex(onAccent: accentHex, background: bgHex)) {
            onAccent = Color(nsColor: c)
        }
        surface = Color(nsColor: bg.blended(withFraction: 0.06, of: fg) ?? bg)
        border = Color(nsColor: bg.blended(withFraction: 0.2, of: fg) ?? fg)
        let rgb = bg.usingColorSpace(.sRGB) ?? bg
        let lum = 0.2126 * rgb.redComponent + 0.7152 * rgb.greenComponent + 0.0722 * rgb.blueComponent
        isDark = lum < 0.5
    }

    func tone(_ tone: Tone) -> Color {
        switch tone {
        case .good: return good
        case .wait: return wait
        case .bad: return bad
        case .quiet: return muted
        }
    }
}

private struct AppThemeKey: EnvironmentKey {
    static let defaultValue = AppTheme()
}

extension EnvironmentValues {
    var appTheme: AppTheme {
        get { self[AppThemeKey.self] }
        set { self[AppThemeKey.self] = newValue }
    }
}

private struct ThemedModifier: ViewModifier {
    let theme: AppTheme
    var sheet = false
    var clear = false

    func body(content: Content) -> some View {
        styled(content)
    }

    @ViewBuilder
    private func styled(_ content: Content) -> some View {
        if theme.isSystem {
            content.environment(\.appTheme, theme)
        } else {
            content
                .environment(\.appTheme, theme)
                .tint(theme.accent)
                .foregroundStyle(theme.text)
                .scrollContentBackground(.hidden)
                .background(clear ? Color.clear : (sheet ? theme.surface : theme.background))
                .presentationBackground(theme.surface)
                .preferredColorScheme(theme.isDark ? .dark : .light)
        }
    }
}

extension AppTheme {
    /// The app-wide AppKit appearance for this theme: nil follows the system.
    var appAppearanceName: NSAppearance.Name? { isSystem ? nil : (isDark ? .darkAqua : .aqua) }
}

extension View {
    func themed(_ theme: AppTheme) -> some View { modifier(ThemedModifier(theme: theme)) }
    /// Theme colors, tint and scheme without painting a background (for chrome sitting on the titlebar).
    func themedClear(_ theme: AppTheme) -> some View { modifier(ThemedModifier(theme: theme, clear: true)) }
    func themedSheet(_ theme: AppTheme) -> some View { modifier(ThemedModifier(theme: theme, sheet: true)) }
}
