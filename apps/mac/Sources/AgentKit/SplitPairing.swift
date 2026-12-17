import Foundation

/// Which sessions the window shows side by side. A pair is two session ids: the two lanes of a
/// compare run, or the manager and the worker of a work item. The window holds one list of pairs and
/// asks the same questions of it, whatever made the pair and whatever the sessions are (terminals or chats).
public enum SplitPairing {
    /// The manager's and the worker's session of one work item, manager first. nil until both exist.
    public static func workPair(_ sessions: [(id: String, role: String)]) -> [String]? {
        guard let manager = sessions.first(where: { $0.role == "manager" }),
              let worker = sessions.first(where: { $0.role == "worker" }) else { return nil }
        return [manager.id, worker.id]
    }

    /// A pair with the sessions that no longer exist taken out: a pair that lost one is no pair.
    public static func pruned(_ pair: [String], exists: (String) -> Bool) -> [String] {
        let kept = pair.filter(exists)
        return kept.count < 2 ? [] : kept
    }

    /// The pair the open session belongs to while side by side is on and both sessions exist.
    public static func pair(containing open: String?, in pairs: [[String]], enabled: Bool, exists: (String) -> Bool) -> [String]? {
        guard enabled, let open else { return nil }
        return pairs.first { $0.count == 2 && $0.contains(open) && $0.allSatisfy(exists) }
    }

    /// The other session of that pair.
    public static func partner(of open: String?, in pairs: [[String]], enabled: Bool, exists: (String) -> Bool) -> String? {
        guard let pair = pair(containing: open, in: pairs, enabled: enabled, exists: exists) else { return nil }
        return pair.first { $0 != open }
    }

    /// Whether the open session has a partner to show, whether or not the split is switched on.
    public static func canSplit(open: String?, in pairs: [[String]], exists: (String) -> Bool) -> Bool {
        pair(containing: open, in: pairs, enabled: true, exists: exists) != nil
    }
}
