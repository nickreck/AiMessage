import XCTest
@testable import AgentKit

final class RequestListTests: XCTestCase {
    private func work(_ id: String, phase: String = "implementing", needs: Int = 0, updated: String = "2026-12-17T10:00:00Z",
                      repo: String = "app", extra: JSON = [:]) -> WorkItem {
        var j: JSON = ["id": id, "title": "Request \(id)", "repo": repo, "phase": phase, "needs_you": needs,
                       "created_at": "2026-12-17T08:00:00Z", "updated_at": updated]
        for (k, v) in extra { j[k] = v }
        return WorkItem(j)!
    }

    private func items(_ works: [WorkItem], fast: [FastLaneItem] = []) -> [RequestItem] { RequestList.items(works: works, fast: fast) }

    // MARK: Order and sections

    func testNeedsYouFirstThenMostRecentActivity() {
        let all = items([work("old", updated: "2026-12-17T09:00:00Z"), work("new", updated: "2026-12-17T11:00:00Z"),
                         work("ask", needs: 2, updated: "2026-12-17T08:30:00Z")])
        XCTAssertEqual(RequestList.layout(all).active.map(\.id), ["w:ask", "w:new", "w:old"])
    }

    func testFinishedRequestsStayUnderEarlierNewestFirst() {
        let all = items([work("a"), work("d1", phase: "merged", updated: "2026-12-16T10:00:00Z"),
                         work("c", phase: "planning", extra: ["closed": true]), work("d2", phase: "merged", updated: "2026-12-17T12:00:00Z")])
        let l = RequestList.layout(all)
        XCTAssertEqual(l.active.map(\.id), ["w:a"])
        XCTAssertEqual(l.earlier.map(\.id), ["w:d2", "w:c", "w:d1"], "newest first")
        XCTAssertEqual(l.ids, ["w:a", "w:d2", "w:c", "w:d1"], "the arrow keys walk active rows, then earlier ones")
        XCTAssertEqual(l.earlier.map(\.status), ["Delivered", "Closed", "Delivered"])
        XCTAssertTrue(l.earlier.allSatisfy { $0.isFinished && !$0.showsDot })
    }

    func testEarlierIsCutAndShowMoreAddsAPage() {
        let finished = (0..<25).map { work("d\($0)", phase: "merged", updated: String(format: "2026-12-17T10:%02d:00Z", $0)) }
        let all = items(finished)
        let first = RequestList.layout(all)
        XCTAssertEqual(first.earlier.count, RequestList.earlierPage)
        XCTAssertEqual(first.earlier.first?.id, "w:d24")
        XCTAssertEqual(first.hiddenEarlier, 15)
        let more = RequestList.layout(all, earlierShown: RequestList.earlierPage * 2)
        XCTAssertEqual(more.earlier.count, 20)
        XCTAssertEqual(more.hiddenEarlier, 5)
        XCTAssertEqual(RequestList.layout(all, earlierShown: 999).hiddenEarlier, 0)
        XCTAssertEqual(RequestList.layout(all, query: "request").hiddenEarlier, 0, "a search shows every match")
    }

    func testQuickFixesAreRequestsToo() {
        let fast = [FastLaneItem(id: "s1", name: "Typo", project: "app", status: "working", exited: false, updatedAt: "2026-12-17T12:00:00Z"),
                    FastLaneItem(id: "s2", name: "Button", project: "app", status: "approval", exited: false, updatedAt: "2026-12-17T07:00:00Z"),
                    FastLaneItem(id: "s3", name: "Old", project: "app", status: "working", exited: true)]
        let l = RequestList.layout(items([work("a")], fast: fast))
        XCTAssertEqual(l.active.map(\.id), ["s2", "s1", "w:a"], "needs you, then the newest")
        XCTAssertEqual(l.active.first { $0.id == "s2" }?.status, "Waiting for you")
        XCTAssertEqual(l.active.first { $0.id == "s1" }?.status, "Building")
        XCTAssertNil(l.active.first { $0.id == "s1" }?.progress)
        XCTAssertTrue(l.active[0].isFast)
        XCTAssertEqual(l.earlier.map(\.id), ["s3"])
    }

    // MARK: Filter and search

