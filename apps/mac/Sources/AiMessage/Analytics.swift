import AgentKit
import AppKit
import Charts
import SwiftUI

// MARK: Formatting

/// Renders a measure the way its unit reads.
func formatMeasure(_ unit: String, _ v: Double) -> String {
    switch unit {
    case "sec":
        let s = Int64(v.rounded())
        return s < 60 ? "\(s)s" : Fmt.duration(s)
    case "usd": return v != 0 && abs(v) < 0.01 ? String(format: "$%.4f", v) : Fmt.dollars(v)
    case "pct": return String(format: "%.1f%%", v)
    case "tokens": return Fmt.tokens(Int64(v.rounded()))
    default: return NumberFormatter.localizedString(from: NSNumber(value: Int64(v.rounded())), number: .decimal)
    }
}

// MARK: Query

/// A JSON row with a stable identity, for ForEach.
struct KeyedJSON: Identifiable {
    let json: JSON
    let id: String
}

func keyed(_ list: [JSON], _ key: String) -> [KeyedJSON] {
    list.enumerated().map { KeyedJSON(json: $1, id: "\($1.str(key))#\($0)") }
}

/// One question for GET /v1/analytics/explore.
struct ExploreQuery: Equatable {
    var dataset = "activity"
    var by: [String] = []
    var measures: [String] = []
    var wheres: [Clause] = []
    var sort = ""
    var limit = 0
    var facets: [String] = []

    struct Clause: Equatable, Hashable {
        var dim: String
        var values: [String]
        var not = false
    }

    func path(period: String, page: Int) -> String {
        let keep = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-._~"))
        func enc(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: keep) ?? s }
        var items = ["dataset=\(enc(dataset))", "period=\(enc(period))", "page=\(page)"]
        if !by.isEmpty { items.append("by=\(enc(by.joined(separator: ",")))") }
        if !measures.isEmpty { items.append("measures=\(enc(measures.joined(separator: ",")))") }
        if !sort.isEmpty { items.append("sort=\(enc(sort))") }
        if limit > 0 { items.append("limit=\(limit)") }
        if !facets.isEmpty { items.append("facets=\(enc(facets.joined(separator: ",")))") }
        for w in wheres {
            items.append("where=\(enc("\(w.dim)\(w.not ? "!" : "")=\(w.values.joined(separator: ","))"))")
        }
        return "/v1/analytics/explore?" + items.joined(separator: "&")
    }
}

/// A chart point: x is the first grouping, series the second.
struct Pt: Identifiable {
    let id = UUID()
    let x: String
    let series: String
    let y: Double
}

/// What an explore answer holds, with typed reads.
struct Answer {
    var raw: JSON = [:]
    var groups: [JSON] { raw.list("groups") }
    var by: [String] { raw.strings("by") }
    var measures: [JSON] { raw.list("measures") }
    var totals: JSON { raw.obj("totals") }
    var notes: [String] { raw.strings("notes") }
    var isEmpty: Bool { groups.isEmpty }

    func unit(_ key: String) -> String { measures.first { $0.str("key") == key }?.str("unit") ?? "count" }
    func label(_ key: String) -> String { measures.first { $0.str("key") == key }?.str("label") ?? key }
    func total(_ key: String) -> Double { totals.double(key) ?? 0 }
    func value(_ g: JSON, _ key: String) -> Double { g.obj("values").double(key) ?? 0 }

    func points(_ measure: String) -> [Pt] {
        groups.map { g in
            let k = g.obj("keys")
            return Pt(x: by.first.map { k.str($0) } ?? "", series: by.count > 1 ? k.str(by[1]) : "", y: value(g, measure))
        }
    }

    /// The label of one group: its keys joined.
    func name(_ g: JSON) -> String { by.map { g.obj("keys").str($0) }.joined(separator: " · ") }
}

extension AppModel {
    func explore(_ q: ExploreQuery, period: String, page: Int) async throws -> Answer {
        Answer(raw: try await getJSON(q.path(period: period, page: page)))
    }
}

private let seriesColors: [Color] = [.accentColor, .orange, .teal, .pink, .purple, .yellow, .mint, .indigo, .brown, .cyan]

// MARK: Sheet

