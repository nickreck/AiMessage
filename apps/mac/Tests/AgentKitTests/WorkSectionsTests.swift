import XCTest
@testable import AgentKit

final class WorkSectionsTests: XCTestCase {
    private typealias S = WorkSectionID

    func testStageFromEveryPhase() {
        let expected: [WorkPhase: WorkPageStage] = [
            .planning: .planning, .awaitingApproval: .planning, .ready: .planning,
            .implementing: .building, .verifying: .building, .tweaking: .building,
            .done: .delivered, .prOpen: .delivered, .draftReady: .delivered, .inReview: .delivered,
            .merged: .delivered, .notMerged: .delivered, .cancelled: .delivered,
        ]
        XCTAssertEqual(Set(expected.keys), Set(WorkPhase.allCases), "every phase has a stage")
        for (phase, stage) in expected { XCTAssertEqual(WorkPageStage(phase: phase.rawValue), stage, phase.rawValue) }
    }

    func testAnUnknownPhaseIsPlanning() {
        XCTAssertEqual(WorkPageStage(phase: "from_the_future"), .planning)
        XCTAssertEqual(WorkPageStage(phase: ""), .planning)
    }

    func testWhatStartsOpenPerStage() {
        XCTAssertTrue(WorkPageStage.planning.requestStartsOpen && WorkPageStage.planning.planStartsOpen && WorkPageStage.planning.workStartsOpen)
        XCTAssertFalse(WorkPageStage.building.requestStartsOpen || WorkPageStage.building.planStartsOpen)
        XCTAssertTrue(WorkPageStage.building.workStartsOpen)
        XCTAssertFalse(WorkPageStage.delivered.workStartsOpen)
    }

    func testAPlanningCommissionHasTheWorkThenHistory() {
        XCTAssertEqual(WorkSections.visible(WorkSectionFacts(stage: .planning)), [.work, .history])
    }

    func testBuildingPutsTheWorkBeforeAnyOutcome() {
        let got = WorkSections.visible(WorkSectionFacts(hasNeeds: true, hasDeliverables: true, stage: .building))
        XCTAssertEqual(got, [.needsYou, .work, .deliverables, .history])
    }

    func testDeliveredPutsTheOutcomeBeforeTheWork() {
        let got = WorkSections.visible(WorkSectionFacts(hasDeliverables: true, hasSummary: true, hasWholeReview: true, stage: .delivered))
        XCTAssertEqual(got, [.summary, .deliverables, .wholeReview, .work, .history])
    }

    func testNeedsYouIsFirstAndOnlyWhenSomethingNeedsYouAndItIsEditable() {
        for stage in [WorkPageStage.planning, .building, .delivered] {
            XCTAssertFalse(WorkSections.visible(WorkSectionFacts(stage: stage)).contains(.needsYou))
            XCTAssertEqual(WorkSections.visible(WorkSectionFacts(hasNeeds: true, hasSummary: true, stage: stage)).first, .needsYou)
            XCTAssertFalse(WorkSections.visible(WorkSectionFacts(hasNeeds: true, readOnly: true, stage: stage)).contains(.needsYou))
        }
    }

    func testHistoryIsAlwaysLast() {
        for stage in [WorkPageStage.planning, .building, .delivered] {
            let all = WorkSectionFacts(hasNeeds: true, hasDeliverables: true, hasSummary: true, hasWholeReview: true, stage: stage)
            XCTAssertEqual(WorkSections.visible(all).last, .history)
            XCTAssertEqual(Set(WorkSections.visible(all)), Set(S.allCases), "nothing but the six blocks")
        }
    }

    // MARK: Step

    private let list: [S] = [.deliverables, .work, .history]

    func testStepForwardAndBack() {
        XCTAssertEqual(WorkSections.step(from: .work, by: 1, in: list), .history)
        XCTAssertEqual(WorkSections.step(from: .work, by: -1, in: list), .deliverables)
    }

    func testStepStaysOnTheEnds() {
        XCTAssertEqual(WorkSections.step(from: .history, by: 1, in: list), .history)
        XCTAssertEqual(WorkSections.step(from: .deliverables, by: -1, in: list), .deliverables)
    }

    func testStepFromNothingGoesToTheFirstSectionForward() {
        XCTAssertEqual(WorkSections.step(from: nil, by: 1, in: list), .deliverables)
        XCTAssertEqual(WorkSections.step(from: nil, by: -1, in: list), .deliverables)
    }

    func testStepFromAGoneSectionGoesToTheNextOneThatIsListed() {
        XCTAssertEqual(WorkSections.step(from: .wholeReview, by: 1, in: list), .work, "the review sits between deliverables and the work")
        XCTAssertEqual(WorkSections.step(from: .needsYou, by: 1, in: list), .deliverables)
        XCTAssertEqual(WorkSections.step(from: .history, by: 1, in: [.needsYou, .work]), .work, "past the end: the last section")
        XCTAssertEqual(WorkSections.step(from: .wholeReview, by: -1, in: list), .deliverables)
    }

    func testStepOverTheListedSectionsOfEachStage() {
        let facts = WorkSectionFacts(hasNeeds: true, hasDeliverables: true, stage: .delivered)
        let sections = WorkSections.visible(facts)
        XCTAssertEqual(sections, [.needsYou, .deliverables, .work, .history])
        XCTAssertEqual(WorkSections.step(from: .needsYou, by: 1, in: sections), .deliverables)
        XCTAssertEqual(WorkSections.step(from: .work, by: 1, in: sections), .history)
    }

    func testStepInAnEmptyListIsNil() {
        XCTAssertNil(WorkSections.step(from: nil, by: 1, in: []))
        XCTAssertNil(WorkSections.step(from: .work, by: -1, in: []))
    }
}
