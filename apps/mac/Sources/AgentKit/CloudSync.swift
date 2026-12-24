import Combine
import Foundation

// Cloud sync as the Mac app sees it through its daemon (/v1/cloud): the state of sync and sign-in, the
// per-project switches, the shared rubrics, skills and memory rules with what this Mac makes of them,
// and sharing the owner's own. The daemon does the talking to the Guild cloud; the app never holds the
// cloud token. Pure models and the calls; the views are in Sources/Guild.

/// The daemon routes of cloud sync.
public enum CloudSyncPaths {
    public static let status = "/v1/cloud"
    public static let signIn = "/v1/cloud/signin"
    public static let signInPoll = "/v1/cloud/signin/poll"
    public static let signOut = "/v1/cloud/signout"
    public static let repos = "/v1/cloud/repos"
    public static let approvals = "/v1/cloud/approvals"
    public static let share = "/v1/cloud/share"
    public static let commands = "/v1/cloud/commands"
    public static let presence = "/v1/cloud/presence"
    public static let settings = "/v1/settings"

    /// The mirrored records, of one repo and kind when given.
    public static func records(repo: CloudRepo? = nil, kind: String? = nil) -> String {
        var parts = URLComponents()
        parts.path = "/v1/cloud/records"
        let items = [repo.map { URLQueryItem(name: "repo", value: $0.slug) }, kind.map { URLQueryItem(name: "kind", value: $0) }]
            .compactMap { $0 }
        parts.queryItems = items.isEmpty ? nil : items
        return parts.string ?? parts.path
    }

    /// A command sent in the repo, with its result once the owning Mac has answered.
    public static func command(_ id: String, in repo: CloudRepo) -> String {
        let cid = escaped(id)
        return "/v1/cloud/commands/\(repo.slug)/\(cid)"
    }

    /// Marks one of the owner's sessions private (never sent to the cloud) or shared.
    public static func privacy(session id: String) -> String {
        let session = escaped(id)
        return "/v1/sessions/\(session)/private"
    }

    /// A secret of a skill a synced repo shares, kept apart from the owner's own skill of that id.
    public static func sharedSecret(_ name: String, skill: String, repo: CloudRepo) -> String {
        SkillText.path(skill, secret: name) + "?repo=" + repo.slug
    }

    /// An id as one path segment.
    private static func escaped(_ id: String) -> String {
        id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? id
    }
}

// MARK: State

/// GET /v1/cloud: the state of sync, as the daemon sees it.
public struct CloudSyncStatus: Decodable, Equatable, Sendable {
    /// The cloud in use: cloud_url, else the one shipped with Guild. Empty means there is none and nothing connects.
    public let url: String
    /// Whether cloud_url overrides the cloud shipped with Guild.
    public let custom: Bool
    public let signedIn: Bool
    public let login: String
    /// How this Mac is listed to the account's other devices.
    public let machineName: String
    /// The sign-in in progress, if any.
    public let signIn: CloudSignIn?
    /// Why the last pass failed, if it did.
    public let error: String
    public let repos: [CloudRepoSync]

    enum CodingKeys: String, CodingKey {
        case url, custom, login, error, repos
        case signedIn = "signed_in"
        case machineName = "machine_name"
        case signIn = "sign_in"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = try c.lenient(.url, "")
        custom = try c.lenient(.custom, false)
        signedIn = try c.lenient(.signedIn, false)
        login = try c.lenient(.login, "")
        machineName = try c.lenient(.machineName, "")
        signIn = try c.decodeIfPresent(CloudSignIn.self, forKey: .signIn)
        error = try c.lenient(.error, "")
        repos = try c.lenient(.repos, [])
    }

    /// The projects sync is on for, each with its GitHub repo.
    public var synced: [(name: String, repo: CloudRepo)] {
        repos.compactMap { r in r.on ? r.slug.map { (r.name, $0) } : nil }
    }

    /// The project a synced GitHub repo is on this Mac.
    public func localName(of repo: CloudRepo) -> String? { synced.first { $0.repo == repo }?.name }
}

/// One project's sync.
public struct CloudRepoSync: Decodable, Equatable, Sendable, Identifiable {
    /// The project's name in the settings.
    public let name: String
    /// The GitHub repo it syncs as; nil when it cannot sync (reason says why).
    public let slug: CloudRepo?
    public let syncable: Bool
    public let reason: String
    public let on: Bool
    /// Whether its feed from the cloud is open.
    public let connected: Bool
    public let error: String

