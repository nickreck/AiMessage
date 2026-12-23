import Foundation

// What every Analytics tab asks, shared by the Mac's window and the phone: the explore questions of each tab, the reader of
// an explore answer, and how its numbers read.

// MARK: Formatting

/// How analytics numbers read; durations read as formatSeconds writes them.
public enum AnalyticsFormat {
    /// A measure the way its unit reads: seconds as a duration, dollars, a percent, tokens, or a plain count.
    public static func measure(_ unit: String, _ v: Double) -> String {
        switch unit {
        case "sec":
            let s = Int64(v.rounded())
            return s < 60 ? "\(s)s" : formatSeconds(s)
        case "usd": return v != 0 && abs(v) < 0.01 ? String(format: "$%.4f", v) : Money.usd(v)
        case "pct": return String(format: "%.1f%%", v)
        case "tokens": return tokens(Int64(v.rounded()))
        default: return NumberFormatter.localizedString(from: NSNumber(value: Int64(v.rounded())), number: .decimal)
        }
    }

    /// "41.2M", "6.9k" or "412".
    public static func tokens(_ n: Int64) -> String {
        let d = Double(n)
        if d >= 1_000_000 { return String(format: "%.1fM", d / 1_000_000) }
        if d >= 1_000 { return String(format: "%.1fk", d / 1_000) }
        return "\(n)"
    }
}

// MARK: Answers

/// A chart point: x is the first grouping, series the second.
public struct ChartPoint: Identifiable {
    public let id = UUID()
    public let x: String
    public let series: String
    public let y: Double

    public init(x: String, series: String, y: Double) {
        self.x = x
        self.series = series
        self.y = y
    }
}

/// An answer of GET /v1/analytics/explore, with typed reads: `by`, `measures` (key, label, unit), `groups` (keys, values),
/// `totals` and `notes`.
public struct ExploreAnswer {
    public var raw: JSON

    public init(raw: JSON = [:]) { self.raw = raw }

    public var groups: [JSON] { raw.list("groups") }
    public var by: [String] { raw.strings("by") }
    public var measures: [JSON] { raw.list("measures") }
    public var totals: JSON { raw.obj("totals") }
    public var notes: [String] { raw.strings("notes") }
    public var isEmpty: Bool { groups.isEmpty }
    /// The values each dimension takes, for the filters; Explore asks for them.
    public var facets: [String: [JSON]] { raw["facets"] as? [String: [JSON]] ?? [:] }
    /// "12 groups", or empty when the answer does not say.
    public var groupCountText: String { raw.int("group_count").map { "\($0) groups" } ?? "" }

    public func unit(_ key: String) -> String { measures.first { $0.str("key") == key }?.str("unit") ?? "count" }
    public func label(_ key: String) -> String { measures.first { $0.str("key") == key }?.str("label") ?? key }
    public func total(_ key: String) -> Double { totals.double(key) ?? 0 }
    public func value(_ g: JSON, _ key: String) -> Double { g.obj("values").double(key) ?? 0 }

    public func points(_ measure: String) -> [ChartPoint] {
        groups.map { g in
            let k = g.obj("keys")
            return ChartPoint(x: by.first.map { k.str($0) } ?? "", series: by.count > 1 ? k.str(by[1]) : "", y: value(g, measure))
        }
    }

    /// The label of one group: its keys joined.
    public func name(_ g: JSON) -> String { by.map { g.obj("keys").str($0) }.joined(separator: " · ") }

    /// The answer with only the `count` series of `dim` that add up to most of `measure`, so a legend stays readable.
    public func topSeries(_ dim: String, measure: String, count: Int) -> ExploreAnswer {
        var sums: [String: Double] = [:]
        for g in groups { sums[g.obj("keys").str(dim), default: 0] += value(g, measure) }
        let keep = Set(sums.sorted { $0.value > $1.value }.prefix(count).map(\.key))
        var out = self
        out.raw["groups"] = groups.filter { keep.contains($0.obj("keys").str(dim)) }
        return out
    }

