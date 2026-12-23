import AgentKit
import Foundation
import XCTest
@testable import GuildMobileKit

/// A Guild cloud that answers from tables and records every call, with the access token it was
/// signed with. Calls signed with a refused token fail as GitHub's refusal does. Each feed stays
/// open until the test ends it; the test sends events down it.
final class StubCloud: @unchecked Sendable {
    struct Sent: Equatable {
        let action: CloudAction
        let target: String
        let repo: CloudRepo
        let idemKey: String
        let token: String
    }

    /// A presence put, as the cloud took it.
    struct PresencePut: Equatable {
        let repo: CloudRepo
        let deviceID: String
        let device: CloudDevice
        let items: [CloudPresenceItem]
    }

    struct Feed {
        let repo: CloudRepo
        let after: String
        let token: String
        let continuation: AsyncStream<CloudFeedEvent>.Continuation
    }

    private let lock = NSLock()
    private var refused: Set<String> = []
    private var machineAnswer: Result<[CloudMachine], Error> = .success([])
    private var stored: [CloudRepo: [RawRecord]] = [:]
    private var recordErrors: [CloudRepo: Error] = [:]
    private var commands: [String: CloudCommand] = [:]
    private var sendErrors: [Error] = []
    private var lookupError: Error?
    private var sendGate: [CheckedContinuation<Void, Never>]?
    private var log: [String] = []
    private var sentLog: [Sent] = []
    private var feedLog: [Feed] = []
    private var made: [String] = []
    private var meAnswer: Result<CloudMe, Error> = .success(Samples.decode(["login": "alice", "id": 1]))
    private var presenceErrors: [CloudRepo: Error] = [:]
    private var presenceAnswer: [CloudViewer] = []
    private var presenceLog: [PresencePut] = []
    private var pushLog: [String] = []
    private var replies: [String: Result<CloudReply, Error>] = [:]
    private var replier: (@Sendable (CloudCommand) -> CloudReply?)?

    /// Makes clients of this cloud, as the app's ClientMaker does.
    var makeClient: ClientMaker {
        { [self] _, token in
            lock.withLock { made.append(token) }
            return Client(cloud: self, token: token)
        }
    }

    // MARK: Setting it up

    /// Fails every call signed with token as GitHub's refusal does.
    func refuse(_ token: String) { lock.withLock { _ = refused.insert(token) } }

    func answerMachines(_ machines: [CloudMachine]) { lock.withLock { machineAnswer = .success(machines) } }
    func failMachines(_ error: Error) { lock.withLock { machineAnswer = .failure(error) } }

    /// Who the cloud says is signed in; alice unless set.
    func answerMe(_ login: String) { lock.withLock { meAnswer = .success(Samples.decode(["login": login, "id": 1])) } }
    func failMe(_ error: Error) { lock.withLock { meAnswer = .failure(error) } }

    /// Every presence put in repo fails with error, until it is set to nil.
    func failPresence(in repo: CloudRepo, _ error: Error?) { lock.withLock { presenceErrors[repo] = error } }
    /// Who a presence put answers is looking.
    func answerPresence(_ viewers: [CloudViewer]) { lock.withLock { presenceAnswer = viewers } }

    /// Adds records to repo, as Macs wrote them.
    func store(_ records: [RawRecord], in repo: CloudRepo) { lock.withLock { stored[repo, default: []] += records } }
    func failRecords(in repo: CloudRepo, _ error: Error) { lock.withLock { recordErrors[repo] = error } }

    /// Every command lookup fails with error, until it is set to nil.
    func failLookups(_ error: Error?) { lock.withLock { lookupError = error } }

    /// The next send fails with error.
    func failNextSend(_ error: Error) { lock.withLock { sendErrors.append(error) } }

    /// Holds every send that arrives until releaseSends.
    func holdSends() { lock.withLock { sendGate = [] } }

