import AgentKit
import Charts
import SwiftUI

// MARK: Panel

/// The Analytics window's Quality tab: loads the report for the chosen period and draws it.
struct QualityPanel: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.analyticsCache) private var cache
    let period: AnalyticsPeriod
    let page: Int
    var onOpen: (String) -> Void
    @State private var report: QualityReport?
    @State private var loading = false
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ErrorLine(text: error)
            if let report {
                QualityReportBody(report: report, onOpen: onOpen)
            } else if loading {
                ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
            }
        }
        .task(id: "\(period.rawValue)-\(page)") { await load() }
    }

    private func load() async {
        if SnapshotFixture.useFixtures { report = QualityReport(SnapshotFixture.qualityReport); return }
        loading = true; error = ""
        // A cancelled load is followed by the next one, which owns the spinner.
        defer { if !Task.isCancelled { loading = false } }
        do { report = QualityReport(try await model.cachedJSON(AnalyticsPaths.quality(period, page: page), cache: cache)) }
        catch {
            if isCancellation(error) { return }
            report = nil
            self.error = errorText(error)
        }
    }
}

// MARK: Body

struct QualityReportBody: View {
    let report: QualityReport
    var onOpen: (String) -> Void = { _ in }

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            headline
            times
            costAndTriage
            breakdowns
            kindsOfBug
            trend
            topCommissions
            pullRequestFlow
            notes
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // MARK: Headline

    private var headline: some View {
        ReportSection("Bugs found after delivery", note: report.isEmpty
                      ? "No bug was found and no commission merged in this period."
                      : "Bugs attached to commissions, and how quickly they are put right.") {
            ReportGrid(minimum: 170) {
                ForEach(report.tiles, id: \.label) { ReportFigure(label: $0.label, value: $0.value, note: $0.note) }
            }
        }
    }

    // MARK: Times

    private var times: some View {
        let t = report.times
        let rows: [(String, QualityReport.Spread)] = [
            ("From merge to the bug being found", t.mergeToFound),
            ("From found to a fix starting", t.foundToFixStarted),
            ("From found to fixed", t.foundToFixed),
            ("From a fix merged to deployed", t.mergeToDeployed),
        ] + t.inStatus.map { ("Time spent \($0.label.lowercased())", $0.spread) }
        return ReportSection("How long things take", note: "Typical is the middle case. Nine in ten are quicker than the slow end.") {
            SpreadTable(unit: "Bugs", rows: rows)
        }
    }

    // MARK: Cost and triage