    public var id: String { name }

    enum CodingKeys: String, CodingKey { case name, slug, syncable, reason, on, connected, error }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        let text = try c.lenient(.slug, "")
        slug = text.isEmpty ? nil : CloudRepo(text)
        syncable = try c.lenient(.syncable, false)
        reason = try c.lenient(.reason, "")
        on = try c.lenient(.on, false)
        connected = try c.lenient(.connected, false)
        error = try c.lenient(.error, "")
    }

    /// The line under the project's switch.
    public var line: String {
        if !syncable { return reason.isEmpty ? "Only projects on GitHub can sync." : "Can't sync: \(reason)" }
        let repo = slug?.slug ?? ""
        if !on { return repo }
        if !error.isEmpty { return "\(repo) · \(error)" }
        return "\(repo) · " + (connected ? "In step" : "Connecting…")
    }
}

/// A GitHub sign-in in progress: the code to enter at the address.
public struct CloudSignIn: Decodable, Equatable, Sendable {
    public let userCode: String
    public let verificationURI: String
    public let expiresAt: Date?
    /// Seconds between polls.
    public let interval: Int

    enum CodingKeys: String, CodingKey {
        case interval
        case userCode = "user_code"
        case verificationURI = "verification_uri"
        case expiresAt = "expires_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        userCode = try c.decode(String.self, forKey: .userCode)
        verificationURI = try c.decode(String.self, forKey: .verificationURI)
        expiresAt = try c.time(.expiresAt)
        interval = try c.lenient(.interval, 5)
    }

    /// The page to enter the code on, when it is an https page of github.com (or a part of it); nil for anything else, so
    /// the app never opens an address the daemon was handed by something other than GitHub.
    public var gitHubLink: URL? {
        guard let parts = URLComponents(string: verificationURI), parts.scheme?.lowercased() == "https",
              parts.user == nil, parts.password == nil, parts.port == nil,
              let host = parts.host?.lowercased(), host == "github.com" || host.hasSuffix(".github.com")
        else { return nil }
        return parts.url
    }
}

/// The answer to one poll of a sign-in.
struct CloudSignInPoll: Decodable {
    var status: String
    var login: String?
    var interval: Int?
}

// MARK: Shared settings

/// What this Mac makes of a shared item.
public enum CloudSharedState: String, Sendable {
    /// It is used.
    case ready
    /// It is used, but a session given it needs secrets set on this Mac first.
    case needsSecret = "needs_secret"
    /// It runs code on this Mac or connects to a service: unused until this exact content is approved.
    case needsApproval = "needs_approval"
    /// The owner has their own of the same name, which is used instead.
    case localWins = "local_wins"
    /// It is not valid; the reason says why.
    case invalid
    /// A state this version of the app does not know.
    case unknown

    /// The state in words.
    public var title: String {
        switch self {
        case .ready: return "In use"
        case .needsSecret: return "Needs a secret"
        case .needsApproval: return "Waiting for your approval"
        case .localWins: return "Your own is used instead"
        case .invalid: return "Not used"
        case .unknown: return "Unknown"
        }
    }
}

/// One item of a synced repo's shared settings (GET /v1/cloud/approvals), and what this Mac makes of it.
public struct CloudSharedItem: Decodable, Equatable, Sendable, Identifiable {
    /// The project's name on this Mac, and the GitHub repo that shares it.
    public let repo: String
    public let slug: CloudRepo?
    /// rubric, skill or memory_rule.
    public let kind: String
    /// A rubric's use and file; a skill's id.
    public let use: String
    public let file: String
    public let skillID: String
    public let name: String
    /// What it is, to read before approving: the rubric's text, the skill's settings or the memory rule.
    public let content: String
    public let sha256: String
    public let needsApproval: Bool
    public let approved: Bool
    public let state: CloudSharedState
    public let reason: String
    /// Who last changed the repo's shared settings.
    public let login: String

    /// Unique even for an item shared twice under one name (the second is invalid).
    public var id: String { [slug?.slug ?? repo, kind, use, file, skillID, sha256].joined(separator: "|") }

