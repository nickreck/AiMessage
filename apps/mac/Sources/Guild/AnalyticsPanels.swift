import AgentKit
import AppKit
import Charts
import SwiftUI

// The Delivery, Costs, Agents and Code tabs of the Analytics window. Each figure is shown once; where two figures share a
// name but count different things, each has its own plain label (e.g. "Jobs waited on you" against "Agents waited on you").

// MARK: Delivery

/// What is in flight, what waits on you, and how reliably work lands (GET /v1/analytics/delivery), with its CSV export.
struct DeliveryPanel: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.analyticsCache) private var cache
    let period: AnalyticsPeriod
    let page: Int
    var onOpen: (String) -> Void
    @State private var report: DeliveryReport?
    @State private var loading = false
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack {
                Spacer()
                if loading { ProgressView().controlSize(.small) }
                Button("Export CSV") { Task { await exportCSV() } }.disabled(report == nil).help("The list of open commissions")
            }
            ErrorLine(text: error)
            if let report {
                DeliveryReportBody(report: report, onOpen: onOpen)
            } else if loading {
                ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
            }
        }
        .task(id: "\(period.rawValue)-\(page)") { await load() }
    }

    private func load() async {
        if SnapshotFixture.useFixtures { report = DeliveryReport(SnapshotFixture.deliveryReport); return }
        loading = true; error = ""
        // A cancelled load is followed by the next one, which owns the spinner.
        defer { if !Task.isCancelled { loading = false } }
        do { report = DeliveryReport(try await model.cachedJSON(AnalyticsPaths.delivery(period, page: page), cache: cache)) }
        catch { if !isCancellation(error) { self.error = errorText(error) } }
    }

    private func exportCSV() async {
        do {
            let data = try await model.client.get(AnalyticsPaths.delivery(period, page: page, csv: true))
            let panel = NSSavePanel()
            panel.nameFieldStringValue = "Open commissions \(BusinessFormat.fileStem(period: period.rawValue, from: report?.from ?? "")).csv"
            panel.allowedContentTypes = [.commaSeparatedText]
            if panel.runModal() == .OK, let url = panel.url { try data.write(to: url) }
        } catch { self.error = errorText(error) }
    }
}

// MARK: Costs

