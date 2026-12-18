import AgentKit
import AppKit
import Charts
import SwiftUI

// MARK: Colours

/// The report's chart colours: the validated categorical order (blue, orange, aqua, yellow, magenta), each with its own step for
/// the dark surface. Text never takes these; a swatch beside it carries the identity.
enum ReportColor {
    private static func pair(_ light: UInt32, _ dark: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            let hex = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light
            return NSColor(srgbRed: CGFloat((hex >> 16) & 255) / 255, green: CGFloat((hex >> 8) & 255) / 255, blue: CGFloat(hex & 255) / 255, alpha: 1)
        })
    }
    static let blue = pair(0x257de0, 0x338ced)
    static let orange = pair(0xf47230, 0xe76624)
    static let aqua = pair(0x00b894, 0x00a888)
    static let yellow = pair(0xf2a600, 0xd28e05)
    static let magenta = pair(0xee7fac, 0xe24d8b)
}

// MARK: Sheet and screen

/// The Factory view's Analytics: the business report in a sheet.
struct BusinessReportSheet: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var model: AppModel
    /// Delivery (for a project manager) opens first; Costs is the original report, unchanged.
    @State private var view = ReportKind.delivery

    enum ReportKind: String { case delivery = "Delivery", costs = "Costs" }

    var body: some View {
        VStack(spacing: 0) {
            Picker("Report", selection: $view) {
                Text("Delivery").tag(ReportKind.delivery)
                Text("Costs").tag(ReportKind.costs)
            }
            .pickerStyle(.segmented).labelsHidden().fixedSize()
            .padding(.top, AppSpacing.xl)
            .accessibilityLabel("Report view")
            switch view {
            case .delivery:
                DeliveryReportView(onOpen: { id in
                    model.selectedID = SidebarID.work(id)
                    model.open = nil
                    model.workPair = []
                    dismiss()
                })
            case .costs:
                BusinessReportView()
            }
            Divider()
            HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
                .padding(.horizontal, AppSpacing.section).padding(.vertical, AppSpacing.xl)
        }
        .frame(minWidth: 960, idealWidth: 1040, minHeight: 640, idealHeight: 780)
    }
}

/// Where the time and money went, in plain words: loads the report for a month, quarter or year and draws it.
struct BusinessReportView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @State private var period = "quarter"
    @State private var page = 0
    @State private var report: BusinessReport?
    @State private var loading = false
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.page) {
            header
            ErrorLine(text: error)
            ScrollView {
                if let report {
                    if report.isEmpty { empty(report) } else { BusinessReportBody(report: report).padding(.bottom, AppSpacing.wide) }
                } else if loading {
                    ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
                }
            }
        }
        .padding(.horizontal, AppSpacing.section).padding(.top, AppSpacing.section)
        .task(id: "\(period)-\(page)") { await load() }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            HStack(alignment: .firstTextBaseline) {
                Text("Report").font(AppFont.title)
                Spacer()
                if loading { ProgressView().controlSize(.small) }
                Button("Export CSV") { Task { await exportCSV() } }.disabled(report == nil)
                Button("Export PDF") { exportPDF() }.disabled(report == nil || report?.isEmpty == true)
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

    private func empty(_ r: BusinessReport) -> some View {
        VStack(spacing: AppSpacing.md) {
            Image(systemName: "tray").font(.system(size: 34)).foregroundStyle(.tertiary)
            Text("No requests in this period").font(AppFont.section)
            Text("Nothing was started, delivered or spent between \(r.rangeText). Use the arrows to look at another period.")
                .font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity, minHeight: 280)
    }

    private func load() async {
        if SnapshotFixture.useFixtures { report = BusinessReport(SnapshotFixture.businessReport); return }
        loading = true; error = ""
        defer { loading = false }
        do { report = BusinessReport(try await model.getJSON("/v1/analytics/business?period=\(period)&page=\(page)")) }
        catch { self.error = errorText(error) }
    }

    private func exportCSV() async {
        do {
            let data = try await model.client.get("/v1/analytics/business?period=\(period)&page=\(page)&format=csv")
            let panel = NSSavePanel()
            panel.nameFieldStringValue = "Report \(BusinessFormat.fileStem(period: period, from: report?.from ?? "")).csv"
            panel.allowedContentTypes = [.commaSeparatedText]
            if panel.runModal() == .OK, let url = panel.url { try data.write(to: url) }
        } catch { self.error = errorText(error) }
    }

    private func exportPDF() {
        guard let report else { return }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "Report \(BusinessFormat.fileStem(period: period, from: report.from)).pdf"
        panel.allowedContentTypes = [.pdf]
        guard panel.runModal() == .OK, let url = panel.url else { return }
        if !BusinessReportExport.writePDF(report, theme: theme, to: url) { error = "The PDF could not be saved." }
    }
}

