import Foundation
import Testing

@testable import AgentKit

/// A domain expert sees no key hint anywhere, and every key still works for them.
struct UserAudienceTests {
    @Test func missingOrUnknownAudienceIsEngineer() {
        #expect(UserAudience(setting: "") == .engineer)
        #expect(UserAudience(setting: "engineer") == .engineer)
        #expect(UserAudience(setting: "domain_expert") == .domainExpert)
        #expect(UserAudience(setting: "manager") == .engineer)
        #expect(UserAudience.domainExpert.setting == "domain_expert")
        #expect(UserAudience.engineer.showsKeys)
        #expect(!UserAudience.domainExpert.showsKeys)
    }

    @Test func tooltipsShowKeysOnlyToEngineers() {
        let keys = KeyPresets.vim["analytics"] ?? []
        #expect(KeyHints.tip("Analytics", keys: keys, for: .engineer) == "Analytics (ga ⇧⌘T)")
        #expect(KeyHints.tip("Analytics", keys: keys, for: UserAudience(setting: "")) == "Analytics (ga ⇧⌘T)")
        #expect(KeyHints.tip("Analytics", keys: keys, for: .domainExpert) == "Analytics")
        #expect(KeyHints.tip("Stop", keys: [], for: .engineer) == "Stop")
    }

    @Test func literalTooltipsShowTheKeyOnlyToEngineers() {
        #expect(KeyHints.tip("Send", literalKeys: "Return", for: .engineer) == "Send (Return)")
        #expect(KeyHints.tip("Send", literalKeys: "Return", for: UserAudience(setting: "")) == "Send (Return)")
        #expect(KeyHints.tip("Send", literalKeys: "Return", for: .domainExpert) == "Send")
        #expect(KeyHints.tip("Send", literalKeys: "", for: .engineer) == "Send")
    }

    @Test func captionsAppendKeySentencesOnlyForEngineers() {
        #expect(KeyHints.caption("Drop in files.", keys: "Return sends.", for: .engineer) == "Drop in files. Return sends.")
        #expect(KeyHints.caption("Drop in files.", keys: "Return sends.", for: UserAudience(setting: "")) == "Drop in files. Return sends.")
        #expect(KeyHints.caption("Drop in files.", keys: "Return sends.", for: .domainExpert) == "Drop in files.")
        #expect(KeyHints.caption("Drop in files.", keys: "", for: .engineer) == "Drop in files.")
    }

    @Test func paletteKeyTextIsEmptyForADomainExpert() {
        let keys = KeyPresets.vim["new"] ?? []
        #expect(KeyHints.keys(keys, for: .engineer) == "o ⌘N")
        #expect(KeyHints.keys(keys, for: .domainExpert) == "")
        #expect(KeyHints.firstKey(keys, for: .engineer) == "o")
        #expect(KeyHints.firstKey(keys, for: .domainExpert) == "")
        #expect(KeyHints.literal("⌘P", for: .engineer) == "⌘P")
        #expect(KeyHints.literal("⌘P", for: .domainExpert) == "")
    }

    @Test(arguments: [HintBarItems.Place.list, .session, .job, .other])
    func hintBarIsEmptyForADomainExpert(place: HintBarItems.Place) {
        #expect(HintBarItems.items(place, keymap: KeyPresets.vim, audience: .domainExpert).isEmpty)
        let shown = HintBarItems.items(place, keymap: KeyPresets.vim, audience: .engineer)
        #expect(!shown.isEmpty)
        #expect(shown.allSatisfy { !$0.keys.isEmpty && $0.keys.allSatisfy { !$0.isEmpty } })
    }

    @Test func hintBarShowsTheListKeysOfTheKeyStyle() {
        let vim = HintBarItems.items(.list, keymap: KeyPresets.vim, audience: .engineer)
        #expect(vim.contains(.init(keys: ["j", "k"], word: "move")))
        #expect(vim.contains(.init(keys: ["o"], word: "new errand")))
        #expect(vim.contains(.init(keys: ["O"], word: "new commission")))
        let classic = HintBarItems.items(.list, keymap: KeyPresets.classic, audience: .engineer)
        #expect(classic.contains(.init(keys: ["n"], word: "new errand")))
        // A page open: moving between items uses the ⌘ keys, which work there.
        let session = HintBarItems.items(.session, keymap: KeyPresets.vim, audience: .engineer)
        #expect(session.contains(.init(keys: ["⌘[", "⌘]"], word: "previous · next")))
    }

    /// The keys dispatch from the keymap alone: the audience only changes what is shown.
    @Test(arguments: UserAudience.allCases)
    func keysStillDispatchForEveryAudience(audience: UserAudience) {
        let map = KeyPresets.effective(style: "", overrides: [:])
        var seq = KeySequencer()
        #expect(seq.feed("j", in: map) == ["down"])
        #expect(seq.feed("g", in: map).isEmpty)
        #expect(seq.feed("a", in: map) == ["analytics"])
        #expect(seq.feed("o", in: map) == ["new"])
        // Nothing about dispatch reads the audience, while what is shown does.
        #expect(KeyHints.keys(map["analytics"] ?? [], for: audience).isEmpty == !audience.showsKeys)
    }

    /// The keyboard help is hidden from a domain expert's menus, but ⌘/ and ? still open it.
    @Test func helpDispatchesForADomainExpert() {
        let map = KeyPresets.vim
        #expect(KeyHints.hiddenMenuAction("cmd+/", keymap: map, audience: .domainExpert) == "help")
        #expect(KeyHints.hiddenMenuAction("cmd+/", keymap: map, audience: .engineer) == nil, "the menu item handles it")
        #expect(KeyHints.hiddenMenuAction("cmd+k", keymap: map, audience: .domainExpert) == nil, "a menu item they see")
        #expect(KeyHints.hiddenMenuAction("?", keymap: map, audience: .domainExpert) == nil, "plain keys are the monitors'")
        #expect(KeyHints.hiddenMenuAction("cmd+/", keymap: KeyPresets.classic, audience: .domainExpert) == "help")
        // A rebound help key follows the keymap.
        #expect(KeyHints.hiddenMenuAction("shift+cmd+h", keymap: ["help": ["?", "shift+cmd+h"]], audience: .domainExpert) == "help")
        var seq = KeySequencer()
        #expect(seq.feed("?", in: map) == ["help"])
    }
}
