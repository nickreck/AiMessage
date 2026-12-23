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

    private typealias Q = AnalyticsQuestions.Costs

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
                Loader(queries: [Q.byErrand, Q.byProject], period: period.rawValue, page: page) { a in
                    HStack(alignment: .top, spacing: AppSpacing.xl) {
                        ReportSection("All spend by errand", note: "The ten costliest errands and commission agents.") { AnswerBars(answer: a[0], measure: "cost", limit: 10) }
                        ReportSection("All spend by project", note: "Errands and commissions together.") { AnswerBars(answer: a[1], measure: "cost", limit: 10) }
                    }
                }
                Loader(queries: [Q.commissionAgents, Q.byCommission, Q.byRole], period: period.rawValue, page: page) { a in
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

    private typealias Q = AnalyticsQuestions.Agents

    var body: some View {
        AnalyticsSections(period: period, page: page) {
            // The totals are asked by two sections; the window's cache answers the second.
            Loader(queries: [Q.totals, Q.promptsPerDay], period: period, page: page) { a in tokens(totals: a[0], perDay: a[1]) }
            Loader(queries: [Q.byModel, Q.repliesPerDay], period: period, page: page) { a in models(byModel: a[0], perDay: a[1]) }
            Loader(queries: [Q.byAgent, Q.effort, Q.entryPoint, Q.permissionMode], period: period, page: page) { a in running(byAgent: a[0], effort: a[1], entry: a[2], mode: a[3]) }
            Loader(queries: [Q.totals, Q.byTool, Q.toolsPerDay, Q.subagents], period: period, page: page) { a in tools(totals: a[0], byTool: a[1], perDay: a[2], subagents: a[3]) }
            Loader(queries: [Q.sessions, Q.sessionsPerDay, Q.sessionsByRepo], period: period, page: page) { a in sessions(totals: a[0], perDay: a[1], byRepo: a[2]) }
        }
    }

    private func tokens(totals t: ExploreAnswer, perDay: ExploreAnswer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Tokens and prompts").font(AppFont.section)
            ReportGrid {
                ReportFigure(label: "All tokens", value: AnalyticsFormat.measure("tokens", t.total("total_tokens")))
                ReportFigure(label: "Output", value: AnalyticsFormat.measure("tokens", t.total("output_tokens")))
                ReportFigure(label: "Thinking", value: AnalyticsFormat.measure("tokens", t.total("thinking_tokens")))
                ReportFigure(label: "Cache hit rate", value: AnalyticsFormat.measure("pct", t.total("cache_hit_rate")), note: "of input read from cache")
                ReportFigure(label: "Prompts", value: AnalyticsFormat.measure("count", t.total("prompts")))
                ReportFigure(label: "Spend per prompt", value: AnalyticsFormat.measure("usd", t.total("cost_per_prompt")))
            }
            HStack(alignment: .top, spacing: AppSpacing.xl) {
                ReportSection("Token mix") {
                    RankedBars(rows: [("Input", t.total("input_tokens")), ("Output", t.total("output_tokens")),
                                      ("Cache read", t.total("cache_read_tokens")), ("Cache write", t.total("cache_write_tokens"))],
                               format: { AnalyticsFormat.measure("tokens", $0) })
                }
                ReportSection("Prompts per day") { AnswerChart(answer: perDay, measure: "prompts", height: 150) }
            }
        }
    }

    private func models(byModel: ExploreAnswer, perDay: ExploreAnswer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ReportSection("Replies per day", note: "Which model did the work.") { AnswerChart(answer: perDay, measure: "messages", height: 180) }
            ReportSection("By model", note: "Spend, tokens, replies and time for each model, costliest first.") { AnswerTable(answer: byModel, dimLabels: ["model": "Model"]) }
        }
    }

    private func running(byAgent: ExploreAnswer, effort: ExploreAnswer, entry: ExploreAnswer, mode: ExploreAnswer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            ReportSection("By agent", note: "Spend, tokens, time, prompts and tool calls for each agent.") { AnswerTable(answer: byAgent, dimLabels: ["agent": "Agent"]) }
            HStack(alignment: .top, spacing: AppSpacing.xl) {
                ReportSection("Effort") { AnswerTable(answer: effort, dimLabels: ["effort": "Effort"]) }
                ReportSection("Entry point", note: "Terminal against SDK and headless runs.") { AnswerTable(answer: entry, dimLabels: ["entrypoint": "Entry point"]) }
            }
            ReportSection("Permission mode") { AnswerTable(answer: mode, dimLabels: ["permission_mode": "Mode"]) }
        }
    }

    private func tools(totals t: ExploreAnswer, byTool: ExploreAnswer, perDay: ExploreAnswer, subagents: ExploreAnswer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Tools").font(AppFont.section)
            ReportGrid {
                ReportFigure(label: "Tool calls", value: AnalyticsFormat.measure("count", t.total("tool_calls")))
                ReportFigure(label: "Errors", value: AnalyticsFormat.measure("count", t.total("tool_errors")), note: AnalyticsFormat.measure("pct", t.total("tool_error_rate")) + " of calls")
                ReportFigure(label: "Refused", value: AnalyticsFormat.measure("count", t.total("tool_denied")), note: "denied or blocked")
                ReportFigure(label: "Lines agents wrote", value: AnalyticsFormat.measure("count", t.total("lines_added")), note: "\(AnalyticsFormat.measure("count", t.total("lines_removed"))) replaced, by edit tools")
                ReportFigure(label: "Web", value: AnalyticsFormat.measure("count", t.total("web_searches") + t.total("web_fetches")), note: "searches and fetches")
                ReportFigure(label: "API errors", value: AnalyticsFormat.measure("count", t.total("api_errors")), note: "\(AnalyticsFormat.measure("count", t.total("compactions"))) compactions")
            }
            ReportSection("Most used tools") { AnswerBars(answer: byTool, measure: "tool_calls", limit: 15) }
            ReportSection("Tool calls per day", note: "The six busiest tools.") { AnswerChart(answer: perDay.topSeries("tool_name", measure: "tool_calls", count: 6), measure: "tool_calls", height: 190) }
            ReportSection("Reliability by tool") { AnswerTable(answer: byTool, dimLabels: ["tool_name": "Tool"]) }
            ReportSection("Sub-agents") { AnswerTable(answer: subagents, dimLabels: ["subagent": "Sub-agent"]) }
        }
    }

    private func sessions(totals s: ExploreAnswer, perDay: ExploreAnswer, byRepo: ExploreAnswer) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Sessions").font(AppFont.section)
            ReportGrid {
                ReportFigure(label: "Sessions started", value: AnalyticsFormat.measure("count", s.total("sessions")))
                ReportFigure(label: "Average lifetime", value: AnalyticsFormat.measure("sec", s.total("avg_lifetime_sec")))
                ReportFigure(label: "Agents waited on you", value: AnalyticsFormat.measure("sec", s.total("waiting_sec")),
                             note: "\(AnalyticsFormat.measure("pct", s.total("waiting_share"))) of tracked time")
                ReportFigure(label: "Waiting for approval", value: AnalyticsFormat.measure("sec", s.total("approval_sec")))
                ReportFigure(label: "Spend per session", value: AnalyticsFormat.measure("usd", s.total("cost_per_session")))
                ReportFigure(label: "Fallbacks", value: AnalyticsFormat.measure("count", s.total("fallbacks")), note: "moved to another agent")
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

    private typealias Q = AnalyticsQuestions.Code

    var body: some View {
        AnalyticsSections(period: period, page: page) {
            Loader(queries: [Q.git, Q.prs], period: period, page: page) { a in figures(git: a[0], prs: a[1]) }
            Loader(queries: [Q.gitPerDay], period: period, page: page) { a in
                ReportSection("Git activity per day", note: "Commits, pull request steps, comments and issues.") { AnswerChart(answer: a[0], measure: "events", height: 170) }
            }
            Loader(queries: [Q.commitsPerDay], period: period, page: page) { a in
                ReportSection("Commits per day, by project") { AnswerChart(answer: a[0], measure: "commits", height: 170) }
            }
            ReportSection("Pull requests", note: "Each pull request of the period, with the time you and the agents spent on it.") { pullRequestTable() }
            Loader(queries: [Q.prsByState, Q.todosByState], period: period, page: page) { a in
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
            Loader(queries: [Q.byProject, Q.byProjectAndDay], period: period, page: page) { a in
                ReportSection("By project") {
                    AnswerTable(answer: a[0], dimLabels: ["repo": "Project"])
                    DisclosureGroup("Every number for every project on every day", isExpanded: $showDays) {
                        AnswerTable(answer: a[1], dimLabels: ["repo": "Project", "day": "Day"])
                    }
                }
            }
            Loader(queries: [Q.byKind, Q.byAuthor], period: period, page: page) { a in
                HStack(alignment: .top, spacing: AppSpacing.xl) {
                    ReportSection("By kind of event") { AnswerTable(answer: a[0], dimLabels: ["kind": "Kind"]) }
                    ReportSection("By author") { AnswerTable(answer: a[1], dimLabels: ["author": "Author"]) }
                }
            }
            Text("Commits and pull requests are the ones recorded against your errands and commissions. Issues are the ones synced into to-dos, counted as opened when they first synced.")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
    }

    private func figures(git t: ExploreAnswer, prs p: ExploreAnswer) -> some View {
        ReportGrid {
            ReportFigure(label: "Commits", value: AnalyticsFormat.measure("count", t.total("commits")),
                         note: "\(AnalyticsFormat.measure("count", t.total("net_lines"))) net lines, \(AnalyticsFormat.measure("count", t.total("files"))) files")
            ReportFigure(label: "Lines changed", value: AnalyticsFormat.measure("count", t.total("additions") + t.total("deletions")),
                         note: "+\(AnalyticsFormat.measure("count", t.total("additions"))) / -\(AnalyticsFormat.measure("count", t.total("deletions"))), from git")
            ReportFigure(label: "Pull requests opened", value: AnalyticsFormat.measure("count", t.total("prs_opened")),
                         note: "\(AnalyticsFormat.measure("count", p.total("prs"))) from errands and commissions")
            ReportFigure(label: "Pull requests merged", value: AnalyticsFormat.measure("count", t.total("prs_merged")),
                         note: "\(AnalyticsFormat.measure("count", t.total("prs_closed"))) closed unmerged")
            ReportFigure(label: "Merge rate", value: AnalyticsFormat.measure("pct", p.total("merge_rate")), note: "of pull requests from errands and commissions")
            ReportFigure(label: "Time to merge", value: AnalyticsFormat.measure("sec", p.total("avg_time_to_merge_sec")), note: "average")
            ReportFigure(label: "Pull request size", value: AnalyticsFormat.measure("count", p.total("avg_size")), note: "lines changed, average")
            ReportFigure(label: "CI failures", value: AnalyticsFormat.measure("count", p.total("ci_failing")), note: "\(AnalyticsFormat.measure("count", p.total("failing_checks"))) failing checks")
            ReportFigure(label: "Reviews", value: AnalyticsFormat.measure("count", t.total("reviews")))
            ReportFigure(label: "Comments", value: AnalyticsFormat.measure("count", t.total("comments")),
                         note: "\(AnalyticsFormat.measure("count", t.total("inline_comments"))) inline, \(AnalyticsFormat.measure("count", p.total("comments"))) on agents' PRs")
            ReportFigure(label: "Issues opened", value: AnalyticsFormat.measure("count", t.total("issues_opened")))
            ReportFigure(label: "Issues closed", value: AnalyticsFormat.measure("count", t.total("issues_closed")))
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