enum BusinessReportExport {
    /// The report as one tall PDF page, drawn light so it prints the same everywhere.
    @MainActor
    static func writePDF(_ report: BusinessReport, theme: AppTheme, to url: URL) -> Bool {
        let page = BusinessReportBody(report: report, title: true)
            .padding(AppSpacing.wide)
            .frame(width: 960)
            .background(Color.white)
            .environment(\.appTheme, theme)
            .environment(\.colorScheme, .light)
        let renderer = ImageRenderer(content: page)
        var ok = false
        renderer.render { size, draw in
            var box = CGRect(origin: .zero, size: size)
            guard let ctx = CGContext(url as CFURL, mediaBox: &box, nil) else { return }
            ctx.beginPDFPage(nil)
            draw(ctx)
            ctx.endPDFPage()
            ctx.closePDF()
            ok = true
        }
        return ok
    }
}

// MARK: Body

/// The report itself, without controls: the screen draws it in a scroll view and the PDF export renders it as is.
struct BusinessReportBody: View {
    let report: BusinessReport
    var title = false
    @Environment(\.appTheme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            if title {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Text("Report").font(AppFont.title)
                    Text(report.rangeText).font(AppFont.body).foregroundStyle(.secondary)
                }
            }
            tiles
            budget
            money
            time
            delivery
            requests
            notes
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // Headline

    private var tiles: some View {
        let prev = BusinessFormat.previousName(report.period)
        return LazyVGrid(columns: [GridItem(.adaptive(minimum: 200), spacing: AppSpacing.xl)], alignment: .leading, spacing: AppSpacing.xl) {
            ReportTile(label: "Requests delivered", value: BusinessFormat.count(report.delivered.value), metric: report.delivered, better: .higher, since: prev)
            ReportTile(label: "Spend", value: BusinessFormat.money(report.spend.value), metric: report.spend, better: .neither, since: prev)
            ReportTile(label: "Cost per request", value: BusinessFormat.money(report.costPerDelivered.value), metric: report.costPerDelivered, better: .lower, since: prev)
            ReportTile(label: "Time to deliver", value: BusinessFormat.duration(report.leadTime.value), metric: report.leadTime, better: .lower, since: prev)
            ReportTile(label: "Your time", value: BusinessFormat.duration(report.ownerTime.value), metric: report.ownerTime, better: .neither, since: prev)
            ReportTile(label: "Agent hours per hour of yours", value: BusinessFormat.trim(report.agentPerOwnerHour.value), metric: report.agentPerOwnerHour, better: .higher, since: prev)
            ReportTile(label: "Waiting on you", value: BusinessFormat.duration(report.waitingOnYou.value), metric: report.waitingOnYou, better: .lower, since: prev)
        }
    }