/// Where the money went: the business report's money, time by stage, estimates and jobs table (with CSV and PDF export), then
/// spend by agent against its budget and spend by task, project, job and role.
struct CostsPanel: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let report: JSON
    let business: BusinessReport?
    let period: AnalyticsPeriod
    let page: Int
    @State private var error = ""

    private static let queries = [
        ExploreQuery(dataset: "activity", by: ["session"], measures: ["cost", "total_tokens", "prompts"], sort: "-cost", limit: 10),
        ExploreQuery(dataset: "activity", by: ["repo"], measures: ["cost"], sort: "-cost", limit: 10),
        ExploreQuery(dataset: "sessions", by: ["work"], measures: ["cost", "sessions", "working_sec", "waiting_sec", "lifetime_sec", "commits"],
                     wheres: [.init(dim: "work", values: ["(none)"], not: true)], sort: "-cost", limit: 15),
        ExploreQuery(dataset: "activity", by: ["work"], measures: ["cost", "total_tokens", "prompts"],
                     wheres: [.init(dim: "work", values: ["(none)"], not: true)], sort: "-cost", limit: 15),
        ExploreQuery(dataset: "activity", by: ["role"], measures: ["cost", "total_tokens"], wheres: [.init(dim: "role", values: ["(none)", "ordinary"], not: true)], sort: "-cost"),
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            HStack {
                Spacer()
                Button("Export CSV") { Task { await exportCSV() } }.disabled(business == nil)
                Button("Export PDF") { exportPDF() }.disabled(business == nil || business?.isEmpty == true)
            }
            ErrorLine(text: error)
            AnalyticsSections(period: period.rawValue, page: page) {
                if let business {
                    if business.isEmpty {
                        Text("No commissions were started, delivered or paid for between \(business.rangeText). Spend on errands is below.")
                            .font(AppFont.body).foregroundStyle(.secondary)
                    } else {
                        BusinessReportBody(report: business, layout: .costs)
                    }
                }
                agentSpend
                Loader(queries: [Self.queries[0], Self.queries[1]], period: period.rawValue, page: page) { a in
                    HStack(alignment: .top, spacing: AppSpacing.xl) {
                        ReportSection("All spend by errand", note: "The ten costliest errands and commission agents.") { AnswerBars(answer: a[0], measure: "cost", limit: 10) }
                        ReportSection("All spend by project", note: "Errands and commissions together.") { AnswerBars(answer: a[1], measure: "cost", limit: 10) }
                    }
                }
                Loader(queries: [Self.queries[2], Self.queries[3], Self.queries[4]], period: period.rawValue, page: page) { a in
                    let (agents, commissions, roles) = (a[0], a[1], a[2])
                    if !agents.groups.isEmpty || !commissions.groups.isEmpty {
                        HStack(alignment: .top, spacing: AppSpacing.xl) {
                            ReportSection("Spend by commission", note: "Each commission's master, builders and reviewers together.") { AnswerBars(answer: commissions, measure: "cost", limit: 15) }
                            ReportSection("Spend by role", note: "Errands, masters, builders and reviewers.") { AnswerTable(answer: roles, dimLabels: ["role": "Role"]) }
                        }
                        ReportSection("Each commission's agents", note: "Spend, sessions and time of each commission's agents. Waiting is time an agent sat idle until you answered.") {
                            AnswerTable(answer: agents, dimLabels: ["work": "Commission"])
                        }
                    } else if !roles.groups.isEmpty {
                        ReportSection("Spend by role", note: "Errands, masters, builders and reviewers.") { AnswerTable(answer: roles, dimLabels: ["role": "Role"]) }
                    }
                }
            }
        }
    }

    @ViewBuilder private var agentSpend: some View {
        let spend = report.obj("spend")
        ReportSection("Spend by agent", note: "Each agent's estimated spend and tokens in this period, against the budget set for it.") {
            RankedBars(rows: spend.list("tools").map { ($0.str("tool"), Double($0.str("spend")) ?? 0) }, format: { Fmt.dollars($0) })
            DataTable(headers: ["Agent", "Spend", "Tokens", "Budget"],
                      rows: spend.list("tools").map { t in
                          let cap = t.double("spend_budget").map { Fmt.dollars($0) } ?? "none"
                          let tcap = t.int("token_budget").map { Fmt.tokens($0) } ?? "none"
                          return [t.str("tool"), spendText(t.str("spend")), Fmt.tokens(t.int("total_tokens") ?? 0), "\(cap) / \(tcap) tokens"]
                      })
            if !spend.str("note").isEmpty {
                Text(spend.str("note")).font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    private func exportCSV() async {
        do {
            let data = try await model.client.get(AnalyticsPaths.business(period, page: page, csv: true))
            let panel = NSSavePanel()
            panel.nameFieldStringValue = "Report \(BusinessFormat.fileStem(period: period.rawValue, from: business?.from ?? "")).csv"
            panel.allowedContentTypes = [.commaSeparatedText]
            if panel.runModal() == .OK, let url = panel.url { try data.write(to: url) }
        } catch { self.error = errorText(error) }
    }

    private func exportPDF() {
        guard let business else { return }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "Report \(BusinessFormat.fileStem(period: period.rawValue, from: business.from)).pdf"
        panel.allowedContentTypes = [.pdf]
        guard panel.runModal() == .OK, let url = panel.url else { return }
        if !BusinessReportExport.writePDF(business, theme: theme, to: url) { error = "The PDF could not be saved." }
    }
}

// MARK: Agents

/// How the agents worked: tokens, models, how they ran, tools and sessions. The old Tokens, Models, Tools, Agents and
/// Sessions tabs, each figure once.
struct AgentsPanel: View {
    @EnvironmentObject var model: AppModel
    let report: JSON
    let period: String
    let page: Int

    private static let queries = [
        // 0: every activity total the tab shows.
        ExploreQuery(dataset: "activity", measures: ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "thinking_tokens", "total_tokens",
                                                     "cache_hit_rate", "cost_per_prompt", "prompts", "tool_calls", "tool_errors", "tool_denied", "tool_error_rate",
                                                     "lines_added", "lines_removed", "web_searches", "web_fetches", "api_errors", "compactions"]),
        // 1: by model.
        ExploreQuery(dataset: "activity", by: ["model"], measures: ["cost", "total_tokens", "output_tokens", "messages", "output_per_reply", "cache_hit_rate", "thinking_tokens", "active_sec", "agent_sec"],
                     wheres: [.init(dim: "model", values: ["(none)"], not: true)], sort: "-cost"),
        // 2: replies per day by model.
        ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["messages"], wheres: [.init(dim: "model", values: ["(none)"], not: true)]),
        // 3: prompts per day.
        ExploreQuery(dataset: "activity", by: ["day"], measures: ["prompts"]),
        // 4: by agent.
        ExploreQuery(dataset: "activity", by: ["agent"], measures: ["cost", "total_tokens", "agent_sec", "prompts", "tool_calls"], sort: "-cost"),
        // 5-7: effort, entry point, permission mode.
        ExploreQuery(dataset: "activity", by: ["effort"], measures: ["cost", "output_tokens", "messages", "output_per_reply"], wheres: [.init(dim: "effort", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "activity", by: ["entrypoint"], measures: ["messages", "cost"], wheres: [.init(dim: "entrypoint", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "activity", by: ["permission_mode"], measures: ["tool_calls", "tool_denied"]),
        // 8-9: tools.
        ExploreQuery(dataset: "activity", by: ["tool_name"], measures: ["tool_calls", "tool_errors", "tool_denied", "tool_error_rate", "lines_added"],
                     wheres: [.init(dim: "tool_name", values: ["(none)"], not: true)], sort: "-tool_calls", limit: 25),
        ExploreQuery(dataset: "activity", by: ["day", "tool_name"], measures: ["tool_calls"], wheres: [.init(dim: "tool_name", values: ["(none)"], not: true)]),
        // 10: sub-agents.
        ExploreQuery(dataset: "activity", by: ["subagent"], measures: ["tool_calls", "output_tokens", "cost"]),
        // 11-13: sessions.
        ExploreQuery(dataset: "sessions", measures: ["sessions", "avg_lifetime_sec", "working_sec", "waiting_sec", "approval_sec", "waiting_share", "cost_per_session", "fallbacks"]),
        ExploreQuery(dataset: "sessions", by: ["day"], measures: ["sessions"]),
        ExploreQuery(dataset: "sessions", by: ["repo"], measures: ["sessions", "working_sec", "waiting_sec", "approval_sec", "cost", "commits", "prs", "prs_merged"], sort: "-sessions", limit: 15),
    ]

    var body: some View {
        AnalyticsSections(period: period, page: page) {
            // Query 0 is asked by two sections; the window's cache answers the second.
            Loader(queries: pick([0, 3]), period: period, page: page) { a in tokens(totals: a[0], perDay: a[1]) }
            Loader(queries: pick([1, 2]), period: period, page: page) { a in models(byModel: a[0], perDay: a[1]) }
            Loader(queries: pick([4, 5, 6, 7]), period: period, page: page) { a in running(byAgent: a[0], effort: a[1], entry: a[2], mode: a[3]) }
            Loader(queries: pick([0, 8, 9, 10]), period: period, page: page) { a in tools(totals: a[0], byTool: a[1], perDay: a[2], subagents: a[3]) }
            Loader(queries: pick([11, 12, 13]), period: period, page: page) { a in sessions(totals: a[0], perDay: a[1], byRepo: a[2]) }
        }
    }

    private func pick(_ indices: [Int]) -> [ExploreQuery] { indices.map { Self.queries[$0] } }

    private func tokens(totals t: Answer, perDay: Answer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Tokens and prompts").font(AppFont.section)
            ReportGrid {
                ReportFigure(label: "All tokens", value: formatMeasure("tokens", t.total("total_tokens")))
                ReportFigure(label: "Output", value: formatMeasure("tokens", t.total("output_tokens")))
                ReportFigure(label: "Thinking", value: formatMeasure("tokens", t.total("thinking_tokens")))
                ReportFigure(label: "Cache hit rate", value: formatMeasure("pct", t.total("cache_hit_rate")), note: "of input read from cache")
                ReportFigure(label: "Prompts", value: formatMeasure("count", t.total("prompts")))
                ReportFigure(label: "Spend per prompt", value: formatMeasure("usd", t.total("cost_per_prompt")))
            }
            HStack(alignment: .top, spacing: AppSpacing.xl) {
                ReportSection("Token mix") {
                    RankedBars(rows: [("Input", t.total("input_tokens")), ("Output", t.total("output_tokens")),
                                      ("Cache read", t.total("cache_read_tokens")), ("Cache write", t.total("cache_write_tokens"))],
                               format: { formatMeasure("tokens", $0) })
                }
                ReportSection("Prompts per day") { AnswerChart(answer: perDay, measure: "prompts", height: 150) }
            }
        }
    }

    private func models(byModel: Answer, perDay: Answer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ReportSection("Replies per day", note: "Which model did the work.") { AnswerChart(answer: perDay, measure: "messages", height: 180) }
            ReportSection("By model", note: "Spend, tokens, replies and time for each model, costliest first.") { AnswerTable(answer: byModel, dimLabels: ["model": "Model"]) }
        }
    }

    private func running(byAgent: Answer, effort: Answer, entry: Answer, mode: Answer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ReportSection("By agent", note: "Spend, tokens, time, prompts and tool calls for each agent.") { AnswerTable(answer: byAgent, dimLabels: ["agent": "Agent"]) }
            HStack(alignment: .top, spacing: AppSpacing.xl) {
                ReportSection("Effort") { AnswerTable(answer: effort, dimLabels: ["effort": "Effort"]) }
                ReportSection("Entry point", note: "Terminal against SDK and headless runs.") { AnswerTable(answer: entry, dimLabels: ["entrypoint": "Entry point"]) }
            }
            ReportSection("Permission mode") { AnswerTable(answer: mode, dimLabels: ["permission_mode": "Mode"]) }
        }
    }

    private func tools(totals t: Answer, byTool: Answer, perDay: Answer, subagents: Answer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Tools").font(AppFont.section)
            ReportGrid {
                ReportFigure(label: "Tool calls", value: formatMeasure("count", t.total("tool_calls")))
                ReportFigure(label: "Errors", value: formatMeasure("count", t.total("tool_errors")), note: formatMeasure("pct", t.total("tool_error_rate")) + " of calls")
                ReportFigure(label: "Refused", value: formatMeasure("count", t.total("tool_denied")), note: "denied or blocked")
                ReportFigure(label: "Lines agents wrote", value: formatMeasure("count", t.total("lines_added")), note: "\(formatMeasure("count", t.total("lines_removed"))) replaced, by edit tools")
                ReportFigure(label: "Web", value: formatMeasure("count", t.total("web_searches") + t.total("web_fetches")), note: "searches and fetches")
                ReportFigure(label: "API errors", value: formatMeasure("count", t.total("api_errors")), note: "\(formatMeasure("count", t.total("compactions"))) compactions")
            }
            ReportSection("Most used tools") { AnswerBars(answer: byTool, measure: "tool_calls", limit: 15) }
            ReportSection("Tool calls per day", note: "The six busiest tools.") { AnswerChart(answer: topSeries(perDay), measure: "tool_calls", height: 190) }
            ReportSection("Reliability by tool") { AnswerTable(answer: byTool, dimLabels: ["tool_name": "Tool"]) }
            ReportSection("Sub-agents") { AnswerTable(answer: subagents, dimLabels: ["subagent": "Sub-agent"]) }
        }
    }

    private func sessions(totals s: Answer, perDay: Answer, byRepo: Answer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Sessions").font(AppFont.section)
            ReportGrid {
                ReportFigure(label: "Sessions started", value: formatMeasure("count", s.total("sessions")))
                ReportFigure(label: "Average lifetime", value: formatMeasure("sec", s.total("avg_lifetime_sec")))
                ReportFigure(label: "Agents waited on you", value: formatMeasure("sec", s.total("waiting_sec")),
                             note: "\(formatMeasure("pct", s.total("waiting_share"))) of tracked time")
                ReportFigure(label: "Waiting for approval", value: formatMeasure("sec", s.total("approval_sec")))
                ReportFigure(label: "Spend per session", value: formatMeasure("usd", s.total("cost_per_session")))
                ReportFigure(label: "Fallbacks", value: formatMeasure("count", s.total("fallbacks")), note: "moved to another agent")
            }
            ReportSection("Sessions started per day") { AnswerChart(answer: perDay, measure: "sessions", height: 150) }
            ReportSection("Where sessions spend their time", note: "By project. Waiting on you is time an agent sat idle until you answered.") {
                AnswerTable(answer: byRepo, dimLabels: ["repo": "Project"])
            }
            ReportSection("Each session", note: "Agent time and your typed and viewed time, busiest first.") {
                DataTable(headers: ["Session", "Project", "Agent", "Agent time", "Typed", "Viewed"],
                          rows: report.list("sessions").map {
                              [model.session($0.str("session_id"))?.name ?? String($0.str("session_id").prefix(8)),
                               $0.str("repo"), $0.str("tool"), dur($0, "agent_sec"), dur($0, "typed_sec"), dur($0, "viewed_sec")]
                          })
            }
        }
    }

    private func dur(_ row: JSON, _ key: String) -> String { Fmt.duration(row.int(key) ?? 0) }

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

