import AgentKit
import AppKit
import Charts
import SwiftUI
import UniformTypeIdentifiers

// MARK: Analytics

struct AnalyticsSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var period = "week"
    @State private var page = 0
    @State private var tab = "Overview"
    @State private var report: JSON = [:]
    @State private var loading = true
    @State private var error = ""
    @State private var copied = false

    private static let baseTabs = ["Overview", "Time", "Repos", "Agents", "Sessions", "Spend"]

    /// Newer daemons add branch, pull request and hour/weekday breakdowns; older ones simply lack the keys.
    private var tabs: [String] {
        var t = Self.baseTabs
        if report["branches"] is [Any] { t.insert("Branches", at: 3) }
        if report["pull_requests"] is [Any] { t.insert("Pull requests", at: t.contains("Branches") ? 4 : 3) }
        if report["hours"] is [Any] || report["weekdays"] is [Any] { t.insert("Trends", at: t.count - 1) }
        if !report.list("categories").isEmpty { t.insert("Categories", at: t.count - 1) }
        return t
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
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
                HStack(spacing: 4) {
                    ForEach(tabs, id: \.self) { t in
                        Button { tab = t } label: {
                            Text(t).padding(.horizontal, 10).padding(.vertical, 4)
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
            HStack(spacing: 6) {
                Text("h l or [ ] tabs · d w m period · e earlier · n later · c copy hours CSV")
                    .font(.caption).foregroundStyle(.tertiary)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(minWidth: 760, idealWidth: 820, minHeight: 540, idealHeight: 600)
        .task(id: "\(period)-\(page)") { await load() }
        .background(ListKeys { key, typing, _, _ in
            guard !typing else { return false }
            let list = tabs
            let i = list.firstIndex(of: tab) ?? 0
            switch key {
            case "l", "]", "tab": tab = list[(i + 1) % list.count]
            case "h", "[": tab = list[(i + list.count - 1) % list.count]
            case "d": period = "day"; page = 0
            case "w": period = "week"; page = 0
            case "m": period = "month"; page = 0
            case "e": page += 1
            case "n": page = max(0, page - 1)
            case "c":
                guard !report.str("hours_csv").isEmpty else { return false }
                copyToPasteboard(report.str("hours_csv")); copied = true
            default: return false
            }
            return true
        })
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
        case "Overview":
            let o = report.obj("overview")
            Grid(alignment: .leading, horizontalSpacing: 24, verticalSpacing: 10) {
                stat("You typed", o.int("typed_sec"))
                stat("You viewed sessions", o.int("viewed_sec"))
                stat("Agents worked", o.int("agent_sec"))
                stat("In meetings", o.int("meeting_sec"))
                if (o.int("overlap_sec") ?? 0) > 0 { stat("Work inside meetings (counted as the meeting)", o.int("overlap_sec")) }
                if (o.int("out_of_office_sec") ?? 0) > 0 { stat("Out of office", o.int("out_of_office_sec")) }
                if (o.int("worked_out_of_office_sec") ?? 0) > 0 { stat("Worked while out of office", o.int("worked_out_of_office_sec")) }
                if (o.int("history_sec") ?? 0) > 0 { stat("From imported history", o.int("history_sec")) }
            }
            .padding(.top, 8)
            let days = points(report.list("time"), label: { String($0.str("day").suffix(5)) }, order: { _ in 0 })
            if !days.isEmpty {
                Text("Hours per day").font(.headline).padding(.top, 10)
                stackedChart(days)
            }
            let split = [("Typed", o.int("typed_sec")), ("Viewed", o.int("viewed_sec")), ("Agents", o.int("agent_sec")), ("Meetings", o.int("meeting_sec"))]
                .map { ($0.0, Double($0.1 ?? 0) / 3600) }
            if split.contains(where: { $0.1 > 0 }) {
                Text("Where the time went").font(.headline).padding(.top, 6)
                barList(split, unit: "h")
            }
            if report.bool("history") {
                Text("Includes time reconstructed from Claude Code transcripts, Grok logs and git history"
                     + ((o.int("history_sec") ?? 0) > 0 ? " (already counted above)." : "."))
                    .font(.caption).foregroundStyle(.secondary).padding(.top, 6)
            }
            if let idle = report.int("idle_min") {
                Text("Typing stops counting after \(idle) idle minutes.").font(.caption).foregroundStyle(.secondary)
            }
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
        case "Pull requests":
            table(["Repo", "PR", "Branch", "Typed", "Viewed", "Agents"],
                  report.list("pull_requests").map {
                      [$0.str("repo"), "#" + $0.str("number"), $0.str("branch"), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec")]
                  })
        case "Trends":
            trends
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
                Text(spend.str("note")).font(.caption).foregroundStyle(.secondary).padding(.top, 6)
            }
        }
    }

    private struct TrendPoint: Identifiable {
        let id = UUID()
        let label: String
        let order: Int
        let series: String
        let hours: Double
    }

    private func points(_ rows: [JSON], label: (JSON) -> String, order: (JSON) -> Int) -> [TrendPoint] {
        rows.flatMap { r in
            [("Typed", "typed_sec"), ("Viewed", "viewed_sec"), ("Agents", "agent_sec")].map { name, key in
                TrendPoint(label: label(r), order: order(r), series: name, hours: Double(r.int(key) ?? 0) / 3600)
            }
        }
    }

    @ViewBuilder private var trends: some View {
        let hours = points(report.list("hours"), label: { String(format: "%02d", Int($0.int("hour") ?? 0)) }, order: { Int($0.int("hour") ?? 0) })
        let days = points(report.list("weekdays"), label: { String($0.str("name").prefix(3)) }, order: { Int($0.int("weekday") ?? 0) })
        VStack(alignment: .leading, spacing: 16) {
            if hours.allSatisfy({ $0.hours == 0 }) && days.allSatisfy({ $0.hours == 0 }) {
                Text("Nothing recorded in this period.").foregroundStyle(.secondary).padding(.top, 8)
            }
            if !hours.isEmpty {
                Text("By hour of day").font(.headline)
                trendChart(hours)
            }
            if !days.isEmpty {
                Text("By day of week").font(.headline)
                trendChart(days)
            }
        }
        .padding(.top, 8)
    }

    private func trendChart(_ data: [TrendPoint]) -> some View {
        Chart(data) { p in
            BarMark(x: .value("When", p.label), y: .value("Hours", p.hours))
                .foregroundStyle(by: .value("Kind", p.series))
        }
        .chartXScale(domain: Array(Dictionary(grouping: data, by: \.order).sorted { $0.key < $1.key }.compactMap { $0.value.first?.label }))
        .chartYAxisLabel("hours")
        .frame(height: 160)
    }

    private func hrs(_ r: JSON) -> Double {
        Double((r.int("typed_sec") ?? 0) + (r.int("viewed_sec") ?? 0) + (r.int("agent_sec") ?? 0)) / 3600
    }

    private func stackedChart(_ data: [TrendPoint]) -> some View {
        Chart(data) { p in
            BarMark(x: .value("Day", p.label), y: .value("Hours", p.hours))
                .foregroundStyle(by: .value("Kind", p.series))
        }
        .chartYAxisLabel("hours")
        .frame(height: 180)
    }

    /// Horizontal bars for a ranked list; hidden when every value is zero.
    @ViewBuilder
    private func barList(_ rows: [(String, Double)], unit: String) -> some View {
        let data = rows.filter { $0.1 > 0 }
        if !data.isEmpty {
            Chart(data.indices, id: \.self) { i in
                BarMark(x: .value("Amount", data[i].1), y: .value("Name", data[i].0))
                    .foregroundStyle(Color.accentColor)
                    .annotation(position: .trailing) {
                        Text(unit == "$" ? Fmt.dollars(data[i].1) : String(format: "%.1fh", data[i].1)).font(.caption2).foregroundStyle(.secondary)
                    }
            }
            .chartYScale(domain: data.map { $0.0 })
            .frame(height: CGFloat(max(60, data.count * 28 + 20)))
            .padding(.vertical, 6)
        }
    }

    private func dur(_ row: JSON, _ key: String) -> String { Fmt.duration(row.int(key) ?? 0) }

    private func stat(_ label: String, _ seconds: Int64?) -> some View {
        GridRow {
            Text(label).foregroundStyle(.secondary)
            Text(Fmt.duration(seconds ?? 0)).font(.title3.monospacedDigit())
        }
    }

    @ViewBuilder
    private func table(_ headers: [String], _ rows: [[String]]) -> some View {
        if rows.isEmpty {
            Text("Nothing recorded in this period.").foregroundStyle(.secondary).padding(.top, 8)
        } else {
            Grid(alignment: .leading, horizontalSpacing: 20, verticalSpacing: 6) {
                GridRow { ForEach(headers, id: \.self) { Text($0).font(.caption.weight(.semibold)).foregroundStyle(.secondary) } }
                Divider()
                ForEach(rows.indices, id: \.self) { r in
                    GridRow { ForEach(rows[r].indices, id: \.self) { c in Text(rows[r][c]).monospacedDigit().textSelection(.enabled) } }
                }
            }
            .padding(.top, 4)
        }
    }
}

// MARK: Memory

/// Honest, human-readable lines for memory_status's embedder_detail.
func embedderLines(_ d: JSON) -> [String] {
    if d.isEmpty { return [] }
    var lines: [String] = []
    let stage = d.str("stage")
    let kind = d.bool("semantic") ? "Semantic embeddings" : "Hash embeddings (matches shared words, not meaning)"
    lines.append("\(kind) · \(d.str("active")) · \(stage.isEmpty ? "unknown" : stage)")
    if stage == "downloading" {
        let p = d.str("download")
        lines.append("Downloading the embedding model" + (p.isEmpty ? "" : ": \(p)"))
    }
    if !d.str("reason").isEmpty { lines.append("Semantic embeddings are not live: \(d.str("reason"))") }
    if !d.str("runtime").isEmpty { lines.append("Runtime: \(d.str("runtime"))") }
    let v = d.obj("vectors")
    if let stale = v.int("needs_reembed"), stale > 0 {
        lines.append("\(stale) vectors are waiting to be re-embedded (\(v.int("current_model") ?? 0) current); full-text search covers them meanwhile")
    }
    return lines
}

struct MemorySheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var hits: [JSON] = []
    @State private var searched = false
    @State private var status: JSON = [:]
    @State private var review: [JSON] = []
    @State private var ingestLog: [String] = []
    @State private var error = ""
    @State private var targeted = false
    @State private var busy = false
    @FocusState private var searching: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "Memory")
            statusView
            HStack {
                TextField("Search memory (press / to focus)", text: $query).focused($searching).onSubmit { Task { await search() } }
                Button("Search") { Task { await search() } }.disabled(query.trimmingCharacters(in: .whitespaces).isEmpty || busy)
            }
            ErrorLine(text: error)
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    if searched && hits.isEmpty { Text("No matches.").foregroundStyle(.secondary) }
                    ForEach(hits.indices, id: \.self) { i in hit(hits[i]) }
                    if !ingestLog.isEmpty {
                        Text("Ingested").font(.headline)
                        ForEach(ingestLog, id: \.self) { Text($0).font(.callout) }
                    }
                    Text("Review queue").font(.headline).padding(.top, 6)
                    if review.isEmpty { Text("Nothing to review.").foregroundStyle(.secondary) }
                    ForEach(review.indices, id: \.self) { i in
                        VStack(alignment: .leading, spacing: 1) {
                            Text(review[i].str("name")).font(.callout.weight(.medium))
                            Text(review[i].str("reason")).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            VStack {
                Image(systemName: "square.and.arrow.down")
                Text("Drop transcripts or notes (.vtt .srt .txt .md, or a folder) here to ingest")
                    .font(.callout).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, minHeight: 56)
            .background(targeted ? Color.accentColor.opacity(0.15) : Color.clear, in: RoundedRectangle(cornerRadius: 6))
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(.separator, style: StrokeStyle(lineWidth: 1, dash: [4])))
            HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(20)
        .frame(minWidth: 620, minHeight: 520)
        .onDrop(of: [.fileURL], isTargeted: $targeted) { providers in
            for p in providers {
                _ = p.loadObject(ofClass: URL.self) { url, _ in
                    guard let path = url?.path else { return }
                    Task { @MainActor in await ingest(path) }
                }
            }
            return true
        }
        .task { await refresh() }
        .background(ListKeys { key, typing, _, window in
            if typing {
                guard searching, key == "esc", !query.isEmpty || searching else { return false }
                searching = false; window?.makeFirstResponder(nil)
                return true
            }
            guard key == "/" || key == "i" else { return false }
            searching = true
            return true
        })
    }

    private var statusView: some View {
        let enabled = model.settings["memory_enabled"] == nil ? true : model.settings.bool("memory_enabled")
        return VStack(alignment: .leading, spacing: 2) {
            Text("\(status.int("nodes") ?? 0) nodes · \(status.int("edges") ?? 0) edges · \(status.int("pending_jobs") ?? 0) pending · embedder \(status.str("embedder"))"
                 + (enabled ? "" : " · memory is off"))
                .font(.callout.monospacedDigit())
            if !status.str("note").isEmpty { Text(status.str("note")).font(.caption).foregroundStyle(.secondary) }
            ForEach(embedderLines(status.obj("embedder_detail")), id: \.self) { line in
                Text(line).font(.caption).foregroundStyle(.secondary)
            }
            WarningLine(text: status.obj("storage_advisory").strings("signals").joined(separator: " · "))
            if status.bool("degraded") || !status.str("degraded_reason").isEmpty {
                let why = status.str("degraded_reason")
                WarningLine(text: "Memory is read-only" + (why.isEmpty ? "." : ": \(why)"))
                if !status.str("degraded_note").isEmpty {
                    Text(status.str("degraded_note")).font(.caption).foregroundStyle(.secondary)
                }
            }
            if let p95 = status.obj("storage_advisory").double("search_p95_ms") {
                Text(String(format: "Search p95 %.0f ms", p95)).font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func hit(_ h: JSON) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack {
                Text(h.str("name")).font(.callout.weight(.semibold))
                if !h.str("label").isEmpty { Text(h.str("label")).font(.caption).foregroundStyle(.secondary) }
                Spacer()
                Text(String(format: "%.2f", h.double("score") ?? 0)).font(.caption.monospacedDigit()).foregroundStyle(.secondary)
            }
            if !h.str("summary").isEmpty { Text(h.str("summary")).font(.callout).textSelection(.enabled) }
        }
        .padding(8)
        .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 6))
    }

    private func refresh() async {
        do { status = try await model.getJSON("/v1/memory/status") } catch { self.error = errorText(error) }
        do { review = try await model.getJSON("/v1/memory/review").list("items") } catch { self.error = errorText(error) }
    }

    private func search() async {
        busy = true; error = ""
        defer { busy = false }
        do {
            hits = try await model.postJSON("/v1/memory/search", ["query": query]).list("hits")
            searched = true
        } catch { self.error = errorText(error) }
    }

    private func ingest(_ path: String) async {
        error = ""
        do {
            let out = try await model.postJSON("/v1/memory/ingest", ["path": path])
            let files = out.list("files")
            if files.isEmpty { ingestLog.append("\(path): no supported files") }
            for f in files {
                let name = (f.str("path") as NSString).lastPathComponent
                ingestLog.append(f.str("status") == "error" ? "\(name): \(f.str("error"))" : "\(name): \(f.str("status").isEmpty ? "ok" : f.str("status"))")
            }
            await refresh()
        } catch { self.error = "\((path as NSString).lastPathComponent): \(errorText(error))" }
    }
}

