import Foundation

// Skills in Settings (docs/skills.md, /v1/skills): what the library holds, and the pure editing logic behind the
// Skills pane. Credentials are never values here: a skill carries references (keychain:NAME, env:NAME) and whether
// each one is set. Every field is read tolerantly.

/// One secret a skill refers to, and whether it has a value. The value is never known to the app.
public struct SkillSecret: Identifiable, Equatable, Sendable {
    public let name: String
    public let ref: String
    public let isSet: Bool
    public var id: String { ref }

    public init(name: String, ref: String, isSet: Bool) {
        self.name = name
        self.ref = ref
        self.isSet = isSet
    }

    public init(_ j: JSON) {
        name = j.str("name")
        ref = j.str("ref")
        isSet = j.bool("set")
    }

    /// True for a reference the Keychain holds (the app can set it); an `env:` one comes from the daemon's environment.
    public var inKeychain: Bool { ref.hasPrefix(SkillRefs.keychain) }
}

public enum SkillRefs {
    public static let keychain = "keychain:"
    public static let environment = "env:"

    public static func isReference(_ value: String) -> Bool { value.hasPrefix(keychain) || value.hasPrefix(environment) }
    public static func keychainRef(_ name: String) -> String { keychain + name }

    /// Variables the daemon refuses as a skill's env (docs/skills.md).
    public static func reserved(_ name: String) -> Bool {
        ["PATH", "HOME", "SHELL", "NODE_OPTIONS"].contains(name) || ["LD_", "DYLD_", "AIMESSAGE_"].contains { name.hasPrefix($0) }
    }

    /// Why a credential name cannot be used, or nil. It becomes an environment variable of the agent.
    public static func nameProblem(_ raw: String) -> String? {
        let name = raw.trimmingCharacters(in: .whitespaces)
        if name.isEmpty { return "Give the credential a name." }
        let ok = name.unicodeScalars.allSatisfy { ($0.value >= 65 && $0.value <= 90) || ($0.value >= 48 && $0.value <= 57) || $0 == "_" }
        if !ok || name.first!.isNumber { return "Use capital letters, digits and underscores, like DB_PASSWORD." }
        if reserved(name) { return "\(name) is used by the system. Pick another name." }
        return nil
    }
}

/// One tool server of a skill, in Claude's shape.
public struct SkillServer: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var name: String
    /// "stdio" runs a command; "http" and "sse" reach a web address.
    public var type: String
    public var command: String
    public var args: [String]
    public var url: String
    public var headers: [KeyValue]
    public var env: [KeyValue]
    public var id: Int { uid }

    public static let types = ["stdio", "http", "sse"]

    public struct KeyValue: Identifiable, Equatable, Sendable {
        public let uid: Int
        public var key: String
        public var value: String
        public var id: Int { uid }
        public init(uid: Int, key: String, value: String) {
            self.uid = uid
            self.key = key
            self.value = value
        }
    }

    public init(uid: Int, name: String = "", type: String = "stdio", command: String = "", args: [String] = [], url: String = "",
                headers: [KeyValue] = [], env: [KeyValue] = []) {
        self.uid = uid
        self.name = name
        self.type = type
        self.command = command
        self.args = args
        self.url = url
        self.headers = headers
        self.env = env
    }

    public init(uid: Int, name: String, _ j: JSON) {
        func pairs(_ key: String) -> [KeyValue] {
            j.obj(key).compactMap { k, v in (v as? String).map { (k, $0) } }.sorted { $0.0 < $1.0 }
                .enumerated().map { KeyValue(uid: $0, key: $1.0, value: $1.1) }
        }
        let t = j.str("type")
        self.init(uid: uid, name: name, type: t.isEmpty ? (j.str("url").isEmpty ? "stdio" : "http") : t, command: j.str("command"),
                  args: j.strings("args"), url: j.str("url"), headers: pairs("headers"), env: pairs("env"))
    }

    public var remote: Bool { type != "stdio" }

    /// "Runs pg-mcp --ro" or "Reaches https://…".
    public var summary: String {
        remote ? "Reaches " + url : "Runs " + ([command] + args).filter { !$0.isEmpty }.joined(separator: " ")
    }

    /// Claude's server shape; only what the type uses.
    public var json: JSON {
        func map(_ list: [KeyValue]) -> [String: String] {
            Dictionary(list.filter { !$0.key.isEmpty }.map { ($0.key, $0.value) }, uniquingKeysWith: { _, last in last })
        }
        var j: JSON = [:]
        if remote {
            j["type"] = type
            j["url"] = url
            if !headers.isEmpty { j["headers"] = map(headers) }
        } else {
            j["command"] = command
            if !args.isEmpty { j["args"] = args }
            if !env.isEmpty { j["env"] = map(env) }
        }
        return j
    }

    /// The server without its row numbers, so editing and reloading compare equal.
    fileprivate var comparable: [String] {
        [name, type, command, args.joined(separator: "\u{1}"), url,
         headers.map { $0.key + "=" + $0.value }.joined(separator: "\u{1}"), env.map { $0.key + "=" + $0.value }.joined(separator: "\u{1}")]
    }
}

