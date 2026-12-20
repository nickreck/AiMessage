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
    func explore(_ q: ExploreQuery, period: String, page: Int, cache: AnalyticsCache?) async throws -> Answer {
        Answer(raw: try await cachedJSON(q.path(period: period, page: page), cache: cache))
    }
}

extension EnvironmentValues {
    /// The Analytics window's answers, shared by its tabs while the window is open; nil outside the window.
    @Entry var analyticsCache: AnalyticsCache? = nil
}

/// Whether a load failed only because it was cancelled (the period, page or tab changed, or the view went away): not worth showing.
func isCancellation(_ error: Error) -> Bool {
    error is CancellationError || (error as? URLError)?.code == .cancelled || Task.isCancelled
}

private let seriesColors: [Color] = [.accentColor, .orange, .teal, .pink, .purple, .yellow, .mint, .indigo, .brown, .cyan]

// MARK: Shared pieces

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
/// scrolls sideways instead of squeezing its columns. A long table shows its
/// first 50 rows and adds 50 more each time the reader asks; a total row stays
/// under whatever is shown.
struct DataTable: View {
    @Environment(\.appTheme) private var theme
    @Environment(\.appZoom) private var zoom
    let headers: [String]
    let rows: [[String]]
    var total: [String]? = nil
    var style: (_ row: Int, _ col: Int) -> CellStyle = { _, _ in CellStyle() }
    @State private var window = RowWindow()

    var body: some View {
        if rows.isEmpty {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary).padding(.top, AppSpacing.md)
        } else {
            let all = rows + (total.map { [$0] } ?? [])
            let numeric = headers.indices.map { c in c > 0 && isNumericColumn(all.map { c < $0.count ? $0[c] : "" }) }
            let more = window.remaining(rows.count)
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                ViewThatFits(in: .horizontal) {
                    grid(numeric)
                    ScrollView(.horizontal) { grid(numeric) }
                }
                if more > 0 {
                    Button("Show more (\(more) more \(more == 1 ? "row" : "rows"))") { window.showMore() }
                        .controlSize(.small)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.top, AppSpacing.xs)
            .onChange(of: rows) { _, _ in window = RowWindow() }
        }
    }

    private func grid(_ numeric: [Bool]) -> some View {
        let shown = window.shown(rows.count)
        return Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
            GridRow {
                ForEach(headers.indices, id: \.self) { c in cell(headers[c], header: true, zebra: false, style: CellStyle(), numeric: numeric[c]) }
            }
            ForEach(0..<shown, id: \.self) { r in
                GridRow {
                    ForEach(headers.indices, id: \.self) { c in
                        cell(c < rows[r].count ? rows[r][c] : "", header: false, zebra: r % 2 == 1, style: style(r, c), numeric: numeric[c])
                    }
                }
            }
            if let total {
                GridRow {
                    ForEach(headers.indices, id: \.self) { c in
                        cell(c < total.count ? total[c] : "", header: false, zebra: shown % 2 == 1, style: CellStyle(), numeric: numeric[c])
                    }
                }
            }
        }
    }

    private func cell(_ text: String, header: Bool, zebra: Bool, style s: CellStyle, numeric: Bool) -> some View {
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

/// A table of an explore answer: group columns, then each measure, and a total row under them.
struct AnswerTable: View {
    let answer: Answer
    var dimLabels: [String: String] = [:]

    var body: some View {
        let keys = answer.measures.map { $0.str("key") }
        let headers = answer.by.map { dimLabels[$0] ?? $0 } + answer.measures.map { $0.str("label") }
        let rows = answer.groups.map { g in
            answer.by.map { $0 == "role" ? WorkRole.analyticsLabel(g.obj("keys").str($0)) : g.obj("keys").str($0) } + keys.map { formatMeasure(answer.unit($0), answer.value(g, $0)) }
        }
        let total = !answer.by.isEmpty && !rows.isEmpty
            ? ["Total"] + Array(repeating: "", count: max(0, answer.by.count - 1)) + keys.map { formatMeasure(answer.unit($0), answer.total($0)) }
            : nil
        DataTable(headers: headers, rows: rows, total: total)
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

/// Loads explore answers for the window's period and reloads when it changes. `previous` queries are asked of the period
/// before (page + 1) and come after `queries` in the answers, so a figure can show how it moved. The questions are asked at
/// the same time, through the window's cache, and the answers keep the order they were asked in. The notes of the answers
/// go up to the tab's `AnalyticsSections`, which shows them once.
struct Loader<Content: View>: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.analyticsCache) private var cache
    let queries: [ExploreQuery]
    var previous: [ExploreQuery] = []
    let period: String
    let page: Int
    @ViewBuilder var content: ([Answer]) -> Content
    @State private var answers: [Answer] = []
    /// The period and page `answers` belong to. While another period loads, the old answers stay on screen but their notes are
    /// not handed up, so the tab's notes start again with the new period.
    @State private var answersFor = ""
    @State private var error = ""
    @State private var loaded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            ErrorLine(text: error)
            if loaded {
                content(answers)
            } else if error.isEmpty {
                // Tall enough that a lazy stack does not build every section below at once while this one loads.
                ProgressView().controlSize(.small).padding(.top, AppSpacing.section)
                    .frame(maxWidth: .infinity, minHeight: 120, alignment: .topLeading)
            }
        }
        .preference(key: AnalyticsNotesKey.self, value: loaded && answersFor == "\(period)-\(page)" ? Set(answers.flatMap { $0.notes }) : [])
        .task(id: "\(period)-\(page)-\((queries + previous).map { $0.path(period: period, page: page) }.joined())") { await load() }
    }

    private func load() async {
        error = ""
        if SnapshotFixture.useFixtures {
            answers = (queries + previous).map { Answer(raw: ExploreFixture.answer($0)) }
            answersFor = "\(period)-\(page)"
            loaded = true
            return
        }
        let asks = queries + previous
        let model = model, cache = cache, period = period, page = page, current = queries.count
        do {
            let out = try await withThrowingTaskGroup(of: FetchedAnswer.self) { group in
                for i in asks.indices {
                    let q = asks[i]
                    let p = i < current ? page : page + 1
                    group.addTask { try await askExplore(q, index: i, period: period, page: p, model: model, cache: cache) }
                }
                var out = Array(repeating: Answer(), count: asks.count)
                for try await f in group { out[f.index] = f.answer }
                return out
            }
            answers = out
            answersFor = "\(period)-\(page)"
            loaded = true
        } catch {
            if isCancellation(error) { return }
            self.error = errorText(error)
        }
    }
}

