import Foundation

// What Settings, Rubrics shows next to the rubric files: the sensitive paths (which grade a piece up when its files
// match) and the routing tryout, which runs the routing scripts that are on on a piece you describe
// (docs/factory.md, GET and POST /v1/work/routing and /v1/work/routing/simulate). Pure logic only.

/// One sensitive path: a path pattern and the rubric fact a piece reaching it gets.
public struct SensitivePath: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var path: String
    public var fact: String
    public var id: Int { uid }

    public init(uid: Int, path: String, fact: String) {
        self.uid = uid
        self.path = path
        self.fact = fact
    }
}

/// One yes or no fact of the rubric.
public struct RubricFact: Identifiable, Equatable, Sendable {
    public let id: String
    public let question: String
    public let level: Int
}

/// One category of the rubric with its facts, lowest level first.
public struct RubricCategory: Identifiable, Equatable, Sendable {
    public let id: String
    public let facts: [RubricFact]
    public var name: String { RubricText.category(id) }
}

/// The sensitive paths being edited, as one value that can be compared with what is saved.
public struct SensitivePathsDraft: Equatable, Sendable {
    /// Path patterns that set a rubric fact when a piece's scope reaches them.
    public var paths: [SensitivePath]

    public init(paths: [SensitivePath] = []) { self.paths = paths }

    /// Reads the glob to fact map the routing reply (or its `defaults`) carries.
    public init(map: JSON) {
        self.init(paths: RubricText.sensitive(map).enumerated().map { SensitivePath(uid: $0 + 1, path: $1.path, fact: $1.fact) })
    }

    /// The map POST /v1/work/routing takes as `sensitive_paths`.
    public var json: JSON {
        var out: JSON = [:]
        for s in paths { out[s.path.trimmingCharacters(in: .whitespaces)] = s.fact }
        return out
    }

    /// Problems found before sending, in plain words; the daemon checks the rest.
    public var problems: [String] {
        var out: [String] = []
        if paths.contains(where: { $0.path.trimmingCharacters(in: .whitespaces).isEmpty || $0.fact.isEmpty }) {
            out.append("Every sensitive path needs a pattern and a fact.")
        }
        let patterns = paths.map { $0.path.trimmingCharacters(in: .whitespaces) }
        if Set(patterns).count != patterns.count { out.append("A sensitive path is listed twice.") }
        return out
    }

    public mutating func add(path: String = "", fact: String) {
        paths.append(SensitivePath(uid: (paths.map(\.uid).max() ?? 0) + 1, path: path, fact: fact))
    }

    /// True when the paths differ from `other` (the ids of the rows are not compared).
    public func changed(from other: SensitivePathsDraft) -> Bool {
        !NSDictionary(dictionary: json).isEqual(to: other.json)
    }

    /// The body of POST /v1/work/routing for what changed against `saved`; nil when nothing did.
    public func saveBody(against saved: SensitivePathsDraft) -> JSON? {
        changed(from: saved) ? ["sensitive_paths": json] : nil
    }
}

/// GET and POST /v1/work/routing: the facts every piece is graded on and the sensitive paths.
public struct RoutingConfig: Equatable, Sendable {
    public let current: SensitivePathsDraft
    public let defaults: SensitivePathsDraft
    public let customized: Bool
    public let kinds: [String]
    /// The facts every piece is graded on, by category.
    public let rubric: [RubricCategory]

    public init(_ j: JSON) {
        current = SensitivePathsDraft(map: j.obj("sensitive_paths"))
        defaults = SensitivePathsDraft(map: j.obj("defaults").obj("sensitive_paths"))
        customized = j.obj("customized").bool("sensitive_paths")
        rubric = j.list("rubric").map { cat in
            RubricCategory(id: cat.str("id"), facts: cat.list("facts").map {
                RubricFact(id: $0.str("id"), question: $0.str("question"), level: Int($0.int("level") ?? 0))
            })
        }.filter { !$0.id.isEmpty }
        kinds = j.strings("kinds").isEmpty ? ["ui", "backend", "refactor", "test", "docs", "investigation", "infra", "other"] : j.strings("kinds")
    }

    /// Every fact id of the rubric, for the sensitive-path picker.
    public var factIDs: [String] { rubric.flatMap { $0.facts.map(\.id) } }

    /// The question of a fact, or its id in words when the rubric did not come.
    public func question(of fact: String) -> String {
        rubric.flatMap(\.facts).first { $0.id == fact }?.question ?? RubricText.sentence(fact)
    }
}

// MARK: Tryout

