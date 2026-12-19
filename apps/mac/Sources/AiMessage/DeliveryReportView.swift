import AgentKit
import AppKit
import Charts
import SwiftUI

// MARK: Screen

/// The delivery report for a project manager: loads GET /v1/analytics/delivery for a month, quarter or year and draws it.
/// `onOpen` is called with a request's id when its row is clicked.
struct DeliveryReportView: View {
    var onOpen: (String) -> Void
    @EnvironmentObject var model: AppModel
    @State private var period = "month"
    @State private var page = 0
    @State private var report: DeliveryReport?
    @State private var loading = false
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.page) {
            header
            ErrorLine(text: error)
            ScrollView {
                if let report {
                    DeliveryReportBody(report: report, onOpen: onOpen).padding(.bottom, AppSpacing.wide)
                } else if loading {
                    ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
                }
            }
        }
        .padding(.horizontal, AppSpacing.section).padding(.top, AppSpacing.xl)
        .task(id: "\(period)-\(page)") { await load() }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            HStack(alignment: .firstTextBaseline) {
                Text("Report").font(AppFont.title)
                Spacer()
                if loading { ProgressView().controlSize(.small) }
                Button("Export CSV") { Task { await exportCSV() } }.disabled(report == nil).help("The list of open jobs")
            }
            HStack(spacing: AppSpacing.lg) {
                Picker("Period", selection: $period) {
                    Text("Month").tag("month")
                    Text("Quarter").tag("quarter")
                    Text("Year").tag("year")
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                .onChange(of: period) { _, _ in page = 0 }
                Button { page += 1 } label: { Image(systemName: "chevron.left") }.help("Earlier")
                Button { page = max(0, page - 1) } label: { Image(systemName: "chevron.right") }.disabled(page == 0).help("Later")
                Text(report?.rangeText ?? "").font(AppFont.body).foregroundStyle(.secondary)
                Spacer()
            }
        }
    }

    private func load() async {
        if SnapshotFixture.useFixtures { report = DeliveryReport(SnapshotFixture.deliveryReport); return }
        loading = true; error = ""
        defer { loading = false }
        do { report = DeliveryReport(try await model.getJSON("/v1/analytics/delivery?period=\(period)&page=\(page)")) }
        catch { self.error = errorText(error) }
    }

    private func exportCSV() async {
        do {
            let data = try await model.client.get("/v1/analytics/delivery?period=\(period)&page=\(page)&format=csv")
            let panel = NSSavePanel()
            panel.nameFieldStringValue = "Open jobs \(BusinessFormat.fileStem(period: period, from: report?.from ?? "")).csv"
            panel.allowedContentTypes = [.commaSeparatedText]
            if panel.runModal() == .OK, let url = panel.url { try data.write(to: url) }
        } catch { self.error = errorText(error) }
    }
}

// MARK: Body

/// The report itself, without controls.
struct DeliveryReportBody: View {
    let report: DeliveryReport
    var onOpen: (String) -> Void = { _ in }
    @Environment(\.appTheme) private var theme

