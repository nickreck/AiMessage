import Foundation

// The routing editor of Settings: which builder takes which level of piece, how a piece is graded and what
// it is expected to cost (docs/factory.md, GET and POST /v1/work/routing). Pure logic only.

public struct RoutingCandidate: Identifiable, Equatable, Sendable {
    public let uid: Int
    public var model: String
    public var effort: String
    /// Empty: the candidate applies to every kind of piece.
    public var kinds: [String]
    public var id: Int { uid }

    public init(uid: Int, model: String, effort: String = "", kinds: [String] = []) {
        self.uid = uid
        self.model = model
        self.effort = effort
        self.kinds = kinds
    }

    /// "Sonnet 4.5, careful", with "(only for Writing, Checks)" when it is limited to some kinds.
    public var summary: String {
        let base = PieceText.builder(model: model, effort: effort)
        return kinds.isEmpty ? base : base + " (only for " + kinds.map(PieceText.kind).joined(separator: ", ") + ")"
    }
}

/// The five numbers one grade of piece is estimated with.
public struct TokenEstimate: Equatable, Sendable {
    public var input: Double
    public var output: Double
    public var cacheRead: Double
    public var requests: Double

    public init(input: Double, output: Double, cacheRead: Double, requests: Double) {
        self.input = input
        self.output = output
        self.cacheRead = cacheRead
        self.requests = requests
    }
}

public struct RoutingModelInfo: Identifiable, Equatable, Sendable {
    public let model: String
    public let tool: String
    public let installed: Bool
    public let rateLimited: Bool
    public let hasPrice: Bool
    public var id: String { model }

    /// "Sonnet 4.5", with "not installed" or "limit reached" when it cannot run now.
    public var label: String {
        let name = ModelNames.friendly(model)
        if !installed { return name + " (not installed)" }
        return rateLimited ? name + " (limit reached for now)" : name
    }
}

/// Everything the editor changes, as one value that can be compared with what is saved.
public struct RoutingDraft: Equatable, Sendable {
    public static let tiers = [1, 2, 3, 4, 5]
    /// The rubric categories in the order the editor lists them, with their plain names.
    public static let weightKeys: [(key: String, label: String, help: String)] = [
        ("ambiguity", "How unclear it is", "Fully specified or still contested"),
        ("blast_radius", "How much it touches", "One file or the whole system"),
        ("security", "Security exposure", "Nothing sensitive or secrets, permissions and limits"),
        ("external_impact", "Effect outside the code", "Internal only or public contracts, stored data, things that cannot be undone"),
        ("cost", "What it can spend", "Spends nothing or could spend without limit"),
        ("latency", "Effect on speed", "Off the hot path or locks, waits and timing"),
        ("novelty", "How new it is", "Copies a pattern or breaks new ground"),
        ("verifiability", "How hard it is to check", "An existing test proves it or only judgement can"),
    ]

    public var table: [Int: [RoutingCandidate]]
    public var weights: [String: Double]
    public var tokens: [Int: TokenEstimate]
    public var kindScale: [String: Double]
    public var effortScale: [String: Double]
    public var contextScale: [String: Double]
    public var lowFactor: Double
    public var highFactor: Double

    public init(table: [Int: [RoutingCandidate]] = [:], weights: [String: Double] = [:], tokens: [Int: TokenEstimate] = [:],
                kindScale: [String: Double] = [:], effortScale: [String: Double] = [:], contextScale: [String: Double] = [:],
                lowFactor: Double = 0.6, highFactor: Double = 2) {
        self.table = table
        self.weights = weights
        self.tokens = tokens
        self.kindScale = kindScale
        self.effortScale = effortScale
        self.contextScale = contextScale
        self.lowFactor = lowFactor
        self.highFactor = highFactor
    }

    /// Reads a table, weights and estimates as the routing reply (or its `defaults`) carries them.
    public init(table t: JSON, weights w: JSON, estimates e: JSON) {
        var uid = 0
        var table: [Int: [RoutingCandidate]] = [:]
        for tier in Self.tiers {
            table[tier] = t.list(String(tier)).map { c in
                uid += 1
                return RoutingCandidate(uid: uid, model: c.str("model"), effort: c.str("effort"), kinds: c.strings("kinds"))
            }
        }
        var weights: [String: Double] = [:]
        for k in Self.weightKeys { weights[k.key] = w.double(k.key) ?? 0 }
        var tokens: [Int: TokenEstimate] = [:]
        let grade = e.obj("grade")
        for tier in Self.tiers {
            let g = grade.obj(String(tier))
            tokens[tier] = TokenEstimate(input: g.double("input") ?? 0, output: g.double("output") ?? 0,
                                         cacheRead: g.double("cache_read") ?? 0, requests: g.double("requests") ?? 0)
        }
        func scales(_ key: String) -> [String: Double] {
            var out: [String: Double] = [:]
            for (k, v) in e.obj(key) { if let n = v as? NSNumber { out[k] = n.doubleValue } }
            return out
        }
        self.init(table: table, weights: weights, tokens: tokens, kindScale: scales("kind_scale"), effortScale: scales("effort_scale"),
                  contextScale: scales("context_scale"), lowFactor: e.double("low_factor") ?? 0.6, highFactor: e.double("high_factor") ?? 2)
    }