    enum CodingKeys: String, CodingKey {
        case repo, slug, kind, use, file, name, content, sha256, approved, state, reason, login
        case skillID = "id"
        case needsApproval = "needs_approval"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        repo = try c.lenient(.repo, "")
        slug = CloudRepo(try c.lenient(.slug, ""))
        kind = try c.decode(String.self, forKey: .kind)
        use = try c.lenient(.use, "")
        file = try c.lenient(.file, "")
        skillID = try c.lenient(.skillID, "")
        name = try c.lenient(.name, "")
        content = try c.lenient(.content, "")
        sha256 = try c.lenient(.sha256, "")
        needsApproval = try c.lenient(.needsApproval, false)
        approved = try c.lenient(.approved, false)
        state = CloudSharedState(rawValue: try c.lenient(.state, "")) ?? .unknown
        reason = try c.lenient(.reason, "")
        login = try c.lenient(.login, "")
    }

    /// What kind of thing it is, in words.
    public var kindTitle: String {
        switch kind {
        case CloudShareItem.rubricKind: return file.hasSuffix(".py") ? "Script" : "Rubric"
        case CloudShareItem.skillKind: return "Skill"
        case CloudShareItem.memoryRuleKind: return "Memory rules"
        default: return kind
        }
    }

    /// The Keychain secrets a shared skill refers to (keychain:NAME anywhere in its settings), by name, in the order they
    /// first appear. They are set on this Mac for this repo's copy of the skill alone.
    public var secretNames: [String] {
        guard kind == CloudShareItem.skillKind, let value = try? JSONDecoder().decode(JSONValue.self, from: Data(content.utf8)) else { return [] }
        var names: [String] = []
        func walk(_ v: JSONValue) {
            switch v {
            case .string(let s) where s.hasPrefix(SkillRefs.keychain):
                let name = String(s.dropFirst(SkillRefs.keychain.count))
                if !name.isEmpty && !names.contains(name) { names.append(name) }
            case .array(let a): a.forEach(walk)
            case .object(let o): o.keys.sorted().forEach { walk(o[$0]!) }
            default: break
            }
        }
        walk(value)
        return names
    }
}

private struct CloudSharedItems: Decodable {
    var items: [CloudSharedItem]

    enum CodingKeys: String, CodingKey { case items }

    init(from decoder: Decoder) throws {
        items = try decoder.container(keyedBy: CodingKeys.self).lenient(.items, [])
    }
}

/// One of the owner's own things that can be shared with a synced repo (POST /v1/cloud/share).
public enum CloudShareItem: Equatable, Sendable {
    case rubric(use: String, file: String)
    case skill(id: String)
    /// The project's memory rules (its name, aliases and the folders memory leaves out). Shared with a repo, it is that
    /// repo's project's own rules.
    case memoryRule

    static let rubricKind = "rubric"
    static let skillKind = "skill"
    static let memoryRuleKind = "memory_rule"

    var kind: String {
        switch self {
        case .rubric: return Self.rubricKind
        case .skill: return Self.skillKind
        case .memoryRule: return Self.memoryRuleKind
        }
    }

    /// Whether a shared item is this one.
    func isShared(as item: CloudSharedItem) -> Bool {
        guard item.kind == kind else { return false }
        switch self {
        case let .rubric(use, file): return item.use == use && item.file == file
        case let .skill(id): return item.skillID == id
        case .memoryRule: return true
        }
    }

    /// The body of POST /v1/cloud/share.
    func request(repo: CloudRepo, remove: Bool) -> JSON {
        var body: JSON = ["repo": repo.slug, "kind": kind]
        switch self {
        case let .rubric(use, file): body["use"] = use; body["file"] = file
        case let .skill(id): body["id"] = id
        case .memoryRule: break
        }
        if remove { body["remove"] = true }
        return body
    }
}

/// A synced repo an item can be shared with, and whether it already is.
public struct CloudShareTarget: Identifiable, Equatable, Sendable {
    public let repo: CloudRepo
    /// The project's name on this Mac.
    public let project: String
    public let shared: Bool
    public var id: String { repo.slug }
}

// MARK: The pane