    func releaseSends() {
        let waiting = lock.withLock {
            defer { sendGate = nil }
            return sendGate ?? []
        }
        waiting.forEach { $0.resume() }
    }

    /// Gives command id its result, as its Mac does, and returns it as the feed sends it.
    @discardableResult
    func finish(_ id: String, _ status: CloudCommandStatus, message: String = "", workID: String = "") -> CloudCommand {
        lock.withLock {
            let old = commands[id]!
            let done = Samples.command(id: old.id, target: old.targetID, action: old.request!, status: status, message: message,
                                       workID: workID)
            commands[id] = done
            return done
        }
    }

    /// What the cloud answers for command id's reply, as its Mac wrote it; none until set.
    func answerReply(_ id: String, _ reply: CloudReply) { lock.withLock { replies[id] = .success(reply) } }
    /// Every look for command id's reply fails with error.
    func failReply(_ id: String, _ error: Error) { lock.withLock { replies[id] = .failure(error) } }
    /// Answers each command made from now on with what reply returns for it, as a Mac that writes its reply at once; nil
    /// (or no replier) leaves it unanswered.
    func answerEachCommand(_ reply: (@Sendable (CloudCommand) -> CloudReply?)?) { lock.withLock { replier = reply } }

    // MARK: What happened

    /// Every call, as "<name> <token>" (and the repo, for repo calls).
    var calls: [String] { lock.withLock { log } }
    var sent: [Sent] { lock.withLock { sentLog } }
    var feeds: [Feed] { lock.withLock { feedLog } }
    /// Every presence put the cloud took, in order (refused ones are not taken).
    var presencePuts: [PresencePut] { lock.withLock { presenceLog } }
    /// Every push call, as "register <repo> <device>" or "unregister <repo> <device>".
    var pushCalls: [String] { lock.withLock { pushLog } }
    /// The tokens clients were made with, in order.
    var clientTokens: [String] { lock.withLock { made } }

    /// The newest feed opened for repo.
    func feed(_ repo: CloudRepo) -> Feed? { feeds.last { $0.repo == repo } }

    // MARK: The client

    struct Client: CloudAPI {
        let cloud: StubCloud
        let token: String

        func machines() async throws -> [CloudMachine] {
            try cloud.signed("machines", token).get()
            return try cloud.lock.withLock { cloud.machineAnswer }.get()
        }

        func records(_ repo: CloudRepo, after: Int64, limit: Int) async throws -> CloudRecordPage {
            try cloud.signed("records \(repo) after=\(after) limit=\(limit)", token).get()
            return try cloud.lock.withLock {
                if let error = cloud.recordErrors[repo] { throw error }
                let page = (cloud.stored[repo] ?? []).filter { $0.seq > after }.sorted { $0.seq < $1.seq }.prefix(limit)
                return Samples.decode(["records": page.map(\.json), "next": page.last?.seq ?? after])
            }
        }

        func send(_ action: CloudAction, to target: String, in repo: CloudRepo, idemKey: String) async throws -> CloudCommand {
            try cloud.signed("send \(repo)", token).get()
            await cloud.waitAtGate(Sent(action: action, target: target, repo: repo, idemKey: idemKey, token: token))
            return try cloud.lock.withLock {
                if !cloud.sendErrors.isEmpty { throw cloud.sendErrors.removeFirst() }
                // The same key returns the command already made, as the cloud does.
                let id = "cmd-\(idemKey)"
                if let known = cloud.commands[id] { return known }
                let command = Samples.command(id: id, target: target, action: action)
                cloud.commands[id] = command
                if let reply = cloud.replier?(command) { cloud.replies[id] = .success(reply) }
                return command
            }
        }

        func command(_ id: String, in repo: CloudRepo) async throws -> CloudCommand {
            try cloud.signed("command \(id)", token).get()
            return try cloud.lock.withLock {
                if let error = cloud.lookupError { throw error }
                guard let command = cloud.commands[id] else { throw CloudError.notFound("") }
                return command
            }
        }

