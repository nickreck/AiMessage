import Foundation

/// A forecast report for the preview pages "fixture:analytics:forecasts" and "fixture:analytics:forecasts:empty" of Snapshot
/// (preview builds only), shaped like GET /v1/analytics/forecasts. The empty one is a period with nothing finished: every number
/// is null, as the daemon sends it. The notes are in the shapes internal/eval/kit/forecasts.go sends.
public enum ForecastFixture {
    public static func report(empty: Bool) -> JSON {
        if empty { return emptyReport }
        let hour = 3600.0, day = 86_400.0
        func score(_ mean: Double, _ units: Int) -> JSON { ["mean": mean, "n_units": units] }
        func quantile(_ p: Double, observed: Double?, low: Double?, high: Double?, pinball: Double, units: Int) -> JSON {
            ["p": p, "name": "q\(Int(p * 100))", "observed_pct": observed ?? NSNull(), "observed_low_pct": low ?? NSNull(),
             "observed_high_pct": high ?? NSNull(), "pinball": pinball, "n_units": units, "n_indeterminate": 1]
        }
        func accuracy(_ units: Int, bias: Double, mae: Double, rmse: Double, ratio: Double?, coverage: Double? = nil, quantiles: [JSON] = []) -> JSON {
            ["n_units": units, "bias": bias, "mae": mae, "rmse": rmse, "mape_pct": 38.0, "mdape_pct": 31.0, "typical_ratio": ratio ?? NSNull(),
             "n_units_ratio": units, "coverage_pct": coverage ?? NSNull(), "mean_width": NSNull(), "quantiles": quantiles]
        }
        func group(_ key: String, _ units: Int, low: Bool, scores: JSON, _ forecast: JSON) -> JSON {
            ["key": key, "n_units": units, "n_pending": 1, "low_sample": low, "scores": scores, "forecast": forecast]
        }
        func finishGroup(_ key: String, _ units: Int, mae: Double, bias: Double, q50: Double, q85: Double, low: Bool = true) -> JSON {
            group(key, units, low: low, scores: ["q50_hit": score(q50, units), "q85_hit": score(q85, units)],
                  accuracy(units, bias: bias, mae: mae, rmse: mae * 1.3, ratio: 0.8, quantiles: [
                    quantile(0.5, observed: low ? nil : q50 * 100, low: nil, high: nil, pinball: mae / 2, units: units),
                    quantile(0.85, observed: low ? nil : q85 * 100, low: nil, high: nil, pinball: mae / 3, units: units)]))
        }
        let current: JSON = [
            "variant": ForecastFormat.currentFinish,
            "overall": finishGroup("", 11, mae: 1.5 * day, bias: 0.7 * day, q50: 6.0 / 11, q85: 9.0 / 11),
            "by": [
                "horizon": [finishGroup("planning", 11, mae: 2.4 * day, bias: 1.1 * day, q50: 0.45, q85: 0.7),
                            finishGroup("awaiting_approval", 10, mae: 2.0 * day, bias: 0.9 * day, q50: 0.5, q85: 0.8),
                            finishGroup("building", 9, mae: 1.1 * day, bias: 0.3 * day, q50: 0.55, q85: 0.88),
                            finishGroup("integrating", 6, mae: 5 * hour, bias: -hour, q50: 0.67, q85: 1)],
                "type": [finishGroup("feature", 7, mae: 1.9 * day, bias: day, q50: 0.57, q85: 0.86),
                         finishGroup("bug_fix", 4, mae: 0.6 * day, bias: 0.1 * day, q50: 0.75, q85: 1)],
                "month": [finishGroup("2026-11", 5, mae: 1.8 * day, bias: 0.9 * day, q50: 0.4, q85: 0.8),
                          finishGroup("2026-12", 6, mae: 1.2 * day, bias: 0.5 * day, q50: 0.67, q85: 0.83)],
            ] as JSON,
        ]
        let tried: JSON = ["variant": ForecastFormat.newFinish, "overall": finishGroup("", 11, mae: 1.1 * day, bias: 0.2 * day, q50: 0.64, q85: 0.91), "by": [String: Any]()]
        let comparison: JSON = ["a": ForecastFormat.currentFinish, "b": ForecastFormat.newFinish, "metric": "abs_error", "source": "score", "better": "lower",
                                "n_units": 11, "n_pairs": 40, "wins_b": 8, "losses_b": 2, "ties": 1, "low_sample": false]
        let cost: JSON = [
            "variant": ForecastFormat.recordedCost,
            "overall": group("", 12, low: false, scores: ["interval_hit": score(7.0 / 12, 12)],
                             accuracy(12, bias: -9.4, mae: 12.1, rmse: 15.3, ratio: 1 / 1.4, coverage: 58.3)),
            "by": [
                "horizon": [group("at_plan", 12, low: false, scores: ["interval_hit": score(7.0 / 12, 12)], accuracy(12, bias: -9.4, mae: 12.1, rmse: 15.3, ratio: 1 / 1.4, coverage: 58.3))],
            ] as JSON,
        ]
        return [
            "period": "month", "from": "2026-12-01", "to": "2026-12-31", "previous_from": "2026-11-01", "previous_to": "2026-11-30",
            "as_of": "2026-12-20T12:00:00Z", "provenance": "recorded",
            "targets": [
                ["target": "remaining_sec", "report": ["variants": [current, tried], "comparisons": [comparison], "notes": [String]()] as JSON, "previous": [JSON]()],
                ["target": "request_cost_usd", "report": ["variants": [cost], "comparisons": [JSON](), "notes": [String]()] as JSON, "previous": [JSON]()],
                ["target": "piece_cost_usd", "report": ["variants": [JSON](), "comparisons": [JSON](), "notes": [String]()] as JSON, "previous": [JSON]()],
            ] as [JSON],
            "cost_gap": ["requests": 12, "estimate_usd": 31.5, "actual_usd": 44.1, "building_usd": 29.0, "rework_usd": 8.3, "planning_usd": 4.2,
                         "checking_usd": 2.6, "after_delivery_usd": 1.4] as JSON,
            "counts": ["delivered": 12, "open_pending": 3, "cancelled_excluded": 1, "no_forecast": 0, "no_ledger": 0, "unpriced_excluded": 0,
                       "piece_not_merged_excluded": 0] as JSON,
            "notes": ["3 requests are still in progress: their forecasts are scored when they finish, except those already known to have been missed.",
                      "1 request was cancelled and left out of every number."],
        ]
    }

    private static var emptyReport: JSON {
        let nothing: JSON = ["report": ["variants": [JSON](), "comparisons": [JSON](), "notes": [String]()] as JSON, "previous": [JSON]()]
        return [
            "period": "month", "from": "2026-12-01", "to": "2026-12-31", "previous_from": "2026-11-01", "previous_to": "2026-11-30",
            "as_of": "2026-12-20T12:00:00Z", "provenance": "recorded",
            "targets": ["remaining_sec", "request_cost_usd", "piece_cost_usd"].map { nothing.merging(["target": $0]) { a, _ in a } },
            "cost_gap": NSNull(),
            "counts": ["delivered": 0, "open_pending": 0, "cancelled_excluded": 0, "no_forecast": 0, "no_ledger": 0, "unpriced_excluded": 0,
                       "piece_not_merged_excluded": 0] as JSON,
            "notes": ["No forecasts have been recorded yet. They are recorded as requests make progress; a backtest replays earlier history to show how forecasts made then would have done."],
        ]
    }
}
