import Foundation

// The owner's rubric files (docs/factory.md, "Your rubric files", /v1/rubrics): markdown and Python files grouped by
// what they are for. The pure model behind Settings > Rubrics and the setup step: reading the list, the request
// bodies, which dropped files are taken, and the editor's draft. Every field is read tolerantly.

/// What a rubric file holds: free markdown, or a Python script.
public enum RubricFileKind: String, Equatable, Sendable {
    case markdown
    case python

    /// The extension a new file of this kind gets.
    public var ext: String { self == .python ? "py" : "md" }

    /// The largest file of this kind the daemon keeps (internal/rubrics).
    public var maxBytes: Int { self == .python ? 256 << 10 : 64 << 10 }

    /// What one file of this kind is called in the app.
    public var noun: String { self == .python ? "script" : "rubric" }

    /// The kind a file name says, from its extension in any case: .md and .markdown are markdown, .py is Python.
    public init?(file: String) {
        switch (file as NSString).pathExtension.lowercased() {
        case "md", "markdown": self = .markdown
        case "py": self = .python
        default: return nil
        }
    }
}

/// One rubric file, as the daemon lists it.
public struct RubricFile: Identifiable, Equatable, Sendable {
    /// The file's name in its use folder, extension included.
    public let file: String
    /// The rubric's name: the file name without its extension.
    public let name: String
    public let kind: RubricFileKind
    public let content: String
    /// True for a rubric that ships with Guild: it can be switched off but not edited or removed.
    public let isDefault: Bool
    /// True when the rubric is switched off, so new commissions do not use it.
    public let disabled: Bool
    public var id: String { file }

    public init?(_ j: JSON) {
        file = j.str("file")
        guard !file.isEmpty, let k = RubricFileKind(rawValue: j.str("kind")) ?? RubricFileKind(file: file) else { return nil }
        let n = j.str("name")
        name = n.isEmpty ? (file as NSString).deletingPathExtension : n
        kind = k
        content = j.str("content")
        isDefault = j.bool("default")
        disabled = j.bool("disabled")
    }
}

/// One use of the rubric files with its files, in the daemon's order.
public struct RubricUse: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let files: [RubricFile]

    public init?(_ j: JSON) {
        id = j.str("id")
        if id.isEmpty { return nil }
        title = j.str("title").isEmpty ? RubricText.sentence(id) : j.str("title")
        files = j.list("files").compactMap(RubricFile.init)
    }

    /// The rubrics the list shows: yours, and Guild's own too when `showDefaults`. Guild's own apply either way.
    public func shown(showDefaults: Bool) -> [RubricFile] { showDefaults ? files : files.filter { !$0.isDefault } }

    /// How many of Guild's own rubrics are in this use, and how many of them are switched off.
    public var defaultCount: Int { files.filter(\.isDefault).count }
    public var defaultsOff: Int { files.filter { $0.isDefault && $0.disabled }.count }

    /// One plain line on who reads this use's files and what its scripts do.
    public var summary: String {
        switch id {
        case RubricFiles.codeReview:
            return "Builders follow these rules and the reviewer checks the finished work against them. A script runs on the finished work: it passes when it ends without an error, and a failed script always asks for changes."
        case RubricFiles.estimating:
            return "The master reads these when it sizes each piece of work, which sets what it is expected to cost and how long it takes. A script can mark facts about each piece itself; they only ever make a piece bigger."
        case RubricFiles.routing:
            return "The master reads these when it picks the model that builds each piece and the one that reviews it. A script can pick them itself. A model that cannot run or is over budget is never used."
        default:
            return ""
        }
    }

    /// The text a new script of this use starts from: what it is given and what it prints.
    public var scriptTemplate: String {
        switch id {
        case RubricFiles.estimating: return RubricFiles.estimatingTemplate
        case RubricFiles.routing: return RubricFiles.routingTemplate
        default: return RubricFiles.reviewTemplate
        }
    }
}

/// GET /v1/rubrics: every use with its files, and why the move of the old rubric settings failed, if it did.
public struct RubricLibrary: Equatable, Sendable {
    public let uses: [RubricUse]
    /// Worded for the owner; empty when the move did not fail.
    public let migrationError: String

    public init(_ j: JSON) {
        uses = j.list("uses").compactMap(RubricUse.init)
        migrationError = j.str("migration_error")
    }

    /// How many files are yours (the ones that ship with Guild are not counted).
    public var fileCount: Int { uses.reduce(0) { $0 + $1.files.filter { !$0.isDefault }.count } }

    /// How many of Guild's own rubrics there are, and how many of them are switched off.
    public var defaultCount: Int { uses.reduce(0) { $0 + $1.defaultCount } }
    public var defaultsOff: Int { uses.reduce(0) { $0 + $1.defaultsOff } }
}

public enum RubricFiles {
    /// The uses the daemon knows (internal/rubrics).
    public static let codeReview = "code-review"
    public static let estimating = "estimating"
    public static let routing = "routing"

