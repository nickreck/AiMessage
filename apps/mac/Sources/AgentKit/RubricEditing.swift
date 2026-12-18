import Foundation

// The rubrics of Settings, edited as drafts (docs/factory.md, "Rubrics are settings"): the grading rubric, the
// review checks and the questions to the planner. Each draft reads the JSON of GET /v1/work/routing, produces
// the JSON of POST /v1/work/routing, and checks itself in plain words before the daemon does. Pure logic only.

public enum RubricEditing {
    /// Moves the element with `uid` one place (-1 earlier, 1 later); a move off the end does nothing.
    public static func move<T: Identifiable>(_ list: inout [T], uid: T.ID, by delta: Int) {
        guard let i = list.firstIndex(where: { $0.id == uid }) else { return }
        let j = i + delta
        guard list.indices.contains(j) else { return }
        list.swapAt(i, j)
    }

    /// An id the daemon accepts (lowercase letters, digits, underscores) made from words, unique against `taken`.
    public static func identifier(from text: String, fallback: String, taken: Set<String>) -> String {
        var out = ""
        for ch in text.lowercased() {
            if ch.isASCII && (ch.isLetter || ch.isNumber) { out.append(ch) } else if !out.isEmpty && out.last != "_" { out.append("_") }
        }
        while out.hasSuffix("_") { out.removeLast() }
        if out.isEmpty || out.first!.isNumber { out = fallback + (out.isEmpty ? "" : "_" + out) }
        out = String(out.prefix(40))
        while out.hasSuffix("_") { out.removeLast() }
        guard taken.contains(out) else { return out }
        var n = 2
        while taken.contains("\(out)_\(n)") { n += 1 }
        return "\(out)_\(n)"
    }

    /// The decision kinds a question may force, in plain words.
    public static func decisionClass(_ raw: String) -> String {
        switch raw {
        case "approach": return "A choice of approach"
        case "assumption": return "An assumption"
        case "handoff": return "Handing over the plan"
        case "plan_revision": return "A change to the plan"
        case "scope": return "A change to what was asked"
        case "risky": return "Something risky"
        default: return RubricText.sentence(raw)
        }
    }
}

// MARK: Grading

public struct GradingFactRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var id: Int { uid }
    /// The fact's id in the rubric.
    public var key: String
    public var question: String
    public var level: Int
}

public struct GradingCategoryRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var key: String
    public var label: String
    public var description: String
    public var weight: Double
    public var facts: [GradingFactRow]
    public var id: Int { uid }
}

public struct GradingFloorRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var category: String
    public var atLeast: Int
    public var grade: Int
    public var id: Int { uid }
}

public struct GradingRuleRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var category: String
    public var atLeast: Int
    public var id: Int { uid }
}

/// The settings of the facts the app sets itself: which fact each sets (empty is off) and when.
public struct GradingCodeFacts: Equatable, Sendable {
    public var severalFiles = ""
    public var sharedCode = ""
    public var spansLayers = ""
    public var crossCutting = ""
    public var sharedDependents = 3
    public var layerAreas = 3
    public var crossCuttingAreas = 5
}

public struct GradingDraft: Equatable, Sendable {
    public var categories: [GradingCategoryRow] = []
    public var floors: [GradingFloorRow] = []
    public var riskHigh: [GradingRuleRow] = []
    public var riskMedium: [GradingRuleRow] = []
    public var contextLarge: [GradingRuleRow] = []
    public var contextMedium: [GradingRuleRow] = []
    public var largeScopeOver = 0
    public var mediumScopeOver = 0
    public var codeFacts = GradingCodeFacts()
    private var counter = 0

    /// Equal when they say the same thing; the counter that numbers new rows is not part of what was edited.
    public static func == (a: GradingDraft, b: GradingDraft) -> Bool {
        a.categories == b.categories && a.floors == b.floors && a.riskHigh == b.riskHigh && a.riskMedium == b.riskMedium
            && a.contextLarge == b.contextLarge && a.contextMedium == b.contextMedium && a.largeScopeOver == b.largeScopeOver
            && a.mediumScopeOver == b.mediumScopeOver && a.codeFacts == b.codeFacts
    }