struct AnalyticsSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme
    @State private var period = "week"
    @State private var page = 0
    @State private var tab = "Overview"
    @State private var report: JSON = [:]
    @State private var loading = true
    @State private var error = ""
    @State private var copied = false

    private static let tabs = ["Overview", "Explore", "Tokens", "Tools", "Models", "Workflow", "Git", "Memory", "Questions", "Time", "Repos", "Branches",
                               "Pull requests", "Agents", "Sessions", "Trends", "Categories", "Spend"]

    /// Older daemons lack some keys; tabs that need them are left out.
    private var visibleTabs: [String] {
        Self.tabs.filter { t in
            switch t {
            case "Branches": return report["branches"] is [Any]
            case "Pull requests": return report["pull_requests"] is [Any]
            case "Trends": return report["hours"] is [Any] || report["weekdays"] is [Any]
            case "Categories": return !report.list("categories").isEmpty
            default: return true
            }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Analytics", subtitle: rangeText)
            HStack {
                Picker("Period", selection: $period) {
                    Text("Day").tag("day")
                    Text("Week").tag("week")
                    Text("Month").tag("month")
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
                Button { page += 1 } label: { Image(systemName: "chevron.left") }.help("Earlier")
                Button { page = max(0, page - 1) } label: { Image(systemName: "chevron.right") }
                    .disabled(page == 0).help("Later")
                Spacer()
                if loading { ProgressView().controlSize(.small) }
                Button(copied ? "Copied" : "Copy hours CSV") {
                    copyToPasteboard(report.str("hours_csv"))
                    copied = true
                }
                .disabled(report.str("hours_csv").isEmpty)
            }
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: AppSpacing.xs) {
                    ForEach(visibleTabs, id: \.self) { t in
                        Button { tab = t } label: {
                            Text(t).padding(.horizontal, AppSpacing.lg).padding(.vertical, AppSpacing.xs)
                                .background(tab == t ? Color.accentColor.opacity(0.25) : Color.clear, in: Capsule())
                                .foregroundStyle(tab == t ? Color.accentColor : Color.secondary)
                                .contentShape(Capsule())
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            ErrorLine(text: error)
            ScrollView { content.frame(maxWidth: .infinity, alignment: .leading) }
            HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(AppSpacing.section)
        .frame(minWidth: 860, idealWidth: 980, minHeight: 580, idealHeight: 680)
        .task(id: "\(period)-\(page)") { await load() }
    }

    private var rangeText: String {
        let from = String(report.str("from").prefix(10)), to = String(report.str("to").prefix(10))
        return from.isEmpty ? "" : "\(from) to \(to)"
    }

    private func load() async {
        loading = true; error = ""; copied = false
        defer { loading = false }
        do { report = try await model.getJSON("/v1/analytics?period=\(period)&page=\(page)") }
        catch { self.error = errorText(error) }
    }

    @ViewBuilder private var content: some View {
        switch tab {
        case "Overview": OverviewPanel(report: report, period: period, page: page)
        case "Explore": ExplorePanel(period: period, page: page)
        case "Tokens": TokensPanel(period: period, page: page)
        case "Tools": ToolsPanel(period: period, page: page)
        case "Models": ModelsPanel(period: period, page: page)
        case "Workflow": WorkflowPanel(period: period, page: page)
        case "Git": GitPanel(period: period, page: page)
        case "Memory": MemoryPanel(period: period, page: page)
        case "Questions": QuestionsPanel()
        case "Time":
            table(["Day", "Typed", "Viewed", "Agents", "Meetings"],
                  report.list("time").map { [$0.str("day"), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec"), dur($0, "meeting_sec")] })
        case "Repos":
            barList(report.list("repos").map { ($0.str("repo").isEmpty ? "(none)" : $0.str("repo"), hrs($0)) }, unit: "h")
            table(["Repo", "Typed", "Viewed", "Agents", "Meetings"],
                  report.list("repos").map { [$0.str("repo").isEmpty ? "(none)" : $0.str("repo"), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec"), dur($0, "meeting_sec")] })
        case "Branches":
            table(["Repo", "Branch", "Typed", "Viewed", "Agents"],
                  report.list("branches").map { [$0.str("repo"), $0.str("branch"), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec")] })
        case "Pull requests": pullRequestTable()
        case "Trends": trends
        case "Categories":
            barList(report.list("categories").map { ($0.str("category"), Double($0.int("total_sec") ?? 0) / 3600) }, unit: "h")
            table(["Category", "Work", "Meetings", "Out of office", "Total"],
                  report.list("categories").map {
                      [$0.str("category"), dur($0, "work_sec"), dur($0, "meeting_sec"), dur($0, "ooo_sec"), dur($0, "total_sec")]
                  })
        case "Agents":
            barList(report.list("agents").map { ($0.str("tool"), Double($0.int("agent_sec") ?? 0) / 3600) }, unit: "h")
            table(["Agent", "Time", "Tokens", "Spend"],
                  report.list("agents").map { [$0.str("tool"), dur($0, "agent_sec"), Fmt.tokens($0.int("total_tokens") ?? 0), spendText($0.str("spend"))] })
        case "Sessions":
            barList(report.list("sessions").prefix(12).map { (model.session($0.str("session_id"))?.name ?? String($0.str("session_id").prefix(8)), Double($0.int("agent_sec") ?? 0) / 3600) }, unit: "h")
            table(["Session", "Repo", "Agent", "Agent time", "Typed", "Viewed"],
                  report.list("sessions").map {
                      [model.session($0.str("session_id"))?.name ?? String($0.str("session_id").prefix(8)),
                       $0.str("repo"), $0.str("tool"), dur($0, "agent_sec"), dur($0, "typed_sec"), dur($0, "viewed_sec")]
                  })
        default:
            let spend = report.obj("spend")
            barList(spend.list("tools").map { ($0.str("tool"), Double($0.str("spend")) ?? 0) }, unit: "$")
            table(["Agent", "Spend", "Tokens", "Budget"],
                  spend.list("tools").map { t in
                      let cap = t.double("spend_budget").map { Fmt.dollars($0) } ?? "none"
                      let tcap = t.int("token_budget").map { Fmt.tokens($0) } ?? "none"
                      return [t.str("tool"), spendText(t.str("spend")), Fmt.tokens(t.int("total_tokens") ?? 0), "\(cap) / \(tcap) tokens"]
                  })
            if !spend.str("note").isEmpty {
                Text(spend.str("note")).font(AppFont.meta).foregroundStyle(.secondary).padding(.top, AppSpacing.sm)
            }
        }
    }

    @ViewBuilder private var trends: some View {
        let hours = timePoints(report.list("hours"), label: { String(format: "%02d", Int($0.int("hour") ?? 0)) })
        let days = timePoints(report.list("weekdays"), label: { String($0.str("name").prefix(3)) })
        VStack(alignment: .leading, spacing: AppSpacing.page) {
            if hours.allSatisfy({ $0.hours == 0 }) && days.allSatisfy({ $0.hours == 0 }) {
                Text("Nothing recorded in this period.").foregroundStyle(.secondary).padding(.top, AppSpacing.md)
            }
            if !hours.isEmpty { Text("By hour of day").font(AppFont.section); trendChart(hours) }
            if !days.isEmpty { Text("By day of week").font(AppFont.section); trendChart(days) }
        }
        .padding(.top, AppSpacing.md)
    }

    private func trendChart(_ data: [TimePoint]) -> some View {
        Chart(data) { p in
            BarMark(x: .value("When", p.label), y: .value("Hours", p.hours))
                .foregroundStyle(by: .value("Kind", p.series))
        }
        .chartXScale(domain: data.reduce(into: [String]()) { if !$0.contains($1.label) { $0.append($1.label) } })
        .chartYAxisLabel("hours")
        .frame(height: 160)
    }

    private func hrs(_ r: JSON) -> Double {
        Double((r.int("typed_sec") ?? 0) + (r.int("viewed_sec") ?? 0) + (r.int("agent_sec") ?? 0)) / 3600
    }

    private func dur(_ row: JSON, _ key: String) -> String { Fmt.duration(row.int(key) ?? 0) }

    private func barList(_ rows: [(String, Double)], unit: String) -> some View {
        RankedBars(rows: rows.map { ($0.0, $0.1) }, format: { unit == "$" ? Fmt.dollars($0) : String(format: "%.1fh", $0) })
    }

    private func table(_ headers: [String], _ rows: [[String]]) -> some View { DataTable(headers: headers, rows: rows) }

    /// One row per pull request. The PR number links to GitHub when the daemon
    /// has the URL. Fields an older daemon does not send read as "-".
    private func pullRequestTable() -> some View {
        let prs = report.list("pull_requests")
        let stateOf: (JSON) -> (String, Tone) = { p in
            (pullRequestState(p.str("state"), draft: p.bool("draft")), pullRequestStateTone(p.str("state"), draft: p.bool("draft")))
        }
        return DataTable(
            headers: ["PR", "Repo", "State", "Changes", "Review", "CI", "Typed", "Viewed", "Agents"],
            rows: prs.map { p in
                let title = p.str("title")
                return [
                    "#" + p.str("number") + (title.isEmpty ? "" : " " + title),
                    p.str("repo"),
                    stateOf(p).0,
                    pullRequestChanges(additions: Int(p.int("additions") ?? 0), deletions: Int(p.int("deletions") ?? 0), files: Int(p.int("changed_files") ?? 0)),
                    pullRequestReview(p.str("review")),
                    pullRequestCI(p.str("ci")),
                    dur(p, "typed_sec"), dur(p, "viewed_sec"), dur(p, "agent_sec"),
                ]
            },
            style: { r, c in
                let p = prs[r]
                switch c {
                case 0:
                    let link = p.str("url")
                    return CellStyle(link: link.isEmpty ? nil : URL(string: link))
                case 2:
                    return CellStyle(tint: theme.tone(stateOf(p).1))
                case 5:
                    switch p.str("ci").lowercased() {
                    case "passing": return CellStyle(tint: theme.tone(.good))
                    case "failing": return CellStyle(tint: theme.tone(.bad))
                    case "pending": return CellStyle(tint: theme.tone(.wait))
                    default: return CellStyle()
                    }
                default:
                    return CellStyle()
                }
            })
    }
}

struct TimePoint: Identifiable {
    let id = UUID()
    let label: String
    let series: String
    let hours: Double
}

func timePoints(_ rows: [JSON], label: (JSON) -> String) -> [TimePoint] {
    rows.flatMap { r in
        [("Typed", "typed_sec"), ("Viewed", "viewed_sec"), ("Agents", "agent_sec")].map { name, key in
            TimePoint(label: label(r), series: name, hours: Double(r.int(key) ?? 0) / 3600)
        }
    }
}

// MARK: Shared pieces

/// A card behind a block of stats or a chart.
struct Card<Content: View>: View {
    @Environment(\.appTheme) private var theme
    let title: String
    var subtitle = ""
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            VStack(alignment: .leading, spacing: 1) {
                Text(title).font(AppFont.section)
                if !subtitle.isEmpty { Text(subtitle).font(AppFont.meta).foregroundStyle(.secondary) }
            }
            content
        }
        .padding(AppSpacing.xxl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.surface, in: RoundedRectangle(cornerRadius: AppRadius.card))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.card).stroke(theme.isSystem ? Color.primary.opacity(0.08) : theme.muted.opacity(0.25)))
    }
}

/// One headline number.
struct Tile: View {
    @Environment(\.appTheme) private var theme
    let label: String
    let value: String
    var note = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            Text(value).font(AppFont.style(.title2).weight(.semibold).monospacedDigit()).lineLimit(1).minimumScaleFactor(0.7)
            Text(note.isEmpty ? " " : note).font(AppFont.note).foregroundStyle(.secondary).lineLimit(1)
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.surface, in: RoundedRectangle(cornerRadius: AppRadius.card))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.card).stroke(theme.isSystem ? Color.primary.opacity(0.08) : theme.muted.opacity(0.25)))
    }
}

struct TileGrid<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: AppSpacing.lg)], spacing: AppSpacing.lg) { content }
    }
}

