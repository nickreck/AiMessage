import AgentKit
import SwiftUI

// MARK: Panel

/// The Analytics window's Forecasts tab: loads the report for the chosen period and draws it. When the report cannot be made
/// (no Python, or the forecast store would not open) the daemon's own plain sentence is shown.
struct ForecastPanel: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.analyticsCache) private var cache
    let period: AnalyticsPeriod
    let page: Int
    @State private var report: ForecastReport?
    @State private var loading = false
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ErrorLine(text: error)
            if let report {
                ForecastReportBody(report: report, audience: model.audience)
            } else if loading {
                ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
            }
        }
        .task(id: "\(period.rawValue)-\(page)") { await load() }
    }

    private func load() async {
        if SnapshotFixture.useFixtures { report = ForecastReport(ForecastFixture.report(empty: SnapshotFixture.emptyPeriod)); return }
        loading = true; error = ""
        // A cancelled load is followed by the next one, which owns the spinner.
        defer { if !Task.isCancelled { loading = false } }
        do { report = ForecastReport(try await model.cachedJSON(AnalyticsPaths.forecasts(period, page: page), cache: cache)) }
        catch {
            if isCancellation(error) { return }
            report = nil
            self.error = errorText(error)
        }
    }
}

// MARK: Body

struct ForecastReportBody: View {
    let report: ForecastReport
    let audience: UserAudience

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            headline
            costGap
            breakdown("By stage when the forecast was made", note: "How far off the finish date was, depending on how far along the request was.", key: "horizon")
            breakdown("By type of work", note: "Some kinds of work are harder to forecast than others. This shows where they differ, not why.", key: "type")
            breakdown("Month by month", note: "Whether the finish dates are getting closer.", key: "month")
            triedOut
            if audience.showsForecastMetrics { metrics }
            notes
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // MARK: Headline

