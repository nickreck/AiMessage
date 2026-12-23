import AgentKit
import Charts
import SwiftUI
import UIKit

/// Overview, as the Mac's: what was delivered and what it cost against the period before, this month's budget, spend per
/// day, then where your own time went and when you work.
struct AnalyticsOverviewTab: View {
    let model: AnalyticsModel
    @State private var copied = false
    @State private var showDays = false
    @State private var showProjects = false
    @State private var showTrends = false
    private typealias Q = AnalyticsQuestions.Overview

    var body: some View {
        VStack(alignment: .leading, spacing: 24) {
            Asked(model: model, asks: [.question(Q.totals), .question(Q.totals, previous: true)]) { headline }
            Asked(model: model, asks: [.question(Q.daily)]) {
                ReportCardSection("Spend per day", note: "Everything the agents spent, split by model.") {
                    if let a = model.answer(Q.daily) { AnswerChart(answer: a, measure: "cost") }
                }
            }
            Asked(model: model, asks: [.question(Q.totals), .report(.overview)]) { yourTime }
            Asked(model: model, asks: [.question(Q.heat), .report(.overview)]) {
                ReportCardSection("When you work", note: "Active time by hour and day of the week.") {
                    if let a = model.answer(Q.heat) { Heatmap(answer: a) }
                    DisclosureGroup("By hour and weekday", isExpanded: $showTrends) { HourTrends(report: model.hours) }
                }
            }
            NoteLines(notes: model.notes)
        }
    }

    @ViewBuilder private var headline: some View {
        let all = BusinessReport.Metric(value: model.answer(Q.totals)?.total("cost") ?? 0,
                                        previous: model.answer(Q.totals, previous: true)?.total("cost") ?? 0)
        let since = BusinessFormat.previousName(model.period.rawValue)
        VStack(alignment: .leading, spacing: 10) {
            TileGrid {
                if let business = model.business { BusinessHeadline(report: business) }
                ChangeTile(label: "All spend", value: BusinessFormat.money(all.value), metric: all, better: .neither, since: since)
            }
            if let business = model.business { BudgetBar(report: business) }
            Text("\"All spend\" is every errand and commission, estimated from the agents' token use; the other money figures count commissions only.")
                .font(.caption).foregroundStyle(.secondary)
        }
    }