// MARK: To-dos

private extension Dictionary where Key == String, Value == Any {
    var todoID: String { (self["id"] as? String) ?? "" }
}

struct TodoSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme
    @State private var todos: [JSON] = []
    @State private var repos: [String] = []
    @State private var scope = ""
    @State private var knownTags: [String] = []
    @State private var tagFilter = ""
    @State private var wizard = false
    @State private var error = ""
    @State private var editing: JSON?
    @State private var budgetPrompt: (todo: JSON, warning: String)?
    @State private var showAllFinished = false
    @State private var sel: String?

    /// Completed to-dos shown before "Show all"; keeps a long history from swamping the list.
    private static let finishedLimit = 10
    /// Tags shown on a row before "+N"; keeps a to-do with many tags one compact row.
    private static let rowTagLimit = 5

    private var open: [JSON] { todos.filter { !$0.bool("done") } }
    private var finished: [JSON] { todos.filter { $0.bool("done") } }
    private var shownFinished: [JSON] { showAllFinished ? finished : Array(finished.prefix(Self.finishedLimit)) }
    private static let moreID = "\u{0}more"
    private var rowIDs: [String] {
        open.map(\.todoID) + shownFinished.map(\.todoID) + (finished.count > Self.finishedLimit ? [Self.moreID] : [])
    }

    private func searchText(_ id: String) -> String {
        guard let t = todos.first(where: { $0.todoID == id }) else { return "" }
        return ([t.str("title"), t.str("repo")] + t.strings("tags")).joined(separator: " ")
    }

    private func canRun(_ t: JSON) -> Bool {
        let link = t.obj("link")
        return !t.bool("done") && (link.isEmpty || model.session(link.str("session_id")) == nil)
    }

    /// Enter: run it, or open the session already on it, or edit it.
    private func activate(_ id: String) {
        if id == Self.moreID { showAllFinished.toggle(); return }
        guard let t = todos.first(where: { $0.todoID == id }) else { return }
        let session = t.obj("link").str("session_id")
        if canRun(t) { Task { await run(t, confirm: false) } }
        else if model.session(session) != nil { model.openSession(session); dismiss() }
        else { editing = t }
    }

    private func cycle(_ options: [String], from current: String, by step: Int) -> String {
        let i = options.firstIndex { $0.lowercased() == current.lowercased() } ?? 0
        return options[(i + step + options.count) % options.count]
    }

    /// The sheet's own keys. Everything the row buttons do is here too.
    private func handleKey(_ key: String, _ id: String?) -> Bool {
        switch key {
        case "n": wizard = true
        case "t", "T": tagFilter = cycle([""] + knownTags, from: tagFilter, by: key == "t" ? 1 : -1)
        case "o", "O": scope = cycle([""] + repos, from: scope, by: key == "o" ? 1 : -1)
        default:
            guard let id, id != Self.moreID, let t = todos.first(where: { $0.todoID == id }) else { return false }
            switch key {
            case " ", "x": Task { await change(t, ["done": !t.bool("done")]) }
            case "e": editing = t
            case "d": Task { await remove(t) }
            case "r": guard canRun(t) else { return false }; Task { await run(t, confirm: false) }
            case "p": Task { await change(t, ["priority": (Int(t.int("priority") ?? 0) + 1) % TodoStyle.priorities.count]) }
            default: return false
            }
        }
        return true
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "To-dos", subtitle: "Run one to start a session on it. Merging its pull request finishes it.")
            HStack {
                Picker("Repository", selection: $scope) {
                    Text("All").tag("")
                    ForEach(repos, id: \.self) { Text($0).tag($0) }
                }
                Button { wizard = true } label: { Label("New To-do…", systemImage: "plus") }
                    .keyboardShortcut("n", modifiers: .command)
            }
            if !knownTags.isEmpty {
                // One scrolling line, so any number of tags can't push the list down.
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        TagChip(name: "All", selected: tagFilter.isEmpty) { tagFilter = "" }
                        ForEach(knownTags, id: \.self) { tag in
                            TagChip(name: tag, selected: tagFilter.lowercased() == tag.lowercased()) { tagFilter = tag }
                        }
                    }
                }
            }
            ErrorLine(text: error)
            if todos.isEmpty { Text("Nothing to do.").foregroundStyle(.secondary) }
            // Keyed by to-do id: index keys repeat across sections, so a row moved between the lists kept its old view.
            PickList(ids: rowIDs, selection: $sel, activate: activate, search: searchText, keys: handleKey) { id in
                if id == Self.moreID {
                    Text(showAllFinished ? "Show fewer" : "Show all \(finished.count)").foregroundStyle(theme.accent)
                } else if let t = todos.first(where: { $0.todoID == id }) {
                    VStack(alignment: .leading, spacing: 4) {
                        if id == shownFinished.first?.todoID {
                            Text("Completed (\(finished.count))").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                                .padding(.top, 4)
                        }
                        row(t)
                    }
                }
            }
            .frame(minHeight: 240)
            HStack(spacing: 6) {
                Text("j k move · / search · ⏎ run or open · space done · e edit · d delete · n new · t tag · o repo · p priority")
                    .font(.caption).foregroundStyle(.tertiary).lineLimit(1).minimumScaleFactor(0.7)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 640, height: 580)
        .onChange(of: rowIDs) { _, ids in if sel == nil || !ids.contains(sel!) { sel = ids.first } }
        .task {
            if let r = try? await model.getJSON("/v1/repos") { repos = r.list("repos").map { $0.str("name") } }
        }
        .task(id: scope) {
            await load()
        }
        .task(id: tagFilter) { await load() }
        .sheet(isPresented: $wizard) {
            TodoWizard(repos: repos, knownTags: knownTags, repo: scope.isEmpty ? model.settings.str("active_repo") : scope,
                       tag: tagFilter) { id, run in
                await load()
                if run { await self.run(["id": id], confirm: false) }
            }
            .environmentObject(model).themedSheet(theme)
        }
        .sheet(item: Binding(get: { editing.map { EditTarget(todo: $0) } }, set: { editing = $0?.todo })) { target in
            TodoEditor(todo: target.todo, repos: repos, knownTags: knownTags) { await load() }.environmentObject(model).themedSheet(theme)
        }
        .alert("Over budget", isPresented: Binding(get: { budgetPrompt != nil }, set: { if !$0 { budgetPrompt = nil } })) {
            Button("Run Anyway") { if let t = budgetPrompt?.todo { Task { await run(t, confirm: true) } } }
            Button("Cancel", role: .cancel) {}
        } message: { Text(budgetPrompt?.warning ?? "") }
    }

    private struct EditTarget: Identifiable {
        let todo: JSON
        var id: String { todo.str("id") }
    }

    private func row(_ t: JSON) -> some View {
        let done = t.bool("done")
        let link = t.obj("link")
        let pri = Int(t.int("priority") ?? 0)
        return HStack(alignment: .top) {
            Button { Task { await change(t, ["done": !done]) } } label: {
                Image(systemName: done ? "checkmark.circle.fill" : "circle")
            }
            .buttonStyle(.plain)
            .help(done ? "Reopen" : "Mark done")
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    if pri > 0 && !done {
                        Text(TodoStyle.marks(pri)).fontWeight(.bold).foregroundStyle(pri == 3 ? theme.bad : theme.wait)
                            .help("\(TodoStyle.priorities[pri]) priority")
                    }
                    Text(t.str("title")).strikethrough(done).lineLimit(2)
                        .foregroundStyle(done ? .secondary : .primary)
                }
                if !t.str("repo").isEmpty {
                    Button { scope = t.str("repo") } label: { Text(t.str("repo")) }
                        .buttonStyle(.plain).font(.caption).foregroundStyle(.secondary)
                        .help("Show only \(t.str("repo")) to-dos")
                }
                let tags = t.strings("tags")
                if !tags.isEmpty {
                    FlowLayout(spacing: 4) {
                        ForEach(tags.prefix(Self.rowTagLimit), id: \.self) { tag in TagChip(name: tag, small: true) { tagFilter = tag } }
                        if tags.count > Self.rowTagLimit {
                            Text("+\(tags.count - Self.rowTagLimit)").font(.caption2).foregroundStyle(.secondary)
                                .help(tags.dropFirst(Self.rowTagLimit).joined(separator: ", "))
                        }
                    }
                }
                if !link.isEmpty { linkLine(link) }
            }
            Spacer()
            if !done && (link.isEmpty || model.session(link.str("session_id")) == nil) {
                Button { Task { await run(t, confirm: false) } } label: { Image(systemName: "play.fill") }
                    .buttonStyle(.plain).help("Run: start a session on this to-do")
            }
            Button { editing = t } label: { Image(systemName: "pencil") }.buttonStyle(.plain).help("Edit")
            Button { Task { await remove(t) } } label: { Image(systemName: "trash") }.buttonStyle(.plain).help("Delete")
        }
        .contextMenu {
            ForEach(TodoStyle.priorities.indices, id: \.self) { p in
                Button("Priority: \(TodoStyle.priorities[p])") { Task { await change(t, ["priority": p]) } }
            }
        }
    }

    @ViewBuilder private func linkLine(_ link: JSON) -> some View {
        let text = TodoStyle.linkSummary(
            name: link.str("name"), status: link.str("status"), prNumber: link.int("pr_number") ?? 0,
            prState: link.str("pr_state"), commit: link.str("commit"), commitSubject: link.str("commit_subject"))
        HStack(spacing: 8) {
            Button {
                let id = link.str("session_id")
                if model.session(id) != nil { model.openSession(id); dismiss() }
            } label: { Label(text, systemImage: "link").lineLimit(1) }
            .buttonStyle(.plain).font(.caption).foregroundStyle(theme.accent)
            .help("Open the linked session")
            if let url = URL(string: link.str("pr_url")), !link.str("pr_url").isEmpty {
                Button { NSWorkspace.shared.open(url) } label: { Image(systemName: "arrow.up.right.square") }
                    .buttonStyle(.plain).font(.caption).foregroundStyle(theme.accent).help("Open the pull request")
            }
        }
    }

    private func load() async {
        do {
            var comps = URLComponents()
            comps.queryItems = [URLQueryItem(name: "repo", value: scope), URLQueryItem(name: "tag", value: tagFilter)]
                .filter { !($0.value ?? "").isEmpty }
            let query = comps.percentEncodedQuery ?? ""
            todos = try await model.getJSON(query.isEmpty ? "/v1/todos" : "/v1/todos?" + query).list("todos")
            knownTags = try await model.getJSON("/v1/todos/tags").list("tags").map { $0.str("name") }
            // A filter on a tag nothing carries any more would show an empty list forever.
            if !tagFilter.isEmpty && !knownTags.contains(where: { $0.lowercased() == tagFilter.lowercased() }) { tagFilter = "" }
        } catch { self.error = errorText(error) }
    }

    private func change(_ t: JSON, _ fields: JSON) async {
        do { _ = try await model.postJSON("/v1/todos/\(t.str("id"))", fields); await load() } catch { self.error = errorText(error) }
    }

    private func remove(_ t: JSON) async {
        do { _ = try await model.client.delete("/v1/todos/\(t.str("id"))"); await load() } catch { self.error = errorText(error) }
    }

    /// Starts a session on the to-do, links it, and shows it.
    private func run(_ t: JSON, confirm: Bool) async {
        do {
            let row = try await model.postJSON("/v1/todos/\(t.str("id"))/run", confirm ? ["confirm_budget": true] : [:])
            await model.reloadSessions()
            if !row.str("id").isEmpty { model.openSession(row.str("id")) }
            dismiss()
        } catch {
            let e = error as? DaemonError
            if e?.status == 409, let warning = e?.payload.str("budget_warning"), !warning.isEmpty, !confirm {
                budgetPrompt = (t, warning)
            } else {
                self.error = errorText(error)
            }
        }
    }
}

