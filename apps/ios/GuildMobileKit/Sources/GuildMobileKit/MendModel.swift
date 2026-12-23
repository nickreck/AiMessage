import AgentKit
import Foundation
import Observation

/// Mend a PR, as the Mac's: a repo and one of the person's own Macs that syncs it, one of the
/// repo's open pull requests (which the phone reads from GitHub itself), what to fix and a note.
/// The Mac then mends the pull request on its own branch, in the background.
@MainActor
@Observable
public final class MendModel {
    /// The repo and the Mac that mends.
    public let choice: MacChoice
    /// The chosen repo's open pull requests, newest first, as GitHub listed them.
    public private(set) var prs: [MendPR] = []
    /// Whether the pull requests are being read.
    public private(set) var loading = false
    /// Why the pull requests couldn't be read.
    public private(set) var loadError: String?
    /// The search box's words.
    public var query = ""
    /// The pull request to mend.
    public private(set) var picked: MendPR?
    /// What the Mac fixes; picking a pull request sets the Mac's default for it.
    public var fix: MendFix = .both
    /// Anything the agent should know.
    public var note = ""
    /// The Mac's own choices; here the models.
    public let options: MachineOptionsModel
    /// The model that mends; empty takes the Mac's default.
    public var model = ""
    /// Whether the mend is being sent.
    public private(set) var busy = false
    /// Why the mend was not sent.
    public private(set) var error: String?
    /// How much technical detail the rows show: the branch is for engineers.
    public let audience: UserAudience

    /// The repo prs belong to, so a pull request is never sent to another repo's Mac.
    @ObservationIgnored private var listed: CloudRepo?
    /// The newest read, so an older one that ends later changes nothing.
    @ObservationIgnored private var reading = UUID()
    @ObservationIgnored private let home: HomeModel
    @ObservationIgnored private let pulls: any GitHubPulls

    /// repo is the one to start in, when it is one of the repos offered. options asks the Mac for its models.
    public init(home: HomeModel, pulls: any GitHubPulls, audience: UserAudience = .engineer, repo: CloudRepo? = nil,
                options: MachineOptionsModel? = nil) {
        self.home = home
        self.pulls = pulls
        self.audience = audience
        choice = MacChoice(home: home, repo: repo)
        self.options = options ?? MachineOptionsModel(home: home)
    }

    /// Asks the chosen Mac for its models; a model the Mac does not list is dropped.
    public func loadOptions() async {
        await options.load(mac: choice.machine, repo: choice.repo)
        if options.model(model) == nil { model = "" }
    }

    /// The pull requests the search lets through.
    public var shown: [MendPR] { prs.filter { $0.matches(query) } }

    /// Whether a row shows the pull request's branch.
    public var showsBranch: Bool { audience != .domainExpert }

    /// Picks the pull request to mend, with the Mac's default fix for its state.
    public func pick(_ pr: MendPR) {
        picked = pr
        fix = MendStatus.defaultFix(ci: pr.ci, review: pr.review)
        error = nil
    }

    /// Reads the chosen repo's open pull requests from GitHub, forgetting the pick and the search.
    public func load() async {
        let read = UUID()
        reading = read
        picked = nil
        query = ""
        prs = []
        listed = nil
        loadError = nil
        guard let repo = choice.repo else {
            loading = false
            return
        }
        loading = true
        defer { if reading == read { loading = false } }
        do {
            let token = try await home.link.client().accessToken
            let found = try await pulls.openPulls(in: repo, token: token)
            guard reading == read else { return }
            prs = found
            listed = repo
        } catch is CancellationError {
            return
        } catch {
            guard reading == read else { return }
            loadError = CloudLink.text(error)
        }
    }

    /// Whether Start can be pressed.
    public var canStart: Bool {
        !busy && picked != nil && listed != nil && listed == choice.repo && choice.machine != nil
    }

    /// Asks the chosen Mac to mend the picked pull request in the chosen repo. Returns the
    /// command, which Home follows until the Mac answers; nil when it was not sent, with error
    /// saying why.
    public func start() async -> SentCommand? {
        guard canStart, let pr = picked, let repo = choice.repo, let mac = choice.machine else { return nil }
        busy = true
        defer { busy = false }
        let action = CloudAction.mendStart(pr: pr.number, fix: fix, note: note.trimmingCharacters(in: .whitespacesAndNewlines), model: model)
        let title = "Mend PR #\(pr.number) on \(mac.name.isEmpty ? "your Mac" : mac.name)"
        do {
            let sent = try await home.send(action, to: mac.machineID, in: repo, about: title)
            picked = nil
            note = ""
            error = nil
            return sent
        } catch {
            self.error = CloudLink.text(error)
            return nil
        }
    }
}