        func reply(_ commandID: String) async throws -> CloudReply? {
            try cloud.signed("reply \(commandID)", token).get()
            return try cloud.lock.withLock { cloud.replies[commandID] }?.get()
        }

        func me() async throws -> CloudMe {
            try cloud.signed("me", token).get()
            return try cloud.lock.withLock { cloud.meAnswer }.get()
        }

        func putPresence(_ repo: CloudRepo, deviceID: String, device: CloudDevice,
                         items: [CloudPresenceItem]) async throws -> [CloudViewer] {
            try cloud.signed("presence \(repo)", token).get()
            return try cloud.lock.withLock {
                if let error = cloud.presenceErrors[repo] { throw error }
                cloud.presenceLog.append(PresencePut(repo: repo, deviceID: deviceID, device: device, items: items))
                return cloud.presenceAnswer
            }
        }

        func registerPush(_ repo: CloudRepo, _ device: CloudPushDevice) async throws {
            try cloud.signed("push \(repo)", token).get()
            cloud.lock.withLock { cloud.pushLog.append("register \(repo) \(device.deviceID)") }
        }

        func unregisterPush(_ repo: CloudRepo, deviceID: String) async throws {
            try cloud.signed("unpush \(repo)", token).get()
            cloud.lock.withLock { cloud.pushLog.append("unregister \(repo) \(deviceID)") }
        }

        func feed(_ repo: CloudRepo, machineID: String, after lastEventID: String) -> AsyncStream<CloudFeedEvent> {
            let refused = cloud.lock.withLock {
                cloud.log.append("feed \(repo) after=\(lastEventID) \(token)")
                return cloud.refused.contains(token)
            }
            return AsyncStream { continuation in
                if refused {
                    continuation.yield(.ended(.signInAgain))
                    continuation.finish()
                    return
                }
                cloud.lock.withLock {
                    cloud.feedLog.append(Feed(repo: repo, after: lastEventID, token: token, continuation: continuation))
                }
            }
        }
    }

    /// Logs a call and says whether its token is refused.
    private func signed(_ call: String, _ token: String) -> Result<Void, Error> {
        lock.withLock {
            log.append("\(call) \(token)")
            return refused.contains(token) ? .failure(CloudError.signInAgain) : .success(())
        }
    }

    private func waitAtGate(_ sent: Sent) async {
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            let held = lock.withLock {
                sentLog.append(sent)
                guard sendGate != nil else { return false }
                sendGate!.append(continuation)
                return true
            }
            if !held { continuation.resume() }
        }
    }

    /// Ends every feed, so no task is left reading one.
    func endFeeds() { feeds.forEach { $0.continuation.finish() } }
}

/// GitHub's device flow: a fixed code, then whatever the test resolves; refreshes answer from a
/// script, and can be held until the test lets them go.
final class StubAuth: GitHubAuth, @unchecked Sendable {
    static let code = GitHubDeviceCode(deviceCode: "device-secret", userCode: "WDJB-MJHT",
                                       verificationURI: URL(string: "https://github.com/login/device")!,
                                       expiresIn: 900, interval: 5)

    private let lock = NSLock()
    private var pending: CheckedContinuation<GitHubTokens, Error>?
    private var early: Result<GitHubTokens, Error>?
    private var refreshAnswer: Result<GitHubTokens, Error> = .success(Samples.freshTokens)
    private var refreshLog: [String] = []
    private var refreshGate: [CheckedContinuation<Void, Never>]?

    func start() async throws -> GitHubDeviceCode { Self.code }

    func tokens(for code: GitHubDeviceCode) async throws -> GitHubTokens {
        try await withCheckedThrowingContinuation { continuation in
            let ready: Result<GitHubTokens, Error>? = lock.withLock {
                if let early { return early }
                pending = continuation
                return nil
            }
            if let ready { continuation.resume(with: ready) }
        }
    }