/// Edits a to-do's title, prompt, notes, priority and linked session.
struct TodoEditor: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let todo: JSON
    let repos: [String]
    let knownTags: [String]
    let saved: () async -> Void
    @State private var tags: [String] = []
    @State private var repo = ""
    @State private var title = ""
    @State private var prompt = ""
    @State private var notes = ""
    @State private var priority = 0
    @State private var sessionID = ""
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "Edit to-do")
            TextField("Title", text: $title)
            Text("Prompt").font(.caption).foregroundStyle(.secondary)
            TextEditor(text: $prompt).font(.body).frame(minHeight: 90)
                .overlay(RoundedRectangle(cornerRadius: 4).stroke(Color.secondary.opacity(0.3)))
            Text("What Run sends to the agent. Leave empty to send the title and notes.")
                .font(.caption).foregroundStyle(.secondary)
            Text("Notes").font(.caption).foregroundStyle(.secondary)
            TextEditor(text: $notes).font(.body).frame(minHeight: 60)
                .overlay(RoundedRectangle(cornerRadius: 4).stroke(Color.secondary.opacity(0.3)))
            Picker("Priority", selection: $priority) {
                ForEach(TodoStyle.priorities.indices, id: \.self) { Text(TodoStyle.priorities[$0]).tag($0) }
            }
            Picker("Repository", selection: $repo) {
                Text("None").tag("")
                ForEach(repos, id: \.self) { Text($0).tag($0) }
            }
            Text("Tags").font(.caption).foregroundStyle(.secondary)
            TagPicker(selected: $tags, known: knownTags)
            Picker("Session", selection: $sessionID) {
                Text("None").tag("")
                ForEach(model.sessions) { Text($0.name).tag($0.id) }
            }
            ErrorLine(text: error)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Save") { Task { await save() } }
                    .keyboardShortcut(.defaultAction)
                    .disabled(title.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
        .padding(20)
        .frame(width: 520, height: 600)
        .onAppear {
            title = todo.str("title")
            repo = todo.str("repo")
            tags = todo.strings("tags")
            prompt = todo.str("prompt")
            notes = todo.str("notes")
            priority = Int(todo.int("priority") ?? 0)
            sessionID = todo.str("session_id")
        }
    }

    private func save() async {
        do {
            _ = try await model.postJSON("/v1/todos/\(todo.str("id"))", [
                "title": title.trimmingCharacters(in: .whitespaces), "prompt": prompt, "notes": notes,
                "priority": priority, "session_id": sessionID, "repo": repo, "tags": tags,
            ])
            await saved()
            dismiss()
        } catch { self.error = errorText(error) }
    }
}


