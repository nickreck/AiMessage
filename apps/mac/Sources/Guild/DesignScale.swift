import AgentKit
import AppKit
import SwiftUI

/// The app's type scale. Every text style comes from here so a title, a label or a code span looks the
/// same wherever it appears. Each style is a `ZoomFont`: the system font at the size macOS gives that style,
/// multiplied by the app's zoom (View > Zoom In, ⌘+).
enum AppFont {
    /// Primary titles: the session name, sheet headings.
    static let title = ZoomFont(.title3).bold()
    /// Section headings inside a sheet or pane.
    static let section = ZoomFont(.headline)
    /// Labels for rows, buttons and menu items.
    static let label = ZoomFont(.callout).weight(.medium)
    /// Running text: chat messages, descriptions, list rows.
    static let body = ZoomFont(.callout)
    /// Secondary labels and metadata a reader needs at a glance (time, model, counts).
    static let meta = ZoomFont(.caption)
    /// Technical annotations: tiny badges, keycaps and fine print. The smallest size we use for text.
    static let note = ZoomFont(.caption2)
    /// Code, terminal output and identifiers inside running text.
    static let code = ZoomFont(.callout).monospaced()
    /// Code and identifiers in metadata: token counts, durations, paths and command lines.
    static let codeMeta = ZoomFont(.caption).monospaced()

    /// One of the system's text styles, for the few places that need one the scale above does not name.
    static func style(_ style: Font.TextStyle) -> ZoomFont { ZoomFont(style) }
    /// A fixed point size (icons and tight controls), which still follows the zoom.
    static func system(size: CGFloat, weight: Font.Weight = .regular, design: Font.Design = .default) -> ZoomFont {
        ZoomFont(size: size, weight: weight, design: design)
    }
}

/// A font that scales with the app's zoom. At 100% it is exactly the system font it names; at any other zoom it is the same
/// font drawn at the zoomed size. (`dynamicTypeSize` does nothing on the Mac, so the zoom is applied here.)
struct ZoomFont: Equatable {
    private enum Base: Equatable {
        case style(Font.TextStyle)
        case size(CGFloat)
    }
    private var base: Base
    private var weightValue: Font.Weight?
    private var design: Font.Design = .default
    private var italicOn = false
    private var digits = false

    init(_ style: Font.TextStyle) { base = .style(style) }
    init(size: CGFloat, weight: Font.Weight = .regular, design: Font.Design = .default) {
        base = .size(size)
        weightValue = weight
        self.design = design
    }

    func weight(_ w: Font.Weight) -> ZoomFont { var c = self; c.weightValue = w; return c }
    func bold() -> ZoomFont { weight(.bold) }
    func italic() -> ZoomFont { var c = self; c.italicOn = true; return c }
    func monospaced() -> ZoomFont { var c = self; c.design = .monospaced; return c }
    func monospacedDigit() -> ZoomFont { var c = self; c.digits = true; return c }

    /// The size this font is drawn at, in points, for a zoom.
    func pointSize(zoom: Double) -> CGFloat {
        switch base {
        case .size(let s): s * CGFloat(zoom)
        case .style(let st): NSFont.preferredFont(forTextStyle: st.nsStyle).pointSize * CGFloat(zoom)
        }
    }

    /// The SwiftUI font for a zoom.
    func font(zoom: Double = 1) -> Font {
        var f: Font
        if zoom == 1 {
            switch base {
            case .style(let st): f = .system(st, design: design)
            case .size(let s): f = .system(size: s, weight: weightValue ?? .regular, design: design)
            }
            if case .style = base, let w = weightValue { f = f.weight(w) }
        } else {
            let w = weightValue ?? { if case .style(.headline) = base { return .semibold } else { return .regular } }()
            f = .system(size: pointSize(zoom: zoom), weight: w, design: design)
        }
        if italicOn { f = f.italic() }
        if digits { f = f.monospacedDigit() }
        return f
    }