// MARK: Code

/// Commits, pull requests, branches, reviews and issues: the old Workflow (pull requests and commits), Git, Pull requests and
/// Branches tabs, each figure once.
struct CodePanel: View {
    @Environment(\.appTheme) private var theme
    let report: JSON
    let period: String
    let page: Int
    @State private var showDays = SnapshotFixture.openAll

    private static let all = ["commits", "additions", "deletions", "prs_opened", "prs_merged", "prs_closed", "comments", "reviews", "inline_comments", "issues_opened", "issues_closed"]
    private static let queries = [
        // 0-6: git.
        ExploreQuery(dataset: "git", measures: all + ["files", "net_lines", "avg_commit_size"]),
        ExploreQuery(dataset: "git", by: ["day", "kind"], measures: ["events"]),
        ExploreQuery(dataset: "git", by: ["day", "repo"], measures: ["commits", "additions", "deletions"], wheres: [.init(dim: "repo", values: ["(none)"], not: true)]),
        ExploreQuery(dataset: "git", by: ["repo"], measures: all, sort: "-commits", limit: 25),
        ExploreQuery(dataset: "git", by: ["repo", "day"], measures: all, limit: 400),
        ExploreQuery(dataset: "git", by: ["kind"], measures: ["events"], sort: "-events"),
        ExploreQuery(dataset: "git", by: ["author"], measures: ["commits", "additions", "deletions", "prs_opened", "comments", "reviews"],
                     wheres: [.init(dim: "author", values: ["(none)"], not: true)], sort: "-commits", limit: 15),
        // 7-8: pull requests of Guild sessions.
        ExploreQuery(dataset: "prs", measures: ["prs", "merged", "merge_rate", "avg_time_to_merge_sec", "avg_size", "comments", "ci_failing", "failing_checks"]),
        ExploreQuery(dataset: "prs", by: ["state"], measures: ["prs", "avg_time_to_merge_sec", "avg_size", "comments"]),
        // 9: to-dos.
        ExploreQuery(dataset: "todos", by: ["state"], measures: ["todos", "avg_cycle_sec"]),
    ]

