import Foundation

// Who else is looking at a synced item right now, as the daemon says (GET /v1/cloud/presence) or the cloud's feed sends
// it: another Mac or a phone with a session, commission or teammate's item on screen, and whether that person is typing
// in it. The daemon leaves this Mac's own machine out. Presence is only ever a picture of what is on screen; it is not a
// history.

/// What a viewer looks from.
public enum CloudDevice: String, Codable, Sendable {
    case mac, phone
}

/// One person's Mac or phone looking at one synced item.
public struct CloudViewer: Decodable, Equatable, Sendable {
    /// The synced repo's slug (owner/repo).
    public let repo: String
    /// The GitHub login of the person.
    public let login: String
    /// The Mac's machine id, or the phone's device id.
    public let machineID: String
    /// A Mac unless the cloud says otherwise.
    public let device: CloudDevice
    /// The record kind: work for a commission, session for an errand.
    public let kind: String
    /// The record's id.
    public let id: String
    /// Whether the person typed or sent in it within the last minute.
    public let active: Bool
    /// When that Mac started looking at it.
    public let since: Date?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case repo, login, device, kind, id, active, since
        case machineID = "machine_id"
    }

    init(repo: String, login: String, machineID: String, device: CloudDevice, kind: String, id: String, active: Bool, since: Date?) {
        self.repo = repo
        self.login = login
        self.machineID = machineID
        self.device = device
        self.kind = kind
        self.id = id
        self.active = active
        self.since = since
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        repo = try c.lenient(.repo, "")
        login = try c.lenient(.login, "")
        machineID = try c.lenient(.machineID, "")
        device = CloudDevice(rawValue: try c.lenient(.device, "")) ?? .mac
        kind = try c.lenient(.kind, "")
        id = try c.lenient(.id, "")
        active = try c.lenient(.active, false)
        since = try c.time(.since)
    }

    /// The viewer of an item of repo: the cloud names no repo in a feed's presence or a presence PUT's answer, as both
    /// are about one repo.
    func of(_ repo: CloudRepo) -> CloudViewer {
        CloudViewer(repo: repo.slug, login: login, machineID: machineID, device: device, kind: kind, id: id, active: active, since: since)
    }
}

/// The viewers of the synced items: the list from the daemon, and the lookups and words the app shows about them.
public enum CloudPresence {
    /// Up to this many faces are drawn before "+N".
    public static let facesShown = 3

    /// Who is looking now. Empty when cloud sync is not running (503), or when the answer cannot be read.
    public static func load(_ daemon: DaemonTransport) async -> [CloudViewer] {
        do {
            return try JSONDecoder().decode(CloudPresenceAnswer.self, from: try await daemon.get(CloudSyncPaths.presence)).viewers
        } catch {
            return []
        }
    }

    /// The viewers of one of this Mac's sessions.
    public static func viewers(_ all: [CloudViewer], sessionID id: String) -> [CloudViewer] {
        all.filter { $0.kind == CloudKind.session && $0.id == id }
    }

    /// The viewers of one of this Mac's commissions.
    public static func viewers(_ all: [CloudViewer], workID id: String) -> [CloudViewer] {
        all.filter { $0.kind == CloudKind.work && $0.id == id }
    }

    /// The viewers of a teammate's item: its repo, kind and record id.
    public static func viewers(_ all: [CloudViewer], of item: CloudTeammateItem) -> [CloudViewer] {
        all.filter { $0.repo == item.repo.slug && $0.kind == item.recordKind && $0.id == item.recordID }
    }

    /// The words for a viewer: "alice is watching on a phone", "bob is active now on a Mac", or for `me`'s own login
    /// "You, on your phone" or "You, on another Mac".
    public static func label(_ viewer: CloudViewer, me: String) -> String {
        if !me.isEmpty, NavOwnerFilter.sameLogin(viewer.login, me) {
            return viewer.device == .phone ? "You, on your phone" : "You, on another Mac"
        }
        let name = viewer.login.isEmpty ? "Someone" : viewer.login
        let device = viewer.device == .phone ? "on a phone" : "on a Mac"
        return viewer.active ? "\(name) is active now \(device)" : "\(name) is watching \(device)"
    }

