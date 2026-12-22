import AgentKit
import Foundation
import Observation

/// How the phone's link to the cloud is doing, for the banner over Home.
public enum ConnectionState: Equatable, Sendable {
    case connecting
    case connected
    case reconnecting
    /// The cloud answers but cannot ask GitHub whether the sign-in is still good.
    case githubUnreachable

    /// What the banner says; nil when all is well.
    public var banner: String? {
        switch self {
        case .connecting: return "Connecting to Guild cloud…"
        case .connected: return nil
        case .reconnecting: return "Reconnecting to Guild cloud…"
        case .githubUnreachable: return CloudError.githubUnreachable.errorDescription
        }
    }
}

/// A command this phone sent, and where it stands.
public struct SentCommand: Identifiable, Equatable, Sendable {
    public let id: String
    public let repo: CloudRepo
    public let targetID: String
    /// What it was about, in a few words, such as "Approve the plan of Checkout".
    public let title: String
    /// What it asks the Mac to do.
    public let action: CloudAction
    public let idemKey: String
    public private(set) var status: CloudCommandStatus
    /// The Mac's answer, such as why it turned the command down.
    public private(set) var message: String
    /// What a work.create started, once it has.
    public private(set) var workID: String

    init(_ command: CloudCommand, repo: CloudRepo, title: String, action: CloudAction, idemKey: String) {
        id = command.id
        self.repo = repo
        targetID = command.targetID
        self.title = title
        self.action = action
        self.idemKey = idemKey
        status = command.status
        message = command.message
        workID = command.workID
    }

    public var isFinished: Bool { status != .pending }

    public var statusText: String {
        switch status {
        case .pending: return "Waiting for the Mac that runs it…"
        case .done: return "Done"
        case .rejected: return message.isEmpty ? "Turned down" : "Turned down: \(message)"
        case .failed: return message.isEmpty ? "Didn't work" : "Didn't work: \(message)"
        }
    }

    /// Marks it failed: the cloud could not say how it went.
    mutating func fail(_ reason: String) {
        status = .failed
        message = reason
    }

    mutating func update(_ command: CloudCommand) {
        status = command.status
        message = command.message
        workID = command.workID
    }
}

/// One row of Home: a commission or an errand in one of the repos.
public struct HomeRow: Identifiable, Equatable, Sendable {
    public enum Kind: Equatable, Sendable { case commission, errand }

    public let kind: Kind
    public let repo: CloudRepo
    public let itemID: String
    public let title: String
    /// Its state in plain words.
    public let status: String
    /// Whose Mac runs it.
    public let login: String
    /// How many things wait on the person; 0 for none.
    public let needsYou: Int
    let updatedAt: Date?
    /// The errand's session status, for ordering errands.
    let sessionStatus: String

    public var id: String { "\(kind == .commission ? "w" : "s"):\(repo.slug):\(itemID)" }
    public var subtitle: String { [repo.slug, login, status].filter { !$0.isEmpty }.joined(separator: " · ") }

    /// A commission's row; nil when it is closed.
    init?(_ item: RepoMirror.Item<CloudWork>, in repo: CloudRepo) {
        let work = item.body
        guard !work.isClosed else { return nil }
        kind = .commission
        self.repo = repo
        itemID = work.id
        title = work.title.isEmpty ? "Commission" : work.title
        status = WorkPhase.label(work.phase) + (work.status == "paused" ? " · paused" : "")
        login = item.record.login
        needsYou = work.openQuestions.count + (work.planWaiting == nil ? 0 : 1)
        updatedAt = work.updatedAt ?? item.record.updatedAt
        sessionStatus = ""
    }

    /// An errand's row: a session that works for no commission (those show on its page).
    init?(_ item: RepoMirror.Item<CloudSession>, in repo: CloudRepo) {
        let session = item.body
        guard session.workID.isEmpty else { return nil }
        kind = .errand
        self.repo = repo
        itemID = session.id
        title = session.name.isEmpty ? "Errand" : session.name
        status = StatusGlyph.words(session.status)
        login = item.record.login
        needsYou = session.status == "approval" ? 1 : 0
        updatedAt = session.updatedAt ?? item.record.updatedAt
        sessionStatus = session.status
    }
}