    /// Ends the wait for approval with tokens or an error.
    func resolve(_ result: Result<GitHubTokens, Error>) {
        let waiting: CheckedContinuation<GitHubTokens, Error>? = lock.withLock {
            defer { pending = nil }
            if pending == nil { early = result }
            return pending
        }
        waiting?.resume(with: result)
    }

    func refresh(_ refreshToken: String) async throws -> GitHubTokens {
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            let held = lock.withLock {
                refreshLog.append(refreshToken)
                guard refreshGate != nil else { return false }
                refreshGate!.append(continuation)
                return true
            }
            if !held { continuation.resume() }
        }
        return try lock.withLock { refreshAnswer }.get()
    }

    func answerRefresh(_ result: Result<GitHubTokens, Error>) { lock.withLock { refreshAnswer = result } }

    /// The refresh tokens refreshes were asked with.
    var refreshes: [String] { lock.withLock { refreshLog } }

    func holdRefreshes() { lock.withLock { refreshGate = [] } }

    func releaseRefreshes() {
        let waiting = lock.withLock {
            defer { refreshGate = nil }
            return refreshGate ?? []
        }
        waiting.forEach { $0.resume() }
    }
}

/// GitHub's open pull requests, answered from a table: what each repo lists, or why it can't. It
/// records every ask with its token, and holds a repo's asks until the test lets them go.
final class StubPulls: GitHubPulls, @unchecked Sendable {
    private let lock = NSLock()
    private var answers: [CloudRepo: Result<[MendPR], Error>] = [:]
    private var held: [CloudRepo: [CheckedContinuation<Void, Never>]] = [:]
    private var log: [String] = []

    /// What repo lists; nothing until set.
    func answer(_ repo: CloudRepo, _ prs: [MendPR]) { lock.withLock { answers[repo] = .success(prs) } }
    /// Every ask for repo fails with error.
    func fail(_ repo: CloudRepo, _ error: Error) { lock.withLock { answers[repo] = .failure(error) } }

    /// Every ask, as "<repo> <token>".
    var asks: [String] { lock.withLock { log } }

    /// Holds every ask for repo that arrives until release.
    func hold(_ repo: CloudRepo) { lock.withLock { held[repo] = [] } }

    func release(_ repo: CloudRepo) {
        let waiting = lock.withLock { held.removeValue(forKey: repo) ?? [] }
        waiting.forEach { $0.resume() }
    }

    /// Lets every held ask go, so none is left waiting when the test ends.
    func releaseAll() { lock.withLock { Array(held.keys) }.forEach(release) }

    func openPulls(in repo: CloudRepo, token: String) async throws -> [MendPR] {
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            let waits = lock.withLock {
                log.append("\(repo) \(token)")
                guard held[repo] != nil else { return false }
                held[repo]!.append(continuation)
                return true
            }
            if !waits { continuation.resume() }
        }
        return try lock.withLock { answers[repo] ?? .success([]) }.get()
    }
}

/// A clock for waits that never pass by themselves: each wait is held until the test ticks, and
/// ends at once when its task is cancelled.
final class StubTicker: @unchecked Sendable {
    private let lock = NSLock()
    private var waiting: [UUID: CheckedContinuation<Void, Error>] = [:]
    private var log: [Duration] = []

    /// The wait to hand to what is tested.
    var wait: @Sendable (Duration) async throws -> Void {
        { [self] duration in try await hold(duration) }
    }

    /// How long each wait asked for, in order.
    var waits: [Duration] { lock.withLock { log } }
    /// How many waits are held now.
    var held: Int { lock.withLock { waiting.count } }

    /// Lets every held wait end.
    func tick() {
        let all = lock.withLock {
            defer { waiting = [:] }
            return Array(waiting.values)
        }
        all.forEach { $0.resume() }
    }