// MARK: Tags and the new to-do wizard

/// One tag, like a PR label. Tapping it runs `action` (filter, toggle).
struct TagChip: View {
    @Environment(\.appTheme) private var theme
    let name: String
    var selected = false
    var small = false
    var removable = false
    var action: () -> Void = {}

    var body: some View {
        Button(action: action) {
            HStack(spacing: 4) {
                Text(name)
                if removable { Image(systemName: "xmark").font(.system(size: 8, weight: .bold)) }
            }
            .font(small ? .caption2 : .caption)
            .padding(.horizontal, small ? 6 : 8).padding(.vertical, small ? 1 : 3)
            .foregroundStyle(selected ? theme.onAccent : theme.accent)
            .background(Capsule().fill(selected ? theme.accent : theme.accent.opacity(0.14)))
        }
        .buttonStyle(.plain)
    }
}

/// Wraps its children onto new lines.
struct FlowLayout: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(width: proposal.width ?? .infinity, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let laid = arrange(width: bounds.width, subviews)
        for (view, point) in zip(subviews, laid.points) {
            view.place(at: CGPoint(x: bounds.minX + point.x, y: bounds.minY + point.y), proposal: .unspecified)
        }
    }

    private func arrange(width: CGFloat, _ subviews: Subviews) -> (size: CGSize, points: [CGPoint]) {
        var points: [CGPoint] = []
        var x: CGFloat = 0, y: CGFloat = 0, rowHeight: CGFloat = 0, maxX: CGFloat = 0
        for view in subviews {
            let size = view.sizeThatFits(.unspecified)
            if x > 0 && x + size.width > width { x = 0; y += rowHeight + spacing; rowHeight = 0 }
            points.append(CGPoint(x: x, y: y))
            x += size.width + spacing
            rowHeight = max(rowHeight, size.height)
            maxX = max(maxX, x - spacing)
        }
        return (CGSize(width: maxX, height: y + rowHeight), points)
    }
}

