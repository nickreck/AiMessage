import AgentKit
import Charts
import SwiftUI

/// Delivery, as the Mac's: what is open right now, what waits on you, how work flows, where it waits, how much the plan
/// moved, and each project. Tapping a commission opens it.
struct AnalyticsDeliveryTab: View {
    let model: AnalyticsModel
    /// What opens a commission, when the phone can.
    let opener: (String) -> (() -> Void)?

    private static let stages: [(String, Color)] = [
        ("Planning", ReportTone.blue), ("Waiting on you", ReportTone.orange), ("Building", ReportTone.aqua), ("Checking", ReportTone.yellow),
    ]

    var body: some View {
        Asked(model: model, asks: [.report(.delivery)]) {
            if let report = model.delivery {
                VStack(alignment: .leading, spacing: 24) {
                    rightNow(report)
                    waitingOnYou(report)
                    flow(report)
                    waits(report)
                    scope(report)
                    projects(report)
                    NoteLines(notes: report.notes)
                }
            }
        }
    }

    private func rightNow(_ report: DeliveryReport) -> some View {
        let waiting = report.waitingCount
        return ReportCardSection("Right now", note: "Everything that is open today, whatever period is chosen above.") {
            TileGrid {
                HealthTile(label: "In flight", value: "\(report.inFlight.count)", caption: "open commissions")
                HealthTile(label: "On track", value: "\(report.count(.onTrack))", caption: "no concerns", health: .onTrack)
                HealthTile(label: "At risk", value: "\(report.count(.atRisk))", caption: "needs a look", health: .atRisk)
                HealthTile(label: "Blocked", value: "\(report.count(.blocked))", caption: "cannot go on", health: .blocked)
                HealthTile(label: "Waiting on you", value: "\(waiting)",
                           caption: waiting > 0 ? "oldest \(BusinessFormat.duration(report.oldestWaitSec))" : "nothing waiting")
            }
            if report.inFlight.isEmpty {
                Text("Nothing is in flight right now.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(report.inFlightByProject, id: \.project) { project, rows in
                    VStack(alignment: .leading, spacing: 0) {
                        Text(project).font(.subheadline.weight(.semibold)).padding(.bottom, 4)
                        ForEach(rows) { r in
                            Divider()
                            OpenableRow(open: opener(r.id)) { InFlightRow(request: r) }
                        }
                    }
                }
            }
        }
    }

    private func waitingOnYou(_ report: DeliveryReport) -> some View {
        ReportCardSection("Waiting on you", note: "Plans to approve and questions to answer. Tap one to open its commission.") {
            if report.waiting.isEmpty {
                Label("Nothing is waiting on you.", systemImage: "checkmark.circle").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(report.waiting) { w in
                    OpenableRow(open: opener(w.workID)) {
                        HStack(spacing: 10) {
                            Image(systemName: w.kind == "approval" ? "checkmark.seal" : "questionmark.bubble").foregroundStyle(.secondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(w.title).font(.subheadline).lineLimit(1)
                                Text("\(w.kindText)  ·  \(w.project)").font(.caption).foregroundStyle(.secondary)
                                Text(DeliveryFormat.waited(w.waitSec)).font(.caption.weight(.medium)).monospacedDigit()
                                    .foregroundStyle(w.waitSec > 86_400 ? Color.red : .secondary)
                            }
                            Spacer()
                        }
                    }
                    .accessibilityLabel(Text("\(w.title), \(w.kindText), \(DeliveryFormat.waited(w.waitSec))"))
                }
            }
        }
    }

    private func flow(_ report: DeliveryReport) -> some View {
        let since = BusinessFormat.previousName(report.period)
        return ReportCardSection("Flow", note: "How much work started and finished, and how long it took.") {
            TileGrid {
                ChangeTile(label: "Started", value: BusinessFormat.count(report.started.value), metric: report.started, better: .neither, since: since)
                ChangeTile(label: "Finished", value: BusinessFormat.count(report.finished.value), metric: report.finished, better: .higher, since: since)
                ChangeTile(label: "Finished per week", value: BusinessFormat.trim(report.perWeek.value), metric: report.perWeek, better: .higher, since: since)
                ChangeTile(label: "Typical time to finish", value: BusinessFormat.duration(report.cycleP50.value), metric: report.cycleP50, better: .lower, since: since)
                ChangeTile(label: "Most finish within", value: BusinessFormat.duration(report.cycleP85.value), metric: report.cycleP85, better: .lower, since: since)
            }
            ChartBlock(title: "Started and finished per week") { WeekPairChart(weeks: report.weeks.map { ($0.start, $0.started, $0.finished) }, names: ("Started", "Finished"), colors: (ReportTone.blue, ReportTone.aqua), stride: 2) }
            LegendRow(items: [("Started", ReportTone.blue), ("Finished", ReportTone.aqua)])
            ChartBlock(title: "Commissions in progress, by stage") { wipChart(report) }
            LegendRow(items: Self.stages)
        }
    }

