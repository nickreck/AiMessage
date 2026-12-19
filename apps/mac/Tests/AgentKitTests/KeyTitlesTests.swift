import Testing

@testable import AgentKit

/// The names of the start actions use the guild words: a commission is planned work, an errand is one agent's.
struct KeyTitlesTests {
    @Test func startActionsUseCommissionAndErrand() {
        #expect(KeyTitles.byAction["new_job"] == "New commission")
        #expect(KeyTitles.byAction["new"] == "New errand")
        #expect(KeyTitles.byAction["quick"] == "Quick errand")
        #expect(KeyTitles.byAction["new_background"] == "New errand in background")
        #expect(KeyTitles.byAction["back"] == "Errand overview")
    }

    @Test func noTitleStillSaysJobOrTask() {
        for (action, title) in KeyTitles.byAction {
            #expect(title.range(of: #"\b(job|task)s?\b"#, options: [.regularExpression, .caseInsensitive]) == nil,
                    "\(action) is titled \(title)")
        }
    }

    @Test(arguments: [KeyPresets.vim, KeyPresets.classic])
    func everyPresetActionHasATitle(preset: [String: [String]]) {
        for action in preset.keys {
            #expect(KeyTitles.byAction[action] != nil, "\(action) has no title")
        }
    }
}
