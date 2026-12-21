import Foundation

// How a piece was graded, in the owner's words (docs/factory.md, "The grade of a task"). One place holds
// the plain names of the eight categories so the pieces board and the Routing settings say the same thing.
// Pure logic only; every field is read tolerantly, so a graph from before the fact rubric still reads.

public enum RubricText {
    /// The categories in grading order, with a short plain name and one line on what a high score means.
    public static let categories: [(id: String, name: String, help: String)] = [
        ("ambiguity", "How unclear", "Fully specified or still contested"),
        ("blast_radius", "How much it touches", "One file or the whole system"),
        ("security", "Security", "Nothing sensitive or secrets, permissions and limits"),
        ("external_impact", "Outside effects", "Internal only or public contracts, stored data, things that cannot be undone"),
        ("cost", "Cost", "Spends nothing or could spend without limit"),
        ("latency", "Speed", "Off the hot path or locks, waits and timing"),
        ("novelty", "How new", "Copies a pattern or breaks new ground"),
        ("verifiability", "How hard to check", "An existing test proves it or only judgement can"),
    ]

    public static func category(_ id: String) -> String {
        categories.first { $0.id == id }?.name ?? sentence(id)
    }

    /// "handles_untrusted_input" reads "Handles untrusted input".
    public static func sentence(_ id: String) -> String {
        let words = id.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    /// Who set a true fact, in plain words.
    public static func setBy(_ raw: String) -> String { raw == "code" ? "Set by the app" : "Set by the master" }

    public static func risk(_ raw: String) -> String {
        switch raw {
        case "low": return "Low risk"
        case "medium": return "Some risk"
        case "high": return "High risk"
        default: return ""
        }
    }

    /// The glob to fact map of the sensitive paths as an ordered list.
    public static func sensitive(_ j: JSON) -> [(path: String, fact: String)] {
        j.compactMap { k, v in (v as? String).map { (k, $0) } }.sorted { $0.path < $1.path }
    }
}

/// The facts of a grading rubric (`grading_rubric` of GET /v1/work/routing), for the lists that let you pick one.
public enum GradingFacts {
    /// Every fact as (id, question, category label), in category order.
    public static func list(_ rubric: JSON) -> [(id: String, question: String, category: String)] {
        rubric.list("categories").flatMap { c in
            c.list("facts").map { ($0.str("id"), $0.str("question"), c.str("label")) }
        }
    }
}

/// One category of a grade: its score and the facts behind it.
public struct CategoryScore: Identifiable, Equatable, Sendable {
    public let id: String
    public let score: Int
    public let yes: [String]
    public let code: [String]

    public init(_ j: JSON) {
        id = j.str("id")
        score = Int(j.int("score") ?? 1)
        yes = j.strings("yes")
        code = j.strings("code")
    }

    public var name: String { RubricText.category(id) }
}

/// One fact that is true for a piece, and who said so.
public struct GradeFact: Identifiable, Equatable, Sendable {
    public let id: String
    public let category: String
    public let level: Int
    public let setBy: String
    public let evidence: String
    public let reason: String

    public init(_ j: JSON) {
        id = j.str("id")
        category = j.str("category")
        level = Int(j.int("level") ?? 0)
        setBy = j.str("set_by")
        evidence = j.str("evidence")
        reason = j.str("reason")
    }

    public var text: String { RubricText.sentence(id) }
    public var byCode: Bool { setBy == "code" }
    /// What the fact rests on: the planner's evidence, or the app's reason.
    public var because: String { byCode ? reason : evidence }
}

/// How a piece's grade was reached (`grade_detail`). Empty for a graph from before the fact rubric.
public struct GradeBreakdown: Equatable, Sendable {
    public let categories: [CategoryScore]
    public let facts: [GradeFact]
    public let floor: Int
    public let final: Int
    public let risk: String
    public let context: String

    public init(_ j: JSON) {
        categories = j.list("categories").map(CategoryScore.init).filter { !$0.id.isEmpty }
        facts = j.list("facts").map(GradeFact.init).filter { !$0.id.isEmpty }
        floor = Int(j.int("floor") ?? 0)
        final = Int(j.int("final") ?? 0)
        risk = j.str("risk")
        context = j.str("context")
    }

    /// False for an old graph: it shows its grade and nothing more.
    public var hasCategories: Bool { !categories.isEmpty }
    public var riskText: String { RubricText.risk(risk) }

    /// Said only when the floor is what set the grade.
    public var floorText: String { floor > 0 && floor == final ? "The grade is at least \(floor) because of security or outside effects." : "" }

    public func facts(in category: String) -> [GradeFact] { facts.filter { $0.category == category } }
}
