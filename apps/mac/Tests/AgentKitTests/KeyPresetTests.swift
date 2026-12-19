import Foundation
import Testing

@testable import AgentKit

/// The presets match the files the daemon and the CLI read, and the sequences dispatch as Vim does.
struct KeyPresetTests {
    private static func presetFile(_ name: String) throws -> [String: [String]] {
        // .../apps/mac/Tests/AgentKitTests/KeyPresetTests.swift → the repository root.
        var url = URL(fileURLWithPath: #filePath)
        for _ in 0..<5 { url.deleteLastPathComponent() }
        let data = try Data(contentsOf: url.appendingPathComponent("internal/config/\(name)"))
        return try JSONDecoder().decode([String: [String]].self, from: data)
    }

    // MARK: Presets

    @Test func vimPresetEqualsTheSharedFile() throws {
        #expect(KeyPresets.vim == (try Self.presetFile("keymap_vim.json")))
    }

    @Test func classicPresetEqualsTheSharedFile() throws {
        #expect(KeyPresets.classic == (try Self.presetFile("keymap_classic.json")))
    }

    @Test func noTwoActionsInAPresetShareABinding() {
        #expect(KeyPresets.clashes(KeyPresets.vim).isEmpty, "\(KeyPresets.clashes(KeyPresets.vim))")
        #expect(KeyPresets.clashes(KeyPresets.classic).isEmpty, "\(KeyPresets.clashes(KeyPresets.classic))")
    }

    @Test func clashesFindsASharedBinding() {
        #expect(KeyPresets.clashes(["a": ["x"], "b": ["x", "y"]]) == ["x": ["a", "b"]])
    }

    @Test func noPlainBindingIsAPrefixOfAnotherActionsSequenceExceptColon() {
        // A key that starts a sequence and is also bound waits before it fires; only : (palette, :q) may do that.
        for map in [KeyPresets.vim, KeyPresets.classic] {
            for (action, keys) in map {
                for k in keys where KeySequencer.continues(k, in: map) && KeyNames.isPlain(k) {
                    #expect(k == ":", "\(action): \(k) waits for a longer binding")
                }
            }
        }
    }

    @Test func styleDefaultsToVim() {
        #expect(KeyPresets.style("") == "vim")
        #expect(KeyPresets.style("vim") == "vim")
        #expect(KeyPresets.style("classic") == "classic")
        #expect(KeyPresets.style("emacs") == "vim")
        #expect(KeyPresets.preset("") == KeyPresets.vim)
        #expect(KeyPresets.preset("classic") == KeyPresets.classic)
    }

    @Test func effectiveKeymapIsThePresetWithTheOverridesOverIt() {
        #expect(KeyPresets.effective(style: "", overrides: [:]) == KeyPresets.vim)
        #expect(KeyPresets.effective(style: "classic", overrides: [:]) == KeyPresets.classic)
        let mine = KeyPresets.effective(style: "vim", overrides: ["close": ["x"], "ship": []])
        #expect(mine["close"] == ["x"])
        #expect(mine["ship"] == KeyPresets.vim["ship"], "an empty override does not unbind")
        #expect(mine["down"] == KeyPresets.vim["down"])
    }

    // MARK: Sequences

    /// Feeds keys one by one and collects what fires.
    private func run(_ keys: [String], _ map: [String: [String]] = KeyPresets.vim) -> (fired: [String], seq: KeySequencer) {
        var seq = KeySequencer()
        var fired: [String] = []
        for k in keys { fired += seq.feed(k, in: map) }
        return (fired, seq)
    }

    @Test(arguments: [
        (["g", "g"], "top"), (["g", "t"], "next"), (["g", "T"], "prev"), (["d", "d"], "close"),
        (["c", "w"], "rename"), (["g", "a"], "analytics"), (["g", "d"], "todos"), ([":", "q"], "quit"),
        (["g", "m"], "memory"), (["g", "h"], "history"), (["g", "s"], "settings"), (["g", "b"], "budget"),
        (["g", "u"], "usage"),
    ])
    func sequenceDispatches(keys: [String], action: String) {
        let r = run(keys)
        #expect(r.fired == [action])
        #expect(!r.seq.waiting)
    }

    @Test(arguments: ["g", "d", "c"])
    func aLonePrefixFiresNothing(prefix: String) {
        var r = run([prefix])
        #expect(r.fired.isEmpty)
        #expect(r.seq.waiting)
        #expect(r.seq.timeout(in: KeyPresets.vim) == nil)
        #expect(!r.seq.waiting)
    }

    @Test func aBrokenPrefixFiresNothingAndTheNextKeyStillWorks() {
        #expect(run(["g", "j"]).fired == ["down"])
        #expect(run(["d", "x"]).fired.isEmpty)
        #expect(run(["c", "enter"]).fired == ["open"])
    }

    @Test func colonOpensThePaletteWhenTheWaitRunsOut() {
        var r = run([":"])
        #expect(r.fired.isEmpty, ": waits for a q")
        #expect(r.seq.waiting)
        #expect(r.seq.timeout(in: KeyPresets.vim) == "command")
        #expect(!r.seq.waiting)
    }

    @Test func colonThenAnotherKeyOpensThePalette() {
        #expect(run([":", "x"]).fired == ["command"])
        #expect(run([":", "j"]).fired == ["command", "down"])
    }

    @Test func singleKeysFireAtOnce() {
        #expect(run(["j"]).fired == ["down"])
        #expect(run(["o"]).fired == ["new"])
        #expect(run(["O"]).fired == ["new_job"])
        #expect(run(["i"]).fired == ["insert"])
        #expect(run(["h"]).fired == ["sidebar"])
        #expect(run(["p"]).fired == ["ship"])
        #expect(run(["."]).fired == ["retry"])
        #expect(run(["G"]).fired == ["bottom"])
        #expect(run([";"]).fired == ["hints"])
        #expect(run(["ctrl+d"]).fired == ["half_down"])
        #expect(run(["enter"]).fired == ["open"])
        #expect(run(["x"]).fired.isEmpty)
    }

    @Test func classicKeepsItsSingleLetters() {
        #expect(run(["n"], KeyPresets.classic).fired == ["new"])
        #expect(run(["x"], KeyPresets.classic).fired == ["close"])
        #expect(run(["q"], KeyPresets.classic).fired == ["quit"])
        #expect(run(["g", "g"], KeyPresets.classic).fired == ["top"])
        #expect(run(["g", "t"], KeyPresets.classic).fired == ["analytics"])
    }

    @Test func aModifierKeyBreaksASequence() {
        var r = run(["g", "ctrl+d"])
        #expect(r.fired == ["half_down"])
        #expect(!r.seq.waiting)
        r.seq.reset()
        #expect(r.seq.pending == "")
    }

    // MARK: n and N

    @Test func searchNextAndPreviousStepThroughTheMatches() {
        #expect(run(["n"]).fired == ["search_next"])
        #expect(run(["N"]).fired == ["search_prev"])
        let ids = ["a", "b", "c"]
        #expect(KeyPresets.searchStep(ids, from: "a", forward: true, query: "x") == "b")
        #expect(KeyPresets.searchStep(ids, from: "c", forward: true, query: "x") == "a", "goes round")
        #expect(KeyPresets.searchStep(ids, from: "a", forward: false, query: "x") == "c", "goes round")
        #expect(KeyPresets.searchStep(ids, from: "b", forward: false, query: "x") == "a")
        #expect(KeyPresets.searchStep(ids, from: nil, forward: true, query: "x") == "a")
        #expect(KeyPresets.searchStep(ids, from: nil, forward: false, query: "x") == "c")
        #expect(KeyPresets.searchStep(ids, from: "a", forward: true, query: "  ") == nil, "nothing searched")
        #expect(KeyPresets.searchStep([], from: nil, forward: true, query: "x") == nil)
    }

    // MARK: Labels

    @Test func labels() {
        #expect(KeyNames.label("enter") == "⏎")
        #expect(KeyNames.label("gg") == "gg")
        #expect(KeyNames.label("shift+cmd+n") == "⇧⌘N")
        #expect(KeyNames.label("alt+cmd+n") == "⌥⌘N")
        #expect(KeyNames.label("ctrl+d") == "⌃D")
        #expect(KeyNames.label("ctrl+\\") == "⌃\\")
        #expect(KeyNames.isSequence(":q"))
        #expect(!KeyNames.isSequence("pgdown"))
        #expect(!KeyNames.isSequence("ctrl+d"))
        #expect(!KeyNames.isSequence("G"))
    }
}
