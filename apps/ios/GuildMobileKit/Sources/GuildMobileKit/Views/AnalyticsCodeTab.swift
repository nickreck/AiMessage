import AgentKit
import SwiftUI

/// Code, as the Mac's: commits, pull requests, branches, reviews, issues and to-dos.
struct AnalyticsCodeTab: View {
    let model: AnalyticsModel
    @State private var showDays = false
    private typealias Q = AnalyticsQuestions.Code

    var body: some View {
        VStack(alignment: .leading, spacing: 24) {
            Asked(model: model, asks: [.question(Q.git), .question(Q.prs)]) {
                if let git = model.answer(Q.git), let prs = model.answer(Q.prs) { figures(git, prs: prs) }
            }
            Asked(model: model, asks: [.question(Q.gitPerDay)]) {
                ReportCardSection("Git activity per day", note: "Commits, pull request steps, comments and issues.") {
                    if let a = model.answer(Q.gitPerDay) { AnswerChart(answer: a, measure: "events") }
                }
            }
            Asked(model: model, asks: [.question(Q.commitsPerDay)]) {
                ReportCardSection("Commits per day, by project") {
                    if let a = model.answer(Q.commitsPerDay) { AnswerChart(answer: a, measure: "commits") }
                }
            }
            Asked(model: model, asks: [.report(.overview)]) {
                ReportCardSection("Pull requests", note: "Each pull request of the period, with the time you and the agents spent on it.") {
                    PullRequestRows(prs: model.hours.list("pull_requests"))
                }
            }
            Asked(model: model, asks: [.question(Q.prsByState), .question(Q.todosByState)]) {
                if let prs = model.answer(Q.prsByState), let todos = model.answer(Q.todosByState) {
                    ReportCardSection("Pull requests by state") { AnswerRows(answer: prs, dimLabels: ["state": "State"]) }
                    ReportCardSection("To-dos by state") { AnswerRows(answer: todos, dimLabels: ["state": "State"]) }
                }
            }
            if model.hours["branches"] is [Any] {
                ReportCardSection("Branches", note: "Time on each branch.") {
                    RowList(headers: ["Project", "Branch", "Typed", "Viewed", "Agents"], rows: model.hours.list("branches").map {
                        [$0.str("repo"), $0.str("branch"), $0.seconds("typed_sec"), $0.seconds("viewed_sec"), $0.seconds("agent_sec")]
                    }, keyColumns: 2)
                }
            }
            Asked(model: model, asks: [.question(Q.byProject), .question(Q.byProjectAndDay)]) {
                if let projects = model.answer(Q.byProject), let days = model.answer(Q.byProjectAndDay) {
                    ReportCardSection("By project") {
                        AnswerRows(answer: projects, dimLabels: ["repo": "Project"])
                        DisclosureGroup("Every number for every project on every day", isExpanded: $showDays) {
                            AnswerRows(answer: days, dimLabels: ["repo": "Project", "day": "Day"])
                        }
                    }
                }
            }
            Asked(model: model, asks: [.question(Q.byKind), .question(Q.byAuthor)]) {
                if let kinds = model.answer(Q.byKind), let authors = model.answer(Q.byAuthor) {
                    ReportCardSection("By kind of event") { AnswerRows(answer: kinds, dimLabels: ["kind": "Kind"]) }
                    ReportCardSection("By author") { AnswerRows(answer: authors, dimLabels: ["author": "Author"]) }
                }
            }
            Text("Commits and pull requests are the ones recorded against your errands and commissions. Issues are the ones synced into to-dos, counted as opened when they first synced.")
                .font(.caption).foregroundStyle(.secondary)
            NoteLines(notes: model.notes)
        }
    }

    private func figures(_ t: ExploreAnswer, prs p: ExploreAnswer) -> some View {
        let git = { AnalyticsFormat.measure("count", t.total($0)) }
        let pr = { (unit: String, key: String) in AnalyticsFormat.measure(unit, p.total(key)) }
        return TileGrid {
            FigureTile(label: "Commits", value: git("commits"), note: "\(git("net_lines")) net lines, \(git("files")) files")
            FigureTile(label: "Lines changed", value: AnalyticsFormat.measure("count", t.total("additions") + t.total("deletions")),
                       note: "+\(git("additions")) / -\(git("deletions")), from git")
            FigureTile(label: "Pull requests opened", value: git("prs_opened"), note: "\(pr("count", "prs")) from errands and commissions")
            FigureTile(label: "Pull requests merged", value: git("prs_merged"), note: "\(git("prs_closed")) closed unmerged")
            FigureTile(label: "Merge rate", value: pr("pct", "merge_rate"), note: "of pull requests from errands and commissions")
            FigureTile(label: "Time to merge", value: pr("sec", "avg_time_to_merge_sec"), note: "average")
            FigureTile(label: "Pull request size", value: pr("count", "avg_size"), note: "lines changed, average")
            FigureTile(label: "CI failures", value: pr("count", "ci_failing"), note: "\(pr("count", "failing_checks")) failing checks")
            FigureTile(label: "Reviews", value: git("reviews"))
            FigureTile(label: "Comments", value: git("comments"), note: "\(git("inline_comments")) inline, \(pr("count", "comments")) on agents' PRs")
            FigureTile(label: "Issues opened", value: git("issues_opened"))
            FigureTile(label: "Issues closed", value: git("issues_closed"))
        }
    }
}

/// One row per pull request: its number and title (opening GitHub when the Mac has the address), project, state, changes,
/// review and checks, then the time you and the agents spent on it.
private struct PullRequestRows: View {
    let prs: [JSON]

    var body: some View {
        if prs.isEmpty {
            NothingRecorded()
        } else {
            ForEach(prs.indices, id: \.self) { i in
                if i > 0 { Divider() }
                row(prs[i])
            }
        }
    }

    private func row(_ p: JSON) -> some View {
        let draft = p.bool("draft")
        let title = "#" + p.str("number") + (p.str("title").isEmpty ? "" : " " + p.str("title"))
        return VStack(alignment: .leading, spacing: 2) {
            if let url = URL(string: p.str("url")), !p.str("url").isEmpty {
                Link(title, destination: url).font(.subheadline).lineLimit(2)
            } else {
                Text(title).font(.subheadline).lineLimit(2)
            }
            HStack(spacing: 6) {
                Text(p.str("repo")).foregroundStyle(.secondary)
                Text(pullRequestState(p.str("state"), draft: draft)).foregroundStyle(Color(tone: pullRequestStateTone(p.str("state"), draft: draft)))
                Text(pullRequestCI(p.str("ci"))).foregroundStyle(ciColor(p.str("ci")))
            }
            .font(.caption)
            Text([pullRequestChanges(additions: Int(p.int("additions") ?? 0), deletions: Int(p.int("deletions") ?? 0), files: Int(p.int("changed_files") ?? 0)),
                  pullRequestReview(p.str("review")),
                  "Typed \(p.seconds("typed_sec"))", "Viewed \(p.seconds("viewed_sec"))", "Agents \(p.seconds("agent_sec"))"]
                .filter { !$0.isEmpty }.joined(separator: "  ·  "))
                .font(.caption).foregroundStyle(.secondary).monospacedDigit()
        }
        .padding(.vertical, 6)
    }

    private func ciColor(_ ci: String) -> Color {
        switch ci.lowercased() {
        case "passing": return .green
        case "failing": return .red
        case "pending": return .orange
        default: return .secondary
        }
    }
}