    private func wipChart(_ report: DeliveryReport) -> some View {
        let kinds: [(String, KeyPath<DeliveryReport.WIPDay, Int>)] = [
            ("Planning", \.planning), ("Waiting on you", \.waitingOnYou), ("Building", \.building), ("Checking", \.checking),
        ]
        let points = kinds.flatMap { name, path in
            report.wip.map { (day: DeliveryFormat.date($0.day) ?? .now, stage: name, count: $0[keyPath: path]) }
        }
        return Chart(points.indices, id: \.self) { i in
            AreaMark(x: .value("Day", points[i].day, unit: .day), y: .value("Commissions", points[i].count))
                .foregroundStyle(by: .value("Stage", points[i].stage))
        }
        .chartForegroundStyleScale(domain: Self.stages.map(\.0), range: Self.stages.map(\.1))
        .chartLegend(.hidden)
        .chartXAxis { AxisMarks(values: .stride(by: .weekOfYear, count: 2)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated).day()) } }
        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine(); AxisValueLabel() } }
    }

    private func waits(_ report: DeliveryReport) -> some View {
        let since = BusinessFormat.previousName(report.period)
        let top = report.bottlenecks.max { $0.avgSec < $1.avgSec }?.key
        return ReportCardSection("Where commissions wait", note: "Where the time to finish goes, for commissions finished in this period.") {
            BarList(title: "Average time in each stage", rows: report.bottlenecks.map {
                BarRow(label: $0.label, value: $0.avgSec, text: BusinessFormat.duration($0.avgSec), detail: BusinessFormat.percent($0.sharePct),
                       highlight: $0.key == top && $0.avgSec > 0)
            })
            BarList(title: "Typical time to finish, by type", rows: report.cycleByType.map {
                BarRow(label: "\($0.label) (\($0.delivered))", value: $0.p50Sec, text: BusinessFormat.duration($0.p50Sec), detail: "")
            })
            StatLine(label: "You approve plans in", value: report.approvalResponse.value > 0 ? BusinessFormat.duration(report.approvalResponse.value) : "None yet",
                     detail: DeliveryFormat.versus(report.approvalResponse, since: since))
            StatLine(label: "You answer questions in", value: report.answerResponse.value > 0 ? BusinessFormat.duration(report.answerResponse.value) : "None yet",
                     detail: DeliveryFormat.versus(report.answerResponse, since: since))
            StatLine(label: "Time pieces sat blocked", value: BusinessFormat.duration(report.blockedTaskSec), detail: "Pieces that could not go on until you decided.")
        }
    }

    private func scope(_ report: DeliveryReport) -> some View {
        let s = report.scope
        return ReportCardSection("Scope and quality", note: "How much the plan moved after it was approved, and how clean the work was.") {
            StatLine(label: "Plan changes after approval", value: BusinessFormat.count(report.planChanges.value),
                     detail: "Commissions whose plan changed once you had approved it. \(s.planRevisions) revision\(s.planRevisions == 1 ? "" : "s") in all.")
            StatLine(label: "Pieces added after approval", value: "\(s.tasksAddedAfterApproval)", detail: "On average \(BusinessFormat.trim(s.avgTasksPerRequest)) pieces per commission.")
            StatLine(label: "Review rounds per piece", value: BusinessFormat.trim(s.avgReviewRoundsPerTask), detail: "How often a piece was checked before it was accepted.")
            StatLine(label: "Right first time", value: BusinessFormat.percent(report.firstTryPct.value), detail: "Pieces accepted with no redo.")
            StatLine(label: "Merge conflicts", value: "\(s.mergeConflicts)", detail: "Pieces that clashed with other work.")
            StatLine(label: "Failed pieces", value: "\(s.failedTasks)", detail: "\(s.escalatedTasks) more needed a stronger builder.")
            StatLine(label: "Delivered but not merged", value: BusinessFormat.count(report.notMerged.value), detail: "Finished work not yet taken into the product.")
        }
    }

    private func projects(_ report: DeliveryReport) -> some View {
        ReportCardSection("Projects", note: "Open work and recent delivery for each project.") {
            if report.projects.isEmpty {
                Text("No projects have commissions yet.").font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(report.projects) { p in
                    VStack(alignment: .leading, spacing: 4) {
                        HStack {
                            Text(p.label).font(.subheadline.weight(.medium)).lineLimit(1)
                            Spacer()
                            HealthChip(health: p.health)
                        }
                        Text(projectLine(p)).font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private func projectLine(_ p: DeliveryReport.Project) -> String {
        var parts = [("Open", p.active), ("Blocked", p.blocked), ("At risk", p.atRisk), ("Waiting on you", p.waitingOnYou), ("Finished", p.delivered)]
            .map { "\($0.0) \($0.1 == 0 ? "-" : "\($0.1)")" }
        if p.avgCycleSec > 0 { parts.append("Typical time \(BusinessFormat.duration(p.avgCycleSec))") }
        return parts.joined(separator: "  ·  ")
    }
}

/// Two bars a week side by side, such as started and finished.
struct WeekPairChart: View {
    let weeks: [(start: String, first: Int, second: Int)]
    let names: (String, String)
    let colors: (Color, Color)
    let stride: Int

    var body: some View {
        Chart {
            ForEach(weeks.indices, id: \.self) { i in
                let x = DeliveryFormat.date(weeks[i].start) ?? .now
                BarMark(x: .value("Week", x, unit: .weekOfYear), y: .value("Count", weeks[i].first), width: .ratio(0.9))
                    .position(by: .value("Kind", names.0)).foregroundStyle(by: .value("Kind", names.0))
                BarMark(x: .value("Week", x, unit: .weekOfYear), y: .value("Count", weeks[i].second), width: .ratio(0.9))
                    .position(by: .value("Kind", names.1)).foregroundStyle(by: .value("Kind", names.1))
            }
        }
        .chartForegroundStyleScale([names.0: colors.0, names.1: colors.1])
        .chartLegend(.hidden)
        .chartXAxis { AxisMarks(values: .stride(by: .weekOfYear, count: stride)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated).day()) } }
        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine(); AxisValueLabel() } }
    }
}

