import AgentKit
import SwiftUI

/// The commits and pull requests recorded for a session: each PR with its CI
/// state and comments, plus a button that sums the whole session up.
struct ActivitySection: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    @State private var activity: JSON = [:]
    @State private var refreshing = false
    @State private var summarizing = false
    @State private var summary: JSON?
    @State private var summaryStale = false
    @State private var failure = ""

    private var prs: [JSON] { activity.list("prs") }
    private var commits: [JSON] { activity.list("commits") }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            header
            if let summary { summaryBox(summary) }
            if !failure.isEmpty { WarningLine(text: failure) }
            ForEach(prs.indices, id: \.self) { i in
                PRRow(pr: prs[i]).environmentObject(model)
            }
            if !commits.isEmpty { commitList }
        }
        .task(id: session.id) { await load(refresh: true) }
    }

    private var header: some View {
        HStack(spacing: AppSpacing.lg) {
            Text("Pull requests & commits").font(AppFont.section)
            Spacer()
            if refreshing || summarizing { ProgressView().controlSize(.small) }
            Button {
                Task { await load(refresh: true) }
            } label: {
                Image(systemName: "arrow.clockwise")
            }
            .buttonStyle(.borderless)
            .help("Re-read commits, PRs, CI and comments")
            .disabled(refreshing || summarizing)
            Button("Summarize") { Task { await summarize() } }
                .help("Sum the session up with the cheapest model; free when nothing changed")
                .disabled(summarizing)
        }
        // The free roll-up sits under the title so status reads at a glance.
        .modifier(RollupLine(text: activity.str("line"), tone: rollupTone))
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
        .background(.quaternary, in: RoundedRectangle(cornerRadius: AppRadius.field))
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

    private var commitList: some View {
        DisclosureGroup("\(commits.count) commit\(commits.count == 1 ? "" : "s")") {
            VStack(alignment: .leading, spacing: 3) {
                ForEach(commits.indices, id: \.self) { i in
                    HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                        Text(String(commits[i].str("sha").prefix(7))).font(AppFont.codeMeta).foregroundStyle(.secondary)
                        Text(commits[i].str("subject")).lineLimit(2).textSelection(.enabled)
                    }
                    .font(AppFont.body)
                }
            }
            .padding(.top, AppSpacing.xs)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func apply(_ obj: JSON) {
        activity = obj
        failure = obj.str("error")
        summary = obj["summary"] as? JSON
        summaryStale = obj.bool("summary_stale")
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

/// The one-line roll-up shown under the section title.
private struct RollupLine: ViewModifier {
    @EnvironmentObject var model: AppModel
    let text: String
    let tone: Tone

    func body(content: Content) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            content
            if !text.isEmpty {
                Text(text).font(AppFont.body).foregroundStyle(model.theme.tone(tone))
            }
        }
    }
}

private struct PRRow: View {
    @EnvironmentObject var model: AppModel
    let pr: JSON

    private var checks: [JSON] { pr.list("checks") }
    private var comments: [JSON] { pr.list("comments") }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(spacing: AppSpacing.md) {
                Image(systemName: "arrow.triangle.pull").foregroundStyle(model.theme.tone(stateTone))
                if let url = URL(string: pr.str("url")), !pr.str("url").isEmpty {
                    Link("#\(pr.int("number") ?? 0) \(pr.str("title"))", destination: url).lineLimit(1)
                } else {
                    Text("#\(pr.int("number") ?? 0) \(pr.str("title"))").lineLimit(1)
                }
                Spacer(minLength: 8)
                pill(stateWords, stateTone)
                if let ci = ciWords { pill(ci.0, ci.1) }
            }
            if !pr.str("review").isEmpty {
                Text(reviewWords).font(AppFont.meta).foregroundStyle(.secondary)
            }
            if !checks.isEmpty {
                DisclosureGroup("\(checks.count) check\(checks.count == 1 ? "" : "s")") {
                    VStack(alignment: .leading, spacing: 3) {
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
        .padding(AppSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: AppRadius.field))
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

    private func pill(_ text: String, _ tone: Tone) -> some View {
        Text(text)
            .font(.caption.weight(.medium))
            .padding(.horizontal, 7).padding(.vertical, AppSpacing.hairline)
            .foregroundStyle(model.theme.tone(tone))
            .background(model.theme.tone(tone).opacity(0.15), in: Capsule())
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
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            Text("Analytics").font(AppFont.section)
            if cost.int("events") ?? 0 == 0 {
                Text("No usage recorded yet.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                let tokens = cost.obj("tokens")
                HStack(spacing: AppSpacing.lg) {
                    tile("Cost", cost.str("cost"), "dollarsign.circle.fill")
                    tile("Tokens", Fmt.tokens(tokens.int("total") ?? 0), "number.circle.fill")
                    tile("Requests", "\(cost.int("events") ?? 0)", "arrow.up.arrow.down.circle.fill")
                    if let span = span { tile("Active", span, "clock.fill") }
                }
                kinds(tokens)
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

    private var span: String? {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let g = ISO8601DateFormatter()
        func date(_ s: String) -> Date? { f.date(from: s) ?? g.date(from: s) }
        guard let a = date(cost.str("first_at")), let b = date(cost.str("last_at")), b > a else { return nil }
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
                    Text(Fmt.tokens(row.1)).font(.caption.monospacedDigit()).frame(width: 56, alignment: .trailing)
                }
            }
        }
    }

    private func tile(_ title: String, _ value: String, _ symbol: String) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
            Label(title, systemImage: symbol).font(AppFont.meta).foregroundStyle(.secondary)
            Text(value).font(.title3.weight(.semibold).monospacedDigit())
        }
        .padding(AppSpacing.lg)
        .frame(minWidth: 90, alignment: .leading)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: AppRadius.field))
    }
}