/// The answer of POST /v1/work/routing/simulate: who would build and review a piece you describe, as the routing
/// scripts that are on choose them.
public struct RoutingSimulation: Equatable, Sendable {
    public let blocked: Bool
    public let model: String
    public let effort: String
    public let tier: Int
    public let reason: String
    public let estLowUSD: Double
    public let estHighUSD: Double
    /// The routing script that chose the builder; empty when none did.
    public let script: String
    /// How many routing scripts ran, and the ones that were left out (name and why).
    public let scriptsRan: Int
    public let problems: [(script: String, reason: String)]
    public let reviewerModel: String
    public let reviewerEffort: String
    public let reviewerReason: String
    /// How the grade came out when facts were given: the grade, its risk and the categories that scored above 1.
    public let grade: Int
    public let risk: String
    public let raised: [CategoryScore]

    public init(_ j: JSON) {
        let g = j.obj("grade")
        grade = Int(g.int("final") ?? 0)
        risk = g.str("risk")
        raised = g.list("categories").map(CategoryScore.init).filter { $0.score > 1 }
        blocked = j.str("status") == "blocked" || j.str("model").isEmpty
        model = j.str("model")
        effort = j.str("effort")
        tier = Int(j.int("tier") ?? 0)
        reason = j.str("reason")
        estLowUSD = j.double("est_low_usd") ?? 0
        estHighUSD = j.double("est_high_usd") ?? 0
        script = j.str("script")
        scriptsRan = Int(j.int("scripts_ran") ?? 0)
        problems = j.list("script_problems").map { ($0.str("script"), $0.str("reason")) }
        let r = j.obj("reviewer")
        reviewerModel = r.str("model")
        reviewerEffort = r.str("effort")
        reviewerReason = r.str("reason")
    }

    public static func == (a: RoutingSimulation, b: RoutingSimulation) -> Bool {
        a.blocked == b.blocked && a.model == b.model && a.effort == b.effort && a.tier == b.tier && a.reason == b.reason
            && a.estLowUSD == b.estLowUSD && a.estHighUSD == b.estHighUSD && a.script == b.script && a.scriptsRan == b.scriptsRan
            && a.problems.map(\.script) == b.problems.map(\.script) && a.problems.map(\.reason) == b.problems.map(\.reason)
            && a.reviewerModel == b.reviewerModel && a.reviewerEffort == b.reviewerEffort && a.grade == b.grade && a.risk == b.risk
    }

    /// "Sonnet 4.5, careful would build it", or what is missing when nobody would.
    public var headline: String {
        if !blocked { return PieceText.builder(model: model, effort: effort) + " would build it" }
        return scriptsRan == 0 ? "No routing script is on, so nobody would build it" : "Nobody would build it: you would be asked"
    }

    /// Which script chose the builder, and the reviewer.
    public var whoText: String {
        var parts: [String] = []
        if !blocked && !script.isEmpty { parts.append("Chosen by “\(script)”") }
        if !reviewerModel.isEmpty { parts.append("Reviewed by " + PieceText.builder(model: reviewerModel, effort: reviewerEffort)) }
        return parts.joined(separator: " · ")
    }

    public var costText: String {
        let range = PieceText.costRange(lowMicros: Int64((estLowUSD * 1_000_000).rounded()), highMicros: Int64((estHighUSD * 1_000_000).rounded()))
        return range.isEmpty ? "" : "Expected cost \(range)"
    }

    public var levelText: String { tier > 0 ? "Level \(tier) of 5" : "" }

    /// "Grade 4 · Some risk".
    public var gradeText: String {
        guard grade > 0 else { return "" }
        return ["Grade \(grade)", RubricText.risk(risk)].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// What raised the grade: "Security 4, Cost 3".
    public var raisedText: String { raised.map { "\($0.name) \($0.score)" }.joined(separator: ", ") }

    /// One plain line for each script that was left out.
    public var problemLines: [String] { problems.map { "“\($0.script)” was left out: \($0.reason)." } }
}

public enum RoutingSimulationRequest {
    /// The body that grades a piece from the facts that are true (every other fact is no) and gives the routing scripts the
    /// files it touches; the daemon derives risk and context.
    public static func body(kind: String, facts: Set<String>, scope: [String] = [], budgetUSD: Double = 0) -> JSON {
        var answers: JSON = [:]
        for f in facts { answers[f] = true }
        var body: JSON = ["kind": kind, "facts": answers]
        if !scope.isEmpty { body["scope"] = scope }
        if budgetUSD > 0 { body["budget_usd"] = budgetUSD }
        return body
    }

    /// The files typed into the tryout, one a line or separated by commas.
    public static func scope(from text: String) -> [String] {
        text.components(separatedBy: CharacterSet(charactersIn: ",\n"))
            .map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}
