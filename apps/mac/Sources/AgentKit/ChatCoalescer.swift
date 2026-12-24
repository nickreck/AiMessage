import Foundation

/// Holds back the `message` changes of a streamed reply so the thread is redrawn about every
/// `interval`, not on every token. The daemon sends the whole message with each change, so only
/// the newest copy of a message is worth applying; any other change goes through at once, after
/// whatever was held, so the order of changes never moves.
///
/// A copy that is superseded still counts in the change numbering: it leaves a `superseded`
/// change with its number behind, which `ChatState.apply` counts without drawing anything, so a
/// missed change is still noticed.
public struct ChatCoalescer {
    /// The longest a message change is held.
    public static let interval: TimeInterval = 0.05
    /// The type of the change left in place of a superseded message copy.
    public static let superseded = "superseded"

    /// Changes waiting to be applied, oldest first.
    private var held: [JSON] = []
    /// Where each held message's newest copy sits in `held`, by message id.
    private var slot: [String: Int] = [:]
    /// When the oldest held change arrived.
    private var since: Date?

    public init() {}

    /// When the held changes are due, or nil when nothing is held.
    public var due: Date? { since.map { $0.addingTimeInterval(Self.interval) } }

    /// Takes one change from the stream and returns the changes to apply now, in order.
    public mutating func take(_ change: JSON, at now: Date) -> [JSON] {
        guard change.str("type") == "message" else { return flush() + [change] }
        hold(change)
        if since == nil { since = now }
        return tick(at: now)
    }

    /// Returns the held changes once they are due, and nothing before.
    public mutating func tick(at now: Date) -> [JSON] {
        guard let due, now >= due else { return [] }
        return flush()
    }

    /// Returns everything held and holds nothing more.
    public mutating func flush() -> [JSON] {
        defer { held = []; slot = [:]; since = nil }
        return held
    }

    /// Moves a newer copy of a held message into the older copy's place, so the thread keeps the
    /// order messages first arrived in, and leaves its number behind where it arrived.
    private mutating func hold(_ change: JSON) {
        let id = change.obj("message").str("id")
        guard let i = slot[id], held[i].str("epoch") == change.str("epoch") else {
            slot[id] = held.count
            held.append(change)
            return
        }
        held[i]["message"] = change["message"]
        held.append(["type": Self.superseded, "seq": change["seq"] ?? 0, "epoch": change.str("epoch")])
    }
}