/// Pick from existing tags or type a new one, like a PR's label menu.
struct TagPicker: View {
    @Binding var selected: [String]
    let known: [String]
    @State private var text = ""

    private var query: String { text.trimmingCharacters(in: .whitespaces) }
    private func has(_ tag: String) -> Bool { selected.contains { $0.lowercased() == tag.lowercased() } }
    private var suggestions: [String] {
        known.filter { !has($0) && (query.isEmpty || $0.lowercased().contains(query.lowercased())) }
    }
    private var canCreate: Bool { !query.isEmpty && !known.contains { $0.lowercased() == query.lowercased() } && !has(query) }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !selected.isEmpty {
                FlowLayout {
                    ForEach(selected, id: \.self) { tag in
                        TagChip(name: tag, selected: true, removable: true) { selected.removeAll { $0 == tag } }
                    }
                }
            }
            TextField("Find or create a tag", text: $text).onSubmit(commit)
            FlowLayout {
                ForEach(suggestions, id: \.self) { tag in
                    TagChip(name: tag) { selected.append(tag); text = "" }
                }
                if canCreate {
                    TagChip(name: "Create \u{201C}\(query)\u{201D}") { commit() }
                }
            }
        }
    }

    /// Return picks the single match, else creates the typed tag.
    private func commit() {
        guard !query.isEmpty else { return }
        let exact = known.first { $0.lowercased() == query.lowercased() }
        if let tag = exact ?? (suggestions.count == 1 ? suggestions[0] : nil) {
            if !has(tag) { selected.append(tag) }
        } else if !has(query) {
            selected.append(query)
        }
        text = ""
    }
}