    public init() {}

    public init(_ j: JSON) {
        func rules(_ list: [JSON]) -> [GradingRuleRow] {
            list.map { GradingRuleRow(uid: 0, category: $0.str("category"), atLeast: Int($0.int("at_least") ?? 1)) }
        }
        var uid = 0
        func next() -> Int { uid += 1; return uid }
        categories = j.list("categories").map { c in
            GradingCategoryRow(uid: next(), key: c.str("id"), label: c.str("label"), description: c.str("description"), weight: c.double("weight") ?? 0,
                               facts: c.list("facts").map { GradingFactRow(uid: next(), key: $0.str("id"), question: $0.str("question"), level: Int($0.int("level") ?? 2)) })
        }
        floors = j.list("floors").map { GradingFloorRow(uid: next(), category: $0.str("category"), atLeast: Int($0.int("at_least") ?? 1), grade: Int($0.int("grade") ?? 2)) }
        func numbered(_ list: [GradingRuleRow]) -> [GradingRuleRow] { list.map { GradingRuleRow(uid: next(), category: $0.category, atLeast: $0.atLeast) } }
        let risk = j.obj("risk")
        riskHigh = numbered(rules(risk.list("high")))
        riskMedium = numbered(rules(risk.list("medium")))
        let ctx = j.obj("context")
        contextLarge = numbered(rules(ctx.obj("large").list("rules")))
        contextMedium = numbered(rules(ctx.obj("medium").list("rules")))
        largeScopeOver = Int(ctx.obj("large").int("scope_entries_over") ?? 0)
        mediumScopeOver = Int(ctx.obj("medium").int("scope_entries_over") ?? 0)
        let cf = j.obj("code_facts")
        codeFacts = GradingCodeFacts(severalFiles: cf.str("several_files"), sharedCode: cf.str("touches_shared_code"), spansLayers: cf.str("spans_layers"),
                                     crossCutting: cf.str("cross_cutting"), sharedDependents: Int(cf.int("shared_code_dependents") ?? 3),
                                     layerAreas: Int(cf.int("layer_areas") ?? 3), crossCuttingAreas: Int(cf.int("cross_cutting_areas") ?? 5))
        counter = uid
    }

    public mutating func nextUID() -> Int { counter += 1; return counter + 10_000 }

    // MARK: Reading

    public var categoryKeys: [String] { categories.map(\.key) }
    public var factKeys: [String] { categories.flatMap { $0.facts.map(\.key) } }

    /// The facts as (id, question) in category order, for the pickers that name a fact.
    public var facts: [(id: String, question: String, category: String)] {
        categories.flatMap { c in c.facts.map { ($0.key, $0.question, c.label) } }
    }

    public func categoryLabel(_ key: String) -> String {
        categories.first { $0.key == key }?.label ?? RubricText.category(key)
    }

    public func weightShare(_ uid: Int) -> Int {
        let total = categories.reduce(0) { $0 + max($1.weight, 0) }
        guard total > 0, let c = categories.first(where: { $0.uid == uid }) else { return 0 }
        return Int((max(c.weight, 0) / total * 100).rounded())
    }

    // MARK: Editing

    public mutating func addCategory() {
        let label = "New category"
        let key = RubricEditing.identifier(from: "category", fallback: "category", taken: Set(categoryKeys))
        categories.append(GradingCategoryRow(uid: nextUID(), key: key, label: label, description: "", weight: 0.1, facts: []))
    }

    /// Takes a category out with the floors and rules that named it, so the rest still stands.
    public mutating func removeCategory(uid: Int) {
        guard let c = categories.first(where: { $0.uid == uid }) else { return }
        let gone = Set(c.facts.map(\.key))
        categories.removeAll { $0.uid == uid }
        floors.removeAll { $0.category == c.key }
        for path in [\GradingDraft.riskHigh, \.riskMedium, \.contextLarge, \.contextMedium] { self[keyPath: path].removeAll { $0.category == c.key } }
        clearCodeFacts(gone)
    }

