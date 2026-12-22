import Foundation
import XCTest
@testable import AgentKit

/// The New commission form's "How involved" rules: the layout per audience, the choice a draft opens on, and
/// what the level and dials become after each action. Pure values only: no view, no daemon, no shared state.
final class JobFormInvolvementTests: XCTestCase {
    private let ids = WorkDials.ids

    /// The eight dials at one value each (others at 3), as the daemon sends them.
    private func dialsJSON(_ values: [String: Int] = [:]) -> JSON {
        var out: JSON = [:]
        for id in ids { out[id] = values[id] ?? 3 }
        return out
    }

    /// A preset at `level` whose dials are `values` (others at 3).
    private func presetJSON(_ level: Int, _ name: String, _ values: [String: Int] = [:]) -> JSON {
        ["level": level, "name": name, "groups": ["decides_alone": [], "decides_and_tells": [], "asks_first": []],
         "policy": ["level": level, "name": name, "gates": [:], "dials": dialsJSON(values)] as JSON] as JSON
    }

    private func definitionJSON(_ id: String) -> JSON {
        ["id": id, "label": id.capitalized, "description": "About \(id).",
         "levels": [1, 2, 3].map { ["level": $0, "label": "\(id) \($0)", "description": "Level \($0)."] as JSON }] as JSON
    }

    /// A loaded policy: Balanced (5, the default) at all middle, Free rein (1) with discovery at 1, Strict (9) at 5.
    private func loadedPolicy() -> WorkPolicySet {
        WorkPolicySet(["default": 5,
                       "presets": [presetJSON(5, "Balanced"), presetJSON(1, "Free rein", ["discovery": 1]),
                                   presetJSON(9, "Strict", ["discovery": 5])],
                       "dials": ids.map { definitionJSON($0) }] as JSON)
    }

    /// The daemon's answer before the presets load: no presets and no dial definitions.
    private var emptyPolicy: WorkPolicySet { WorkPolicySet() }

    /// The Balanced preset's dials with discovery moved to 2: a custom set for level 5.
    private var customFromBalanced: WorkDials { WorkDials(values: ["discovery": 2]) }

    // MARK: Layout per audience

    func testEngineerSeesTheDialsOnly() {
        XCTAssertEqual(JobFormInvolvement.layout(for: .engineer), .dialsOnly)
    }

    func testDomainExpertSeesPresetOrFineTune() {
        XCTAssertEqual(JobFormInvolvement.layout(for: .domainExpert), .presetOrFineTune)
    }

    func testEmptyAudienceSettingIsEngineer() {
        XCTAssertEqual(JobFormInvolvement.layout(for: UserAudience(setting: "")), .dialsOnly)
    }

    func testUnknownAudienceSettingIsEngineer() {
        XCTAssertEqual(JobFormInvolvement.layout(for: UserAudience(setting: "pilot")), .dialsOnly)
    }

    // MARK: Initial choice

    func testADraftWithNoCustomDialsOpensOnPreset() {
        XCTAssertEqual(JobFormInvolvement.initialChoice(loadedPolicy(), level: 5, dials: nil), .preset)
    }

    func testDialsEqualToThePresetOpenOnPreset() {
        let balanced = loadedPolicy().presetDials(5)
        XCTAssertEqual(JobFormInvolvement.initialChoice(loadedPolicy(), level: 5, dials: balanced), .preset,
                       "dials that match the preset are not custom")
    }

    func testCustomDialsOpenOnFineTune() {
        XCTAssertEqual(JobFormInvolvement.initialChoice(loadedPolicy(), level: 5, dials: customFromBalanced), .fineTune)
    }

    func testPresetsNotLoadedOpenOnPresetEvenWithDials() {
        XCTAssertEqual(JobFormInvolvement.initialChoice(emptyPolicy, level: 5, dials: customFromBalanced), .preset,
                       "with no preset to compare against nothing is custom")
    }

    func testOutOfRangeLevelUsesTheDefaultForTheInitialChoice() {
        // 0 resolves to the default level 5, so custom dials from Balanced are still fine-tuned.
        XCTAssertEqual(JobFormInvolvement.initialChoice(loadedPolicy(), level: 0, dials: customFromBalanced), .fineTune)
        XCTAssertEqual(JobFormInvolvement.initialChoice(loadedPolicy(), level: 12, dials: nil), .preset)
    }

    // MARK: Dials shown

    func testRowsShowThePresetWhenTheJobIsNotFineTuned() {
        let shown = JobFormInvolvement.effectiveDials(loadedPolicy(), level: 1, dials: nil)
        XCTAssertEqual(shown, loadedPolicy().presetDials(1))
        XCTAssertEqual(shown["discovery"], 1)
    }

    func testRowsShowTheFineTunedDialsWhenSet() {
        XCTAssertEqual(JobFormInvolvement.effectiveDials(loadedPolicy(), level: 5, dials: customFromBalanced), customFromBalanced)
    }

