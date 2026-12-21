import XCTest
@testable import AgentKit

final class ForecastReportTests: XCTestCase {
    private func score(_ mean: Double?, _ units: Int) -> JSON { ["mean": mean ?? NSNull(), "n_units": units] }

    private func group(units: Int, low: Bool = false, scores: JSON = [:], forecast: JSON? = nil) -> JSON {
        ["key": "", "n_units": units, "n_pending": 1, "low_sample": low, "scores": scores, "forecast": forecast ?? NSNull()]
    }

    private func variant(_ name: String, _ overall: JSON, by: JSON = [:]) -> JSON { ["variant": name, "overall": overall, "by": by] }

    private func target(_ name: String, variants: [JSON] = [], comparisons: [JSON] = []) -> JSON {
        ["target": name, "report": ["variants": variants, "comparisons": comparisons, "notes": [String]()] as JSON, "previous": [JSON]()]
    }

    private func report(targets: [JSON], costGap: Any = NSNull()) -> JSON {
        ["period": "month", "from": "2026-12-01", "to": "2026-12-31", "targets": targets, "cost_gap": costGap,
         "counts": ["delivered": 12, "open_pending": 3, "cancelled_excluded": 1] as JSON, "notes": ["A note from the server."]]
    }

    private func costVariant(ratio: Double?, hits: Double = 7.0 / 12, low: Bool = false) -> JSON {
        variant(ForecastFormat.recordedCost, group(units: 12, low: low, scores: ["interval_hit": score(hits, 12)],
                                                   forecast: ["n_units": 12, "typical_ratio": ratio ?? NSNull(), "n_units_ratio": 12]))
    }

    private func finishVariant(q50: Double?, q85: Double?, low: Bool = false, forecast: JSON? = nil) -> JSON {
        variant(ForecastFormat.currentFinish, group(units: 11, low: low, scores: ["q50_hit": score(q50, 11), "q85_hit": score(q85, 11)], forecast: forecast))
    }

    // MARK: Decoding

    func testParsesAFullReport() {
        let comparison: JSON = ["a": ForecastFormat.currentFinish, "b": ForecastFormat.newFinish, "metric": "abs_error", "n_units": 11,
                                "wins_b": 8, "losses_b": 2, "ties": 1, "low_sample": false]
        let quantile: JSON = ["p": 0.85, "observed_pct": 80.0, "observed_low_pct": 55.0, "observed_high_pct": 93.0, "pinball": 3600.0, "n_units": 11, "n_indeterminate": 1]
        let fc: JSON = ["n_units": 11, "bias": 86400.0, "mae": 129600.0, "rmse": 150000.0, "typical_ratio": 0.8, "n_units_ratio": 11,
                        "coverage_pct": NSNull(), "quantiles": [quantile]]
        let r = ForecastReport(report(targets: [
            target("remaining_sec", variants: [finishVariant(q50: 6.0 / 11, q85: 9.0 / 11, forecast: fc)], comparisons: [comparison]),
            target("request_cost_usd", variants: [costVariant(ratio: 1 / 1.4)]),
        ], costGap: ["requests": 12, "estimate_usd": 31.5, "actual_usd": 44.1, "building_usd": 29.0, "rework_usd": 8.3,
                     "planning_usd": 4.2, "checking_usd": 2.6, "after_delivery_usd": 1.4] as JSON))
        XCTAssertEqual(r.period, "month")
        XCTAssertEqual(r.counts.delivered, 12)
        XCTAssertEqual(r.targets.map(\.target), ["remaining_sec", "request_cost_usd"])
        XCTAssertEqual(r.notes, ["A note from the server."])
        XCTAssertEqual(r.costGap?.reworkUSD, 8.3)
        XCTAssertEqual(r.costGap?.afterDeliveryUSD, 1.4)
        let acc = r.currentFinish?.overall.accuracy
        XCTAssertEqual(acc?.bias, 86400)
        XCTAssertNil(acc?.coveragePct)
        XCTAssertEqual(acc?.quantiles.first?.observedHighPct, 93)
        XCTAssertEqual(r.finishComparison?.winsB, 8)
        XCTAssertNotNil(r.requestCost)
        XCTAssertFalse(r.isEmpty)
    }

