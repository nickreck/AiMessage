import SwiftUI

/// The app's type scale. Every text style comes from here so a title, a label or a code span looks the
/// same wherever it appears. Each style is a system font, so Dynamic Type and the system design carry over.
enum AppFont {
    /// Primary titles: the session name, sheet headings.
    static let title = Font.title3.bold()
    /// Section headings inside a sheet or pane.
    static let section = Font.headline
    /// Labels for rows, buttons and menu items.
    static let label = Font.callout.weight(.medium)
    /// Running text: chat messages, descriptions, list rows.
    static let body = Font.callout
    /// Secondary labels and metadata a reader needs at a glance (time, model, counts).
    static let meta = Font.caption
    /// Technical annotations: tiny badges, keycaps and fine print. The smallest size we use for text.
    static let note = Font.caption2
    /// Code, terminal output and identifiers inside running text.
    static let code = Font.system(.callout, design: .monospaced)
    /// Code and identifiers in metadata: token counts, durations, paths and command lines.
    static let codeMeta = Font.system(.caption, design: .monospaced)
}

/// Corner radii, from smallest to largest. Pick the nearest one rather than a new number.
enum AppRadius {
    /// Badges, tags, keycaps and swatches.
    static let small: CGFloat = 4
    /// Small icon controls, toolbar buttons and list pills.
    static let control: CGFloat = 6
    /// Inputs, dropdowns, menu rows and small panels.
    static let field: CGFloat = 8
    /// Cards, popovers and grouped panels.
    static let card: CGFloat = 12
    /// Chat bubbles, pictures and the largest containers.
    static let large: CGFloat = 18
}

/// Spacing on a 2pt grid with 8pt as the anchor. Use these for padding and stack gaps.
enum AppSpacing {
    static let hairline: CGFloat = 2
    static let xs: CGFloat = 4
    static let sm: CGFloat = 6
    static let md: CGFloat = 8
    static let lg: CGFloat = 10
    static let xl: CGFloat = 12
    static let xxl: CGFloat = 14
    static let page: CGFloat = 16
    static let section: CGFloat = 20
    static let wide: CGFloat = 24
}

/// Window and column widths, in points. The window cannot be narrower than `windowMin`, so the detail
/// pane always has at least `windowMin - sidebarMax` (420pt) to lay out the session header in.
enum AppLayout {
    /// The window's smallest size. Below this the header's identity row and runtime row would collide.
    static let windowMin: CGFloat = 820
    /// The session list. Narrow enough to leave the chat its room, wide enough for a name and a
    /// tertiary line of PR, cost and tokens without truncating the cost first.
    static let sidebarMin: CGFloat = 240
    static let sidebarIdeal: CGFloat = 300
    static let sidebarMax: CGFloat = 400
}

/// Motion, in one place. Hover and press answer at once; selection, expand and collapse, and
/// popovers settle in about 0.2s. Nothing loops or bounces for decoration. Apply these with
/// `appAnimation`, or with `play` inside `withAnimation`, so reduce motion is honoured.
enum AppMotion {
    /// The pointer arriving on or leaving a control.
    static let hover = Animation.easeOut(duration: 0.12)
    /// A control being pressed and released.
    static let press = Animation.snappy(duration: 0.18)
    /// A row or item becoming selected.
    static let select = Animation.easeOut(duration: 0.15)
    /// A disclosure group opening or closing, and popovers and panels appearing.
    static let expand = Animation.easeInOut(duration: 0.2)

    /// The animation to use now: nil when reduce motion is on, so the change happens at once.
    static func play(_ animation: Animation, reduce: Bool) -> Animation? { reduce ? nil : animation }
}

private struct AppMotionModifier<Value: Equatable>: ViewModifier {
    let animation: Animation
    let value: Value
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.animation(AppMotion.play(animation, reduce: reduceMotion), value: value)
    }
}

extension View {
    /// Animates changes to `value` with an AppMotion timing, and not at all when reduce motion is on.
    func appAnimation<Value: Equatable>(_ animation: Animation, value: Value) -> some View {
        modifier(AppMotionModifier(animation: animation, value: value))
    }
}
