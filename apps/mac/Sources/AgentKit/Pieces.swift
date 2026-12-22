import Foundation

// The pieces board of a request: the plan graph in the owner's words. Pure logic only (docs/factory.md has
// every shape); the views are in Sources/Guild. Every field is read tolerantly, so a daemon that sends
// less (or more) than documented still gives a board, never a crash.

// MARK: Wording

public enum PieceText {
    /// "building" reads "Building", "planned" with two others to wait for "Waiting on 2 pieces".
    public static func status(_ raw: String, waitingOn: [String] = []) -> String {
        switch raw {
        case "planned":
            switch waitingOn.count {
            case 0: return "Waiting on others"
            case 1: return "Waiting on 1 piece"
            default: return "Waiting on \(waitingOn.count) pieces"
            }
        case "ready": return "Ready to build"
        case "building": return "Building"
        case "reviewing": return "Being reviewed"
        case "verifying": return "Master is deciding"
        case "merged": return "Merged"
        case "blocked": return "Blocked"
        case "failed": return "Failed"
        case "skipped": return "Skipped"
        case "": return "Waiting on others"
        default:
            let words = raw.replacingOccurrences(of: "_", with: " ")
            return words.prefix(1).uppercased() + words.dropFirst()
        }
    }

    /// The color word of a status pill: finished is good, in motion is amber, stuck is bad, the rest quiet.
    public static func tone(_ raw: String) -> Tone {
        switch raw {
        case "building", "reviewing", "verifying", "ready": return .wait
        case "merged": return .good
        case "blocked", "failed": return .bad
        default: return .quiet
        }
    }

    /// The kind of a piece in plain words.
    public static func kind(_ raw: String) -> String {
        switch raw {
        case "ui": return "Look and feel"
        case "backend": return "Behind the scenes"
        case "refactor": return "Tidy-up"
        case "test": return "Checks"
        case "docs": return "Writing"
        case "investigation": return "Research"
        case "infra": return "Setup"
        case "other", "": return "Other"
        default: return raw.prefix(1).uppercased() + raw.dropFirst()
        }
    }

    /// How hard the builder thinks, without the developer word.
    public static func effort(_ raw: String) -> String {
        switch raw {
        case "low": return "quick"
        case "medium": return "steady"
        case "high": return "careful"
        case "xhigh": return "extra careful"
        case "max": return "most careful"
        default: return raw
        }
    }

    /// "Sonnet 4.5, careful"; just the name without an effort; "No builder yet" without a model.
    public static func builder(model: String, effort: String) -> String {
        if model.isEmpty { return "No builder yet" }
        let name = ModelNames.friendly(model)
        return effort.isEmpty ? name : name + ", " + self.effort(effort)
    }

    /// "$0.40 to $1.32", "$0.40" when both ends are the same, "" without an estimate.
    public static func costRange(lowMicros: Int64, highMicros: Int64) -> String {
        let low = max(lowMicros, 0), high = max(highMicros, lowMicros, 0)
        if low == 0 && high == 0 { return "" }
        let a = money(low), b = money(high)
        return a == b ? a : "\(a) to \(b)"
    }

    /// How long something takes, in plain units: "under a minute", "45 min", "1 h", "1.5 h", "2 days".
    /// Minutes under an hour, hours (to the half hour) under a day, then days (to the half day).
    public static func duration(seconds: Int64) -> String {
        let s = Double(max(seconds, 0))
        if s < 60 { return "under a minute" }
        if s < 3_600 { return "\(min(59, Int((s / 60).rounded()))) min" }
        if s < 86_400 { return "\(halves(s / 3_600)) h" }
        let days = halves(s / 86_400)
        return days == "1" ? "1 day" : "\(days) days"
    }

    /// A number to the nearest half, without a trailing ".0".
    private static func halves(_ x: Double) -> String {
        let r = (x * 2).rounded() / 2
        return r == r.rounded() ? String(Int(r)) : String(r)
    }