/// Horizontal bars for a ranked list; hidden when every value is zero.
struct RankedBars: View {
    let rows: [(String, Double)]
    let format: (Double) -> String

    var body: some View {
        let data = rows.filter { $0.1 > 0 }
        if data.isEmpty {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary)
        } else {
            Chart(data.indices, id: \.self) { i in
                BarMark(x: .value("Amount", data[i].1), y: .value("Name", data[i].0))
                    .foregroundStyle(Color.accentColor.gradient)
                    .cornerRadius(3)
                    .annotation(position: .trailing) {
                        Text(format(data[i].1)).font(AppFont.note).foregroundStyle(.secondary)
                    }
            }
            .chartYScale(domain: data.map { $0.0 })
            .chartYAxis {
                AxisMarks(position: .leading) { value in
                    AxisValueLabel {
                        // Long repo and session names are cut in the middle; the full name is on hover.
                        let name = value.as(String.self) ?? ""
                        Text(name).lineLimit(1).truncationMode(.middle).help(name)
                    }
                }
            }
            .chartXAxis(.hidden)
            .frame(height: CGFloat(max(60, data.count * 26 + 16)))
        }
    }
}

/// Per-cell extras for DataTable: a link to open, and a text colour.
struct CellStyle {
    var link: URL?
    var tint: Color?
}

/// Rows under bold headers, with zebra rows and hairline separators. The first
/// column is left-aligned; other columns right-align when they hold numbers.
/// Long text is cut in the middle with the full value on hover, and the table
/// scrolls sideways instead of squeezing its columns.
struct DataTable: View {
    @Environment(\.appTheme) private var theme
    @Environment(\.appZoom) private var zoom
    let headers: [String]
    let rows: [[String]]
    var style: (_ row: Int, _ col: Int) -> CellStyle = { _, _ in CellStyle() }

    var body: some View {
        if rows.isEmpty {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary).padding(.top, AppSpacing.md)
        } else {
            let numeric = headers.indices.map { c in c > 0 && isNumericColumn(rows.map { c < $0.count ? $0[c] : "" }) }
            ViewThatFits(in: .horizontal) {
                grid(numeric)
                ScrollView(.horizontal) { grid(numeric) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.top, AppSpacing.xs)
        }
    }

    private func grid(_ numeric: [Bool]) -> some View {
        Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
            GridRow {
                ForEach(headers.indices, id: \.self) { c in cell(headers[c], row: nil, col: c, numeric: numeric[c]) }
            }
            ForEach(rows.indices, id: \.self) { r in
                GridRow {
                    ForEach(headers.indices, id: \.self) { c in
                        cell(c < rows[r].count ? rows[r][c] : "", row: r, col: c, numeric: numeric[c])
                    }
                }
            }
        }
    }

    private func cell(_ text: String, row: Int?, col: Int, numeric: Bool) -> some View {
        let s = row.map { style($0, col) } ?? CellStyle()
        let header = row == nil
        var label = Text(text)
            .font((header ? AppFont.meta.weight(.semibold) : AppFont.body).font(zoom: zoom))
            .foregroundStyle(header ? Color.secondary : (s.tint ?? Color.primary))
        if numeric { label = label.monospacedDigit() }
        let content = Group {
            if let url = s.link, !header {
                Link(destination: url) { label.lineLimit(1).truncationMode(.middle) }
            } else {
                label.lineLimit(1).truncationMode(.middle).textSelection(.enabled)
            }
        }
        let zebra = !header && row.map { $0 % 2 == 1 } == true
        let band = theme.isSystem ? Color.primary : theme.muted
        return content
            .help(text)
            .frame(maxWidth: 260, alignment: numeric ? .trailing : .leading)
            .frame(minWidth: numeric ? 40 : 60, alignment: numeric ? .trailing : .leading)
            .padding(.horizontal, AppSpacing.lg)
            .padding(.vertical, header ? 6 : 4)
            .background(header ? band.opacity(theme.isSystem ? 0.06 : 0.14) : (zebra ? band.opacity(theme.isSystem ? 0.04 : 0.08) : Color.clear))
            .overlay(alignment: .bottom) {
                Rectangle().fill(Color.primary.opacity(header ? 0.18 : 0.07)).frame(height: header ? 1 : 0.5)
            }
    }
}

/// A table of an explore answer: group columns, then each measure.
struct AnswerTable: View {
    let answer: Answer
    var dimLabels: [String: String] = [:]

    var body: some View {
        let keys = answer.measures.map { $0.str("key") }
        let headers = answer.by.map { dimLabels[$0] ?? $0 } + answer.measures.map { $0.str("label") }
        var rows = answer.groups.map { g in
            answer.by.map { g.obj("keys").str($0) } + keys.map { formatMeasure(answer.unit($0), answer.value(g, $0)) }
        }
        let _ = {
            if !answer.by.isEmpty, !rows.isEmpty {
                rows.append(["Total"] + Array(repeating: "", count: max(0, answer.by.count - 1)) + keys.map { formatMeasure(answer.unit($0), answer.total($0)) })
            }
        }()
        DataTable(headers: headers, rows: rows)
    }
}

/// Bars or lines for one measure, split into series by the second grouping.
struct AnswerChart: View {
    let answer: Answer
    let measure: String
    var kind = "bars"
    var height: CGFloat = 200

