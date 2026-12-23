import Foundation
import XCTest
@testable import AgentKit

/// Teammates' commissions and errands in the one list, and their read-only pages, which act by sending commands.
@MainActor
final class CloudTeammatesTests: XCTestCase {
    private static func record(_ kind: String, _ id: String, login: String = "ana", mine: Bool = false, deleted: Bool = false,
                               repo: String = "octo/app", body: String) -> String {
        """
        {"repo":"\(repo)","mine":\(mine),"kind":"\(kind)","id":"\(id)","machine_id":"m-\(login)","login":"\(login)",
         "version":1,"deleted":\(deleted),"seq":1,"updated_at":"2026-12-21T10:00:00Z","body":\(deleted ? "null" : body)}
        """
    }

    static let work = record("work", "w9", body: """
        {"id":"w9","title":"Faster search","objective":"Make search fast","phase":"awaiting_approval","plan":{"version":2,"body":"1. Index"},
         "questions":[{"entry":41,"text":"Which index?","options":["Trigram","Full text"]}],"updated_at":"2026-12-21T11:00:00Z"}
        """)
    static let errand = record("session", "s7", login: "bo", body: """
        {"id":"s7","name":"Fix typo","status":"working","agent":"claude","work_id":"",
         "pending_permissions":[{"id":"p1","tool":"Bash","summary":"rm -rf build"}],"updated_at":"2026-12-21T09:00:00Z"}
        """)
    static let records = "[" + [
        work, errand,
        record("session", "s8", body: #"{"id":"s8","name":"Planner","status":"working","work_id":"w9"}"#),
        record("work", "w1", login: "octo", mine: true, body: #"{"id":"w1","title":"My own"}"#),
        record("work", "w2", deleted: true, body: ""),
        record("work", "w3", repo: "octo/site", body: #"{"id":"w3","title":"Not synced here"}"#),
        record("todo", "t1", body: #"{"id":"t1","title":"A todo"}"#),
    ].joined(separator: ",") + "]"

    private var daemon: StubDaemon!

    override func setUp() async throws {
        daemon = StubDaemon()
    }

    private func status() throws -> CloudSyncStatus {
        try JSONDecoder().decode(CloudSyncStatus.self, from: Data(CloudSyncModelTests.status.utf8))
    }

    private func teammates() async throws -> [CloudTeammateItem] {
        daemon.answer("GET", "/v1/cloud/records", #"{"records":\#(Self.records)}"#)
        return CloudTeammates.items(try await CloudTeammates.records(daemon), status: try status())
    }

    // MARK: Answer keys

    func testEachBugAndPullRequestIsActedOnOnceAndEachAnalyticsQuestionAskedOnce() {
        XCTAssertEqual(CloudAction.bugStart(bugID: "b1").answerKey, CloudAction.bugStart(bugID: "b1", as: .commission).answerKey)
        XCTAssertNotEqual(CloudAction.bugStart(bugID: "b1").answerKey, CloudAction.bugStart(bugID: "b2").answerKey)
        XCTAssertNotEqual(CloudAction.bugReopen(bugID: "b1").answerKey, CloudAction.bugDeployed(bugID: "b1").answerKey)
        XCTAssertNotEqual(CloudAction.bugFile(description: "A").answerKey, CloudAction.bugFile(description: "B").answerKey)
        XCTAssertEqual(CloudAction.mendStart(pr: 3, fix: .ci).answerKey, CloudAction.mendStart(pr: 3).answerKey)
        XCTAssertNotEqual(CloudAction.mendStart(pr: 3).answerKey, CloudAction.mendStart(pr: 4).answerKey)
        XCTAssertEqual(CloudAction.analyticsReport(view: .overview, period: .week).answerKey,
                       CloudAction.analyticsReport(view: .overview, period: .week).answerKey)
        XCTAssertNotEqual(CloudAction.analyticsReport(view: .overview, period: .week).answerKey,
                          CloudAction.analyticsReport(view: .overview, period: .week, page: 1).answerKey,
                          "another page is another question")
        let byRepo = ExploreQuery(by: ["repo"], wheres: [.init(dim: "model", values: ["opus"])])
        let notOpus = ExploreQuery(by: ["repo"], wheres: [.init(dim: "model", values: ["opus"], not: true)])
        let joined = ExploreQuery(by: ["repo model"])
        let split = ExploreQuery(by: ["repo", "model"])
        let keys = [byRepo, notOpus, joined, split, ExploreQuery(), ExploreQuery(dataset: "")].map {
            CloudAction.analyticsReport(view: .explore, period: .week, explore: $0).answerKey
        } + [CloudAction.analyticsReport(view: .explore, period: .week).answerKey]
        XCTAssertEqual(Set(keys).count, keys.count, "every Explore question is its own")
        XCTAssertEqual(CloudAction.analyticsReport(view: .explore, period: .week, explore: split).answerKey,
                       CloudAction.analyticsReport(view: .explore, period: .week, explore: ExploreQuery(by: ["repo", "model"])).answerKey)
        XCTAssertEqual(CloudAction.workPRMerge.answerKey, "work.pr.merge")
        XCTAssertEqual(CloudAction.sessionShip(CloudShip(commit: true, push: true, openPR: false)).answerKey,
                       CloudAction.sessionShip(CloudShip(commit: false, push: false, openPR: true)).answerKey, "one ship at a time")
    }

    func testEachPieceIsActedOnOnceAndEachRepoAskedForItsOptionsOnce() throws {
        XCTAssertEqual(CloudAction.workPieceRoute(piece: "p1", model: "opus").answerKey,
                       CloudAction.workPieceRoute(piece: "p1", model: "sonnet", effort: "high").answerKey, "one route of a piece at a time")
        XCTAssertNotEqual(CloudAction.workPieceRoute(piece: "p1", model: "opus").answerKey,
                          CloudAction.workPieceRoute(piece: "p2", model: "opus").answerKey)
        XCTAssertNotEqual(CloudAction.workPieceRetry(piece: "p1").answerKey, CloudAction.workPieceSkip(piece: "p1").answerKey)
        XCTAssertNotEqual(CloudAction.workPieceRetry(piece: "p1").answerKey, CloudAction.workPieceRetry(piece: "p2").answerKey)
        let restarts = [CloudAction.workRestart(role: .manager), .workRestart(role: .worker), .workRestart(role: .worker, piece: "p1"),
                        .workRestart(role: .worker, piece: "p2")].map(\.answerKey)
        XCTAssertEqual(Set(restarts).count, restarts.count, "each role and piece restarts on its own")
        let app = try XCTUnwrap(CloudRepo("octo/app")), web = try XCTUnwrap(CloudRepo("octo/web"))
        let options = [CloudAction.machineOptions(), .machineOptions(repo: app), .machineOptions(repo: web)].map(\.answerKey)
        XCTAssertEqual(Set(options).count, options.count, "each repo's options are their own question")
        XCTAssertEqual(CloudAction.workCompare(objective: "A").answerKey, CloudAction.workCompare(objective: "B").answerKey,
                       "one compare at a time, as one create")
        XCTAssertEqual(CloudAction.sessionForget.answerKey, "session.forget")
    }

    // MARK: The list

    func testTeammatesCommissionsAndErrandsComeFromTheMirror() async throws {
        let items = try await teammates()
        XCTAssertEqual(daemon.calls.map(\.path), ["/v1/cloud/records"])
        XCTAssertEqual(items.map(\.recordID), ["w9", "s7"],
                       "not this Mac's own, deleted ones, a commission's sessions, todos, or repos no project here syncs")
        let (w, s) = (items[0], items[1])
        XCTAssertEqual(w.kind, .commission)
        XCTAssertEqual(w.login, "ana")
        XCTAssertEqual(w.project, "app", "the repo's project on this Mac")
        XCTAssertEqual(w.title, "Faster search")
        XCTAssertEqual(w.status, "Waiting for an answer")
        XCTAssertEqual(w.id, "cloud:octo/app|work|w9")
        XCTAssertTrue(CloudTeammates.isTeammate(w.id))
        XCTAssertFalse(CloudTeammates.isTeammate(SidebarID.work("w9")))
        XCTAssertEqual(s.kind, .errand)
        XCTAssertEqual(s.login, "bo")
        XCTAssertEqual(s.status, "Waiting for permission")
        XCTAssertEqual(s.recordKind, "session")
    }

    func testAnUntitledCommissionShowsItsObjectiveAndAPhaseInWords() throws {
        let data = Data(#"{"records":[\#(Self.record("work", "w4", login: "", body: #"{"id":"w4","objective":"Make it fast","phase":"implementing"}"#))]}"#.utf8)
        struct Page: Decodable { var records: [CloudMirroredRecord] }
        let items = CloudTeammates.items(try JSONDecoder().decode(Page.self, from: data).records, status: try status())
        XCTAssertEqual(items.first?.title, "Make it fast")
        XCTAssertEqual(items.first?.status, WorkPhase.label("implementing"))
        XCTAssertEqual(items.first?.owner, "A teammate")
    }

    /// My own work: one that needs me and one that does not, in the same project as the teammates' items.
    private func mine() -> [NavEntry] {
        [NavEntry(id: "w:mine", title: "Mine, asks", subtitle: "App", status: "Waiting for you", needsYou: 1, isFinished: false,
                  repo: "app", kind: .job, updated: SessionOrder.date("2026-12-21T08:00:00Z")),
         NavEntry(id: "w:quiet", title: "Mine, quiet", subtitle: "App", status: "Building", needsYou: 0, isFinished: false,
                  repo: "app", kind: .job, updated: SessionOrder.date("2026-12-21T07:00:00Z"))]
    }

    func testTeammatesItemsGoInTheirRepoGroupWithTheLoginAfterNeedsMe() async throws {
        let theirs = try await teammates().map { CloudTeammates.entry($0, projectTitle: "App") }
        let all = NavList.sorted(mine() + theirs, by: .attention)
        let layout = NavList.layout(active: all, grouping: .project)
        XCTAssertEqual(layout.groups.map(\.id), ["needs-me", "repo-app"])
        XCTAssertEqual(layout.groups[0].entries.map(\.id), ["w:mine"], "a teammate's item never needs me")
        XCTAssertEqual(layout.groups[1].entries.map(\.id), ["cloud:octo/app|work|w9", "cloud:octo/app|session|s7", "w:quiet"],
                       "in their project's group, newest first, with my own")
        XCTAssertEqual(layout.groups[1].entries.map(\.subtitle), ["ana · App", "bo · App", "App"])
        XCTAssertEqual(theirs.map(\.kind), [.job, .task])
        XCTAssertTrue(theirs.allSatisfy { !$0.needsMe && $0.state == .working })
        XCTAssertEqual(theirs[0].request?.mark, RequestList.mark(phase: "awaiting_approval", closed: false), "a commission's ring")
        XCTAssertEqual(theirs[1].sessionStatus, "working", "an errand's dot")
    }

    func testWithGroupingOffTeammatesItemsStillShowTheLogin() async throws {
        let theirs = try await teammates().map { CloudTeammates.entry($0, projectTitle: "App") }
        let layout = NavList.layout(active: NavList.sorted(mine() + theirs, by: .attention), grouping: .none)
        XCTAssertEqual(layout.groups.map(\.id), ["needs-me", "all"])
        let rows = layout.groups[1].entries.filter { CloudTeammates.isTeammate($0.id) }
        XCTAssertEqual(rows.map(\.subtitle), ["ana · App", "bo · App"])
    }

    func testSearchFindsATeammatesItemByLogin() async throws {
        let items = try await teammates()
        XCTAssertEqual(items.filter { CloudTeammates.matches($0, query: "ANA", projectTitle: "App") }.map(\.recordID), ["w9"])
        XCTAssertEqual(items.filter { CloudTeammates.matches($0, query: "fix typo", projectTitle: "App") }.map(\.recordID), ["s7"])
        XCTAssertEqual(items.filter { CloudTeammates.matches($0, query: "", projectTitle: "") }.count, 2)
    }

    func testRecordsOfOneRepoAndKind() async throws {
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=chat", #"{"records":[]}"#)
        _ = try await CloudTeammates.records(daemon, repo: CloudRepo("octo/app"), kind: "chat")
        XCTAssertEqual(daemon.calls.first?.path, "/v1/cloud/records?repo=octo/app&kind=chat")
    }

    // MARK: Pages

    private func page(_ kind: CloudTeammateItem.Kind, wait: (@Sendable (Duration) async throws -> Void)? = nil,
                      clock: FakeClock = FakeClock()) async throws -> CloudTeammatePage {
        let items = try await teammates()
        let item = try XCTUnwrap(items.first { $0.kind == kind })
        return CloudTeammatePage(item: item, daemon: daemon, wait: wait ?? { clock.sleep($0) }, now: { clock.now })
    }

    private func command(_ id: String, _ action: String, args: String, status: String, message: String = "") -> String {
        #"{"id":"\#(id)","kind":"work","target_id":"w9","action":"\#(action)","args":\#(args),"login":"octo","status":"\#(status)","message":"\#(message)"}"#
    }

    // MARK: The list's refresh

    func testRefreshReadsTheTeammatesItems() async throws {
        daemon.answer("GET", "/v1/cloud", CloudSyncModelTests.status)
        daemon.answer("GET", "/v1/cloud/records?kind=work", #"{"records":[\#(Self.work)]}"#)
        daemon.answer("GET", "/v1/cloud/records?kind=session", #"{"records":[\#(Self.errand)]}"#)
        let items = await CloudTeammates.refresh([], daemon: daemon)
        XCTAssertEqual(items.map(\.recordID), ["w9", "s7"])
    }

    func testRefreshEmptiesTheListOnlyWhenSyncIsOff() async throws {
        let before = try await teammates()
        XCTAssertFalse(before.isEmpty)
        let off = [#"{"url":"","signed_in":true,"repos":[]}"#, CloudSyncModelTests.signedOut,
                   #"{"url":"https://d1.cloudfront.net","signed_in":true,"repos":[{"name":"app","slug":"octo/app","syncable":true,"on":false}]}"#]
        for status in off {
            daemon = StubDaemon()
            daemon.answer("GET", "/v1/cloud", status)
            let after = await CloudTeammates.refresh(before, daemon: daemon)
            XCTAssertEqual(after, [], status)
        }
        daemon = StubDaemon()
        daemon.fail("GET", "/v1/cloud", status: 503, error: "cloud sync is not running")
        let notRunning = await CloudTeammates.refresh(before, daemon: daemon)
        XCTAssertEqual(notRunning, [])
    }

    func testRefreshKeepsTheListWhenTheDaemonCannotBeRead() async throws {
        let before = try await teammates()
        daemon = StubDaemon()
        let unanswered = await CloudTeammates.refresh(before, daemon: daemon)
        XCTAssertEqual(unanswered, before, "no answer at all (the stub's 404)")
        daemon.answer("GET", "/v1/cloud", CloudSyncModelTests.status)
        daemon.fail("GET", "/v1/cloud/records?kind=work", status: 500, error: "database is locked")
        let failedRecords = await CloudTeammates.refresh(before, daemon: daemon)
        XCTAssertEqual(failedRecords, before)
        let unreachable = await CloudTeammates.refresh(before, daemon: Unreachable())
        XCTAssertEqual(unreachable, before, "the daemon is not running")
    }

    // MARK: Pages

    func testACommissionPageReadsTheMirroredWork() async throws {
        let p = try await page(.commission)
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=work", #"{"records":[\#(Self.work)]}"#)
        await p.load()
        XCTAssertEqual(p.work?.plan?.version, 2)
        XCTAssertEqual(p.work?.questions.first?.entry, 41)
        XCTAssertFalse(p.gone)
        XCTAssertTrue(p.loaded)
    }

    func testAPageWhoseItemLeftTheMirrorSaysSo() async throws {
        let p = try await page(.commission)
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=work", #"{"records":[]}"#)
        await p.load()
        XCTAssertTrue(p.gone)
    }

    func testApprovingAPlanSendsACommandAndShowsPendingThenDone() async throws {
        let p = try await page(.commission)
        let args = #"{"version":2}"#
        daemon.answer("POST", "/v1/cloud/commands", command("c1", "work.approve", args: args, status: "pending"))
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c1", command("c1", "work.approve", args: args, status: "pending"))
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c1", command("c1", "work.approve", args: args, status: "done"))
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=work", #"{"records":[\#(Self.work)]}"#)
        await p.send(.workApprove(version: 2))
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.status, .pending, "pending until ana's Mac answers")
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.words(owner: "ana"), "Sent. Waiting for ana's Mac to act on it.")
        XCTAssertTrue(p.isSending(.workReject(version: 2, reason: "no")), "one answer per plan version")
        let post = try XCTUnwrap(daemon.calls.first { $0.method == "POST" })
        let body = try XCTUnwrap(post.body as? JSON)
        XCTAssertEqual(body.str("repo"), "octo/app")
        XCTAssertEqual(body.str("kind"), "work")
        XCTAssertEqual(body.str("id"), "w9")
        XCTAssertEqual(body.str("action"), "work.approve")
        XCTAssertEqual(body.obj("args").int("version"), 2)
        XCTAssertFalse(body.str("idem_key").isEmpty)
        await p.settle()
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.status, .done)
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.words(owner: "ana"), "Done.")
        XCTAssertFalse(p.isSending(.workApprove(version: 2)))
        XCTAssertEqual(daemon.calls.last?.path, "/v1/cloud/records?repo=octo/app&kind=work", "the page reads the item again")
        XCTAssertTrue(daemon.calls.allSatisfy { $0.path.hasPrefix("/v1/cloud/") }, "never the local work routes: \(daemon.calls.map(\.path))")
    }

    func testAnAnswerSomeoneGaveFirstIsShownAsRejected() async throws {
        let p = try await page(.commission)
        let args = #"{"entry":41,"text":"Trigram"}"#
        daemon.answer("POST", "/v1/cloud/commands", command("c2", "work.answer", args: args, status: "pending"))
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c2", command("c2", "work.answer", args: args, status: "rejected", message: "already answered"))
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=work", #"{"records":[\#(Self.work)]}"#)
        await p.send(.workAnswer(entry: 41, text: "Trigram"))
        await p.settle()
        let outcome = try XCTUnwrap(p.outcome(of: .workAnswer(entry: 41, text: "Full text")))
        XCTAssertEqual(outcome.status, .rejected)
        XCTAssertEqual(outcome.words(owner: "ana"), "Not done: already answered.")
        XCTAssertEqual(CloudSentCommand(id: "x", action: .workMessage(text: "hi"), status: .failed, message: "").words(owner: "ana"),
                       "ana's Mac could not do it.")
        XCTAssertTrue(daemon.calls.allSatisfy { $0.path.hasPrefix("/v1/cloud/") })
    }

    func testASecondPressWhileTheAnswerIsOnItsWaySendsNothing() async throws {
        let p = try await page(.commission, wait: { _ in try await Task.sleep(for: .seconds(3600)) })
        daemon.answer("POST", "/v1/cloud/commands", command("c3", "work.answer", args: #"{"entry":41,"you_decide":true}"#, status: "pending"))
        await p.send(.workAnswer(entry: 41, youDecide: true))
        await p.send(.workAnswer(entry: 41, youDecide: true))
        await p.send(.workAnswer(entry: 41, text: "Trigram"))
        XCTAssertEqual(daemon.calls.filter { $0.method == "POST" }.count, 1)
        p.close()
        await p.settle()
        XCTAssertFalse(p.isSending(.workAnswer(entry: 41)), "a closed page lets go")
    }

    func testARefusedSendSaysWhyAndCanBeTriedAgain() async throws {
        let p = try await page(.commission)
        daemon.fail("POST", "/v1/cloud/commands", status: 403, error: "push access needed", code: "repo")
        let taken = await p.send(.workMessage(text: "hello"))
        XCTAssertFalse(taken, "so the box keeps what was typed")
        XCTAssertTrue(p.error.contains("write access"))
        XCTAssertFalse(p.isSending(.workMessage(text: "hello")))
        XCTAssertNil(p.outcome(of: .workMessage(text: "hello")))
    }

    func testASendIsTakenWhenPendingOrDoneAndNotWhenItFailsOrRepeats() async throws {
        for (status, taken) in [("pending", true), ("done", true), ("failed", false), ("rejected", false)] {
            daemon = StubDaemon()
            let p = try await page(.commission, wait: { _ in try await Task.sleep(for: .seconds(3600)) })
            daemon.answer("POST", "/v1/cloud/commands", command("c\(status)", "work.message", args: #"{"text":"hi"}"#, status: status))
            let first = await p.send(.workMessage(text: "hi"))
            XCTAssertEqual(first, taken, status)
            let again = await p.send(.workMessage(text: "hi"))
            if status == "pending" { XCTAssertFalse(again, "the same message on its way is not sent twice") }
            p.close()
            await p.settle()
        }
        daemon = StubDaemon()
        let p = try await page(.commission)
        let unreachable = await p.send(.workMessage(text: "hi"))
        XCTAssertFalse(unreachable, "the daemon did not answer")
    }

    // MARK: Following a command

    func testAMacThatNeverAnswersIsLetGoAndTheAnswerCanBeSentAgain() async throws {
        for code in [503, 404] {
            daemon = StubDaemon()
            let clock = FakeClock()
            let p = try await page(.errand, clock: clock)
            let action = CloudAction.chatPermission(id: "p1", allow: true)
            daemon.answer("POST", "/v1/cloud/commands", #"{"id":"c1","kind":"session","action":"chat.permission","args":{"id":"p1","allow":true},"status":"pending"}"#)
            daemon.fail("GET", "/v1/cloud/commands/octo/app/c1", status: code, error: "no such command")
            await p.send(action)
            await p.settle()
            let polls = daemon.calls.filter { $0.path == "/v1/cloud/commands/octo/app/c1" }.count
            XCTAssertEqual(polls, CloudTeammatePage.followLimit.failures, "\(code): it stops after the failures in a row")
            XCTAssertEqual(clock.waits, [.seconds(1), .seconds(2), .seconds(4), .seconds(8), .seconds(16)], "it backs off")
            XCTAssertFalse(p.isSending(action), "\(code): Allow and Deny work again")
            let outcome = try XCTUnwrap(p.outcome(of: action))
            XCTAssertEqual(outcome.words(owner: "bo"), "No answer yet from the Mac that runs it. It may be offline; try again later.")
            XCTAssertFalse(daemon.calls.contains { $0.path.hasPrefix("/v1/cloud/records?repo") }, "nothing to read again")

            daemon.answer("POST", "/v1/cloud/commands", #"{"id":"c2","kind":"session","action":"chat.permission","args":{"id":"p1","allow":true},"status":"done"}"#)
            daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=session", #"{"records":[\#(Self.errand)]}"#)
            daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=chat", #"{"records":[]}"#)
            let again = await p.send(action)
            XCTAssertTrue(again, "\(code): the button sends again")
            let keys = daemon.calls.filter { $0.method == "POST" }.compactMap { ($0.body as? JSON)?.str("idem_key") }
            XCTAssertEqual(keys.count, 2)
            XCTAssertNotEqual(keys[0], keys[1], "a new send is a new command")
            await p.settle()
            XCTAssertEqual(p.outcome(of: action)?.status, .done)
        }
    }

    func testAPendingAnswerIsNoFailureAndIsFollowedUpToTheDeadline() async throws {
        let clock = FakeClock()
        let p = try await page(.commission, clock: clock)
        let pending = command("c1", "work.approve", args: #"{"version":2}"#, status: "pending")
        daemon.answer("POST", "/v1/cloud/commands", pending)
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c1", pending)
        await p.send(.workApprove(version: 2))
        await p.settle()
        let polls = daemon.calls.filter { $0.path == "/v1/cloud/commands/octo/app/c1" }.count
        XCTAssertGreaterThan(polls, CloudTeammatePage.followLimit.failures, "pending answers do not count as failures")
        XCTAssertEqual(clock.waits.map { $0.components.seconds }, [1, 2, 4, 8, 16, 30, 30, 30], "up to 30s apart, for two minutes")
        XCTAssertTrue(p.outcome(of: .workApprove(version: 2))?.unanswered == true)
        XCTAssertFalse(p.isSending(.workApprove(version: 2)))
    }

    func testAFailedPollFollowedByAnAnswerStartsTheCountAgain() async throws {
        let p = try await page(.commission)
        daemon.answer("POST", "/v1/cloud/commands", command("c1", "work.approve", args: #"{"version":2}"#, status: "pending"))
        // Six failures in all, never five in a row, all within the two minutes.
        for _ in 0..<3 { daemon.fail("GET", "/v1/cloud/commands/octo/app/c1", status: 503, error: "down") }
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c1", command("c1", "work.approve", args: #"{"version":2}"#, status: "pending"))
        for _ in 0..<3 { daemon.fail("GET", "/v1/cloud/commands/octo/app/c1", status: 503, error: "down") }
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c1", command("c1", "work.approve", args: #"{"version":2}"#, status: "done"))
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=work", #"{"records":[\#(Self.work)]}"#)
        await p.send(.workApprove(version: 2))
        await p.settle()
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.status, .done)
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.unanswered, false)
    }

    // MARK: Events

    private func loads(_ kind: String) -> Int { daemon.calls.filter { $0.path == "/v1/cloud/records?repo=octo/app&kind=\(kind)" }.count }

    private func errandPage() async throws -> CloudTeammatePage {
        let p = try await page(.errand)
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=session", #"{"records":[\#(Self.errand)]}"#)
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=chat", #"{"records":[]}"#)
        return p
    }

    func testOnlyEventsAboutThePageReadItAgain() async throws {
        let p = try await errandPage()
        for event: JSON in [["repo": "octo/app", "kind": "chat", "id": "s8/0"], ["repo": "octo/site", "kind": "chat", "id": "s7/0"],
                            ["repo": "octo/app", "kind": "session", "id": "s8"], ["repo": "octo/app", "kind": "work", "id": "s7"],
                            ["repo": "octo/app", "command": "c-not-mine", "status": "done"]] {
            p.receive(CloudEvent(event))
        }
        await p.settle()
        XCTAssertEqual(daemon.calls.count, 1, "nothing read but the list in setUp: \(daemon.calls.map(\.path))")
        p.receive(CloudEvent(["repo": "octo/app", "kind": "chat", "id": "s7/3"]))
        await p.settle()
        XCTAssertEqual(loads("session"), 1, "its own chat reads it once")
        XCTAssertEqual(loads("chat"), 1)
        p.receive(CloudEvent(["repo": "Octo/App", "kind": "session", "id": "s7"]))
        await p.settle()
        XCTAssertEqual(loads("session"), 2, "and so does the session itself")
    }

    func testABurstOfItsOwnEventsReadsItOnce() async throws {
        let p = try await errandPage()
        for i in 0..<10 { p.receive(CloudEvent(["repo": "octo/app", "kind": "chat", "id": "s7/\(i)"])) }
        await p.settle()
        XCTAssertEqual(loads("session"), 1)
        XCTAssertEqual(loads("chat"), 1)
    }

    func testAnEventThatNamesNothingReadsItOnce() async throws {
        let p = try await errandPage()
        p.receive(nil)
        p.receive(CloudEvent(["status": "changed"]))
        p.receive(CloudEvent(["repo": "octo/app"]))
        await p.settle()
        XCTAssertEqual(loads("session"), 1)
    }

    func testACommandResultEventReadsTheCommandAndNoRecords() async throws {
        let p = try await page(.commission, wait: { _ in try await Task.sleep(for: .seconds(3600)) })
        let args = #"{"version":2}"#
        daemon.answer("POST", "/v1/cloud/commands", command("c1", "work.approve", args: args, status: "pending"))
        daemon.answer("GET", "/v1/cloud/commands/octo/app/c1", command("c1", "work.approve", args: args, status: "done"))
        await p.send(.workApprove(version: 2))
        p.receive(CloudEvent(["repo": "octo/app", "command": "c1", "status": "done"]))
        let deadline = Date().addingTimeInterval(15)
        while p.isSending(.workApprove(version: 2)) && Date() < deadline { await Task.yield() }
        XCTAssertEqual(p.outcome(of: .workApprove(version: 2))?.status, .done)
        XCTAssertFalse(p.isSending(.workApprove(version: 2)), "the follow lets go at once, without waiting out its backoff")
        XCTAssertEqual(daemon.calls.filter { $0.path == "/v1/cloud/commands/octo/app/c1" }.count, 1)
        XCTAssertFalse(daemon.calls.contains { $0.path.hasPrefix("/v1/cloud/records?repo") }, "no records read")
    }

    func testAnErrandPageShowsItsChatAndPermissionPrompts() async throws {
        let p = try await page(.errand)
        let chat = [Self.record("chat", "s7/1", login: "bo", body: #"{"session_id":"s7","index":1,"role":"assistant","parts":[{"type":"text","text":"Done"}]}"#),
                    Self.record("chat", "s7/0", login: "bo", body: #"{"session_id":"s7","index":0,"role":"user","parts":[{"type":"text","text":"Fix"}]}"#),
                    Self.record("chat", "s8/0", body: #"{"session_id":"s8","index":0,"role":"user","parts":[]}"#)]
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=session", #"{"records":[\#(Self.errand)]}"#)
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=chat", #"{"records":[\#(chat.joined(separator: ","))]}"#)
        await p.load()
        XCTAssertEqual(p.messages.map(\.index), [0, 1], "its own messages, in order")
        XCTAssertEqual(p.session?.pendingPermissions.map(\.summary), ["rm -rf build"])
    }

    func testAllowingAPermissionPostsChatPermission() async throws {
        let p = try await page(.errand)
        for (allow, cid) in [(true, "c4"), (false, "c5")] {
            let args = #"{"allow":\#(allow),"id":"p1"}"#
            daemon.answer("POST", "/v1/cloud/commands", #"{"id":"\#(cid)","kind":"session","target_id":"s7","action":"chat.permission","args":\#(args),"status":"done"}"#)
        }
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=session", #"{"records":[\#(Self.errand)]}"#)
        daemon.answer("GET", "/v1/cloud/records?repo=octo/app&kind=chat", #"{"records":[]}"#)
        await p.send(.chatPermission(id: "p1", allow: true))
        await p.settle()
        let post = try XCTUnwrap(daemon.calls.first { $0.method == "POST" }?.body as? JSON)
        XCTAssertEqual(post.str("kind"), "session")
        XCTAssertEqual(post.str("id"), "s7")
        XCTAssertEqual(post.str("action"), "chat.permission")
        XCTAssertEqual(post.obj("args").str("id"), "p1")
        XCTAssertEqual(post.obj("args").bool("allow"), true)
        XCTAssertEqual(p.outcome(of: .chatPermission(id: "p1", allow: false))?.status, .done, "a done answer needs no poll")
        XCTAssertFalse(daemon.calls.contains { $0.path.hasPrefix("/v1/cloud/commands/") })
        await p.send(.chatPermission(id: "p1", allow: false))
        let second = try XCTUnwrap(daemon.calls.last { $0.method == "POST" }?.body as? JSON)
        XCTAssertEqual(second.obj("args").bool("allow"), false, "Deny sends allow false")
        XCTAssertTrue(daemon.calls.allSatisfy { $0.path.hasPrefix("/v1/cloud/") })
    }
}

/// A clock that moves only when the page waits, so the follow limit is reached without real waiting.
final class FakeClock: @unchecked Sendable {
    private let lock = NSLock()
    private var time = Date(timeIntervalSince1970: 1_766_311_200)
    private var log: [Duration] = []

    var now: Date { lock.withLock { time } }
    /// Every wait asked for, in order.
    var waits: [Duration] { lock.withLock { log } }

    func sleep(_ d: Duration) {
        lock.withLock {
            log.append(d)
            time += TimeInterval(d.components.seconds) + TimeInterval(d.components.attoseconds) / 1e18
        }
    }
}

/// A daemon that is not running.
private struct Unreachable: DaemonTransport {
    func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data { throw DaemonError.connect("daemon is not running") }
    func events() -> AsyncStream<Data> { AsyncStream { $0.finish() } }
}