    private var budget: some View {
        let over = report.monthBudget.map { report.monthProjection > $0 } ?? false
        let scale = max(report.monthBudget ?? 0, report.monthProjection, report.monthSpend, 1)
        return ReportCard {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                HStack(alignment: .firstTextBaseline) {
                    Text("This month").font(AppFont.section)
                    Spacer()
                    if over {
                        Label("On course to go over budget", systemImage: "exclamationmark.triangle.fill").font(AppFont.meta).foregroundStyle(theme.bad)
                    }
                }
                GeometryReader { geo in
                    ZStack(alignment: .leading) {
                        Capsule().fill(Color.primary.opacity(0.08))
                        Capsule().fill(ReportColor.blue.opacity(0.35)).frame(width: geo.size.width * report.monthProjection / scale)
                        Capsule().fill(ReportColor.blue).frame(width: geo.size.width * report.monthSpend / scale)
                        if let b = report.monthBudget {
                            Rectangle().fill(Color.primary.opacity(0.7)).frame(width: 2, height: 14).offset(x: geo.size.width * b / scale - 1)
                        }
                    }
                }
                .frame(height: 8)
                .accessibilityHidden(true)
                HStack(spacing: AppSpacing.page) {
                    ReportLegend(color: ReportColor.blue, text: "Spent \(BusinessFormat.money(report.monthSpend))")
                    ReportLegend(color: ReportColor.blue.opacity(0.35), text: "Projected by month end \(BusinessFormat.money(report.monthProjection))")
                    if let b = report.monthBudget { ReportLegend(color: .primary.opacity(0.7), text: "Budget \(BusinessFormat.money(b))", tick: true) }
                    else { Text("No budget set").font(AppFont.meta).foregroundStyle(.secondary) }
                }
            }
        }
    }

    // Money

    private var money: some View {
        let total = report.spend.value
        return ReportSection("Where the money went", note: "Spend by project, by type of work and by stage, in this period.") {
            HStack(alignment: .top, spacing: AppSpacing.wide) {
                ReportBarList(title: "By project", rows: report.byProject.map { .init(label: $0.label, value: $0.spend, text: BusinessFormat.money($0.spend), detail: share($0.spend, total)) }, color: ReportColor.blue)
                ReportBarList(title: "By type of work", rows: report.byType.map { .init(label: $0.label, value: $0.spend, text: BusinessFormat.money($0.spend), detail: share($0.spend, total)) }, color: ReportColor.blue)
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    ReportBarList(title: "By stage", rows: report.byStage.map {
                        .init(label: $0.label, value: $0.spend, text: BusinessFormat.money($0.spend), detail: share($0.spend, total), highlight: $0.key == "rework")
                    }, color: ReportColor.blue)
                    if report.reworkSpend > 0 {
                        Label("\(BusinessFormat.percent(report.reworkSharePct)) of spend, \(BusinessFormat.money(report.reworkSpend)), went on redoing work.", systemImage: "arrow.triangle.2.circlepath")
                            .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
    }

    private func share(_ v: Double, _ total: Double) -> String { total > 0 ? BusinessFormat.percent(BusinessFormat.share(v, of: total)) : "" }

    // Time

    private static let stageNames: [(String, Color, KeyPath<BusinessReport.TimeByType, Double>)] = [
        ("Planning", ReportColor.blue, \.planning),
        ("Waiting for your approval", ReportColor.orange, \.awaitingApproval),
        ("Building", ReportColor.aqua, \.building),
        ("Checking", ReportColor.yellow, \.checking),
        ("Waiting on your answers", ReportColor.magenta, \.waitingOnYou),
    ]

    private var time: some View {
        let widest = max(report.timeByType.map(\.total).max() ?? 1, 1)
        return ReportSection("Where the time went", note: "From the request coming in to it being delivered, by type of work.") {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                ReportFlowRow {
                    ForEach(Self.stageNames, id: \.0) { ReportLegend(color: $0.1, text: $0.0) }
                }
                if report.timeByType.isEmpty {
                    Text("No finished requests to show yet.").font(AppFont.body).foregroundStyle(.secondary)
                }
                ForEach(report.timeByType, id: \.key) { t in
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(t.label).font(AppFont.label)
                            Text("\(t.requests) request\(t.requests == 1 ? "" : "s")").font(AppFont.meta).foregroundStyle(.secondary)
                            Spacer()
                            Text("Average \(BusinessFormat.duration(t.averageLeadSec)) to deliver").font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit()
                        }
                        ReportStackedBar(segments: Self.stageNames.map { ($0.0, $0.1, t[keyPath: $0.2]) }, scale: widest)
                        Text(Self.stageNames.filter { t[keyPath: $0.2] > 0 }.map { "\($0.0) \(BusinessFormat.duration(t[keyPath: $0.2]))" }.joined(separator: "  ·  "))
                            .font(AppFont.note).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.8)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel(Text("\(t.label), \(t.requests) requests, average \(BusinessFormat.duration(t.averageLeadSec)) to deliver"))
                }
            }
        }
    }

    // Delivery

    private var delivery: some View {
        let p = report.predictability
        return ReportSection("Delivery", note: "How much was delivered, how long it took, and how reliable it was.") {
            VStack(alignment: .leading, spacing: AppSpacing.wide) {
                HStack(alignment: .top, spacing: AppSpacing.wide) {
                    ReportChartBlock(title: "Delivered per week") {
                        Chart(report.weekly, id: \.start) { w in
                            BarMark(x: .value("Week", BusinessFormat.parse(w.start) ?? .now, unit: .weekOfYear), y: .value("Delivered", w.delivered), width: .ratio(0.6))
                                .foregroundStyle(ReportColor.blue)
                                .clipShape(UnevenRoundedRectangle(topLeadingRadius: 4, topTrailingRadius: 4))
                        }
                        .chartXAxis { AxisMarks(values: .stride(by: .month)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated)) } }
                        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine().foregroundStyle(Color.primary.opacity(0.08)); AxisValueLabel() } }
                    }
                    ReportChartBlock(title: "Time to deliver, in days") {
                        let points = report.weekly.filter { $0.averageLeadSec > 0 }
                        Chart(points, id: \.start) { w in
                            LineMark(x: .value("Week", BusinessFormat.parse(w.start) ?? .now, unit: .weekOfYear), y: .value("Days", w.averageLeadSec / 86_400))
                                .foregroundStyle(ReportColor.blue).lineStyle(StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round))
                            PointMark(x: .value("Week", BusinessFormat.parse(w.start) ?? .now, unit: .weekOfYear), y: .value("Days", w.averageLeadSec / 86_400))
                                .foregroundStyle(ReportColor.blue).symbolSize(40)
                        }
                        .chartXAxis { AxisMarks(values: .stride(by: .month)) { _ in AxisValueLabel(format: .dateTime.month(.abbreviated)) } }
                        .chartYAxis { AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { _ in AxisGridLine().foregroundStyle(Color.primary.opacity(0.08)); AxisValueLabel() } }
                    }
                }
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    ReportStat(label: "On budget", value: p.estimated > 0 ? "\(p.within) of \(p.estimated)" : "No estimates",
                         detail: p.estimated > 0 ? "Finished within the estimate. \(p.over) over, \(p.under) under." : "Requests without an estimate are left out.")
                    ReportStat(label: "Right first time", value: BusinessFormat.percent(p.firstTryPct), detail: "Work accepted with no redo.")
                    ReportStat(label: "Merged", value: BusinessFormat.percent(p.mergedPct), detail: "Delivered work that has been taken into the product.")
                }
            }
        }
    }

    // Requests

    private var requests: some View {
        ReportSection("Requests", note: "\(report.requests.count) in this period.") {
            if report.requests.isEmpty {
                Text("No requests.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: AppSpacing.page, verticalSpacing: AppSpacing.md) {
                    GridRow {
                        ForEach(["Request", "Project", "Type", "Started", "Delivered", "Time to deliver", "Your time", "Cost", "Estimate", "PR"], id: \.self) {
                            Text($0).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                    Divider().gridCellUnsizedAxes(.horizontal)
                    ForEach(report.requests) { r in
                        GridRow {
                            Text(r.title).font(AppFont.body).lineLimit(2).frame(minWidth: 150, alignment: .leading)
                            cell(r.project)
                            cell(r.typeLabel)
                            cell(BusinessFormat.day(r.startedAt))
                            cell(r.state == "cancelled" ? "Cancelled" : r.deliveredAt.isEmpty ? "In progress" : BusinessFormat.day(r.deliveredAt))
                            cell(r.leadSec > 0 ? BusinessFormat.duration(r.leadSec) : "")
                            cell(BusinessFormat.duration(r.ownerSec))
                            cell(BusinessFormat.money(r.spend))
                            cell(r.estimateText)
                            if let url = URL(string: r.prURL), r.prNumber > 0 {
                                // Link text, not a Link view: the PDF renderer draws a placeholder for a Link control.
                                Text(prLink(r.prNumber, url)).font(AppFont.meta)
                            } else { Text("") }
                        }
                    }
                }
            }
        }
    }

    private func prLink(_ number: Int, _ url: URL) -> AttributedString {
        var s = AttributedString("#\(number)")
        s.link = url
        return s
    }

    private func cell(_ text: String) -> some View {
        Text(text).font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit().lineLimit(1)
    }

    // Notes

    @ViewBuilder private var notes: some View {
        if !report.notes.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                ForEach(report.notes, id: \.self) { Text($0).font(AppFont.meta).foregroundStyle(.secondary) }
            }
        }
    }
}