    private func hold(_ duration: Duration) async throws {
        let id = UUID()
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
                let cancelled = lock.withLock {
                    log.append(duration)
                    if Task.isCancelled { return true }
                    waiting[id] = continuation
                    return false
                }
                if cancelled { continuation.resume(throwing: CancellationError()) }
            }
        } onCancel: {
            lock.withLock { waiting.removeValue(forKey: id) }?.resume(throwing: CancellationError())
        }
    }
}

/// A clock the test moves by hand.
final class StubClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current = Date(timeIntervalSince1970: 1_800_000_000)

    var now: Date {
        get { lock.withLock { current } }
        set { lock.withLock { current = newValue } }
    }
}

/// The Keychain as a dictionary.
final class MemorySecrets: SecretStore {
    private(set) var values: [SecretKey: String] = [:]

    func secret(_ key: SecretKey) -> String? { values[key] }
    func setSecret(_ value: String, _ key: SecretKey) throws { values[key] = value }
    func removeSecret(_ key: SecretKey) { values[key] = nil }
}

/// A record as the cloud sends it: its JSON, which the records pages are made of, and its
/// decoded form, which the feed carries.
struct RawRecord: @unchecked Sendable {
    let json: [String: Any]

    var record: CloudRecord { Samples.decode(json) }
    var seq: Int64 { json["seq"] as! Int64 }
}

/// Wire values as the cloud sends them, decoded the way the app decodes them.
enum Samples {
    static let cloudURL = URL(string: "https://d111111abcdef8.cloudfront.net")!
    static let tokens = GitHubTokens(accessToken: "ghu_old", refreshToken: "ghr_old")
    static let freshTokens = GitHubTokens(accessToken: "ghu_new", refreshToken: "ghr_new")
    static let shop = CloudRepo("octo/shop")!
    static let docs = CloudRepo("octo/docs")!

    static func decode<T: Decodable>(_ json: Any) -> T {
        try! JSONDecoder().decode(T.self, from: JSONSerialization.data(withJSONObject: json))
    }

    static func machine(_ id: String, name: String, repos: [CloudRepo]) -> CloudMachine {
        decode(["machine_id": id, "name": name, "repos": repos.map(\.slug)])
    }

    static func record(_ kind: String, _ id: String, seq: Int64, body: [String: Any]?, login: String = "alice") -> RawRecord {
        var json: [String: Any] = ["kind": kind, "id": id, "machine_id": "m-\(login)", "login": login,
                                   "version": seq, "seq": seq, "deleted": body == nil]
        json["body"] = body ?? NSNull()
        return RawRecord(json: json)
    }

    static func question(entry: Int64, _ text: String, options: [String] = []) -> [String: Any] {
        ["entry": entry, "text": text, "context": "For checkout", "options": options, "class": "product"]
    }

    static func work(_ id: String, seq: Int64, title: String = "Checkout", phase: String = "implementing",
                     status: String = "open", questions: [[String: Any]] = [], plan: Int? = nil,
                     entries: [[String: Any]] = [], updated: String = "2026-12-21T10:00:00Z", login: String = "alice",
                     extra: [String: Any] = [:]) -> RawRecord {
        var body: [String: Any] = ["id": id, "title": title, "objective": "Build it", "repo_slug": "octo/shop",
                                   "kind": "commission", "phase": phase, "status": status, "spend_usd": 1.5,
                                   "autonomy": 1, "questions": questions, "entries": entries, "updated_at": updated]
        body["plan"] = plan.map { ["version": $0, "body": "# Plan v\($0)"] } ?? NSNull()
        body.merge(extra) { _, new in new }
        return record("work", id, seq: seq, body: body, login: login)
    }

