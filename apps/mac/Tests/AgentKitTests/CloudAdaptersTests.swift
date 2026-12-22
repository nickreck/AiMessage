import Foundation
import XCTest
@testable import AgentKit

/// The Mac's list, stepper and activity logic fed from synced records: the phone's own items and teammates' alike.
final class CloudAdaptersTests: XCTestCase {
    private static let repo = CloudRepo("acme/app")!

    private func record(_ kind: String, _ id: String, login: String = "ana", deleted: Bool = false, body: String) throws -> CloudRecord {
        try JSONDecoder().decode(CloudRecord.self, from: Data("""
            {"kind":"\(kind)","id":"\(id)","login":"\(login)","version":1,"deleted":\(deleted),"seq":1,
             "updated_at":"2026-12-21T10:00:00Z","body":\(body)}
            """.utf8))
    }

    private func item(_ kind: String, _ id: String, login: String = "ana", _ body: String) throws -> CloudTeammateItem {
        try XCTUnwrap(CloudTeammates.item(try record(kind, id, login: login, body: body), repo: Self.repo, project: "acme/app"))
    }

    private func work(_ fields: String, login: String = "ana") throws -> CloudTeammateItem {
        try item("work", "w1", login: login, #"{"id":"w1","title":"Search","#  + fields + "}")
    }

    private func errand(_ fields: String, login: String = "ana") throws -> CloudTeammateItem {
        try item("session", "s1", login: login, #"{"id":"s1","name":"Fix typo","work_id":"","#  + fields + "}")
    }

    private func entry(_ item: CloudTeammateItem, me: String = "ana") -> NavEntry {
        CloudTeammates.entry(item, projectTitle: "App", me: me)
    }

    /// Two parts of one question, a plan and a budget to approve.
    private static let waitingOnThree = """
        "phase":"awaiting_approval","plan":{"version":2,"body":"x"},"plan_waiting":2,"budget_waiting":{"version":2,"kind":"start"},
        "questions":[{"entry":7,"text":"Which?"},{"entry":7,"text":"When?"}]
        """

    // MARK: Commissions

    func testEveryPhaseHasTheMacsRingAndFill() throws {
        for phase in WorkPhase.allCases.map(\.rawValue) + ["some_new_phase"] {
            for closed in [false, true] {
                let e = entry(try work(#""phase":"\#(phase)","status":"\#(closed ? "closed" : "open")""#))
                XCTAssertEqual(e.request?.mark, RequestList.mark(phase: phase, closed: closed), "\(phase) closed \(closed)")
                XCTAssertEqual(e.request?.progress, RequestList.fraction(phase: phase, pieces: nil, closed: closed), "\(phase) closed \(closed)")
            }
        }
    }

    func testRealPiecesFillTheRingAndTheStatus() throws {
        let e = entry(try work(#""phase":"implementing","pieces_done":1,"pieces_total":4"#))
        XCTAssertEqual(e.request?.progress, 0.25)
        XCTAssertEqual(e.status, "Building · 1 of 4 pieces")
        XCTAssertEqual(entry(try work(#""phase":"implementing","pieces_done":9,"pieces_total":4"#)).request?.progress, 1,
                       "more done than there are is all done")
    }

    func testMyCommissionNeedsMeOnceForEachThingThatWaits() throws {
        let e = entry(try work(Self.waitingOnThree))
        XCTAssertEqual(e.needsYou, 3, "one question entry, the plan and the budget")
        XCTAssertEqual(e.state, .needsYou)
        XCTAssertEqual(e.status, "Waiting for you")
        XCTAssertEqual(e.subtitle, "App", "my own item names no owner")
        XCTAssertEqual(e.request?.needsYou, 3)
        XCTAssertTrue(e.request?.showsDot ?? false, "the red Needs-you dot")
        XCTAssertEqual(entry(try work(Self.waitingOnThree), me: "ANA").needsYou, 3, "logins ignore letter case")
    }

    func testAPlanWaitingIsReadFromThePhaseOfAMacThatDoesNotSayItOutright() throws {
        let e = entry(try work(#""phase":"awaiting_approval","plan":{"version":4,"body":"x"}"#))
        XCTAssertEqual(e.needsYou, 1)
        let none = try decodeWork(#"{"id":"w1","phase":"awaiting_approval"}"#)
        XCTAssertNil(none.planToApprove, "no plan, nothing to approve")
        XCTAssertEqual(try decodeWork(#"{"id":"w1","phase":"planning","plan_waiting":3}"#).planToApprove, 3)
        XCTAssertEqual(try decodeWork(#"{"id":"w1","phase":"awaiting_approval","plan":{"version":4}}"#).planToApprove, 4)
    }

    func testATeammatesCommissionNeverNeedsMe() throws {
        let theirs = try work(Self.waitingOnThree, login: "bo")
        let e = entry(theirs)
        XCTAssertEqual(e.needsYou, 0)
        XCTAssertFalse(e.needsMe)
        XCTAssertEqual(e.state, .working)
        XCTAssertEqual(e.status, "Waiting for an answer")
        XCTAssertEqual(e.subtitle, "bo · App")
        XCTAssertEqual(e.owner, "bo")
        XCTAssertFalse(e.isMine(me: "ana"))
        XCTAssertEqual(entry(theirs, me: "").needsYou, 0, "signed out, nothing is mine")
        XCTAssertEqual(entry(try work(Self.waitingOnThree), me: "").needsYou, 0)
    }

    func testATeammatesOpenItemsReadAsTheMacAlwaysWordedThem() throws {
        XCTAssertEqual(try work(#""phase":"implementing","paused":true,"pieces_done":1,"pieces_total":2"#, login: "bo").status,
                       "Building", "the phase alone")
        XCTAssertEqual(try work(#""phase":"awaiting_approval","plan_waiting":2"#, login: "bo").status, "Waiting for your approval")
        XCTAssertEqual(try work(#""phase":"implementing","questions":[{"entry":3,"text":"?"}]"#, login: "bo").status,
                       "Waiting for an answer")
        XCTAssertEqual(try errand(#""status":"working","pending_permissions":[{"id":"p1"}]"#, login: "bo").status,
                       "Waiting for permission")
        for status in ["working", "waiting", "approval", "finished", "stopped", "idle"] {
            let e = entry(try errand(#""status":"\#(status)""#, login: "bo"))
            XCTAssertEqual(e.status, StatusGlyph.words(status), status)
            XCTAssertEqual(e.state, .working, status)
        }
    }

    func testAFinishedCommissionGoesUnderEarlier() throws {
        let merged = entry(try work(Self.waitingOnThree.replacingOccurrences(of: "awaiting_approval", with: "merged")))
        XCTAssertTrue(merged.isFinished)
        XCTAssertEqual(merged.state, .finished)
        XCTAssertEqual(merged.needsYou, 0, "a finished commission waits on nobody")
        XCTAssertEqual(merged.status, "Delivered")
        XCTAssertTrue(merged.request?.isDelivered ?? false)
        let closed = entry(try work(#""phase":"implementing","status":"closed""#, login: "bo"))
        XCTAssertEqual(closed.status, "Closed")
        XCTAssertEqual(closed.state, .finished)
        let cancelled = entry(try work(#""phase":"cancelled""#))
        XCTAssertTrue(cancelled.isFinished)

        let open = entry(try work(#""phase":"implementing""#))
        let layout = NavList.layout(active: [open], earlier: [merged, closed])
        XCTAssertEqual(layout.groups.map(\.kind), [.repo, .earlier])
        XCTAssertEqual(layout.earlier.map(\.id), [merged.id, closed.id])
    }

    func testAnUntitledCommissionShowsItsObjective() throws {
        XCTAssertEqual(try item("work", "w1", #"{"id":"w1","objective":"Make it fast"}"#).title, "Make it fast")
    }

    // MARK: Errands

    func testMyErrandWaitingOnAToolCallNeedsMe() throws {
        let e = entry(try errand(#""status":"working","pending_permissions":[{"id":"p1","tool":"Bash"}]"#))
        XCTAssertEqual(e.needsYou, 1)
        XCTAssertEqual(e.state, .needsYou)
        XCTAssertEqual(e.status, "Waiting for you")
        XCTAssertEqual(e.kind, .task)
        XCTAssertEqual(e.sessionStatus, "working", "its dot")
    }

    func testMyErrandStandsAsTheMacsOwnErrandsDo() throws {
        for status in ["working", "waiting", "approval", "finished", "stopped"] {
            let e = entry(try errand(#""status":"\#(status)""#))
            let standing = TaskStanding.of(status: status, exited: false, closed: false, prState: "")
            XCTAssertEqual(e.state, standing.state, status)
            XCTAssertEqual(e.status, standing.label, status)
        }
    }

    func testAClosedErrandIsFinishedForEveryone() throws {
        for login in ["ana", "bo"] {
            let e = entry(try errand(#""status":"finished","closed":true,"pr_state":"MERGED","pending_permissions":[{"id":"p1"}]"#,
                                     login: login))
            XCTAssertTrue(e.isFinished, login)
            XCTAssertEqual(e.state, .finished, login)
            XCTAssertEqual(e.needsYou, 0, login)
            XCTAssertEqual(e.status, "Merged", login)
        }
    }

    func testOnlyCommissionsAndErrandsAreListed() throws {
        let repo = Self.repo
        XCTAssertNil(CloudTeammates.item(try record("session", "s2", body: #"{"id":"s2","work_id":"w1"}"#), repo: repo, project: ""),
                     "a commission's session is one of its agents")
        XCTAssertNil(CloudTeammates.item(try record("work", "w2", deleted: true, body: "null"), repo: repo, project: ""))
        XCTAssertNil(CloudTeammates.item(try record("todo", "t1", body: #"{"id":"t1"}"#), repo: repo, project: ""))
    }

    func testTheWhoseFilterAndPeopleGoByTheOwnersLogin() throws {
        let entries = [entry(try work(#""phase":"planning""#)), entry(try errand(#""status":"working""#, login: "bo")),
                       entry(try work(#""phase":"planning""#, login: "Bo"))]
        let whose = NavList.ownerControls(entries, owner: .all, me: "ana")
        XCTAssertEqual(whose.counts[.mine], 1)
        XCTAssertEqual(whose.counts[.others], 2)
        XCTAssertEqual(whose.people.map(\.login), ["bo"])
        XCTAssertEqual(whose.people.map(\.count), [2])
    }

    // MARK: Stepper and activity

    private func decodeWork(_ text: String) throws -> CloudWork {
        try JSONDecoder().decode(CloudWork.self, from: Data(text.utf8))
    }

    func testTheStepperIsTheMacs() throws {
        let paused = WorkStepper(cloud: try decodeWork(#"{"id":"w1","phase":"implementing","paused":true}"#))
        XCTAssertEqual(paused, WorkStepper(phase: "implementing", paused: true, closed: false))
        XCTAssertEqual(paused.caption, "Building · paused")
        XCTAssertTrue(WorkStepper(cloud: try decodeWork(#"{"id":"w1","phase":"planning","status":"paused"}"#)).paused,
                      "a Mac that sends only the status")
        XCTAssertEqual(WorkStepper(cloud: try decodeWork(#"{"id":"w1","phase":"done","status":"closed"}"#)).caption, "Delivered",
                       "closed in done is a legacy delivery")
        XCTAssertTrue(WorkStepper(cloud: try decodeWork(#"{"id":"w1","phase":"cancelled"}"#)).cancelled)
    }

    private func row(_ entry: String) throws -> WorkFeedView.Row {
        let e = try JSONDecoder().decode(CloudWorkEntry.self, from: Data(entry.utf8))
        return ActivityText.row(try XCTUnwrap(WorkEntry(cloud: e)))
    }

    func testAnApprovalReadsAsApprovedOrSentBack() throws {
        XCTAssertEqual(try row(#"{"id":4,"kind":"approval","data":{"approved":true,"version":3}}"#).headline,
                       "You approved the plan (version 3)")
        XCTAssertEqual(try row(#"{"id":4,"kind":"approval","data":{"approved":true,"auto":true,"version":3}}"#).headline,
                       "Plan approved automatically (version 3)")
        XCTAssertEqual(try row(#"{"id":4,"kind":"approval","data":{"approved":false,"version":3}}"#).headline,
                       "You sent the plan back (version 3)")
    }

    func testAPauseAndAClosingReadAsTheMacSaysThem() throws {
        XCTAssertEqual(try row(#"{"id":5,"kind":"phase","title":"Paused","data":{"paused":true}}"#).headline, "Paused")
        XCTAssertEqual(try row(#"{"id":5,"kind":"phase","title":"Resumed","data":{"paused":false}}"#).headline, "Resumed")
        XCTAssertEqual(try row(#"{"id":5,"kind":"phase","title":"closed","data":{"closed":true}}"#).headline, "Commission closed")
        XCTAssertEqual(try row(#"{"id":5,"kind":"phase","title":"Implementing"}"#).headline, "Now: Building")
    }

    func testABuildersDoneReportReadsAsFinished() throws {
        let done = try row(#"{"id":6,"kind":"progress","from_role":"worker","title":"The worker reports done","data":{"done":true}}"#)
        XCTAssertEqual(done.headline, "The builder says it is finished")
        XCTAssertEqual(try row(#"{"id":6,"kind":"progress","title":"Wired the store","body":"The worker reports progress"}"#).headline,
                       "Wired the store", "a milestone's words come from its title")
    }

    func testAnEntryKeepsItsTimeRolesAndQuietness() throws {
        let cloud = try JSONDecoder().decode(CloudWorkEntry.self, from: Data("""
            {"id":9,"at":"2026-12-21T10:00:00Z","kind":"decision","from_role":"manager","to_role":"owner","title":"Use SQLite",
             "class":"design","body":"Simple","data":{"disposition":"decide"}}
            """.utf8))
        let e = try XCTUnwrap(WorkEntry(cloud: cloud))
        XCTAssertEqual(e.id, 9)
        XCTAssertEqual(SessionOrder.date(e.at), cloud.at)
        XCTAssertEqual([e.kind, e.fromRole, e.toRole, e.title, e.cls, e.body],
                       ["decision", "manager", "owner", "Use SQLite", "design", "Simple"])
        XCTAssertTrue(WorkFeedView.isQuiet(e), "a decision the master only logged is quiet, as on the Mac")

        let fractional = try JSONDecoder().decode(CloudWorkEntry.self, from: Data(#"{"id":10,"at":"2026-12-21T10:00:00.25Z"}"#.utf8))
        let at = try XCTUnwrap(SessionOrder.date(try XCTUnwrap(WorkEntry(cloud: fractional)).at), "a fractional time reads back")
        XCTAssertEqual(at.timeIntervalSince1970, try XCTUnwrap(fractional.at).timeIntervalSince1970, accuracy: 0.001,
                       "its fraction of a second is kept")
        XCTAssertNil(WorkEntry(cloud: try JSONDecoder().decode(CloudWorkEntry.self, from: Data(#"{"id":0}"#.utf8))),
                     "an entry without an id is no entry")
    }
}