/// Create a to-do in three steps: what it is, how to organize it, then review.
struct TodoWizard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let repos: [String]
    let knownTags: [String]
    let created: (String, Bool) async -> Void
    @State private var step = 0
    @State private var title = ""
    @State private var notes = ""
    @State private var prompt = ""
    @State private var repo: String
    @State private var priority = 0
    @State private var tags: [String]
    @State private var error = ""
    @State private var busy = false

    init(repos: [String], knownTags: [String], repo: String, tag: String, created: @escaping (String, Bool) async -> Void) {
        self.repos = repos
        self.knownTags = knownTags
        self.created = created
        _repo = State(initialValue: repo)
        _tags = State(initialValue: tag.isEmpty ? [] : [tag])
    }

    private static let steps = ["What", "Organize", "Review"]

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            SheetHeader(title: "New to-do", subtitle: "Step \(step + 1) of 3 \u{00B7} \(Self.steps[step])")
            ProgressView(value: Double(step + 1), total: 3)
            Group {
                switch step {
                case 0: what
                case 1: organize
                default: review
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            ErrorLine(text: error)
            HStack {
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Spacer()
                if step > 0 { Button("Back") { step -= 1 } }
                if step < 2 {
                    Button("Next") { step += 1 }.keyboardShortcut(.defaultAction).disabled(!canAdvance)
                } else {
                    Button("Create") { Task { await create(run: false) } }.disabled(busy)
                    Button("Create & Run") { Task { await create(run: true) } }.keyboardShortcut(.defaultAction).disabled(busy)
                }
            }
        }
        .padding(20)
        .frame(width: 520, height: 520)
    }

    private var canAdvance: Bool { step > 0 || !title.trimmingCharacters(in: .whitespaces).isEmpty }

    private var what: some View {
        VStack(alignment: .leading, spacing: 8) {
            TextField("What needs doing?", text: $title)
            Text("Notes").font(.caption).foregroundStyle(.secondary)
            TextEditor(text: $notes).frame(minHeight: 90)
                .overlay(RoundedRectangle(cornerRadius: 4).stroke(Color.secondary.opacity(0.3)))
            Text("Prompt (optional)").font(.caption).foregroundStyle(.secondary)
            TextEditor(text: $prompt).frame(minHeight: 90)
                .overlay(RoundedRectangle(cornerRadius: 4).stroke(Color.secondary.opacity(0.3)))
            Text("Run sends the prompt to an agent. Without one it sends the title and notes.")
                .font(.caption).foregroundStyle(.secondary)
        }
    }

    private var organize: some View {
        VStack(alignment: .leading, spacing: 12) {
            Picker("Repository", selection: $repo) {
                Text("None").tag("")
                ForEach(repos, id: \.self) { Text($0).tag($0) }
            }
            Picker("Priority", selection: $priority) {
                ForEach(TodoStyle.priorities.indices, id: \.self) { Text(TodoStyle.priorities[$0]).tag($0) }
            }
            .pickerStyle(.segmented)
            Text("Tags").font(.caption).foregroundStyle(.secondary)
            TagPicker(selected: $tags, known: knownTags)
        }
    }

    private var review: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).font(.headline)
            if !notes.isEmpty { Text(notes).foregroundStyle(.secondary).lineLimit(4) }
            if !prompt.isEmpty { Label(prompt, systemImage: "text.bubble").lineLimit(3).font(.callout) }
            Label(repo.isEmpty ? "No repository" : repo, systemImage: "folder").font(.callout)
            Label(TodoStyle.priorities[priority] + " priority", systemImage: "exclamationmark.circle").font(.callout)
            if tags.isEmpty {
                Label("No tags", systemImage: "tag").font(.callout).foregroundStyle(.secondary)
            } else {
                FlowLayout { ForEach(tags, id: \.self) { TagChip(name: $0, small: true) } }
            }
        }
    }

    private func create(run: Bool) async {
        busy = true
        defer { busy = false }
        do {
            let body: JSON = [
                "title": title.trimmingCharacters(in: .whitespaces), "notes": notes, "prompt": prompt,
                "repo": repo, "priority": priority, "tags": tags,
            ]
            let todo = try await model.postJSON("/v1/todos", body)
            dismiss()
            await created(todo.str("id"), run)
        } catch { self.error = errorText(error) }
    }
}