    static func session(_ id: String, seq: Int64, name: String = "Fix the footer", status: String = "working",
                        workID: String = "", updated: String = "2026-12-21T10:00:00Z",
                        permissions: [[String: Any]] = [], closed: Bool = false, login: String = "alice",
                        extra: [String: Any] = [:]) -> RawRecord {
        record("session", id, seq: seq, body: ["id": id, "name": name, "status": status, "agent": "claude",
                                               "model": "sonnet", "work_id": workID, "updated_at": updated,
                                               "pending_permissions": permissions, "closed": closed].merging(extra) { $1 }, login: login)
    }

    static func todo(_ id: String, seq: Int64, title: String = "Buy milk", notes: String = "", done: Bool = false,
                     workID: String = "", sessionID: String = "", updated: String = "2026-12-21T10:00:00Z",
                     login: String = "alice") -> RawRecord {
        record("todo", id, seq: seq, body: ["id": id, "title": title, "notes": notes, "done": done, "work_id": workID,
                                            "session_id": sessionID, "updated_at": updated], login: login)
    }

    /// A memory record of the repo's project, as a Mac shares it; recorded by login.
    static func memory(_ id: String, seq: Int64, label: String = "Decision", name: String, summary: String = "",
                       aliases: [String] = [], status: String = "active", login: String = "alice",
                       updated: String = "2026-12-21T10:00:00Z") -> RawRecord {
        record("memory", id, seq: seq, body: ["label": label, "key": id, "name": name, "summary": summary,
                                              "aliases": aliases, "props": [:] as [String: Any], "status": status,
                                              "confidence": 0.9, "created_at": updated, "updated_at": updated,
                                              "login": login], login: login)
    }

    /// A step a session waits to be allowed, as its Mac lists it.
    static func permission(_ id: String, tool: String = "Bash", summary: String = "ls") -> [String: Any] {
        ["id": id, "tool": tool, "summary": summary]
    }

    static func chat(_ session: String, _ index: Int, seq: Int64, role: String = "assistant",
                     parts: [[String: Any]]) -> RawRecord {
        record("chat", "\(session)/\(index)", seq: seq,
               body: ["session_id": session, "index": index, "role": role, "at": "2026-12-21T10:00:00Z", "parts": parts])
    }

    /// Someone looking at an item, as the cloud's presence lists them.
    static func viewer(_ login: String, device: CloudDevice = .mac, kind: String = "work", id: String,
                       machineID: String? = nil, active: Bool = false, repo: CloudRepo = shop) -> CloudViewer {
        decode(["repo": repo.slug, "login": login, "machine_id": machineID ?? "m-\(login)", "device": device.rawValue,
                "kind": kind, "id": id, "active": active])
    }

    static func command(id: String, target: String, action: CloudAction, status: CloudCommandStatus = .pending,
                        message: String = "", workID: String = "") -> CloudCommand {
        decode(["id": id, "kind": action.targetKind, "target_id": target, "action": action.name, "args": args(action),
                "login": "octocat", "status": status.rawValue, "message": message, "work_id": workID])
    }

    /// A Mac's reply to a session.ship_text command: the drafted texts, or why it couldn't.
    static func shipTextReply(_ commandID: String, title: String = "", body: String = "", error: String = "") -> CloudReply {
        decode(["command_id": commandID, "kind": "ship.text", "status": error.isEmpty ? "ok" : "error", "error": error,
                "body": error.isEmpty ? ["title": title, "body": body] as Any : NSNull() as Any, "machine_id": "m1"])
    }

    /// A Mac's reply to an analytics.report command: the route's JSON, or why it couldn't.
    static func analyticsReply(_ commandID: String, body: Any, error: String? = nil) -> CloudReply {
        decode(["command_id": commandID, "kind": "analytics.report", "status": error == nil ? "ok" : "error", "error": error ?? "",
                "body": error == nil ? body : NSNull(), "machine_id": "m1"])
    }

