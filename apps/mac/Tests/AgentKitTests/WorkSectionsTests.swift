import XCTest
@testable import AgentKit

final class WorkSectionsTests: XCTestCase {
    private typealias S = WorkSectionID

    func testPlanningShowsNoEmptyDeliverablesPiecesSummaryOrReview() {
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts()),
                       [.agents, .request, .plan, .spend, .activity, .questions, .bugs, .related, .involvement])
    }

    func testBuildingShowsTheBoardAndTheDeliverables() {
        let got = WorkSections.visible(WorkSectionFacts(hasDeliverables: true, hasPieces: true))
        XCTAssertEqual(got, [.deliverables, .agents, .request, .plan, .pieces, .spend, .activity, .questions, .bugs, .related, .involvement])
    }

    func testDeliveredAddsTheSummaryAndTheWholeReview() {
        let got = WorkSections.visible(WorkSectionFacts(hasDeliverables: true, hasSummary: true, hasPieces: true, hasWholeReview: true))
        XCTAssertEqual(got.prefix(3), [.deliverables, .summary, .agents])
        XCTAssertTrue(got.contains(.wholeReview))
        XCTAssertLessThan(got.firstIndex(of: .pieces)!, got.firstIndex(of: .wholeReview)!)
    }

    func testReadOnlyHasNoNeedsYouAndNoRelatedWork() {
        let got = WorkSections.visible(WorkSectionFacts(hasNeeds: true, readOnly: true))
        XCTAssertFalse(got.contains(.needsYou))
        XCTAssertFalse(got.contains(.related))
        XCTAssertTrue(got.contains(.involvement))
    }

    func testNeedsYouOnlyWhenSomethingNeedsYou() {
        XCTAssertFalse(WorkSections.visible(WorkSectionFacts()).contains(.needsYou))
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts(hasNeeds: true)).first, .needsYou)
    }

    func testDetailsOnlyWithHealth() {
        XCTAssertFalse(WorkSections.visible(WorkSectionFacts()).contains(.details))
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts(hasHealth: true)).last, .details)
    }

    func testTheOrderIsTheDeclaredOrder() {
        let all = WorkSectionFacts(hasNeeds: true, hasDeliverables: true, hasSummary: true, hasPieces: true, hasWholeReview: true, hasHealth: true)
        XCTAssertEqual(WorkSections.visible(all), S.allCases)
        for facts in [WorkSectionFacts(), WorkSectionFacts(hasPieces: true), all] {
            let got = WorkSections.visible(facts)
            XCTAssertEqual(got, S.allCases.filter(got.contains))
        }
    }

    // MARK: Step

    private let list: [S] = [.deliverables, .agents, .plan, .activity]

    func testStepForwardAndBack() {
        XCTAssertEqual(WorkSections.step(from: .agents, by: 1, in: list), .plan)
        XCTAssertEqual(WorkSections.step(from: .plan, by: -1, in: list), .agents)
    }

    func testStepStaysOnTheEnds() {
        XCTAssertEqual(WorkSections.step(from: .activity, by: 1, in: list), .activity)
        XCTAssertEqual(WorkSections.step(from: .deliverables, by: -1, in: list), .deliverables)
    }

    func testStepFromNothingGoesToTheFirstSectionForward() {
        XCTAssertEqual(WorkSections.step(from: nil, by: 1, in: list), .deliverables)
        XCTAssertEqual(WorkSections.step(from: nil, by: -1, in: list), .deliverables)
    }

    func testStepFromAGoneSectionGoesToTheNextOneThatIsListed() {
        XCTAssertEqual(WorkSections.step(from: .request, by: 1, in: list), .plan, "the request sits between agents and plan")
        XCTAssertEqual(WorkSections.step(from: .needsYou, by: 1, in: list), .deliverables)
        XCTAssertEqual(WorkSections.step(from: .bugs, by: 1, in: list), .activity, "past the end: the last section")
        XCTAssertEqual(WorkSections.step(from: .request, by: -1, in: list), .deliverables)
    }

    func testStepInAnEmptyListIsNil() {
        XCTAssertNil(WorkSections.step(from: nil, by: 1, in: []))
        XCTAssertNil(WorkSections.step(from: .plan, by: -1, in: []))
    }
}