    private var yourTime: some View {
        let report = model.hours
        let o = report.obj("overview")
        let active = model.answer(Q.totals)?.total("active_sec") ?? 0
        return VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Your time").font(.headline)
                    Text("Typed, viewed and agent time overlap, so each kind is counted on its own.").font(.footnote).foregroundStyle(.secondary)
                }
                Spacer()
                Button(copied ? "Copied" : "Copy hours CSV") {
                    UIPasteboard.general.string = model.hoursCSV
                    copied = true
                }
                .font(.subheadline)
                .disabled(model.hoursCSV.isEmpty)
            }
            TileGrid {
                FigureTile(label: "Active time", value: AnalyticsFormat.measure("sec", active), note: "typed, viewed or agents")
                FigureTile(label: "Typed", value: o.seconds("typed_sec"))
                FigureTile(label: "Viewed", value: o.seconds("viewed_sec"))
                FigureTile(label: "Agents working", value: o.seconds("agent_sec"))
                FigureTile(label: "In meetings", value: o.seconds("meeting_sec"))
                if (o.int("out_of_office_sec") ?? 0) > 0 {
                    FigureTile(label: "Out of office", value: o.seconds("out_of_office_sec"), note: "\(o.seconds("worked_out_of_office_sec")) worked")
                }
            }
            ReportCard {
                Text("Hours per day").font(.subheadline.weight(.medium))
                DaysChart(days: report.list("time"))
                DisclosureGroup("Each day", isExpanded: $showDays) {
                    RowList(headers: ["Day", "Typed", "Viewed", "Agents", "Meetings"],
                            rows: report.list("time").map { [$0.str("day"), $0.seconds("typed_sec"), $0.seconds("viewed_sec"), $0.seconds("agent_sec"), $0.seconds("meeting_sec")] })
                }
            }
            ReportCardSection("Hours by project") {
                RankedBars(rows: report.list("repos").map { (project($0), hours($0)) }, format: { String(format: "%.1fh", $0) })
                DisclosureGroup("Typed, viewed, agents and meetings", isExpanded: $showProjects) {
                    RowList(headers: ["Project", "Typed", "Viewed", "Agents", "Meetings"],
                            rows: report.list("repos").map { [project($0), $0.seconds("typed_sec"), $0.seconds("viewed_sec"), $0.seconds("agent_sec"), $0.seconds("meeting_sec")] })
                }
            }
            if !report.list("categories").isEmpty {
                ReportCardSection("Hours by category", note: "From your calendar.") {
                    RankedBars(rows: report.list("categories").map { ($0.str("category"), Double($0.int("total_sec") ?? 0) / 3600) },
                               format: { String(format: "%.1fh", $0) })
                    RowList(headers: ["Category", "Work", "Meetings", "Out of office", "Total"],
                            rows: report.list("categories").map {
                                [$0.str("category"), $0.seconds("work_sec"), $0.seconds("meeting_sec"), $0.seconds("ooo_sec"), $0.seconds("total_sec")]
                            })
                }
            }
            if report.bool("history") {
                Text("Includes time reconstructed from Claude Code transcripts, Grok logs and git history"
                     + ((o.int("history_sec") ?? 0) > 0 ? " (already counted)." : "."))
                    .font(.caption).foregroundStyle(.secondary)
            }
            if let idle = report.int("idle_min") {
                Text("Typing stops counting after \(idle) idle minutes.").font(.caption).foregroundStyle(.secondary)
            }
        }
    }
    private func project(_ r: JSON) -> String { r.str("repo").isEmpty ? "(none)" : r.str("repo") }
    private func hours(_ r: JSON) -> Double { Double((r.int("typed_sec") ?? 0) + (r.int("viewed_sec") ?? 0) + (r.int("agent_sec") ?? 0)) / 3600 }
}

/// The business report's headline figures, each against the period before.
struct BusinessHeadline: View {
    let report: BusinessReport

    var body: some View {
        let since = BusinessFormat.previousName(report.period)
        ChangeTile(label: "Commissions delivered", value: BusinessFormat.count(report.delivered.value), metric: report.delivered, better: .higher, since: since)
        ChangeTile(label: "Spent on commissions", value: BusinessFormat.money(report.spend.value), metric: report.spend, better: .neither, since: since)
        ChangeTile(label: "Cost per commission", value: BusinessFormat.money(report.costPerDelivered.value), metric: report.costPerDelivered, better: .lower, since: since)
        ChangeTile(label: "Time to deliver", value: BusinessFormat.duration(report.leadTime.value), metric: report.leadTime, better: .lower, since: since)
        ChangeTile(label: "Your time on commissions", value: BusinessFormat.duration(report.ownerTime.value), metric: report.ownerTime, better: .neither, since: since)
        ChangeTile(label: "Agent hours per hour of yours", value: BusinessFormat.trim(report.agentPerOwnerHour.value), metric: report.agentPerOwnerHour, better: .higher, since: since)
        ChangeTile(label: "Commissions waited on you", value: BusinessFormat.duration(report.waitingOnYou.value), metric: report.waitingOnYou, better: .lower, since: since)
    }
}

/// This month's spend, where it is heading by month end, and the budget.
private struct BudgetBar: View {
    let report: BusinessReport