// MARK: Pieces

struct ReportCard<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View { OverviewCard { content.padding(AppSpacing.xxl) } }
}

struct ReportSection<Content: View>: View {
    let title: String
    let note: String
    @ViewBuilder var content: Content
    init(_ title: String, note: String, @ViewBuilder content: () -> Content) { self.title = title; self.note = note; self.content = content() }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(AppFont.section)
                Text(note).font(AppFont.meta).foregroundStyle(.secondary)
            }
            ReportCard { content }
        }
    }
}

/// One headline figure and how it moved. The arrow always shows the direction; colour only when better or worse is clear.
struct ReportTile: View {
    @Environment(\.appTheme) private var theme
    let label: String
    let value: String
    let metric: BusinessReport.Metric
    let better: BusinessFormat.Better
    let since: String

    var body: some View {
        let change = BusinessFormat.change(value: metric.value, previous: metric.previous, better: better)
        let tone: Color = change.tone == .good ? theme.good : change.tone == .bad ? theme.bad : .secondary
        OverviewCard {
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                Text(label).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                Text(value).font(.system(size: 26, weight: .semibold)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.6)
                if !change.text.isEmpty {
                    HStack(spacing: AppSpacing.xs) {
                        Image(systemName: change.direction == .up ? "arrow.up" : change.direction == .down ? "arrow.down" : "minus").font(.caption2.weight(.bold))
                        Text(change.text).font(AppFont.meta.weight(.medium))
                        Text("vs \(since)").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                    .foregroundStyle(tone)
                } else {
                    Text(" ").font(AppFont.meta)
                }
            }
            .padding(AppSpacing.xxl)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(Text("\(label), \(value), \(change.text.isEmpty ? "no earlier figure" : change.text + " compared with " + since)"))
    }
}

struct ReportStat: View {
    let label: String
    let value: String
    let detail: String
    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Text(label).font(AppFont.meta).foregroundStyle(.secondary)
            Text(value).font(.system(size: 22, weight: .semibold)).monospacedDigit()
            Text(detail).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

struct ReportChartBlock<Content: View>: View {
    let title: String
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text(title).font(AppFont.label)
            content.frame(height: 150)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct ReportLegend: View {
    let color: Color
    let text: String
    var tick = false
    var body: some View {
        HStack(spacing: AppSpacing.sm) {
            if tick { Rectangle().fill(color).frame(width: 2, height: 10) }
            else { RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 10, height: 10) }
            Text(text).font(AppFont.meta).foregroundStyle(.secondary)
        }
    }
}

/// A row of items that wraps.
struct ReportFlowRow<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        HStack(spacing: AppSpacing.page) { content }
    }
}

