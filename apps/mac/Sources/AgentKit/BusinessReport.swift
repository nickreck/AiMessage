import Foundation

/// The business report behind the Analytics window's Overview and Costs (GET /v1/analytics/business): jobs, dollars and hours for
/// a day, week, month, quarter or year,
/// each number next to the previous period's. Decoded tolerantly: a missing key reads as zero or an empty list.
public struct BusinessReport: Sendable {
    public struct Metric: Equatable, Sendable {
        public let value: Double
        public let previous: Double
        public init(value: Double, previous: Double) { self.value = value; self.previous = previous }
        init(_ j: JSON, _ key: String) {
            let m = j.obj(key)
            value = m.double("value") ?? 0
            previous = m.double("previous") ?? 0
        }
    }

    public struct Slice: Equatable, Sendable {
        public let key: String
        public let label: String
        public let spend: Double
        public let requests: Int
        init(_ j: JSON) {
            key = j.str("key"); label = j.str("label").isEmpty ? j.str("key") : j.str("label")
            spend = j.double("spend_usd") ?? 0; requests = Int(j.int("requests") ?? 0)
        }
    }

    /// Seconds of one request type's delivery time, split by what the request was waiting on.
    public struct TimeByType: Equatable, Sendable {
        public let key: String
        public let label: String
        public let requests: Int
        public let averageLeadSec: Double
        public let planning: Double
        public let awaitingApproval: Double
        public let building: Double
        public let checking: Double
        public let waitingOnYou: Double
        init(_ j: JSON) {
            key = j.str("key"); label = j.str("label").isEmpty ? j.str("key") : j.str("label")
            requests = Int(j.int("requests") ?? 0)
            averageLeadSec = j.double("avg_lead_time_sec") ?? 0
            let s = j.obj("stages")
            planning = s.double("planning_sec") ?? 0
            awaitingApproval = s.double("awaiting_approval_sec") ?? 0
            building = s.double("building_sec") ?? 0
            checking = s.double("checking_sec") ?? 0
            waitingOnYou = s.double("waiting_on_you_sec") ?? 0
        }
        public var total: Double { planning + awaitingApproval + building + checking + waitingOnYou }
    }

    public struct Week: Equatable, Sendable {
        public let start: String
        public let delivered: Int
        public let spend: Double
        public let averageLeadSec: Double
        init(_ j: JSON) {
            start = j.str("week_start"); delivered = Int(j.int("delivered") ?? 0)
            spend = j.double("spend_usd") ?? 0; averageLeadSec = j.double("avg_lead_time_sec") ?? 0
        }
    }

    public struct Predictability: Equatable, Sendable {
        public let estimated: Int
        public let within: Int
        public let over: Int
        public let under: Int
        public let firstTryPct: Double
        public let mergedPct: Double
        init(_ j: JSON) {
            estimated = Int(j.int("estimated") ?? 0); within = Int(j.int("within") ?? 0)
            over = Int(j.int("over") ?? 0); under = Int(j.int("under") ?? 0)
            firstTryPct = j.double("first_try_pct") ?? 0; mergedPct = j.double("merged_pct") ?? 0
        }
    }

    public struct Request: Identifiable, Equatable, Sendable {
        public let id: String
        public let title: String
        public let project: String
        public let typeLabel: String
        public let state: String
        public let startedAt: String
        public let deliveredAt: String
        public let leadSec: Double
        public let ownerSec: Double
        public let spend: Double
        public let estLow: Double?
        public let estHigh: Double?
        public let prURL: String
        public let prNumber: Int
        init(_ j: JSON) {
            id = j.str("id"); title = j.str("title"); project = j.str("project")
            typeLabel = j.str("type_label"); state = j.str("state")
            startedAt = j.str("started_at"); deliveredAt = j.str("delivered_at")
            leadSec = j.double("lead_time_sec") ?? 0; ownerSec = j.double("owner_sec") ?? 0
            spend = j.double("spend_usd") ?? 0
            estLow = j.double("est_low_usd"); estHigh = j.double("est_high_usd")
            prURL = j.str("pr_url"); prNumber = Int(j.int("pr_number") ?? 0)
        }
        /// "$20 to $40", one figure when both are the same, empty without an estimate.
        public var estimateText: String {
            guard let lo = estLow, let hi = estHigh, hi > 0 else { return "" }
            return abs(lo - hi) < 0.005 ? BusinessFormat.money(hi, whole: true) : "\(BusinessFormat.money(lo, whole: true)) to \(BusinessFormat.money(hi, whole: true))"
        }
    }

