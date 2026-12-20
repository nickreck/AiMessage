import AgentKit
import SwiftUI

/// One pull request. Row one: number, title and state. Row two: review and change size. Checks and
/// comments stay behind disclosure so the collapsed row remains compact.
struct PRRow: View {
    @EnvironmentObject var model: AppModel
    let pr: JSON
    /// The commission's page shows the number as a link, the labels, and the checks and comments already open.
    let detailed: Bool
    @State private var checksOpen: Bool
    @State private var commentsOpen: Bool

    init(pr: JSON, detailed: Bool = false) {
        self.pr = pr
        self.detailed = detailed
        _checksOpen = State(initialValue: detailed)
        _commentsOpen = State(initialValue: detailed)
    }

    private var checks: [JSON] { pr.list("checks") }
    private var comments: [JSON] { pr.list("comments") }

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                numberView
                titleView
                    .frame(maxWidth: .infinity, alignment: .leading)
                TonePill(text: stateWords, tone: stateTone)
                if let ci = ciWords { TonePill(text: ci.0, tone: ci.1) }
            }
            let detail = detailLine
            if !detail.isEmpty {
                Text(detail)
                    .font(AppFont.meta)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            if detailed, !pr.strings("labels").isEmpty { labelRow }
            if !checks.isEmpty {
                DisclosureGroup("\(checks.count) check\(checks.count == 1 ? "" : "s")", isExpanded: $checksOpen) {
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        ForEach(sortedChecks.indices, id: \.self) { i in checkRow(sortedChecks[i]) }
                    }
                    .padding(.top, AppSpacing.xs)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .font(AppFont.body)
            }
            if !comments.isEmpty {
                DisclosureGroup("\(comments.count) comment\(comments.count == 1 ? "" : "s")", isExpanded: $commentsOpen) {
                    VStack(alignment: .leading, spacing: AppSpacing.md) {
                        ForEach(comments.indices, id: \.self) { i in commentRow(comments[i]) }
                    }
                    .padding(.top, AppSpacing.xs)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .font(AppFont.body)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private var numberView: some View {
        let number = Text("#\(pr.int("number") ?? 0)").font(AppFont.code)
        if detailed, let url = URL(string: pr.str("url")), !pr.str("url").isEmpty {
            Link(destination: url) { number }.help("Open the pull request on GitHub")
        } else {
            number.foregroundStyle(.secondary)
        }
    }

    private var labelRow: some View {
        HStack(spacing: AppSpacing.sm) {
            ForEach(pr.strings("labels"), id: \.self) { TonePill(text: $0, tone: .quiet) }
        }
    }

    @ViewBuilder
    private var titleView: some View {
        if let url = URL(string: pr.str("url")), !pr.str("url").isEmpty {
            Link(pr.str("title"), destination: url)
                .font(AppFont.style(.body).weight(.medium))
                .lineLimit(1)
                .help(pr.str("title"))
        } else {
            Text(pr.str("title"))
                .font(AppFont.style(.body).weight(.medium))
                .lineLimit(1)
                .help(pr.str("title"))
        }
    }

    /// Review, then the size of the change and a tally of the checks, joined with separators.
    private var detailLine: String {
        var parts: [String] = []
        if !pr.str("head").isEmpty { parts.append(pr.str("head")) }
        if !pr.str("review").isEmpty { parts.append(reviewWords) }
        if let size = OverviewFormat.changeSize(additions: Int(pr.int("additions") ?? 0),
                                                deletions: Int(pr.int("deletions") ?? 0),
                                                files: Int(pr.int("changed_files") ?? 0)) {
            parts.append(size)
        }
        if let tally = OverviewFormat.checkTally(states: checks.map { $0.str("state") }) { parts.append(tally) }
        return parts.joined(separator: " · ")
    }

    private var sortedChecks: [JSON] {
        let order = ["failing": 0, "pending": 1, "passing": 2, "skipped": 3]
        return checks.sorted { (order[$0.str("state")] ?? 4) < (order[$1.str("state")] ?? 4) }
    }

    private func checkRow(_ c: JSON) -> some View {
        let (symbol, tone) = checkLook(c.str("state"))
        return HStack(spacing: AppSpacing.sm) {
            Image(systemName: symbol).foregroundStyle(model.theme.tone(tone))
            if let url = URL(string: c.str("url")), !c.str("url").isEmpty {
                Link(c.str("name"), destination: url)
            } else {
                Text(c.str("name"))
            }
        }
        .font(AppFont.body)
    }

    private func commentRow(_ c: JSON) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
            HStack(spacing: AppSpacing.sm) {
                Text(c.str("author")).fontWeight(.medium)
                Text(c.str("kind") == "inline" ? "on \(c.str("path"))" : c.str("kind")).foregroundStyle(.secondary)
                if let url = URL(string: c.str("url")), !c.str("url").isEmpty {
                    Link(destination: url) { Image(systemName: "arrow.up.right.square") }
                }
            }
            .font(AppFont.meta)
            FencedMarkdownText(text: c.str("body")).font(AppFont.body).textSelection(.enabled)
        }
    }

    private var stateWords: String {
        pr.bool("draft") ? "draft" : pr.str("state").lowercased()
    }

    private var stateTone: Tone {
        switch pr.str("state").uppercased() {
        case "MERGED": return .good
        case "CLOSED": return .quiet
        default: return pr.bool("draft") ? .quiet : .wait
        }
    }

    /// Nil when the PR is closed or has no checks, so no empty pill is drawn.
    private var ciWords: (String, Tone)? {
        switch pr.str("ci") {
        case "passing": return ("CI passing", .good)
        case "failing": return ("CI failing", .bad)
        case "pending": return ("CI running", .wait)
        default: return nil
        }
    }

    private var reviewWords: String {
        "Review: " + pr.str("review").lowercased().replacingOccurrences(of: "_", with: " ")
    }

    private func checkLook(_ state: String) -> (String, Tone) {
        switch state {
        case "passing": return ("checkmark.circle.fill", .good)
        case "failing": return ("xmark.circle.fill", .bad)
        case "pending": return ("clock", .wait)
        default: return ("minus.circle", .quiet)
        }
    }
}
