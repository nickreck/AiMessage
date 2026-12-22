import Foundation
import XCTest
@testable import AgentKit

final class RubricLibraryTests: XCTestCase {
    private func listJSON(migrationError: String? = nil) -> JSON {
        var j: JSON = ["uses": [
            ["id": "code-review", "title": "Code review", "files": [
                ["file": "House style.md", "name": "House style", "kind": "markdown", "content": "Short functions.", "modified_at": "2026-12-18T09:40:00Z"],
                ["file": "lint.py", "name": "lint", "kind": "python", "content": "print(1)"],
            ] as [JSON]],
            ["id": "estimating", "title": "Estimating cost and time", "files": [["file": "Old.markdown", "content": "x"], ["name": "no file"]] as [JSON]],
            ["id": "routing", "title": "Picking builders and reviewers", "files": [] as [JSON]],
            ["title": "no id"],
        ] as [JSON]]
        if let migrationError { j["migration_error"] = migrationError }
        return j
    }

    private func file(_ name: String = "House style", kind: RubricFileKind = .markdown, content: String = "Short functions.") -> RubricFile {
        RubricFile(["file": name + "." + kind.ext, "name": name, "kind": kind.rawValue, "content": content])!
    }

    // MARK: Reading the list

    func testListReadsThreeUsesWithMarkdownAndPython() {
        let lib = RubricLibrary(listJSON())
        XCTAssertEqual(lib.uses.map(\.id), ["code-review", "estimating", "routing"])
        XCTAssertEqual(lib.uses.map(\.title), ["Code review", "Estimating cost and time", "Picking builders and reviewers"])
        let review = lib.uses[0].files
        XCTAssertEqual(review.map(\.name), ["House style", "lint"])
        XCTAssertEqual(review.map(\.kind), [.markdown, .python])
        XCTAssertEqual(review.map(\.file), ["House style.md", "lint.py"])
        XCTAssertEqual(review[1].content, "print(1)")
        // A file without kind or name takes both from its file name; one without a file name is dropped.
        let old = lib.uses[1].files
        XCTAssertEqual(old.map(\.name), ["Old"])
        XCTAssertEqual(old.first?.kind, .markdown)
        XCTAssertEqual(lib.fileCount, 3)
        XCTAssertEqual(lib.migrationError, "")
        XCTAssertTrue(RubricLibrary([:]).uses.isEmpty)
    }

    func testGuildsOwnRubricsAreHiddenUntilShownButCountedAsOff() {
        let lib = RubricLibrary(["uses": [
            ["id": "code-review", "title": "Code review", "files": [
                ["file": "Mine.md", "kind": "markdown", "content": "x"],
                ["file": "gofmt.py", "kind": "python", "content": "y", "default": true],
                ["file": "Go hygiene.md", "kind": "markdown", "content": "z", "default": true, "disabled": true],
            ] as [JSON]],
        ] as [JSON]])
        let use = lib.uses[0]
        XCTAssertEqual(use.shown(showDefaults: false).map(\.name), ["Mine"])
        XCTAssertEqual(use.shown(showDefaults: true).map(\.name), ["Mine", "gofmt", "Go hygiene"])
        XCTAssertEqual(use.files.map(\.disabled), [false, false, true])
        XCTAssertEqual(use.files.map(\.isDefault), [false, true, true])
        XCTAssertEqual(lib.fileCount, 1, "the setup summary counts only your own files")
        XCTAssertEqual(lib.defaultCount, 2)
        XCTAssertEqual(lib.defaultsOff, 1)
    }

    func testSwitchingARubricOnOrOffIsAPutToItsEnabledPath() {
        XCTAssertEqual(RubricFiles.enabledPath("code-review", file: "go vet.py"), "/v1/rubrics/code-review/go%20vet.py/enabled")
        XCTAssertEqual(RubricFiles.enabledBody(false)["enabled"] as? Bool, false)
    }

    func testACopyOfAGuildRubricIsANewFileOfTheSameNameThatCanBeSavedAsItIs() {
        let shipped = RubricFile(["file": "Go hygiene.md", "name": "Go hygiene", "kind": "markdown", "content": "z", "default": true])!
        let draft = RubricFileDraft(use: "code-review", copyOf: shipped)
        XCTAssertTrue(draft.isNew)
        XCTAssertTrue(draft.canSave)
        XCTAssertEqual(draft.request.method, "POST")
        XCTAssertEqual(draft.request.body["file"] as? String, "Go hygiene.md")
        XCTAssertEqual(draft.request.body["content"] as? String, "z")
    }