    public let period: String
    public let from: String
    public let to: String
    public let delivered: Metric
    public let cancelled: Metric
    public let inProgress: Metric
    public let spend: Metric
    public let costPerDelivered: Metric
    public let leadTime: Metric
    public let ownerTime: Metric
    public let agentTime: Metric
    public let agentPerOwnerHour: Metric
    public let waitingOnYou: Metric
    public let monthSpend: Double
    public let monthProjection: Double
    public let monthBudget: Double?
    public let byProject: [Slice]
    public let byType: [Slice]
    public let byStage: [Slice]
    public let reworkSpend: Double
    public let reworkSharePct: Double
    public let timeByType: [TimeByType]
    public let weekly: [Week]
    public let predictability: Predictability
    public let requests: [Request]
    public let notes: [String]

    public init(_ j: JSON) {
        period = j.str("period"); from = j.str("from"); to = j.str("to")
        let h = j.obj("headline")
        delivered = Metric(h, "delivered"); cancelled = Metric(h, "cancelled"); inProgress = Metric(h, "in_progress")
        spend = Metric(h, "spend_usd"); costPerDelivered = Metric(h, "cost_per_delivered_usd")
        leadTime = Metric(h, "avg_lead_time_sec"); ownerTime = Metric(h, "owner_sec"); agentTime = Metric(h, "agent_sec")
        agentPerOwnerHour = Metric(h, "agent_hours_per_owner_hour"); waitingOnYou = Metric(h, "waiting_on_you_sec")
        let b = j.obj("budget")
        monthSpend = b.double("month_spend_usd") ?? 0
        monthProjection = b.double("month_projection_usd") ?? 0
        monthBudget = b.double("month_budget_usd").flatMap { $0 > 0 ? $0 : nil }
        byProject = j.list("spend_by_project").map(Slice.init)
        byType = j.list("spend_by_type").map(Slice.init)
        byStage = j.list("spend_by_stage").map(Slice.init)
        reworkSpend = j.obj("rework").double("spend_usd") ?? 0
        reworkSharePct = j.obj("rework").double("share_pct") ?? 0
        timeByType = j.list("time_by_type").map(TimeByType.init)
        weekly = j.list("weekly").map(Week.init)
        predictability = Predictability(j.obj("predictability"))
        requests = j.list("requests").map(Request.init)
        notes = j.strings("notes")
    }

    /// Nothing happened in the window: no requests and no spend.
    public var isEmpty: Bool { requests.isEmpty && spend.value == 0 && delivered.value == 0 }

    /// "Oct 1 to Dec 31, 2026" from the window's two dates.
    public var rangeText: String { BusinessFormat.range(from: from, to: to) }
}

// MARK: Formatting

public enum BusinessFormat {
    /// "$1,234" from $100 up, "$34.40" below it.
    public static func money(_ v: Double, whole: Bool = false) -> String {
        let f = NumberFormatter()
        f.locale = Locale(identifier: "en_US")
        f.numberStyle = .currency
        f.currencyCode = "USD"
        f.maximumFractionDigits = (whole || abs(v) >= 100) ? 0 : 2
        f.minimumFractionDigits = (whole || abs(v) >= 100) ? 0 : 2
        return f.string(from: NSNumber(value: v)) ?? "$0"
    }

    /// "under a minute", "45 min", "3.5 hrs", "2.4 days". Plain words for a reader who is not an engineer.
    public static func duration(_ seconds: Double) -> String {
        let s = max(0, seconds)
        if s < 1 { return "0 min" }
        if s < 60 { return "under a minute" }
        if s < 3600 { return "\(Int((s / 60).rounded())) min" }
        if s < 48 * 3600 { let h = trim(s / 3600); return "\(h) hr\(h == "1" ? "" : "s")" }
        return "\(trim(s / 86_400)) days"
    }