    /// The same size as an AppKit font, for text views that are not SwiftUI.
    func nsFont(zoom: Double = 1) -> NSFont {
        let size = pointSize(zoom: zoom)
        let w: NSFont.Weight = switch weightValue ?? .regular {
        case .bold: .bold
        case .semibold: .semibold
        case .medium: .medium
        case .light: .light
        default: .regular
        }
        return design == .monospaced ? .monospacedSystemFont(ofSize: size, weight: w) : .systemFont(ofSize: size, weight: w)
    }
}

extension Font.TextStyle {
    fileprivate var nsStyle: NSFont.TextStyle {
        switch self {
        case .largeTitle: .largeTitle
        case .title: .title1
        case .title2: .title2
        case .title3: .title3
        case .headline: .headline
        case .subheadline: .subheadline
        case .body: .body
        case .callout: .callout
        case .footnote: .footnote
        case .caption: .caption1
        case .caption2: .caption2
        @unknown default: .body
        }
    }
}

private struct AppZoomKey: EnvironmentKey { static let defaultValue = 1.0 }
private struct WindowWidthKey: EnvironmentKey { static let defaultValue: CGFloat = 0 }

extension EnvironmentValues {
    /// The app's zoom: 1 is 100%. Set once at the window's root.
    var appZoom: Double {
        get { self[AppZoomKey.self] }
        set { self[AppZoomKey.self] = newValue }
    }
    /// The width of the window's content, in points; 0 until it is measured.
    var windowWidth: CGFloat {
        get { self[WindowWidthKey.self] }
        set { self[WindowWidthKey.self] = newValue }
    }
}

extension View {
    /// Applies the app's zoom to everything below: the default text size and every `AppFont`.
    func zoomed(_ zoom: Double) -> some View {
        environment(\.appZoom, zoom).font(AppFont.style(.body).font(zoom: zoom))
    }
}

private struct ZoomFontModifier: ViewModifier {
    let zoomFont: ZoomFont
    @Environment(\.appZoom) private var zoom
    func body(content: Content) -> some View { content.font(zoomFont.font(zoom: zoom)) }
}

extension View {
    /// Sets a zoom-aware font. Anything that reads `appZoom` from the window's root follows the zoom.
    func font(_ zoomFont: ZoomFont) -> some View { modifier(ZoomFontModifier(zoomFont: zoomFont)) }

    /// A width that holds text: it grows with the zoom, so a column does not clip bigger text.
    func zoomedFrame(width: CGFloat? = nil, height: CGFloat? = nil, alignment: Alignment = .center) -> some View {
        modifier(ZoomedFrame(width: width, height: height, alignment: alignment))
    }

    /// A reading column that is as wide as the design says on a laptop and wider on a big window.
    func readableColumn(_ base: CGFloat, fraction: CGFloat = 0.6, growth: CGFloat = 1.6, alignment: Alignment = .topLeading) -> some View {
        modifier(ReadableColumnModifier(base: base, fraction: fraction, growth: growth, alignment: alignment))
    }
}

private struct ZoomedFrame: ViewModifier {
    let width: CGFloat?
    let height: CGFloat?
    let alignment: Alignment
    @Environment(\.appZoom) private var zoom
    @Environment(\.windowWidth) private var windowWidth
    func body(content: Content) -> some View {
        // Zoomed in, a sheet may not outgrow the window it opens over (and never gets smaller than its design).
        let w = width.map { w -> CGFloat in
            let scaled = w * CGFloat(zoom)
            return zoom > 1 && windowWidth > 0 ? min(scaled, Swift.max(w, windowWidth - 40)) : scaled
        }
        return content.frame(width: w, height: height.map { $0 * CGFloat(zoom) }, alignment: alignment)
    }
}

private struct ReadableColumnModifier: ViewModifier {
    let base: CGFloat
    let fraction: CGFloat
    let growth: CGFloat
    let alignment: Alignment
    @Environment(\.appZoom) private var zoom
    @Environment(\.windowWidth) private var windowWidth
    func body(content: Content) -> some View {
        content.frame(maxWidth: ReadableColumn.width(base: base, available: windowWidth, zoom: zoom, fraction: fraction, growth: growth), alignment: alignment)
    }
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
    /// The page strip's selection sliding from one tab to another, and the title opening.
    static let tabSwitch = Animation.spring(response: 0.32, dampingFraction: 0.82)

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