    var body: some View {
        let over = report.monthBudget.map { report.monthProjection > $0 } ?? false
        let scale = max(report.monthBudget ?? 0, report.monthProjection, report.monthSpend, 1)
        ReportCard {
            Text("This month").font(.headline)
            if over {
                Label("On course to go over budget", systemImage: "exclamationmark.triangle.fill").font(.caption).foregroundStyle(.red)
            }
            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(Color.primary.opacity(0.08))
                    Capsule().fill(ReportTone.blue.opacity(0.35)).frame(width: geo.size.width * report.monthProjection / scale)
                    Capsule().fill(ReportTone.blue).frame(width: geo.size.width * report.monthSpend / scale)
                    if let b = report.monthBudget {
                        Rectangle().fill(Color.primary.opacity(0.7)).frame(width: 2, height: 14).offset(x: geo.size.width * b / scale - 1)
                    }
                }
            }
            .frame(height: 8)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                LegendItem(color: ReportTone.blue, text: "Spent \(BusinessFormat.money(report.monthSpend))")
                LegendItem(color: ReportTone.blue.opacity(0.35), text: "Projected by month end \(BusinessFormat.money(report.monthProjection))")
                if let b = report.monthBudget {
                    LegendItem(color: .primary.opacity(0.7), text: "Budget \(BusinessFormat.money(b))", tick: true)
                } else {
                    Text("No budget set").font(.caption).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// The three kinds of time the hours charts split by, as the Mac names and colours them.
private enum TimeKind {
    static let kinds = [("Typed", "typed_sec"), ("Viewed", "viewed_sec"), ("Agents", "agent_sec")]
    static let colors = [ReportTone.blue, ReportTone.orange, ReportTone.aqua]

    /// Each row's hours of each kind, at the row's label.
    static func points(_ rows: [JSON], label: (JSON) -> String) -> [ChartPoint] {
        rows.flatMap { r in kinds.map { ChartPoint(x: label(r), series: $0.0, y: Double(r.int($0.1) ?? 0) / 3600) } }
    }
}

/// Typed, viewed and agent hours of each day.
private struct DaysChart: View {
    let days: [JSON]

    var body: some View {
        let points = TimeKind.points(days) { String($0.str("day").suffix(5)) }
        if points.allSatisfy({ $0.y == 0 }) {
            NothingRecorded()
        } else {
            KindChart(points: points, legend: true).frame(height: 170)
        }
    }
}

/// Typed, viewed and agent hours by hour of the day and by day of the week.
private struct HourTrends: View {
    let report: JSON

    var body: some View {
        let hours = TimeKind.points(report.list("hours")) { String(format: "%02d", Int($0.int("hour") ?? 0)) }
        let days = TimeKind.points(report.list("weekdays")) { String($0.str("name").prefix(3)) }
        VStack(alignment: .leading, spacing: 14) {
            if hours.allSatisfy({ $0.y == 0 }) && days.allSatisfy({ $0.y == 0 }) {
                NothingRecorded()
            } else {
                ChartBlock(title: "By hour of day") { KindChart(points: hours, legend: false) }
                ChartBlock(title: "By day of week") { KindChart(points: days, legend: false) }
                LegendRow(items: zip(TimeKind.kinds.map(\.0), TimeKind.colors).map { ($0, $1) })
            }
        }
        .padding(.top, 8)
    }
}

/// Each label's hours of the three kinds, stacked.
private struct KindChart: View {
    let points: [ChartPoint]
    let legend: Bool

    var body: some View {
        var seen = Set<String>()
        let xs = points.map(\.x).filter { seen.insert($0).inserted }
        return Chart(points) { p in
            BarMark(x: .value("When", p.x), y: .value("Hours", p.y)).foregroundStyle(by: .value("Kind", p.series)).cornerRadius(2)
        }
        .chartXScale(domain: xs)
        .sparseXAxis(xs.count)
        .chartForegroundStyleScale(domain: TimeKind.kinds.map(\.0), range: TimeKind.colors)
        .chartLegend(legend ? .visible : .hidden)
        .chartYAxisLabel("hours")
    }
}