    private static let stages: [(String, Color)] = [
        ("Planning", ReportColor.blue), ("Waiting on you", ReportColor.orange), ("Building", ReportColor.aqua), ("Checking", ReportColor.yellow),
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            rightNow
            waitingOnYou
            flow
            waits
            scope
            projects
            notes
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // 1. Right now

    private var rightNow: some View {
        let waiting = report.waitingCount
        return ReportSection("Right now", note: "Everything that is open today, whatever period is chosen above.") {
            VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: AppSpacing.xl)], alignment: .leading, spacing: AppSpacing.xl) {
                    DeliveryTile(label: "In flight", value: "\(report.inFlight.count)", caption: "open jobs")
                    DeliveryTile(label: "On track", value: "\(report.count(.onTrack))", caption: "no concerns", health: .onTrack)
                    DeliveryTile(label: "At risk", value: "\(report.count(.atRisk))", caption: "needs a look", health: .atRisk)
                    DeliveryTile(label: "Blocked", value: "\(report.count(.blocked))", caption: "cannot go on", health: .blocked)
                    DeliveryTile(label: "Waiting on you", value: "\(waiting)",
                                 caption: waiting > 0 ? "oldest \(BusinessFormat.duration(report.oldestWaitSec))" : "nothing waiting")
                }
                if report.inFlight.isEmpty {
                    Text("Nothing is in flight right now.").font(AppFont.body).foregroundStyle(.secondary)
                } else {
                    inFlightList
                }
            }
        }
    }

    private var inFlightList: some View {
        let groups = Self.group(report.inFlight)
        return VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ForEach(groups, id: \.0) { project, rows in
                VStack(alignment: .leading, spacing: 0) {
                    Text(project).font(AppFont.label).padding(.bottom, AppSpacing.sm)
                    Divider()
                    ForEach(rows) { r in
                        InFlightRow(request: r, onOpen: onOpen)
                        Divider()
                    }
                }
            }
        }
    }

    /// The requests grouped by project, in the order the projects first appear.
    static func group(_ rows: [DeliveryReport.InFlight]) -> [(String, [DeliveryReport.InFlight])] {
        var order: [String] = []
        var by: [String: [DeliveryReport.InFlight]] = [:]
        for r in rows {
            if by[r.project] == nil { order.append(r.project) }
            by[r.project, default: []].append(r)
        }
        return order.map { ($0, by[$0] ?? []) }
    }

    // 2. Waiting on you

    private var waitingOnYou: some View {
        ReportSection("Waiting on you", note: "Plans to approve and questions to answer. Click one to open its job.") {
            if report.waiting.isEmpty {
                Label("Nothing is waiting on you.", systemImage: "checkmark.circle").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(report.waiting) { w in
                        Button { onOpen(w.workID) } label: {
                            HStack(spacing: AppSpacing.xl) {
                                Image(systemName: w.kind == "approval" ? "checkmark.seal" : "questionmark.bubble").foregroundStyle(.secondary).frame(width: 20)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(w.title).font(AppFont.body).lineLimit(1)
                                    Text("\(w.kindText)  ·  \(w.project)").font(AppFont.meta).foregroundStyle(.secondary)
                                }
                                Spacer()
                                Text(DeliveryFormat.waited(w.waitSec)).font(AppFont.meta.weight(.medium)).monospacedDigit()
                                    .foregroundStyle(w.waitSec > 86_400 ? theme.bad : .secondary)
                                Image(systemName: "chevron.right").font(AppFont.style(.caption)).foregroundStyle(.tertiary)
                            }
                            .padding(.vertical, AppSpacing.md).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(Text("\(w.title), \(w.kindText), \(DeliveryFormat.waited(w.waitSec))"))
                        Divider()
                    }
                }
            }
        }
    }

    // 3. Flow

    private var flow: some View {
        let prev = BusinessFormat.previousName(report.period)
        return ReportSection("Flow", note: "How much work started and finished, and how long it took.") {
            VStack(alignment: .leading, spacing: AppSpacing.wide) {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 170), spacing: AppSpacing.xl)], alignment: .leading, spacing: AppSpacing.xl) {
                    ReportTile(label: "Started", value: BusinessFormat.count(report.started.value), metric: report.started, better: .neither, since: prev)
                    ReportTile(label: "Finished", value: BusinessFormat.count(report.finished.value), metric: report.finished, better: .higher, since: prev)
                    ReportTile(label: "Finished per week", value: BusinessFormat.trim(report.perWeek.value), metric: report.perWeek, better: .higher, since: prev)
                    ReportTile(label: "Typical time to finish", value: BusinessFormat.duration(report.cycleP50.value), metric: report.cycleP50, better: .lower, since: prev)
                    ReportTile(label: "Most finish within", value: BusinessFormat.duration(report.cycleP85.value), metric: report.cycleP85, better: .lower, since: prev)
                }
                HStack(alignment: .top, spacing: AppSpacing.wide) {
                    ReportChartBlock(title: "Started and finished per week") { weeklyChart }
                    ReportChartBlock(title: "Jobs in progress, by stage") { wipChart }
                }
                HStack(spacing: AppSpacing.page) {
                    ReportLegend(color: ReportColor.blue, text: "Started")
                    ReportLegend(color: ReportColor.aqua, text: "Finished")
                    Text("|").foregroundStyle(.quaternary)
                    ForEach(Self.stages, id: \.0) { ReportLegend(color: $0.1, text: $0.0) }
                }
            }
        }
    }

    private var weeklyChart: some View {
        Chart {
            ForEach(report.weeks) { w in
                let x = DeliveryFormat.date(w.start) ?? .now
                BarMark(x: .value("Week", x, unit: .weekOfYear), y: .value("Jobs", w.started), width: .ratio(0.9))
                    .position(by: .value("Kind", "Started")).foregroundStyle(by: .value("Kind", "Started"))
                    .clipShape(UnevenRoundedRectangle(topLeadingRadius: 4, topTrailingRadius: 4))
                BarMark(x: .value("Week", x, unit: .weekOfYear), y: .value("Jobs", w.finished), width: .ratio(0.9))
                    .position(by: .value("Kind", "Finished")).foregroundStyle(by: .value("Kind", "Finished"))
                    .clipShape(UnevenRoundedRectangle(topLeadingRadius: 4, topTrailingRadius: 4))
            }
        }
        .chartForegroundStyleScale(["Started": ReportColor.blue, "Finished": ReportColor.aqua])
        .chartLegend(.hidden)
        .chartXAxis { AxisMarks(values: .stride(by: .weekOfYear, count: 2)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated).day()) } }
        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine().foregroundStyle(Color.primary.opacity(0.08)); AxisValueLabel() } }
    }

    private struct WIPPoint: Identifiable {
        let id: String
        let day: Date
        let stage: String
        let count: Int
    }

    private var wipPoints: [WIPPoint] {
        let kinds: [(String, KeyPath<DeliveryReport.WIPDay, Int>)] = [
            ("Planning", \.planning), ("Waiting on you", \.waitingOnYou), ("Building", \.building), ("Checking", \.checking),
        ]
        return kinds.flatMap { name, path in
            report.wip.map { WIPPoint(id: "\(name)-\($0.day)", day: DeliveryFormat.date($0.day) ?? .now, stage: name, count: $0[keyPath: path]) }
        }
    }

    private var wipChart: some View {
        Chart(wipPoints) { p in
            AreaMark(x: .value("Day", p.day, unit: .day), y: .value("Jobs", p.count))
                .foregroundStyle(by: .value("Stage", p.stage))
        }
        .chartForegroundStyleScale(domain: Self.stages.map(\.0), range: Self.stages.map(\.1))
        .chartLegend(.hidden)
        .chartXAxis { AxisMarks(values: .stride(by: .weekOfYear, count: 2)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated).day()) } }
        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine().foregroundStyle(Color.primary.opacity(0.08)); AxisValueLabel() } }
    }

    // 4. Where requests wait

    private var waits: some View {
        let prev = BusinessFormat.previousName(report.period)
        let top = report.bottlenecks.max { $0.avgSec < $1.avgSec }?.key
        return ReportSection("Where jobs wait", note: "Where the time to finish goes, for jobs finished in this period.") {
            VStack(alignment: .leading, spacing: AppSpacing.wide) {
                HStack(alignment: .top, spacing: AppSpacing.wide) {
                    ReportBarList(title: "Average time in each stage", rows: report.bottlenecks.map {
                        .init(label: $0.label, value: $0.avgSec, text: BusinessFormat.duration($0.avgSec), detail: BusinessFormat.percent($0.sharePct), highlight: $0.key == top && $0.avgSec > 0)
                    }, color: ReportColor.blue)
                    ReportBarList(title: "Typical time to finish, by type", rows: report.cycleByType.map {
                        .init(label: "\($0.label) (\($0.delivered))", value: $0.p50Sec, text: BusinessFormat.duration($0.p50Sec), detail: "")
                    }, color: ReportColor.blue)
                }
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    ReportStat(label: "You approve plans in", value: report.approvalResponse.value > 0 ? BusinessFormat.duration(report.approvalResponse.value) : "None yet",
                               detail: Self.versus(report.approvalResponse, prev, lowerIsBetter: true))
                    ReportStat(label: "You answer questions in", value: report.answerResponse.value > 0 ? BusinessFormat.duration(report.answerResponse.value) : "None yet",
                               detail: Self.versus(report.answerResponse, prev, lowerIsBetter: true))
                    ReportStat(label: "Time tasks sat blocked", value: BusinessFormat.duration(report.blockedTaskSec), detail: "Tasks that could not go on until you decided.")
                }
            }
        }
    }

    /// "Was 3 hrs last month." or an empty line when there is no earlier figure.
    static func versus(_ m: BusinessReport.Metric, _ since: String, lowerIsBetter: Bool) -> String {
        m.previous > 0 ? "Average. Was \(BusinessFormat.duration(m.previous)) \(since)." : "Average over this period."
    }

    // 5. Scope and quality

    private var scope: some View {
        let s = report.scope
        return ReportSection("Scope and quality", note: "How much the plan moved after it was approved, and how clean the work was.") {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 190), alignment: .topLeading)], alignment: .leading, spacing: AppSpacing.xxl) {
                ReportStat(label: "Plan changes after approval", value: BusinessFormat.count(report.planChanges.value),
                           detail: "Jobs whose plan changed once you had approved it. \(s.planRevisions) revision\(s.planRevisions == 1 ? "" : "s") in all.")
                ReportStat(label: "Tasks added after approval", value: "\(s.tasksAddedAfterApproval)", detail: "On average \(BusinessFormat.trim(s.avgTasksPerRequest)) tasks per job.")
                ReportStat(label: "Review rounds per task", value: BusinessFormat.trim(s.avgReviewRoundsPerTask), detail: "How often a task was checked before it was accepted.")
                ReportStat(label: "Right first time", value: BusinessFormat.percent(report.firstTryPct.value), detail: "Tasks accepted with no redo.")
                ReportStat(label: "Merge conflicts", value: "\(s.mergeConflicts)", detail: "Tasks that clashed with other work.")
                ReportStat(label: "Failed tasks", value: "\(s.failedTasks)", detail: "\(s.escalatedTasks) more needed a stronger worker.")
                ReportStat(label: "Delivered but not merged", value: BusinessFormat.count(report.notMerged.value), detail: "Finished work not yet taken into the product.")
            }
        }
    }

    // 6. Projects

    private var projects: some View {
        ReportSection("Projects", note: "Open work and recent delivery for each project.") {
            if report.projects.isEmpty {
                Text("No projects have jobs yet.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: AppSpacing.page, verticalSpacing: AppSpacing.md) {
                    GridRow {
                        ForEach(["Project", "Open", "Blocked", "At risk", "Waiting on you", "Finished", "Typical time", "Health"], id: \.self) {
                            Text($0).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                    Divider().gridCellUnsizedAxes(.horizontal)
                    ForEach(report.projects) { p in
                        GridRow {
                            Text(p.label).font(AppFont.body).lineLimit(1).frame(minWidth: 140, alignment: .leading)
                            num(p.active); num(p.blocked); num(p.atRisk); num(p.waitingOnYou); num(p.delivered)
                            Text(p.avgCycleSec > 0 ? BusinessFormat.duration(p.avgCycleSec) : "").font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit()
                            HealthChip(health: p.health, reasons: [])
                        }
                    }
                }
            }
        }
    }

    private func num(_ n: Int) -> some View {
        Text(n == 0 ? "-" : "\(n)").font(AppFont.body).monospacedDigit().foregroundStyle(n == 0 ? .tertiary : .primary)
    }

    @ViewBuilder private var notes: some View {
        if !report.notes.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                ForEach(report.notes, id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
            }
        }
    }
}