    func testAnEmptyReportDecodesWithEveryOptionalNullOrMissing() {
        let r = ForecastReport(report(targets: ["remaining_sec", "request_cost_usd", "piece_cost_usd"].map { target($0) }))
        XCTAssertEqual(r.targets.count, 3)
        XCTAssertNil(r.costGap)
        XCTAssertNil(r.currentFinish)
        XCTAssertNil(r.finishComparison)
        XCTAssertTrue(r.isEmpty)
        let bare = ForecastReport([:])
        XCTAssertTrue(bare.targets.isEmpty)
        XCTAssertNil(bare.costGap)
        XCTAssertEqual(bare.counts, ForecastReport.Counts([:]))
        XCTAssertTrue(bare.isEmpty)
    }

    func testACostGapWithNoRequestsIsNoCostGap() {
        XCTAssertNil(ForecastReport(report(targets: [], costGap: ["requests": 0, "estimate_usd": 0.0] as JSON)).costGap)
    }

    func testAGroupWithNullNumbersDecodesToNil() {
        let g = ForecastReport.Group(group(units: 0, low: true, scores: ["q50_hit": score(nil, 0)], forecast: ["n_units": 0, "bias": NSNull(), "mae": NSNull()]))
        XCTAssertNil(g.accuracy?.bias)
        XCTAssertNil(g.accuracy?.mae)
        XCTAssertNil(g.hits("q50_hit"))
        XCTAssertNil(g.hits("missing"))
        XCTAssertTrue(g.lowSample)
    }

    // MARK: Sentences

    func testCostSentenceOver() {
        let s = ForecastFormat.costSentence(ForecastReport(report(targets: [target("request_cost_usd", variants: [costVariant(ratio: 1 / 1.4)])])).requestCost)
        XCTAssertEqual(s, "Requests cost about 1.4 times their estimate. 7 of 12 landed inside the estimated range.")
    }

    func testCostSentenceUnder() {
        let s = ForecastFormat.costSentence(ForecastReport(report(targets: [target("request_cost_usd", variants: [costVariant(ratio: 2)])])).requestCost)
        XCTAssertEqual(s, "Requests cost about 0.5 times their estimate. 7 of 12 landed inside the estimated range.")
    }

    func testCostSentenceExact() {
        let s = ForecastFormat.costSentence(ForecastReport(report(targets: [target("request_cost_usd", variants: [costVariant(ratio: 1)])])).requestCost)
        XCTAssertEqual(s, "Requests cost about what was estimated. 7 of 12 landed inside the estimated range.")
    }

    func testCostSentenceLowSampleSaysSo() {
        let s = ForecastFormat.costSentence(ForecastReport(report(targets: [target("request_cost_usd", variants: [costVariant(ratio: 0.5, low: true)])])).requestCost)
        XCTAssertTrue(s.hasSuffix(" Too few requests to be sure."), s)
        XCTAssertTrue(s.contains("2 times"), s)
    }

    func testCostSentenceWithoutARangeSaysNothingAboutIt() {
        let v = variant(ForecastFormat.recordedCost, group(units: 3, forecast: ["n_units": 3, "typical_ratio": 0.5, "n_units_ratio": 3]))
        XCTAssertEqual(ForecastFormat.costSentence(ForecastReport(report(targets: [target("request_cost_usd", variants: [v])])).requestCost),
                       "Requests cost about 2 times their estimate.")
    }

    func testCostSentenceWithNothingToShow() {
        XCTAssertEqual(ForecastFormat.costSentence(nil), ForecastFormat.noCost)
        for ratio in [nil, 0.0, -1.0, Double.nan, Double.infinity] as [Double?] {
            let v = ForecastReport.Variant(costVariant(ratio: ratio))
            XCTAssertEqual(ForecastFormat.costSentence(v), ForecastFormat.noCost, "\(String(describing: ratio))")
        }
        let none = ForecastReport.Variant(variant(ForecastFormat.recordedCost, group(units: 0)))
        XCTAssertEqual(ForecastFormat.costSentence(none), ForecastFormat.noCost)
    }

    func testFinishSentence() {
        let v = ForecastReport.Variant(finishVariant(q50: 6.0 / 11, q85: 9.0 / 11))
        XCTAssertEqual(ForecastFormat.finishSentence(v), "The likely finish date held for 6 of 11 requests; the latest date held for 9 of 11.")
        let low = ForecastReport.Variant(finishVariant(q50: 6.0 / 11, q85: 9.0 / 11, low: true))
        XCTAssertTrue(ForecastFormat.finishSentence(low).hasSuffix(" Too few requests to be sure."))
    }

