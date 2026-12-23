import AgentKit
import SwiftUI
import UIKit

/// Explore, as the Mac's: pick a dataset, what to group by, what to add up and what to leave out; the answer shows as
/// bars, lines or a table, and copies as CSV.
struct AnalyticsExploreTab: View {
    @Bindable var model: AnalyticsModel
    @State private var chart = "bars"
    @State private var copied = false

    var body: some View {
        Asked(model: model, asks: [.report(.schema)]) {
            let schema = model.schema
            VStack(alignment: .leading, spacing: 16) {
                ReportCardSection("Question", note: schema.dataset(model.explore.query.dataset).str("about")) { question(schema) }
                if let ask = model.exploreAsk {
                    Asked(model: model, asks: [ask]) {
                        if let a = model.figure(ask).json.map(ExploreAnswer.init(raw:)) { result(a, schema) }
                    }
                    .task(id: ask) {
                        copied = false
                        await model.loadExplore()
                    }
                }
            }
        }
    }

    private func question(_ schema: ExploreSchema) -> some View {
        let query = model.explore.query
        let dims = schema.dims(query.dataset)
        let measures = schema.measures(query.dataset)
        return VStack(alignment: .leading, spacing: 10) {
            choice("Rows", selection: Binding(get: { query.dataset }, set: model.chooseDataset),
                   options: schema.datasets.map { ($0.str("key"), $0.str("label")) })
            choice("Group by", selection: Binding(get: { query.by.first ?? "" }, set: { model.explore.query.by = $0.isEmpty ? [] : [$0] }),
                   options: [("", "Nothing (one total)")] + dims.map { ($0.str("key"), $0.str("label")) })
            if !query.by.isEmpty {
                choice("then by", selection: $model.explore.second,
                       options: [("", "Nothing")] + dims.filter { $0.str("key") != query.by.first }.map { ($0.str("key"), $0.str("label")) })
            }
            choice("Measure", selection: Binding(get: { query.measures.first ?? "" }, set: { model.explore.setMeasure($0) }),
                   options: measures.map { ($0.str("key"), $0.str("label")) })
            Menu {
                ForEach(measures.filter { $0.str("key") != query.measures.first }, id: \.keyText) { m in
                    Toggle(m.str("label"), isOn: Binding(get: { model.explore.extra.contains(m.str("key")) },
                                                         set: { on in if on { model.explore.extra.insert(m.str("key")) } else { model.explore.extra.remove(m.str("key")) } }))
                }
            } label: {
                Text(model.explore.extra.isEmpty ? "More columns" : "\(model.explore.extra.count) more columns").font(.subheadline)
            }
            Picker("Chart", selection: $chart) {
                Text("Bars").tag("bars")
                Text("Lines").tag("lines")
                Text("Table").tag("table")
            }
            .pickerStyle(.segmented)
            choice("Show", selection: $model.explore.query.limit, options: [(15, "Top 15"), (50, "Top 50"), (0, "All")])
            filters(schema, dims: dims)
        }
    }

    private func choice<T: Hashable>(_ label: String, selection: Binding<T>, options: [(T, String)]) -> some View {
        LabeledContent(label) {
            Picker(label, selection: selection) {
                ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
            }
            .labelsHidden()
        }
        .font(.subheadline)
    }

    private func filters(_ schema: ExploreSchema, dims: [JSON]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Only").font(.caption).foregroundStyle(.secondary)
            ForEach(Array(model.explore.query.wheres.enumerated()), id: \.offset) { i, w in
                Button { model.explore.query.wheres.remove(at: i) } label: {
                    HStack(spacing: 4) {
                        Text(model.explore.filterText(w, schema)).lineLimit(1)
                        Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                    }
                    .font(.caption)
                    .padding(.horizontal, 8).padding(.vertical, 3)
                    .background(Color.accentColor.opacity(0.18), in: Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityHint(Text("Removes this filter"))
            }
            Menu {
                ForEach(dims.filter { !(model.facets[$0.str("key")] ?? []).isEmpty }, id: \.keyText) { d in
                    Menu(d.str("label")) {
                        ForEach(Array((model.facets[d.str("key")] ?? []).prefix(40)), id: \.valueText) { f in
                            Button(f.str("value")) { model.explore.addFilter(d.str("key"), f.str("value"), not: false) }
                            Button("Not " + f.str("value")) { model.explore.addFilter(d.str("key"), f.str("value"), not: true) }
                        }
                    }
                }
            } label: {
                Label("Add filter", systemImage: "line.3.horizontal.decrease").font(.subheadline)
            }
        }
    }

    private func result(_ a: ExploreAnswer, _ schema: ExploreSchema) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            ReportCardSection(model.explore.title(a, schema)) {
                if a.isEmpty {
                    NothingRecorded()
                } else {
                    if chart != "table", let m = a.measures.first?.str("key"), !a.by.isEmpty {
                        AnswerChart(answer: a, measure: m, kind: chart, height: 230)
                    }
                    AnswerRows(answer: a, dimLabels: model.explore.dimLabels(schema))
                    HStack {
                        Text(a.groupCountText).font(.caption).foregroundStyle(.secondary)
                        Spacer()
                        Button(copied ? "Copied" : "Copy CSV") {
                            UIPasteboard.general.string = a.csv
                            copied = true
                        }
                        .font(.subheadline)
                    }
                }
            }
            NoteLines(notes: a.notes.sorted())
        }
    }
}