    private var headline: some View {
        ReportSection("How close the forecasts came", note: report.isEmpty
                      ? "Not enough finished requests yet."
                      : "Each request counts once, however many times it was forecast.") {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                Text(ForecastFormat.costSentence(report.requestCost)).font(AppFont.body)
                Text(ForecastFormat.finishSentence(report.currentFinish)).font(AppFont.body)
                if let line = ForecastFormat.finishError(report.currentFinish?.overall.accuracy) { Text(line).font(AppFont.body) }
                Text(ForecastFormat.finishedNote(report.counts)).font(AppFont.meta).foregroundStyle(.secondary)
            }
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: Cost gap

    @ViewBuilder private var costGap: some View {
        ReportSection("Estimate against what it cost", note: "Per finished request, on average. What was spent after delivery is not counted.") {
            if let g = report.costGap {
                ReportGrid(minimum: 150) {
                    ReportFigure(label: "Estimated", value: BusinessFormat.money(g.estimateUSD), note: ForecastFormat.requests(g.requests))
                    ReportFigure(label: "Spent", value: BusinessFormat.money(g.actualUSD), note: "in total")
                    ReportFigure(label: "Building", value: BusinessFormat.money(g.buildingUSD), note: "first attempts")
                    ReportFigure(label: "Redoing work", value: BusinessFormat.money(g.reworkUSD), note: "after a review")
                    ReportFigure(label: "Planning", value: BusinessFormat.money(g.planningUSD))
                    ReportFigure(label: "Checking", value: BusinessFormat.money(g.checkingUSD))
                }
            } else {
                Text("No finished request has both an estimate and a known cost yet.").font(AppFont.body).foregroundStyle(.secondary)
            }
        }
    }

    // MARK: Breakdowns

    @ViewBuilder private func breakdown(_ title: String, note: String, key: String) -> some View {
        let groups = report.currentFinish?.by[key] ?? []
        ReportSection(title, note: note) {
            if groups.isEmpty {
                Text("No finished requests to break down yet.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: AppSpacing.page, verticalSpacing: AppSpacing.md) {
                    GridRow {
                        ForEach(["", "Requests", "Off by", "Likely date held", "Latest date held"], id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
                    }
                    Divider().gridCellUnsizedAxes(.horizontal)
                    ForEach(groups, id: \.key) { g in
                        GridRow {
                            Text(ForecastFormat.label(g.key)).font(AppFont.body).lineLimit(1)
                            Text(g.lowSample ? "\(g.nUnits) (few)" : "\(g.nUnits)").font(AppFont.body).monospacedDigit()
                            Text(ForecastFormat.amount(g.accuracy?.mae, isCost: false)).font(AppFont.body).monospacedDigit()
                            held(g.hits("q50_hit"))
                            held(g.hits("q85_hit"))
                        }
                    }
                }
            }
        }
    }

    private func held(_ h: (hit: Int, of: Int)?) -> some View {
        Text(h.map { "\($0.hit) of \($0.of)" } ?? QualityFormat.noData).font(AppFont.body).monospacedDigit().foregroundStyle(h == nil ? .tertiary : .primary)
    }

    // MARK: Tried out

    @ViewBuilder private var triedOut: some View {
        if let line = ForecastFormat.comparisonSentence(report.finishComparison) {
            ReportSection("A new way of forecasting finish dates is being tried out",
                          note: "It makes its forecasts quietly alongside the current ones, so the two can be compared on the same requests.") {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    Text(line).font(AppFont.body)
                    if let own = ForecastFormat.finishError(report.target(ForecastFormat.finishTarget)?.variant(ForecastFormat.newFinish)?.overall.accuracy) {
                        Text(own).font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: Metrics (engineers)

    private var metrics: some View {
        ReportSection("The numbers behind it", note: "Error is forecast minus actual. Calibration is how often the real value came in at or under a stated date; it should match the percentage.") {
            VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                ForEach(report.targets.filter { !$0.variants.isEmpty }, id: \.target) { t in
                    ForEach(t.variants, id: \.name) { v in MetricTable(target: t.target, variant: v) }
                }
                if report.targets.allSatisfy({ $0.variants.isEmpty }) {
                    Text("Nothing has been scored yet.").font(AppFont.body).foregroundStyle(.secondary)
                }
            }
        }
    }

    // MARK: Notes

    @ViewBuilder private var notes: some View {
        if !report.notes.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                ForEach(report.notes, id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
            }
        }
    }
}

/// One method's accuracy figures for one thing forecast.
private struct MetricTable: View {
    let target: String
    let variant: ForecastReport.Variant

    private var isCost: Bool { target != ForecastFormat.finishTarget }

    var body: some View {
        let g = variant.overall, a = g.accuracy
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("\(ForecastFormat.targetTitle(target)): \(variant.name)").font(AppFont.label)
            Grid(alignment: .leading, horizontalSpacing: AppSpacing.page, verticalSpacing: AppSpacing.sm) {
                row("Requests", "\(g.nUnits)" + (g.lowSample ? " (too few to be sure)" : ""))
                row("Bias", ForecastFormat.bias(a?.bias, isCost: isCost))
                row("Typical miss (MAE)", ForecastFormat.amount(a?.mae, isCost: isCost))
                row("Root mean squared error", ForecastFormat.amount(a?.rmse, isCost: isCost))
                row("Typical ratio, estimate to actual", ForecastFormat.ratio(a?.typicalRatio))
                row("Inside the range", ForecastFormat.percent(a?.coveragePct))
                ForEach(a?.quantiles ?? [], id: \.p) { q in
                    row("Calibration at \(Int((q.p * 100).rounded()))%", ForecastFormat.calibration(q))
                    row("Pinball loss at \(Int((q.p * 100).rounded()))%", ForecastFormat.amount(q.pinball, isCost: isCost))
                }
                row("Still open (not scored)", "\(g.nPending)")
            }
        }
    }

    private func row(_ label: String, _ value: String) -> some View {
        GridRow {
            Text(label).font(AppFont.body).foregroundStyle(.secondary)
            Text(value).font(AppFont.body).monospacedDigit()
        }
    }
}
