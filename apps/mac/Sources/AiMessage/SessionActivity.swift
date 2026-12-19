import AgentKit
import SwiftUI

/// The commits and pull requests recorded for a session: each PR with its CI
/// state and comments, plus a button that sums the whole session up.
struct ActivitySection: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    @State private var activity: JSON = [:]
    @State private var loaded = false
    @State private var refreshing = false
    @State private var summarizing = false
    @State private var summary: JSON?
    @State private var summaryStale = false
    @State private var failure = ""

    private var prs: [JSON] { activity.list("prs") }
    private var commits: [JSON] { activity.list("commits") }
    private var commentCount: Int { prs.reduce(0) { $0 + $1.list("comments").count } }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            header
            if let summary { summaryBox(summary) }
            if !failure.isEmpty { WarningLine(text: failure) }
            if prs.isEmpty && commits.isEmpty && loaded && failure.isEmpty {
                OverviewCard {
                    VStack(spacing: AppSpacing.sm) {
                        Image(systemName: "arrow.triangle.pull").font(AppFont.style(.title2)).foregroundStyle(.tertiary)
                        Text("No pull requests or commits yet").font(AppFont.label)
                        Text("They appear here as the session commits and opens PRs.")
                            .font(AppFont.meta).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, AppSpacing.section)
                }
            }
            if !prs.isEmpty { OverviewCard { pullRequestList } }
            if !commits.isEmpty { OverviewCard { commitList } }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: session.id) { await load(refresh: true) }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: AppSpacing.lg) {
                Text("Pull requests & commits").font(AppFont.section)
                Spacer()
                if refreshing || summarizing { ProgressView().controlSize(.small) }
                Button {
                    Task { await load(refresh: true) }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .buttonStyle(IconButtonStyle())
                .help("Re-read commits, PRs, CI and comments")
                .accessibilityLabel("Re-read commits, PRs, CI and comments")
                .disabled(refreshing || summarizing)
                Button { Task { await summarize() } } label: {
                    Label("Summarize", systemImage: "sparkles")
                }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .help("Sum the session up with the cheapest model; free when nothing changed")
                    .disabled(summarizing)
            }
            if !(prs.isEmpty && commits.isEmpty) {
                Text(OverviewFormat.activityCounts(commits: commits.count, prs: prs.count, comments: commentCount))
                    .font(AppFont.meta)
                    .foregroundStyle(.secondary)
            }
            // The free roll-up sits under the counts so status reads at a glance.
            if !activity.str("line").isEmpty {
                Text(activity.str("line"))
                    .font(AppFont.body)
                    .foregroundStyle(model.theme.tone(rollupTone))
                    .padding(.top, AppSpacing.hairline)
            }
        }
    }

    private var rollupTone: Tone {
        let open = prs.filter { $0.str("state").uppercased() == "OPEN" }
        if open.contains(where: { $0.str("ci") == "failing" }) { return .bad }
        if open.contains(where: { $0.str("ci") == "pending" }) { return .wait }
        if !open.isEmpty { return .good }
        return .quiet
    }

    private func summaryBox(_ s: JSON) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Text(s.str("text")).font(AppFont.body).textSelection(.enabled)
            Text(summaryNote(s)).font(AppFont.meta).foregroundStyle(.secondary)
        }
        .padding(AppSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(model.theme.accent.opacity(0.1), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
    }

    private func summaryNote(_ s: JSON) -> String {
        var parts: [String] = []
        switch s.str("source") {
        case "model": parts.append("written by \(s.str("model"))")
        case "cache": parts.append("unchanged since last summary, no model call")
        default: parts.append("free roll-up, no model call")
        }
        if summaryStale { parts.append("out of date, press Summarize") }
        return parts.joined(separator: " · ")
    }

    /// Pull requests as a hairline-separated list rather than a box per PR, so the section reads as one unit.
    private var pullRequestList: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(prs.indices, id: \.self) { i in
                if i > 0 { Divider() }
                PRRow(pr: prs[i]).environmentObject(model)
                    .padding(AppSpacing.xl)
            }
        }
    }

    private var commitList: some View {
        DisclosureGroup {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(commits.indices, id: \.self) { i in
                    if i > 0 { Divider() }
                    CommitRow(commit: commits[i])
                        .padding(.vertical, 7)
                }
            }
            .padding(.top, AppSpacing.xs)
            .frame(maxWidth: .infinity, alignment: .leading)
        } label: {
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "point.topleft.down.curvedto.point.bottomright.up").foregroundStyle(.secondary)
                Text("\(commits.count) commit\(commits.count == 1 ? "" : "s")")
                if !session.branch.isEmpty {
                    Text("on \(session.branch)")
                        .font(AppFont.code)
                        .foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
            }
            .font(AppFont.body)
        }
        .padding(AppSpacing.xl)
    }

    private func apply(_ obj: JSON) {
        activity = obj
        failure = obj.str("error")
        summary = obj["summary"] as? JSON
        summaryStale = obj.bool("summary_stale")
        loaded = true
    }

    private func load(refresh: Bool) async {
        // Show what is recorded straight away, then re-read git and GitHub.
        if let obj = try? await model.getJSON("/v1/sessions/\(session.id)/activity") { apply(obj) }
        guard refresh else { return }
        refreshing = true
        defer { refreshing = false }
        do {
            apply(try await model.getJSON("/v1/sessions/\(session.id)/activity?refresh=1"))
        } catch {
            failure = error.localizedDescription
        }
    }

    private func summarize() async {
        summarizing = true
        defer { summarizing = false }
        do {
            let s = try await model.postJSON("/v1/sessions/\(session.id)/summary")
            summary = s
            summaryStale = false
            await load(refresh: false)
            summary = s
        } catch {
            failure = error.localizedDescription
        }
    }
}