    private var costAndTriage: some View {
        let c = report.cost, g = report.triage, n = report.counts
        return ReportSection("What fixing costs, and how well bugs are sorted", note: "Fix cost is what the agents spent on the fixes.") {
            VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                StatGrid {
                    ReportStat(label: "Spent on fixes", value: BusinessFormat.money(c.totalUSD), detail: "\(c.bugsWithFix) bug\(c.bugsWithFix == 1 ? "" : "s") fixed with an agent.")
                    ReportStat(label: "Typical cost of a fix", value: QualityFormat.money(c.medianUSD), detail: "The middle case.")
                    ReportStat(label: "Fix cost against the feature", value: QualityFormat.percent(c.fixSharePct), detail: "Of what the same commissions cost to build.")
                    ReportStat(label: "Bugs per merged commission", value: QualityFormat.average(n.bugsPerMergedCommission), detail: "Among commissions merged in this period.")
                    ReportStat(label: "Bugs per 1,000 changed lines", value: QualityFormat.average(n.bugsPerThousandLines), detail: "Lines changed by those commissions.")
                    ReportStat(label: "Bugs that came back", value: QualityFormat.percent(n.reopenRatePct),
                               detail: "\(n.reopenedBugs) reopened after a fix, \(n.reopens) time\(n.reopens == 1 ? "" : "s") in all.")
                }
                Divider()
                StatGrid {
                    ReportStat(label: "Suggested fix kept", value: QualityFormat.percent(g.kindAgreementPct),
                               detail: "You started the way the assistant suggested (\(g.kindCompared) compared).")
                    ReportStat(label: "Suggested severity kept", value: QualityFormat.percent(g.severityAgreementPct),
                               detail: "You left the assistant's rating as it was (\(g.severityCompared) compared).")
                    ReportStat(label: "Suggested kind of bug kept", value: QualityFormat.percent(g.categoryAgreementPct),
                               detail: "You left the assistant's kind of bug as it was (\(g.categoryCompared) compared).")
                    ReportStat(label: "Suggested 'who it hits' kept", value: QualityFormat.percent(g.impactAgreementPct),
                               detail: "You left the assistant's 'who it hits' as it was (\(g.impactCompared) compared).")
                    ReportStat(label: "Could not be sorted", value: "\(g.failed)", detail: "Bugs the assistant could not rate or suggest a fix for.")
                }
            }
        }
    }

    // MARK: Breakdowns

    @ViewBuilder private var breakdowns: some View {
        let shown = report.breakdowns.filter { !$0.groups.isEmpty }
        ReportSection("Where the bugs come from", note: "The same bugs, grouped different ways. Fix cost is what the agents spent on them.") {
            if shown.isEmpty {
                Text("No bugs to group yet.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 300), spacing: AppSpacing.page, alignment: .topLeading)], alignment: .leading, spacing: AppSpacing.xxl) {
                    ForEach(shown, id: \.key) { breakdown($0) }
                }
            }
        }
    }

    private func breakdown(_ b: QualityReport.Breakdown) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text(b.label).font(AppFont.label)
            Grid(alignment: .leading, horizontalSpacing: AppSpacing.xl, verticalSpacing: AppSpacing.sm) {
                GridRow {
                    ForEach(["", "Bugs", "Fixed", "Fix cost"], id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
                }
                ForEach(b.groups, id: \.value) { g in
                    GridRow {
                        Text(QualityFormat.groupLabel(g.value)).font(AppFont.body).lineLimit(1)
                        Text("\(g.bugs)").font(AppFont.body).monospacedDigit()
                        Text("\(g.fixed)").font(AppFont.body).monospacedDigit()
                        Text(g.fixCostUSD > 0 ? BusinessFormat.money(g.fixCostUSD) : "-").font(AppFont.body).monospacedDigit()
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }

    // MARK: Kinds of bug

    private var kindsOfBug: some View {
        ReportSection("Kinds of bug, side by side", note: "Each kind on its own, so deployment bugs can be read apart from the rest.") {
            if report.byCategory.isEmpty {
                Text("No bugs to group yet.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: AppSpacing.xl, verticalSpacing: AppSpacing.sm) {
                    GridRow {
                        ForEach(["Kind of bug", "Found", "Fixed", "Still to fix", "Typical time to fix"], id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
                    }
                    ForEach(report.byCategory, id: \.category) { c in
                        GridRow {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(c.label).font(AppFont.body).lineLimit(1)
                                Text(c.severities.map { "\(QualityFormat.groupLabel($0.value)) \($0.bugs)" }.joined(separator: ", "))
                                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                            }
                            Text("\(c.found)").font(AppFont.body).monospacedDigit()
                            Text("\(c.fixed)").font(AppFont.body).monospacedDigit()
                            Text("\(c.open)").font(AppFont.body).monospacedDigit()
                            Text(QualityFormat.typical(c.foundToFixed)).font(AppFont.body).monospacedDigit()
                        }
                    }
                }
            }
        }
    }

    // MARK: Trend

    private var trend: some View {
        ReportSection("Found and fixed each week", note: "Bugs found, and bugs fixed, in each week of the period.") {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                if report.weekly.isEmpty {
                    Text("No bugs were found or fixed in this period.").font(AppFont.body).foregroundStyle(.secondary)
                } else {
                    ReportChartBlock(title: "Bugs per week") { weeklyChart }
                    HStack(spacing: AppSpacing.page) {
                        ReportLegend(color: ReportColor.orange, text: "Found")
                        ReportLegend(color: ReportColor.aqua, text: "Fixed")
                    }
                }
            }
        }
    }

    private var weeklyChart: some View {
        Chart {
            ForEach(report.weekly, id: \.start) { w in
                let x = DeliveryFormat.date(w.start) ?? .now
                BarMark(x: .value("Week", x, unit: .weekOfYear), y: .value("Bugs", w.found), width: .ratio(0.9))
                    .position(by: .value("Kind", "Found")).foregroundStyle(by: .value("Kind", "Found"))
                    .clipShape(UnevenRoundedRectangle(topLeadingRadius: 4, topTrailingRadius: 4))
                BarMark(x: .value("Week", x, unit: .weekOfYear), y: .value("Bugs", w.fixed), width: .ratio(0.9))
                    .position(by: .value("Kind", "Fixed")).foregroundStyle(by: .value("Kind", "Fixed"))
                    .clipShape(UnevenRoundedRectangle(topLeadingRadius: 4, topTrailingRadius: 4))
            }
        }
        .chartForegroundStyleScale(["Found": ReportColor.orange, "Fixed": ReportColor.aqua])
        .chartLegend(.hidden)
        .chartXAxis { AxisMarks(values: .stride(by: .weekOfYear)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated).day()) } }
        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine().foregroundStyle(Color.primary.opacity(0.08)); AxisValueLabel() } }
    }

    // MARK: Top commissions

    private var topCommissions: some View {
        ReportSection("Commissions with the most bugs", note: "Click one to open it.") {
            if report.topCommissions.isEmpty {
                Text("No commission has a bug in this period.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(report.topCommissions, id: \.workID) { c in
                        Button { onOpen(c.workID) } label: {
                            HStack(spacing: AppSpacing.xl) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(c.title).font(AppFont.body).lineLimit(1)
                                    Text(c.project).font(AppFont.meta).foregroundStyle(.secondary)
                                }
                                Spacer()
                                Text("\(c.bugs) bug\(c.bugs == 1 ? "" : "s")").font(AppFont.body).monospacedDigit()
                                Text("\(c.open) open").font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit().frame(width: 60, alignment: .trailing)
                                Text(c.fixCostUSD > 0 ? BusinessFormat.money(c.fixCostUSD) : "-").font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit()
                                    .frame(width: 70, alignment: .trailing)
                                Image(systemName: "chevron.right").font(AppFont.style(.caption)).foregroundStyle(.tertiary)
                            }
                            .padding(.vertical, AppSpacing.md).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(Text("\(c.title), \(c.bugs) bugs, \(c.open) open"))
                        Divider()
                    }
                }
            }
        }
    }

    // MARK: Pull request flow

    private var pullRequestFlow: some View {
        let f = report.prFlow
        let rows: [(String, QualityReport.Spread)] = [
            ("From done to a pull request ready for you", f.doneToDraftReady),
            ("From ready for you to marked ready for review", f.draftReadyToReady),
            ("From ready for review to merged", f.readyToMerged),
            ("Waiting for GitHub to allow the merge", f.mergeWait),
        ]
        return ReportSection("From done to merged", note: "How pull requests move once the agents say a commission is done.") {
            VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                if f.isEmpty {
                    Text("No pull request has been followed in this period.").font(AppFont.body).foregroundStyle(.secondary)
                }
                SpreadTable(unit: "Pull requests", rows: rows)
                StatGrid {
                    ReportStat(label: "Failed checks per commission", value: QualityFormat.average(f.ciFailuresPerCommission),
                               detail: "\(f.ciFailures) failed run\(f.ciFailures == 1 ? "" : "s") over \(f.commissionsWithCI) commission\(f.commissionsWithCI == 1 ? "" : "s").")
                    ReportStat(label: "Fixes Mend started by itself", value: "\(f.autoMend.runs)", detail: QualityFormat.mend(f.autoMend))
                    ReportStat(label: "Fixes you started", value: "\(f.manualMend.runs)", detail: QualityFormat.mend(f.manualMend))
                    ReportStat(label: "Merged", value: "\(f.merged)", detail: "Pull requests that reached the product.")
                    ReportStat(label: "Closed without a merge", value: "\(f.notMerged)",
                               detail: f.notMergedPct.map { "\(BusinessFormat.percent($0)) of those that ended." } ?? "No pull request has ended yet.")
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

/// Stats in rows that wrap with the window.
private struct StatGrid<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 190), alignment: .topLeading)], alignment: .leading, spacing: AppSpacing.xxl) { content }
    }
}

/// Rows of "how long": how many cases, the typical time and the slow end. A time with nothing behind it says "No data" quietly.
private struct SpreadTable: View {
    /// What the count column counts: "Bugs" or "Pull requests".
    let unit: String
    let rows: [(String, QualityReport.Spread)]

    var body: some View {
        Grid(alignment: .leading, horizontalSpacing: AppSpacing.page, verticalSpacing: AppSpacing.md) {
            GridRow {
                ForEach(["", unit, "Typical", "Slow end"], id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
            }
            Divider().gridCellUnsizedAxes(.horizontal)
            ForEach(rows, id: \.0) { name, spread in
                GridRow {
                    Text(name).font(AppFont.body).lineLimit(1)
                    Text("\(spread.count)").font(AppFont.body).monospacedDigit()
                    time(QualityFormat.typical(spread), missing: spread.medianSec == nil)
                    time(QualityFormat.slowEnd(spread), missing: spread.p90Sec == nil)
                }
            }
        }
    }

    private func time(_ text: String, missing: Bool) -> some View {
        Text(text).font(AppFont.body).monospacedDigit().foregroundStyle(missing ? .tertiary : .primary)
    }
}