    /// A Mac's reply to a machine.options command: its models (id, tool, name), the efforts of each tool and the repo's
    /// branches, or why it couldn't.
    static func optionsReply(_ commandID: String, models: [[String: Any]] = [], efforts: [String: [String]] = [:],
                             branches: [String] = [], policy: [String: Any]? = nil, error: String? = nil) -> CloudReply {
        var body: [String: Any] = ["tools": Array(Set(models.compactMap { $0["tool"] as? String })).sorted(), "models": models,
                                   "efforts": efforts, "branches": branches]
        body["policy"] = policy
        return decode(["command_id": commandID, "kind": "machine.options", "status": error == nil ? "ok" : "error",
                       "error": error ?? "", "body": error == nil ? body as Any : NSNull() as Any, "machine_id": "m1"])
    }

    /// An action's arguments as the cloud stores them.
    static func args(_ action: CloudAction) -> [String: Any] {
        try! JSONSerialization.jsonObject(with: action.encodedArgs()) as! [String: Any]
    }
}

/// A fresh, empty UserDefaults suite, removed when the test ends.
@MainActor
func isolatedDefaults(_ test: XCTestCase) -> UserDefaults {
    let name = "GuildMobileKitTests.\(UUID().uuidString)"
    let defaults = UserDefaults(suiteName: name)!
    test.addTeardownBlock { UserDefaults.standard.removePersistentDomain(forName: name) }
    return defaults
}

/// Polls condition until it holds, giving the main actor's other tasks a turn in between.
@MainActor
func eventually(_ what: String, timeout: Duration = .seconds(15), _ condition: () -> Bool,
                file: StaticString = #filePath, line: UInt = #line) async {
    let clock = ContinuousClock()
    let deadline = clock.now + timeout
    while !condition() {
        if clock.now > deadline {
            XCTFail("timed out waiting for \(what)", file: file, line: line)
            return
        }
        await Task.yield()
    }
}

/// The phone's pieces over a stub cloud and a stub GitHub, signed in unless asked not to be.
/// Everything it starts ends with the test.
@MainActor
final class Rig {
    let secrets = MemorySecrets()
    let defaults: UserDefaults
    let credentials: CredentialStore
    let cloud = StubCloud()
    let auth = StubAuth()
    let pulls = StubPulls()
    /// The pause between presence puts; tests tick it.
    let ticker = StubTicker()
    /// The clock the link reads; tests move it.
    nonisolated(unsafe) var now = Date(timeIntervalSince1970: 1_800_000_000)
    /// What each end of the sign-in said.
    private(set) var signedOut: [String] = []
    private var homes: [HomeModel] = []

    init(_ test: XCTestCase, signedIn: Bool = true, tokens: GitHubTokens = Samples.tokens) {
        defaults = isolatedDefaults(test)
        credentials = CredentialStore(secrets: secrets, defaults: defaults)
        if signedIn {
            try! credentials.saveTokens(tokens)
            credentials.saveCloudURL(Samples.cloudURL)
        }
        test.addTeardownBlock { @MainActor [self] in
            homes.forEach { $0.stop() }
            cloud.endFeeds()
            auth.releaseRefreshes()
            cloud.releaseSends()
            pulls.releaseAll()
        }
    }

    func link() -> CloudLink {
        let link = CloudLink(credentials: credentials, auth: auth, makeClient: cloud.makeClient, now: { [unowned self] in now })
        link.onSignedOut = { [unowned self] in signedOut.append($0) }
        return link
    }

    func home(pageSize: Int = 500) -> HomeModel {
        let home = HomeModel(link: link(), pageSize: pageSize, presenceWait: ticker.wait, now: { [unowned self] in now })
        homes.append(home)
        return home
    }

    /// Home after a reload, with the person's Macs and the repos' records set up first.
    func loadedHome(machines: [CloudMachine] = [Samples.machine("m1", name: "Studio", repos: [Samples.shop])],
                    records: [RawRecord] = []) async -> HomeModel {
        cloud.answerMachines(machines)
        cloud.store(records, in: Samples.shop)
        let home = home()
        await home.reload()
        return home
    }