/// One commit: the subject is primary; hash, author and time are secondary.
private struct CommitRow: View {
    let commit: JSON

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.lg) {
            Text(String(commit.str("sha").prefix(7)))
                .font(AppFont.codeMeta)
                .foregroundStyle(.secondary)
                .frame(width: 56, alignment: .leading)
                .help(commit.str("sha"))
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                Text(commit.str("subject"))
                    .font(AppFont.body)
                    .lineLimit(2)
                    .textSelection(.enabled)
                if !meta.isEmpty {
                    Text(meta)
                        .font(AppFont.meta)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            CopyIconButton(text: commit.str("sha"), help: "Copy commit hash")
        }
    }

    private var meta: String {
        [commit.str("author"), OverviewFormat.started(commit.str("at")) ?? ""]
            .filter { !$0.isEmpty }
            .joined(separator: " · ")
    }
}

/// One pull request. Row one: number, title and state. Row two: review and change size. Checks and
/// comments stay behind disclosure so the collapsed row remains compact.
private struct PRRow: View {
    @EnvironmentObject var model: AppModel
    let pr: JSON

    private var checks: [JSON] { pr.list("checks") }
    private var comments: [JSON] { pr.list("comments") }

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                Text("#\(pr.int("number") ?? 0)")
                    .font(AppFont.code)
                    .foregroundStyle(.secondary)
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
            if !checks.isEmpty {
                DisclosureGroup("\(checks.count) check\(checks.count == 1 ? "" : "s")") {
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        ForEach(sortedChecks.indices, id: \.self) { i in checkRow(sortedChecks[i]) }
                    }
                    .padding(.top, AppSpacing.xs)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .font(AppFont.body)
            }
            if !comments.isEmpty {
                DisclosureGroup("\(comments.count) comment\(comments.count == 1 ? "" : "s")") {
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

/// What this one session has used and cost, from GET /v1/cost.
struct SessionAnalyticsSection: View {
    @EnvironmentObject var model: AppModel
    let session: Session
    @State private var cost: JSON = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Analytics").font(AppFont.section)
            if cost.int("events") ?? 0 == 0 {
                OverviewCard {
                Text("No usage recorded yet.").font(AppFont.body).foregroundStyle(.secondary)
                    .padding(AppSpacing.xl)
            }
            } else {
                let tokens = cost.obj("tokens")
                OverviewCard {
                    VStack(alignment: .leading, spacing: 0) {
                        metricStrip(tokens)
                        Divider()
                        kinds(tokens).padding(AppSpacing.xl)
                    }
                }
                if !cost.strings("models").isEmpty {
                    Text("Models: " + cost.strings("models").joined(separator: ", ")).font(AppFont.meta).foregroundStyle(.secondary)
                }
                if !cost.strings("unpriced_models").isEmpty {
                    Text("No price for \(cost.strings("unpriced_models").joined(separator: ", ")); the cost leaves it out.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: session.id) {
            while !Task.isCancelled {
                if let obj = try? await model.getJSON("/v1/cost?session=\(session.id)") { cost = obj }
                try? await Task.sleep(for: .seconds(15))
            }
        }
    }

    /// The four headline numbers in one strip, separated by hairlines, instead of four separate cards.
    private func metricStrip(_ tokens: JSON) -> some View {
        HStack(spacing: 0) {
            metric("Cost", cost.str("cost"), "dollarsign.circle")
            Divider()
            metric("Tokens", Fmt.tokens(tokens.int("total") ?? 0), "number.circle")
            Divider()
            metric("Requests", "\(cost.int("events") ?? 0)", "arrow.up.arrow.down.circle")
            if let span {
                Divider()
                metric("Active", span, "clock")
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    private func metric(_ title: String, _ value: String, _ symbol: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Label(title, systemImage: symbol)
                .font(AppFont.meta)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            Text(value)
                .font(AppFont.style(.title3).weight(.semibold).monospacedDigit())
                .lineLimit(1)
                .minimumScaleFactor(0.7)
        }
        .padding(.horizontal, AppSpacing.xl)
        .padding(.vertical, AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var span: String? {
        guard let a = SessionOrder.date(cost.str("first_at")), let b = SessionOrder.date(cost.str("last_at")), b > a else { return nil }
        return Fmt.duration(Int64(b.timeIntervalSince(a)))
    }

    private func kinds(_ t: JSON) -> some View {
        let rows: [(String, Int64)] = [("Input", t.int("input") ?? 0), ("Output", t.int("output") ?? 0),
                                       ("Cache read", t.int("cache_read") ?? 0),
                                       ("Cache write", (t.int("cache_write_5m") ?? 0) + (t.int("cache_write_1h") ?? 0))]
        let top = Double(max(rows.map(\.1).max() ?? 1, 1))
        return VStack(alignment: .leading, spacing: AppSpacing.xs) {
            ForEach(rows, id: \.0) { row in
                HStack(spacing: AppSpacing.md) {
                    Text(row.0).font(AppFont.meta).foregroundStyle(.secondary).frame(width: 80, alignment: .leading)
                    GeometryReader { g in
                        Capsule().fill(model.theme.accent.opacity(0.7))
                            .frame(width: max(row.1 > 0 ? 3 : 0, g.size.width * Double(row.1) / top))
                    }
                    .frame(height: 6)
                    Text(Fmt.tokens(row.1)).font(AppFont.style(.caption).monospacedDigit()).frame(width: 56, alignment: .trailing)
                }
            }
        }
    }
}