/// Home's three lists: what waits on the person first, then the other commissions and errands.
public struct HomeSections: Equatable, Sendable {
    public var needsYou: [HomeRow] = []
    public var commissions: [HomeRow] = []
    public var errands: [HomeRow] = []

    public init() {}

    init(_ mirrors: some Sequence<RepoMirror>) {
        var works: [HomeRow] = [], errands: [HomeRow] = []
        for mirror in mirrors {
            works += mirror.works.compactMap { HomeRow($0, in: mirror.repo) }
            errands += mirror.sessions.compactMap { HomeRow($0, in: mirror.repo) }
        }
        // Newest first; the id keeps the order of equal times steady.
        works.sort { a, b in
            let (x, y) = (a.updatedAt ?? .distantPast, b.updatedAt ?? .distantPast)
            return x != y ? x > y : a.id < b.id
        }
        errands = SessionOrder.sorted(errands, pinned: { _ in false }, status: \.sessionStatus, prompted: \.updatedAt)
        needsYou = works.filter { $0.needsYou > 0 } + errands.filter { $0.needsYou > 0 }
        commissions = works.filter { $0.needsYou == 0 }
        self.errands = errands.filter { $0.needsYou == 0 }
    }

    public var isEmpty: Bool { needsYou.isEmpty && commissions.isEmpty && errands.isEmpty }
}

/// Home: the commissions and errands of every repo the person follows (those their Macs sync,
/// and those they added), kept current by each repo's feed, and the commands sent from here.
@MainActor
@Observable
public final class HomeModel {
    public private(set) var sections = HomeSections()
    /// The person's own Macs.
    public private(set) var machines: [CloudMachine] = []
    /// The repos added by hand.
    public private(set) var addedRepos: [CloudRepo]
    public private(set) var mirrors: [CloudRepo: RepoMirror] = [:]
    /// The commands sent from this phone, newest first.
    public private(set) var sent: [SentCommand] = []
    public private(set) var loaded = false
    public private(set) var error: String?
    /// Why a repo shows nothing, such as an account that can't see it.
    public private(set) var repoErrors: [CloudRepo: String] = [:]
    private var feedStates: [CloudRepo: ConnectionState] = [:]

    @ObservationIgnored let link: CloudLink
    /// The task following each repo's feed; internal so tests can wait for one to end.
    @ObservationIgnored private(set) var feeds: [CloudRepo: Feed] = [:]
    /// The commands being sent and not yet finished: sending one again reuses its key, so a
    /// double tap or a retry after a lost answer is one command.
    @ObservationIgnored private var intents: [Intent] = []
    @ObservationIgnored private var stopped = false

    /// The most records asked for per page: the cloud's largest.
    @ObservationIgnored private let pageSize: Int
    /// The most sent commands kept for showing.
    static let sentLimit = 20

    struct Feed {
        let id: UUID
        let task: Task<Void, Never>
    }

    private struct Intent {
        let repo: CloudRepo
        let target: String
        let action: CloudAction
        let idemKey: String
    }

    init(link: CloudLink, pageSize: Int = 500) {
        self.link = link
        self.pageSize = pageSize
        addedRepos = link.credentials.addedRepos
    }

    /// Every repo followed: those the person's Macs sync, and those added.
    public var repos: [CloudRepo] { Set(machines.flatMap(\.repos) + addedRepos).sorted() }

    /// The person's Macs that sync repo, the ones New can start work on.
    public func machines(syncing repo: CloudRepo) -> [CloudMachine] {
        machines.filter { $0.repos.contains(repo) }
    }

    /// The worst of the feeds' states, for the banner.
    public var connection: ConnectionState {
        let states = Set(feedStates.values)
        for state in [ConnectionState.githubUnreachable, .reconnecting, .connecting] where states.contains(state) {
            return state
        }
        return .connected
    }

    /// The newest command sent from here about target.
    public func latest(for target: String, in repo: CloudRepo) -> SentCommand? {
        sent.first { $0.repo == repo && $0.targetID == target }
    }

    // MARK: Loading

    /// Fetches the person's Macs and each repo's records since the last ones held, follows the
    /// feed of every repo, and asks after the commands still waiting.
    public func reload() async {
        guard !stopped else { return }
        do {
            machines = try await link.call { try await $0.machines() }
            error = nil
        } catch {
            self.error = CloudLink.text(error)
        }
        for repo in repos { await catchUp(repo) }
        loaded = true
        follow()
        await askAfterPending()
    }

