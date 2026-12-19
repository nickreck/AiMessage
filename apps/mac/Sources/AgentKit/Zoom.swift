import Foundation

/// The app's zoom: how much bigger or smaller text, icons and the columns that hold text are drawn.
/// Steps, not a free slider, so ⌘+ and ⌘− always land on a size that looks designed.
public enum Zoom {
    public static let steps: [Double] = [0.8, 0.9, 1.0, 1.1, 1.25, 1.4, 1.5]
    public static let standard = 1.0
    public static let storageKey = "ui.zoom"

    /// The step nearest to `value`; anything unreadable is the standard size.
    public static func clamp(_ value: Double) -> Double {
        guard value.isFinite else { return standard }
        return steps.min { abs($0 - value) < abs($1 - value) } ?? standard
    }

    public static func resolve(stored: Double?) -> Double {
        guard let stored, stored > 0 else { return standard }
        return clamp(stored)
    }

    /// The next bigger step, or the biggest when already there.
    public static func zoomIn(_ current: Double) -> Double {
        let c = clamp(current)
        return steps.first { $0 > c + 0.0001 } ?? c
    }

    /// The next smaller step, or the smallest when already there.
    public static func zoomOut(_ current: Double) -> Double {
        let c = clamp(current)
        return steps.last { $0 < c - 0.0001 } ?? c
    }

    public static func canZoomIn(_ current: Double) -> Bool { zoomIn(current) > clamp(current) }
    public static func canZoomOut(_ current: Double) -> Bool { zoomOut(current) < clamp(current) }

    public static func percentText(_ zoom: Double) -> String { "\(Int((clamp(zoom) * 100).rounded()))%" }
}

/// How wide a column of reading content is. It keeps its designed width on a laptop-sized window and grows on a wide
/// one, so a big monitor is not left with a thin strip of content in the middle.
public enum ReadableColumn {
    /// - Parameters:
    ///   - base: the designed width at 100% zoom.
    ///   - available: the room there is (the window's width). 0 means unknown, and gives the designed width.
    ///   - zoom: the current zoom; text is bigger, so the column holding it is wider.
    ///   - fraction: the share of the room the column wants.
    ///   - growth: the most it may grow beyond the designed width, as a multiple.
    public static func width(base: CGFloat, available: CGFloat, zoom: Double, fraction: CGFloat = 0.6, growth: CGFloat = 1.6) -> CGFloat {
        let designed = base * CGFloat(zoom)
        guard available > 0 else { return designed }
        let wanted = min(max(available * fraction, designed), designed * growth)
        return min(wanted, available)
    }
}