    func testListReadsTheMigrationError() {
        XCTAssertEqual(RubricLibrary(listJSON(migrationError: "Your old rubrics could not be moved: disk full.")).migrationError,
                       "Your old rubrics could not be moved: disk full.")
    }

    func testEveryUseSaysWhoReadsItAndHasItsOwnScriptTemplate() {
        let uses = RubricLibrary(listJSON()).uses
        XCTAssertTrue(uses.allSatisfy { !$0.summary.isEmpty })
        XCTAssertTrue(uses[0].scriptTemplate.contains("Exit 0 to pass"))
        XCTAssertTrue(uses[1].scriptTemplate.contains(#""facts": [{"id""#))
        XCTAssertTrue(uses[1].scriptTemplate.contains(#"{"piece-id": ["fact_id"]}"#))
        XCTAssertTrue(uses[2].scriptTemplate.contains(#""models""#))
        XCTAssertTrue(uses[2].scriptTemplate.contains(#"{"piece-id": {"builder": "opus", "reviewer": "sonnet"}}"#))
        XCTAssertEqual(Set(uses.map(\.scriptTemplate)).count, 3)
        XCTAssertEqual(RubricUse(["id": "later"])?.summary, "")
    }

    func testFileKindFromExtensionIgnoresCase() {
        XCTAssertEqual(RubricFileKind(file: "a.md"), .markdown)
        XCTAssertEqual(RubricFileKind(file: "a.MD"), .markdown)
        XCTAssertEqual(RubricFileKind(file: "a.Markdown"), .markdown)
        XCTAssertEqual(RubricFileKind(file: "a.PY"), .python)
        XCTAssertNil(RubricFileKind(file: "a.txt"))
        XCTAssertNil(RubricFileKind(file: "md"))
        XCTAssertNil(RubricFileKind(file: "a.md.png"))
    }

    // MARK: Paths and bodies

    func testPathsEscapeNames() {
        XCTAssertEqual(RubricFiles.path(), "/v1/rubrics")
        XCTAssertEqual(RubricFiles.path("code-review"), "/v1/rubrics/code-review")
        XCTAssertEqual(RubricFiles.path("code-review", file: "House style.md"), "/v1/rubrics/code-review/House%20style.md")
        XCTAssertEqual(RubricFiles.path("routing", file: "50% ?#.md"), "/v1/rubrics/routing/50%25%20%3F%23.md")
        XCTAssertEqual(RubricFiles.path("routing", file: "Café.md"), "/v1/rubrics/routing/Caf%C3%A9.md")
        XCTAssertEqual(RubricFiles.count(0), "No files")
        XCTAssertEqual(RubricFiles.count(1), "1 file")
        XCTAssertEqual(RubricFiles.count(3), "3 files")
    }

    func testNewFileIsAPostWithTheKindsExtension() {
        var d = RubricFileDraft(use: "estimating", kind: .python, content: "x")
        d.name = "  Size  "
        let r = d.request
        XCTAssertEqual(r.method, "POST")
        XCTAssertEqual(r.path, "/v1/rubrics/estimating")
        XCTAssertEqual(r.body as? [String: String], ["file": "Size.py", "content": "x"])
        var md = RubricFileDraft(use: "code-review", kind: .markdown)
        md.name = "Style"
        XCTAssertEqual(md.request.body["file"] as? String, "Style.md")
    }

    func testSaveIsAPutThatRenamesOnlyWhenTheNameChanged() {
        var d = RubricFileDraft(use: "code-review", file: file())
        d.content = "Changed."
        var r = d.request
        XCTAssertEqual(r.method, "PUT")
        XCTAssertEqual(r.path, "/v1/rubrics/code-review/House%20style.md")
        XCTAssertEqual(r.body as? [String: String], ["content": "Changed."])
        d.name = "house style"
        r = d.request
        XCTAssertEqual(r.body as? [String: String], ["content": "Changed.", "file": "house style.md"])
        // A file added in Finder as .markdown keeps its extension on a rename.
        var old = RubricFileDraft(use: "routing", file: RubricFile(["file": "Guide.markdown", "kind": "markdown"])!)
        old.name = "Guide 2"
        XCTAssertEqual(old.request.body["file"] as? String, "Guide 2.markdown")
        XCTAssertEqual(old.request.path, "/v1/rubrics/routing/Guide.markdown")
    }

    // MARK: Dropped files

    private func dropFolder(_ files: [String: Data]) throws -> [URL] {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("rubric-drop-" + UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: dir) }
        return try files.keys.sorted().map { name in
            let url = dir.appendingPathComponent(name)
            try files[name]!.write(to: url)
            return url
        }
    }

    func testDropTakesMarkdownAndPythonInAnyCase() throws {
        let urls = try dropFolder(["a.md": Data("A".utf8), "b.MARKDOWN": Data("B".utf8), "c.Py": Data("C".utf8)])
        let drop = RubricFiles.read(urls)
        XCTAssertEqual(drop.uploads, [.init(file: "a.md", content: "A"), .init(file: "b.MARKDOWN", content: "B"), .init(file: "c.Py", content: "C")])
        XCTAssertEqual(drop.refused, "")
    }

    func testDropRefusesOtherFilesWithAMessage() throws {
        let urls = try dropFolder(["notes.txt": Data("t".utf8), "photo.png": Data([0x89]), "ok.md": Data("fine".utf8)])
        let drop = RubricFiles.read(urls)
        XCTAssertEqual(drop.uploads.map(\.file), ["ok.md"])
        XCTAssertEqual(drop.refused, "Only Markdown (.md) and Python (.py) files can be added, so “notes.txt” and “photo.png” were not.")
        let one = RubricFiles.read(try dropFolder(["a.pdf": Data()]))
        XCTAssertEqual(one.refused, "Only Markdown (.md) and Python (.py) files can be added, so “a.pdf” was not.")
        XCTAssertTrue(one.uploads.isEmpty)
    }

    func testDropRefusesUnreadableAndOversizedFiles() throws {
        let big = Data(repeating: UInt8(ascii: "a"), count: RubricFileKind.markdown.maxBytes + 1)
        let script = Data(repeating: UInt8(ascii: "a"), count: RubricFileKind.markdown.maxBytes + 1) // fine for a script
        let urls = try dropFolder(["big.md": big, "bytes.py": Data([0xff, 0xfe, 0x00]), "long.py": script])
        let missing = urls[0].deletingLastPathComponent().appendingPathComponent("gone.md")
        let drop = RubricFiles.read(urls + [missing])
        XCTAssertEqual(drop.uploads.map(\.file), ["long.py"])
        XCTAssertEqual(drop.refused, "“bytes.py” and “gone.md” could not be read as text. “big.md” is too large (64 KB for Markdown, 256 KB for a script).")
    }

    // MARK: The editor's draft

    func testNewDraftIsDirtyOnlyOnceSomethingWasTyped() {
        var d = RubricFileDraft(use: "routing", kind: .python, content: "# template")
        XCTAssertTrue(d.isNew)
        XCTAssertFalse(d.isDirty, "an untouched template is nothing to lose")
        XCTAssertFalse(d.canSave)
        XCTAssertEqual(d.problems, ["Give the script a name."])
        d.name = "   "
        XCTAssertFalse(d.isDirty)
        d.content = "# template\nprint()"
        XCTAssertTrue(d.isDirty)
        XCTAssertFalse(d.canSave, "it still needs a name")
        d.name = "Pick"
        XCTAssertTrue(d.canSave)
        var named = RubricFileDraft(use: "routing", kind: .markdown)
        named.name = "Guide"
        XCTAssertTrue(named.isDirty)
        XCTAssertTrue(named.canSave, "an empty markdown file is allowed")
    }

    func testExistingDraftIsDirtyWhenNameOrTextChanges() {
        var d = RubricFileDraft(use: "code-review", file: file())
        XCTAssertFalse(d.isNew)
        XCTAssertFalse(d.isDirty)
        XCTAssertFalse(d.canSave)
        d.name = " House style "
        XCTAssertFalse(d.isDirty, "spaces around the name are not a change")
        d.name = "House Style"
        XCTAssertTrue(d.isDirty, "a change of case is a rename")
        d.name = "House style"
        d.content += " "
        XCTAssertTrue(d.isDirty)
        d.content = "Short functions."
        XCTAssertFalse(d.isDirty)
    }

    func testDraftProblemsMatchTheDaemonsRules() {
        var d = RubricFileDraft(use: "code-review", file: file())
        for (name, problem) in [(".hidden", "The name cannot start with a dot."), ("a/b", "The name cannot contain a slash."),
                                ("a\\b", "The name cannot contain a slash."), ("a\u{7}b", "The name cannot contain control characters."),
                                (String(repeating: "x", count: 81), "The name is too long (80 characters at most).")] {
            d.name = name
            XCTAssertEqual(d.problems, [problem], name)
            XCTAssertFalse(d.canSave)
        }
        d.name = String(repeating: "é", count: 80)
        XCTAssertEqual(d.problems, [])
        d.content = String(repeating: "a", count: RubricFileKind.markdown.maxBytes + 1)
        XCTAssertEqual(d.problems, ["The text is too long (64 KB at most)."])
        var s = RubricFileDraft(use: "code-review", file: file("lint", kind: .python, content: ""))
        s.content = String(repeating: "a", count: RubricFileKind.markdown.maxBytes + 1)
        XCTAssertEqual(s.problems, [])
        s.content = String(repeating: "a", count: RubricFileKind.python.maxBytes + 1)
        XCTAssertEqual(s.problems, ["The text is too long (256 KB at most)."])
    }

    func testAnExtensionOfTheFilesOwnKindIsTakenOffTheName() {
        var md = RubricFileDraft(use: "code-review", kind: .markdown)
        for typed in ["Style.md", "Style.MD", " Style.markdown ", "Style"] {
            md.name = typed
            XCTAssertEqual(md.savedName, "Style", typed)
            XCTAssertEqual(md.problems, [], typed)
            XCTAssertEqual(md.request.body["file"] as? String, "Style.md", typed)
        }
        var py = RubricFileDraft(use: "routing", kind: .python)
        py.name = "Pick.PY"
        XCTAssertEqual(py.request.body["file"] as? String, "Pick.py")
        // Typing the extension of an existing file's name is not a rename.
        var existing = RubricFileDraft(use: "code-review", file: file())
        existing.name = "House style.md"
        XCTAssertFalse(existing.isDirty)
        // A bare ".md" is a hidden file's name, not an extension.
        md.name = ".md"
        XCTAssertEqual(md.problems, ["The name cannot start with a dot."])
    }

    func testAnExtensionOfTheOtherKindIsAProblem() {
        var md = RubricFileDraft(use: "code-review", kind: .markdown)
        md.name = "x.py"
        XCTAssertEqual(md.problems, ["The name ends in .py, but this is a Markdown rubric. Take it off the name."])
        XCTAssertFalse(md.canSave)
        var py = RubricFileDraft(use: "routing", kind: .python)
        py.name = "x.Markdown"
        XCTAssertEqual(py.problems, ["The name ends in .Markdown, but this is a Python script. Take it off the name."])
        py.name = "x.txt"
        XCTAssertEqual(py.problems, [], "an unknown extension is part of the name")
    }

    func testTheNameLimitCountsCodePointsLikeTheDaemon() {
        var d = RubricFileDraft(use: "code-review", kind: .markdown)
        // "e" and a combining acute accent: one character on screen, two code points.
        let accented = "e\u{301}"
        d.name = String(repeating: accented, count: 40)
        XCTAssertEqual(d.name.count, 40)
        XCTAssertEqual(d.problems, [], "80 code points is the limit")
        d.name += "a"
        XCTAssertLessThan(d.name.count, 80)
        XCTAssertEqual(d.problems, ["The name is too long (80 characters at most)."])
    }

    func testMarkSavedFollowsTheStoredFile() {
        var d = RubricFileDraft(use: "code-review", kind: .markdown)
        d.name = "House style"
        d.content = "Rules."
        // The daemon gave the new file a free name.
        d.markSaved(file("House style 2", content: "Rules."), sentName: "House style")
        XCTAssertFalse(d.isNew)
        XCTAssertEqual(d.name, "House style 2")
        XCTAssertFalse(d.isDirty)
        XCTAssertEqual(d.request.path, "/v1/rubrics/code-review/House%20style%202.md")
        // Typing during the save is kept and still counts as unsaved.
        var e = RubricFileDraft(use: "code-review", file: file())
        e.content = "One."
        e.name = "Renamed while saving"
        e.content = "One. Two."
        e.markSaved(file(content: "One."), sentName: "House style")
        XCTAssertEqual(e.name, "Renamed while saving")
        XCTAssertEqual(e.content, "One. Two.")
        XCTAssertTrue(e.isDirty)
    }
}
