import Foundation

/// When the Factory view's mini rail opens into the full request list and when it closes again. Pure state: the caller says
/// what happened and at what time (any increasing clock, in seconds), and schedules a wake-up at `deadline`.
///
/// The panel opens once the pointer has rested on it for `openDelay`, and closes `closeDelay` after nothing holds it open:
/// the pointer is away, no text field in it has focus and no menu that came from it is showing. There is one hover region
/// (the panel itself as it grows), so there is one boolean and exit and enter events cannot arrive out of order.
public struct RailHover: Equatable, Sendable {
    public static let openDelay: Double = 0.15
    public static let closeDelay: Double = 0.3

    /// Floating point slack, so a tick at exactly `deadline` counts.
    private static let slack: Double = 1e-9

    public private(set) var expanded = false
    public private(set) var pointerInside = false
    public private(set) var focused = false
    /// How many menus are showing; the panel stays open while there is one.
    public private(set) var holds = 0
    /// After a click collapsed the panel under the pointer, it stays collapsed until the pointer has left.
    private var dismissed = false
    private var pointerSince: Double?
    private var idleSince: Double?

    public init() {}

    public var active: Bool { pointerInside || focused || holds > 0 }

    public mutating func pointer(inside: Bool, at now: Double) {
        guard inside != pointerInside else { return }
        pointerInside = inside
        pointerSince = inside ? now : nil
        if !inside { dismissed = false }
        update(at: now)
    }

    public mutating func focus(_ on: Bool, at now: Double) {
        guard on != focused else { return }
        focused = on
        update(at: now)
    }

    /// A menu from the panel opened (`true`) or closed (`false`).
    public mutating func hold(_ on: Bool, at now: Double) {
        holds = on ? holds + 1 : max(0, holds - 1)
        update(at: now)
    }

    /// Closes at once (a request was chosen). It opens again after the pointer has left and come back.
    public mutating func collapse(at now: Double) {
        expanded = false
        idleSince = nil
        dismissed = pointerInside
        pointerSince = pointerInside ? now : nil
    }

    public mutating func tick(at now: Double) { update(at: now) }

    /// When the state next changes if nothing else happens, or nil when it is settled.
    public var deadline: Double? {
        if !expanded { return pointerInside && !dismissed ? pointerSince.map { $0 + Self.openDelay } : nil }
        return active ? nil : idleSince.map { $0 + Self.closeDelay }
    }

    private mutating func update(at now: Double) {
        if active { idleSince = nil } else if idleSince == nil { idleSince = now }
        if !expanded {
            if !dismissed, pointerInside, now - (pointerSince ?? now) >= Self.openDelay - Self.slack { expanded = true }
        } else if !active, let idle = idleSince, now - idle >= Self.closeDelay - Self.slack {
            expanded = false
            idleSince = nil
        }
    }
}