extension DeliveryReport.Health {
    var color: Color {
        switch self {
        case .onTrack: return .green
        case .atRisk: return .orange
        case .blocked: return .red
        }
    }

    var symbol: String {
        switch self {
        case .onTrack: return "checkmark.circle.fill"
        case .atRisk: return "exclamationmark.triangle.fill"
        case .blocked: return "xmark.octagon.fill"
        }
    }
}

/// Green, amber or red with the word beside it: the state never rests on colour alone.
struct HealthChip: View {
    let health: DeliveryReport.Health
    var reasons: [String] = []

    var body: some View {
        HStack(spacing: 3) {
            Image(systemName: health.symbol).foregroundStyle(health.color).font(.caption)
            Text(health.text).font(.caption.weight(.medium))
        }
        .padding(.horizontal, 8).padding(.vertical, 3)
        .background(health.color.opacity(0.14), in: Capsule())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(reasons.isEmpty ? health.text : "\(health.text). \(reasons.joined(separator: ". "))"))
    }
}

/// A count and a few words, with a status mark when it stands for a health.
private struct HealthTile: View {
    let label: String
    let value: String
    let caption: String
    var health: DeliveryReport.Health?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 3) {
                if let health { Image(systemName: health.symbol).foregroundStyle(health.color).font(.caption) }
                Text(label).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Text(value).font(.title2.weight(.semibold)).monospacedDigit()
            Text(caption).font(.caption).foregroundStyle(.secondary).lineLimit(1)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.tertiarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12))
        .accessibilityElement(children: .combine)
    }
}

/// One open commission: title, type, stage, age, progress, expected finish and health, with why under it.
private struct InFlightRow: View {
    let request: DeliveryReport.InFlight

    var body: some View {
        let r = request
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(r.title).font(.subheadline).lineLimit(2)
                Spacer()
                HealthChip(health: r.health, reasons: r.reasons)
            }
            HStack(spacing: 6) {
                Text(r.typeLabel).foregroundStyle(.secondary)
                Text(r.stageLabel).fontWeight(.medium).padding(.horizontal, 6).padding(.vertical, 1)
                    .background(Color.primary.opacity(0.08), in: Capsule())
                Text("open \(BusinessFormat.duration(r.ageSec))").foregroundStyle(.secondary)
            }
            .font(.caption)
            ProgressView(value: r.progress).tint(ReportTone.blue)
            Text("\(DeliveryFormat.tasks(done: r.tasksDone, total: r.tasksTotal))  ·  \(DeliveryFormat.finish(p50: r.finishP50, p85: r.finishP85))")
                .font(.caption).foregroundStyle(.secondary)
            if !r.reasons.isEmpty { Text(DeliveryFormat.reasonsText(r.reasons)).font(.caption).foregroundStyle(.secondary) }
        }
        .padding(.vertical, 8)
    }
}

/// A row that opens its commission when tapped, with a chevron saying so; a plain row when the phone can't open it.
struct OpenableRow<Content: View>: View {
    let open: (() -> Void)?
    @ViewBuilder var content: Content

    var body: some View {
        if let open {
            Button(action: open) {
                HStack(spacing: 8) {
                    content
                    Image(systemName: "chevron.right").font(.caption).foregroundStyle(.tertiary)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint(Text("Opens the commission"))
        } else {
            content
        }
    }
}