    var body: some View {
        let data = answer.points(measure)
        let xs = data.reduce(into: [String]()) { if !$0.contains($1.x) { $0.append($1.x) } }
        let series = data.reduce(into: [String]()) { if !$0.contains($1.series) { $0.append($1.series) } }
        let unit = answer.unit(measure)
        let names = series.isEmpty ? [answer.label(measure)] : series.map { $0.isEmpty ? answer.label(measure) : $0 }
        if data.allSatisfy({ $0.y == 0 }) {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary).padding(.vertical, AppSpacing.md)
        } else {
            Chart(data) { p in
                if kind == "lines" {
                    LineMark(x: .value("Group", p.x), y: .value(answer.label(measure), p.y))
                        .foregroundStyle(by: .value("Series", p.series.isEmpty ? answer.label(measure) : p.series))
                        .interpolationMethod(.monotone)
                    PointMark(x: .value("Group", p.x), y: .value(answer.label(measure), p.y))
                        .foregroundStyle(by: .value("Series", p.series.isEmpty ? answer.label(measure) : p.series))
                        .symbolSize(18)
                } else {
                    BarMark(x: .value("Group", p.x), y: .value(answer.label(measure), p.y))
                        .foregroundStyle(by: .value("Series", p.series.isEmpty ? answer.label(measure) : p.series))
                        .cornerRadius(2)
                }
            }
            .chartForegroundStyleScale(domain: names, range: names.indices.map { seriesColors[$0 % seriesColors.count] })
            .chartXScale(domain: xs)
            .chartYAxis {
                AxisMarks { v in
                    AxisGridLine()
                    AxisValueLabel { if let d = v.as(Double.self) { Text(formatMeasure(unit, d)) } }
                }
            }
            .chartLegend(series.count > 1 ? .visible : .hidden)
            .frame(height: height)
        }
    }
}

/// A ranked bar list of one measure over the first grouping.
struct AnswerBars: View {
    let answer: Answer
    let measure: String
    var limit = 12

    var body: some View {
        let unit = answer.unit(measure)
        RankedBars(rows: answer.groups.prefix(limit).map { (answer.name($0), answer.value($0, measure)) },
                   format: { formatMeasure(unit, $0) })
    }
}

/// Loads an explore answer for the sheet's period and reloads when it changes.
struct Loader<Content: View>: View {
    @EnvironmentObject var model: AppModel
    let queries: [ExploreQuery]
    let period: String
    let page: Int
    @ViewBuilder var content: ([Answer]) -> Content
    @State private var answers: [Answer] = []
    @State private var error = ""
    @State private var loaded = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ErrorLine(text: error)
            if loaded { content(answers) } else { ProgressView().controlSize(.small).padding(.top, AppSpacing.section) }
        }
        .task(id: "\(period)-\(page)-\(queries.map { $0.path(period: period, page: page) }.joined())") { await load() }
    }

    private func load() async {
        error = ""
        do {
            var out: [Answer] = []
            for q in queries { out.append(try await model.explore(q, period: period, page: page)) }
            answers = out
            loaded = true
        } catch {
            self.error = errorText(error)
        }
    }
}

@MainActor func noteLines(_ answers: [Answer]) -> some View {
    VStack(alignment: .leading, spacing: AppSpacing.hairline) {
        ForEach(Array(Set(answers.flatMap { $0.notes })).sorted(), id: \.self) {
            Text($0).font(AppFont.meta).foregroundStyle(.secondary)
        }
    }
}

// MARK: Overview

struct OverviewPanel: View {
    let report: JSON
    let period: String
    let page: Int

    private static let totals = ExploreQuery(dataset: "activity", measures: ["active_sec", "cost", "total_tokens", "prompts", "tool_calls", "commits", "lines_added", "cache_hit_rate"])
    private static let heat = ExploreQuery(dataset: "activity", by: ["weekday", "hour"], measures: ["active_sec"], limit: 500)
    private static let daily = ExploreQuery(dataset: "activity", by: ["day"], measures: ["cost", "total_tokens", "prompts"])

    var body: some View {
        let o = report.obj("overview")
        VStack(alignment: .leading, spacing: AppSpacing.xxl) {
            Loader(queries: [Self.totals, Self.heat, Self.daily], period: period, page: page) { a in
                let t = a[0]
                TileGrid {
                    Tile(label: "Active time", value: formatMeasure("sec", t.total("active_sec")), note: "typed, watched or agent")
                    Tile(label: "Spend", value: formatMeasure("usd", t.total("cost")), note: "estimated")
                    Tile(label: "Tokens", value: formatMeasure("tokens", t.total("total_tokens")), note: "cache hit \(formatMeasure("pct", t.total("cache_hit_rate")))")
                    Tile(label: "Prompts", value: formatMeasure("count", t.total("prompts")))
                    Tile(label: "Tool calls", value: formatMeasure("count", t.total("tool_calls")))
                    Tile(label: "Commits", value: formatMeasure("count", t.total("commits")), note: "yours, from git")
                    Tile(label: "Lines written", value: formatMeasure("lines", t.total("lines_added")), note: "by edit tools")
                    Tile(label: "In meetings", value: Fmt.duration(o.int("meeting_sec") ?? 0))
                }
                Card(title: "Hours per day", subtitle: "Typed, viewed and agent time overlap, so the bars show each kind") {
                    daysChart
                }
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    Card(title: "Spend per day") { AnswerChart(answer: a[2], measure: "cost", height: 150) }
                    Card(title: "Prompts per day") { AnswerChart(answer: a[2], measure: "prompts", height: 150) }
                }
                Card(title: "When you work", subtitle: "Active time by hour and day of week") { Heatmap(answer: a[1]) }
                noteLines(a)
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
        .padding(.top, AppSpacing.md)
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
            .chartForegroundStyleScale(domain: ["Typed", "Viewed", "Agents"], range: Array(seriesColors.prefix(3)))
            .chartYAxisLabel("hours")
            .frame(height: 170)
        }
    }
}

/// Hour of day by day of week, shaded by size.
struct Heatmap: View {
    let answer: Answer
    private let weekdays = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]

    var body: some View {
        let cells = answer.groups.map { g -> (String, String, Double) in
            let k = g.obj("keys")
            return (k.str("weekday"), k.str("hour"), answer.value(g, "active_sec"))
        }
        let peak = cells.map { $0.2 }.max() ?? 0
        if peak <= 0 {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary)
        } else {
            Chart(cells.indices, id: \.self) { i in
                RectangleMark(x: .value("Hour", cells[i].1), y: .value("Day", cells[i].0), width: .ratio(0.92), height: .ratio(0.92))
                    .foregroundStyle(Color.accentColor.opacity(0.08 + 0.92 * cells[i].2 / peak))
                    .cornerRadius(2)
                    .accessibilityLabel("\(cells[i].0) \(cells[i].1):00")
                    .accessibilityValue(formatMeasure("sec", cells[i].2))
            }
            .chartXScale(domain: (0..<24).map { String(format: "%02d", $0) })
            .chartYScale(domain: weekdays.reversed())
            .chartXAxis { AxisMarks(values: (0..<24).filter { $0 % 3 == 0 }.map { String(format: "%02d", $0) }) }
            .frame(height: 190)
        }
    }
}

// MARK: Tokens

struct TokensPanel: View {
    let period: String
    let page: Int