    /// "Likely done in about 1 h, up to 3 h after you approve" before building starts, "Likely done in about
    /// 1 h more, up to 3 h" once it has, followed by "(rough guess)" while it rests on the shipped defaults
    /// and not on this Mac's past work. "" without an estimate.
    public static func timeRange(p50Sec: Int64, p85Sec: Int64, basis: String, building: Bool = false) -> String {
        let high = max(p85Sec, p50Sec)
        if high <= 0 { return "" }
        let likely = duration(seconds: max(p50Sec, 0)), longest = duration(seconds: high)
        let more = building ? " more" : ""
        let line = likely == longest ? "Likely done in about \(likely)\(more)" + (building ? "" : " after you approve")
            : "Likely done in about \(likely)\(more), up to \(longest)" + (building ? "" : " after you approve")
        return basis == "history" ? line : line + " (rough guess)"
    }

    /// Dollars with cents; a real small amount never reads $0.00.
    public static func money(_ micros: Int64) -> String {
        let usd = Double(max(micros, 0)) / 1_000_000
        if usd <= 0 { return "$0.00" }
        if usd < 0.005 { return "<$0.01" }
        return Money.usd(usd)
    }

    /// "A", "A and B", "A, B and C".
    public static func list(_ items: [String]) -> String {
        switch items.count {
        case 0: return ""
        case 1: return items[0]
        default: return items.dropLast().joined(separator: ", ") + " and " + items[items.count - 1]
        }
    }
}

// MARK: One piece

/// One alternative builder for a piece, from the candidates routing considered.
public struct RouteChoice: Identifiable, Equatable, Sendable {
    public let model: String
    public let effort: String
    public let eligible: Bool
    public let rejected: String
    public let estLowMicros: Int64
    public let estHighMicros: Int64
    public let current: Bool
    public var id: String { model + "/" + effort }

    /// "Opus 5.5, careful (about $0.67 to $2.24)"; adds why when it cannot run now.
    public var label: String {
        var out = PieceText.builder(model: model, effort: effort)
        let range = PieceText.costRange(lowMicros: estLowMicros, highMicros: estHighMicros)
        if !range.isEmpty { out += " (about \(range))" }
        if !eligible { out += rejected.isEmpty ? " (cannot run now)" : " (cannot run now: \(rejected))" }
        return out
    }
}

/// The model a piece's reviewer runs on and who chose it: the owner's routing script, the master, the
/// built-in reviewer, or the built-in reviewer because the chosen model could not run.
public struct PieceReviewer: Equatable, Sendable {
    public let model: String
    /// script, master, setting or fallback; empty for a reviewer from before the choice was recorded.
    public let by: String
    /// Why, in the daemon's plain words ("the master chose it").
    public let reason: String

    public init?(_ j: JSON) {
        model = j.str("model")
        guard !model.isEmpty else { return nil }
        by = j.str("by")
        reason = j.str("reason")
    }

    /// "Reviewer: Opus. The master chose it." / "Reviewer: Sonnet, the built-in reviewer."
    public var text: String {
        let name = "Reviewer: " + ModelNames.friendly(model)
        if by == "setting" || reason.isEmpty { return name + (by == "setting" ? ", the built-in reviewer." : ".") }
        return name + ". " + reason.prefix(1).uppercased() + reason.dropFirst() + "."
    }
}