    /// The longest rubric name the daemon takes, in characters.
    public static let maxNameLength = 80

    /// The path of an api call: the list, a use, or one file of a use, escaped for a URL.
    public static func path(_ use: String? = nil, file: String? = nil) -> String {
        func escape(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: segmentAllowed) ?? s }
        var out = "/v1/rubrics"
        if let use {
            out += "/" + escape(use)
            if let file { out += "/" + escape(file) }
        }
        return out
    }

    /// The characters a path segment keeps as they are: a slash or percent sign in a name is escaped.
    private static let segmentAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/%"))

    /// The path of the call that switches one rubric on or off.
    public static func enabledPath(_ use: String, file: String) -> String { path(use, file: file) + "/enabled" }

    /// The body of PUT /v1/rubrics/{use}/{file}/enabled.
    public static func enabledBody(_ on: Bool) -> JSON { ["enabled": on] }

    /// The body of POST /v1/rubrics/{use}, which adds a file.
    public static func createBody(file: String, content: String) -> JSON { ["file": file, "content": content] }

    /// "No files", "1 file", "3 files": the summary of the setup step.
    public static func count(_ n: Int) -> String { n == 0 ? "No files" : n == 1 ? "1 file" : "\(n) files" }

    // MARK: Dropped files

    /// A dropped file the app copies in: its name and text.
    public struct Upload: Equatable, Sendable {
        public let file: String
        public let content: String
    }

    /// What a drop gives: the files to copy in, and one plain line on any that were refused (empty when none was).
    public struct Drop: Equatable, Sendable {
        public let uploads: [Upload]
        public let refused: String
    }

    /// Reads dropped files: markdown (.md, .markdown) and Python (.py) files of text within the limits are taken,
    /// anything else is refused and named in `refused`.
    public static func read(_ urls: [URL]) -> Drop {
        var uploads: [Upload] = []
        var wrongKind: [String] = []
        var unreadable: [String] = []
        var tooLarge: [String] = []
        for url in urls {
            let name = url.lastPathComponent
            guard let kind = RubricFileKind(file: name) else { wrongKind.append(name); continue }
            guard let data = try? Data(contentsOf: url), let text = String(data: data, encoding: .utf8) else { unreadable.append(name); continue }
            guard data.count <= kind.maxBytes else { tooLarge.append(name); continue }
            uploads.append(Upload(file: name, content: text))
        }
        var lines: [String] = []
        if !wrongKind.isEmpty { lines.append("Only Markdown (.md) and Python (.py) files can be added, so \(list(wrongKind)) \(wrongKind.count == 1 ? "was" : "were") not.") }
        if !unreadable.isEmpty { lines.append("\(list(unreadable)) could not be read as text.") }
        if !tooLarge.isEmpty { lines.append("\(list(tooLarge)) \(tooLarge.count == 1 ? "is" : "are") too large (64 KB for Markdown, 256 KB for a script).") }
        return Drop(uploads: uploads, refused: lines.joined(separator: " "))
    }

    /// "a.png", "a.png and b.txt", "a.png, b.txt and c.pdf".
    private static func list(_ names: [String]) -> String {
        let quoted = names.map { "“\($0)”" }
        guard quoted.count > 1 else { return quoted.first ?? "" }
        return quoted.dropLast().joined(separator: ", ") + " and " + quoted[quoted.count - 1]
    }

    // MARK: Script templates

    /// A code-review script: a check on the finished work.
    public static let reviewTemplate = """
    # A check on the finished work. It runs with python3 from the top folder of the branch,
    # with GUILD_BRANCH and GUILD_BASE set. Exit 0 to pass; anything else asks for changes,
    # and what it prints is shown. It runs with your permissions: keep it to reading and testing.
    import os, subprocess, sys

    base = os.environ.get("GUILD_BASE", "master")
    changed = subprocess.run(["git", "diff", "--name-only", base + "...HEAD"],
                             capture_output=True, text=True).stdout.split()
    print("\\n".join(changed))
    sys.exit(0)
    """

    /// An estimating script: grading facts per piece.
    public static let estimatingTemplate = """
    # Marks grading facts on pieces of a plan. It runs with python3 when the master submits the plan.
    # Reads from stdin:
    #   {"repo": "/path/to/repo",
    #    "facts": [{"id": "...", "category": "...", "question": "...", "level": 3}],
    #    "pieces": [{"id": "...", "title": "...", "kind": "...", "scope": ["..."], "depends_on": ["..."]}]}
    # Prints to stdout the facts that are true, per piece id (print nothing for none):
    #   {"piece-id": ["fact_id"]}
    # A fact can only raise a piece's grade. It runs with your permissions: keep it to reading.
    import json, sys

    plan = json.load(sys.stdin)
    out = {}
    for piece in plan["pieces"]:
        if any("migrations" in path for path in piece.get("scope", [])):
            out[piece["id"]] = ["changes_stored_data_or_schema"]
    print(json.dumps(out))
    """

    /// A routing script: the builder and reviewer models per piece.
    public static let routingTemplate = """
    # Picks the models that build and review pieces of a plan. It runs with python3 after grading.
    # Reads from stdin:
    #   {"repo": "/path/to/repo", "models": [...],
    #    "pieces": [{"id": "...", "title": "...", "kind": "...", "scope": ["..."], "depends_on": ["..."],
    #                "grade": 3, "tier": "...", "risk": "low", "context": "...", "facts": ["fact_id"]}]}
    # Prints to stdout, per piece id, a builder and/or a reviewer (either may be left out):
    #   {"piece-id": {"builder": "opus", "reviewer": "sonnet"}}
    # A model that cannot run or is over budget is not used. It runs with your permissions: keep it to reading.
    import json, sys

    plan = json.load(sys.stdin)
    out = {}
    for piece in plan["pieces"]:
        if piece["grade"] >= 4:
            out[piece["id"]] = {"reviewer": "opus"}
    print(json.dumps(out))
    """
}