    private static let queries = [
        ExploreQuery(dataset: "activity", measures: ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "thinking_tokens", "total_tokens", "cost", "cache_hit_rate", "cost_per_prompt", "web_searches"]),
        ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["cost"]),
        ExploreQuery(dataset: "activity", by: ["model"], measures: ["cost", "total_tokens", "output_tokens", "cache_hit_rate"], sort: "-cost"),
        ExploreQuery(dataset: "activity", by: ["session"], measures: ["cost", "total_tokens", "prompts"], sort: "-cost", limit: 10),
        ExploreQuery(dataset: "activity", by: ["repo"], measures: ["cost"], sort: "-cost", limit: 10),
        ExploreQuery(dataset: "activity", by: ["work"], measures: ["cost", "total_tokens", "prompts"], wheres: [.init(dim: "work", values: ["(none)"], not: true)], sort: "-cost", limit: 10),
        ExploreQuery(dataset: "activity", by: ["role"], measures: ["cost", "total_tokens"], wheres: [.init(dim: "role", values: ["(none)", "ordinary"], not: true)], sort: "-cost"),
    ]

    var body: some View {
        Loader(queries: Self.queries, period: period, page: page) { a in
            let t = a[0]
            TileGrid {
                Tile(label: "Estimated spend", value: formatMeasure("usd", t.total("cost")))
                Tile(label: "All tokens", value: formatMeasure("tokens", t.total("total_tokens")))
                Tile(label: "Output", value: formatMeasure("tokens", t.total("output_tokens")))
                Tile(label: "Cache hit rate", value: formatMeasure("pct", t.total("cache_hit_rate")), note: "of input read from cache")
                Tile(label: "Spend per prompt", value: formatMeasure("usd", t.total("cost_per_prompt")))
                Tile(label: "Thinking", value: formatMeasure("tokens", t.total("thinking_tokens")))
            }
            Card(title: "Spend per day", subtitle: "Split by model") { AnswerChart(answer: a[1], measure: "cost", height: 190) }
            Card(title: "Token mix") {
                RankedBars(rows: [("Input", t.total("input_tokens")), ("Output", t.total("output_tokens")),
                                  ("Cache read", t.total("cache_read_tokens")), ("Cache write", t.total("cache_write_tokens"))],
                           format: { formatMeasure("tokens", $0) })
            }
            HStack(alignment: .top, spacing: AppSpacing.xl) {
                Card(title: "Spend by session") { AnswerBars(answer: a[3], measure: "cost", limit: 10) }
                Card(title: "Spend by repo") { AnswerBars(answer: a[4], measure: "cost", limit: 10) }
            }
            if !a[5].groups.isEmpty {
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    Card(title: "Spend by work item", subtitle: "Manager and worker together") { AnswerBars(answer: a[5], measure: "cost", limit: 10) }
                    Card(title: "Spend by session role", subtitle: "Quick, manager and worker sessions") { AnswerTable(answer: a[6], dimLabels: ["role": "Role"]) }
                }
            }
            Card(title: "By model") { AnswerTable(answer: a[2]) }
            noteLines(a)
        }
        .padding(.top, AppSpacing.md)
    }
}

// MARK: Tools

struct ToolsPanel: View {
    let period: String
    let page: Int

    private static let queries = [
        ExploreQuery(dataset: "activity", measures: ["tool_calls", "tool_errors", "tool_denied", "tool_error_rate", "lines_added", "lines_removed", "web_searches", "web_fetches", "api_errors", "compactions"]),
        ExploreQuery(dataset: "activity", by: ["tool_name"], measures: ["tool_calls", "tool_errors", "tool_denied", "tool_error_rate", "lines_added"], wheres: [.init(dim: "tool_name", values: ["(none)"], not: true)], sort: "-tool_calls", limit: 25),
        ExploreQuery(dataset: "activity", by: ["day", "tool_name"], measures: ["tool_calls"], wheres: [.init(dim: "tool_name", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "activity", by: ["subagent"], measures: ["tool_calls", "output_tokens", "cost"]),
        ExploreQuery(dataset: "activity", by: ["permission_mode"], measures: ["tool_calls", "tool_denied"]),
    ]

    var body: some View {
        Loader(queries: Self.queries, period: period, page: page) { a in
            let t = a[0]
            TileGrid {
                Tile(label: "Tool calls", value: formatMeasure("count", t.total("tool_calls")))
                Tile(label: "Errors", value: formatMeasure("count", t.total("tool_errors")), note: formatMeasure("pct", t.total("tool_error_rate")) + " of calls")
                Tile(label: "Refused", value: formatMeasure("count", t.total("tool_denied")), note: "denied or blocked")
                Tile(label: "Lines written", value: formatMeasure("lines", t.total("lines_added")), note: "\(formatMeasure("lines", t.total("lines_removed"))) replaced")
                Tile(label: "Web", value: formatMeasure("count", t.total("web_searches") + t.total("web_fetches")), note: "searches and fetches")
                Tile(label: "API errors", value: formatMeasure("count", t.total("api_errors")), note: "\(formatMeasure("count", t.total("compactions"))) compactions")
            }
            Card(title: "Most used tools") { AnswerBars(answer: a[1], measure: "tool_calls", limit: 15) }
            Card(title: "Tool calls per day", subtitle: "Split by tool") { AnswerChart(answer: topSeries(a[2]), measure: "tool_calls", height: 190) }
            Card(title: "Reliability by tool") { AnswerTable(answer: a[1], dimLabels: ["tool_name": "Tool"]) }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Card(title: "Sub-agents") { AnswerTable(answer: a[3], dimLabels: ["subagent": "Sub-agent"]) }
                Card(title: "Permission mode") { AnswerTable(answer: a[4], dimLabels: ["permission_mode": "Mode"]) }
            }
            noteLines(a)
        }
        .padding(.top, AppSpacing.md)
    }

    /// Keeps the six busiest series so the legend stays readable.
    private func topSeries(_ a: Answer) -> Answer {
        var totals: [String: Double] = [:]
        for g in a.groups { totals[g.obj("keys").str("tool_name"), default: 0] += a.value(g, "tool_calls") }
        let keep = Set(totals.sorted { $0.value > $1.value }.prefix(6).map { $0.key })
        var out = a
        out.raw["groups"] = a.groups.filter { keep.contains($0.obj("keys").str("tool_name")) }
        return out
    }
}

// MARK: Models

struct ModelsPanel: View {
    let period: String
    let page: Int