public struct PieceRow: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let kind: String
    public let status: String
    public let grade: Int
    public let tier: Int
    public let model: String
    public let effort: String
    public let overridden: Bool
    public let dependsOn: [String]
    /// Ids of the skills this piece's builder is given (always present, possibly empty).
    public let skills: [String]
    public let estLowMicros: Int64
    public let estHighMicros: Int64
    public let costMicros: Int64
    public let blockedReason: String
    public let failReason: String
    public let escalations: Int
    public let choices: [RouteChoice]
    /// How the grade was reached; no categories for a graph from before the fact rubric.
    public let breakdown: GradeBreakdown
    /// Why routing chose this builder, in the daemon's words.
    public let routeReason: String
    public let rejections: Int
    /// How many reviews were asked for, and the newest one the reviewer submitted.
    public let reviewRound: Int
    public let review: PieceReview?
    /// The builder's and the reviewer's agents, when the piece has them.
    public let builderSession: String
    public let reviewerSession: String
    /// The model the reviewer runs on and who chose it; nil until a reviewer started.
    public let reviewer: PieceReviewer?
    /// The criteria the builder is held to and the paths it may touch; empty when the daemon does not send them.
    public let acceptance: [String]
    public let scope: [String]

    public init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        title = j.str("title").isEmpty ? id : j.str("title")
        kind = j.str("kind")
        status = j.str("status")
        let detail = j.obj("grade_detail")
        grade = Int(j.int("grade") ?? detail.int("final") ?? 0)
        let assignment = j.obj("assignment")
        tier = Int(j.int("tier") ?? assignment.int("tier") ?? 0)
        model = j.str("model").isEmpty ? assignment.str("model") : j.str("model")
        effort = j.str("effort").isEmpty ? assignment.str("effort") : j.str("effort")
        overridden = j.bool("overridden") || assignment.bool("overridden")
        dependsOn = j.strings("depends_on")
        skills = j.strings("skills")
        estLowMicros = j.int("est_low_micros") ?? assignment.int("est_low_micros") ?? 0
        estHighMicros = j.int("est_high_micros") ?? assignment.int("est_high_micros") ?? 0
        costMicros = j.int("cost_micros") ?? 0
        blockedReason = j.str("blocked_reason")
        failReason = j.str("fail_reason")
        escalations = Int(j.int("escalations") ?? 0)
        breakdown = GradeBreakdown(detail)
        routeReason = assignment.str("reason")
        rejections = Int(j.int("rejections") ?? 0)
        reviewRound = Int(j.int("review_round") ?? 0)
        review = j["review"] is JSON ? PieceReview(j.obj("review")) : nil
        builderSession = j.str("session")
        reviewerSession = j.str("reviewer_session")
        reviewer = PieceReviewer(j.obj("reviewer"))
        acceptance = j.strings("acceptance")
        scope = j.strings("scope")
        let (m, e) = (model, effort)
        var seen = Set<String>()
        choices = assignment.list("considered").compactMap { c in
            let cm = c.str("model")
            guard !cm.isEmpty, seen.insert(cm + "/" + c.str("effort")).inserted else { return nil }
            return RouteChoice(model: cm, effort: c.str("effort"), eligible: c.bool("eligible"), rejected: c.str("rejected"),
                               estLowMicros: c.int("est_low_micros") ?? 0, estHighMicros: c.int("est_high_micros") ?? 0,
                               current: cm == m && c.str("effort") == e)
        }
    }

    public var isFinished: Bool { status == "merged" || status == "skipped" }
    /// Retry and skip are offered for a piece that failed or is blocked.
    public var canRetry: Bool { status == "failed" || status == "blocked" }
    public var canSkip: Bool { status == "failed" || status == "blocked" }
    /// The route can be changed until a builder is working on it.
    public var canReroute: Bool { ["planned", "ready", "blocked", "failed"].contains(status) && !choices.isEmpty }

    public var statusText: String { PieceText.status(status) }
    public var kindText: String { PieceText.kind(kind) }
    public var builderText: String { PieceText.builder(model: model, effort: effort) }
    public var estimateText: String { PieceText.costRange(lowMicros: estLowMicros, highMicros: estHighMicros) }
    public var gradeText: String { grade > 0 ? "Grade \(grade)" : "" }
    /// A piece in review, or one that has had a review, can show it.
    public var hasReview: Bool { reviewRound > 0 || review != nil }

    /// "Estimated $0.40 to $1.32 · spent $0.21"; either half is left out when unknown.
    public var costText: String {
        var parts: [String] = []
        if !estimateText.isEmpty { parts.append("Estimated " + estimateText) }
        if costMicros > 0 || status == "building" || status == "reviewing" || status == "verifying" || status == "merged" {
            parts.append("spent " + PieceText.money(costMicros))
        }
        let line = parts.joined(separator: " · ")
        return line.isEmpty ? "" : line.prefix(1).uppercased() + line.dropFirst()
    }

    /// Why it is stuck, in the daemon's words, for a blocked or failed piece.
    public var problem: String {
        switch status {
        case "blocked": return blockedReason
        case "failed": return failReason
        default: return ""
        }
    }
}

// MARK: The board