// MARK: Palette

struct PaletteSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var sel = 0
    @FocusState private var focused: Bool

    private struct Item: Identifiable {
        let id: String
        let group: String
        let icon: String
        let title: String
        var subtitle = ""
        let hint: String
        let run: @MainActor () -> Void
    }

    private var items: [Item] {
        let m = model
        var out: [Item] = []
        for s in m.sessions {
            let open = m.open?.sessionID == s.id
            let sub = [s.subtitle, StatusGlyph.words(s.status)].filter { !$0.isEmpty }.joined(separator: " · ")
            out.append(Item(id: "s-" + s.id, group: "Sessions", icon: open ? "terminal.fill" : "terminal",
                            title: s.name, subtitle: sub, hint: "") {
                m.selectedID = s.id; m.openSession(s.id); m.sheet = nil
            })
        }
        out += [
            Item(id: "new", group: "Start", icon: "plus", title: "New session", hint: m.keys("new")) { m.present(.newSession(background: false, compare: false)) },
            Item(id: "bg", group: "Start", icon: "plus.square.on.square", title: "New session in background", hint: m.keys("new_background")) { m.present(.newSession(background: true, compare: false)) },
            Item(id: "compare", group: "Start", icon: "square.split.2x1", title: "Compare Claude and Grok", hint: m.keys("compare")) { m.present(.newSession(background: false, compare: true)) },
            Item(id: "history", group: "Start", icon: "clock.arrow.circlepath", title: "History", hint: m.keys("history")) { m.present(.history) },
            Item(id: "todos", group: "Start", icon: "checklist", title: "To-dos", hint: m.keys("todos")) { m.present(.todos) },
        ]
        if let s = m.selected {
            let g = "This session"
            out += [
                Item(id: "ship", group: g, icon: "arrow.up.circle", title: "Ship \(s.name)", hint: m.keys("ship")) { m.present(.ship(s.id)) },
                Item(id: "model", group: g, icon: "cpu", title: "Change model", hint: m.keys("model")) { m.present(.changeModel(s.id)) },
                Item(id: "rename", group: g, icon: "pencil", title: "Rename", hint: m.keys("rename")) { m.present(.rename(s.id)) },
                Item(id: "diff", group: g, icon: "doc.text.magnifyingglass", title: "Show changes", hint: "") { m.present(.diff(s.id)) },
                Item(id: "editor", group: g, icon: "chevron.left.forwardslash.chevron.right", title: "Open in editor", hint: "") { m.sheet = nil; m.openEditor(s) },
                Item(id: "lazygit", group: g, icon: "arrow.triangle.branch", title: "Open lazygit", hint: "") { m.openHelper(kind: "lazygit", title: "lazygit · \(s.name)", session: s) },
                Item(id: "finder", group: g, icon: "folder", title: "Show in Finder", hint: "") { m.sheet = nil; m.revealInFinder(s) },
                Item(id: "retry", group: g, icon: "arrow.triangle.2.circlepath", title: "Retry", hint: m.keys("retry")) { m.sheet = nil; m.retry(s.id) },
                Item(id: "close", group: g, icon: "xmark.circle", title: "Close session", hint: m.keys("close")) { m.sheet = nil; m.close(s.id) },
            ]
            if m.isCompare(s.id) {
                out.append(Item(id: "sbs", group: g, icon: "rectangle.split.2x1", title: "Open side by side", hint: "") {
                    m.sheet = nil; m.openSideBySide(s.id)
                })
            }
        }
        out += [
            Item(id: "analytics", group: "Reports", icon: "chart.xyaxis.line", title: "Analytics", hint: m.keys("analytics")) { m.present(.analytics) },
            Item(id: "memory", group: "Reports", icon: "brain", title: "Memory", hint: m.keys("memory")) { m.present(.memory) },
            Item(id: "doctor", group: "Reports", icon: "stethoscope", title: "Doctor", hint: m.keys("doctor")) { m.present(.doctor) },
            Item(id: "issue", group: "Reports", icon: "ladybug", title: "Report an issue", hint: m.keys("feedback")) { m.present(.issue) },
            Item(id: "refresh", group: "Reports", icon: "arrow.clockwise", title: "Refresh", hint: m.keys("refresh")) { m.sheet = nil; Task { await m.reload() } },
            Item(id: "help", group: "Help", icon: "questionmark.circle", title: "Keyboard help", hint: m.keys("help")) { m.present(.help) },
            Item(id: "settings", group: "Help", icon: "gearshape", title: "Settings", hint: m.keys("settings")) {
                m.sheet = nil
                m.openSettings?()
            },
            Item(id: "update", group: "Help", icon: "arrow.down.circle", title: "Check for updates", hint: "") { m.sheet = nil; Task { await m.checkUpdate(userInitiated: true) } },
            Item(id: "quit", group: "Help", icon: "power", title: "Quit (stops sessions)", hint: m.keys("quit")) { NSApp.terminate(nil) },
        ]
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        return q.isEmpty ? out : out.filter {
            $0.title.lowercased().contains(q) || $0.subtitle.lowercased().contains(q) || $0.group.lowercased().contains(q)
        }
    }

    var body: some View {
        let list = items
        VStack(alignment: .leading, spacing: 10) {
            Text("Go to or do anything").font(.title3.bold())
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("Type to search", text: $query)
                    .textFieldStyle(.plain)
                    .focused($focused)
                    .onSubmit { run(list) }
                    .onKeyPress(.upArrow) { sel = max(sel - 1, 0); return .handled }
                    .onKeyPress(.downArrow) { sel = min(sel + 1, max(list.count - 1, 0)); return .handled }
            }
            .padding(8)
            .background(Color.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: 6))
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(Array(list.enumerated()), id: \.element.id) { i, item in
                            row(item, selected: i == sel)
                                .id(item.id)
                                .onTapGesture { item.run() }
                        }
                    }
                }
                .onChange(of: sel) { _, n in
                    if list.indices.contains(n) { proxy.scrollTo(list[n].id) }
                }
            }
            Text("Type to search · ↑ ↓ move · ⏎ or click does it · esc closes")
                .font(.caption).foregroundStyle(.tertiary)
        }
        .padding(16)
        .frame(width: 560, height: 460)
        .onAppear { focused = true }
        .onChange(of: query) { _, _ in sel = 0 }
        .onExitCommand { dismiss() }
    }

    private func run(_ list: [Item]) {
        if list.indices.contains(sel) { list[sel].run() }
    }

    private func row(_ item: Item, selected: Bool) -> some View {
        HStack(spacing: 10) {
            Image(systemName: item.icon).frame(width: 18).foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: 1) {
                Text(item.title).lineLimit(1)
                if !item.subtitle.isEmpty {
                    Text(item.subtitle).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            Spacer()
            if !item.hint.isEmpty {
                KeyChip(text: item.hint)
            } else {
                Text(item.group).font(.caption2).foregroundStyle(.tertiary)
            }
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 5)
        .background(selected ? Color.accentColor.opacity(0.25) : Color.clear, in: RoundedRectangle(cornerRadius: 6))
        .contentShape(Rectangle())
    }
}