    private static let queries = [
        ExploreQuery(dataset: "activity", by: ["model"], measures: ["cost", "total_tokens", "output_tokens", "messages", "output_per_reply", "cache_hit_rate", "thinking_tokens", "active_sec", "agent_sec"],
                     wheres: [.init(dim: "model", values: ["(none)"], not: true)], sort: "-cost"),
        ExploreQuery(dataset: "activity", by: ["effort"], measures: ["cost", "output_tokens", "messages", "output_per_reply"], wheres: [.init(dim: "effort", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["messages"], wheres: [.init(dim: "model", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "activity", by: ["agent"], measures: ["cost", "total_tokens", "agent_sec", "prompts", "tool_calls"], sort: "-cost"),
        ExploreQuery(dataset: "activity", by: ["entrypoint"], measures: ["messages", "cost"], wheres: [.init(dim: "entrypoint", values: ["(none)"], not: true)]),
    ]

    var body: some View {
        Loader(queries: Self.queries, period: period, page: page) { a in
            Card(title: "Spend by model") { AnswerBars(answer: a[0], measure: "cost") }
            Card(title: "Replies per day", subtitle: "Which model did the work") { AnswerChart(answer: a[2], measure: "messages", height: 180) }
            Card(title: "Models") { AnswerTable(answer: a[0], dimLabels: ["model": "Model"]) }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Card(title: "Effort") { AnswerTable(answer: a[1], dimLabels: ["effort": "Effort"]) }
                Card(title: "Agents") { AnswerTable(answer: a[3], dimLabels: ["agent": "Agent"]) }
            }
            Card(title: "Entry point", subtitle: "Terminal sessions against SDK and headless runs") { AnswerTable(answer: a[4], dimLabels: ["entrypoint": "Entry point"]) }
            noteLines(a)
        }
        .padding(.top, AppSpacing.md)
    }
}

// MARK: Workflow

struct WorkflowPanel: View {
    let period: String
    let page: Int

    private static let queries = [
        ExploreQuery(dataset: "sessions", measures: ["sessions", "avg_lifetime_sec", "working_sec", "waiting_sec", "approval_sec", "waiting_share", "cost_per_session", "fallbacks"]),
        ExploreQuery(dataset: "sessions", by: ["day"], measures: ["sessions"]),
        ExploreQuery(dataset: "sessions", by: ["repo"], measures: ["sessions", "waiting_sec", "approval_sec", "working_sec", "cost", "commits", "prs", "prs_merged"], sort: "-sessions", limit: 15),
        ExploreQuery(dataset: "prs", measures: ["prs", "merged", "merge_rate", "avg_time_to_merge_sec", "avg_size", "comments", "ci_failing", "failing_checks"]),
        ExploreQuery(dataset: "prs", by: ["state"], measures: ["prs", "avg_time_to_merge_sec", "avg_size", "comments"]),
        ExploreQuery(dataset: "commits", by: ["day"], measures: ["commits", "additions", "deletions"]),
        ExploreQuery(dataset: "todos", by: ["state"], measures: ["todos", "avg_cycle_sec"]),
        ExploreQuery(dataset: "sessions", by: ["work"], measures: ["sessions", "working_sec", "waiting_sec", "lifetime_sec", "cost", "commits"],
                     wheres: [.init(dim: "work", values: ["(none)"], not: true)], sort: "-cost", limit: 15),
    ]

    var body: some View {
        Loader(queries: Self.queries, period: period, page: page) { a in
            let s = a[0], p = a[3]
            TileGrid {
                Tile(label: "Sessions started", value: formatMeasure("count", s.total("sessions")))
                Tile(label: "Average lifetime", value: formatMeasure("sec", s.total("avg_lifetime_sec")))
                Tile(label: "Waiting on you", value: formatMeasure("sec", s.total("waiting_sec")), note: "\(formatMeasure("pct", s.total("waiting_share"))) of tracked time")
                Tile(label: "Waiting for approval", value: formatMeasure("sec", s.total("approval_sec")))
                Tile(label: "Pull requests", value: formatMeasure("count", p.total("prs")), note: "\(formatMeasure("pct", p.total("merge_rate"))) merged")
                Tile(label: "Time to merge", value: formatMeasure("sec", p.total("avg_time_to_merge_sec")), note: "average")
                Tile(label: "PR size", value: formatMeasure("lines", p.total("avg_size")), note: "lines changed, average")
                Tile(label: "CI failures", value: formatMeasure("count", p.total("ci_failing")), note: "\(formatMeasure("count", p.total("failing_checks"))) failing checks")
            }
            Card(title: "Sessions started per day") { AnswerChart(answer: a[1], measure: "sessions", height: 150) }
            Card(title: "Commits per day", subtitle: "Lines added and removed") {
                AnswerChart(answer: a[5], measure: "additions", height: 150)
            }
            Card(title: "Where sessions spend their time", subtitle: "Waiting on you is time an agent sat idle until you answered") {
                AnswerTable(answer: a[2], dimLabels: ["repo": "Repo"])
            }
            if !a[7].groups.isEmpty {
                Card(title: "Work items", subtitle: "Time and spend of each work item's manager and worker together") {
                    AnswerTable(answer: a[7], dimLabels: ["work": "Work item"])
                }
            }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Card(title: "Pull requests by state") { AnswerTable(answer: a[4], dimLabels: ["state": "State"]) }
                Card(title: "To-dos") { AnswerTable(answer: a[6], dimLabels: ["state": "State"]) }
            }
            noteLines(a)
        }
        .padding(.top, AppSpacing.md)
    }
}

// MARK: Git

/// Commits, pull requests, comments and issues, per repo and per day.
struct GitPanel: View {
    let period: String
    let page: Int

    private static let all = ["commits", "additions", "deletions", "prs_opened", "prs_merged", "prs_closed", "comments", "reviews", "inline_comments", "issues_opened", "issues_closed"]
    private static let queries = [
        ExploreQuery(dataset: "git", measures: all + ["files", "net_lines", "avg_commit_size"]),
        ExploreQuery(dataset: "git", by: ["day", "kind"], measures: ["events"]),
        ExploreQuery(dataset: "git", by: ["day", "repo"], measures: ["commits", "additions", "deletions"],
                     wheres: [.init(dim: "repo", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "git", by: ["repo"], measures: all, sort: "-commits", limit: 25),
        ExploreQuery(dataset: "git", by: ["repo", "day"], measures: all, limit: 400),
        ExploreQuery(dataset: "git", by: ["kind"], measures: ["events"], sort: "-events"),
        ExploreQuery(dataset: "git", by: ["author"], measures: ["commits", "additions", "deletions", "prs_opened", "comments", "reviews"],
                     wheres: [.init(dim: "author", values: ["(none)"], not: true)], sort: "-commits", limit: 15),
    ]

    var body: some View {
        Loader(queries: Self.queries, period: period, page: page) { a in
            let t = a[0]
            TileGrid {
                Tile(label: "Commits", value: formatMeasure("count", t.total("commits")), note: "\(formatMeasure("lines", t.total("net_lines"))) net lines")
                Tile(label: "Lines changed", value: formatMeasure("lines", t.total("additions") + t.total("deletions")),
                     note: "+\(formatMeasure("lines", t.total("additions"))) / -\(formatMeasure("lines", t.total("deletions")))")
                Tile(label: "PRs opened", value: formatMeasure("count", t.total("prs_opened")))
                Tile(label: "PRs merged", value: formatMeasure("count", t.total("prs_merged")), note: "\(formatMeasure("count", t.total("prs_closed"))) closed unmerged")
                Tile(label: "Comments", value: formatMeasure("count", t.total("comments")), note: "\(formatMeasure("count", t.total("inline_comments"))) inline")
                Tile(label: "Reviews", value: formatMeasure("count", t.total("reviews")))
                Tile(label: "Issues opened", value: formatMeasure("count", t.total("issues_opened")))
                Tile(label: "Issues closed", value: formatMeasure("count", t.total("issues_closed")))
            }
            Card(title: "Git activity per day", subtitle: "Commits, pull request steps, comments and issues") {
                AnswerChart(answer: a[1], measure: "events", height: 170)
            }
            Card(title: "Commits per day, by repo") { AnswerChart(answer: a[2], measure: "commits", height: 170) }
            Card(title: "By repo") { AnswerTable(answer: a[3], dimLabels: ["repo": "Repo"]) }
            Card(title: "By repo and day", subtitle: "Every number for every repo on every day") {
                AnswerTable(answer: a[4], dimLabels: ["repo": "Repo", "day": "Day"])
            }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Card(title: "By kind of event") { AnswerTable(answer: a[5], dimLabels: ["kind": "Kind"]) }
                Card(title: "By author") { AnswerTable(answer: a[6], dimLabels: ["author": "Author"]) }
            }
            Text("Commits and pull requests are the ones recorded against AiMessage sessions. Issues are the ones synced into to-dos, counted as opened when they first synced.")
                .font(AppFont.meta).foregroundStyle(.secondary)
            noteLines(a)
        }
        .padding(.top, AppSpacing.md)
    }
}

// MARK: Memory

/// How much memory is used: what hooks recall for the agent, what the agent
/// looks up itself, and what it saves.
struct MemoryPanel: View {
    let period: String
    let page: Int

    private static let queries = [
        ExploreQuery(dataset: "memory", measures: ["events", "recalls", "searches", "explores", "records", "hits", "empty", "hit_rate", "avg_hits", "injected_tokens", "saves_per_lookup"]),
        ExploreQuery(dataset: "memory", by: ["day", "source"], measures: ["events"]),
        ExploreQuery(dataset: "memory", by: ["repo"], measures: ["recalls", "searches", "records", "hit_rate", "empty"], sort: "-recalls", limit: 15),
        ExploreQuery(dataset: "memory", by: ["session"], measures: ["recalls", "searches", "records", "hit_rate"], sort: "-recalls", limit: 15),
        ExploreQuery(dataset: "memory", by: ["query"], measures: ["searches", "hits", "empty"], wheres: [.init(dim: "kind", values: ["search", "context"])], sort: "-searches", limit: 15),
        ExploreQuery(dataset: "memory", by: ["query"], measures: ["recalls", "hits"], wheres: [.init(dim: "result", values: ["no"]), .init(dim: "kind", values: ["recall"])], sort: "-recalls", limit: 15),
    ]

    var body: some View {
        Loader(queries: Self.queries, period: period, page: page) { a in
            let t = a[0]
            TileGrid {
                Tile(label: "Recalled by hook", value: formatMeasure("count", t.total("recalls")), note: "\(formatMeasure("tokens", t.total("injected_tokens"))) handed to agents")
                Tile(label: "Agent searches", value: formatMeasure("count", t.total("searches")), note: t.total("searches") == 0 ? "agents relied on hook recall only" : "agents looked things up themselves")
                Tile(label: "Saved", value: formatMeasure("count", t.total("records")), note: "\(formatMeasure("count", t.total("saves_per_lookup"))) per agent search")
                Tile(label: "Found something", value: formatMeasure("pct", t.total("hit_rate")), note: "\(formatMeasure("count", t.total("empty"))) found nothing")
                Tile(label: "Items per lookup", value: formatMeasure("count", t.total("avg_hits")), note: "average")
                Tile(label: "Graph explored", value: formatMeasure("count", t.total("explores")))
            }
            Card(title: "Memory use per day", subtitle: "Hook recall against lookups the agent made itself") {
                AnswerChart(answer: a[1], measure: "events", height: 170)
            }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Card(title: "By repo") { AnswerTable(answer: a[2], dimLabels: ["repo": "Repo"]) }
                Card(title: "By session") { AnswerTable(answer: a[3], dimLabels: ["session": "Session"]) }
            }
            Card(title: "What agents searched for") { AnswerTable(answer: a[4], dimLabels: ["query": "Query"]) }
            Card(title: "Prompts that recalled nothing", subtitle: "Gaps worth recording") { AnswerTable(answer: a[5], dimLabels: ["query": "Prompt"]) }
            noteLines(a)
        }
        .padding(.top, AppSpacing.md)
    }
}

// MARK: Questions

/// Every question builders and reviewers asked a planner, across all requests, newest first. It is not
/// tied to the sheet's period: it shows the latest few hundred.
struct QuestionsPanel: View {
    @EnvironmentObject var model: AppModel
    @State private var list: QuestionList?
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ErrorLine(text: error)
            if let list {
                let s = list.summary
                TileGrid {
                    Tile(label: "Asked", value: "\(s.asked)", note: "by builders and reviewers")
                    Tile(label: "Answered alone", value: "\(s.answeredAlone)", note: "the planner decided")
                    Tile(label: "Answered and told you", value: "\(s.answeredAndTold)")
                    Tile(label: "Sent to you", value: "\(s.sentToOwner)")
                    Tile(label: "Waiting", value: "\(s.waiting)")
                    Tile(label: "Typical wait", value: s.asked - s.waiting > 0 ? s.typicalWait : "None yet", note: "until the answer")
                }
                if list.items.isEmpty {
                    EmptyState(symbol: "questionmark.bubble", title: "No questions yet",
                               message: "When a builder or reviewer asks the planner something, it shows up here.")
                } else {
                    OverviewCard { QuestionRows(items: list.items, showRequest: true) }
                }
            } else if error.isEmpty {
                ProgressView().controlSize(.small).padding(.top, AppSpacing.section)
            }
        }
        .padding(.top, AppSpacing.md)
        .task { await load() }
    }