    /// The answer as a table: group columns (named from dimLabels), then each measure, and a total row under them when
    /// there are groups.
    public func table(dimLabels: [String: String] = [:]) -> ExploreTable {
        let keys = measures.map { $0.str("key") }
        let headers = by.map { dimLabels[$0] ?? $0 } + measures.map { $0.str("label") }
        let rows = groups.map { g in
            by.map { $0 == "role" ? WorkRole.analyticsLabel(g.obj("keys").str($0)) : g.obj("keys").str($0) }
                + keys.map { AnalyticsFormat.measure(unit($0), value(g, $0)) }
        }
        let totalRow = !by.isEmpty && !rows.isEmpty
            ? ["Total"] + Array(repeating: "", count: max(0, by.count - 1)) + keys.map { AnalyticsFormat.measure(unit($0), total($0)) }
            : nil
        return ExploreTable(headers: headers, rows: rows, total: totalRow)
    }

    /// The points of one measure with the order and names a chart draws them in.
    public func plot(_ measure: String) -> ExplorePlot {
        let data = points(measure)
        let xs = data.reduce(into: [String]()) { if !$0.contains($1.x) { $0.append($1.x) } }
        let series = data.reduce(into: [String]()) { if !$0.contains($1.series) { $0.append($1.series) } }
        let label = label(measure)
        return ExplorePlot(points: data, xs: xs, names: series.isEmpty ? [label] : series.map { $0.isEmpty ? label : $0 },
                           label: label, unit: unit(measure), split: series.count > 1)
    }

    /// Each group as a cell of a grid of row by column, shaded by measure: the hour-by-weekday heatmap.
    public func cells(row: String, column: String, measure: String) -> [ExploreCell] {
        groups.map { g in
            let k = g.obj("keys")
            return ExploreCell(row: k.str(row), column: k.str(column), value: value(g, measure))
        }
    }

    /// The answer as CSV: the group keys and measure keys as headers, raw numbers in the cells.
    public var csv: String {
        func cell(_ s: String) -> String { s.contains(",") || s.contains("\"") ? "\"" + s.replacingOccurrences(of: "\"", with: "\"\"") + "\"" : s }
        let keys = measures.map { $0.str("key") }
        var lines = [(by + keys).map(cell).joined(separator: ",")]
        for g in groups {
            lines.append((by.map { cell(g.obj("keys").str($0)) } + keys.map { String(value(g, $0)) }).joined(separator: ","))
        }
        return lines.joined(separator: "\n") + "\n"
    }
}

/// An explore answer laid out as a table.
public struct ExploreTable: Equatable, Sendable {
    public let headers: [String]
    public let rows: [[String]]
    /// The total row, or nil for an answer with no groups.
    public let total: [String]?
}

/// One measure of an explore answer, ready to chart.
public struct ExplorePlot {
    public let points: [ChartPoint]
    /// The x values in the order they first come.
    public let xs: [String]
    /// The series names in the order they first come; the measure's label when there is one series.
    public let names: [String]
    /// The measure's label.
    public let label: String
    /// The measure's unit, for the axis.
    public let unit: String
    /// Whether there is more than one series, so a legend is worth showing.
    public let split: Bool

    /// Nothing to draw: every point is zero.
    public var isBlank: Bool { points.allSatisfy { $0.y == 0 } }
    /// The series a point is drawn in.
    public func name(_ p: ChartPoint) -> String { p.series.isEmpty ? label : p.series }
}

/// One cell of a heatmap.
public struct ExploreCell: Equatable, Sendable {
    public let row: String
    public let column: String
    public let value: Double
}

// MARK: Schema and the Explore tab's question

/// What Explore can ask about (GET /v1/analytics/schema): each dataset with its dimensions and measures.
public struct ExploreSchema {
    public let datasets: [JSON]