/// A skill of the library, as GET /v1/skills sends it.
public struct SkillItem: Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let description: String
    /// `["*"]` for every project, else repo names.
    public let projects: [String]
    public let readOnly: Bool
    public let plugin: Bool
    public let servers: [SkillServer]
    public let env: [String: String]
    public let allowCommands: [String]
    public let risk: [String]
    public let secrets: [SkillSecret]

    public init?(_ j: JSON) {
        id = j.str("id")
        guard !id.isEmpty else { return nil }
        let n = j.str("name")
        name = n.isEmpty ? id : n
        description = j.str("description")
        projects = j.strings("projects")
        readOnly = j.bool("read_only")
        plugin = j.bool("plugin")
        servers = j.obj("mcp_servers").sorted { $0.key < $1.key }.enumerated().map { SkillServer(uid: $0 + 1, name: $1.key, $1.value as? JSON ?? [:]) }
        env = j.obj("env").compactMapValues { $0 as? String }
        allowCommands = j.strings("allow_commands")
        risk = j.strings("risk")
        secrets = j.list("secrets").map(SkillSecret.init)
    }

    public var allProjects: Bool { projects.isEmpty || projects.contains("*") }
    /// A credential the skill needs has no value yet, so a session with it cannot start.
    public var missing: [SkillSecret] { secrets.filter { !$0.isSet } }
    public var needsCredential: Bool { !missing.isEmpty }

    /// "Every project", or the display titles of its projects.
    public func projectsText(titles: [String: String]) -> String {
        allProjects ? "Every project" : projects.map { titles[$0] ?? $0 }.joined(separator: ", ")
    }

    /// "Instructions and 1 tool server": what it brings, in one line.
    public var bringsText: String {
        var parts: [String] = []
        if plugin { parts.append("Instructions") }
        if !servers.isEmpty { parts.append(servers.count == 1 ? "1 tool server" : "\(servers.count) tool servers") }
        return parts.joined(separator: " and ")
    }

    public static func list(_ j: JSON) -> [SkillItem] { j.list("skills").compactMap(SkillItem.init) }
}

/// The fields of a skill being added or edited, with the checks the form shows before anything is sent.
public struct SkillDraft: Equatable, Sendable {
    public var name = ""
    public var description = ""
    public var everyProject = true
    public var projects: Set<String> = []
    public var readOnly = false
    /// Fact ids of the grading rubric this skill can change or reach.
    public var risk: Set<String> = []
    public var servers: [SkillServer] = []
    private var nextUID = 1000

    public init() {}

    public init(_ s: SkillItem) {
        name = s.name
        description = s.description
        everyProject = s.allProjects
        projects = s.allProjects ? [] : Set(s.projects)
        readOnly = s.readOnly
        risk = Set(s.risk)
        servers = s.servers
    }

    @discardableResult
    public mutating func addServer(type: String = "stdio") -> Int {
        nextUID += 1
        servers.append(SkillServer(uid: nextUID, type: type))
        return nextUID
    }

    public mutating func nextRowUID() -> Int { nextUID += 1; return nextUID }

