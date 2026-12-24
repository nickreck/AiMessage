import Foundation
import XCTest
@testable import AgentKit

/// What the new-job forms remember: level, fine-tuned dials, planner care and budget, in an isolated defaults suite.
final class JobFormMemoryTests: XCTestCase {
    private func defaults() -> UserDefaults {
        let name = "jobform-test-" + UUID().uuidString
        let d = UserDefaults(suiteName: name)!
        addTeardownBlock { UserDefaults.standard.removePersistentDomain(forName: name) }
        return d
    }

    private func dialsJSON(_ values: [String: Int] = [:]) -> JSON {
        var out: JSON = [:]
        for id in WorkDials.ids { out[id] = values[id] ?? 3 }
        return out
    }

    private func presetJSON(_ level: Int, _ name: String) -> JSON {
        ["level": level, "name": name, "groups": ["decides_alone": [], "decides_and_tells": [], "asks_first": []],
         "policy": ["level": level, "name": name, "gates": [:], "dials": dialsJSON()] as JSON] as JSON
    }

    /// Presets whose dials are all 3.
    private func policySet() -> WorkPolicySet {
        WorkPolicySet(["default": 5, "presets": [presetJSON(5, "Balanced"), presetJSON(3, "Light touch")]] as JSON)
    }

    private func custom() -> WorkDials {
        var d = WorkDials()
        d["code_review"] = 5
        d["discovery"] = 1
        return d
    }

    func testNothingSavedLoadsEmpty() {
        XCTAssertEqual(JobFormMemory.load(from: defaults()), JobFormMemory.Saved())
    }

    func testSaveThenLoadRoundTripsLevelEffortBudgetAndDials() {
        let d = defaults()
        JobFormMemory.save(level: 7, dials: custom(), effort: "high", budget: "20", to: d)
        let saved = JobFormMemory.load(from: d)
        XCTAssertEqual(saved.level, 7)
        XCTAssertEqual(saved.dials, custom())
        XCTAssertEqual(saved.effort, "high")
        XCTAssertEqual(saved.budget, "20")
    }

    func testSavingWithoutDialsRemovesTheSavedDials() {
        let d = defaults()
        JobFormMemory.save(level: 5, dials: custom(), effort: "", budget: "", to: d)
        XCTAssertNotNil(JobFormMemory.load(from: d).dials)
        JobFormMemory.save(level: 5, dials: nil, effort: "", budget: "", to: d)
        XCTAssertNil(JobFormMemory.load(from: d).dials)
        XCTAssertNil(d.object(forKey: JobFormMemory.dialsKey), "the key itself is gone")
    }

    func testMalformedOrPartialDialsLoadAsNil() {
        let d = defaults()
        d.set("not a dictionary", forKey: JobFormMemory.dialsKey)
        XCTAssertNil(JobFormMemory.load(from: d).dials)
        d.set(["discovery": 2, "code_review": 4], forKey: JobFormMemory.dialsKey)
        XCTAssertNil(JobFormMemory.load(from: d).dials, "all eight dials are needed")
        var words = dialsJSON()
        words["discovery"] = "high"
        d.set(words, forKey: JobFormMemory.dialsKey)
        XCTAssertNil(JobFormMemory.load(from: d).dials, "a dial that is not a number")
    }

    func testALevelSavedWithoutTheScaleStillMigrates() {
        let d = defaults()
        d.set(3, forKey: JobFormMemory.levelKey)
        XCTAssertEqual(JobFormMemory.load(from: d).level, 5, "five-position 3 is nine-position 5")
        d.set(WorkPolicySet.maxLevel, forKey: JobFormMemory.levelScaleKey)
        XCTAssertEqual(JobFormMemory.load(from: d).level, 3, "with the scale saved the level is kept")
    }

    func testRestoreFillsTheDraftAndKeepsCustomDials() {
        let d = defaults()
        JobFormMemory.save(level: 3, dials: custom(), effort: "high", budget: "12", to: d)
        var draft = RequestDraft()
        JobFormMemory.restore(into: &draft, from: d, policySet: policySet(), settings: [:])
        XCTAssertEqual(draft.level, 3)
        XCTAssertEqual(draft.dials, custom())
        XCTAssertEqual(draft.plannerEffort, "high")
        XCTAssertEqual(draft.budgetText, "12")
    }

    func testRestoreDropsDialsThatNowEqualThePreset() {
        let d = defaults()
        JobFormMemory.save(level: 5, dials: WorkDials(), effort: "", budget: "", to: d)
        var draft = RequestDraft()
        JobFormMemory.restore(into: &draft, from: d, policySet: policySet(), settings: [:])
        XCTAssertNil(draft.dials)
    }

    func testRestoreFallsBackToSettingsWhenNothingWasSaved() {
        var draft = RequestDraft()
        JobFormMemory.restore(into: &draft, from: defaults(), policySet: policySet(),
                              settings: ["work_autonomy": 3, "work_planner_effort": "low"])
        XCTAssertEqual(draft.level, 3)
        XCTAssertNil(draft.dials)
        XCTAssertEqual(draft.plannerEffort, "low")
        XCTAssertEqual(draft.budgetText, "")
    }

    func testRememberSavesOnlyCustomDials() {
        let d = defaults()
        var draft = RequestDraft()
        draft.level = 5
        draft.dials = WorkDials()  // equals the preset
        draft.budgetText = "9"
        JobFormMemory.remember(draft, policySet: policySet(), to: d)
        XCTAssertNil(JobFormMemory.load(from: d).dials)
        draft.dials = custom()
        JobFormMemory.remember(draft, policySet: policySet(), to: d)
        XCTAssertEqual(JobFormMemory.load(from: d).dials, custom())
        XCTAssertEqual(JobFormMemory.load(from: d).budget, "9")
    }

    func testTheDraftBodyCarriesNoStrictnessLimits() {
        let body = WorkCreateBody.make(repo: "app", objective: "x", autonomy: 3)
        XCTAssertNil(body["review_rounds"])
        XCTAssertNil(body["consult_limit"])
    }
}
