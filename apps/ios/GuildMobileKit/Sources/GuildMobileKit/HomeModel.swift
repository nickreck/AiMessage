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

/// A page Home opens: a commission or an errand of a repo.
public enum Destination: Hashable, Sendable {
    case commission(repo: CloudRepo, id: String)
    case errand(repo: CloudRepo, id: String)

    init(_ item: CloudTeammateItem) {
        switch item.kind {
        case .commission: self = .commission(repo: item.repo, id: item.recordID)
        case .errand: self = .errand(repo: item.repo, id: item.recordID)
        }
    }

    /// What presence names while the page is on screen.
    var presence: PresenceReporter.Target {
        switch self {
        case .commission(let repo, let id): return PresenceReporter.Target(repo: repo, kind: CloudKind.work, id: id)
        case .errand(let repo, let id): return PresenceReporter.Target(repo: repo, kind: CloudKind.session, id: id)
        }
    }
}

/// Home's search and filters, as the Mac's work page has them.
public struct HomeFilters: Equatable, Sendable {
    /// The search words: title, owner and repo.
    public var query = ""
    /// Needs me, Working or Done.
    public var state = NavStateFilter.all
    /// Commissions or errands.
    public var kind = NavKindFilter.all
    /// The repo slug to list alone; empty for every repo.
    public var project = ""
    /// Mine or others'.
    public var owner = NavOwnerFilter.all
    /// The one other person to list; empty for anyone.
    public var person = ""

    public init() {}
}

/// What Home lists: the items the search and filters let through, in the Mac's groups (Needs me,
/// then one per repo, then Earlier) cut to a page each, and how many each filter choice would list.
public struct HomeList {
    /// The groups to show, top to bottom, each cut to the pages asked for.
    public let layout: NavLayout
    /// How many each Show choice lists, with the other filters as they are.
    public let stateCounts: [NavStateFilter: Int]
    /// How many each kind lists, with the other filters as they are.
    public let kindCounts: [NavKindFilter: Int]
    /// How many each repo has, with the other filters as they are.
    public let projectCounts: [(repo: String, count: Int)]
    /// How many each Whose choice lists, with the other filters as they are.
    public let ownerCounts: [NavOwnerFilter: Int]
    /// The other people, with how many items each has.
    public let people: [(login: String, count: Int)]
    /// How many items there are before any search or filter.
    public let total: Int

    /// me is the signed-in login; extra holds the rows asked for beyond each group's first page.
    init(items: [CloudTeammateItem], filters f: HomeFilters, me: String, extra: [String: Int] = [:]) {
        let query = f.query.trimmingCharacters(in: .whitespaces)
        let searched = items.filter { query.isEmpty || CloudTeammates.matches($0, query: query, projectTitle: $0.project) }
            .map { CloudTeammates.entry($0, projectTitle: $0.project, me: me) }
        func inProject(_ e: NavEntry) -> Bool { f.project.isEmpty || e.repo == f.project }
        func ownedBy(_ e: NavEntry) -> Bool { NavList.matchesOwner(e, owner: f.owner, person: f.person, me: me) }

        let whose = NavList.ownerControls(searched.filter { inProject($0) && f.state.matches($0) && f.kind.matches($0) },
                                          owner: f.owner, me: me)
        let shown = searched.filter { inProject($0) && f.state.matches($0) && f.kind.matches($0) && ownedBy($0) }
        let ordered = NavList.sorted(shown, by: .attention)
        let raw = NavList.layout(active: ordered.filter { $0.state != .finished }, earlier: ordered.filter { $0.state == .finished })
        layout = NavList.page(raw, extra: extra)
        stateCounts = NavList.counts(searched.filter { inProject($0) && f.kind.matches($0) && ownedBy($0) })
        kindCounts = NavList.kindCounts(searched.filter { inProject($0) && f.state.matches($0) && ownedBy($0) })
        projectCounts = NavList.projects(searched.filter { f.state.matches($0) && f.kind.matches($0) && ownedBy($0) })
        ownerCounts = whose.counts
        people = whose.people
        total = items.count
    }
}

