import AgentKit
import Charts
import SwiftUI

// The pieces every Analytics tab is drawn with, as the Mac's report pieces in phone layouts: stacked, full width, wide
// tables as lists of rows.

/// The Mac's report colours in system colours: blue, orange, aqua, yellow and magenta.
enum ReportTone {
    static let blue = Color.blue
    static let orange = Color.orange
    static let aqua = Color.teal
    static let yellow = Color.yellow
    static let magenta = Color.pink
    /// The colours of an explore chart's series, in order.
    static let series: [Color] = [.accentColor, .orange, .teal, .pink, .purple, .yellow, .mint, .indigo, .brown, .cyan]
}

/// A titled block: the title and a plain line about it above, the content on a card below.
struct ReportCardSection<Content: View>: View {
    let title: String
    var note = ""
    @ViewBuilder var content: Content

    init(_ title: String, note: String = "", @ViewBuilder content: () -> Content) {
        self.title = title
        self.note = note
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.headline).fixedSize(horizontal: false, vertical: true)
                if !note.isEmpty { Text(note).font(.footnote).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
            }
            ReportCard { content }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Content on a rounded card.
struct ReportCard<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 12) { content }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12))
    }
}

/// Figures in two columns at phone width.
struct TileGrid<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: 10, alignment: .topLeading)], alignment: .leading, spacing: 10) { content }
    }
}

/// One figure with no earlier one to compare against: a label, the number and a short plain note.
struct FigureTile: View {
    let label: String
    let value: String
    var note = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            Text(value).font(.title3.weight(.semibold)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.6)
            if !note.isEmpty { Text(note).font(.caption).foregroundStyle(.secondary).lineLimit(3) }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12))
        .accessibilityElement(children: .combine)
    }
}

/// One headline figure and how it moved. The arrow always shows the direction; colour only when better or worse is clear.
struct ChangeTile: View {
    let label: String
    let value: String
    let metric: BusinessReport.Metric
    let better: BusinessFormat.Better
    let since: String

    var body: some View {
        let change = BusinessFormat.change(value: metric.value, previous: metric.previous, better: better)
        let tone: Color = change.tone == .good ? .green : change.tone == .bad ? .red : .secondary
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            Text(value).font(.title2.weight(.semibold)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.6)
            if !change.text.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 3) {
                    Image(systemName: change.direction == .up ? "arrow.up" : change.direction == .down ? "arrow.down" : "minus")
                        .font(.caption2.weight(.bold))
                    Text("\(Text(change.text).fontWeight(.medium)) \(Text("vs \(since)").foregroundStyle(.secondary))").font(.caption)
                }
                .foregroundStyle(tone)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12))
        .accessibilityElement(children: .combine)
        .accessibilityLabel(Text("\(label), \(value), \(change.text.isEmpty ? "no earlier figure" : change.text + " compared with " + since)"))
    }
}

/// A figure inside a card: a label, the number and a line about it.
struct StatLine: View {
    let label: String
    let value: String
    let detail: String

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).font(.caption).foregroundStyle(.secondary)
            Text(value).font(.title3.weight(.semibold)).monospacedDigit()
            Text(detail).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

/// A swatch and its words.
struct LegendItem: View {
    let color: Color
    let text: String
    var tick = false

    var body: some View {
        HStack(spacing: 5) {
            if tick { Rectangle().fill(color).frame(width: 2, height: 10) } else { RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 10, height: 10) }
            Text(text).font(.caption).foregroundStyle(.secondary)
        }
    }
}

/// Legend items that wrap onto more lines.
struct LegendRow: View {
    let items: [(String, Color)]

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), alignment: .leading)], alignment: .leading, spacing: 4) {
            ForEach(items, id: \.0) { LegendItem(color: $0.1, text: $0.0) }
        }
    }
}

/// A chart's title above it.
struct ChartBlock<Content: View>: View {
    let title: String
    var height: CGFloat = 150
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.subheadline.weight(.medium))
            content.frame(height: height)
        }
    }
}

/// The words for an empty chart or table.
struct NothingRecorded: View {
    var text = "Nothing recorded in this period."

    var body: some View { Text(text).font(.subheadline).foregroundStyle(.secondary) }
}

extension View {
    /// Labels every nth of a chart's count categories on the x axis, so that at most fit show across a phone.
    func sparseXAxis(_ count: Int, fitting fit: Int = 6) -> some View {
        let step = max(1, (count + fit - 1) / fit)
        return chartXAxis {
            AxisMarks { value in
                if value.index % step == 0 {
                    AxisTick()
                    AxisValueLabel(collisionResolution: .greedy)
                }
            }
        }
    }
}

// MARK: Bars

/// Horizontal bars for a ranked list; hidden when every value is zero.
struct RankedBars: View {
    let rows: [(String, Double)]
    let format: (Double) -> String