// MARK: Pieces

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

/// Green, amber or red with the word beside it: the state never rests on colour alone. Reasons show on hover.
struct HealthChip: View {
    let health: DeliveryReport.Health
    let reasons: [String]

    var body: some View {
        HStack(spacing: AppSpacing.xs) {
            Image(systemName: health.symbol).foregroundStyle(health.color).font(AppFont.style(.caption))
            Text(health.text).font(AppFont.meta.weight(.medium))
        }
        .padding(.horizontal, AppSpacing.md).padding(.vertical, 3)
        .background(health.color.opacity(0.14), in: Capsule())
        .help(DeliveryFormat.reasonsText(reasons))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(reasons.isEmpty ? health.text : "\(health.text). \(reasons.joined(separator: ". "))"))
    }
}

/// A count and a few words, with a status dot when it stands for a health.
private struct DeliveryTile: View {
    let label: String
    let value: String
    let caption: String
    var health: DeliveryReport.Health?

    var body: some View {
        OverviewCard {
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                HStack(spacing: AppSpacing.xs) {
                    if let health { Image(systemName: health.symbol).foregroundStyle(health.color).font(AppFont.style(.caption)) }
                    Text(label).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                }
                Text(value).font(AppFont.system(size: 26, weight: .semibold)).monospacedDigit()
                Text(caption).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            .padding(AppSpacing.xxl)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(Text("\(label), \(value), \(caption)"))
    }
}

/// One open request: title, type, stage, age, task progress, expected finish and health. Clicking opens it.
private struct InFlightRow: View {
    let request: DeliveryReport.InFlight
    let onOpen: (String) -> Void
    @State private var hovering = false