    public mutating func addFact(to categoryUID: Int) {
        guard let i = categories.firstIndex(where: { $0.uid == categoryUID }) else { return }
        let key = RubricEditing.identifier(from: "fact", fallback: "fact", taken: Set(factKeys))
        categories[i].facts.append(GradingFactRow(uid: nextUID(), key: key, question: "", level: 3))
    }

    public mutating func removeFact(uid: Int) {
        for i in categories.indices {
            if let f = categories[i].facts.first(where: { $0.uid == uid }) {
                categories[i].facts.removeAll { $0.uid == uid }
                clearCodeFacts([f.key])
            }
        }
    }

    public mutating func moveFact(uid: Int, by delta: Int) {
        for i in categories.indices where categories[i].facts.contains(where: { $0.uid == uid }) {
            RubricEditing.move(&categories[i].facts, uid: uid, by: delta)
        }
    }

    public mutating func moveCategory(uid: Int, by delta: Int) { RubricEditing.move(&categories, uid: uid, by: delta) }

    /// A new fact has the id "fact"; once its question is written the id follows it, as long as nothing else uses it.
    public mutating func nameFact(uid: Int) {
        for i in categories.indices {
            guard let j = categories[i].facts.firstIndex(where: { $0.uid == uid }) else { continue }
            let f = categories[i].facts[j]
            guard f.key == "fact" || f.key.hasPrefix("fact_"), !f.question.isEmpty else { return }
            let taken = Set(factKeys).subtracting([f.key])
            categories[i].facts[j].key = RubricEditing.identifier(from: f.question.split(separator: " ").prefix(6).joined(separator: " "), fallback: "fact", taken: taken)
        }
    }

    public mutating func nameCategory(uid: Int) {
        guard let i = categories.firstIndex(where: { $0.uid == uid }) else { return }
        let c = categories[i]
        guard c.key == "category" || c.key.hasPrefix("category_"), !c.label.isEmpty, c.label != "New category" else { return }
        let taken = Set(categoryKeys).subtracting([c.key])
        let key = RubricEditing.identifier(from: c.label, fallback: "category", taken: taken)
        for j in floors.indices where floors[j].category == c.key { floors[j].category = key }
        for path in [\GradingDraft.riskHigh, \.riskMedium, \.contextLarge, \.contextMedium] {
            for j in self[keyPath: path].indices where self[keyPath: path][j].category == c.key { self[keyPath: path][j].category = key }
        }
        categories[i].key = key
    }

    /// Gives every new category and fact an id that follows its words; called before saving.
    public mutating func finalizeIDs() {
        for c in categories { nameCategory(uid: c.uid) }
        for c in categories { for f in c.facts { nameFact(uid: f.uid) } }
    }

    private mutating func clearCodeFacts(_ gone: Set<String>) {
        for path in [\GradingCodeFacts.severalFiles, \.sharedCode, \.spansLayers, \.crossCutting] where gone.contains(codeFacts[keyPath: path]) {
            codeFacts[keyPath: path] = ""
        }
    }

    public mutating func addFloor() {
        floors.append(GradingFloorRow(uid: nextUID(), category: categories.first?.key ?? "", atLeast: 4, grade: 3))
    }

    public mutating func addRule(_ path: WritableKeyPath<GradingDraft, [GradingRuleRow]>) {
        let uid = nextUID()
        self[keyPath: path].append(GradingRuleRow(uid: uid, category: categories.first?.key ?? "", atLeast: 3))
    }

    // MARK: Checking and saving

