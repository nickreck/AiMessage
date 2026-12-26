import XCTest
@testable import AgentKit

final class WorkSectionsTests: XCTestCase {
    private typealias S = WorkSectionID

    // MARK: Overview cards

    func testPlanningShowsTheWorkTheSpendAndTheLinks() {
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts()), [.work, .spend, .links])
    }

    func testTheDeliverableCardShowsOnceThereIsSomethingInIt() {
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts(hasDeliverables: true)), [.deliverable, .work, .spend, .links])
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts(hasSummary: true)), [.deliverable, .work, .spend, .links],
                       "the summary line alone fills the card")
    }

    func testNeedsYouOnlyWhenSomethingNeedsYouAndTheCommissionCanChange() {
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts(hasNeeds: true)).first, .needsYou)
        XCTAssertFalse(WorkSections.visible(WorkSectionFacts(hasNeeds: true, readOnly: true)).contains(.needsYou))
    }

    func testTheOrderIsTheDeclaredOrder() {
        let all = WorkSectionFacts(hasNeeds: true, hasDeliverables: true, hasSummary: true, pieces: [.init("a")], hasWholeReview: true)
        XCTAssertEqual(WorkSections.visible(all), S.allCases)
        XCTAssertEqual(S.allCases, [.needsYou, .deliverable, .work, .spend, .links])
    }

    // MARK: The work card

    private typealias Agent = WorkSectionFacts.Agent
    private typealias Piece = WorkSectionFacts.Piece

    private let master = Agent("m", role: "manager")

    func testTheWorkCardHasNoAgentRows() {
        let agents = [master, Agent("w", role: "worker"), Agent("x")]
        XCTAssertEqual(WorkSections.workRows(WorkSectionFacts(agents: agents)), [.request, .plan], "the agents are behind the Agents link")
        XCTAssertEqual(WorkSections.workRows(WorkSectionFacts(pieces: [Piece("login", builder: "w")], agents: agents)),
                       [.request, .plan, .piece("login")])
    }

    func testTheReviewOfTheWholeChangeComesAfterThePieces() {
        let facts = WorkSectionFacts(pieces: [Piece("login")], hasWholeReview: true)
        XCTAssertEqual(WorkSections.workRows(facts), [.request, .plan, .piece("login"), .wholeReview])
    }

    // MARK: The agents panel

    private func ids(_ facts: WorkSectionFacts) -> [String] { WorkSections.agentLines(facts).map(\.id) }

    func testTheAgentsPanelListsTheMasterFirstWithAndWithoutPieces() {
        let agents = [Agent("w", role: "worker"), master, Agent("r", role: "reviewer")]
        XCTAssertEqual(ids(WorkSectionFacts(agents: agents)), ["m", "w", "r"])
        XCTAssertEqual(ids(WorkSectionFacts(pieces: [Piece("login", builder: "w", reviewer: "r")], agents: agents)), ["m", "w", "r"])
    }

    func testBuildersReviewersAndUnclaimedSessionsAreAllListed() {
        let facts = WorkSectionFacts(pieces: [Piece("login", builder: "w1", reviewer: "r1"), Piece("ui", builder: "w2", reviewer: "r1")],
                                     agents: [master, Agent("w1", role: "worker"), Agent("r1", role: "reviewer"),
                                              Agent("w2", role: "worker"), Agent("r9", role: "reviewer")])
        XCTAssertEqual(WorkSections.agentLines(facts), [
            .init(id: "m", pieces: []), .init(id: "w1", pieces: ["login"]), .init(id: "r1", pieces: ["login", "ui"]),
            .init(id: "w2", pieces: ["ui"]), .init(id: "r9", pieces: []),
        ])
    }

    func testNoAgentIsListedTwice() {
        let facts = WorkSectionFacts(agents: [master, Agent("x"), Agent("x"), Agent("m2", role: "manager"), master])
        XCTAssertEqual(ids(facts), ["m", "x", "m2"])
    }

    func testAnAgentOpensFromTheAgentsLink() {
        XCTAssertEqual(WorkSections.links, [.agents, .activity, .questions, .bugs])
        XCTAssertTrue(WorkInspector.agent("w").opens(from: .agents))
        XCTAssertFalse(WorkInspector.agent("w").opens(from: .activity))
        XCTAssertTrue(WorkInspector.bugs.opens(from: .bugs))
        XCTAssertEqual(WorkInspector.agent("w").card, .links)
        XCTAssertEqual(WorkSections.keep(.inspector(.agents), WorkSectionFacts()), .inspector(.agents))
    }

    func testEveryTargetSitsOnACardThatOpensIt() {
        let facts = WorkSectionFacts(pieces: [Piece("login")], agents: [master], hasWholeReview: true)
        for row in WorkSections.workRows(facts) { XCTAssertEqual(row.card, .work) }
        for link in WorkSections.links { XCTAssertEqual(link.card, .links) }
        XCTAssertEqual(WorkInspector.deliverables.card, .deliverable)
        XCTAssertEqual(WorkInspector.pullRequest("x").card, .deliverable)
        XCTAssertEqual(WorkInspector.pullRequest("x").title, "Pull request")
        XCTAssertEqual(WorkInspector.spend.card, .spend)
    }

    func testThePlanLine() {
        let current = WorkPlan(["version": 2, "state": "current"])
        let proposed = WorkPlan(["version": 3, "state": "proposed"])
        XCTAssertEqual(WorkSections.planLine(current: nil, proposed: nil), "Not written yet")
        XCTAssertEqual(WorkSections.planLine(current: nil, proposed: WorkPlan(["version": 1, "state": "proposed"])), "Version 1 · waiting for your approval")
        XCTAssertEqual(WorkSections.planLine(current: current, proposed: nil), "Version 2 · approved")
        XCTAssertEqual(WorkSections.planLine(current: current, proposed: proposed), "Version 2 · a change is waiting for your approval")
    }

    // MARK: Panel

    func testThePanelHoldsTheChatOrOneInspector() {
        XCTAssertNil(WorkPanel.chat.inspector)
        XCTAssertEqual(WorkPanel.inspector(.plan).inspector, .plan)
    }

    func testAnInspectorWhoseSubjectIsGoneCloses() {
        let facts = WorkSectionFacts(pieces: [Piece("login")], agents: [master])
        XCTAssertEqual(WorkSections.keep(.inspector(.piece("login")), facts), .inspector(.piece("login")))
        XCTAssertNil(WorkSections.keep(.inspector(.piece("dropped")), facts))
        XCTAssertEqual(WorkSections.keep(.inspector(.agent("m")), facts), .inspector(.agent("m")), "an agent stays open once pieces exist")
        XCTAssertNil(WorkSections.keep(.inspector(.agent("gone")), facts))
        XCTAssertNil(WorkSections.keep(.inspector(.deliverables), facts))
        XCTAssertNil(WorkSections.keep(.inspector(.wholeReview), facts))
        XCTAssertEqual(WorkSections.keep(.inspector(.deliverables), WorkSectionFacts(hasSummary: true)), .inspector(.deliverables))
    }

    func testTheDeliverableRows() {
        XCTAssertEqual(WorkSections.deliverableRows(WorkSectionFacts()), [])
        XCTAssertEqual(WorkSections.deliverableRows(WorkSectionFacts(hasDeliverables: true)), [.deliverables], "links only")
        XCTAssertEqual(WorkSections.deliverableRows(WorkSectionFacts(hasSummary: true)), [.deliverables], "a report only")
        let two = WorkSectionFacts(hasDeliverables: true, pullRequestProjects: ["a", "b"])
        XCTAssertEqual(WorkSections.deliverableRows(two), [.pullRequest("a"), .pullRequest("b")], "read pull requests replace the links row")
        var delivered = two
        delivered.hasSummary = true
        XCTAssertEqual(WorkSections.deliverableRows(delivered), [.pullRequest("a"), .pullRequest("b"), .deliverables])
        XCTAssertEqual(WorkSections.deliverableRows(WorkSectionFacts(hasDeliverables: true, pullRequestProjects: ["a"])), [.pullRequest("a")])
    }

    func testAPullRequestPanelStaysWhileItsProjectIsListed() {
        let facts = WorkSectionFacts(hasDeliverables: true, pullRequestProjects: ["a", "b"])
        XCTAssertEqual(WorkSections.keep(.inspector(.pullRequest("a")), facts), .inspector(.pullRequest("a")))
        let onlyB = WorkSectionFacts(hasDeliverables: true, pullRequestProjects: ["b"])
        XCTAssertNil(WorkSections.keep(.inspector(.pullRequest("a")), onlyB), "its project went away while another is still listed")
        XCTAssertNil(WorkSections.keep(.inspector(.pullRequest("a")), WorkSectionFacts()))
    }

    func testTheSummaryPanelClosesOnceTheSummaryRowIsGone() {
        let linksOnly = WorkSectionFacts(hasDeliverables: true)
        XCTAssertEqual(WorkSections.keep(.inspector(.deliverables), linksOnly), .inspector(.deliverables))
        let read = WorkSectionFacts(hasDeliverables: true, pullRequestProjects: ["a"])
        XCTAssertNil(WorkSections.keep(.inspector(.deliverables), read), "the pull requests arrived and there is no report")
        let readAndReported = WorkSectionFacts(hasDeliverables: true, hasSummary: true, pullRequestProjects: ["a"])
        XCTAssertEqual(WorkSections.keep(.inspector(.deliverables), readAndReported), .inspector(.deliverables))
    }

    func testTheChatAndTheAlwaysThereInspectorsStay() {
        XCTAssertEqual(WorkSections.keep(.chat, WorkSectionFacts()), .chat)
        XCTAssertNil(WorkSections.keep(nil, WorkSectionFacts()))
        for target in [WorkInspector.request, .plan, .agents, .spend, .activity, .questions, .bugs] {
            XCTAssertEqual(WorkSections.keep(.inspector(target), WorkSectionFacts()), .inspector(target))
        }
    }

    // MARK: Deliverable line

    private func pr(_ extra: JSON) -> PullRequestPage {
        var j: JSON = ["number": 42, "state": "OPEN", "draft": true, "phase": "pr_open"]
        j.merge(extra) { _, new in new }
        return PullRequestPage(j)!
    }

    func testADraftPullRequestAsksToBeMarkedReady() {
        let line = WorkDeliverableLine(pr(["ci": "failing", "checks": [["state": "failing"], ["state": "passing"]] as [JSON]]))
        XCTAssertEqual(line.title, "Pull request #42")
        XCTAssertEqual(line.state, "Draft")
        XCTAssertEqual(line.checks, "Checks: 1 failing · 1 passing")
        XCTAssertEqual(line.next, "Next: mark it ready for review when you are happy with it.")
    }

    func testAPullRequestInReviewAsksToBeMerged() {
        let line = WorkDeliverableLine(pr(["draft": false, "phase": "in_review", "ci": "passing"]))
        XCTAssertEqual(line.state, "Open for review")
        XCTAssertEqual(line.checks, "Checks: passing", "without a list of checks, the overall result")
        XCTAssertEqual(line.next, "Next: review it and merge it. Merging finishes this commission.")
    }

    func testAWaitingMergeAndATweakRoundSayWhatTheyWaitFor() {
        XCTAssertEqual(WorkDeliverableLine(pr(["draft": false, "phase": "in_review", "merge": ["reason": "A check is running."] as JSON])).next,
                       "Waiting to merge: A check is running.")
        XCTAssertEqual(WorkDeliverableLine(pr(["phase": "tweaking"])).next, "Changes are being made to this pull request.")
    }

    func testAFinishedPullRequestHasNoNextStep() {
        let merged = WorkDeliverableLine(pr(["state": "MERGED", "draft": false]))
        XCTAssertEqual(merged.state, "Merged")
        XCTAssertNil(merged.next)
        XCTAssertNil(merged.checks)
        XCTAssertEqual(WorkDeliverableLine(pr(["state": "CLOSED"])).state, "Closed without merging")
    }

    // MARK: Step

    private let list: [S] = [.deliverable, .work, .links]

    func testStepForwardAndBack() {
        XCTAssertEqual(WorkSections.step(from: .deliverable, by: 1, in: list), .work)
        XCTAssertEqual(WorkSections.step(from: .links, by: -1, in: list), .work)
    }

    func testStepStaysOnTheEnds() {
        XCTAssertEqual(WorkSections.step(from: .links, by: 1, in: list), .links)
        XCTAssertEqual(WorkSections.step(from: .deliverable, by: -1, in: list), .deliverable)
    }

    func testStepFromNothingGoesToTheFirstCard() {
        XCTAssertEqual(WorkSections.step(from: nil, by: 1, in: list), .deliverable)
        XCTAssertEqual(WorkSections.step(from: nil, by: -1, in: list), .deliverable)
    }

    func testStepFromAGoneCardGoesToTheNextOneThatIsListed() {
        XCTAssertEqual(WorkSections.step(from: .spend, by: 1, in: list), .links, "the spend sits between the work and the links")
        XCTAssertEqual(WorkSections.step(from: .needsYou, by: 1, in: list), .deliverable)
        XCTAssertEqual(WorkSections.step(from: .spend, by: 1, in: [.needsYou, .work]), .work, "past the end: the last card")
        XCTAssertEqual(WorkSections.step(from: .spend, by: -1, in: list), .deliverable)
    }

    func testStepInAnEmptyListIsNil() {
        XCTAssertNil(WorkSections.step(from: nil, by: 1, in: []))
        XCTAssertNil(WorkSections.step(from: .work, by: -1, in: []))
    }
}