public struct PieceBoard: Equatable, Sendable {
    public let pieces: [PieceRow]
    public let planGrade: Int
    public let estLowMicros: Int64
    public let estHighMicros: Int64
    /// The likely cost (p50) of building and reviewing the graph, in micro-dollars; 0 from a daemon that sends no forecast.
    public let estLikelyMicros: Int64
    /// How long the graph is likely (p50) and at the latest expected (p85) to take once approved, in
    /// seconds, and whether that comes from this Mac's history or the shipped defaults. All zero or
    /// empty on a daemon that does not estimate time.
    public let estP50Sec: Int64
    public let estP85Sec: Int64
    public let timeBasis: String
    /// The plan was revised after this graph was made.
    public let stale: Bool

    /// nil when the detail carries no graph, or one with no pieces.
    public init?(detail j: JSON) {
        guard j["graph"] is JSON else { return nil }
        let g = j.obj("graph")
        let rows = g.list("pieces").compactMap(PieceRow.init)
        guard !rows.isEmpty else { return nil }
        pieces = rows
        planGrade = Int(j.int("plan_grade") ?? g.int("plan_grade") ?? 0)
        estLowMicros = g.int("est_low_micros") ?? rows.reduce(0) { $0 + $1.estLowMicros }
        estHighMicros = g.int("est_high_micros") ?? rows.reduce(0) { $0 + $1.estHighMicros }
        estLikelyMicros = g.double("est_usd").map { Int64(($0 * 1_000_000).rounded()) } ?? 0
        estP50Sec = g.int("estimate_p50_sec") ?? 0
        estP85Sec = g.int("estimate_p85_sec") ?? 0
        timeBasis = g.str("estimate_time_basis")
        stale = g.bool("stale")
    }

    public func piece(_ id: String) -> PieceRow? { pieces.first { $0.id == id } }

    /// Pieces that are not finished and still depend on `id`, by title: what skipping it affects.
    public func dependents(of id: String) -> [String] {
        pieces.filter { $0.dependsOn.contains(id) && !$0.isFinished }.map(\.title)
    }

    /// "Waiting on Backend and Tests": the unfinished dependencies of a piece, by title.
    public func waitingOn(_ p: PieceRow) -> [String] {
        p.dependsOn.compactMap { piece($0) }.filter { !$0.isFinished }.map(\.title)
    }

    /// The status of a piece in words, naming what it waits on while it is waiting.
    public func statusText(_ p: PieceRow) -> String {
        p.status == "planned" ? PieceText.status("planned", waitingOn: waitingOn(p)) : p.statusText
    }

    /// The full names behind a short waiting pill ("Waiting on Api and Tests"), or "" when there is nothing to name.
    public func waitingHelp(_ p: PieceRow) -> String {
        guard p.status == "planned" else { return "" }
        let names = waitingOn(p)
        return names.isEmpty ? "" : "Waiting on " + PieceText.list(names)
    }

    /// "Needs: Backend, Tests", or "" for a piece with no dependencies.
    public func dependsText(_ p: PieceRow) -> String {
        let names = p.dependsOn.map { piece($0)?.title ?? $0 }
        return names.isEmpty ? "" : "Needs " + PieceText.list(names) + " first"
    }

    public var estimateText: String { PieceText.costRange(lowMicros: estLowMicros, highMicros: estHighMicros) }
    /// The statuses of a piece that building has started on. A board with one of them has its time estimate
    /// worded as the time left. A blocked piece is not among them: it can be blocked at routing, before approval.
    public static let startedStatuses: Set<String> = ["building", "reviewing", "verifying", "merged", "skipped", "failed"]

    /// "Likely done in about 1 h, up to 3 h after you approve", or "" without an estimate.
    /// It says "more" instead of "after you approve" once a piece has started (`startedStatuses`): the time
    /// left, not the time from approval.
    public var timeText: String {
        let started = pieces.contains { Self.startedStatuses.contains($0.status) }
        return PieceText.timeRange(p50Sec: estP50Sec, p85Sec: estP85Sec, basis: timeBasis, building: started)
    }

    /// "5 tasks: 2 merged, 1 building, 1 failed", counting only the statuses that have tasks.
    public var summary: String {
        let order = ["merged", "skipped", "building", "reviewing", "verifying", "ready", "planned", "blocked", "failed"]
        let parts = order.compactMap { s -> String? in
            let n = pieces.filter { $0.status == s }.count
            return n == 0 ? nil : "\(n) " + PieceText.status(s).lowercased().replacingOccurrences(of: "waiting on others", with: "waiting")
                .replacingOccurrences(of: "ready to build", with: "ready")
        }
        return "\(pieces.count) piece\(pieces.count == 1 ? "" : "s")" + (parts.isEmpty ? "" : ": " + parts.joined(separator: ", "))
    }