    /// Reads repo's record pages from the last record held to the end.
    func catchUp(_ repo: CloudRepo) async {
        var after = mirrors[repo]?.seq ?? 0
        do {
            while true {
                let from = after
                let page = try await link.call { try await $0.records(repo, after: from, limit: pageSize) }
                apply(page.records, in: repo)
                after = max(page.next, mirrors[repo]?.seq ?? 0)
                if page.records.count < pageSize || after <= from { break }
            }
            repoErrors[repo] = nil
        } catch {
            repoErrors[repo] = CloudLink.text(error)
        }
    }

    /// Takes records into repo's mirror, and redoes the lists when a commission or session changed.
    private func apply(_ records: [CloudRecord], in repo: CloudRepo) {
        // A page or event may arrive after its repo stopped being followed.
        guard follows(repo) else { return }
        var mirror = mirrors[repo] ?? RepoMirror(repo: repo)
        let listed = records.filter { mirror.apply($0) && ($0.kind == CloudKind.work || $0.kind == CloudKind.session) }
        mirrors[repo] = mirror
        if !listed.isEmpty { sections = HomeSections(mirrors.values) }
    }

    private func follows(_ repo: CloudRepo) -> Bool {
        addedRepos.contains(repo) || machines.contains { $0.repos.contains(repo) }
    }

    // MARK: Feeds

    /// Follows the feed of every repo followed and of no other.
    private func follow() {
        guard !stopped else { return }
        let wanted = Set(repos)
        for (repo, feed) in feeds where !wanted.contains(repo) {
            feed.task.cancel()
            feeds[repo] = nil
            feedStates[repo] = nil
            mirrors[repo] = nil
        }
        sections = HomeSections(mirrors.values)
        for repo in wanted where feeds[repo] == nil {
            let id = UUID()
            feedStates[repo] = .connecting
            feeds[repo] = Feed(id: id, task: Task { [weak self] in
                await self?.follow(repo)
                // Gone for good, so the next reload opens it again, unless a newer one took its place.
                if self?.feeds[repo]?.id == id { self?.feeds[repo] = nil }
            })
        }
    }

    /// Reads repo's feed until it is cancelled or ends for good. A token GitHub refused is
    /// renewed once and the feed opened again from the last record held; refused again before
    /// it connects, the sign-in has ended.
    private func follow(_ repo: CloudRepo) async {
        var renewed = false
        while !Task.isCancelled, !stopped {
            let used: CloudLink.Client
            do {
                used = try await link.client()
            } catch {
                return giveUp(repo, error)
            }
            let stream = used.api.feed(repo, machineID: "", after: String(mirrors[repo]?.seq ?? 0))
            var refused = false
            for await event in stream {
                switch event {
                case .connected:
                    renewed = false
                    feedStates[repo] = .connected
                    repoErrors[repo] = nil
                    await askAfterPending(in: repo)
                case .record(let record):
                    apply([record], in: repo)
                case .commandResult(let command):
                    update(command)
                case .dropped(let failure):
                    feedStates[repo] = failure == .githubUnreachable ? .githubUnreachable : .reconnecting
                case .command, .skipped, .presence:
                    break
                case .ended(.signInAgain):
                    refused = true
                case .ended(let failure):
                    return giveUp(repo, failure)
                }
            }
            guard refused, !Task.isCancelled else { return }
            if renewed {
                link.endSignIn()
                return
            }
            renewed = true
            do {
                _ = try await link.renewed(after: used)
            } catch {
                return giveUp(repo, error)
            }
            feedStates[repo] = .connecting
        }
    }

    /// Stops following repo's feed until the next reload, saying why.
    private func giveUp(_ repo: CloudRepo, _ error: Error) {
        feedStates[repo] = nil
        repoErrors[repo] = CloudLink.text(error)
    }

    /// Opens every feed again and catches up: the app came back to the foreground or the
    /// network changed, so the old connections may be dead without knowing it.
    public func resume() async {
        // Before the first load there is nothing to open again; that load opens the feeds.
        guard !stopped, loaded else { return }
        feeds.values.forEach { $0.task.cancel() }
        feeds = [:]
        feedStates = [:]
        await reload()
    }