    var body: some View {
        let r = request
        Button { onOpen(r.id) } label: {
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(r.title).font(AppFont.body).lineLimit(1)
                    HStack(spacing: AppSpacing.md) {
                        Text(r.typeLabel).font(AppFont.meta).foregroundStyle(.secondary)
                        Text(r.stageLabel).font(AppFont.note.weight(.medium))
                            .padding(.horizontal, AppSpacing.md).padding(.vertical, 2)
                            .background(Color.primary.opacity(0.08), in: Capsule())
                        Text("open \(BusinessFormat.duration(r.ageSec))").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                VStack(alignment: .leading, spacing: 4) {
                    GeometryReader { geo in
                        ZStack(alignment: .leading) {
                            Capsule().fill(Color.primary.opacity(0.1))
                            Capsule().fill(ReportColor.blue).frame(width: geo.size.width * r.progress)
                        }
                    }
                    .frame(height: 6)
                    Text(DeliveryFormat.tasks(done: r.tasksDone, total: r.tasksTotal)).font(AppFont.meta).foregroundStyle(.secondary)
                }
                .zoomedFrame(width: 130)
                Text(DeliveryFormat.finish(p50: r.finishP50, p85: r.finishP85)).font(AppFont.meta).foregroundStyle(.secondary)
                    .zoomedFrame(width: 190, alignment: .leading).fixedSize(horizontal: false, vertical: true)
                HealthChip(health: r.health, reasons: r.reasons).zoomedFrame(width: 100, alignment: .leading)
            }
            .padding(.vertical, AppSpacing.md).padding(.horizontal, AppSpacing.sm)
            .background(hovering ? Color.primary.opacity(0.05) : .clear, in: RoundedRectangle(cornerRadius: 6))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .accessibilityLabel(Text("\(r.title), \(r.stageLabel), \(DeliveryFormat.tasks(done: r.tasksDone, total: r.tasksTotal)), \(DeliveryFormat.finish(p50: r.finishP50, p85: r.finishP85)), \(r.health.text)"))
        .accessibilityHint(Text("Opens the job"))
    }
}