    /// One decimal, dropped when it is zero.
    public static func trim(_ v: Double) -> String {
        let r = (v * 10).rounded() / 10
        return r == r.rounded() ? String(Int(r)) : String(format: "%.1f", r)
    }

    public static func percent(_ v: Double) -> String { "\(Int(v.rounded()))%" }

    public static func count(_ v: Double) -> String { String(Int(v.rounded())) }

    public static func ratio(_ v: Double) -> String { v == 0 ? "0" : "\(trim(v))x" }

    /// Whether more of a number is better, worse, or neither (spend and your own time are not good or bad by themselves).
    public enum Better: Sendable { case higher, lower, neither }
    public enum Tone: Sendable { case good, bad, neutral }

    public struct Change: Equatable, Sendable {
        public enum Direction: Sendable { case up, down, flat }
        public let direction: Direction
        public let tone: Tone
        /// "+12%", "-8%", "No change", "New" (nothing before), empty when both are zero.
        public let text: String
    }

    public static func change(value: Double, previous: Double, better: Better) -> Change {
        if previous == 0 && value == 0 { return Change(direction: .flat, tone: .neutral, text: "") }
        if previous == 0 { return Change(direction: .up, tone: .neutral, text: "New") }
        let pct = (value - previous) / previous * 100
        if abs(pct) < 0.5 { return Change(direction: .flat, tone: .neutral, text: "No change") }
        let up = pct > 0
        let tone: Tone
        switch better {
        case .neither: tone = .neutral
        case .higher: tone = up ? .good : .bad
        case .lower: tone = up ? .bad : .good
        }
        let shown = Int(abs(pct).rounded())
        return Change(direction: up ? .up : .down, tone: tone, text: (up ? "+" : "-") + "\(shown)%")
    }

    private static func formatter(_ pattern: String) -> DateFormatter {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "UTC")
        f.dateFormat = pattern
        return f
    }

    private static func date(_ s: String) -> Date? { formatter("yyyy-MM-dd").date(from: String(s.prefix(10))) }

    /// The day of an ISO date or timestamp (UTC midnight), nil when it does not parse.
    public static func parse(_ s: String) -> Date? { date(s) }

    /// "2026-12-19", "Week of 2026-12-14", "2026-12", "2026-Q4" or "2026": the report's period, for a file name.
    public static func fileStem(period: String, from: String) -> String {
        let y = String(from.prefix(4)), m = Int(from.dropFirst(5).prefix(2)) ?? 1
        switch period {
        case "day": return String(from.prefix(10))
        case "week": return "Week of \(from.prefix(10))"
        case "year": return y
        case "quarter": return "\(y)-Q\((m - 1) / 3 + 1)"
        default: return "\(y)-\(String(format: "%02d", m))"
        }
    }

    /// The phrase for the period before the one shown: "the day before", "last week", "last month", "last quarter", "last year".
    public static func previousName(_ period: String) -> String {
        if period == "day" { return "the day before" }
        return "last " + (["week", "quarter", "year"].contains(period) ? period : "month")
    }

    /// "Oct 1 to Dec 31, 2026"; the year shows once when both ends share it, and on both when they do not.
    public static func range(from: String, to: String) -> String {
        guard let a = date(from), let b = date(to) else { return "" }
        let day = formatter("MMM d"), year = formatter("yyyy")
        if year.string(from: a) == year.string(from: b) { return "\(day.string(from: a)) to \(day.string(from: b)), \(year.string(from: b))" }
        return "\(day.string(from: a)), \(year.string(from: a)) to \(day.string(from: b)), \(year.string(from: b))"
    }

    /// "Dec 1" from an ISO timestamp or date, empty when it does not parse.
    public static func day(_ iso: String) -> String { date(iso).map { formatter("MMM d").string(from: $0) } ?? "" }

    /// Share of `part` in `whole` as a percent; 0 when there is no whole.
    public static func share(_ part: Double, of whole: Double) -> Double { whole > 0 ? part / whole * 100 : 0 }
}
