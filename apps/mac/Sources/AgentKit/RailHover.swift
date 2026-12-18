import Foundation

/// When the Factory view's icon rail opens into its wide panel and when it closes again. Pure state: the caller says
/// what happened and at what time (any increasing clock, in seconds), and schedules a wake-up at `deadline`.
///
/// The panel opens once the pointer has rested on the rail for `openDelay` (at once while keyboard focus is in the
/// rail), and closes `closeDelay` after nothing holds it open: the pointer is away, the focus is out and no menu or
/// popover that came from it is showing.
public struct RailHover: Equatable, Sendable {
    public static let openDelay: Double = 0.2
    public static let closeDelay: Double = 0.3

    /// Floating point slack, so a tick at exactly `deadline` counts.
    private static let slack: Double = 1e-9

    public private(set) var expanded = false
    /// Whether the pointer is in the union of the regions that reported it (the rail and the panel count as one surface).
    public var pointerInside: Bool { !regions.isEmpty }
    private var regions: Set<String> = []
    public private(set) var focused = false
    /// How many menus or popovers are showing; the panel stays open while there is one.
    public private(set) var holds = 0
    private var pointerSince: Double?
    private var idleSince: Double?

    public init() {}

    /// Something keeps the panel open.
    public var active: Bool { pointerInside || focused || holds > 0 }

    /// The pointer entered or left one hover region. The panel is outside only when it has left every region, so moving from
    /// one region onto another counts as staying, whichever of the exit and the enter arrives first.
    public mutating func pointer(inside: Bool, at now: Double, region: String = "rail") {
        let was = pointerInside
        if inside { regions.insert(region) } else { regions.remove(region) }
        guard pointerInside != was else { return }
        pointerSince = pointerInside ? now : nil
        update(at: now)
    }

    public mutating func focus(_ on: Bool, at now: Double) {
        guard on != focused else { return }
        focused = on
        update(at: now)
    }

    /// A menu or popover from the rail opened (`true`) or closed (`false`).
    public mutating func hold(_ on: Bool, at now: Double) {
        holds = on ? holds + 1 : max(0, holds - 1)
        update(at: now)
    }

    /// Time passed: opens or closes when a delay has run out.
    public mutating func tick(at now: Double) { update(at: now) }

    /// When the state next changes if nothing else happens, or nil when it is settled.
    public var deadline: Double? {
        if !expanded { return pointerInside ? pointerSince.map { $0 + Self.openDelay } : nil }
        return active ? nil : idleSince.map { $0 + Self.closeDelay }
    }

    private mutating func update(at now: Double) {
        if active { idleSince = nil } else if idleSince == nil { idleSince = now }
        if !expanded {
            if focused || (pointerInside && now - (pointerSince ?? now) >= Self.openDelay - Self.slack) { expanded = true }
        } else if !active, let idle = idleSince, now - idle >= Self.closeDelay - Self.slack {
            expanded = false
            idleSince = nil
        }
    }
}