    /// How many pieces need a decision from the owner (blocked or failed).
    public var stuck: Int { pieces.filter { $0.canRetry }.count }
}

// MARK: Budget

public enum WorkBudgetText {
    /// "Spent $1.20 of your $5.00 budget. Expected cost to build and review: likely $5.20, $3.10 to $9.40. Likely
    /// done in about 1 h, up to 3 h after you approve." Parts that are unknown are left out. `timeText` is the
    /// board's. Without a likely cost (an older daemon) the range is of the pieces' builders only, and says so.
    public static func line(spentMicros: Int64?, capMicros: Int64?, estLowMicros: Int64, estHighMicros: Int64, estLikelyMicros: Int64 = 0,
                            timeText: String = "") -> String {
        var out: [String] = []
        if let spent = spentMicros {
            out.append(capMicros.map { $0 > 0 ? "Spent \(PieceText.money(spent)) of your \(PieceText.money($0)) budget." : "" }
                ?? "Spent \(PieceText.money(spent)).")
        }
        let range = PieceText.costRange(lowMicros: estLowMicros, highMicros: estHighMicros)
        if !range.isEmpty {
            out.append(estLikelyMicros > 0 ? "Expected cost to build and review: likely \(PieceText.money(estLikelyMicros)), \(range)."
                : "Expected cost of all the pieces: \(range).")
        }
        if let cap = capMicros, cap > 0, estHighMicros > cap { out.append("The high estimate is above the budget.") }
        if !timeText.isEmpty { out.append(timeText + ".") }
        return out.filter { !$0.isEmpty }.joined(separator: " ")
    }
}

// MARK: Planning estimate

/// What planning a commission is expected to cost and take, made when it started from a quick guess of its size
/// by the cheapest model and the commissions finished before (`planning_estimate` of the work detail).
public struct PlanningEstimate: Equatable, Sendable {
    public let lowMicros: Int64
    public let likelyMicros: Int64
    public let highMicros: Int64
    public let p50Sec: Int64
    public let p85Sec: Int64
    /// "history" when it learnt from this Mac's commissions, else the shipped first cut.
    public let basis: String

    /// nil without an estimate.
    public init?(_ j: JSON) {
        guard let likely = j.int("p50_micros"), likely > 0 else { return nil }
        likelyMicros = likely
        lowMicros = j.int("low_micros") ?? likely
        highMicros = j.int("high_micros") ?? likely
        p50Sec = j.int("p50_sec") ?? 0
        p85Sec = j.int("p85_sec") ?? 0
        basis = j.str("basis")
    }

    /// "Planning is likely to cost $1.60 ($1.10 to $2.40) and take about 5 min, up to 12 min (rough guess)."
    public var text: String {
        var line = "Planning is likely to cost \(PieceText.money(likelyMicros))"
        let range = PieceText.costRange(lowMicros: lowMicros, highMicros: highMicros)
        if !range.isEmpty && range != PieceText.money(likelyMicros) { line += " (\(range))" }
        if p50Sec > 0 {
            let likely = PieceText.duration(seconds: p50Sec), longest = PieceText.duration(seconds: max(p85Sec, p50Sec))
            line += " and take about \(likely)" + (likely == longest ? "" : ", up to \(longest)")
        }
        return line + (basis == "history" ? "." : " (rough guess).")
    }
}

// MARK: Deliverable and decisions

/// The pull request a request delivered, from `WorkDetail.deliverables`.
public struct DeliverableInfo: Identifiable, Equatable, Sendable {
    public let url: String
    public let number: Int
    public let title: String
    public let state: String
    public var id: String { url }

    public init?(_ j: JSON) {
        let url = j.str("url")
        guard !url.isEmpty else { return nil }
        self.url = url
        number = Int(j.int("number") ?? 0)
        title = j.str("title")
        state = j.str("state").lowercased()
    }