    public init(_ j: JSON) { datasets = j.list("datasets") }

    public var isEmpty: Bool { datasets.isEmpty }
    public func dataset(_ key: String) -> JSON { datasets.first { $0.str("key") == key } ?? [:] }
    public func dims(_ key: String) -> [JSON] { dataset(key).list("dims") }
    public func measures(_ key: String) -> [JSON] { dataset(key).list("measures") }
}

/// The question the Explore tab builds: a dataset, up to two groupings, a measure with more columns beside it, filters and a
/// limit.
public struct ExploreDraft: Equatable, Sendable {
    /// The dataset, the first grouping, the first measure, the filters and the limit.
    public var query = ExploreQuery(dataset: "activity", by: ["day"], measures: ["active_sec"])
    /// The second grouping, or empty.
    public var second = ""
    /// The measures shown beside the first.
    public var extra: Set<String> = []

    public init() {}

    /// The question asked: both groupings, the first measure then the extra ones in the schema's order, and the facets of
    /// every dimension except the free-text ones.
    public func effective(_ schema: ExploreSchema) -> ExploreQuery {
        let measures = schema.measures(query.dataset).map { $0.str("key") }
        var q = query
        q.by = [query.by.first, second.isEmpty ? nil : second].compactMap { $0 }.filter { !$0.isEmpty }
        q.measures = [query.measures.first ?? ""] + measures.filter { extra.contains($0) && $0 != query.measures.first }
        q.facets = schema.dims(query.dataset).map { $0.str("key") }.filter { !($0 == "session" || $0 == "title" || $0 == "work") }
        return q
    }

    /// Whether there is a question to ask: the schema is known and a measure is chosen.
    public func canAsk(_ schema: ExploreSchema) -> Bool { !schema.isEmpty && !(query.measures.first ?? "").isEmpty }

    /// Starts over on another dataset, grouped by its first dimension and measuring its first measure; the limit stays.
    public mutating func setDataset(_ key: String, in schema: ExploreSchema) {
        guard key != query.dataset else { return }
        let first = schema.measures(key).first?.str("key") ?? ""
        let byDefault = schema.dims(key).first?.str("key") ?? ""
        query = ExploreQuery(dataset: key, by: byDefault.isEmpty ? [] : [byDefault], measures: [first], limit: query.limit)
        second = ""
        extra = []
    }

    /// Measures key first; it leaves the extra columns.
    public mutating func setMeasure(_ key: String) {
        query.measures = [key]
        extra.remove(key)
    }

    /// Keeps only rows whose dim is (or, with not, is not) value, beside the filters already on it.
    public mutating func addFilter(_ dim: String, _ value: String, not: Bool) {
        if let i = query.wheres.firstIndex(where: { $0.dim == dim && $0.not == not }) {
            if !query.wheres[i].values.contains(value) { query.wheres[i].values.append(value) }
        } else {
            query.wheres.append(.init(dim: dim, values: [value], not: not))
        }
    }

    /// "Active time by Day, then Project": the answer's first measure and its groupings, named from the schema.
    public func title(_ a: ExploreAnswer, _ schema: ExploreSchema) -> String {
        let m = a.measures.map { $0.str("label") }.first ?? ""
        return a.by.isEmpty ? m : "\(m) by \(a.by.map { dimLabel($0, schema) }.joined(separator: ", then "))"
    }

    /// "Project is not guild or website".
    public func filterText(_ w: ExploreQuery.Clause, _ schema: ExploreSchema) -> String {
        "\(dimLabel(w.dim, schema)) \(w.not ? "is not" : "is") \(w.values.joined(separator: " or "))"
    }

    /// A dimension's label in the chosen dataset, or its key.
    public func dimLabel(_ key: String, _ schema: ExploreSchema) -> String {
        schema.dims(query.dataset).first { $0.str("key") == key }?.str("label") ?? key
    }

