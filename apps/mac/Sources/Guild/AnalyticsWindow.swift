import AgentKit
import AppKit
import Charts
import SwiftUI

// MARK: Window

/// The one Analytics window, opened by every `model.present(.analytics)`: nine tabs under one period picker (Day to Year,
/// Month by default) with arrows to page back, and every tab's requests follow that picker. The window loads the business
/// report for every tab that follows the period, and the hours report for the tabs that read it (Overview, Costs, Agents and
/// Code); each tab asks the explore questions of its own. Every answer goes through one cache that lives as long as the
/// window, so coming back to a tab or a period draws at once.
struct AnalyticsWindow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var tab: AnalyticsTab
    @State private var period = AnalyticsPeriod.standard
    @State private var page = 0
    @State private var report: JSON = [:]
    /// The period and page `report` belongs to, so a tab that does not read it can drop it once it is out of date.
    @State private var reportFor = ""
    @State private var business: BusinessReport?
    @State private var loading = false
    @State private var error = ""
    @State private var cache = AnalyticsCache()
    /// Snapshot pages draw the whole tab without a scroll view or a Close button, so a long tab is pictured in full.
    private let snapshot: Bool

    init(tab: AnalyticsTab = .overview, snapshot: Bool = false) {
        _tab = State(initialValue: tab)
        self.snapshot = snapshot
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Analytics", subtitle: rangeText)
            controls
            Picker("Tab", selection: $tab) {
                ForEach(AnalyticsTab.allCases) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented).labelsHidden().fixedSize()
            .accessibilityLabel("Analytics tab")
            Text(tab.summary).font(AppFont.meta).foregroundStyle(.secondary)
            ErrorLine(text: error)
            if snapshot {
                content.frame(maxWidth: .infinity, alignment: .leading)
            } else {
                ScrollView {
                    content.frame(maxWidth: .infinity, alignment: .leading).padding(.bottom, AppSpacing.wide)
                }
                HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
            }
        }
        .padding(AppSpacing.section)
        .modifier(WindowSize(snapshot: snapshot))
        .environment(\.analyticsCache, cache)
        .task(id: "\(tab.rawValue)-\(period.rawValue)-\(page)") { await load() }
    }

    private var controls: some View {
        HStack(spacing: AppSpacing.lg) {
            Picker("Period", selection: $period) {
                ForEach(AnalyticsPeriod.allCases) { Text($0.label).tag($0) }
            }
            .pickerStyle(.segmented).labelsHidden().fixedSize()
            .onChange(of: period) { _, _ in page = 0 }
            .accessibilityLabel("Period")
            Button { page += 1 } label: { Image(systemName: "chevron.left") }.help("Earlier").accessibilityLabel("Earlier")
            Button { page = max(0, page - 1) } label: { Image(systemName: "chevron.right") }
                .disabled(page == 0).help("Later").accessibilityLabel("Later")
            if page > 0 { Button("Now") { page = 0 } }
            Spacer()
            if loading { ProgressView().controlSize(.small) }
        }
        .disabled(!tab.followsPeriod)
    }

    private var rangeText: String {
        guard tab.followsPeriod else { return "" }
        if let b = business, !b.rangeText.isEmpty { return b.rangeText }
        return BusinessFormat.range(from: report.str("from"), to: report.str("to"))
    }

    private func load() async {
        if SnapshotFixture.useFixtures {
            report = SnapshotFixture.analyticsReport
            business = BusinessReport(SnapshotFixture.businessReport)
            return
        }
        let key = "\(period.rawValue)-\(page)"
        let reportPath = AnalyticsPaths.report(period, page: page)
        let needsReport = AnalyticsPaths.fixed(tab, period, page: page).contains(reportPath)
        // A tab that does not read the hours report keeps one of this period; one of another period would be wrong later.
        if !needsReport && reportFor != key { report = [:]; reportFor = "" }
        guard tab.followsPeriod else { error = ""; loading = false; return }
        loading = true; error = ""
        defer { if !Task.isCancelled { loading = false } }
        let model = model, cache = cache, businessPath = AnalyticsPaths.business(period, page: page)
        async let hours = Self.fetch(needsReport ? reportPath : nil, model: model, cache: cache)
        async let money = Self.fetch(businessPath, model: model, cache: cache)
        let (h, m) = await (hours, money)
        if Task.isCancelled { return }
        var problems: [String] = []
        switch h {
        case .success(let json?): report = json.json; reportFor = key
        case .success(nil): break
        case .failure(let e): report = [:]; reportFor = ""; problems.append(errorText(e))
        }
        switch m {
        case .success(let json): business = json.map { BusinessReport($0.json) }
        case .failure(let e): business = nil; problems.append(errorText(e))
        }
        error = Array(Set(problems)).sorted().joined(separator: " ")
    }

    /// A window-level report crossing the `async let`. It is only ever made and read on the main actor.
    private struct Fetched: @unchecked Sendable { let json: JSON }

    /// One window-level report through the cache, or nothing when the tab does not need it.
    @MainActor private static func fetch(_ path: String?, model: AppModel, cache: AnalyticsCache) async -> Result<Fetched?, Error> {
        guard let path else { return .success(nil) }
        do { return .success(Fetched(json: try await model.cachedJSON(path, cache: cache))) }
        catch { return .failure(error) }
    }

    @ViewBuilder private var content: some View {
        let p = period.rawValue
        switch tab {
        case .overview: OverviewPanel(report: report, business: business, period: p, page: page)
        case .delivery: DeliveryPanel(period: period, page: page, onOpen: openJob)
        case .quality: QualityPanel(period: period, page: page, onOpen: openJob)
        case .costs: CostsPanel(report: report, business: business, period: period, page: page)
        case .agents: AgentsPanel(report: report, period: p, page: page)
        case .code: CodePanel(report: report, period: p, page: page)
        case .memory: MemoryPanel(period: p, page: page)
        case .questions: QuestionsPanel()
        case .explore: ExplorePanel(period: p, page: page)
        }
    }

    /// A job clicked in Delivery opens on its page, and the window gets out of the way.
    private func openJob(_ id: String) {
        guard !snapshot else { return }
        model.selectedID = SidebarID.work(id)
        model.open = nil
        model.workPair = []
        dismiss()
    }
}