    func testProjectFilter() {
        let all = items([work("a", repo: "web"), work("b", repo: "api"), work("c", phase: "merged", repo: "web")])
        let l = RequestList.layout(all, project: "web")
        XCTAssertEqual(l.ids, ["w:a", "w:c"])
        XCTAssertEqual(RequestList.layout(all, project: "").ids.count, 3, "empty means every project")
        XCTAssertTrue(RequestList.layout(all, project: "gone").isEmpty)
    }

    func testSearchByTitleAndProjectTitle() {
        let all = items([work("a", repo: "web", extra: ["title": "Add a login page"]), work("b", repo: "api", extra: ["title": "Speed up search"])])
        XCTAssertEqual(RequestList.layout(all, query: " LOGIN ").ids, ["w:a"])
        XCTAssertEqual(RequestList.layout(all, query: "api").ids, ["w:b"], "the project name matches")
        XCTAssertEqual(RequestList.layout(all, query: "storefront", titles: ["web": "Storefront"]).ids, ["w:a"], "the title the owner sees matches")
        XCTAssertEqual(RequestList.layout(all, query: "add page").ids, ["w:a"], "every word must match, in any order")
        XCTAssertTrue(RequestList.layout(all, query: "zzz").isEmpty)
        XCTAssertEqual(RequestList.layout(all, project: "api", query: "login").ids, [], "filter and search combine")
    }

    // MARK: Rows

    func testDotAndBadgeRules() {
        let ask = RequestList.item(work: work("a", needs: 3))
        XCTAssertTrue(ask.showsDot)
        XCTAssertEqual(ask.needsYou, 3)
        XCTAssertEqual(ask.status, "Waiting for you")
        XCTAssertFalse(RequestList.item(work: work("a")).showsDot)
        XCTAssertFalse(RequestList.item(work: work("a", phase: "merged", needs: 2)).showsDot, "a delivered request waits on nobody")
        XCTAssertNil(RequestList.badge(0))
        XCTAssertEqual(RequestList.badge(4), "4")
        XCTAssertEqual(RequestList.badge(100), "99+")
    }

    func testDockBadgeCountsRequestsAndClearsAtZero() {
        let all = items([work("a", needs: 3), work("b", needs: 1), work("c"), work("d", phase: "merged", needs: 2)],
                        fast: [FastLaneItem(id: "s", name: "Fix", project: "app", status: "approval", exited: false)])
        XCTAssertEqual(RequestList.waitingCount(all), 3)
        XCTAssertEqual(RequestList.dockBadge(waiting: 3), "3")
        XCTAssertNil(RequestList.dockBadge(waiting: 0), "cleared at zero")
        XCTAssertEqual(RequestList.waitingCount([]), 0)
    }

    func testProgressFromPiecesElsePhase() {
        XCTAssertEqual(RequestList.fraction(phase: "implementing", pieces: PieceProgress(done: 2, total: 5)), 0.4)
        XCTAssertEqual(RequestList.fraction(phase: "implementing", pieces: PieceProgress(done: 9, total: 5)), 1)
        XCTAssertEqual(RequestList.fraction(phase: "planning", pieces: nil)!, 1.0 / 5, accuracy: 1e-9)
        XCTAssertEqual(RequestList.fraction(phase: "implementing", pieces: PieceProgress(done: 0, total: 0))!, 4.0 / 5, accuracy: 1e-9)
        XCTAssertEqual(RequestList.fraction(phase: "done", pieces: nil), 1, "opening the pull request")
        XCTAssertEqual(RequestList.fraction(phase: "done", pieces: nil, closed: true), 1, "a legacy delivery")
        XCTAssertEqual(RequestList.fraction(phase: "merged", pieces: nil, closed: true), 1)
        XCTAssertNil(RequestList.fraction(phase: "not_merged", pieces: nil, closed: true))
        XCTAssertNil(RequestList.fraction(phase: "cancelled", pieces: nil))
        XCTAssertNil(RequestList.fraction(phase: "something_new", pieces: nil))
    }

