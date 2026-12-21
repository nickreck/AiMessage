import Foundation

/// The forecast report behind the Analytics window's Forecasts tab (GET /v1/analytics/forecasts): how close the cost and
/// finish-date forecasts came to what happened, scored by evalkit with one vote per request.
/// A number with too little behind it is null in the daemon's reply and stays nil here; the sentences say so in words and
/// never show 0, "nan" or a dash instead.
public struct ForecastReport: Sendable {
    /// A 0-to-1 score (an interval or quantile hit) averaged over requests: `mean` of `nUnits` requests.
    public struct Score: Equatable, Sendable {
        public let mean: Double?
        public let nUnits: Int
        init(_ j: JSON) { mean = j.double("mean"); nUnits = Int(j.int("n_units") ?? 0) }
    }

    /// How a stated quantile (the "likely" P50 or the "latest" P85 date) held up.
    public struct Quantile: Equatable, Sendable {
        public let p: Double
        public let observedPct: Double?
        public let observedLowPct: Double?
        public let observedHighPct: Double?
        public let pinball: Double?
        public let nUnits: Int
        public let nIndeterminate: Int
        init(_ j: JSON) {
            p = j.double("p") ?? 0; observedPct = j.double("observed_pct")
            observedLowPct = j.double("observed_low_pct"); observedHighPct = j.double("observed_high_pct")
            pinball = j.double("pinball"); nUnits = Int(j.int("n_units") ?? 0); nIndeterminate = Int(j.int("n_indeterminate") ?? 0)
        }
    }

    /// Errors are predicted minus actual, in seconds for time and US dollars for cost: above zero is too high.
    public struct Accuracy: Equatable, Sendable {
        public let nUnits: Int
        public let bias: Double?
        public let mae: Double?
        public let rmse: Double?
        public let mapePct: Double?
        public let mdapePct: Double?
        /// Estimate over actual.
        public let typicalRatio: Double?
        public let nUnitsRatio: Int
        public let coveragePct: Double?
        public let meanWidth: Double?
        public let quantiles: [Quantile]
        init(_ j: JSON) {
            nUnits = Int(j.int("n_units") ?? 0); bias = j.double("bias"); mae = j.double("mae"); rmse = j.double("rmse")
            mapePct = j.double("mape_pct"); mdapePct = j.double("mdape_pct")
            typicalRatio = j.double("typical_ratio"); nUnitsRatio = Int(j.int("n_units_ratio") ?? 0)
            coveragePct = j.double("coverage_pct"); meanWidth = j.double("mean_width")
            quantiles = j.list("quantiles").map(Quantile.init)
        }
    }

    /// One set of requests: a predictor overall, or one value of a breakdown (`key`).
    public struct Group: Equatable, Sendable {
        public let key: String
        public let nUnits: Int
        public let nPending: Int
        public let lowSample: Bool
        public let scores: [String: Score]
        public let accuracy: Accuracy?
        init(_ j: JSON) {
            key = j.str("key"); nUnits = Int(j.int("n_units") ?? 0); nPending = Int(j.int("n_pending") ?? 0)
            lowSample = j["low_sample"] as? Bool ?? false
            scores = j.obj("scores").compactMapValues { ($0 as? JSON).map(Score.init) }
            accuracy = (j["forecast"] as? JSON).map(Accuracy.init)
        }

        /// How many requests a 0-or-1 score (`interval_hit`, `q50_hit`, `q85_hit`) was 1 for, and of how many it was known.
        public func hits(_ score: String) -> (hit: Int, of: Int)? {
            guard let s = scores[score], let mean = s.mean, s.nUnits > 0 else { return nil }
            return (Int((mean * Double(s.nUnits)).rounded()), s.nUnits)
        }
    }

    /// One forecasting method ("delivery.expected_finish@1") overall and broken down by stage, type, month and so on.
    public struct Variant: Equatable, Sendable {
        public let name: String
        public let overall: Group
        public let by: [String: [Group]]
        init(_ j: JSON) {
            name = j.str("variant"); overall = Group(j.obj("overall"))
            by = j.obj("by").compactMapValues { ($0 as? [JSON])?.map(Group.init) }
        }
    }

    /// Method B against method A on the same requests, for one score.
    public struct Comparison: Equatable, Sendable {
        public let a: String
        public let b: String
        public let metric: String
        public let nUnits: Int
        public let winsB: Int
        public let lossesB: Int
        public let ties: Int
        public let lowSample: Bool
        init(_ j: JSON) {
            a = j.str("a"); b = j.str("b"); metric = j.str("metric"); nUnits = Int(j.int("n_units") ?? 0)
            winsB = Int(j.int("wins_b") ?? 0); lossesB = Int(j.int("losses_b") ?? 0); ties = Int(j.int("ties") ?? 0)
            lowSample = j["low_sample"] as? Bool ?? false
        }
    }