/// One of a Loader's answers crossing its task group, with its place among the questions. It is only ever made and read on
/// the main actor.
private struct FetchedAnswer: @unchecked Sendable {
    let index: Int
    let answer: Answer
}

@MainActor private func askExplore(_ q: ExploreQuery, index: Int, period: String, page: Int, model: AppModel, cache: AnalyticsCache?) async throws -> FetchedAnswer {
    FetchedAnswer(index: index, answer: try await model.explore(q, period: period, page: page, cache: cache))
}

/// The notes of every answer a tab's sections drew, gathered so the tab shows each once.
struct AnalyticsNotesKey: PreferenceKey {
    static let defaultValue: Set<String> = []
    static func reduce(value: inout Set<String>, nextValue: () -> Set<String>) { value.formUnion(nextValue()) }
}

/// A tab's sections, one under the other. Each is built, and so starts loading, only as it scrolls near view; the notes of
/// their answers show once at the bottom. The notes only grow while the period and page stay, so a note does not go when its
/// section scrolls away; a new period or page starts them again. Snapshot pages draw from fixtures without a scroll view, where a lazy stack leaves
/// its first sections undrawn in the offscreen picture, so they stack every section at once.
struct AnalyticsSections<Content: View>: View {
    let period: String
    let page: Int
    @ViewBuilder var content: Content
    @State private var notes: Set<String> = []

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            Group {
                if SnapshotFixture.useFixtures {
                    VStack(alignment: .leading, spacing: 28) { content }
                } else {
                    LazyVStack(alignment: .leading, spacing: 28) { content }
                }
            }
            .onPreferenceChange(AnalyticsNotesKey.self) { notes.formUnion($0) }
            if !notes.isEmpty { noteLines(notes) }
        }
        .onChange(of: "\(period)-\(page)") { _, _ in notes = [] }
    }
}