    var body: some View {
        AnalyticsSections(period: period, page: page) {
            Loader(queries: [Self.queries[0], Self.queries[7]], period: period, page: page) { a in figures(git: a[0], prs: a[1]) }
            Loader(queries: [Self.queries[1]], period: period, page: page) { a in
                ReportSection("Git activity per day", note: "Commits, pull request steps, comments and issues.") { AnswerChart(answer: a[0], measure: "events", height: 170) }
            }
            Loader(queries: [Self.queries[2]], period: period, page: page) { a in
                ReportSection("Commits per day, by project") { AnswerChart(answer: a[0], measure: "commits", height: 170) }
            }
            ReportSection("Pull requests", note: "Each pull request of the period, with the time you and the agents spent on it.") { pullRequestTable() }
            Loader(queries: [Self.queries[8], Self.queries[9]], period: period, page: page) { a in
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    ReportSection("Pull requests by state") { AnswerTable(answer: a[0], dimLabels: ["state": "State"]) }
                    ReportSection("To-dos by state") { AnswerTable(answer: a[1], dimLabels: ["state": "State"]) }
                }
            }
            if report["branches"] is [Any] {
                ReportSection("Branches", note: "Time on each branch.") {
                    DataTable(headers: ["Project", "Branch", "Typed", "Viewed", "Agents"],
                              rows: report.list("branches").map { [$0.str("repo"), $0.str("branch"), dur($0, "typed_sec"), dur($0, "viewed_sec"), dur($0, "agent_sec")] })
                }
            }
            Loader(queries: [Self.queries[3], Self.queries[4]], period: period, page: page) { a in
                ReportSection("By project") {
                    AnswerTable(answer: a[0], dimLabels: ["repo": "Project"])
                    DisclosureGroup("Every number for every project on every day", isExpanded: $showDays) {
                        AnswerTable(answer: a[1], dimLabels: ["repo": "Project", "day": "Day"])
                    }
                }
            }
            Loader(queries: [Self.queries[5], Self.queries[6]], period: period, page: page) { a in
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    ReportSection("By kind of event") { AnswerTable(answer: a[0], dimLabels: ["kind": "Kind"]) }
                    ReportSection("By author") { AnswerTable(answer: a[1], dimLabels: ["author": "Author"]) }
                }
            }
            Text("Commits and pull requests are the ones recorded against your errands and commissions. Issues are the ones synced into to-dos, counted as opened when they first synced.")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
    }

    private func figures(git t: Answer, prs p: Answer) -> some View {
        ReportGrid {
            ReportFigure(label: "Commits", value: formatMeasure("count", t.total("commits")),
                         note: "\(formatMeasure("count", t.total("net_lines"))) net lines, \(formatMeasure("count", t.total("files"))) files")
            ReportFigure(label: "Lines changed", value: formatMeasure("count", t.total("additions") + t.total("deletions")),
                         note: "+\(formatMeasure("count", t.total("additions"))) / -\(formatMeasure("count", t.total("deletions"))), from git")
            ReportFigure(label: "Pull requests opened", value: formatMeasure("count", t.total("prs_opened")),
                         note: "\(formatMeasure("count", p.total("prs"))) from errands and commissions")
            ReportFigure(label: "Pull requests merged", value: formatMeasure("count", t.total("prs_merged")),
                         note: "\(formatMeasure("count", t.total("prs_closed"))) closed unmerged")
            ReportFigure(label: "Merge rate", value: formatMeasure("pct", p.total("merge_rate")), note: "of pull requests from errands and commissions")
            ReportFigure(label: "Time to merge", value: formatMeasure("sec", p.total("avg_time_to_merge_sec")), note: "average")
            ReportFigure(label: "Pull request size", value: formatMeasure("count", p.total("avg_size")), note: "lines changed, average")
            ReportFigure(label: "CI failures", value: formatMeasure("count", p.total("ci_failing")), note: "\(formatMeasure("count", p.total("failing_checks"))) failing checks")
            ReportFigure(label: "Reviews", value: formatMeasure("count", t.total("reviews")))
            ReportFigure(label: "Comments", value: formatMeasure("count", t.total("comments")),
                         note: "\(formatMeasure("count", t.total("inline_comments"))) inline, \(formatMeasure("count", p.total("comments"))) on agents' PRs")
            ReportFigure(label: "Issues opened", value: formatMeasure("count", t.total("issues_opened")))
            ReportFigure(label: "Issues closed", value: formatMeasure("count", t.total("issues_closed")))
        }
    }

    private func dur(_ row: JSON, _ key: String) -> String { Fmt.duration(row.int(key) ?? 0) }

    /// One row per pull request. The number links to GitHub when the daemon has the URL. Fields an older daemon does not send
    /// read as "-".
    private func pullRequestTable() -> some View {
        let prs = report.list("pull_requests")
        let stateOf: (JSON) -> (String, Tone) = { p in
            (pullRequestState(p.str("state"), draft: p.bool("draft")), pullRequestStateTone(p.str("state"), draft: p.bool("draft")))
        }
        return DataTable(
            headers: ["Pull request", "Project", "State", "Changes", "Review", "CI", "Typed", "Viewed", "Agents"],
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