    /// What is wrong, in words. Empty when the rubric can be saved.
    public var problems: [String] {
        var out: [String] = []
        if categories.isEmpty { return ["Add at least one category."] }
        let keys = Set(categoryKeys)
        if categories.reduce(0, { $0 + max($1.weight, 0) }) <= 0 { out.append("At least one category needs a weight above 0.") }
        if categories.contains(where: { $0.weight < 0 }) { out.append("A weight cannot be negative.") }
        var seenFact = Set<String>()
        for c in categories {
            let name = c.label.isEmpty ? "A category" : c.label
            if c.label.trimmingCharacters(in: .whitespaces).isEmpty { out.append("Give every category a name.") }
            if c.facts.isEmpty { out.append("\(name) needs at least one fact.") }
            for f in c.facts {
                if f.question.trimmingCharacters(in: .whitespaces).isEmpty { out.append("\(name): a fact has no question.") }
                if !(2...5).contains(f.level) { out.append("\(name): a level must be from 2 to 5.") }
                if !seenFact.insert(f.key).inserted { out.append("Two facts share the id \(f.key).") }
            }
        }
        for f in floors {
            if !keys.contains(f.category) { out.append("A minimum grade names a category that is gone.") }
            if !(1...5).contains(f.atLeast) || !(2...5).contains(f.grade) { out.append("A minimum grade needs a score from 1 to 5 and a grade from 2 to 5.") }
        }
        for rule in riskHigh + riskMedium + contextLarge + contextMedium {
            if !keys.contains(rule.category) { out.append("A risk or size rule names a category that is gone.") }
            if !(1...5).contains(rule.atLeast) { out.append("A rule needs a score from 1 to 5.") }
        }
        let facts = Set(factKeys)
        let named = [codeFacts.severalFiles, codeFacts.sharedCode, codeFacts.spansLayers, codeFacts.crossCutting].filter { !$0.isEmpty }
        if named.contains(where: { !facts.contains($0) }) { out.append("A fact the app sets itself names a fact that is gone.") }
        for n in [codeFacts.sharedDependents, codeFacts.layerAreas, codeFacts.crossCuttingAreas] where !(1...100).contains(n) {
            out.append("The numbers for facts the app sets itself must be from 1 to 100.")
            break
        }
        var seen = Set<String>()
        return out.filter { seen.insert($0).inserted }
    }

    public var json: JSON {
        func rule(_ r: GradingRuleRow) -> JSON { ["category": r.category, "at_least": r.atLeast] }
        let cats: [JSON] = categories.map { c in
            ["id": c.key, "label": c.label, "description": c.description, "weight": c.weight,
             "facts": c.facts.map { ["id": $0.key, "question": $0.question, "level": $0.level] as JSON }]
        }
        return [
            "categories": cats,
            "floors": floors.map { ["category": $0.category, "at_least": $0.atLeast, "grade": $0.grade] as JSON },
            "risk": ["high": riskHigh.map(rule), "medium": riskMedium.map(rule)] as JSON,
            "context": ["large": ["rules": contextLarge.map(rule), "scope_entries_over": largeScopeOver] as JSON,
                        "medium": ["rules": contextMedium.map(rule), "scope_entries_over": mediumScopeOver] as JSON] as JSON,
            "code_facts": ["several_files": codeFacts.severalFiles, "touches_shared_code": codeFacts.sharedCode, "spans_layers": codeFacts.spansLayers,
                           "cross_cutting": codeFacts.crossCutting, "shared_code_dependents": codeFacts.sharedDependents,
                           "layer_areas": codeFacts.layerAreas, "cross_cutting_areas": codeFacts.crossCuttingAreas] as JSON,
        ]
    }
}

// MARK: Review checks

public struct ReviewCheckRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var key: String
    public var question: String
    public var required: Bool
    /// The category the check depends on; empty for a check that always applies.
    public var whenCategory: String
    public var whenLevel: Int
    public var id: Int { uid }

    /// "security >= 3" as the daemon writes it, or empty.
    public var whenText: String { whenCategory.isEmpty ? "" : "\(whenCategory) >= \(whenLevel)" }
}

public struct ReviewDraft: Equatable, Sendable {
    public var checks: [ReviewCheckRow] = []
    private var counter = 0

    public static func == (a: ReviewDraft, b: ReviewDraft) -> Bool { a.checks == b.checks }

    public init() {}