    /// Lets go for good: no more feeds, and no more sending the person anywhere.
    public func stop() {
        stopped = true
        feeds.values.forEach { $0.task.cancel() }
        feeds = [:]
        link.stop()
    }

    // MARK: Repos

    /// Follows the repo text names: owner/repo or its GitHub address. Returns why not, or nil.
    public func addRepo(_ text: String) async -> String? {
        guard let repo = Self.repo(from: text) else { return "Enter a repo as owner/name, such as octocat/hello-world." }
        guard !repos.contains(repo) else { return "You already follow \(repo.slug)." }
        addedRepos.append(repo)
        link.credentials.saveAddedRepos(addedRepos)
        await catchUp(repo)
        follow()
        return nil
    }

    /// Stops following a repo added by hand; the repos the person's Macs sync stay.
    public func removeRepo(_ repo: CloudRepo) {
        addedRepos.removeAll { $0 == repo }
        link.credentials.saveAddedRepos(addedRepos)
        repoErrors[repo] = nil
        follow()
    }

    /// The repo in owner/name, github.com/owner/name or https://github.com/owner/name(.git).
    static func repo(from text: String) -> CloudRepo? {
        var slug = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if let scheme = slug.range(of: "://") { slug = String(slug[scheme.upperBound...]) }
        for host in ["www.github.com/", "github.com/"] where slug.lowercased().hasPrefix(host) {
            slug.removeFirst(host.count)
            break
        }
        if slug.hasSuffix("/") { slug.removeLast() }
        if slug.lowercased().hasSuffix(".git") { slug.removeLast(4) }
        return CloudRepo(slug)
    }

    // MARK: Commands

    /// Asks the Mac that owns target to do action. Sending the same action to the same target
    /// again before it is finished reuses the first one's key, so the cloud keeps one command.
    /// title says what it is about, for the list of sent commands.
    @discardableResult
    public func send(_ action: CloudAction, to target: String, in repo: CloudRepo, about title: String) async throws -> SentCommand {
        let key: String
        if let intent = intents.first(where: { $0.repo == repo && $0.target == target && $0.action == action }) {
            key = intent.idemKey
        } else {
            key = UUID().uuidString
            intents.append(Intent(repo: repo, target: target, action: action, idemKey: key))
        }
        do {
            let command = try await link.call { try await $0.send(action, to: target, in: repo, idemKey: key) }
            let entry = SentCommand(command, repo: repo, title: title, action: action, idemKey: key)
            sent.removeAll { $0.id == entry.id }
            sent.insert(entry, at: 0)
            // A command no longer listed is no longer asked after, so its key is not kept either.
            let dropped = sent.dropFirst(Self.sentLimit)
            intents.removeAll { intent in dropped.contains { $0.idemKey == intent.idemKey } }
            sent.removeLast(dropped.count)
            if entry.isFinished { intents.removeAll { $0.idemKey == key } }
            return entry
        } catch {
            // A refusal is final, so trying again is a new command; a lost answer may not be.
            if let failure = error as? CloudError, !failure.isRetryable { intents.removeAll { $0.idemKey == key } }
            throw error
        }
    }

    /// Takes a command's result, for a command sent from here.
    private func update(_ command: CloudCommand) {
        guard let index = sent.firstIndex(where: { $0.id == command.id }) else { return }
        sent[index].update(command)
        if sent[index].isFinished { intents.removeAll { $0.idemKey == sent[index].idemKey } }
    }

    /// Asks after the commands still waiting, in repo or in all: results that came while no
    /// feed was open are not sent again. A lookup that may work later leaves the command
    /// waiting, to be asked after on the next reconnect; one the cloud refuses for good (say
    /// notFound, once the Mac stopped syncing the repo) marks it failed with why. A refused
    /// sign-in has gone through the link's own way back to signing in.
    private func askAfterPending(in repo: CloudRepo? = nil) async {
        for command in sent where !command.isFinished && (repo == nil || command.repo == repo) {
            do {
                update(try await link.call { try await $0.command(command.id, in: command.repo) })
            } catch let failure as CloudError where !failure.isRetryable && failure != .signInAgain {
                guard let index = sent.firstIndex(where: { $0.id == command.id }) else { continue }
                sent[index].fail(CloudLink.text(failure))
                intents.removeAll { $0.idemKey == command.idemKey }
            } catch {
                continue
            }
        }
    }
}