/// Settings > Cloud sync, and the Share with repo menus: loads the state, signs in with GitHub's device flow, turns sync
/// on and off per project, approves shared code, sets shared skills' secrets, marks sessions private and shares the
/// owner's own items. Every failure lands in `error`, in words.
@MainActor
public final class CloudSyncModel: ObservableObject {
    @Published public private(set) var status: CloudSyncStatus?
    /// Every item the synced repos share.
    @Published public private(set) var shared: [CloudSharedItem] = []
    /// The sign-in in progress: the code to enter on GitHub.
    @Published public private(set) var signIn: CloudSignIn?
    @Published public private(set) var busy = false
    @Published public var error = ""

    private let daemon: DaemonTransport
    private let wait: @Sendable (Duration) async throws -> Void
    /// Whether a sign-in is being polled: one poll at a time, whoever asks (a button press, a view coming back, two views).
    private var polling = false
    /// The resumeSignIn calls waiting for the poll in progress to end.
    private var pollEnded: [CheckedContinuation<Void, Never>] = []
    /// The pending quiet reload (refresh), so a burst of changes reads the daemon once.
    private var refreshing: Task<Void, Never>?

    /// Takes the daemon and the wait between sign-in polls (tests pass one that returns at once).
    public init(daemon: DaemonTransport, wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.daemon = daemon
        self.wait = wait
    }

    /// Reads the state and the shared items.
    public func load() async {
        await run {
            try await self.reloadStatus()
            try await self.reloadShared()
        }
    }

    /// Reads the state and the shared items again once a burst of changes has settled, for a change the daemon made on its own
    /// (a record mirrored, a feed connected). Unlike `load` it never marks the model busy, so the buttons of the pane stay as
    /// they are, and it publishes only what differs, so nothing redraws when nothing changed. Does nothing before the first
    /// load. A failed read is reported; a good one leaves the error of an earlier action alone.
    public func refresh() {
        guard status != nil else { return }
        refreshing?.cancel()
        refreshing = Task { [wait] in
            do { try await wait(.milliseconds(300)) } catch { return }
            if Task.isCancelled { return }
            do {
                let st = try self.decode(CloudSyncStatus.self, await self.daemon.get(CloudSyncPaths.status))
                let items = try self.decode(CloudSharedItems.self, await self.daemon.get(CloudSyncPaths.approvals)).items
                if Task.isCancelled { return }
                if st != self.status { self.status = st }
                if self.signIn == nil && st.signIn != nil { self.signIn = st.signIn }
                if items != self.shared { self.shared = items }
            } catch {
                if !Task.isCancelled { self.error = CloudSyncModel.words(error) }
            }
        }
    }

    /// Waits for the pending refresh, if any (tests).
    func settleRefresh() async { await refreshing?.value }

    /// Saves another cloud's address; empty goes back to the cloud shipped with Guild. The daemon checks it.
    public func saveURL(_ text: String) async {
        await run {
            _ = try await self.daemon.post(CloudSyncPaths.settings,
                                           ["key": "cloud_url", "value": settingText(text.trimmingCharacters(in: .whitespacesAndNewlines))])
            try await self.reloadStatus()
        }
    }

    /// Starts GitHub's device flow, shows the code, and polls until the code is entered, turned down or expires. Does
    /// nothing while a sign-in is being polled.
    public func startSignIn() async {
        guard !polling else { return }
        let started = await run { self.signIn = try await self.decode(CloudSignIn.self, self.daemon.post(CloudSyncPaths.signIn, nil)) }
        if started { await pollSignIn() }
    }

    /// Polls the sign-in in progress if a code is pending, the way pollSignIn does. While another call polls it, this
    /// waits for that one to stop and then takes over if the code is still pending, so a view that appears before the
    /// one it replaces has gone (and cancelled its poll) keeps the sign-in going.
    public func resumeSignIn() async {
        while polling {
            await withCheckedContinuation { pollEnded.append($0) }
            if Task.isCancelled { return }
        }
        await pollSignIn()
    }

