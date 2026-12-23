import AgentKit
import SwiftUI

/// Quality, as the Mac's: bugs found after delivery, how long things take, what fixing costs and how well bugs are sorted,
/// where bugs come from, each week's found and fixed, the commissions with the most bugs, and how pull requests reach a
/// merge. Tapping a commission opens it.
struct AnalyticsQualityTab: View {
    let model: AnalyticsModel
    /// What opens a commission, when the phone can.
    let opener: (String) -> (() -> Void)?

    var body: some View {
        Asked(model: model, asks: [.report(.quality)]) {
            if let report = model.quality {
                VStack(alignment: .leading, spacing: 24) {
                    headline(report)
                    times(report)
                    costAndTriage(report)
                    breakdowns(report)
                    kinds(report)
                    trend(report)
                    topCommissions(report)
                    pullRequestFlow(report)
                    NoteLines(notes: report.notes)
                }
            }
        }
    }

    private func headline(_ report: QualityReport) -> some View {
        ReportCardSection("Bugs found after delivery", note: report.isEmpty
                          ? "No bug was found and no commission merged in this period."
                          : "Bugs attached to commissions, and how quickly they are put right.") {
            TileGrid {
                ForEach(report.tiles, id: \.label) { FigureTile(label: $0.label, value: $0.value, note: $0.note) }
            }
        }
    }

    private func times(_ report: QualityReport) -> some View {
        let t = report.times
        let rows: [(String, QualityReport.Spread)] = [
            ("From merge to the bug being found", t.mergeToFound),
            ("From found to a fix starting", t.foundToFixStarted),
            ("From found to fixed", t.foundToFixed),
            ("From a fix merged to deployed", t.mergeToDeployed),
        ] + t.inStatus.map { ("Time spent \($0.label.lowercased())", $0.spread) }
        return ReportCardSection("How long things take", note: "Typical is the middle case. Nine in ten are quicker than the slow end.") {
            SpreadRows(unit: "Bugs", rows: rows)
        }
    }

    private func costAndTriage(_ report: QualityReport) -> some View {
        let c = report.cost, g = report.triage, n = report.counts
        return ReportCardSection("What fixing costs, and how well bugs are sorted", note: "Fix cost is what the agents spent on the fixes.") {
            StatLine(label: "Spent on fixes", value: BusinessFormat.money(c.totalUSD), detail: "\(c.bugsWithFix) bug\(c.bugsWithFix == 1 ? "" : "s") fixed with an agent.")
            StatLine(label: "Typical cost of a fix", value: QualityFormat.money(c.medianUSD), detail: "The middle case.")
            StatLine(label: "Fix cost against the feature", value: QualityFormat.percent(c.fixSharePct), detail: "Of what the same commissions cost to build.")
            StatLine(label: "Bugs per merged commission", value: QualityFormat.average(n.bugsPerMergedCommission), detail: "Among commissions merged in this period.")
            StatLine(label: "Bugs per 1,000 changed lines", value: QualityFormat.average(n.bugsPerThousandLines), detail: "Lines changed by those commissions.")
            StatLine(label: "Bugs that came back", value: QualityFormat.percent(n.reopenRatePct),
                     detail: "\(n.reopenedBugs) reopened after a fix, \(n.reopens) time\(n.reopens == 1 ? "" : "s") in all.")
            Divider()
            StatLine(label: "Suggested fix kept", value: QualityFormat.percent(g.kindAgreementPct),
                     detail: "You started the way the assistant suggested (\(g.kindCompared) compared).")
            StatLine(label: "Suggested severity kept", value: QualityFormat.percent(g.severityAgreementPct),
                     detail: "You left the assistant's rating as it was (\(g.severityCompared) compared).")
            StatLine(label: "Suggested kind of bug kept", value: QualityFormat.percent(g.categoryAgreementPct),
                     detail: "You left the assistant's kind of bug as it was (\(g.categoryCompared) compared).")
            StatLine(label: "Suggested 'who it hits' kept", value: QualityFormat.percent(g.impactAgreementPct),
                     detail: "You left the assistant's 'who it hits' as it was (\(g.impactCompared) compared).")
            StatLine(label: "Could not be sorted", value: "\(g.failed)", detail: "Bugs the assistant could not rate or suggest a fix for.")
        }
    }