    /// Every dimension's label in the chosen dataset, by key.
    public func dimLabels(_ schema: ExploreSchema) -> [String: String] {
        Dictionary(schema.dims(query.dataset).map { ($0.str("key"), $0.str("label")) }) { first, _ in first }
    }
}

// MARK: The tabs' questions

/// The explore questions each Analytics tab asks, by name. The Mac's window and the phone ask the same ones.
public enum AnalyticsQuestions {
    /// Overview: the period's totals (also asked of the period before), spend per day and when you work.
    public enum Overview {
        public static let totals = ExploreQuery(dataset: "activity", measures: ["cost", "active_sec"])
        public static let daily = ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["cost"])
        public static let heat = ExploreQuery(dataset: "activity", by: ["weekday", "hour"], measures: ["active_sec"], limit: 500)

        /// The questions behind each block of the tab, in the order the tab shows them.
        public enum Block {
            /// The headline figures, also asked of the period before to show how they moved.
            public static let headline = [Overview.totals]
            /// Spend per day.
            public static let spend = [Overview.daily]
            /// Your time: the totals again, for active time.
            public static let yourTime = [Overview.totals]
            /// When you work.
            public static let whenYouWork = [Overview.heat]
        }

        /// Every question the tab asks, once each, in the order it shows them.
        public static let asked = once([Block.headline, Block.spend, Block.yourTime, Block.whenYouWork])
    }

    /// Costs: all spend by errand and project, then each commission's agents, spend by commission and by role.
    public enum Costs {
        public static let byErrand = ExploreQuery(dataset: "activity", by: ["session"], measures: ["cost", "total_tokens", "prompts"], sort: "-cost", limit: 10)
        public static let byProject = ExploreQuery(dataset: "activity", by: ["repo"], measures: ["cost"], sort: "-cost", limit: 10)
        public static let commissionAgents = ExploreQuery(
            dataset: "sessions", by: ["work"], measures: ["cost", "sessions", "working_sec", "waiting_sec", "lifetime_sec", "commits"],
            wheres: [.init(dim: "work", values: ["(none)"], not: true)], sort: "-cost", limit: 15)
        public static let byCommission = ExploreQuery(dataset: "activity", by: ["work"], measures: ["cost", "total_tokens", "prompts"],
                                                      wheres: [.init(dim: "work", values: ["(none)"], not: true)], sort: "-cost", limit: 15)
        public static let byRole = ExploreQuery(dataset: "activity", by: ["role"], measures: ["cost", "total_tokens"],
                                                wheres: [.init(dim: "role", values: ["(none)", "ordinary"], not: true)], sort: "-cost")

        /// The questions behind each block of the tab, in the order the tab shows them.
        public enum Block {
            /// All spend by errand and by project.
            public static let spend = [Costs.byErrand, Costs.byProject]
            /// Each commission's agents, spend by commission and by role.
            public static let commissions = [Costs.commissionAgents, Costs.byCommission, Costs.byRole]
        }

        /// Every question the tab asks, once each, in the order it shows them.
        public static let asked = once([Block.spend, Block.commissions])
    }

    /// Agents: tokens, models, how they ran, tools and sessions.
    public enum Agents {
        /// Every activity total the tab shows.
        public static let totals = ExploreQuery(
            dataset: "activity",
            measures: ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "thinking_tokens", "total_tokens",
                       "cache_hit_rate", "cost_per_prompt", "prompts", "tool_calls", "tool_errors", "tool_denied", "tool_error_rate",
                       "lines_added", "lines_removed", "web_searches", "web_fetches", "api_errors", "compactions"])
        public static let byModel = ExploreQuery(
            dataset: "activity", by: ["model"],
            measures: ["cost", "total_tokens", "output_tokens", "messages", "output_per_reply", "cache_hit_rate", "thinking_tokens", "active_sec", "agent_sec"],
            wheres: [.init(dim: "model", values: ["(none)"], not: true)], sort: "-cost")
        public static let repliesPerDay = ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["messages"],
                                                       wheres: [.init(dim: "model", values: ["(none)"], not: true)])
        public static let promptsPerDay = ExploreQuery(dataset: "activity", by: ["day"], measures: ["prompts"])
        public static let byAgent = ExploreQuery(dataset: "activity", by: ["agent"], measures: ["cost", "total_tokens", "agent_sec", "prompts", "tool_calls"], sort: "-cost")
        public static let effort = ExploreQuery(dataset: "activity", by: ["effort"], measures: ["cost", "output_tokens", "messages", "output_per_reply"],
                                                wheres: [.init(dim: "effort", values: ["(none)"], not: true)])
        public static let entryPoint = ExploreQuery(dataset: "activity", by: ["entrypoint"], measures: ["messages", "cost"],
                                                    wheres: [.init(dim: "entrypoint", values: ["(none)"], not: true)])
        public static let permissionMode = ExploreQuery(dataset: "activity", by: ["permission_mode"], measures: ["tool_calls", "tool_denied"])
        public static let byTool = ExploreQuery(dataset: "activity", by: ["tool_name"],
                                                measures: ["tool_calls", "tool_errors", "tool_denied", "tool_error_rate", "lines_added"],
                                                wheres: [.init(dim: "tool_name", values: ["(none)"], not: true)], sort: "-tool_calls", limit: 25)
        public static let toolsPerDay = ExploreQuery(dataset: "activity", by: ["day", "tool_name"], measures: ["tool_calls"],
                                                     wheres: [.init(dim: "tool_name", values: ["(none)"], not: true)])
        public static let subagents = ExploreQuery(dataset: "activity", by: ["subagent"], measures: ["tool_calls", "output_tokens", "cost"])
        public static let sessions = ExploreQuery(
            dataset: "sessions",
            measures: ["sessions", "avg_lifetime_sec", "working_sec", "waiting_sec", "approval_sec", "waiting_share", "cost_per_session", "fallbacks"])
        public static let sessionsPerDay = ExploreQuery(dataset: "sessions", by: ["day"], measures: ["sessions"])
        public static let sessionsByRepo = ExploreQuery(
            dataset: "sessions", by: ["repo"], measures: ["sessions", "working_sec", "waiting_sec", "approval_sec", "cost", "commits", "prs", "prs_merged"],
            sort: "-sessions", limit: 15)

        /// The questions behind each block of the tab, in the order the tab shows them.
        public enum Block {
            /// Tokens and prompts.
            public static let tokens = [Agents.totals, Agents.promptsPerDay]
            /// Models and their replies per day.
            public static let models = [Agents.byModel, Agents.repliesPerDay]
            /// How the agents ran: by agent, effort, entry point and permission mode.
            public static let running = [Agents.byAgent, Agents.effort, Agents.entryPoint, Agents.permissionMode]
            /// Tools: the totals again, by tool, per day and subagents.
            public static let tools = [Agents.totals, Agents.byTool, Agents.toolsPerDay, Agents.subagents]
            /// Sessions: totals, per day and by project.
            public static let sessions = [Agents.sessions, Agents.sessionsPerDay, Agents.sessionsByRepo]
        }

        /// Every question the tab asks, once each, in the order it shows them.
        public static let asked = once([Block.tokens, Block.models, Block.running, Block.tools, Block.sessions])
    }

    /// Code: git, the agents' pull requests and to-dos.
    public enum Code {
        static let all = ["commits", "additions", "deletions", "prs_opened", "prs_merged", "prs_closed", "comments", "reviews", "inline_comments",
                          "issues_opened", "issues_closed"]
        public static let git = ExploreQuery(dataset: "git", measures: all + ["files", "net_lines", "avg_commit_size"])
        public static let gitPerDay = ExploreQuery(dataset: "git", by: ["day", "kind"], measures: ["events"])
        public static let commitsPerDay = ExploreQuery(dataset: "git", by: ["day", "repo"], measures: ["commits", "additions", "deletions"],
                                                       wheres: [.init(dim: "repo", values: ["(none)"], not: true)])
        public static let byProject = ExploreQuery(dataset: "git", by: ["repo"], measures: all, sort: "-commits", limit: 25)
        public static let byProjectAndDay = ExploreQuery(dataset: "git", by: ["repo", "day"], measures: all, limit: 400)
        public static let byKind = ExploreQuery(dataset: "git", by: ["kind"], measures: ["events"], sort: "-events")
        public static let byAuthor = ExploreQuery(dataset: "git", by: ["author"], measures: ["commits", "additions", "deletions", "prs_opened", "comments", "reviews"],
                                                  wheres: [.init(dim: "author", values: ["(none)"], not: true)], sort: "-commits", limit: 15)
        public static let prs = ExploreQuery(dataset: "prs", measures: ["prs", "merged", "merge_rate", "avg_time_to_merge_sec", "avg_size", "comments", "ci_failing", "failing_checks"])
        public static let prsByState = ExploreQuery(dataset: "prs", by: ["state"], measures: ["prs", "avg_time_to_merge_sec", "avg_size", "comments"])
        public static let todosByState = ExploreQuery(dataset: "todos", by: ["state"], measures: ["todos", "avg_cycle_sec"])

        /// The questions behind each block of the tab, in the order the tab shows them.
        public enum Block {
            /// The headline figures: git and pull requests.
            public static let figures = [Code.git, Code.prs]
            /// Git activity per day.
            public static let activity = [Code.gitPerDay]
            /// Commits per day by project.
            public static let commits = [Code.commitsPerDay]
            /// Pull requests and to-dos by state.
            public static let states = [Code.prsByState, Code.todosByState]
            /// By project, and by project and day.
            public static let projects = [Code.byProject, Code.byProjectAndDay]
            /// By kind of event and by author.
            public static let kinds = [Code.byKind, Code.byAuthor]
        }

        /// Every question the tab asks, once each, in the order it shows them.
        public static let asked = once([Block.figures, Block.activity, Block.commits, Block.states, Block.projects, Block.kinds])
    }

    /// Memory: what hooks recalled, what agents looked up and saved.
    public enum Memory {
        public static let totals = ExploreQuery(dataset: "memory", measures: ["events", "recalls", "searches", "explores", "records", "hits", "empty",
                                                                             "hit_rate", "avg_hits", "injected_tokens", "saves_per_lookup"])
        public static let perDay = ExploreQuery(dataset: "memory", by: ["day", "source"], measures: ["events"])
        public static let byProject = ExploreQuery(dataset: "memory", by: ["repo"], measures: ["recalls", "searches", "records", "hit_rate", "empty"],
                                                   sort: "-recalls", limit: 15)
        public static let bySession = ExploreQuery(dataset: "memory", by: ["session"], measures: ["recalls", "searches", "records", "hit_rate"],
                                                   sort: "-recalls", limit: 15)
        public static let searches = ExploreQuery(dataset: "memory", by: ["query"], measures: ["searches", "hits", "empty"],
                                                  wheres: [.init(dim: "kind", values: ["search", "context"])], sort: "-searches", limit: 15)
        public static let emptyRecalls = ExploreQuery(dataset: "memory", by: ["query"], measures: ["recalls", "hits"],
                                                      wheres: [.init(dim: "result", values: ["no"]), .init(dim: "kind", values: ["recall"])],
                                                      sort: "-recalls", limit: 15)

        /// The questions behind each block of the tab, in the order the tab shows them.
        public enum Block {
            /// The headline figures.
            public static let figures = [Memory.totals]
            /// Memory use per day.
            public static let perDay = [Memory.perDay]
            /// By project and by session.
            public static let projects = [Memory.byProject, Memory.bySession]
            /// What agents searched for.
            public static let searches = [Memory.searches]
            /// Prompts that recalled nothing.
            public static let gaps = [Memory.emptyRecalls]
        }

        /// Every question the tab asks, once each, in the order it shows them.
        public static let asked = once([Block.figures, Block.perDay, Block.projects, Block.searches, Block.gaps])
    }
}