    /// What is wrong, in words, so the form can say it before the daemon does. Empty when it can be saved.
    public func problems(requireServer: Bool = false) -> [String] {
        var out: [String] = []
        if name.trimmingCharacters(in: .whitespaces).isEmpty { out.append("Give the skill a name.") }
        if !everyProject && projects.isEmpty { out.append("Pick at least one project, or choose every project.") }
        if requireServer && servers.isEmpty { out.append("Add a tool server.") }
        var seen = Set<String>()
        for s in servers {
            let n = s.name.trimmingCharacters(in: .whitespaces)
            if n.isEmpty { out.append("Give each tool server a name."); continue }
            if !seen.insert(n).inserted { out.append("Two tool servers are called \(n).") }
            if s.remote {
                if !(s.url.hasPrefix("http://") || s.url.hasPrefix("https://")) { out.append("\(n): the address must start with http:// or https://.") }
            } else if s.command.trimmingCharacters(in: .whitespaces).isEmpty {
                out.append("\(n): say which command to run.")
            }
        }
        return out
    }

    public var projectsValue: [String] { everyProject ? ["*"] : projects.sorted() }

    public var serversJSON: JSON {
        Dictionary(servers.map { ($0.name.trimmingCharacters(in: .whitespaces), $0.json as Any) }, uniquingKeysWith: { _, last in last })
    }

    /// The body of PATCH /v1/skills/{id}: only what differs from the saved skill. nil when nothing does.
    public func patch(against saved: SkillItem) -> JSON? {
        var body: JSON = [:]
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        if trimmed != saved.name { body["name"] = trimmed }
        if description != saved.description { body["description"] = description }
        if projectsValue != (saved.allProjects ? ["*"] : saved.projects.sorted()) { body["projects"] = projectsValue }
        if readOnly != saved.readOnly { body["read_only"] = readOnly }
        if risk != Set(saved.risk) { body["risk"] = risk.sorted() }
        if servers.map(\.comparable) != SkillDraft(saved).servers.map(\.comparable) { body["mcp_servers"] = serversJSON }
        return body.isEmpty ? nil : body
    }

    /// The body of POST /v1/skills for a skill that is only tool servers.
    public func createBody(id: String) -> JSON {
        ["id": id, "name": name.trimmingCharacters(in: .whitespaces), "description": description, "projects": projectsValue,
         "read_only": readOnly, "plugin": false, "mcp_servers": serversJSON, "env": [String: String](), "allow_commands": [String](),
         "risk": risk.sorted()]
    }

    /// The body of POST /v1/skills/import (risk is set afterwards with a patch).
    public func importBody(path: String, id: String) -> JSON {
        ["path": path, "id": id, "name": name.trimmingCharacters(in: .whitespaces), "description": description,
         "projects": projectsValue, "read_only": readOnly]
    }
}

