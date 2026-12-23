import AgentKit
import Charts
import SwiftUI

/// Costs, as the Mac's: where the money and the time went on commissions, estimates and speed, each commission, then
/// spend by agent against its budget and all spend by errand, project, commission and role.
struct AnalyticsCostsTab: View {
    let model: AnalyticsModel
    private typealias Q = AnalyticsQuestions.Costs

    private static let stages: [(String, Color, KeyPath<BusinessReport.TimeByType, Double>)] = [
        ("Planning", ReportTone.blue, \.planning),
        ("Waiting for your approval", ReportTone.orange, \.awaitingApproval),
        ("Building", ReportTone.aqua, \.building),
        ("Checking", ReportTone.yellow, \.checking),
        ("Waiting on your answers", ReportTone.magenta, \.waitingOnYou),
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 24) {
            Asked(model: model, asks: [.report(.business)]) {
                if let business = model.business {
                    if business.isEmpty {
                        Text("No commissions were started, delivered or paid for between \(business.rangeText). Spend on errands is below.")
                            .font(.subheadline).foregroundStyle(.secondary)
                    } else {
                        money(business)
                        time(business)
                        estimates(business)
                        commissions(business)
                        NoteLines(notes: business.notes)
                    }
                }
            }
            Asked(model: model, asks: [.report(.overview)]) { agentSpend }
            Asked(model: model, asks: [.question(Q.byErrand), .question(Q.byProject)]) {
                if let errands = model.answer(Q.byErrand), let projects = model.answer(Q.byProject) {
                    ReportCardSection("All spend by errand", note: "The ten costliest errands and commission agents.") { AnswerBars(answer: errands, measure: "cost", limit: 10) }
                    ReportCardSection("All spend by project", note: "Errands and commissions together.") { AnswerBars(answer: projects, measure: "cost", limit: 10) }
                }
            }
            Asked(model: model, asks: [.question(Q.commissionAgents), .question(Q.byCommission), .question(Q.byRole)]) {
                if let agents = model.answer(Q.commissionAgents), let commissions = model.answer(Q.byCommission), let roles = model.answer(Q.byRole) {
                    if !agents.groups.isEmpty || !commissions.groups.isEmpty {
                        ReportCardSection("Spend by commission", note: "Each commission's master, builders and reviewers together.") { AnswerBars(answer: commissions, measure: "cost", limit: 15) }
                        ReportCardSection("Spend by role", note: "Errands, masters, builders and reviewers.") { AnswerRows(answer: roles, dimLabels: ["role": "Role"]) }
                        ReportCardSection("Each commission's agents", note: "Spend, sessions and time of each commission's agents. Waiting is time an agent sat idle until you answered.") {
                            AnswerRows(answer: agents, dimLabels: ["work": "Commission"])
                        }
                    } else if !roles.groups.isEmpty {
                        ReportCardSection("Spend by role", note: "Errands, masters, builders and reviewers.") { AnswerRows(answer: roles, dimLabels: ["role": "Role"]) }
                    }
                }
            }
            NoteLines(notes: model.notes)
        }
    }

    private func money(_ report: BusinessReport) -> some View {
        let total = report.spend.value
        func share(_ v: Double) -> String { total > 0 ? BusinessFormat.percent(BusinessFormat.share(v, of: total)) : "" }
        func rows(_ slices: [BusinessReport.Slice], markRework: Bool = false) -> [BarRow] {
            slices.map { BarRow(label: $0.label, value: $0.spend, text: BusinessFormat.money($0.spend), detail: share($0.spend),
                                highlight: markRework && $0.key == "rework") }
        }
        return ReportCardSection("Where the money went", note: "Spend by project, by type of work and by stage, in this period.") {
            BarList(title: "By project", rows: rows(report.byProject))
            BarList(title: "By type of work", rows: rows(report.byType))
            BarList(title: "By stage", rows: rows(report.byStage, markRework: true))
            if report.reworkSpend > 0 {
                Label("\(BusinessFormat.percent(report.reworkSharePct)) of spend, \(BusinessFormat.money(report.reworkSpend)), went on redoing work.",
                      systemImage: "arrow.triangle.2.circlepath")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func time(_ report: BusinessReport) -> some View {
        let widest = max(report.timeByType.map(\.total).max() ?? 1, 1)
        return ReportCardSection("Where the time went", note: "From the commission coming in to it being delivered, by type of work.") {
            LegendRow(items: Self.stages.map { ($0.0, $0.1) })
            if report.timeByType.isEmpty {
                Text("No finished commissions to show yet.").font(.subheadline).foregroundStyle(.secondary)
            }
            ForEach(report.timeByType, id: \.key) { t in
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(t.label).font(.subheadline.weight(.medium))
                        Text("\(t.requests) commission\(t.requests == 1 ? "" : "s")").font(.caption).foregroundStyle(.secondary)
                    }
                    Text("Average \(BusinessFormat.duration(t.averageLeadSec)) to deliver").font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    StackedBar(segments: Self.stages.map { ($0.0, $0.1, t[keyPath: $0.2]) }, scale: widest)
                    Text(Self.stages.filter { t[keyPath: $0.2] > 0 }.map { "\($0.0) \(BusinessFormat.duration(t[keyPath: $0.2]))" }.joined(separator: "  ·  "))
                        .font(.caption2).foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }

    private func estimates(_ report: BusinessReport) -> some View {
        let p = report.predictability
        let points = report.weekly.filter { $0.averageLeadSec > 0 }
        return ReportCardSection("Estimates and speed", note: "How long commissions took to deliver, week by week, and whether they kept to their estimate.") {
            ChartBlock(title: "Time to deliver, in days") {
                Chart(points, id: \.start) { w in
                    LineMark(x: .value("Week", BusinessFormat.parse(w.start) ?? .now, unit: .weekOfYear), y: .value("Days", w.averageLeadSec / 86_400))
                        .foregroundStyle(ReportTone.blue).lineStyle(StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round))
                    PointMark(x: .value("Week", BusinessFormat.parse(w.start) ?? .now, unit: .weekOfYear), y: .value("Days", w.averageLeadSec / 86_400))
                        .foregroundStyle(ReportTone.blue).symbolSize(40)
                }
                .chartXAxis { AxisMarks(values: .stride(by: .month)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated)) } }
                .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine(); AxisValueLabel() } }
            }
            StatLine(label: "On budget", value: p.estimated > 0 ? "\(p.within) of \(p.estimated)" : "No estimates",
                     detail: p.estimated > 0 ? "Finished within the estimate. \(p.over) over, \(p.under) under." : "Commissions without an estimate are left out.")
        }
    }

    private func commissions(_ report: BusinessReport) -> some View {
        ReportCardSection("Commissions", note: "\(report.requests.count) in this period.") {
            if report.requests.isEmpty {
                Text("No commissions.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(report.requests) { r in
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(r.title).font(.subheadline).lineLimit(2)
                            Spacer()
                            if let url = URL(string: r.prURL), r.prNumber > 0 { Link("#\(r.prNumber)", destination: url).font(.caption) }
                        }
                        Text(commissionLine(r)).font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    }
                    .padding(.vertical, 2)
                }
            }
        }
    }

    private func commissionLine(_ r: BusinessReport.Request) -> String {
        let delivered = r.state == "cancelled" ? "Cancelled" : r.deliveredAt.isEmpty ? "In progress" : BusinessFormat.day(r.deliveredAt)
        return [r.project, r.typeLabel, "Started \(BusinessFormat.day(r.startedAt))", "Delivered \(delivered)",
                r.leadSec > 0 ? "Time to deliver \(BusinessFormat.duration(r.leadSec))" : "", "Your time \(BusinessFormat.duration(r.ownerSec))",
                "Cost \(BusinessFormat.money(r.spend))", r.estimateText.isEmpty ? "" : "Estimate \(r.estimateText)"]
            .filter { !$0.isEmpty }.joined(separator: "  ·  ")
    }

    private var agentSpend: some View {
        let spend = model.hours.obj("spend")
        return ReportCardSection("Spend by agent", note: "Each agent's estimated spend and tokens in this period, against the budget set for it.") {
            RankedBars(rows: spend.list("tools").map { ($0.str("tool"), Double($0.str("spend")) ?? 0) }, format: { Money.usd($0) })
            RowList(headers: ["Agent", "Spend", "Tokens", "Budget"], rows: spend.list("tools").map { t in
                let cap = t.double("spend_budget").map { Money.usd($0) } ?? "none"
                let tokenCap = t.int("token_budget").map(AnalyticsFormat.tokens) ?? "none"
                return [t.str("tool"), spendText(t.str("spend")), AnalyticsFormat.tokens(t.int("total_tokens") ?? 0), "\(cap) / \(tokenCap) tokens"]
            })
            if !spend.str("note").isEmpty { Text(spend.str("note")).font(.caption).foregroundStyle(.secondary) }
        }
    }
}
