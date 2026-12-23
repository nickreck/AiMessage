import AgentKit
import SwiftUI

/// Memory, as the Mac's: what hooks recalled for the agents, what the agents looked up themselves, and what they saved.
struct AnalyticsMemoryTab: View {
    let model: AnalyticsModel
    private typealias Q = AnalyticsQuestions.Memory

    var body: some View {
        VStack(alignment: .leading, spacing: 24) {
            Asked(model: model, asks: [.question(Q.totals)]) {
                if let t = model.answer(Q.totals) { figures(t) }
            }
            Asked(model: model, asks: [.question(Q.perDay)]) {
                ReportCardSection("Memory use per day", note: "Hook recall against lookups the agent made itself") {
                    if let a = model.answer(Q.perDay) { AnswerChart(answer: a, measure: "events") }
                }
            }
            Asked(model: model, asks: [.question(Q.byProject), .question(Q.bySession)]) {
                if let projects = model.answer(Q.byProject), let sessions = model.answer(Q.bySession) {
                    ReportCardSection("By project") { AnswerRows(answer: projects, dimLabels: ["repo": "Project"]) }
                    ReportCardSection("By session") { AnswerRows(answer: sessions, dimLabels: ["session": "Session"]) }
                }
            }
            Asked(model: model, asks: [.question(Q.searches)]) {
                ReportCardSection("What agents searched for") {
                    if let a = model.answer(Q.searches) { AnswerRows(answer: a, dimLabels: ["query": "Query"]) }
                }
            }
            Asked(model: model, asks: [.question(Q.emptyRecalls)]) {
                ReportCardSection("Prompts that recalled nothing", note: "Gaps worth recording") {
                    if let a = model.answer(Q.emptyRecalls) { AnswerRows(answer: a, dimLabels: ["query": "Prompt"]) }
                }
            }
            NoteLines(notes: model.notes)
        }
    }

    private func figures(_ t: ExploreAnswer) -> some View {
        let count = { AnalyticsFormat.measure("count", t.total($0)) }
        return TileGrid {
            FigureTile(label: "Recalled by hook", value: count("recalls"), note: "\(AnalyticsFormat.measure("tokens", t.total("injected_tokens"))) handed to agents")
            FigureTile(label: "Agent searches", value: count("searches"),
                       note: t.total("searches") == 0 ? "agents relied on hook recall only" : "agents looked things up themselves")
            FigureTile(label: "Saved", value: count("records"), note: "\(count("saves_per_lookup")) per agent search")
            FigureTile(label: "Found something", value: AnalyticsFormat.measure("pct", t.total("hit_rate")), note: "\(count("empty")) found nothing")
            FigureTile(label: "Items per lookup", value: count("avg_hits"), note: "average")
            FigureTile(label: "Graph explored", value: count("explores"))
        }
    }
}