/// The window's size on screen; a snapshot page takes the height its content needs.
private struct WindowSize: ViewModifier {
    let snapshot: Bool
    func body(content: Content) -> some View {
        if snapshot {
            content.fixedSize(horizontal: false, vertical: true)
        } else {
            content.frame(minWidth: 980, idealWidth: 1080, minHeight: 640, idealHeight: 820)
        }
    }
}

// MARK: Overview

/// Business first: what was delivered and what it cost against the period before, this month's budget, spend per day, then
/// where your own time went.
struct OverviewPanel: View {
    let report: JSON
    let business: BusinessReport?
    let period: String
    let page: Int
    @State private var copied = false
    @State private var showDays = SnapshotFixture.openAll
    @State private var showProjects = SnapshotFixture.openAll
    @State private var showTrends = SnapshotFixture.openAll

    private static let totals = ExploreQuery(dataset: "activity", measures: ["cost", "active_sec"])
    private static let daily = ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["cost"])
    private static let heat = ExploreQuery(dataset: "activity", by: ["weekday", "hour"], measures: ["active_sec"], limit: 500)

    var body: some View {
        AnalyticsSections {
            Loader(queries: [Self.totals], previous: [Self.totals], period: period, page: page) { a in
                let all = BusinessReport.Metric(value: a[0].total("cost"), previous: a[1].total("cost"))
                let allSpend = ReportTileItem(label: "All spend", value: BusinessFormat.money(all.value), metric: all, better: .neither)
                if let business {
                    BusinessHeadline(report: business, extra: [allSpend])
                    BusinessBudgetBar(report: business)
                } else {
                    ReportGrid(minimum: 200) {
                        ReportTile(label: allSpend.label, value: allSpend.value, metric: all, better: .neither, since: BusinessFormat.previousName(period))
                    }
                }
                Text("\"All spend\" is every errand and commission, estimated from the agents' token use; the other money figures count commissions only.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
            Loader(queries: [Self.daily], period: period, page: page) { a in
                ReportSection("Spend per day", note: "Everything the agents spent, split by model.") {
                    AnswerChart(answer: a[0], measure: "cost", height: 170)
                }
            }
            // The totals again, for active time; the cache answers them.
            Loader(queries: [Self.totals], period: period, page: page) { a in yourTime(active: a[0].total("active_sec")) }
            Loader(queries: [Self.heat], period: period, page: page) { a in
                ReportSection("When you work", note: "Active time by hour and day of the week.") {
                    Heatmap(answer: a[0])
                    DisclosureGroup("By hour and weekday", isExpanded: $showTrends) { trends }
                }
            }
        }
    }

    // Your time

    private func yourTime(active: Double) -> some View {
        let o = report.obj("overview")
        return VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Your time").font(AppFont.section)
                    Text("Typed, viewed and agent time overlap, so each kind is counted on its own.").font(AppFont.meta).foregroundStyle(.secondary)
                }
                Spacer()
                Button(copied ? "Copied" : "Copy hours CSV") {
                    copyToPasteboard(report.str("hours_csv"))
                    copied = true
                }
                .disabled(report.str("hours_csv").isEmpty)
            }
            ReportGrid(minimum: 150) {
                ReportFigure(label: "Active time", value: formatMeasure("sec", active), note: "typed, viewed or agents")
                ReportFigure(label: "Typed", value: Fmt.duration(o.int("typed_sec") ?? 0))
                ReportFigure(label: "Viewed", value: Fmt.duration(o.int("viewed_sec") ?? 0))
                ReportFigure(label: "Agents working", value: Fmt.duration(o.int("agent_sec") ?? 0))
                ReportFigure(label: "In meetings", value: Fmt.duration(o.int("meeting_sec") ?? 0))
                if (o.int("out_of_office_sec") ?? 0) > 0 {
                    ReportFigure(label: "Out of office", value: Fmt.duration(o.int("out_of_office_sec") ?? 0),
                                 note: "\(Fmt.duration(o.int("worked_out_of_office_sec") ?? 0)) worked")
                }
            }
            ReportCard {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    Text("Hours per day").font(AppFont.label)
                    daysChart
                    DisclosureGroup("Each day", isExpanded: $showDays) {
                        DataTable(headers: ["Day", "Typed", "Viewed", "Agents", "Meetings"],
                                  rows: report.list("time").map { [$0.str("day"), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec"), dur($0, "meeting_sec")] })
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack(alignment: .top, spacing: AppSpacing.xl) {
                ReportSection("Hours by project") {
                    RankedBars(rows: report.list("repos").map { (project($0), hrs($0)) }, format: { String(format: "%.1fh", $0) })
                    DisclosureGroup("Typed, viewed, agents and meetings", isExpanded: $showProjects) {
                        DataTable(headers: ["Project", "Typed", "Viewed", "Agents", "Meetings"],
                                  rows: report.list("repos").map { [project($0), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec"), dur($0, "meeting_sec")] })
                    }
                }
                if !report.list("categories").isEmpty {
                    ReportSection("Hours by category", note: "From your calendar.") {
                        RankedBars(rows: report.list("categories").map { ($0.str("category"), Double($0.int("total_sec") ?? 0) / 3600) },
                                   format: { String(format: "%.1fh", $0) })
                        DataTable(headers: ["Category", "Work", "Meetings", "Out of office", "Total"],
                                  rows: report.list("categories").map {
                                      [$0.str("category"), dur($0, "work_sec"), dur($0, "meeting_sec"), dur($0, "ooo_sec"), dur($0, "total_sec")]
                                  })
                    }
                }
            }
            if report.bool("history") {
                Text("Includes time reconstructed from Claude Code transcripts, Grok logs and git history"
                     + ((o.int("history_sec") ?? 0) > 0 ? " (already counted)." : "."))
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
            if let idle = report.int("idle_min") {
                Text("Typing stops counting after \(idle) idle minutes.").font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder private var daysChart: some View {
        let days = report.list("time").flatMap { r in
            [("Typed", "typed_sec"), ("Viewed", "viewed_sec"), ("Agents", "agent_sec")].map { name, key in
                Pt(x: String(r.str("day").suffix(5)), series: name, y: Double(r.int(key) ?? 0) / 3600)
            }
        }
        if days.allSatisfy({ $0.y == 0 }) {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary)
        } else {
            Chart(days) { p in
                BarMark(x: .value("Day", p.x), y: .value("Hours", p.y)).foregroundStyle(by: .value("Kind", p.series)).cornerRadius(2)
            }
            .chartForegroundStyleScale(domain: ["Typed", "Viewed", "Agents"], range: [ReportColor.blue, ReportColor.orange, ReportColor.aqua])
            .chartYAxisLabel("hours")
            .frame(height: 170)
        }
    }

    /// Typed, viewed and agent hours by hour of the day and by day of the week, from the report's `hours` and `weekdays`.
    @ViewBuilder private var trends: some View {
        let hours = kindPoints(report.list("hours")) { String(format: "%02d", Int($0.int("hour") ?? 0)) }
        let days = kindPoints(report.list("weekdays")) { String($0.str("name").prefix(3)) }
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            if hours.allSatisfy({ $0.y == 0 }) && days.allSatisfy({ $0.y == 0 }) {
                Text("Nothing recorded in this period.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                ReportChartBlock(title: "By hour of day") { kindChart(hours) }
                ReportChartBlock(title: "By day of week") { kindChart(days) }
                HStack(spacing: AppSpacing.page) {
                    ReportLegend(color: ReportColor.blue, text: "Typed")
                    ReportLegend(color: ReportColor.orange, text: "Viewed")
                    ReportLegend(color: ReportColor.aqua, text: "Agents")
                }
            }
        }
        .padding(.top, AppSpacing.md)
    }

    private func kindPoints(_ rows: [JSON], label: (JSON) -> String) -> [Pt] {
        rows.flatMap { r in
            [("Typed", "typed_sec"), ("Viewed", "viewed_sec"), ("Agents", "agent_sec")].map { name, key in
                Pt(x: label(r), series: name, y: Double(r.int(key) ?? 0) / 3600)
            }
        }
    }

    private func kindChart(_ data: [Pt]) -> some View {
        Chart(data) { p in
            BarMark(x: .value("When", p.x), y: .value("Hours", p.y)).foregroundStyle(by: .value("Kind", p.series)).cornerRadius(2)
        }
        .chartXScale(domain: data.reduce(into: [String]()) { if !$0.contains($1.x) { $0.append($1.x) } })
        .chartForegroundStyleScale(domain: ["Typed", "Viewed", "Agents"], range: [ReportColor.blue, ReportColor.orange, ReportColor.aqua])
        .chartLegend(.hidden)
        .chartYAxisLabel("hours")
    }

    private func project(_ r: JSON) -> String { r.str("repo").isEmpty ? "(none)" : r.str("repo") }
    private func hrs(_ r: JSON) -> Double { Double((r.int("typed_sec") ?? 0) + (r.int("viewed_sec") ?? 0) + (r.int("agent_sec") ?? 0)) / 3600 }
    private func dur(_ row: JSON, _ key: String) -> String { Fmt.duration(row.int(key) ?? 0) }
}