    /// "Pull request #12", or "Pull request".
    public var label: String { number > 0 ? "Pull request #\(number)" : "Pull request" }

    public var stateText: String {
        switch state {
        case "open", "draft": return "Open, waiting for your review"
        case "merged": return "Merged"
        case "closed": return "Closed without merging"
        case "": return "Waiting for your review"
        default: return state.prefix(1).uppercased() + state.dropFirst()
        }
    }

    public static func list(_ j: JSON) -> [DeliverableInfo] { j.list("deliverables").compactMap(DeliverableInfo.init) }
}

/// Plain-language titles for the decisions the factory raises (`data.kind` of an owner question).
public enum PieceDecisions {
    public static let kinds: Set<String> = ["piece_blocked", "piece_failed", "merge_conflict", "pr_failed"]

    public static func isPieceDecision(_ e: WorkEntry) -> Bool { e.kind == "owner_question" && kinds.contains(e.data.str("kind")) }
    public static func isPRFailed(_ e: WorkEntry) -> Bool { e.kind == "owner_question" && e.data.str("kind") == "pr_failed" }
    public static func pieceID(_ e: WorkEntry) -> String { e.data.str("piece") }

    /// What the decision asks. `pieceTitle` is the title of the piece when known.
    public static func headline(_ e: WorkEntry, pieceTitle: String = "") -> String? {
        guard e.kind == "owner_question" else { return nil }
        let name = pieceTitle.isEmpty ? (e.data.str("piece").isEmpty ? "a piece" : "\u{201C}\(e.data.str("piece"))\u{201D}") : "\u{201C}\(pieceTitle)\u{201D}"
        switch e.data.str("kind") {
        case "piece_blocked": return "No builder can take \(name) right now. What now?"
        case "piece_failed": return "\(name.prefix(1).uppercased() + name.dropFirst()) did not work out. Try again or skip it?"
        case "merge_conflict": return "\(name.prefix(1).uppercased() + name.dropFirst()) clashes with other work. Try again or skip it?"
        case "pr_failed": return "The pull request could not be opened. Try again?"
        default: return nil
        }
    }

    public static func kindLabel(_ e: WorkEntry) -> String? {
        switch e.data.str("kind") {
        case "piece_blocked", "piece_failed", "merge_conflict": return "Piece"
        case "pr_failed": return "Delivery"
        default: return nil
        }
    }

    /// A sentence for a ledger entry of the factory, for the activity feed; nil for other kinds.
    public static func activity(_ e: WorkEntry) -> (symbol: String, headline: String, detail: String)? {
        let d = e.data
        let t = e.title.isEmpty ? d.str("piece") : e.title
        func with(_ s: String) -> String { t.isEmpty ? s : s + ": " + t }
        switch e.kind {
        case "routing": return ("arrow.triangle.branch", with("Chose a builder"), e.body)
        case "plan_graded": return ("chart.bar", e.title.isEmpty ? "The plan was graded" : e.title, "")
        case "piece_started": return ("play.circle", with("A builder started a piece"), "")
        case "piece_done": return ("checkmark.circle", with("A builder finished a piece"), d.str("summary"))
        case "piece_accepted":
            let why = d.str("waive_reason")
            return d.bool("waived") ? ("checkmark.seal", why.isEmpty ? with("Accepted anyway") : "Accepted anyway: " + why, "")
                : ("checkmark.seal", with("A piece passed review"), d.str("note"))
        case "review":
            let verdict = ReviewText.verdict(d.str("verdict")).lowercased()
            return ("text.magnifyingglass", d.bool("integration") ? "The whole change was reviewed: \(verdict)" : with("A piece was reviewed: \(verdict)"), d.str("summary"))
        case "piece_merged": return ("arrow.triangle.merge", with("A piece was merged"), "")
        case "piece_escalated": return ("arrow.up.circle", with("A piece moved to a stronger builder"), d.str("reason"))
        case "piece_failed": return ("exclamationmark.triangle", with("A piece failed"), d.str("reason"))
        case "merge_conflict": return ("exclamationmark.arrow.triangle.2.circlepath", with("A piece clashed with other work"), "")
        case "deliverable": return ("arrow.up.right.square", with("Pull request opened"), "")
        default: return nil
        }
    }
}