public enum SkillText {
    /// A folder or .zip name as a skill name: "pg-skill-v2.zip" reads "Pg skill v2".
    public static func suggestedName(fromPath path: String) -> String {
        var base = (path as NSString).lastPathComponent
        if base.lowercased().hasSuffix(".zip") { base = String(base.dropLast(4)) }
        let words = base.replacingOccurrences(of: "-", with: " ").replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    /// A slug the daemon accepts as an id (lowercase letters, digits, dashes), made unique against `taken`.
    public static func slug(_ name: String, taken: Set<String>) -> String {
        var out = ""
        for ch in name.lowercased() {
            if ch.isASCII && (ch.isLetter || ch.isNumber) { out.append(ch) } else if !out.isEmpty && out.last != "-" { out.append("-") }
        }
        while out.hasSuffix("-") { out.removeLast() }
        if out.isEmpty { out = "skill" }
        out = String(out.prefix(40))
        guard taken.contains(out) else { return out }
        var n = 2
        while taken.contains("\(out)-\(n)") { n += 1 }
        return "\(out)-\(n)"
    }

    /// Splits a typed argument line the way a shell would for simple cases: spaces separate, quotes group.
    public static func splitArgs(_ line: String) -> [String] {
        var out: [String] = []
        var cur = ""
        var quote: Character?
        var started = false
        for ch in line {
            if let q = quote {
                if ch == q { quote = nil } else { cur.append(ch) }
            } else if ch == "\"" || ch == "'" {
                quote = ch
                started = true
            } else if ch == " " || ch == "\t" {
                if started || !cur.isEmpty { out.append(cur) }
                cur = ""
                started = false
            } else {
                cur.append(ch)
            }
        }
        if started || !cur.isEmpty { out.append(cur) }
        return out
    }

    /// The reverse of splitArgs: arguments with spaces are quoted.
    public static func joinArgs(_ args: [String]) -> String {
        args.map { $0.contains(" ") || $0.isEmpty ? "\"" + $0 + "\"" : $0 }.joined(separator: " ")
    }

    /// Why removing a skill failed, in plain words (409 while an open session uses it).
    public static func removeFailure(_ message: String) -> String {
        let lower = message.lowercased()
        if lower.contains("in use") || lower.contains("using") || lower.contains("open session") || lower.contains("409") {
            return "An open session is using this skill. Close that session first, then remove the skill."
        }
        return message
    }

    /// The path of an api call for one skill's instructions (SKILL.md files), safe in a URL.
    public static func docPath(_ id: String, name: String? = nil) -> String {
        path(id) + "/docs" + (name.map { "/" + ($0.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? $0) } ?? "")
    }

    /// The folder name a written skill gets: lowercase letters, digits and dashes.
    public static func docName(_ title: String, taken: Set<String>) -> String {
        slug(title, taken: taken)
    }

    /// The path of an api call for one skill, safe in a URL.
    public static func path(_ id: String, secret: String? = nil) -> String {
        func enc(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? s }
        return "/v1/skills/" + enc(id) + (secret.map { "/secrets/" + enc($0) } ?? "")
    }

    /// The names of the skills a piece or approval uses, from ids; an id the library no longer has reads as itself.
    public static func names(_ ids: [String], in library: [SkillItem]) -> [String] {
        ids.map { id in library.first { $0.id == id }?.name ?? id }
    }
}

/// One piece of written instructions of a skill (a SKILL.md), as /v1/skills/{id}/docs lists it.
public struct SkillDoc: Identifiable, Equatable, Sendable {
    public let name: String
    public let markdown: String
    public var id: String { name }

    public init(name: String, markdown: String) {
        self.name = name
        self.markdown = markdown
    }

    public static func list(_ j: JSON) -> [SkillDoc] {
        j.list("docs").map { SkillDoc(name: $0.str("name"), markdown: $0.str("markdown")) }.filter { !$0.name.isEmpty }
    }

    /// What the editor shows: the text after the front matter the daemon added, so people write only the instructions.
    public var body: String {
        guard markdown.hasPrefix("---\n"), let end = markdown.range(of: "\n---\n", range: markdown.index(markdown.startIndex, offsetBy: 4)..<markdown.endIndex) else { return markdown }
        return String(markdown[end.upperBound...]).trimmingCharacters(in: .newlines)
    }

    /// The `description:` of the front matter, or "".
    public var description: String {
        for line in markdown.split(separator: "\n", omittingEmptySubsequences: false).prefix(12) where line.hasPrefix("description:") {
            let v = line.dropFirst("description:".count).trimmingCharacters(in: .whitespaces)
            if let data = v.data(using: .utf8), let s = try? JSONSerialization.jsonObject(with: data, options: .fragmentsAllowed) as? String { return s }
            return v
        }
        return ""
    }
}

/// Instructions being written for a skill: one markdown text per named piece.
public struct SkillDocDraft: Identifiable, Equatable, Sendable {
    public let uid: Int
    /// The saved folder name, or nil for a piece not saved yet.
    public var savedName: String?
    public var title: String
    public var markdown: String
    public var id: Int { uid }

    public init(uid: Int, savedName: String? = nil, title: String = "", markdown: String = "") {
        self.uid = uid
        self.savedName = savedName
        self.title = title
        self.markdown = markdown
    }

    public init(uid: Int, _ doc: SkillDoc) {
        self.init(uid: uid, savedName: doc.name, title: doc.name, markdown: doc.body)
    }

    /// Why this piece cannot be saved yet, or nil.
    public var problem: String? {
        if markdown.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "Write what the skill tells the agent." }
        if savedName == nil && title.trimmingCharacters(in: .whitespaces).isEmpty { return "Give the instructions a title." }
        return nil
    }

    /// The body of PUT /v1/skills/{id}/docs/{name}.
    public func body(description: String) -> JSON {
        var b: JSON = ["markdown": markdown]
        if !description.isEmpty { b["description"] = description }
        return b
    }
}