/// Home: the commissions and errands of every repo the person follows (those their Macs sync,
/// and those they added), kept current by each repo's feed, and the commands sent from here.
@MainActor
@Observable
public final class HomeModel {
    /// Every commission and errand of the repos followed, in a steady order.
    public private(set) var items: [CloudTeammateItem] = []
    /// The search and filters over them.
    public var filters = HomeFilters() {
        didSet { if filters != oldValue { extra = [:] } }
    }
    /// Rows asked for beyond each group's first page ("Show more"), by group id; a new search or
    /// filter starts over from the first page.
    public private(set) var extra: [String: Int] = [:]
    /// The signed-in login, once the cloud said it; empty before, so nothing is the person's own.
    public private(set) var me = ""
    /// Who else is looking at each repo's items, as the cloud last said.
    public private(set) var viewers: [CloudRepo: [CloudViewer]] = [:]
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
    @ObservationIgnored private var itemsByID: [String: CloudTeammateItem] = [:]
    /// This phone's id, which its presence names.
    @ObservationIgnored let deviceID: String
    @ObservationIgnored let reporter: PresenceReporter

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

    /// presenceWait is the pause between presence puts, and now the clock activity is measured on.
    init(link: CloudLink, pageSize: Int = 500,
         presenceWait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
         now: @escaping @Sendable () -> Date = { Date() }) {
        self.link = link
        self.pageSize = pageSize
        addedRepos = link.credentials.addedRepos
        let deviceID = link.credentials.phoneID
        self.deviceID = deviceID
        reporter = PresenceReporter(
            put: { [link] repo, items in
                try await link.call { try await $0.putPresence(repo, deviceID: deviceID, device: .phone, items: items) }
            },
            now: now, wait: presenceWait)
        reporter.onHeard = { [weak self] repo, viewers in self?.hear(viewers, in: repo) }
    }

    /// The list as the search and filters leave it.
    public var list: HomeList { HomeList(items: items, filters: filters, me: me, extra: extra) }

    /// Shows the next page of a group.
    public func showMore(_ groupID: String) { extra[groupID, default: 0] += NavList.pageSize }

    /// The page a row opens.
    public func destination(of entry: NavEntry) -> Destination? { itemsByID[entry.id].map(Destination.init) }

    /// Who else is looking at a row's item: this phone itself is left out.
    public func viewers(of entry: NavEntry) -> [CloudViewer] {
        guard let item = itemsByID[entry.id] else { return [] }
        return CloudPresence.viewers(viewers[item.repo] ?? [], of: item).filter { $0.machineID != deviceID }
    }

    // MARK: Presence

    /// The page on screen changed: nil when Home itself shows.
    public func look(at page: Destination?) { reporter.show(page?.presence) }

    /// The person typed on the page on screen, so it reads as active.
    public func noteTyping() { reporter.noteActivity() }

    /// The app moved to or from the foreground: in the background the phone looks at nothing.
    public func setForeground(_ on: Bool) { reporter.setForeground(on) }

    private func hear(_ fresh: [CloudViewer], in repo: CloudRepo) {
        guard follows(repo), viewers[repo] != fresh else { return }
        viewers[repo] = fresh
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
        // A failed lookup keeps the login known, so Needs me does not empty on a passing error.
        if let known = try? await link.call({ try await $0.me() }) { me = known.login }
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
        if !listed.isEmpty { relist() }
    }

    /// Makes the items again from the mirrors, sorted by id so equal times keep one order.
    private func relist() {
        items = mirrors.values.flatMap { mirror in
            (mirror.works.map(\.record) + mirror.sessions.map(\.record)).compactMap {
                CloudTeammates.item($0, repo: mirror.repo, project: mirror.repo.slug)
            }
        }.sorted { $0.id < $1.id }
        itemsByID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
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
            viewers[repo] = nil
        }
        relist()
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
                case .presence(let fresh):
                    hear(fresh, in: repo)
                case .command, .skipped:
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
        reporter.stop()
        link.stop()
    }

    /// Lets go as stop does, then waits for the item on screen to be put away, so that happens
    /// while the sign-in still holds.
    public func stopAndSettle() async {
        stop()
        await reporter.settled()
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
        reporter.noteActivity()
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