    /// The SF Symbol of the badge on a viewer's face: a laptop or an iPhone.
    public static func symbol(for viewer: CloudViewer) -> String {
        viewer.device == .phone ? "iphone" : "laptopcomputer"
    }

    /// The faces to draw: active people first, then by login, at most `facesShown`, and how many are left over.
    public static func faces(_ viewers: [CloudViewer]) -> (shown: [CloudViewer], more: Int) {
        let ordered = viewers.sorted { a, b in
            (a.active ? 0 : 1, a.login.lowercased()) < (b.active ? 0 : 1, b.login.lowercased())
        }
        return (Array(ordered.prefix(facesShown)), max(0, ordered.count - facesShown))
    }

    /// The "+N" words after the faces: "1 more person is looking", "3 more people are looking", or nothing for none.
    public static func moreWords(_ count: Int) -> String {
        switch count {
        case ...0: return ""
        case 1: return "1 more person is looking"
        default: return "\(count) more people are looking"
        }
    }

    /// A colour index for a login that is the same in every run (String.hashValue is seeded per process).
    public static func tint(login: String) -> Int {
        login.lowercased().unicodeScalars.reduce(0) { ($0 &* 31 &+ Int($1.value)) & 0x7fff_ffff }
    }
}

extension Collection where Element == CloudViewer {
    /// The viewers of one of this Mac's sessions.
    public func viewers(sessionID: String) -> [CloudViewer] { CloudPresence.viewers(Array(self), sessionID: sessionID) }

    /// The viewers of one of this Mac's commissions.
    public func viewers(workID: String) -> [CloudViewer] { CloudPresence.viewers(Array(self), workID: workID) }

    /// The viewers of a teammate's item.
    public func viewers(of item: CloudTeammateItem) -> [CloudViewer] { CloudPresence.viewers(Array(self), of: item) }

    /// The viewers of a list row: a teammate's by its list id (`teammate` finds the item), a commission's by its work id
    /// (`SidebarID`), and an errand's by its session id.
    public func viewers(of entry: NavEntry, teammate: (String) -> CloudTeammateItem?) -> [CloudViewer] {
        if CloudTeammates.isTeammate(entry.id) { return teammate(entry.id).map { viewers(of: $0) } ?? [] }
        if let workID = SidebarID.workID(entry.id) { return viewers(workID: workID) }
        return viewers(sessionID: entry.id)
    }
}

/// Which parts of the app a `cloud` event (or a reconnect, nil) makes read again: the viewers of the items, and the mirror
/// of the records and the open pages.
public struct CloudReload: Equatable, Sendable {
    public let viewers: Bool
    public let mirror: Bool

    /// A reconnect (nil) and a change of sync's state (no repo) read both. Who is looking changes alone with a presence
    /// event, and everything else (a record, a command's answer) reads the mirror alone.
    public init(_ event: CloudEvent?) {
        guard let event else {
            self = CloudReload(viewers: true, mirror: true)
            return
        }
        if event.presence {
            self = CloudReload(viewers: true, mirror: false)
        } else {
            self = CloudReload(viewers: event.repo.isEmpty, mirror: true)
        }
    }

    init(viewers: Bool, mirror: Bool) {
        self.viewers = viewers
        self.mirror = mirror
    }
}

/// The body of POST /v1/viewing: what is on screen, the sessions and commissions of this Mac and the teammate items.
public enum ViewingReport {
    /// nil when nothing is on screen, so the caller sends nothing and the daemon's old report expires.
    public static func body(ids: [String], workIDs: [String], cloud: [CloudTeammateItem]) -> JSON? {
        guard !(ids.isEmpty && workIDs.isEmpty && cloud.isEmpty) else { return nil }
        var body: JSON = ["ids": ids]
        if !workIDs.isEmpty { body["work_ids"] = workIDs }
        if !cloud.isEmpty {
            body["cloud"] = cloud.map { ["repo": $0.repo.slug, "kind": $0.recordKind, "id": $0.recordID] as JSON }
        }
        return body
    }
}