    /// Polls the sign-in in progress, no faster than GitHub asks, until it ends or the task is cancelled. Does nothing
    /// while another call polls it.
    public func pollSignIn() async {
        guard var interval = signIn?.interval, !polling else { return }
        polling = true
        defer {
            polling = false
            let waiting = pollEnded
            pollEnded = []
            waiting.forEach { $0.resume() }
        }
        while signIn != nil {
            do { try await wait(.seconds(max(interval, 1))) } catch { return }
            let poll: CloudSignInPoll
            do {
                poll = try await decode(CloudSignInPoll.self, daemon.post(CloudSyncPaths.signInPoll, nil))
            } catch {
                signIn = nil
                self.error = CloudSyncModel.words(error)
                return
            }
            switch poll.status {
            case "pending":
                interval = poll.interval ?? interval
                continue // keep polling
            case "expired":
                error = "The code expired before it was entered. Sign in again."
            case "denied":
                error = "The sign-in was turned down on GitHub."
            default: // signed in, or no sign-in left to poll
                error = ""
            }
            signIn = nil
            do { try await reloadStatus() } catch { self.error = CloudSyncModel.words(error) }
        }
    }

    public func signOut() async {
        await run {
            self.signIn = nil
            self.status = try await self.decode(CloudSyncStatus.self, self.daemon.post(CloudSyncPaths.signOut, nil))
        }
    }

    /// Turns sync on or off for a project.
    public func setRepo(_ name: String, on: Bool) async {
        await run {
            self.status = try await self.decode(CloudSyncStatus.self, self.daemon.post(CloudSyncPaths.repos, ["repo": name, "on": on]))
        }
    }

    /// Approves (or withdraws the approval of) this exact content of a shared item.
    public func approve(_ item: CloudSharedItem, _ approved: Bool) async {
        await run {
            self.shared = try await self.decode(CloudSharedItems.self,
                                                self.daemon.post(CloudSyncPaths.approvals, ["sha256": item.sha256, "approved": approved])).items
        }
    }

    /// Sets a secret of a shared skill, for that repo's copy alone.
    public func setSecret(_ name: String, of item: CloudSharedItem, to value: String) async {
        guard let repo = item.slug else { return }
        await run {
            _ = try await self.daemon.call("PUT", CloudSyncPaths.sharedSecret(name, skill: item.skillID, repo: repo), ["value": value])
            try await self.reloadShared()
        }
    }

    /// Marks one of the owner's sessions private (it leaves the cloud) or shared.
    public func setPrivate(session id: String, _ isPrivate: Bool) async {
        await run { _ = try await self.daemon.post(CloudSyncPaths.privacy(session: id), ["private": isPrivate]) }
    }

    /// The synced repos an item can be shared with, each marked when it already is.
    public func targets(for item: CloudShareItem) -> [CloudShareTarget] {
        (status?.synced ?? []).map { project in
            CloudShareTarget(repo: project.repo, project: project.name,
                             shared: shared.contains { $0.slug == project.repo && item.isShared(as: $0) })
        }
    }

    /// Shares an item with a synced repo, or stops sharing it.
    public func share(_ item: CloudShareItem, with target: CloudShareTarget) async {
        await run {
            _ = try await self.daemon.post(CloudSyncPaths.share, item.request(repo: target.repo, remove: target.shared))
            try await self.reloadShared()
        }
    }

    private func reloadStatus() async throws {
        let st = try await decode(CloudSyncStatus.self, daemon.get(CloudSyncPaths.status))
        status = st
        if signIn == nil { signIn = st.signIn }
    }

    private func reloadShared() async throws {
        shared = try await decode(CloudSharedItems.self, daemon.get(CloudSyncPaths.approvals)).items
    }

    /// Runs a call, marking the model busy, and puts any failure in `error`. Reports whether it worked.
    @discardableResult
    private func run(_ body: @MainActor () async throws -> Void) async -> Bool {
        busy = true
        defer { busy = false }
        do {
            try await body()
            error = ""
            return true
        } catch {
            self.error = CloudSyncModel.words(error)
            return false
        }
    }

    private func decode<T: Decodable>(_ type: T.Type, _ data: Data) throws -> T {
        try JSONDecoder().decode(type, from: data)
    }

    /// A failure in words: the cloud's refusals said plainly, anything else as the daemon put it.
    public static func words(_ error: Error) -> String {
        guard let daemon = error as? DaemonError else {
            return error is DecodingError ? "The answer from Guild could not be read." : error.localizedDescription
        }
        switch daemon.payload["code"] as? String {
        case "github": return "GitHub did not accept your sign-in. Sign in again in Settings, Cloud sync."
        case "repo": return "Your GitHub account can't do that in this repo. Sending things to a teammate's work needs write access."
        case "github_unreachable": return "GitHub could not be reached to check your access. Try again in a moment."
        default: return daemon.description
        }
    }
}