    func testRowsFallBackToTheMiddleWhenPresetsAreNotLoaded() {
        XCTAssertEqual(JobFormInvolvement.effectiveDials(emptyPolicy, level: 5, dials: nil), WorkDials())
    }

    // MARK: Actions

    func testChoosingAPresetAfterFineTuningClearsTheDials() {
        let fineTuned = JobFormInvolvement.Involvement(level: 5, dials: customFromBalanced)
        let chosen = JobFormInvolvement.choosePreset(loadedPolicy(), level: 9)
        XCTAssertEqual(chosen, JobFormInvolvement.Involvement(level: 9, dials: nil))
        XCTAssertNotEqual(chosen, fineTuned)
    }

    func testSwitchingToPresetDropsTheFineTuningAndKeepsTheLevel() {
        let state = JobFormInvolvement.Involvement(level: 1, dials: customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.switchToPreset(loadedPolicy(), state),
                       JobFormInvolvement.Involvement(level: 1, dials: nil))
    }

    func testSwitchingToFineTuneKeepsTheDialsAsTheyAre() {
        let presetOnly = JobFormInvolvement.Involvement(level: 9, dials: nil)
        XCTAssertEqual(JobFormInvolvement.switchToFineTune(presetOnly), presetOnly,
                       "nil stays nil until a dial moves, so the rows show the preset")
        let custom = JobFormInvolvement.Involvement(level: 5, dials: customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.switchToFineTune(custom), custom)
    }

    func testResetReturnsToThePresetAtTheSameLevel() {
        let custom = JobFormInvolvement.Involvement(level: 9, dials: customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.reset(loadedPolicy(), custom), JobFormInvolvement.Involvement(level: 9, dials: nil))
    }

    func testAnOutOfRangeLevelIsResolvedToTheDefaultWhenChosen() {
        XCTAssertEqual(JobFormInvolvement.choosePreset(loadedPolicy(), level: 0).level, 5)
        XCTAssertEqual(JobFormInvolvement.choosePreset(loadedPolicy(), level: 10).level, 5)
        XCTAssertEqual(JobFormInvolvement.choosePreset(emptyPolicy, level: -3).level, 5,
                       "the fallback default is used before the presets load")
    }

    func testAnOutOfRangeLevelIsResolvedWhenSwitchingAndResetting() {
        let state = JobFormInvolvement.Involvement(level: 42, dials: customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.switchToPreset(loadedPolicy(), state), JobFormInvolvement.Involvement(level: 5, dials: nil))
        XCTAssertEqual(JobFormInvolvement.reset(loadedPolicy(), state), JobFormInvolvement.Involvement(level: 5, dials: nil))
    }

    // MARK: Live change (the commission page)

    private func live(_ level: Int, _ dials: WorkDials? = nil) -> JobFormInvolvement.Involvement {
        .init(level: level, dials: dials)
    }

    func testChoosingTheSamePresetSendsNothing() {
        let policy = loadedPolicy()
        let old = live(5)
        XCTAssertNil(JobFormInvolvement.liveChange(from: old, to: JobFormInvolvement.choosePreset(policy, level: 5)))
    }

    func testChoosingAnotherPresetSendsTheNewLevel() {
        let policy = loadedPolicy()
        XCTAssertEqual(JobFormInvolvement.liveChange(from: live(5), to: JobFormInvolvement.choosePreset(policy, level: 7)), live(7))
    }

    func testChoosingAnotherPresetWhileCustomDropsTheDials() {
        let policy = loadedPolicy()
        let old = live(5, customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.liveChange(from: old, to: JobFormInvolvement.choosePreset(policy, level: 7)), live(7))
    }

    func testChoosingTheSamePresetWhileCustomDropsTheDials() {
        let policy = loadedPolicy()
        let old = live(5, customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.liveChange(from: old, to: JobFormInvolvement.choosePreset(policy, level: 5)), live(5))
    }

    func testSwitchingToPresetWhileCustomSendsThePreset() {
        let policy = loadedPolicy()
        let old = live(9, customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.liveChange(from: old, to: JobFormInvolvement.switchToPreset(policy, old)), live(9))
    }

    func testSwitchingToPresetWhileNotCustomSendsNothing() {
        let policy = loadedPolicy()
        let old = live(9)
        XCTAssertNil(JobFormInvolvement.liveChange(from: old, to: JobFormInvolvement.switchToPreset(policy, old)))
    }

    func testResettingWhileCustomSendsThePreset() {
        let policy = loadedPolicy()
        let old = live(3, customFromBalanced)
        XCTAssertEqual(JobFormInvolvement.liveChange(from: old, to: JobFormInvolvement.reset(policy, old)), live(3))
    }
}
