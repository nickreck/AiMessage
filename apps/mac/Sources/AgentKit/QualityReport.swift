import Foundation

/// The quality report behind the Analytics window's Quality tab (GET /v1/analytics/quality): bugs found after delivery,
/// how fast they get fixed, what that costs and how a commission's pull request flows to its merge.
/// A rate, median or percentile with nothing to measure is null in the daemon's reply and stays nil here; the views
/// say "No data" for it and never show 0.
public struct QualityReport: Sendable {
    /// How long something took: the typical (median) and the slow end (90th percentile) over `count` cases.
    public struct Spread: Equatable, Sendable {
        public let count: Int
        public let medianSec: Double?
        public let p90Sec: Double?
        init(_ j: JSON) {
            count = Int(j.int("count") ?? 0)
            medianSec = j.double("median_sec")
            p90Sec = j.double("p90_sec")
        }
    }

    public struct StatusTime: Equatable, Sendable {
        public let status: String
        public let label: String
        public let spread: Spread
        init(_ j: JSON) { status = j.str("status"); label = j.str("label"); spread = Spread(j) }
    }

    public struct Group: Equatable, Sendable {
        public let value: String
        public let bugs: Int
        public let fixed: Int
        public let fixCostUSD: Double
        init(_ j: JSON) {
            value = j.str("value"); bugs = Int(j.int("bugs") ?? 0)
            fixed = Int(j.int("fixed") ?? 0); fixCostUSD = j.double("fix_cost_usd") ?? 0
        }
    }

    public struct Breakdown: Equatable, Sendable {
        public let key: String
        public let label: String
        public let groups: [Group]
        init(_ j: JSON) { key = j.str("key"); label = j.str("label"); groups = j.list("groups").map(Group.init) }
    }

    public struct Category: Equatable, Sendable {
        public let category: String
        public let label: String
        public let found: Int
        public let fixed: Int
        /// Still to fix: open, being fixed or waiting for a deploy.
        public let open: Int
        public let foundToFixed: Spread
        public let severities: [Group]
        init(_ j: JSON) {
            category = j.str("category"); label = j.str("label"); found = Int(j.int("found") ?? 0)
            fixed = Int(j.int("fixed") ?? 0); open = Int(j.int("open") ?? 0)
            foundToFixed = Spread(j.obj("found_to_fixed")); severities = j.list("severities").map(Group.init)
        }
    }

    public struct Week: Equatable, Sendable {
        public let start: String
        public let found: Int
        public let fixed: Int
        init(_ j: JSON) { start = j.str("week_start"); found = Int(j.int("found") ?? 0); fixed = Int(j.int("fixed") ?? 0) }
    }

    public struct Commission: Equatable, Sendable {
        public let workID: String
        public let title: String
        public let project: String
        public let bugs: Int
        public let open: Int
        public let fixCostUSD: Double
        init(_ j: JSON) {
            workID = j.str("work_id"); title = j.str("title"); project = j.str("project")
            bugs = Int(j.int("bugs") ?? 0); open = Int(j.int("open") ?? 0); fixCostUSD = j.double("fix_cost_usd") ?? 0
        }
    }

    public struct MendStat: Equatable, Sendable {
        public let runs: Int
        public let judged: Int
        public let succeeded: Int
        public let successPct: Double?
        init(_ j: JSON) {
            runs = Int(j.int("runs") ?? 0); judged = Int(j.int("judged") ?? 0)
            succeeded = Int(j.int("succeeded") ?? 0); successPct = j.double("success_pct")
        }
    }

    public struct Counts: Equatable, Sendable {
        public let found: Int
        public let fixed: Int
        public let fixing: Int
        /// The fix merged and the bug waits for its deploy: not fixed yet, and not counted in the fix rate.
        public let awaitingDeploy: Int
        public let open: Int
        public let wontFix: Int
        public let duplicate: Int
        public let reopens: Int
        public let reopenedBugs: Int
        public let mergedCommissions: Int
        public let commissionsWithBugs: Int
        public let fixRatePct: Double?
        public let reopenRatePct: Double?
        public let escapeRatePct: Double?
        public let bugsPerMergedCommission: Double?
        public let bugsPerThousandLines: Double?
        /// Bugs not fixed yet: open, being fixed or waiting for a deploy.
        public var stillToFix: Int { open + fixing + awaitingDeploy }
        init(_ j: JSON) {
            found = Int(j.int("found") ?? 0); fixed = Int(j.int("fixed") ?? 0); fixing = Int(j.int("fixing") ?? 0)
            awaitingDeploy = Int(j.int("awaiting_deploy") ?? 0)
            open = Int(j.int("open") ?? 0); wontFix = Int(j.int("wont_fix") ?? 0); duplicate = Int(j.int("duplicate") ?? 0)
            reopens = Int(j.int("reopens") ?? 0); reopenedBugs = Int(j.int("reopened_bugs") ?? 0)
            mergedCommissions = Int(j.int("merged_commissions") ?? 0); commissionsWithBugs = Int(j.int("commissions_with_bugs") ?? 0)
            fixRatePct = j.double("fix_rate_pct"); reopenRatePct = j.double("reopen_rate_pct"); escapeRatePct = j.double("escape_rate_pct")
            bugsPerMergedCommission = j.double("bugs_per_merged_commission"); bugsPerThousandLines = j.double("bugs_per_thousand_lines")
        }
    }