    /// What was scored for one thing forecast: `remaining_sec`, `request_cost_usd` or `piece_cost_usd`.
    public struct Target: Equatable, Sendable {
        public let target: String
        public let variants: [Variant]
        public let comparisons: [Comparison]
        init(_ j: JSON) {
            target = j.str("target")
            let report = j.obj("report")
            variants = report.list("variants").map(Variant.init)
            comparisons = report.list("comparisons").map(Comparison.init)
        }

        public func variant(_ name: String) -> Variant? { variants.first { $0.name == name } }
    }

    /// The estimate against what delivered requests cost, per request, split by stage.
    public struct CostGap: Equatable, Sendable {
        public let requests: Int
        public let estimateUSD: Double
        public let actualUSD: Double
        public let buildingUSD: Double
        public let reworkUSD: Double
        public let planningUSD: Double
        public let checkingUSD: Double
        public let afterDeliveryUSD: Double
        init(_ j: JSON) {
            requests = Int(j.int("requests") ?? 0); estimateUSD = j.double("estimate_usd") ?? 0; actualUSD = j.double("actual_usd") ?? 0
            buildingUSD = j.double("building_usd") ?? 0; reworkUSD = j.double("rework_usd") ?? 0
            planningUSD = j.double("planning_usd") ?? 0; checkingUSD = j.double("checking_usd") ?? 0
            afterDeliveryUSD = j.double("after_delivery_usd") ?? 0
        }
    }

    public struct Counts: Equatable, Sendable {
        public let delivered: Int
        init(_ j: JSON) { delivered = Int(j.int("delivered") ?? 0) }
    }

    public let period: String
    public let from: String
    public let to: String
    public let targets: [Target]
    /// Nil when no delivered request had an estimate to compare.
    public let costGap: CostGap?
    public let counts: Counts
    public let notes: [String]

    public init(_ j: JSON) {
        period = j.str("period"); from = j.str("from"); to = j.str("to")
        targets = j.list("targets").map(Target.init)
        costGap = (j["cost_gap"] as? JSON).map(CostGap.init).flatMap { $0.requests > 0 ? $0 : nil }
        counts = Counts(j.obj("counts")); notes = j.strings("notes")
    }

    public func target(_ name: String) -> Target? { targets.first { $0.target == name } }

    /// The finish forecast in use, and the one being tried out.
    public var currentFinish: Variant? { target(ForecastFormat.finishTarget)?.variant(ForecastFormat.currentFinish) }

    /// The paired comparison of the new finish forecast with the current one, on how far off each was.
    public var finishComparison: Comparison? {
        target(ForecastFormat.finishTarget)?.comparisons.first { $0.metric == "abs_error" && $0.b == ForecastFormat.newFinish }
    }

    /// The estimate for requests, as recorded in the ledger.
    public var requestCost: Variant? { target(ForecastFormat.requestCostTarget)?.variant(ForecastFormat.recordedCost) }

    /// No request has a forecast to score: nothing to draw but the counts.
    public var isEmpty: Bool { targets.allSatisfy { $0.variants.allSatisfy { $0.overall.nUnits == 0 } } && costGap == nil }
}

public enum ForecastFormat {
    public static let finishTarget = "remaining_sec"
    public static let requestCostTarget = "request_cost_usd"
    public static let currentFinish = "delivery.expected_finish@1"
    public static let newFinish = "delivery.remaining@2"
    public static let recordedCost = "factory.estimate@1"

    /// Said after a sentence built on fewer requests than a firm conclusion needs.
    public static let fewRequests = "Too few requests to be sure."

    public static let noCost = "No finished requests with a known cost and an estimate yet."
    public static let noFinish = "No finished requests with a finish-date forecast yet."

    /// "Requests cost about 1.4 times their estimate. 7 of 12 landed inside the estimated range."
    /// The report's typical ratio is estimate over actual, so the multiple of the estimate is its inverse; a ratio that is not
    /// above zero cannot be turned around and means there is nothing to say yet.
    public static func costSentence(_ v: ForecastReport.Variant?) -> String {
        guard let v, let acc = v.overall.accuracy, let ratio = acc.typicalRatio, ratio > 0, ratio.isFinite else { return noCost }
        let multiple = BusinessFormat.trim(1 / ratio)
        var s = multiple == "1" ? "Requests cost about what was estimated." : "Requests cost about \(multiple) times their estimate."
        if let h = v.overall.hits("interval_hit") { s += " \(h.hit) of \(h.of) landed inside the estimated range." }
        return v.overall.lowSample ? s + " " + fewRequests : s
    }