    func testFinishSentenceWithNulls() {
        XCTAssertEqual(ForecastFormat.finishSentence(nil), ForecastFormat.noFinish)
        XCTAssertEqual(ForecastFormat.finishSentence(ForecastReport.Variant(finishVariant(q50: nil, q85: 0.5))), ForecastFormat.noFinish)
        XCTAssertEqual(ForecastFormat.finishSentence(ForecastReport.Variant(finishVariant(q50: 0.5, q85: nil))), ForecastFormat.noFinish)
    }

    func testFinishErrorSaysWhichWayItMissed() {
        func acc(_ bias: Double?) -> ForecastReport.Accuracy { ForecastReport.Accuracy(["n_units": 1, "mae": 86400.0, "bias": bias ?? NSNull()]) }
        XCTAssertEqual(ForecastFormat.finishError(acc(100)), "On average a forecast was 24 hrs off, usually later than the real finish (1 request).")
        XCTAssertTrue(ForecastFormat.finishError(acc(-100))!.contains("usually earlier than"))
        XCTAssertTrue(ForecastFormat.finishError(acc(0))!.contains("usually neither earlier nor later than"))
        XCTAssertTrue(ForecastFormat.finishError(acc(nil))!.contains("usually neither earlier nor later than"))
        XCTAssertNil(ForecastFormat.finishError(ForecastReport.Accuracy(["n_units": 0, "mae": NSNull()])))
        XCTAssertNil(ForecastFormat.finishError(nil))
    }

    func testComparisonSentence() {
        let c = ForecastReport.Comparison(["a": "x", "b": "y", "metric": "abs_error", "n_units": 11, "wins_b": 8, "losses_b": 2, "ties": 1, "low_sample": true])
        XCTAssertEqual(ForecastFormat.comparisonSentence(c),
                       "The new forecast was closer to the real finish than the current one for 8 of 11 requests (further for 2, the same for 1). Too few requests to be sure.")
        XCTAssertNil(ForecastFormat.comparisonSentence(ForecastReport.Comparison(["n_units": 0])))
        XCTAssertNil(ForecastFormat.comparisonSentence(nil))
    }

    func testTheComparisonIsTheAbsErrorOneForTheNewForecast() {
        let other: JSON = ["a": "x", "b": ForecastFormat.newFinish, "metric": "q50_pinball", "n_units": 5]
        let wanted: JSON = ["a": ForecastFormat.currentFinish, "b": ForecastFormat.newFinish, "metric": "abs_error", "n_units": 9]
        XCTAssertEqual(ForecastReport(report(targets: [target("remaining_sec", comparisons: [other, wanted])])).finishComparison?.nUnits, 9)
        XCTAssertNil(ForecastReport(report(targets: [target("remaining_sec", comparisons: [other])])).finishComparison)
    }

    // MARK: Words and tables

    func testFinishedNoteOnlyStatesWhatTheServerNotesDoNot() {
        XCTAssertEqual(ForecastFormat.finishedNote(ForecastReport.Counts(["delivered": 12, "open_pending": 3])),
                       "The figures rest on 12 requests that finished in this period.")
        XCTAssertEqual(ForecastFormat.finishedNote(ForecastReport.Counts(["delivered": 1])), "The figures rest on 1 request that finished in this period.")
        XCTAssertEqual(ForecastFormat.finishedNote(ForecastReport.Counts([:])), "No request has finished in this period.")
    }

    func testLabelsAreInPlainWords() {
        XCTAssertEqual(ForecastFormat.label("awaiting_approval"), "Waiting for your approval")
        XCTAssertEqual(ForecastFormat.label("bug_fix"), "Bug fix")
        XCTAssertEqual(ForecastFormat.label(""), "Not set")
        XCTAssertEqual(ForecastFormat.targetTitle("piece_cost_usd"), "Cost of a task")
    }

