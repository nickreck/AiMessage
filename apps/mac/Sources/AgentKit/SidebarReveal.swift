import Foundation

/// When the Factory view's auto-hidden sidebar is shown. Inputs are where the pointer is and what keeps the
/// panel open (a menu, a popover, a text field, a drag, the keyboard); the answer is whether it should be
/// visible, and how long to wait before changing it. The view owns one timer and asks `pending` after each input.
public struct SidebarReveal: Equatable, Sendable {
    /// How long the pointer rests on the edge strip before the panel slides in.
    public static let showDelay: Double = 0.12
    /// How long after the pointer leaves the panel before it slides away.
    public static let hideDelay: Double = 0.35

    public var visible = false
    public var overStrip = false
    public var overPanel = false
    /// A menu, popover, text field, drag or keyboard navigation is using the panel.
    public var holding = false
    /// Another surface (the chat drawer) owns the left edge.
    public var suppressed = false

    public init() {}

    /// Whether the inputs ask for the panel.
    public var wanted: Bool { !suppressed && (overStrip || overPanel || holding) }

    /// The change to schedule, if any: the visibility to move to and the delay before doing so.
    /// Suppression hides at once; the strip does nothing while suppressed, so the panel never opens.
    public var pending: (visible: Bool, delay: Double)? {
        if suppressed { return visible ? (false, 0) : nil }
        if wanted == visible { return nil }
        return wanted ? (true, Self.showDelay) : (false, Self.hideDelay)
    }

    /// Applies a scheduled change once its delay has passed, if it is still wanted.
    public mutating func settle() {
        if let next = pending { visible = next.visible }
    }
}