    private func load() async {
        if SnapshotFixture.useFixtures { list = QuestionList(SnapshotFixture.questions(all: true)); return }
        do { list = QuestionList(try await model.getJSON("/v1/work/questions?limit=200")); error = "" }
        catch { self.error = errorText(error) }
    }
}

// MARK: Explore

/// Pick a dataset, what to group by, what to add up and what to leave out.
struct ExplorePanel: View {
    @EnvironmentObject var model: AppModel
    let period: String
    let page: Int

    @State private var schema: [JSON] = []
    @State private var query = ExploreQuery(dataset: "activity", by: ["day"], measures: ["active_sec"])
    @State private var second = ""
    @State private var extra: Set<String> = []
    @State private var chart = "bars"
    @State private var answer: Answer?
    @State private var facets: [String: [JSON]] = [:]
    @State private var error = ""
    @State private var loading = false
    @State private var copied = false

    private var dataset: JSON { schema.first { $0.str("key") == query.dataset } ?? [:] }
    private var dims: [JSON] { dataset.list("dims") }
    private var measures: [JSON] { dataset.list("measures") }
    private func dimLabel(_ k: String) -> String { dims.first { $0.str("key") == k }?.str("label") ?? k }
    private func measureLabel(_ k: String) -> String { measures.first { $0.str("key") == k }?.str("label") ?? k }