    public init(_ items: [JSON]) {
        checks = items.enumerated().map { i, j in
            let parts = j.str("when").components(separatedBy: ">=").map { $0.trimmingCharacters(in: .whitespaces) }
            let split = parts.count == 2 ? (parts[0], Int(parts[1]) ?? 3) : ("", 3)
            return ReviewCheckRow(uid: i + 1, key: j.str("id"), question: j.str("question"), required: j.bool("required"), whenCategory: split.0, whenLevel: split.1)
        }
        counter = checks.count
    }

    public mutating func add() {
        counter += 1
        let key = RubricEditing.identifier(from: "check", fallback: "check", taken: Set(checks.map(\.key)))
        checks.append(ReviewCheckRow(uid: counter + 10_000, key: key, question: "", required: false, whenCategory: "", whenLevel: 3))
    }

    public mutating func remove(uid: Int) { checks.removeAll { $0.uid == uid } }
    public mutating func move(uid: Int, by delta: Int) { RubricEditing.move(&checks, uid: uid, by: delta) }

    /// A new check's id follows its question once that is written.
    public mutating func name(uid: Int) {
        guard let i = checks.firstIndex(where: { $0.uid == uid }), checks[i].key == "check" || checks[i].key.hasPrefix("check_"), !checks[i].question.isEmpty else { return }
        let taken = Set(checks.map(\.key)).subtracting([checks[i].key])
        checks[i].key = RubricEditing.identifier(from: checks[i].question.split(separator: " ").prefix(6).joined(separator: " "), fallback: "check", taken: taken)
    }

    public mutating func finalizeIDs() { for c in checks { name(uid: c.uid) } }

    public func problems(categories: [String]) -> [String] {
        var out: [String] = []
        if checks.isEmpty { return ["Keep at least one check."] }
        if checks.contains(where: { $0.question.trimmingCharacters(in: .whitespaces).isEmpty }) { out.append("Every check needs a question.") }
        if Set(checks.map(\.key)).count != checks.count { out.append("Two checks share the same id.") }
        for c in checks where !c.whenCategory.isEmpty {
            if !categories.contains(c.whenCategory) { out.append("A check depends on a category that is gone.") }
            if !(1...5).contains(c.whenLevel) { out.append("A check's score must be from 1 to 5.") }
        }
        var seen = Set<String>()
        return out.filter { seen.insert($0).inserted }
    }

    public var json: [JSON] {
        checks.map { c in
            var j: JSON = ["id": c.key, "question": c.question, "required": c.required]
            if !c.whenText.isEmpty { j["when"] = c.whenText }
            return j
        }
    }
}

// MARK: Questions to the planner

public struct QuestionFactRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var key: String
    public var question: String
    /// The decision kind a true answer forces; empty forces none.
    public var forcesClass: String
    public var important: Bool
    public var id: Int { uid }
}

public struct QuestionRuleRow: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var fact: String
    public var decisionClass: String
    public var id: Int { uid }
}

public struct QuestionDraft: Equatable, Sendable {
    public var facts: [QuestionFactRow] = []
    public var defaultClass = "approach"
    public var byFact: [QuestionRuleRow] = []
    private var counter = 0

    public static func == (a: QuestionDraft, b: QuestionDraft) -> Bool {
        a.facts == b.facts && a.defaultClass == b.defaultClass && a.byFact == b.byFact
    }

    public init() {}

    public init(_ j: JSON) {
        facts = j.list("facts").enumerated().map { i, f in
            QuestionFactRow(uid: i + 1, key: f.str("id"), question: f.str("question"), forcesClass: f.str("forces_class"), important: f.bool("important"))
        }
        let rule = j.obj("none_rule")
        defaultClass = rule.str("default_class").isEmpty ? "approach" : rule.str("default_class")
        byFact = rule.list("by_fact").enumerated().map { QuestionRuleRow(uid: 500 + $0, fact: $1.str("fact"), decisionClass: $1.str("class")) }
        counter = facts.count + byFact.count
    }

    public mutating func addFact() {
        counter += 1
        let key = RubricEditing.identifier(from: "question", fallback: "question", taken: Set(facts.map(\.key)))
        facts.append(QuestionFactRow(uid: counter + 10_000, key: key, question: "", forcesClass: "", important: false))
    }