    public struct Times: Equatable, Sendable {
        public let mergeToFound: Spread
        public let foundToFixStarted: Spread
        public let foundToFixed: Spread
        /// From a fix merging to its deploy, for the deployment bugs that deployed.
        public let mergeToDeployed: Spread
        public let inStatus: [StatusTime]
        init(_ j: JSON) {
            mergeToFound = Spread(j.obj("merge_to_found")); foundToFixStarted = Spread(j.obj("found_to_fix_started"))
            foundToFixed = Spread(j.obj("found_to_fixed")); mergeToDeployed = Spread(j.obj("merge_to_deployed"))
            inStatus = j.list("in_status").map(StatusTime.init)
        }
    }

    public struct Cost: Equatable, Sendable {
        public let totalUSD: Double
        public let medianUSD: Double?
        public let bugsWithFix: Int
        public let featureCostUSD: Double
        public let fixSharePct: Double?
        init(_ j: JSON) {
            totalUSD = j.double("total_usd") ?? 0; medianUSD = j.double("median_usd"); bugsWithFix = Int(j.int("bugs_with_fix") ?? 0)
            featureCostUSD = j.double("feature_cost_usd") ?? 0; fixSharePct = j.double("fix_share_pct")
        }
    }

    public struct Triage: Equatable, Sendable {
        public let triaged: Int
        public let failed: Int
        public let kindCompared: Int
        public let kindAgreementPct: Double?
        public let severityCompared: Int
        public let severityAgreementPct: Double?
        public let categoryCompared: Int
        public let categoryAgreementPct: Double?
        public let impactCompared: Int
        public let impactAgreementPct: Double?
        init(_ j: JSON) {
            triaged = Int(j.int("triaged") ?? 0); failed = Int(j.int("failed") ?? 0)
            kindCompared = Int(j.int("kind_compared") ?? 0); kindAgreementPct = j.double("kind_agreement_pct")
            severityCompared = Int(j.int("severity_compared") ?? 0); severityAgreementPct = j.double("severity_agreement_pct")
            categoryCompared = Int(j.int("category_compared") ?? 0); categoryAgreementPct = j.double("category_agreement_pct")
            impactCompared = Int(j.int("impact_compared") ?? 0); impactAgreementPct = j.double("impact_agreement_pct")
        }
    }

    public struct PRFlow: Equatable, Sendable {
        public let doneToDraftReady: Spread
        public let draftReadyToReady: Spread
        public let readyToMerged: Spread
        public let mergeWait: Spread
        public let commissionsWithCI: Int
        public let ciFailures: Int
        public let ciFailuresPerCommission: Double?
        public let autoMend: MendStat
        public let manualMend: MendStat
        public let merged: Int
        public let notMerged: Int
        public let notMergedPct: Double?
        init(_ j: JSON) {
            doneToDraftReady = Spread(j.obj("done_to_draft_ready")); draftReadyToReady = Spread(j.obj("draft_ready_to_ready"))
            readyToMerged = Spread(j.obj("ready_to_merged")); mergeWait = Spread(j.obj("merge_wait"))
            commissionsWithCI = Int(j.int("commissions_with_ci") ?? 0); ciFailures = Int(j.int("ci_failures") ?? 0)
            ciFailuresPerCommission = j.double("ci_failures_per_commission")
            autoMend = MendStat(j.obj("auto_mend")); manualMend = MendStat(j.obj("manual_mend"))
            merged = Int(j.int("merged") ?? 0); notMerged = Int(j.int("not_merged") ?? 0); notMergedPct = j.double("not_merged_pct")
        }
        /// No pull request reached a conclusion and no CI run was seen.
        public var isEmpty: Bool { merged == 0 && notMerged == 0 && ciFailures == 0 && commissionsWithCI == 0 && autoMend.runs == 0 && manualMend.runs == 0 }
    }

    public let period: String
    public let from: String
    public let to: String
    public let counts: Counts
    public let times: Times
    public let cost: Cost
    public let triage: Triage
    public let breakdowns: [Breakdown]
    /// One row per kind of bug that has bugs in the period, so deployment bugs read apart from the rest.
    public let byCategory: [Category]
    public let weekly: [Week]
    public let topCommissions: [Commission]
    public let prFlow: PRFlow
    public let notes: [String]