    func testFractionFillsFromPullRequestOpening() {
        let partial = PieceProgress(done: 1, total: 5)
        for phase in ["done", "pr_open", "draft_ready", "in_review"] {
            XCTAssertEqual(RequestList.fraction(phase: phase, pieces: partial), 1, phase)
            XCTAssertEqual(RequestList.fraction(phase: phase, pieces: nil), 1, phase)
        }
        XCTAssertEqual(RequestList.fraction(phase: "verifying", pieces: partial), 0.2, "pieces count before the pull request")
        let steps = ["planning", "awaiting_approval", "ready", "implementing", "verifying"]
        for (i, phase) in steps.enumerated() {
            XCTAssertEqual(RequestList.fraction(phase: phase, pieces: nil)!, Double(i + 1) / 5, accuracy: 1e-9, phase)
        }
        XCTAssertEqual(RequestList.fraction(phase: "done", pieces: partial, closed: true), 1, "a legacy delivery with pieces")
        XCTAssertNil(RequestList.fraction(phase: "cancelled", pieces: partial))
        XCTAssertNil(RequestList.fraction(phase: "not_merged", pieces: partial, closed: true))
    }

    func testRingStageForEveryPhase() {
        let expected: [WorkPhase: RingStage] = [
            .planning: .building, .awaitingApproval: .building, .ready: .building, .implementing: .building, .verifying: .building,
            .done: .prOpen, .prOpen: .prOpen, .draftReady: .draftReady, .inReview: .readyToMerge,
            .merged: .building, .notMerged: .building, .cancelled: .building,
        ]
        XCTAssertEqual(expected.count, WorkPhase.allCases.count)
        for phase in WorkPhase.allCases {
            XCTAssertEqual(RequestList.ringStage(phase: phase.rawValue), expected[phase], phase.rawValue)
        }
        XCTAssertEqual(RequestList.ringStage(phase: "something_new"), .building)
        XCTAssertEqual(RequestList.ringStage(phase: ""), .building)
    }

    func testItemCarriesRingStage() {
        XCTAssertEqual(RequestList.item(work: work("a", phase: "draft_ready")).ringStage, .draftReady)
        XCTAssertEqual(RequestList.item(work: work("b", phase: "in_review")).ringStage, .readyToMerge)
        XCTAssertEqual(RequestList.item(work: work("c", phase: "pr_open")).ringStage, .prOpen)
        XCTAssertEqual(RequestList.item(work: work("d")).ringStage, .building)
        XCTAssertEqual(RequestList.item(fast: FastLaneItem(id: "s", name: "Fix", project: "app", status: "working", exited: false)).ringStage, .building)
    }

    func testStatusAndMonogram() {
        let item = RequestList.item(work: work("a", extra: ["pieces_total": 5, "pieces_done": 2, "title": "fix the login"]))
        XCTAssertEqual(item.monogram, "F")
        XCTAssertEqual(item.status, "Building · 2 of 5 pieces")
        XCTAssertEqual(RequestList.item(work: work("b", phase: "planning")).status, "Planning")
        XCTAssertEqual(RequestList.item(work: work("b", extra: ["paused": true])).status, "Building · paused")
        XCTAssertEqual(RequestList.monogram("  ...  "), "•")
        XCTAssertEqual(RequestList.monogram("  3 things"), "3")
    }

    // MARK: Times

    func testRelativeTimeReadsLikeMessages() {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "UTC")!
        let locale = Locale(identifier: "en_US")
        let now = SessionOrder.date("2026-12-18T15:00:00Z")!
        func at(_ iso: String) -> String { RequestList.relativeTime(SessionOrder.date(iso), now: now, calendar: cal, locale: locale) }
        XCTAssertEqual(at("2026-12-18T14:59:40Z"), "Now")
        XCTAssertEqual(at("2026-12-18T10:30:00Z").replacingOccurrences(of: "\u{202F}", with: " "), "10:30 AM", "newer systems put a narrow space before AM")
        XCTAssertEqual(at("2026-12-17T23:00:00Z"), "Yesterday")
        XCTAssertEqual(at("2026-12-15T09:00:00Z"), "Tue")
        XCTAssertEqual(at("2026-12-02T09:00:00Z"), "Dec 2")
        XCTAssertEqual(at("2025-11-02T09:00:00Z"), "11/2/2025")
        XCTAssertEqual(RequestList.relativeTime(nil, now: now), "")
    }
}
