import Foundation
import XCTest
@testable import AgentKit

/// The job dials as the app reads them: definitions and preset dials from GET /v1/work/policy, the job's own dials,
/// and the rule that a dial set to its preset's value is not custom.
final class DialsTests: XCTestCase {
    private let ids = WorkDials.ids

    /// The eight dials at one value each (others at 3), as the daemon sends them.
    private func dialsJSON(_ values: [String: Int]) -> JSON {
        var out: JSON = [:]
        for id in ids { out[id] = values[id] ?? 3 }
        return out
    }

    /// A preset at `level` whose dials are `values` (others at 3).
    private func presetJSON(_ level: Int, _ name: String, _ values: [String: Int] = [:]) -> JSON {
        ["level": level, "name": name, "groups": ["decides_alone": [], "decides_and_tells": [], "asks_first": []],
         "policy": ["level": level, "name": name, "gates": [:], "dials": dialsJSON(values)] as JSON] as JSON
    }

    private func definitionJSON(_ id: String, _ label: String) -> JSON {
        ["id": id, "label": label, "description": "About \(label).",
         "levels": [3, 1, 2].map { ["level": $0, "label": "\(label) \($0)", "description": "Level \($0) of \(label)."] as JSON }] as JSON
    }

    private func policySet() -> WorkPolicySet {
        WorkPolicySet(["default": 5,
                       "presets": [presetJSON(5, "Balanced"), presetJSON(1, "Free rein", ["discovery": 1]),
                                   presetJSON(3, "Light touch", ["discovery": 2, "code_review": 3])],
                       "dials": ids.map { definitionJSON($0, $0.capitalized) }] as JSON)
    }

    // MARK: Definitions

    func testDialDefinitionsParseInTheDaemonsOrderWithSortedPositions() {
        let set = policySet()
        XCTAssertEqual(set.dialDefinitions.map(\.id), ids)
        let discovery = set.dialDefinitions[0]
        XCTAssertEqual(discovery.label, "Discovery")
        XCTAssertEqual(discovery.positions.map(\.level), [1, 2, 3], "positions sorted loosest first")
        XCTAssertEqual(discovery.position(2)?.label, "Discovery 2")
        XCTAssertEqual(discovery.position(2)?.description, "Level 2 of Discovery.")
        XCTAssertNil(discovery.position(5), "a position the daemon did not send is nil")
    }

    func testAnOlderDaemonWithoutDialsHasNoDefinitions() {
        XCTAssertTrue(WorkPolicySet(["presets": [presetJSON(5, "Balanced")]] as JSON).dialDefinitions.isEmpty)
        XCTAssertTrue(WorkPolicySet().dialDefinitions.isEmpty)
    }

    // MARK: Dial values

    func testDialsNeedAllEightValuesAndClampRanges() {
        XCTAssertNil(WorkDials(["discovery": 1] as JSON), "a partial dials object is not read")
        let full = WorkDials(dialsJSON(["discovery": 9, "test_level": 0]))
        XCTAssertEqual(full?["discovery"], 5, "out of range is clamped to the strictest")
        XCTAssertEqual(full?["test_level"], 1)
        XCTAssertEqual(WorkDials(values: ["code_review": -4])["code_review"], 1)
    }

    func testDialsRoundTripThroughTheBodyForm() {
        let dials = WorkDials(values: ["supervision": 4, "consult_rights": 5])
        XCTAssertEqual(WorkDials(dials.json), dials)
        XCTAssertEqual(dials.json.int("supervision"), 4)
        XCTAssertEqual(Set(dials.json.keys), Set(ids))
    }

    // MARK: Presets and Custom

    func testPresetDialsComeFromThePolicyOfEachPreset() {
        let set = policySet()
        XCTAssertEqual(set.presetDials(1)?["discovery"], 1)
        XCTAssertEqual(set.presetDials(3)?["code_review"], 3)
        XCTAssertNil(set.presetDials(7), "a preset the daemon did not send has no dials")
    }

    func testAPresetsOwnDialsAreNotCustom() {
        let set = policySet()
        let preset = set.presetDials(5)
        XCTAssertNil(set.customDials(5, preset), "dials equal to the preset are stored as none")
        XCTAssertFalse(set.isCustom(5, preset))
        XCTAssertEqual(set.title(5, nil), "Balanced")
    }

    func testMovingOneDialMakesTheJobCustomFromItsPreset() {
        let set = policySet()
        var moved = set.presetDials(5) ?? WorkDials()
        moved["test_level"] = 4
        XCTAssertTrue(set.isCustom(5, moved))
        XCTAssertEqual(set.customDials(5, moved), moved, "the changed dials are what is sent")
        XCTAssertEqual(set.title(5, moved), "Custom (from Balanced)")
    }

    func testMovingADialBackToThePresetIsNotCustomAnyMore() {
        let set = policySet()
        var moved = set.presetDials(5) ?? WorkDials()
        moved["test_level"] = 4
        moved["test_level"] = 3
        XCTAssertFalse(set.isCustom(5, moved))
        XCTAssertNil(set.customDials(5, moved))
    }

    func testResettingToAPresetDropsTheFineTunedDials() {
        let set = policySet()
        var moved = set.presetDials(1) ?? WorkDials()
        moved["supervision"] = 5
        XCTAssertEqual(set.dials(1, fineTuned: moved)?["supervision"], 5)
        // Moving the preset slider drops the fine-tuned dials; the job then shows that preset's own values.
        XCTAssertEqual(set.dials(1, fineTuned: nil), set.presetDials(1))
        XCTAssertEqual(set.dials(1, fineTuned: nil)?["discovery"], 1)
        XCTAssertEqual(set.title(1, nil), "Free rein")
    }

    func testCustomDialsAreComparedWithTheLevelTheyWereSetOn() {
        let set = policySet()
        // Dials of preset 3 are not preset 5's: at level 5 they count as custom.
        XCTAssertTrue(set.isCustom(5, set.presetDials(3)))
        XCTAssertFalse(set.isCustom(3, set.presetDials(3)))
    }

    // MARK: The job's detail and the create body

    func testTheJobsDetailCarriesItsDialsWhenItHasThem() {
        let withDials = WorkDetail(["work": ["id": "w1", "title": "T", "phase": "planning", "autonomy": 5] as JSON,
                                    "policy": ["level": 5, "name": "Balanced", "dials": dialsJSON(["discovery": 4])] as JSON] as JSON)
        XCTAssertEqual(withDials?.dials?["discovery"], 4)
        let without = WorkDetail(["work": ["id": "w1", "title": "T", "phase": "planning", "autonomy": 5] as JSON,
                                  "policy": ["level": 5, "name": "Balanced"] as JSON] as JSON)
        XCTAssertNil(without?.dials)
    }

    func testTheCreateBodySendsDialsOnlyWhenTheyAreGiven() {
        let custom = WorkDials(values: ["consult_rights": 5])
        let body = WorkCreateBody.make(repo: "app", objective: "x", autonomy: 5, dials: custom)
        XCTAssertEqual(WorkDials(body.obj("dials")), custom)
        XCTAssertNil(WorkCreateBody.make(repo: "app", objective: "x", autonomy: 5)["dials"])

        var draft = RequestDraft()
        draft.dials = custom
        XCTAssertEqual(WorkDials(draft.workBody().obj("dials")), custom)
        XCTAssertNil(RequestDraft().workBody()["dials"])
    }
}
