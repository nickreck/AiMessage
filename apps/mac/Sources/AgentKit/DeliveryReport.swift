import Foundation

/// The Analytics window's Delivery tab, for a project manager (GET /v1/analytics/delivery): what is in flight and whether it is on
/// track, what waits on you, when work will land and how reliable delivery is. Decoded tolerantly like BusinessReport.
public struct DeliveryReport: Sendable {
    public enum Health: String, Sendable {
        case onTrack = "on_track", atRisk = "at_risk", blocked
        init(_ s: String) { self = Health(rawValue: s) ?? .onTrack }
        /// Plain words next to the colour, so the state never rests on colour alone.
        public var text: String {
            switch self {
            case .onTrack: return "On track"
            case .atRisk: return "At risk"
            case .blocked: return "Blocked"
            }
        }
        var rank: Int { self == .blocked ? 2 : self == .atRisk ? 1 : 0 }
    }

    public struct InFlight: Identifiable, Equatable, Sendable {
        public let id: String
        public let title: String
        public let project: String
        public let typeLabel: String
        public let stage: String
        public let stageLabel: String
        public let ageSec: Double
        public let tasksTotal: Int
        public let tasksDone: Int
        public let finishP50: String?
        public let finishP85: String?
        public let health: Health
        public let reasons: [String]
        init(_ j: JSON) {
            id = j.str("id"); title = j.str("title"); project = j.str("project")
            typeLabel = j.str("type_label").isEmpty ? "Not tagged yet" : j.str("type_label")
            stage = j.str("stage"); stageLabel = j.str("stage_label")
            ageSec = j.double("age_sec") ?? 0
            tasksTotal = Int(j.int("tasks_total") ?? 0); tasksDone = Int(j.int("tasks_done") ?? 0)
            finishP50 = j["expected_finish_p50"] as? String; finishP85 = j["expected_finish_p85"] as? String
            health = Health(j.str("health")); reasons = j.strings("health_reasons")
        }
        public var progress: Double { tasksTotal > 0 ? min(1, Double(tasksDone) / Double(tasksTotal)) : 0 }
    }

    public struct WaitingItem: Identifiable, Equatable, Sendable {
        public var id: String { "\(workID)-\(kind)-\(since)" }
        public let workID: String
        public let title: String
        public let project: String
        public let kind: String
        public let since: String
        public let waitSec: Double
        init(_ j: JSON) {
            workID = j.str("id"); title = j.str("title"); project = j.str("project")
            kind = j.str("kind"); since = j.str("since"); waitSec = j.double("wait_sec") ?? 0
        }
        /// "Plan to approve" or "Question to answer".
        public var kindText: String { kind == "approval" ? "Plan to approve" : "Question to answer" }
    }

    public struct Project: Identifiable, Equatable, Sendable {
        public var id: String { key }
        public let key: String
        public let label: String
        public let active: Int
        public let blocked: Int
        public let atRisk: Int
        public let waitingOnYou: Int
        public let delivered: Int
        public let avgCycleSec: Double
        public let health: Health
        init(_ j: JSON) {
            key = j.str("key"); label = j.str("label").isEmpty ? j.str("key") : j.str("label")
            active = Int(j.int("active") ?? 0); blocked = Int(j.int("blocked") ?? 0); atRisk = Int(j.int("at_risk") ?? 0)
            waitingOnYou = Int(j.int("waiting_on_you") ?? 0); delivered = Int(j.int("delivered_in_window") ?? 0)
            avgCycleSec = j.double("avg_cycle_sec") ?? 0; health = Health(j.str("health"))
        }
    }

    public struct Week: Identifiable, Equatable, Sendable {
        public var id: String { start }
        public let start: String
        public let started: Int
        public let finished: Int
        init(_ j: JSON) { start = j.str("week_start"); started = Int(j.int("started") ?? 0); finished = Int(j.int("finished") ?? 0) }
    }

    public struct WIPDay: Identifiable, Equatable, Sendable {
        public var id: String { day }
        public let day: String
        public let planning: Int
        public let waitingOnYou: Int
        public let building: Int
        public let checking: Int
        init(_ j: JSON) {
            day = j.str("day"); planning = Int(j.int("planning") ?? 0); waitingOnYou = Int(j.int("waiting_on_you") ?? 0)
            building = Int(j.int("building") ?? 0); checking = Int(j.int("checking") ?? 0)
        }
    }

    public struct CycleType: Identifiable, Equatable, Sendable {
        public var id: String { key }
        public let key: String
        public let label: String
        public let delivered: Int
        public let p50Sec: Double
        public let p85Sec: Double
        init(_ j: JSON) {
            key = j.str("key"); label = j.str("label").isEmpty ? "Not tagged yet" : j.str("label")
            delivered = Int(j.int("delivered") ?? 0); p50Sec = j.double("p50_sec") ?? 0; p85Sec = j.double("p85_sec") ?? 0
        }
    }

    public struct Bottleneck: Identifiable, Equatable, Sendable {
        public var id: String { key }
        public let key: String
        public let label: String
        public let avgSec: Double
        public let sharePct: Double
        init(_ j: JSON) { key = j.str("key"); label = j.str("label"); avgSec = j.double("avg_sec") ?? 0; sharePct = j.double("share_pct") ?? 0 }
    }