extension AnalyticsQuestions {
    /// The questions of blocks, each once, in first-seen order.
    static func once(_ blocks: [[ExploreQuery]]) -> [ExploreQuery] {
        var seen = Set<ExploreQuery>()
        return blocks.joined().filter { seen.insert($0).inserted }
    }
}

// MARK: Asking a Mac through the cloud

/// One answer a tab needs from a Mac: a report, or an explore question, of the chosen period or (previous) the one before.
public struct AnalyticsAsk: Hashable, Sendable {
    public let view: CloudAnalyticsView
    public let explore: ExploreQuery?
    /// Asked of the period before the chosen one, so a figure can show how it moved.
    public let previous: Bool

    /// One of the Mac's reports.
    public static func report(_ view: CloudAnalyticsView) -> AnalyticsAsk { AnalyticsAsk(view: view, explore: nil, previous: false) }

    /// An explore question.
    public static func question(_ q: ExploreQuery, previous: Bool = false) -> AnalyticsAsk {
        AnalyticsAsk(view: .explore, explore: q, previous: previous)
    }

    /// The analytics.report that asks it for period and page: schema and questions take neither.
    public func action(_ period: AnalyticsPeriod, page: Int) -> CloudAction {
        guard view.followsPeriod else { return .analyticsReport(view: view) }
        return .analyticsReport(view: view, period: period, page: max(0, page) + (previous ? 1 : 0), explore: explore)
    }
}