    var body: some View {
        let data = rows.filter { $0.1 > 0 }
        if data.isEmpty {
            NothingRecorded()
        } else {
            BarLines(rows: data.map { BarRow(label: $0.0, value: $0.1, text: format($0.1), detail: "") })
        }
    }
}

/// One line of a bar list.
struct BarRow {
    let label: String
    let value: Double
    let text: String
    let detail: String
    var highlight = false
}

/// A list of thin horizontal bars with the figure at the end.
struct BarList: View {
    let title: String
    let rows: [BarRow]
    var color = ReportTone.blue

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.subheadline.weight(.medium))
            if rows.isEmpty { Text("Nothing yet.").font(.caption).foregroundStyle(.secondary) }
            BarLines(rows: rows, color: color)
        }
    }
}

/// Bar rows: the name and figure on one line, a thin bar under them scaled to the largest.
struct BarLines: View {
    let rows: [BarRow]
    var color = ReportTone.blue

    var body: some View {
        let top = max(rows.map(\.value).max() ?? 1, 0.01)
        VStack(alignment: .leading, spacing: 10) {
            ForEach(rows.indices, id: \.self) { i in
                let r = rows[i]
                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(r.label).font(.subheadline).lineLimit(1)
                        Spacer(minLength: 6)
                        Text(r.text).font(.subheadline).monospacedDigit()
                        if !r.detail.isEmpty { Text(r.detail).font(.caption).foregroundStyle(.secondary).monospacedDigit().frame(width: 38, alignment: .trailing) }
                    }
                    GeometryReader { geo in
                        UnevenRoundedRectangle(bottomTrailingRadius: 4, topTrailingRadius: 4)
                            .fill(r.highlight ? ReportTone.orange : color)
                            .frame(width: max(2, geo.size.width * r.value / top))
                    }
                    .frame(height: 8)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One horizontal bar cut into stages. All bars share one scale so lengths compare.
struct StackedBar: View {
    let segments: [(String, Color, Double)]
    let scale: Double

    var body: some View {
        GeometryReader { geo in
            let shown = segments.filter { $0.2 > 0 }
            let usable = max(0, geo.size.width - CGFloat(max(0, shown.count - 1)) * 2)
            HStack(spacing: 2) {
                ForEach(shown, id: \.0) { s in
                    RoundedRectangle(cornerRadius: 3).fill(s.1).frame(width: max(3, usable * s.2 / scale))
                }
                Spacer(minLength: 0)
            }
        }
        .frame(height: 14)
    }
}

// MARK: Rows

/// A wide table as a list of rows: the key columns make each row's title, the rest read as "Column value" under it. A long
/// list shows 50 rows and adds 50 more each time; the total row stays under whatever is shown.
struct RowList: View {
    let headers: [String]
    let rows: [[String]]
    var total: [String]?
    /// How many leading columns name the row.
    var keyColumns = 1
    @State private var window = RowWindow()

    var body: some View {
        if rows.isEmpty {
            NothingRecorded()
        } else {
            let more = window.remaining(rows.count)
            VStack(alignment: .leading, spacing: 0) {
                ForEach(0..<window.shown(rows.count), id: \.self) { i in
                    if i > 0 { Divider() }
                    row(rows[i])
                }
                if let total {
                    Divider()
                    row(total).fontWeight(.semibold)
                }
                if more > 0 {
                    Button("Show more (\(more) more \(more == 1 ? "row" : "rows"))") { window.showMore() }
                        .font(.subheadline).padding(.top, 8)
                }
            }
            .onChange(of: rows) { window = RowWindow() }
        }
    }

    private func row(_ cells: [String]) -> some View {
        let name = cells.prefix(keyColumns).filter { !$0.isEmpty }.joined(separator: " · ")
        let rest = zip(headers.dropFirst(keyColumns), cells.dropFirst(keyColumns)).map { "\($0) \($1)" }
        return VStack(alignment: .leading, spacing: 2) {
            Text(name).font(.subheadline).lineLimit(2)
            if !rest.isEmpty { Text(rest.joined(separator: "  ·  ")).font(.caption).foregroundStyle(.secondary).monospacedDigit() }
        }
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .textSelection(.enabled)
    }
}

// MARK: Explore answers

/// An explore answer as rows, with a total row.
struct AnswerRows: View {
    let answer: ExploreAnswer
    var dimLabels: [String: String] = [:]

    var body: some View {
        let table = answer.table(dimLabels: dimLabels)
        RowList(headers: table.headers, rows: table.rows, total: table.total, keyColumns: max(1, answer.by.count))
    }
}

/// Bars or lines for one measure, split into series by the second grouping.
struct AnswerChart: View {
    let answer: ExploreAnswer
    let measure: String
    var kind = "bars"
    var height: CGFloat = 170

    var body: some View {
        let plot = answer.plot(measure)
        if plot.isBlank {
            NothingRecorded()
        } else {
            Chart(plot.points) { p in
                if kind == "lines" {
                    LineMark(x: .value("Group", p.x), y: .value(plot.label, p.y))
                        .foregroundStyle(by: .value("Series", plot.name(p)))
                        .interpolationMethod(.monotone)
                    PointMark(x: .value("Group", p.x), y: .value(plot.label, p.y))
                        .foregroundStyle(by: .value("Series", plot.name(p)))
                        .symbolSize(18)
                } else {
                    BarMark(x: .value("Group", p.x), y: .value(plot.label, p.y))
                        .foregroundStyle(by: .value("Series", plot.name(p)))
                        .cornerRadius(2)
                }
            }
            .chartForegroundStyleScale(domain: plot.names, range: plot.names.indices.map { ReportTone.series[$0 % ReportTone.series.count] })
            .chartXScale(domain: plot.xs)
            .sparseXAxis(plot.xs.count)
            .chartYAxis {
                AxisMarks { v in
                    AxisGridLine()
                    AxisValueLabel { if let d = v.as(Double.self) { Text(AnalyticsFormat.measure(plot.unit, d)) } }
                }
            }
            .chartLegend(plot.split ? .visible : .hidden)
            .frame(height: height)
        }
    }
}

/// A ranked bar list of one measure over the first grouping.
struct AnswerBars: View {
    let answer: ExploreAnswer
    let measure: String
    var limit = 12

    var body: some View {
        let unit = answer.unit(measure)
        RankedBars(rows: answer.groups.prefix(limit).map { (answer.name($0), answer.value($0, measure)) },
                   format: { AnalyticsFormat.measure(unit, $0) })
    }
}

/// Hour of day by day of week, shaded by active time.
struct Heatmap: View {
    let answer: ExploreAnswer
    private static let weekdays = ["Sun", "Sat", "Fri", "Thu", "Wed", "Tue", "Mon"]
    private static let hours = (0..<24).map { String(format: "%02d", $0) }

    var body: some View {
        let cells = answer.cells(row: "weekday", column: "hour", measure: "active_sec")
        let seconds = Dictionary(cells.map { ($0.row + " " + $0.column, $0.value) }, uniquingKeysWith: +)
        let peak = seconds.values.max() ?? 0
        if peak <= 0 {
            NothingRecorded()
        } else {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(Self.weekdays, id: \.self) { day in
                    HStack(spacing: 2) {
                        Text(day).font(.caption2).foregroundStyle(.secondary).frame(width: 30, alignment: .leading)
                        ForEach(Self.hours, id: \.self) { hour in
                            let value = seconds[day + " " + hour] ?? 0
                            RoundedRectangle(cornerRadius: 2)
                                .fill(Color.accentColor.opacity(0.08 + 0.92 * value / peak))
                                .frame(height: 16)
                                .accessibilityLabel("\(day) \(hour):00")
                                .accessibilityValue(AnalyticsFormat.measure("sec", value))
                        }
                    }
                }
                HStack(spacing: 2) {
                    Color.clear.frame(width: 30, height: 1)
                    ForEach(Self.hours.indices, id: \.self) { i in
                        Color.clear.frame(height: 14).overlay(alignment: .leading) {
                            if i % 6 == 0 { Text(Self.hours[i]).font(.caption2).foregroundStyle(.secondary).fixedSize() }
                        }
                    }
                }
                .accessibilityHidden(true)
            }
        }
    }
}

// MARK: Loading

/// Draws content once every ask has an answer, kept or fresh; until then a small placeholder that says it is on its way
/// or why it didn't come.
struct Asked<Content: View>: View {
    let model: AnalyticsModel
    let asks: [AnalyticsAsk]
    @ViewBuilder var content: Content

    var body: some View {
        let figures = asks.map(model.figure)
        if figures.allSatisfy({ $0.json != nil }) {
            content
        } else if let problem = figures.compactMap(\.problem).first, !figures.contains(where: \.loading) {
            Label(problem, systemImage: "exclamationmark.triangle").font(.subheadline).foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, minHeight: 60, alignment: .leading)
        } else {
            ProgressView().frame(maxWidth: .infinity, minHeight: 60)
        }
    }
}

/// The notes of the answers drawn, once each, under a tab.
struct NoteLines: View {
    let notes: [String]

    var body: some View {
        if !notes.isEmpty {
            VStack(alignment: .leading, spacing: 3) {
                ForEach(notes, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
            }
        }
    }
}

extension Dictionary where Key == String, Value == Any {
    /// The seconds under key as a duration, "3h 20m"; zero when it is missing.
    func seconds(_ key: String) -> String { formatSeconds(int(key) ?? 0) }
    /// The key field, as a stable id for a list of schema entries.
    var keyText: String { str("key") }
    /// The value field, as a stable id for a list of facet values.
    var valueText: String { str("value") }
}