    // MARK: To the API

    public var tableJSON: JSON {
        var out: JSON = [:]
        for tier in Self.tiers {
            out[String(tier)] = (table[tier] ?? []).map { c -> JSON in
                var o: JSON = ["model": c.model]
                if !c.effort.isEmpty { o["effort"] = c.effort }
                if !c.kinds.isEmpty { o["kinds"] = c.kinds }
                return o
            }
        }
        return out
    }

    public var weightsJSON: JSON {
        var out: JSON = [:]
        for k in Self.weightKeys { out[k.key] = weights[k.key] ?? 0 }
        return out
    }

    public var estimatesJSON: JSON {
        var grade: JSON = [:]
        for tier in Self.tiers {
            let t = tokens[tier] ?? TokenEstimate(input: 0, output: 0, cacheRead: 0, requests: 0)
            grade[String(tier)] = ["input": Int64(t.input.rounded()), "output": Int64(t.output.rounded()),
                                   "cache_read": Int64(t.cacheRead.rounded()), "requests": Int64(t.requests.rounded())] as JSON
        }
        return ["grade": grade, "kind_scale": kindScale, "effort_scale": effortScale, "context_scale": contextScale,
                "low_factor": lowFactor, "high_factor": highFactor]
    }

    // MARK: Checks

    /// Problems found before sending, in plain words; the daemon checks the rest and lists every problem.
    public var problems: [String] {
        var out: [String] = []
        for tier in Self.tiers where (table[tier] ?? []).isEmpty {
            out.append("Level \(tier) needs at least one builder.")
        }
        for tier in Self.tiers { for c in table[tier] ?? [] where c.model.trimmingCharacters(in: .whitespaces).isEmpty {
            out.append("A builder at level \(tier) has no model."); break
        } }
        if weights.values.contains(where: { $0 < 0 }) { out.append("Weights cannot be negative.") }
        if weights.values.allSatisfy({ $0 <= 0 }) { out.append("At least one weight must be above zero.") }
        if lowFactor <= 0 || highFactor < lowFactor { out.append("The cost range needs a low factor above zero and a high factor at least as large.") }
        return out
    }

    /// The share of the grade each weight carries, as whole percents, for display next to a weight.
    public func weightShare(_ key: String) -> Int {
        let total = weights.values.filter { $0 > 0 }.reduce(0, +)
        guard total > 0, let w = weights[key], w > 0 else { return 0 }
        return Int((w / total * 100).rounded())
    }

    // MARK: Editing

    /// A fresh unique id for a candidate added by hand.
    public var nextUID: Int { (table.values.flatMap { $0 }.map(\.uid).max() ?? 0) + 1 }

    public mutating func add(tier: Int, model: String, effort: String = "") {
        let c = RoutingCandidate(uid: nextUID, model: model, effort: effort)
        table[tier, default: []].append(c)
    }

    public mutating func remove(tier: Int, uid: Int) { table[tier]?.removeAll { $0.uid == uid } }

    /// Moves a candidate one place earlier (`-1`) or later (`1`); ties in cost go to the earlier one.
    public mutating func move(tier: Int, uid: Int, by delta: Int) {
        guard var list = table[tier], let i = list.firstIndex(where: { $0.uid == uid }) else { return }
        let j = i + delta
        guard list.indices.contains(j) else { return }
        list.swapAt(i, j)
        table[tier] = list
    }

    /// Which parts differ from `other`: "table", "weights" and "estimates". Candidate ids are not compared.
    public func changedParts(from other: RoutingDraft) -> [String] {
        var out: [String] = []
        if !NSDictionary(dictionary: tableJSON).isEqual(to: other.tableJSON) { out.append("table") }
        if weights != other.weights { out.append("weights") }
        if !NSDictionary(dictionary: estimatesJSON).isEqual(to: other.estimatesJSON) { out.append("estimates") }
        return out
    }

    /// The body of POST /v1/work/routing for what changed against `saved`; nil when nothing did.
    public func saveBody(against saved: RoutingDraft) -> JSON? {
        let parts = changedParts(from: saved)
        guard !parts.isEmpty else { return nil }
        var body: JSON = [:]
        if parts.contains("table") { body["table"] = tableJSON }
        if parts.contains("weights") { body["weights"] = weightsJSON }
        if parts.contains("estimates") { body["estimates"] = estimatesJSON }
        return body
    }
}

