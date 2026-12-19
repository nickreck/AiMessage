import Foundation

// The owner's written rubrics (docs/factory.md, /v1/rubrics): markdown a reviewer judges and Python checks the
// daemon runs on a branch. The pure model and editing logic behind Settings > Rubrics > Your rubrics and the setup
// step. Every field is read tolerantly.

/// One Python check of a rubric: it passes when the script exits with 0.
public struct RubricCheckDraft: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var name: String
    public var script: String
    public var id: Int { uid }

    public init(uid: Int, name: String = "", script: String = "") {
        self.uid = uid
        self.name = name
        self.script = script
    }
}

/// A rubric of the library, as the daemon lists it.
public struct RubricDocItem: Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let description: String
    /// `["*"]` for every project, else repo names.
    public let projects: [String]
    public let markdown: String
    public let checks: [(name: String, script: String)]

    public init?(_ j: JSON) {
        id = j.str("id")
        if id.isEmpty { return nil }
        name = j.str("name").isEmpty ? id : j.str("name")
        description = j.str("description")
        let p = j.strings("projects")
        projects = p.isEmpty ? ["*"] : p
        markdown = j.str("markdown")
        checks = j.list("checks").map { ($0.str("name"), $0.str("script")) }
    }

    public static func == (a: RubricDocItem, b: RubricDocItem) -> Bool {
        a.id == b.id && a.name == b.name && a.description == b.description && a.projects == b.projects && a.markdown == b.markdown
            && a.checks.map { [$0.name, $0.script] } == b.checks.map { [$0.name, $0.script] }
    }

    public var allProjects: Bool { projects.contains("*") }

    /// "Every project", or the display titles of its projects.
    public func projectsText(titles: [String: String]) -> String {
        allProjects ? "Every project" : projects.map { titles[$0] ?? $0 }.joined(separator: ", ")
    }

    /// "Written rules and 2 checks": what it holds, in one line.
    public var holdsText: String {
        var parts: [String] = []
        if !markdown.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { parts.append("Written rules") }
        if !checks.isEmpty { parts.append(checks.count == 1 ? "1 check" : "\(checks.count) checks") }
        return parts.isEmpty ? "Empty" : parts.joined(separator: " and ")
    }

    public static func list(_ j: JSON) -> [RubricDocItem] { j.list("rubrics").compactMap(RubricDocItem.init) }
}

/// The fields of a rubric being added or edited, with the checks the form shows before anything is sent.
public struct RubricDocDraft: Equatable, Sendable {
    public var name = ""
    public var description = ""
    public var everyProject = true
    public var projects: Set<String> = []
    public var markdown = ""
    public var checks: [RubricCheckDraft] = []
    private var nextUID = 1

    /// The daemon's limits (internal/rubrics).
    public static let maxChecks = 20
    public static let maxMarkdownBytes = 64 << 10
    public static let maxScriptBytes = 256 << 10

    public init() {}

    public init(_ item: RubricDocItem) {
        name = item.name
        description = item.description
        everyProject = item.allProjects
        projects = item.allProjects ? [] : Set(item.projects)
        markdown = item.markdown
        for c in item.checks { addCheck(name: c.name, script: c.script) }
    }

    @discardableResult
    public mutating func addCheck(name: String = "", script: String = "") -> Int {
        let uid = nextUID
        nextUID += 1
        checks.append(RubricCheckDraft(uid: uid, name: name, script: script))
        return uid
    }

    /// A check name is lowercase letters, digits, dashes and underscores, up to 40 characters.
    public static func checkNameProblem(_ name: String) -> String? {
        if name.isEmpty { return "Give each check a name." }
        let ok = name.unicodeScalars.allSatisfy { ($0.value >= 97 && $0.value <= 122) || ($0.value >= 48 && $0.value <= 57) || $0 == "-" || $0 == "_" }
        if !ok || name.count > 40 || name.first == "-" || name.first == "_" {
            return "Check name “\(name)”: use lowercase letters, digits, dashes and underscores (up to 40)."
        }
        return nil
    }

    /// What is wrong before saving, one plain line each.
    public var problems: [String] {
        var out: [String] = []
        if name.trimmingCharacters(in: .whitespaces).isEmpty { out.append("Give the rubric a name.") }
        if markdown.utf8.count > Self.maxMarkdownBytes { out.append("The written rules are too long (64 KB at most).") }
        if checks.count > Self.maxChecks { out.append("A rubric has at most \(Self.maxChecks) checks.") }
        var seen = Set<String>()
        for c in checks {
            if let p = Self.checkNameProblem(c.name) { out.append(p); continue }
            if !seen.insert(c.name).inserted { out.append("Two checks are called “\(c.name)”.") }
            if c.script.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { out.append("Check “\(c.name)” has no script.") }
            if c.script.utf8.count > Self.maxScriptBytes { out.append("Check “\(c.name)” is too long (256 KB at most).") }
        }
        if !everyProject && projects.isEmpty { out.append("Pick at least one project, or choose every project.") }
        if markdown.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && checks.isEmpty {
            out.append("Write some rules or add a check.")
        }
        return out
    }

    /// The body of POST /v1/rubrics (a create) and PUT /v1/rubrics/{id} (a full replace).
    public var body: JSON {
        [
            "name": name.trimmingCharacters(in: .whitespaces),
            "description": description.trimmingCharacters(in: .whitespacesAndNewlines),
            "projects": everyProject ? ["*"] : projects.sorted(),
            "markdown": markdown,
            "checks": checks.map { ["name": $0.name, "script": $0.script] },
        ]
    }

    /// True when saving would change what the daemon holds.
    public func differs(from item: RubricDocItem) -> Bool {
        var original = RubricDocDraft(item)
        original.nextUID = nextUID
        return normalizedForCompare != original.normalizedForCompare
    }

    private var normalizedForCompare: [String] {
        [name.trimmingCharacters(in: .whitespaces), description.trimmingCharacters(in: .whitespacesAndNewlines), everyProject ? "*" : projects.sorted().joined(separator: ","), markdown]
            + checks.flatMap { [$0.name, $0.script] }
    }
}

public enum RubricLibraryText {
    /// The path of an api call for one rubric, safe in a URL.
    public static func path(_ id: String? = nil) -> String {
        guard let id else { return "/v1/rubrics" }
        return "/v1/rubrics/" + (id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id)
    }

    /// A starter for a new check, so a blank editor is not a blank page.
    public static let checkTemplate = """
    # Exits 0 to pass, anything else to fail. It runs from the root of the branch's files.
    import subprocess, sys

    out = subprocess.run(["git", "diff", "--name-only", "HEAD~1"], capture_output=True, text=True).stdout
    print(out)
    sys.exit(0)
    """

    /// One line for the summary of a rubric count ("No rubrics", "2 rubrics").
    public static func count(_ n: Int) -> String { n == 0 ? "No rubrics" : n == 1 ? "1 rubric" : "\(n) rubrics" }
}