// MARK: History

struct HistorySheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var rows: [Session] = []
    @State private var forgetTarget: Session?
    @State private var loading = true
    @State private var error = ""
    @State private var sel: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "History")
            ErrorLine(text: error)
            if loading { ProgressView() }
            else if rows.isEmpty { Text("No past sessions.").foregroundStyle(.secondary) }
            PickList(ids: rows.map(\.id), selection: $sel, activate: { id in
                if let s = session(id) { Task { await reopen(s) } }
            }, search: { id in session(id)?.searchText ?? "" }, keys: handleKey) { id in
                if let s = session(id) { historyRow(s) }
            }
            HStack(spacing: 6) {
                Text("j k move · / search · ⏎ reopen · f show in Finder · x forget")
                    .font(.caption).foregroundStyle(.tertiary).lineLimit(1)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 560, height: 460)
        .onChange(of: rows.count) { _, _ in if sel == nil || session(sel!) == nil { sel = rows.first?.id } }
        .confirmationDialog("Forget \"\(forgetTarget?.name ?? "")\"?", isPresented: Binding(
            get: { forgetTarget != nil }, set: { if !$0 { forgetTarget = nil } }), titleVisibility: .visible) {
            Button("Forget", role: .destructive) {
                if let s = forgetTarget { Task { await forget(s) } }
                forgetTarget = nil
            }
            Button("Cancel", role: .cancel) { forgetTarget = nil }
        } message: {
            Text("It disappears from history. Its worktree and branch are not touched.")
        }
        .task {
            do { rows = try await model.getJSON("/v1/history").list("sessions").compactMap(Session.init) }
            catch { self.error = errorText(error) }
            loading = false
        }
    }

    private func session(_ id: String) -> Session? { rows.first { $0.id == id } }

    private func historyRow(_ s: Session) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: 2) {
                Text(s.name).font(.callout.weight(.medium))
                Text(s.subtitle + (s.startedAt.isEmpty ? "" : " · " + String(s.startedAt.prefix(10))))
                    .font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            if !s.workdir.isEmpty {
                Button { model.revealInFinder(path: s.workdir) } label: { Image(systemName: "folder") }
                    .buttonStyle(.borderless).help("Show in Finder (f)")
            }
            Button("Reopen") { Task { await reopen(s) } }
            Button("Forget", role: .destructive) { forgetTarget = s }.help("Remove from history (x)")
        }
    }

    private func handleKey(_ key: String, _ id: String?) -> Bool {
        guard let id, let s = session(id) else { return false }
        switch key {
        case "r": Task { await reopen(s) }
        case "f": if s.workdir.isEmpty { return false }; model.revealInFinder(path: s.workdir)
        case "x", "d": forgetTarget = s
        default: return false
        }
        return true
    }

    private func forget(_ s: Session) async {
        do {
            try await model.forget(s.id)
            rows.removeAll { $0.id == s.id }
            error = ""
        } catch { self.error = errorText(error) }
    }

    private func reopen(_ s: Session) async {
        do {
            try await model.reopen(s.id)
            model.openSession(s.id)
            dismiss()
        } catch { self.error = errorText(error) }
    }
}

// MARK: Help

struct HelpSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss

    private struct Row: Identifiable {
        let id = UUID()
        let key: String
        let text: String
    }

    private func rows(_ actions: [String]) -> [Row] {
        actions.compactMap { a in
            let k = model.keys(a)
            return k.isEmpty ? nil : Row(key: k, text: Keymap.titles[a] ?? a)
        }
    }

    private var whereLine: String {
        model.open != nil
            ? "You are inside a session. The keys for it come first."
            : "You are in the session list. The keys for it come first."
    }

    var body: some View {
        let list = rows(["open", "new", "new_background", "compare", "ship", "model", "rename", "close", "retry", "search", "history", "todos", "memory", "analytics"])
        let inside = rows(["back", "prev", "next", "palette"])
        let anywhere = rows(["palette", "help", "settings", "refresh", "sidebar", "doctor", "feedback", "quit"])
            + [Row(key: "⌘1–⌘9", text: "Jump to session 1 to 9")]
        let cmp = rows(["compare"]) + [
            Row(key: "Side by side", text: "Toolbar or View menu toggles both lanes at once"),
            Row(key: "Lanes", text: "Click a lane's strip to focus that agent"),
        ]
        let sections: [(String, [Row])] = model.open != nil
            ? [("Inside a session", inside), ("In the session list", list), ("Anywhere", anywhere), ("Compare", cmp)]
            : [("In the session list", list), ("Inside a session", inside), ("Anywhere", anywhere), ("Compare", cmp)]
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "Keyboard help", subtitle: "Change them in Settings.")
            Text(whereLine).foregroundStyle(.secondary)
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    ForEach(sections, id: \.0) { section in
                        VStack(alignment: .leading, spacing: 6) {
                            Text(section.0).font(.headline)
                            ForEach(section.1) { r in
                                HStack(alignment: .firstTextBaseline) {
                                    Text(r.key).font(.callout.monospaced()).frame(width: 130, alignment: .leading)
                                    Text(r.text)
                                }
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(20)
        .frame(width: 600, height: 560)
    }
}