    /// "The likely finish date held for 6 of 11 requests; the latest date held for 9 of 11."
    public static func finishSentence(_ v: ForecastReport.Variant?) -> String {
        guard let g = v?.overall, let likely = g.hits("q50_hit"), let latest = g.hits("q85_hit") else { return noFinish }
        let s = "The likely finish date held for \(likely.hit) of \(likely.of) requests; the latest date held for \(latest.hit) of \(latest.of)."
        return g.lowSample ? s + " " + fewRequests : s
    }

    /// Which way finish forecasts missed: bias above zero means the forecast was later than the real finish.
    public static func finishSide(_ bias: Double?) -> String {
        guard let bias, bias != 0 else { return "neither earlier nor later" }
        return bias > 0 ? "later" : "earlier"
    }

    /// "On average a forecast was 1.5 days off, usually later than the real finish (11 requests)."
    public static func finishError(_ acc: ForecastReport.Accuracy?) -> String? {
        guard let acc, let mae = acc.mae else { return nil }
        return "On average a forecast was \(BusinessFormat.duration(mae)) off, usually \(finishSide(acc.bias)) than the real finish (\(requests(acc.nUnits)))."
    }

    /// "closer to the real finish for 8 of 11 requests (further for 2, the same for 1)", for the tried-out forecast.
    public static func comparisonSentence(_ c: ForecastReport.Comparison?) -> String? {
        guard let c, c.nUnits > 0 else { return nil }
        let s = "The new forecast was closer to the real finish than the current one for \(c.winsB) of \(requests(c.nUnits)) (further for \(c.lossesB), the same for \(c.ties))."
        return c.lowSample ? s + " " + fewRequests : s
    }

    /// "1 request", "12 requests".
    public static func requests(_ n: Int) -> String { "\(n) request\(n == 1 ? "" : "s")" }

    /// How many finished requests the figures rest on. Open, cancelled and left-out requests are the server's notes.
    public static func finishedNote(_ c: ForecastReport.Counts) -> String {
        c.delivered == 0 ? "No request has finished in this period." : "The figures rest on \(requests(c.delivered)) that finished in this period."
    }

    /// A stage, type or month in plain words.
    public static func label(_ key: String) -> String {
        switch key {
        case "": return "Not set"
        case "awaiting_approval": return "Waiting for your approval"
        case "building_late": return "Building, more than half done"
        case "integrating": return "Putting it together"
        case "at_plan": return "When the plan was approved"
        case "at_start": return "When the task started"
        case "revised": return "Revised later"
        default:
            let words = key.replacingOccurrences(of: "_", with: " ")
            return words.prefix(1).uppercased() + words.dropFirst()
        }
    }

    /// What a target is, in words.
    public static func targetTitle(_ target: String) -> String {
        switch target {
        case finishTarget: return "Finish date"
        case requestCostTarget: return "Cost of a request"
        case "piece_cost_usd": return "Cost of a task"
        default: return label(target)
        }
    }

    /// A size of error in the target's unit: a time or an amount of money, or "No data".
    public static func amount(_ v: Double?, isCost: Bool) -> String {
        guard let v, v.isFinite else { return QualityFormat.noData }
        return isCost ? BusinessFormat.money(abs(v)) : BusinessFormat.duration(abs(v))
    }

    /// Whose miss it was, with the size: "Forecast 1.5 days too late", "Estimate $3.20 too high", or "On target" at zero.
    /// Bias is predicted minus actual, so above zero the forecast finish was later than the real one and the estimate higher.
    public static func bias(_ v: Double?, isCost: Bool) -> String {
        guard let v, v.isFinite else { return QualityFormat.noData }
        if v == 0 { return "On target" }
        let size = amount(v, isCost: isCost)
        if isCost { return "Estimate \(size) too \(v > 0 ? "high" : "low")" }
        return "Forecast \(size) too \(v > 0 ? "late" : "early")"
    }

    /// "62%", or "No data".
    public static func percent(_ v: Double?) -> String { QualityFormat.percent(v) }

    /// "0.7x", or "No data".
    public static func ratio(_ v: Double?) -> String { v.map { BusinessFormat.ratio($0) } ?? QualityFormat.noData }

    /// How a stated quantile held up: "85% (70% to 94%)", or "No data" when there are too few requests.
    public static func calibration(_ q: ForecastReport.Quantile) -> String {
        guard let o = q.observedPct else { return QualityFormat.noData }
        guard let lo = q.observedLowPct, let hi = q.observedHighPct else { return percent(o) }
        return "\(percent(o)) (\(percent(lo)) to \(percent(hi)))"
    }
}

/// Which parts of the Forecasts tab an audience sees: everyone gets the plain sections, the metric tables are for engineers.
extension UserAudience {
    public var showsForecastMetrics: Bool { self == .engineer }
}