@MainActor func noteLines(_ notes: some Sequence<String>) -> some View {
    VStack(alignment: .leading, spacing: AppSpacing.hairline) {
        ForEach(Array(Set(notes)).sorted(), id: \.self) {
            Text($0).font(AppFont.meta).foregroundStyle(.secondary)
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
        AnalyticsSections(period: period, page: page) {
            Loader(queries: [Self.queries[0]], period: period, page: page) { a in
                let t = a[0]
                ReportGrid {
                    ReportFigure(label: "Recalled by hook", value: formatMeasure("count", t.total("recalls")), note: "\(formatMeasure("tokens", t.total("injected_tokens"))) handed to agents")
                    ReportFigure(label: "Agent searches", value: formatMeasure("count", t.total("searches")), note: t.total("searches") == 0 ? "agents relied on hook recall only" : "agents looked things up themselves")
                    ReportFigure(label: "Saved", value: formatMeasure("count", t.total("records")), note: "\(formatMeasure("count", t.total("saves_per_lookup"))) per agent search")
                    ReportFigure(label: "Found something", value: formatMeasure("pct", t.total("hit_rate")), note: "\(formatMeasure("count", t.total("empty"))) found nothing")
                    ReportFigure(label: "Items per lookup", value: formatMeasure("count", t.total("avg_hits")), note: "average")
                    ReportFigure(label: "Graph explored", value: formatMeasure("count", t.total("explores")))
                }
            }
            Loader(queries: [Self.queries[1]], period: period, page: page) { a in
                ReportSection("Memory use per day", note: "Hook recall against lookups the agent made itself") {
                    AnswerChart(answer: a[0], measure: "events", height: 170)
                }
            }
            Loader(queries: [Self.queries[2], Self.queries[3]], period: period, page: page) { a in
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    ReportSection("By project") { AnswerTable(answer: a[0], dimLabels: ["repo": "Project"]) }
                    ReportSection("By session") { AnswerTable(answer: a[1], dimLabels: ["session": "Session"]) }
                }
            }
            Loader(queries: [Self.queries[4]], period: period, page: page) { a in
                ReportSection("What agents searched for") { AnswerTable(answer: a[0], dimLabels: ["query": "Query"]) }
            }
            Loader(queries: [Self.queries[5]], period: period, page: page) { a in
                ReportSection("Prompts that recalled nothing", note: "Gaps worth recording") { AnswerTable(answer: a[0], dimLabels: ["query": "Prompt"]) }
            }
        }
        .padding(.top, AppSpacing.md)
    }
}

// MARK: Questions

/// Every question builders and reviewers asked a planner, across all jobs, newest first. It is not
/// tied to the window's period: it shows the latest few hundred.
struct QuestionsPanel: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.analyticsCache) private var cache
    @State private var list: QuestionList?
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ErrorLine(text: error)
            if let list {
                let s = list.summary
                ReportGrid {
                    ReportFigure(label: "Asked", value: "\(s.asked)", note: "by builders and reviewers")
                    ReportFigure(label: "Answered alone", value: "\(s.answeredAlone)", note: "the master decided")
                    ReportFigure(label: "Answered and told you", value: "\(s.answeredAndTold)")
                    ReportFigure(label: "Sent to you", value: "\(s.sentToOwner)")
                    ReportFigure(label: "Waiting", value: "\(s.waiting)")
                    ReportFigure(label: "Typical wait", value: s.asked - s.waiting > 0 ? s.typicalWait : "None yet", note: "until the answer")
                }
                if list.items.isEmpty {
                    EmptyState(symbol: "questionmark.bubble", title: "No questions yet",
                               message: "When a builder or reviewer asks the master something, it shows up here.")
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
        do { list = QuestionList(try await model.cachedJSON(AnalyticsPaths.questions, cache: cache)); error = "" }
        catch { if !isCancellation(error) { self.error = errorText(error) } }
    }
}

// MARK: Explore

/// Pick a dataset, what to group by, what to add up and what to leave out.
struct ExplorePanel: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.analyticsCache) private var cache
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
            ReportSection("Question", note: dataset.str("about")) {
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
                ReportSection(titleText(a)) {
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
                noteLines(a.notes)
            }
        }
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
            let s = try await model.cachedJSON(AnalyticsPaths.schema, cache: cache)
            schema = s.list("datasets")
        } catch { if !isCancellation(error) { self.error = errorText(error) } }
    }

    private func run() async {
        guard !schema.isEmpty, !(query.measures.first ?? "").isEmpty else { return }
        loading = true; error = ""; copied = false
        // A cancelled run is followed by the next one, which owns the spinner.
        defer { if !Task.isCancelled { loading = false } }
        do {
            var q = effective
            q.wheres = query.wheres
            let a = try await model.explore(q, period: period, page: page, cache: cache)
            answer = a
            if facets.isEmpty { facets = a.raw["facets"] as? [String: [JSON]] ?? [:] }
        } catch { if !isCancellation(error) { self.error = errorText(error) } }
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