    private func breakdowns(_ report: QualityReport) -> some View {
        let shown = report.breakdowns.filter { !$0.groups.isEmpty }
        return ReportCardSection("Where the bugs come from", note: "The same bugs, grouped different ways. Fix cost is what the agents spent on them.") {
            if shown.isEmpty {
                Text("No bugs to group yet.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(shown, id: \.key) { b in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(b.label).font(.subheadline.weight(.medium))
                        RowList(headers: ["", "Bugs", "Fixed", "Fix cost"], rows: b.groups.map {
                            [QualityFormat.groupLabel($0.value), "\($0.bugs)", "\($0.fixed)", $0.fixCostUSD > 0 ? BusinessFormat.money($0.fixCostUSD) : "-"]
                        })
                    }
                }
            }
        }
    }

    private func kinds(_ report: QualityReport) -> some View {
        ReportCardSection("Kinds of bug, side by side", note: "Each kind on its own, so deployment bugs can be read apart from the rest.") {
            if report.byCategory.isEmpty {
                Text("No bugs to group yet.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(report.byCategory, id: \.category) { c in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(c.label).font(.subheadline)
                        Text(c.severities.map { "\(QualityFormat.groupLabel($0.value)) \($0.bugs)" }.joined(separator: ", "))
                            .font(.caption).foregroundStyle(.secondary)
                        Text("Found \(c.found)  ·  Fixed \(c.fixed)  ·  Still to fix \(c.open)  ·  Typical time to fix \(QualityFormat.typical(c.foundToFixed))")
                            .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private func trend(_ report: QualityReport) -> some View {
        ReportCardSection("Found and fixed each week", note: "Bugs found, and bugs fixed, in each week of the period.") {
            if report.weekly.isEmpty {
                Text("No bugs were found or fixed in this period.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ChartBlock(title: "Bugs per week") {
                    WeekPairChart(weeks: report.weekly.map { ($0.start, $0.found, $0.fixed) }, names: ("Found", "Fixed"),
                                  colors: (ReportTone.orange, ReportTone.aqua), stride: 1)
                }
                LegendRow(items: [("Found", ReportTone.orange), ("Fixed", ReportTone.aqua)])
            }
        }
    }

    private func topCommissions(_ report: QualityReport) -> some View {
        ReportCardSection("Commissions with the most bugs", note: "Tap one to open it.") {
            if report.topCommissions.isEmpty {
                Text("No commission has a bug in this period.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(report.topCommissions, id: \.workID) { c in
                    OpenableRow(open: opener(c.workID)) {
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(c.title).font(.subheadline).lineLimit(2)
                                Text(c.project).font(.caption).foregroundStyle(.secondary)
                            }
                            Spacer()
                            VStack(alignment: .trailing, spacing: 2) {
                                Text("\(c.bugs) bug\(c.bugs == 1 ? "" : "s")").font(.subheadline).monospacedDigit()
                                Text("\(c.open) open  ·  \(c.fixCostUSD > 0 ? BusinessFormat.money(c.fixCostUSD) : "-")")
                                    .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                            }
                        }
                    }
                    .accessibilityLabel(Text("\(c.title), \(c.bugs) bugs, \(c.open) open"))
                }
            }
        }
    }

    private func pullRequestFlow(_ report: QualityReport) -> some View {
        let f = report.prFlow
        let rows: [(String, QualityReport.Spread)] = [
            ("From done to a pull request ready for you", f.doneToDraftReady),
            ("From ready for you to marked ready for review", f.draftReadyToReady),
            ("From ready for review to merged", f.readyToMerged),
            ("Waiting for GitHub to allow the merge", f.mergeWait),
        ]
        return ReportCardSection("From done to merged", note: "How pull requests move once the agents say a commission is done.") {
            if f.isEmpty {
                Text("No pull request has been followed in this period.").font(.subheadline).foregroundStyle(.secondary)
            }
            SpreadRows(unit: "Pull requests", rows: rows)
            StatLine(label: "Failed checks per commission", value: QualityFormat.average(f.ciFailuresPerCommission),
                     detail: "\(f.ciFailures) failed run\(f.ciFailures == 1 ? "" : "s") over \(f.commissionsWithCI) commission\(f.commissionsWithCI == 1 ? "" : "s").")
            StatLine(label: "Fixes Mend started by itself", value: "\(f.autoMend.runs)", detail: QualityFormat.mend(f.autoMend))
            StatLine(label: "Fixes you started", value: "\(f.manualMend.runs)", detail: QualityFormat.mend(f.manualMend))
            StatLine(label: "Merged", value: "\(f.merged)", detail: "Pull requests that reached the product.")
            StatLine(label: "Closed without a merge", value: "\(f.notMerged)",
                     detail: f.notMergedPct.map { "\(BusinessFormat.percent($0)) of those that ended." } ?? "No pull request has ended yet.")
        }
    }
}

/// Rows of "how long": how many cases, the typical time and the slow end.
private struct SpreadRows: View {
    /// What the count counts: "Bugs" or "Pull requests".
    let unit: String
    let rows: [(String, QualityReport.Spread)]

    var body: some View {
        RowList(headers: ["", unit, "Typical", "Slow end"], rows: rows.map { name, spread in
            [name, "\(spread.count)", QualityFormat.typical(spread), QualityFormat.slowEnd(spread)]
        })
    }
}