/// GET and POST /v1/work/routing.
public struct RoutingConfig: Equatable, Sendable {
    public let current: RoutingDraft
    public let defaults: RoutingDraft
    public let customized: Bool
    public let models: [RoutingModelInfo]
    public let kinds: [String]
    public let risks: [String]
    public let contexts: [String]
    public let efforts: [String]

    public init(_ j: JSON) {
        current = RoutingDraft(table: j.obj("table"), weights: j.obj("weights"), estimates: j.obj("estimates"))
        let d = j.obj("defaults")
        defaults = RoutingDraft(table: d.obj("table"), weights: d.obj("weights"), estimates: d.obj("estimates"))
        let c = j.obj("customized")
        customized = c.bool("table") || c.bool("weights") || c.bool("estimates") || c.bool("sensitive_paths")
        models = j.list("models").map {
            RoutingModelInfo(model: $0.str("model"), tool: $0.str("tool"), installed: $0.bool("installed"),
                             rateLimited: $0.bool("rate_limited"), hasPrice: ($0.double("input_per_mtok") ?? 0) > 0)
        }.filter { !$0.model.isEmpty }
        func values(_ key: String, _ fallback: [String]) -> [String] { j.strings(key).isEmpty ? fallback : j.strings(key) }
        kinds = values("kinds", ["ui", "backend", "refactor", "test", "docs", "investigation", "infra", "other"])
        risks = values("risks", ["low", "medium", "high"])
        contexts = values("contexts", ["small", "medium", "large"])
        efforts = values("efforts", ["low", "medium", "high", "xhigh", "max"])
    }

    /// The models a candidate can pick, plus the one it already names when that is not in the list.
    public func modelChoices(including current: String) -> [RoutingModelInfo] {
        guard !current.isEmpty, !models.contains(where: { $0.model == current }) else { return models }
        return [RoutingModelInfo(model: current, tool: "", installed: true, rateLimited: false, hasPrice: false)] + models
    }
}

// MARK: Simulation

public struct RoutingSimulation: Equatable, Sendable {
    public struct Candidate: Identifiable, Equatable, Sendable {
        public let model: String
        public let effort: String
        public let eligible: Bool
        public let rejected: String
        public let chosen: Bool
        public var id: String { model + "/" + effort }
        public var text: String {
            let name = PieceText.builder(model: model, effort: effort)
            if chosen { return name + ": chosen" }
            return eligible ? name + ": could do it, but costs more" : name + ": " + (rejected.isEmpty ? "cannot run now" : rejected)
        }
    }

    public let blocked: Bool
    public let model: String
    public let effort: String
    public let tier: Int
    public let tierSteps: [String]
    public let reason: String
    public let estLowUSD: Double
    public let estHighUSD: Double
    public let candidates: [Candidate]

    public init(_ j: JSON) {
        blocked = j.str("status") == "blocked" || j.str("model").isEmpty
        model = j.str("model")
        effort = j.str("effort")
        tier = Int(j.int("tier") ?? 0)
        tierSteps = j.strings("tier_steps")
        reason = j.str("reason")
        estLowUSD = j.double("est_low_usd") ?? 0
        estHighUSD = j.double("est_high_usd") ?? 0
        candidates = j.list("candidates").map {
            Candidate(model: $0.str("model"), effort: $0.str("effort"), eligible: $0.bool("eligible"),
                      rejected: $0.str("rejected"), chosen: $0.bool("chosen"))
        }
    }

    /// "Sonnet 4.5, careful would build it", or "Nobody could build it right now".
    public var headline: String {
        blocked ? "No builder could take it right now" : PieceText.builder(model: model, effort: effort) + " would build it"
    }

    public var costText: String {
        let range = PieceText.costRange(lowMicros: Int64((estLowUSD * 1_000_000).rounded()), highMicros: Int64((estHighUSD * 1_000_000).rounded()))
        return range.isEmpty ? "" : "Expected cost \(range)"
    }

    public var levelText: String { tier > 0 ? "Level \(tier) of 5" : "" }
}

public enum RoutingSimulationRequest {
    /// The body of POST /v1/work/routing/simulate. `grade` is 1 to 5, `budgetUSD` 0 for no limit.
    public static func body(kind: String, grade: Int, risk: String, context: String, budgetUSD: Double = 0) -> JSON {
        var body: JSON = ["kind": kind, "grade": min(max(grade, 1), 5), "risk": risk, "context": context]
        if budgetUSD > 0 { body["budget_usd"] = budgetUSD }
        return body
    }

    public static func contextText(_ raw: String) -> String {
        switch raw {
        case "small": return "A little to read"
        case "medium": return "A fair amount to read"
        case "large": return "A lot to read"
        default: return raw
        }
    }

    public static func riskText(_ raw: String) -> String {
        switch raw {
        case "low": return "Low risk"
        case "medium": return "Some risk"
        case "high": return "High risk"
        default: return raw
        }
    }
}