    public struct Scope: Equatable, Sendable {
        public let avgTasksPerRequest: Double
        public let tasksAddedAfterApproval: Int
        public let avgReviewRoundsPerTask: Double
        public let mergeConflicts: Int
        public let failedTasks: Int
        public let escalatedTasks: Int
        public let planRevisions: Int
        init(_ j: JSON) {
            avgTasksPerRequest = j.double("avg_tasks_per_request") ?? 0
            tasksAddedAfterApproval = Int(j.int("tasks_added_after_approval") ?? 0)
            avgReviewRoundsPerTask = j.double("avg_review_rounds_per_task") ?? 0
            mergeConflicts = Int(j.int("merge_conflicts") ?? 0); failedTasks = Int(j.int("failed_tasks") ?? 0)
            escalatedTasks = Int(j.int("escalated_tasks") ?? 0); planRevisions = Int(j.int("plan_revisions") ?? 0)
        }
    }

    public typealias Metric = BusinessReport.Metric

    public let period: String
    public let from: String
    public let to: String
    public let inFlight: [InFlight]
    public let waiting: [WaitingItem]
    public let waitingCount: Int
    public let oldestWaitSec: Double
    public let projects: [Project]
    public let started: Metric
    public let finished: Metric
    public let perWeek: Metric
    public let cycleP50: Metric
    public let cycleP85: Metric
    public let approvalResponse: Metric
    public let answerResponse: Metric
    public let planChanges: Metric
    public let firstTryPct: Metric
    public let notMerged: Metric
    public let weeks: [Week]
    public let wip: [WIPDay]
    public let cycleByType: [CycleType]
    public let bottlenecks: [Bottleneck]
    public let blockedTaskSec: Double
    public let scope: Scope
    public let notes: [String]

    public init(_ j: JSON) {
        period = j.str("period"); from = j.str("from"); to = j.str("to")
        let now = j.obj("now")
        inFlight = now.list("in_flight").map(InFlight.init)
        let w = now.obj("waiting_on_you")
        waiting = w.list("items").map(WaitingItem.init)
        waitingCount = Int(w.int("count") ?? Int64(waiting.count)); oldestWaitSec = w.double("oldest_sec") ?? 0
        projects = now.list("projects").map(Project.init)
        let h = j.obj("headline")
        started = Metric(h, "started"); finished = Metric(h, "finished"); perWeek = Metric(h, "throughput_per_week")
        cycleP50 = Metric(h, "cycle_time_p50_sec"); cycleP85 = Metric(h, "cycle_time_p85_sec")
        approvalResponse = Metric(h, "avg_approval_response_sec"); answerResponse = Metric(h, "avg_answer_response_sec")
        planChanges = Metric(h, "plan_changes_after_approval"); firstTryPct = Metric(h, "first_try_pct")
        notMerged = Metric(h, "delivered_not_merged")
        let flow = j.obj("flow")
        weeks = flow.list("weekly").map(Week.init); wip = flow.list("wip_daily").map(WIPDay.init)
        cycleByType = j.list("cycle_by_type").map(CycleType.init)
        bottlenecks = j.list("bottlenecks").map(Bottleneck.init)
        blockedTaskSec = j.double("blocked_task_sec") ?? 0
        scope = Scope(j.obj("scope_quality"))
        notes = j.strings("notes")
    }

    public func count(_ h: Health) -> Int { inFlight.filter { $0.health == h }.count }

    /// The open commissions grouped by project, the projects in the order they first come.
    public var inFlightByProject: [(project: String, rows: [InFlight])] {
        var order: [String] = []
        var by: [String: [InFlight]] = [:]
        for r in inFlight {
            if by[r.project] == nil { order.append(r.project) }
            by[r.project, default: []].append(r)
        }
        return order.map { ($0, by[$0] ?? []) }
    }

    /// "Oct 1 to Dec 31, 2026".
    public var rangeText: String { BusinessFormat.range(from: from, to: to) }

    /// Nothing open and nothing finished or started in the window.
    public var isEmpty: Bool { inFlight.isEmpty && started.value == 0 && finished.value == 0 && waiting.isEmpty }
}

// MARK: Formatting

public enum DeliveryFormat {
    /// "Likely Dec 22, by Dec 27 at the latest"; "Not enough history yet" when there is nothing to go on.
    public static func finish(p50: String?, p85: String?) -> String {
        let a = p50.map(BusinessFormat.day) ?? "", b = p85.map(BusinessFormat.day) ?? ""
        if a.isEmpty && b.isEmpty { return "Not enough history yet" }
        if b.isEmpty || a == b { return "Likely \(a.isEmpty ? b : a)" }
        if a.isEmpty { return "By \(b) at the latest" }
        return "Likely \(a), by \(b) at the latest"
    }

    /// "3 of 5 tasks", "0 of 1 task", "No tasks yet".
    public static func tasks(done: Int, total: Int) -> String {
        total == 0 ? "No pieces yet" : "\(done) of \(total) piece\(total == 1 ? "" : "s")"
    }

    /// "waiting 26 hrs" style phrase for how long something has waited on you.
    public static func waited(_ seconds: Double) -> String { "waiting \(BusinessFormat.duration(seconds))" }

    /// "Average. Was 3 hrs last month.", or "Average over this period." when there is no earlier figure.
    public static func versus(_ m: DeliveryReport.Metric, since: String) -> String {
        m.previous > 0 ? "Average. Was \(BusinessFormat.duration(m.previous)) \(since)." : "Average over this period."
    }

    /// A day from the WIP chart ("2026-12-14") as a date, nil when it does not parse.
    public static func date(_ s: String) -> Date? { BusinessFormat.parse(s) }

    /// The reasons on one hover line each; "Nothing is holding this up." when there are none.
    public static func reasonsText(_ r: [String]) -> String { r.isEmpty ? "Nothing is holding this up." : r.joined(separator: "\n") }
}