/// A rubric file being written or edited in the editor sheet.
public struct RubricFileDraft: Equatable, Sendable {
    public let use: String
    public let kind: RubricFileKind
    /// The file as the daemon holds it; nil until a new file is saved.
    public private(set) var original: RubricFile?
    public var name: String
    public var content: String
    /// What a new file started with, so an untouched template is not a change.
    private let startContent: String

    /// A draft of an existing file.
    public init(use: String, file: RubricFile) {
        self.use = use
        kind = file.kind
        original = file
        name = file.name
        content = file.content
        startContent = file.content
    }

    /// A draft of your own copy of a rubric that ships with Guild: a new file with the same name, which replaces the
    /// shipped one. It starts as a change, so it can be saved as it is.
    public init(use: String, copyOf file: RubricFile) {
        self.use = use
        kind = file.kind
        name = file.name
        content = file.content
        startContent = ""
    }

    /// A draft of a new file, starting from `content`.
    public init(use: String, kind: RubricFileKind, content: String = "") {
        self.use = use
        self.kind = kind
        name = ""
        self.content = content
        startContent = content
    }

    public var isNew: Bool { original == nil }
    /// The name as it is saved: trimmed, and without an extension of the file's own kind ("Style.md" is "Style").
    /// An extension of the other kind stays, and is one of the `problems`.
    public var savedName: String {
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard RubricFileKind(file: n) == kind else { return n }
        return (n as NSString).deletingPathExtension.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// True when there is something a Cancel would lose.
    public var isDirty: Bool {
        guard let original else { return !savedName.isEmpty || content != startContent }
        return savedName != original.name || content != original.content
    }

    /// What stops a save, in one plain line each (the daemon checks the same).
    public var problems: [String] {
        var out: [String] = []
        let n = savedName
        if n.isEmpty {
            out.append("Give the \(kind.noun) a name.")
        } else {
            // The daemon counts Unicode code points, so "é" written as e and an accent is two.
            if n.unicodeScalars.count > RubricFiles.maxNameLength { out.append("The name is too long (\(RubricFiles.maxNameLength) characters at most).") }
            if n.hasPrefix(".") { out.append("The name cannot start with a dot.") }
            if n.contains("/") || n.contains("\\") { out.append("The name cannot contain a slash.") }
            if n.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) { out.append("The name cannot contain control characters.") }
            if let other = RubricFileKind(file: n), other != kind {
                out.append("The name ends in .\((n as NSString).pathExtension), but this is \(other == .python ? "a Markdown rubric" : "a Python script"). Take it off the name.")
            }
        }
        if content.utf8.count > kind.maxBytes { out.append("The text is too long (\(kind.maxBytes >> 10) KB at most).") }
        return out
    }

    public var canSave: Bool { isDirty && problems.isEmpty }

    /// The file name sent: the name with the original file's extension, or the kind's for a new file.
    public var fileName: String {
        let ext = original.map { ($0.file as NSString).pathExtension } ?? kind.ext
        return savedName + "." + ext
    }

    /// The call that saves the draft: a POST that adds a new file, or a PUT that replaces one (and renames it when
    /// the name changed).
    public var request: (method: String, path: String, body: JSON) {
        guard let original else { return ("POST", RubricFiles.path(use), RubricFiles.createBody(file: fileName, content: content)) }
        var body: JSON = ["content": content]
        if savedName != original.name { body["file"] = fileName }
        return ("PUT", RubricFiles.path(use, file: original.file), body)
    }

    /// After a save: `saved` is what the daemon now holds. The name follows it (a new file may have become
    /// "<name> 2") unless it was changed while saving; the text is left as typed.
    public mutating func markSaved(_ saved: RubricFile, sentName: String) {
        original = saved
        if savedName == sentName { name = saved.name }
    }
}