/// A list of thin horizontal bars with the figure at the end. A bar is rounded at its data end only.
struct ReportBarList: View {
    struct Row { let label: String; let value: Double; let text: String; let detail: String; var highlight = false }
    let title: String
    let rows: [Row]
    let color: Color

    var body: some View {
        let top = max(rows.map(\.value).max() ?? 1, 0.01)
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text(title).font(AppFont.label)
            if rows.isEmpty { Text("Nothing yet.").font(AppFont.meta).foregroundStyle(.secondary) }
            ForEach(rows, id: \.label) { r in
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(r.label).font(AppFont.body).lineLimit(1)
                        Spacer(minLength: AppSpacing.sm)
                        Text(r.text).font(AppFont.body).monospacedDigit()
                        if !r.detail.isEmpty { Text(r.detail).font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit().frame(width: 34, alignment: .trailing) }
                    }
                    GeometryReader { geo in
                        UnevenRoundedRectangle(topLeadingRadius: 0, bottomLeadingRadius: 0, bottomTrailingRadius: 4, topTrailingRadius: 4)
                            .fill(r.highlight ? ReportColor.orange : color)
                            .frame(width: max(2, geo.size.width * r.value / top))
                    }
                    .frame(height: 8)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }
}

/// One horizontal bar cut into stages, a 2pt gap between them. All bars share one scale so lengths compare.
struct ReportStackedBar: View {
    let segments: [(String, Color, Double)]
    let scale: Double

    var body: some View {
        GeometryReader { geo in
            let gaps = CGFloat(max(0, segments.filter { $0.2 > 0 }.count - 1)) * 2
            let usable = max(0, geo.size.width - gaps)
            HStack(spacing: 2) {
                ForEach(segments.filter { $0.2 > 0 }, id: \.0) { s in
                    RoundedRectangle(cornerRadius: 3)
                        .fill(s.1)
                        .frame(width: max(3, usable * s.2 / scale))
                        .help("\(s.0): \(BusinessFormat.duration(s.2))")
                }
                Spacer(minLength: 0)
            }
        }
        .frame(height: 14)
    }
}