    func testAmountsAndBiasNeverShowNanOrAZero() {
        XCTAssertEqual(ForecastFormat.amount(nil, isCost: true), "No data")
        XCTAssertEqual(ForecastFormat.amount(.nan, isCost: false), "No data")
        XCTAssertEqual(ForecastFormat.amount(.infinity, isCost: false), "No data")
        XCTAssertEqual(ForecastFormat.amount(7200, isCost: false), "2 hrs")
        XCTAssertEqual(ForecastFormat.amount(-3.2, isCost: true), "$3.20")
        XCTAssertEqual(ForecastFormat.bias(86400 * 3, isCost: false), "Forecast 3 days too late")
        XCTAssertEqual(ForecastFormat.bias(-7200, isCost: false), "Forecast 2 hrs too early")
        XCTAssertEqual(ForecastFormat.bias(3.2, isCost: true), "Estimate $3.20 too high")
        XCTAssertEqual(ForecastFormat.bias(-3.2, isCost: true), "Estimate $3.20 too low")
        XCTAssertEqual(ForecastFormat.bias(0, isCost: true), "On target")
        XCTAssertEqual(ForecastFormat.bias(nil, isCost: true), "No data")
        XCTAssertEqual(ForecastFormat.ratio(nil), "No data")
        XCTAssertEqual(ForecastFormat.ratio(0.7), "0.7x")
    }

    func testCalibrationShowsTheIntervalOrNoData() {
        func q(_ j: JSON) -> ForecastReport.Quantile { ForecastReport.Quantile(j) }
        XCTAssertEqual(ForecastFormat.calibration(q(["observed_pct": 85.0, "observed_low_pct": 70.0, "observed_high_pct": 94.0])), "85% (70% to 94%)")
        XCTAssertEqual(ForecastFormat.calibration(q(["observed_pct": 85.0])), "85%")
        XCTAssertEqual(ForecastFormat.calibration(q(["observed_pct": NSNull()])), "No data")
    }

    // MARK: Fixtures

    func testTheFullFixtureHasWhatThePageRelyOn() {
        let r = ForecastReport(ForecastFixture.report(empty: false))
        XCTAssertEqual(r.targets.map(\.target), ["remaining_sec", "request_cost_usd", "piece_cost_usd"])
        XCTAssertEqual(r.target("remaining_sec")?.variants.map(\.name), [ForecastFormat.currentFinish, ForecastFormat.newFinish])
        XCTAssertNotNil(r.finishComparison)
        XCTAssertNotNil(r.costGap)
        XCTAssertNotNil(r.requestCost)
        XCTAssertFalse(r.isEmpty)
        XCTAssertFalse(r.notes.isEmpty)
        assertPlainWords(r)
    }

    func testTheEmptyFixtureIsEmpty() {
        let r = ForecastReport(ForecastFixture.report(empty: true))
        XCTAssertEqual(r.targets.count, 3)
        XCTAssertNil(r.costGap)
        XCTAssertNil(r.finishComparison)
        XCTAssertTrue(r.isEmpty)
        assertPlainWords(r)
    }

    /// What the plain sections print: the server's notes and the stage, type and month labels carry no predictor name or jargon.
    private func assertPlainWords(_ r: ForecastReport, file: StaticString = #filePath, line: UInt = #line) {
        let labels = r.targets.flatMap(\.variants).flatMap { $0.by.values.flatMap { $0.map { ForecastFormat.label($0.key) } } }
        for text in r.notes + labels {
            XCTAssertFalse(text.contains("@"), text, file: file, line: line)
            XCTAssertFalse(text.lowercased().contains("unit"), text, file: file, line: line)
        }
    }

    // MARK: Audience and unavailable

    func testOnlyEngineersSeeTheMetricTables() {
        XCTAssertTrue(UserAudience.engineer.showsForecastMetrics)
        XCTAssertFalse(UserAudience.domainExpert.showsForecastMetrics)
        XCTAssertTrue(UserAudience(setting: "").showsForecastMetrics)
    }

    /// When Python is missing the daemon answers 503 with a plain sentence; the tab shows that sentence, not "HTTP 503".
    func testTheDaemonsSentenceIsWhatTheTabShows() {
        let body = Data(#"{"error":"Forecast accuracy needs Python 3.9 or newer, and none was found."}"#.utf8)
        let err = DaemonError.http(503, "Forecast accuracy needs Python 3.9 or newer, and none was found.", body)
        XCTAssertEqual(err.description, "Forecast accuracy needs Python 3.9 or newer, and none was found.")
        XCTAssertEqual(err.status, 503)
    }
}