public extension CloudAnalyticsView {
    /// Whether the answer depends on the period: all but the schema and the questions list.
    var followsPeriod: Bool { self != .schema && self != .questions }

    /// The Mac's request this view answers with, as the daemon maps it; nil for explore, whose request comes from its
    /// question.
    func path(_ period: AnalyticsPeriod, page: Int) -> String? {
        switch self {
        case .overview: return AnalyticsPaths.report(period, page: page)
        case .business: return AnalyticsPaths.business(period, page: page)
        case .delivery: return AnalyticsPaths.delivery(period, page: page)
        case .quality: return AnalyticsPaths.quality(period, page: page)
        case .schema: return AnalyticsPaths.schema
        case .questions: return AnalyticsPaths.questions
        case .explore: return nil
        }
    }
}

public extension AnalyticsTab {
    /// Everything the tab draws from, as the Mac's window loads it: its window reports, its fixed requests and its explore
    /// questions. Explore's own question comes on top, once the schema is known.
    var asks: [AnalyticsAsk] {
        let business = followsPeriod ? [AnalyticsAsk.report(.business)] : []
        let hours = [AnalyticsAsk.report(.overview)] + business
        func ask(_ questions: [ExploreQuery]) -> [AnalyticsAsk] { questions.map { .question($0) } }
        switch self {
        case .overview:
            typealias Q = AnalyticsQuestions.Overview
            return hours + ask(Q.asked) + Q.Block.headline.map { .question($0, previous: true) }
        case .delivery: return business + [.report(.delivery)]
        case .quality: return business + [.report(.quality)]
        case .costs: return hours + ask(AnalyticsQuestions.Costs.asked)
        case .agents: return hours + ask(AnalyticsQuestions.Agents.asked)
        case .code: return hours + ask(AnalyticsQuestions.Code.asked)
        case .memory: return business + ask(AnalyticsQuestions.Memory.asked)
        case .questions: return [.report(.questions)]
        case .explore: return business + [.report(.schema)]
        }
    }
}