    public mutating func removeFact(uid: Int) {
        guard let f = facts.first(where: { $0.uid == uid }) else { return }
        facts.removeAll { $0.uid == uid }
        byFact.removeAll { $0.fact == f.key }
    }

    public mutating func moveFact(uid: Int, by delta: Int) { RubricEditing.move(&facts, uid: uid, by: delta) }

    public mutating func nameFact(uid: Int) {
        guard let i = facts.firstIndex(where: { $0.uid == uid }), facts[i].key == "question" || facts[i].key.hasPrefix("question_"), !facts[i].question.isEmpty else { return }
        let old = facts[i].key
        let taken = Set(facts.map(\.key)).subtracting([old])
        let key = RubricEditing.identifier(from: facts[i].question.split(separator: " ").prefix(6).joined(separator: " "), fallback: "question", taken: taken)
        for j in byFact.indices where byFact[j].fact == old { byFact[j].fact = key }
        facts[i].key = key
    }

    public mutating func finalizeIDs() { for f in facts { nameFact(uid: f.uid) } }

    public mutating func addRule() {
        counter += 1
        byFact.append(QuestionRuleRow(uid: counter + 20_000, fact: facts.first?.key ?? "", decisionClass: defaultClass))
    }

    public func problems(classes: [String]) -> [String] {
        var out: [String] = []
        if facts.isEmpty { return ["Keep at least one question."] }
        if facts.contains(where: { $0.question.trimmingCharacters(in: .whitespaces).isEmpty }) { out.append("Every question needs its words.") }
        if Set(facts.map(\.key)).count != facts.count { out.append("Two questions share the same id.") }
        if !classes.isEmpty {
            if facts.contains(where: { !$0.forcesClass.isEmpty && !classes.contains($0.forcesClass) }) { out.append("A question forces a kind of decision that does not exist.") }
            if !classes.contains(defaultClass) { out.append("Pick a kind of decision for plain lookups.") }
        }
        let keys = Set(facts.map(\.key))
        if byFact.contains(where: { !keys.contains($0.fact) }) { out.append("A lookup rule names a question that is gone.") }
        var seen = Set<String>()
        return out.filter { seen.insert($0).inserted }
    }

    public var json: JSON {
        let rows: [JSON] = facts.map { f in
            var j: JSON = ["id": f.key, "question": f.question, "important": f.important]
            if !f.forcesClass.isEmpty { j["forces_class"] = f.forcesClass }
            return j
        }
        return ["facts": rows, "none_rule": ["default_class": defaultClass, "by_fact": byFact.map { ["fact": $0.fact, "class": $0.decisionClass] as JSON }] as JSON]
    }
}

/// The rubrics of GET /v1/work/routing as drafts, with what each has in force and as shipped.
public struct RubricConfig: Equatable, Sendable {
    public let grading: GradingDraft
    public let gradingDefault: GradingDraft
    public let review: ReviewDraft
    public let reviewDefault: ReviewDraft
    public let questions: QuestionDraft
    public let questionsDefault: QuestionDraft
    public let decisionClasses: [String]
    public let gradingCustomized: Bool
    public let reviewCustomized: Bool
    public let questionsCustomized: Bool

    public init(_ j: JSON) {
        grading = GradingDraft(j.obj("grading_rubric"))
        gradingDefault = GradingDraft(j.obj("grading_rubric_default"))
        review = ReviewDraft(j.list("review_rubric"))
        reviewDefault = ReviewDraft(j.list("review_rubric_default"))
        questions = QuestionDraft(j.obj("question_rubric"))
        questionsDefault = QuestionDraft(j.obj("question_rubric_default"))
        let classes = j.strings("decision_classes")
        decisionClasses = classes.isEmpty ? AutonomyExamples.classes : classes
        let c = j.obj("customized")
        gradingCustomized = c.bool("grading_rubric")
        reviewCustomized = c.bool("review_rubric")
        questionsCustomized = c.bool("question_rubric")
    }

    /// The problems the daemon lists in a 400, which joins them with "; ".
    public static func daemonProblems(_ message: String) -> [String] {
        message.components(separatedBy: "; ").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}