    private var effective: ExploreQuery {
        var q = query
        q.by = [query.by.first, second.isEmpty ? nil : second].compactMap { $0 }.filter { !$0.isEmpty }
        q.measures = [query.measures.first ?? ""] + measures.map { $0.str("key") }.filter { extra.contains($0) && $0 != query.measures.first }
        q.facets = dims.map { $0.str("key") }.filter { !($0 == "session" || $0 == "title" || $0 == "work") }
        q.limit = query.limit
        return q
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ErrorLine(text: error)
            Card(title: "Question", subtitle: dataset.str("about")) {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    HStack(spacing: AppSpacing.xxl) {
                        labeled("Rows") {
                            Picker("", selection: Binding(get: { query.dataset }, set: { setDataset($0) })) {
                                ForEach(keyed(schema, "key")) { Text($0.json.str("label")).tag($0.id) }
                            }.labelsHidden().fixedSize()
                        }
                        labeled("Group by") {
                            Picker("", selection: Binding(get: { query.by.first ?? "" }, set: { query.by = $0.isEmpty ? [] : [$0] })) {
                                Text("Nothing (one total)").tag("")
                                ForEach(keyed(dims, "key")) { Text($0.json.str("label")).tag($0.id) }
                            }.labelsHidden().fixedSize()
                        }
                        labeled("then by") {
                            Picker("", selection: $second) {
                                Text("Nothing").tag("")
                                ForEach(keyed(dims.filter { $0.str("key") != query.by.first }, "key")) { Text($0.json.str("label")).tag($0.id) }
                            }.labelsHidden().fixedSize().disabled(query.by.isEmpty)
                        }
                    }
                    HStack(spacing: AppSpacing.xxl) {
                        labeled("Measure") {
                            Picker("", selection: Binding(get: { query.measures.first ?? "" }, set: { query.measures = [$0]; extra.remove($0) })) {
                                ForEach(keyed(measures, "key")) { Text($0.json.str("label")).tag($0.id) }
                            }.labelsHidden().fixedSize()
                        }
                        Menu {
                            ForEach(keyed(measures.filter { $0.str("key") != query.measures.first }, "key")) { km in
                                let m = km.json
                                Toggle(m.str("label"), isOn: Binding(get: { extra.contains(m.str("key")) },
                                                                      set: { if $0 { extra.insert(m.str("key")) } else { extra.remove(m.str("key")) } }))
                            }
                        } label: { Text(extra.isEmpty ? "More columns" : "\(extra.count) more columns") }
                            .menuStyle(.borderlessButton).fixedSize()
                        Picker("", selection: $chart) {
                            Text("Bars").tag("bars"); Text("Lines").tag("lines"); Text("Table").tag("table")
                        }.pickerStyle(.segmented).labelsHidden().fixedSize()
                        Picker("", selection: $query.limit) {
                            Text("Top 15").tag(15); Text("Top 50").tag(50); Text("All").tag(0)
                        }.labelsHidden().fixedSize()
                        Spacer()
                        if loading { ProgressView().controlSize(.small) }
                    }
                    filterRow
                }
            }
            if let a = answer {
                Card(title: titleText(a)) {
                    if a.isEmpty {
                        Text("Nothing recorded in this period.").foregroundStyle(.secondary)
                    } else {
                        if chart != "table", let m = a.measures.first?.str("key"), !a.by.isEmpty {
                            AnswerChart(answer: a, measure: m, kind: chart, height: 230)
                        }
                        AnswerTable(answer: a, dimLabels: Dictionary(uniqueKeysWithValues: dims.map { ($0.str("key"), $0.str("label")) }))
                        HStack {
                            Text(a.raw.int("group_count").map { "\($0) groups" } ?? "").font(AppFont.meta).foregroundStyle(.secondary)
                            Spacer()
                            Button(copied ? "Copied" : "Copy CSV") { copyToPasteboard(csv(a)); copied = true }.controlSize(.small)
                        }
                    }
                }
                noteLines([a])
            }
        }
        .padding(.top, AppSpacing.md)
        .task { await loadSchema() }
        .task(id: "\(period)-\(page)-\(effective.path(period: period, page: page))-\(chart == "table")") { await run() }
    }

    private func titleText(_ a: Answer) -> String {
        let m = a.measures.map { $0.str("label") }.first ?? ""
        return a.by.isEmpty ? m : "\(m) by \(a.by.map(dimLabel).joined(separator: ", then "))"
    }

    private func labeled<V: View>(_ label: String, @ViewBuilder _ v: () -> V) -> some View {
        HStack(spacing: AppSpacing.sm) { Text(label).font(AppFont.meta).foregroundStyle(.secondary); v() }
    }

    @ViewBuilder private var filterRow: some View {
        HStack(spacing: AppSpacing.sm) {
            Text("Only").font(AppFont.meta).foregroundStyle(.secondary)
            ForEach(Array(query.wheres.enumerated()), id: \.offset) { i, w in
                Button { query.wheres.remove(at: i) } label: {
                    HStack(spacing: AppSpacing.xs) {
                        Text("\(dimLabel(w.dim)) \(w.not ? "is not" : "is") \(w.values.joined(separator: " or "))").lineLimit(1)
                        Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                    }
                    .padding(.horizontal, AppSpacing.md).padding(.vertical, 3)
                    .background(Color.accentColor.opacity(0.18), in: Capsule())
                }.buttonStyle(.plain)
            }
            Menu {
                ForEach(keyed(dims.filter { !(facets[$0.str("key")] ?? []).isEmpty }, "key")) { kd in
                    let d = kd.json
                    Menu(d.str("label")) {
                        ForEach(keyed(Array((facets[d.str("key")] ?? []).prefix(40)), "value")) { kf in
                            let f = kf.json
                            Button(f.str("value")) { addFilter(d.str("key"), f.str("value"), not: false) }
                            Button("Not " + f.str("value")) { addFilter(d.str("key"), f.str("value"), not: true) }
                        }
                    }
                }
            } label: { Label("Add filter", systemImage: "line.3.horizontal.decrease") }
                .menuStyle(.borderlessButton).fixedSize()
            Spacer()
        }
    }

    private func addFilter(_ dim: String, _ value: String, not: Bool) {
        if let i = query.wheres.firstIndex(where: { $0.dim == dim && $0.not == not }) {
            if !query.wheres[i].values.contains(value) { query.wheres[i].values.append(value) }
        } else {
            query.wheres.append(.init(dim: dim, values: [value], not: not))
        }
    }

    private func setDataset(_ key: String) {
        guard key != query.dataset else { return }
        let d = schema.first { $0.str("key") == key } ?? [:]
        let first = d.list("measures").first?.str("key") ?? ""
        let byDefault = d.list("dims").first?.str("key") ?? ""
        query = ExploreQuery(dataset: key, by: byDefault.isEmpty ? [] : [byDefault], measures: [first], limit: query.limit)
        second = ""
        extra = []
        facets = [:]
        answer = nil
    }

    private func loadSchema() async {
        guard schema.isEmpty else { return }
        do {
            let s = try await model.getJSON("/v1/analytics/schema")
            schema = s.list("datasets")
        } catch { self.error = errorText(error) }
    }

    private func run() async {
        guard !schema.isEmpty, !(query.measures.first ?? "").isEmpty else { return }
        loading = true; error = ""; copied = false
        defer { loading = false }
        do {
            var q = effective
            q.wheres = query.wheres
            let a = try await model.explore(q, period: period, page: page)
            answer = a
            if facets.isEmpty { facets = a.raw["facets"] as? [String: [JSON]] ?? [:] }
        } catch { self.error = errorText(error) }
    }

    private func csv(_ a: Answer) -> String {
        func cell(_ s: String) -> String { s.contains(",") || s.contains("\"") ? "\"" + s.replacingOccurrences(of: "\"", with: "\"\"") + "\"" : s }
        let keys = a.measures.map { $0.str("key") }
        var lines = [(a.by + keys).map(cell).joined(separator: ",")]
        for g in a.groups {
            lines.append((a.by.map { cell(g.obj("keys").str($0)) } + keys.map { String(a.value(g, $0)) }).joined(separator: ","))
        }
        return lines.joined(separator: "\n") + "\n"
    }
}