    /// Waits until a feed is open for repo, and returns it.
    func openFeed(_ repo: CloudRepo = Samples.shop, file: StaticString = #filePath, line: UInt = #line) async -> StubCloud.Feed? {
        await eventually("the \(repo) feed", { cloud.feed(repo) != nil }, file: file, line: line)
        return cloud.feed(repo)
    }
}

/// XCTUnwrap for a value an await produces, which XCTUnwrap's autoclosure cannot take.
func unwrap<T>(_ value: T?, file: StaticString = #filePath, line: UInt = #line) throws -> T {
    try XCTUnwrap(value, file: file, line: line)
}

/// The phone's notification centre: what iOS says about permission, what asking answers, and
/// how often iOS was asked for a token.
@MainActor
final class StubCentre: NotificationCentre {
    var state: PushPermission
    /// What iOS answers when asked; the permission then becomes granted or denied.
    var allows = true
    private(set) var asks = 0
    private(set) var tokenRequests = 0

    init(_ state: PushPermission = .granted) { self.state = state }

    func permission() async -> PushPermission { state }

    func requestPermission() async -> Bool {
        asks += 1
        state = allows ? .granted : .denied
        return allows
    }

    func registerForRemote() { tokenRequests += 1 }
}

/// JSON a test wrote by hand, which it hands to a closure and never changes.
private struct JSONList: @unchecked Sendable {
    let value: [[String: Any]]
}

extension StubCloud {
    /// Makes every Mac answer a machine.options at once with these lists.
    func answerOptions(models: [[String: Any]] = Samples.models, efforts: [String: [String]] = Samples.efforts,
                       branches: [String] = ["main", "develop"], policy: [String: Any]? = nil) {
        let models = JSONList(value: models), efforts = efforts, branches = branches, policy = JSONList(value: policy.map { [$0] } ?? [])
        answerEachCommand { command in
            guard case .machineOptions = command.request else { return nil }
            return Samples.optionsReply(command.id, models: models.value, efforts: efforts, branches: branches, policy: policy.value.first)
        }
    }
}

extension Samples {
    /// The eight dials at the middle but for what is given.
    static func dials(_ changes: [String: Int] = [:]) -> [String: Int] {
        WorkDials.ids.reduce(into: [:]) { $0[$1] = changes[$1] ?? 3 }
    }

    /// A Mac's policy list as GET /v1/work/policy gives it: a Balanced preset at the middle and a Careful one, and the six
    /// dials with a label and a sentence for each position.
    static var policy: [String: Any] {
        let presets: [[String: Any]] = [
            ["level": 5, "name": "Balanced", "policy": ["dials": dials(["code_review": 5, "test_level": 5])]],
            ["level": 6, "name": "Careful", "policy": ["dials": dials(["discovery": 4, "requirements": 4, "plan_detail": 4,
                                                                       "supervision": 4, "code_review": 5, "test_level": 5])]],
        ]
        let definitions: [[String: Any]] = WorkDials.tunableIDs.map { id in
            ["id": id, "label": "Label of \(id)", "description": "About \(id)",
             "levels": (1...5).map { ["level": $0, "label": "\(id) \($0)", "description": "Sentence of \(id) \($0)"] as [String: Any] }]
        }
        return ["default": 5, "presets": presets, "dials": definitions]
    }

    /// A Mac with a Grok model listed before the Claude ones.
    static var models: [[String: Any]] { [
        ["id": "grok-4", "name": "Grok 4", "tool": "grok", "default": true],
        ["id": "opus", "name": "Opus", "tool": "claude", "default": true],
        ["id": "sonnet", "name": "Sonnet", "tool": "claude"],
    ] }
    static let efforts: [String: [String]] = ["claude": ["low", "medium", "high", "xhigh"], "grok": ["low", "high"]]
}