    public init(_ j: JSON) {
        period = j.str("period"); from = j.str("from"); to = j.str("to")
        counts = Counts(j.obj("counts")); times = Times(j.obj("times")); cost = Cost(j.obj("cost")); triage = Triage(j.obj("triage"))
        breakdowns = j.list("breakdowns").map(Breakdown.init)
        byCategory = j.list("by_category").map(Category.init)
        weekly = j.list("weekly").map(Week.init)
        topCommissions = j.list("top_commissions").map(Commission.init)
        prFlow = PRFlow(j.obj("pr_flow"))
        notes = j.strings("notes")
    }

    /// No bug was found and no commission merged in the window.
    public var isEmpty: Bool { counts.found == 0 && counts.mergedCommissions == 0 }

    /// The headline figures, in the order they show.
    public var tiles: [Tile] {
        [
            Tile(label: "Bugs found", value: "\(counts.found)", note: counts.found == 0 ? "none in this period" : "\(counts.stillToFix) still to fix"),
            Tile(label: "Bugs fixed", value: "\(counts.fixed)", note: counts.wontFix + counts.duplicate > 0
                 ? "\(counts.wontFix + counts.duplicate) closed without a fix" : (counts.fixed == 0 ? "none yet" : "fixed so far")),
            Tile(label: "Fix rate", value: QualityFormat.percent(counts.fixRatePct), note: "of the bugs found"),
            Tile(label: "Typical time to fix", value: QualityFormat.typical(times.foundToFixed), note: "from found to fixed"),
            Tile(label: "Typical time after merge", value: QualityFormat.typical(times.mergeToFound), note: "until a bug shows up"),
            Tile(label: "Commissions with bugs", value: QualityFormat.percent(counts.escapeRatePct),
                 note: counts.mergedCommissions == 0 ? "no commission merged" : "\(counts.commissionsWithBugs) of \(counts.mergedCommissions) merged"),
        ]
    }

    public struct Tile: Equatable, Sendable {
        public let label: String
        public let value: String
        public let note: String
    }
}

public enum QualityFormat {
    /// What a figure with nothing to measure says.
    public static let noData = "No data"

    /// "62%", or "No data" when the daemon had nothing to divide.
    public static func percent(_ v: Double?) -> String { v.map(BusinessFormat.percent) ?? noData }

    /// "3.5 hrs", or "No data".
    public static func duration(_ seconds: Double?) -> String { seconds.map(BusinessFormat.duration) ?? noData }

    /// The typical time of a spread: its median, or "No data".
    public static func typical(_ s: QualityReport.Spread) -> String { duration(s.medianSec) }

    /// The slow end of a spread: "Nine in ten within": its 90th percentile, or "No data".
    public static func slowEnd(_ s: QualityReport.Spread) -> String { duration(s.p90Sec) }

    /// One decimal figure, or "No data": bugs per commission, failures per commission.
    public static func average(_ v: Double?) -> String { v.map(BusinessFormat.trim) ?? noData }

    /// "$12.40", or "No data" (a median over no fixes).
    public static func money(_ v: Double?) -> String { v.map { BusinessFormat.money($0) } ?? noData }

    /// A breakdown value in the words the app uses for its key: a category or an impact by its label, anything else by
    /// `groupLabel`.
    public static func label(key: String, value: String) -> String {
        switch key {
        case "category": return BugCategory(rawValue: value)?.label ?? groupLabel(value)
        case "impact": return BugImpact(rawValue: value)?.label ?? groupLabel(value)
        default: return groupLabel(value)
        }
    }

    /// A breakdown value in plain words: "owner" is "Described by you", "github_issue" is "GitHub issue", an empty one "Not set"; any other gets its underscores turned to spaces and a capital.
    public static func groupLabel(_ value: String) -> String {
        switch value {
        case "": return "Not set"
        case "owner": return "Described by you"
        case "github_issue": return "GitHub issue"
        default:
            let words = value.replacingOccurrences(of: "_", with: " ")
            return words.prefix(1).uppercased() + words.dropFirst()
        }
    }

    /// "3 of 4 fixes worked", "No runs yet", "4 runs, none judged yet".
    public static func mend(_ m: QualityReport.MendStat) -> String {
        if m.runs == 0 { return "No runs" }
        guard m.judged > 0, let pct = m.successPct else { return "\(m.runs) run\(m.runs == 1 ? "" : "s"), none judged yet" }
        return "\(m.succeeded) of \(m.judged) worked (\(BusinessFormat.percent(pct)))"
    }
}
