import Foundation

/// Where each agent of a commission is drawn on its page: the master, the builder and reviewer of each piece, and the rest.
/// Every session lands in exactly one place.
public struct WorkTeam: Equatable, Sendable {
    /// The master's sessions.
    public var master: [String] = []
    /// The sessions of each piece, by piece id: its builder, then its reviewer.
    public var pieces: [String: [String]] = [:]
    /// The builder of a commission that has no board of pieces.
    public var workers: [String] = []
    /// Sessions that match neither the master nor a piece, such as an old builder after a retry.
    public var others: [String] = []

    public init(master: [String] = [], pieces: [String: [String]] = [:], workers: [String] = [], others: [String] = []) {
        self.master = master
        self.pieces = pieces
        self.workers = workers
        self.others = others
    }

    /// Sorts `sessions` by who they work for. A piece claims its builder and reviewer sessions when the detail lists them
    /// (and they are not the master); a session no piece names is the master's by role, a lone builder's when there are
    /// no pieces, and otherwise one of the others. A session two pieces name belongs to the first.
    public static func group(sessions: [(id: String, role: String)], pieces: [(id: String, builder: String, reviewer: String)]) -> WorkTeam {
        var team = WorkTeam()
        var claimed: Set<String> = []
        let listed = Dictionary(sessions.map { ($0.id, $0.role) }, uniquingKeysWith: { first, _ in first })
        for piece in pieces {
            for session in [piece.builder, piece.reviewer] where !claimed.contains(session) && listed[session].map({ $0 != "manager" }) == true {
                claimed.insert(session)
                team.pieces[piece.id, default: []].append(session)
            }
        }
        for session in sessions where !claimed.contains(session.id) {
            if session.role == "manager" {
                team.master.append(session.id)
            } else if pieces.isEmpty && session.role == "worker" {
                team.workers.append(session.id)
            } else {
                team.others.append(session.id)
            }
        }
        return team
    }
}
