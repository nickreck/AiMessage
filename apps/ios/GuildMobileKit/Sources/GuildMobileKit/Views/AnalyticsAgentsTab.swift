import AgentKit
import SwiftUI

/// Agents, as the Mac's: tokens and prompts, models, how the agents ran, tools and sessions.
struct AnalyticsAgentsTab: View {
    let model: AnalyticsModel
    private typealias Q = AnalyticsQuestions.Agents

    var body: some View {
        VStack(alignment: .leading, spacing: 24) {
            Asked(model: model, asks: [.question(Q.totals), .question(Q.promptsPerDay)]) {
                if let t = model.answer(Q.totals), let perDay = model.answer(Q.promptsPerDay) { tokens(t, perDay: perDay) }
            }
            Asked(model: model, asks: [.question(Q.byModel), .question(Q.repliesPerDay)]) {
                if let byModel = model.answer(Q.byModel), let perDay = model.answer(Q.repliesPerDay) {
                    ReportCardSection("Replies per day", note: "Which model did the work.") { AnswerChart(answer: perDay, measure: "messages", height: 180) }
                    ReportCardSection("By model", note: "Spend, tokens, replies and time for each model, costliest first.") { AnswerRows(answer: byModel, dimLabels: ["model": "Model"]) }
                }
            }
            Asked(model: model, asks: [.question(Q.byAgent), .question(Q.effort), .question(Q.entryPoint), .question(Q.permissionMode)]) {
                if let byAgent = model.answer(Q.byAgent), let effort = model.answer(Q.effort), let entry = model.answer(Q.entryPoint),
                   let mode = model.answer(Q.permissionMode) {
                    ReportCardSection("By agent", note: "Spend, tokens, time, prompts and tool calls for each agent.") { AnswerRows(answer: byAgent, dimLabels: ["agent": "Agent"]) }
                    ReportCardSection("Effort") { AnswerRows(answer: effort, dimLabels: ["effort": "Effort"]) }
                    ReportCardSection("Entry point", note: "Terminal against SDK and headless runs.") { AnswerRows(answer: entry, dimLabels: ["entrypoint": "Entry point"]) }
                    ReportCardSection("Permission mode") { AnswerRows(answer: mode, dimLabels: ["permission_mode": "Mode"]) }
                }
            }
            Asked(model: model, asks: [.question(Q.totals), .question(Q.byTool), .question(Q.toolsPerDay), .question(Q.subagents)]) {
                if let t = model.answer(Q.totals), let byTool = model.answer(Q.byTool), let perDay = model.answer(Q.toolsPerDay),
                   let subagents = model.answer(Q.subagents) {
                    tools(t, byTool: byTool, perDay: perDay, subagents: subagents)
                }
            }
            Asked(model: model, asks: [.question(Q.sessions), .question(Q.sessionsPerDay), .question(Q.sessionsByRepo), .report(.overview)]) {
                if let s = model.answer(Q.sessions), let perDay = model.answer(Q.sessionsPerDay), let byRepo = model.answer(Q.sessionsByRepo) {
                    sessions(s, perDay: perDay, byRepo: byRepo)
                }
            }
            NoteLines(notes: model.notes)
        }
    }

    private func tokens(_ t: ExploreAnswer, perDay: ExploreAnswer) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Tokens and prompts").font(.headline)
            TileGrid {
                FigureTile(label: "All tokens", value: AnalyticsFormat.measure("tokens", t.total("total_tokens")))
                FigureTile(label: "Output", value: AnalyticsFormat.measure("tokens", t.total("output_tokens")))
                FigureTile(label: "Thinking", value: AnalyticsFormat.measure("tokens", t.total("thinking_tokens")))
                FigureTile(label: "Cache hit rate", value: AnalyticsFormat.measure("pct", t.total("cache_hit_rate")), note: "of input read from cache")
                FigureTile(label: "Prompts", value: AnalyticsFormat.measure("count", t.total("prompts")))
                FigureTile(label: "Spend per prompt", value: AnalyticsFormat.measure("usd", t.total("cost_per_prompt")))
            }
            ReportCardSection("Token mix") {
                RankedBars(rows: [("Input", t.total("input_tokens")), ("Output", t.total("output_tokens")),
                                  ("Cache read", t.total("cache_read_tokens")), ("Cache write", t.total("cache_write_tokens"))],
                           format: { AnalyticsFormat.measure("tokens", $0) })
            }
            ReportCardSection("Prompts per day") { AnswerChart(answer: perDay, measure: "prompts", height: 150) }
        }
    }

    private func tools(_ t: ExploreAnswer, byTool: ExploreAnswer, perDay: ExploreAnswer, subagents: ExploreAnswer) -> some View {
        let count = { AnalyticsFormat.measure("count", t.total($0)) }
        return VStack(alignment: .leading, spacing: 12) {
            Text("Tools").font(.headline)
            TileGrid {
                FigureTile(label: "Tool calls", value: count("tool_calls"))
                FigureTile(label: "Errors", value: count("tool_errors"), note: AnalyticsFormat.measure("pct", t.total("tool_error_rate")) + " of calls")
                FigureTile(label: "Refused", value: count("tool_denied"), note: "denied or blocked")
                FigureTile(label: "Lines agents wrote", value: count("lines_added"), note: "\(count("lines_removed")) replaced, by edit tools")
                FigureTile(label: "Web", value: AnalyticsFormat.measure("count", t.total("web_searches") + t.total("web_fetches")), note: "searches and fetches")
                FigureTile(label: "API errors", value: count("api_errors"), note: "\(count("compactions")) compactions")
            }
            ReportCardSection("Most used tools") { AnswerBars(answer: byTool, measure: "tool_calls", limit: 15) }
            ReportCardSection("Tool calls per day", note: "The six busiest tools.") {
                AnswerChart(answer: perDay.topSeries("tool_name", measure: "tool_calls", count: 6), measure: "tool_calls", height: 190)
            }
            ReportCardSection("Reliability by tool") { AnswerRows(answer: byTool, dimLabels: ["tool_name": "Tool"]) }
            ReportCardSection("Sub-agents") { AnswerRows(answer: subagents, dimLabels: ["subagent": "Sub-agent"]) }
        }
    }

    private func sessions(_ s: ExploreAnswer, perDay: ExploreAnswer, byRepo: ExploreAnswer) -> some View {
        let measure = { (unit: String, key: String) in AnalyticsFormat.measure(unit, s.total(key)) }
        return VStack(alignment: .leading, spacing: 12) {
            Text("Sessions").font(.headline)
            TileGrid {
                FigureTile(label: "Sessions started", value: measure("count", "sessions"))
                FigureTile(label: "Average lifetime", value: measure("sec", "avg_lifetime_sec"))
                FigureTile(label: "Agents waited on you", value: measure("sec", "waiting_sec"), note: "\(measure("pct", "waiting_share")) of tracked time")
                FigureTile(label: "Waiting for approval", value: measure("sec", "approval_sec"))
                FigureTile(label: "Spend per session", value: measure("usd", "cost_per_session"))
                FigureTile(label: "Fallbacks", value: measure("count", "fallbacks"), note: "moved to another agent")
            }
            ReportCardSection("Sessions started per day") { AnswerChart(answer: perDay, measure: "sessions", height: 150) }
            ReportCardSection("Where sessions spend their time", note: "By project. Waiting on you is time an agent sat idle until you answered.") {
                AnswerRows(answer: byRepo, dimLabels: ["repo": "Project"])
            }
            ReportCardSection("Each session", note: "Agent time and your typed and viewed time, busiest first.") {
                RowList(headers: ["Session", "Project", "Agent", "Agent time", "Typed", "Viewed"], rows: model.hours.list("sessions").map {
                    [model.sessionName($0.str("session_id")), $0.str("repo"), $0.str("tool"),
                     $0.seconds("agent_sec"), $0.seconds("typed_sec"), $0.seconds("viewed_sec")]
                })
            }
        }
    }
}
