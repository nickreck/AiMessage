import AgentKit
import AppKit
import SwiftUI

/// The session overview: identity and status, actions, the repository and worktree, pull requests and
/// commits, then analytics. Reached from the Overview button in the session toolbar.
struct DetailView: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 26) {
                identity
                actions
                repositorySection
                ActivitySection(session: session)
                SessionAnalyticsSection(session: session)
                if model.isCompare(session.id), let other = model.comparePartner(of: session.id) {
                    compareSection(other)
                }
                if !session.prompt.isEmpty { promptSection }
            }
            .padding(AppSpacing.wide)
            // A readable column: centred and capped, so wide windows don't stretch every row.
            .frame(maxWidth: 760, alignment: .topLeading)
            .frame(maxWidth: .infinity, alignment: .top)
        }
    }

    // MARK: Identity

    private var identity: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(session.name)
                .font(.title2.bold())
                .lineLimit(2)
                .textSelection(.enabled)
                .help(session.name)
            HStack(spacing: AppSpacing.sm) {
                StatusDot(status: session.status)
                Text(statusText).lineLimit(1)
            }
            .font(AppFont.label)
            .foregroundStyle(model.theme.tone(StatusGlyph.tone(session.status)))
            Text(providerLine)
                .font(AppFont.body)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var providerLine: String {
        "\(session.tool.isEmpty ? "unknown agent" : session.tool.capitalized) · \(session.model.isEmpty ? "default model" : session.model)"
    }

    private var statusText: String {
        var text = StatusGlyph.words(session.status)
        if !session.activity.isEmpty { text += " · " + session.activity }
        if let code = session.exitCode { text += " · exit \(code)" }
        return text
    }

    // MARK: Actions

    /// Open is the one primary action; Ship, Retry and the overflow menu keep their existing behaviour.
    private var actions: some View {
        HStack(spacing: AppSpacing.md) {
            Button("Open") { model.selectedID = session.id; model.openSession(session.id) }
                .buttonStyle(KeyButtonStyle(key: "↩", prominent: true))
                .keyboardShortcut(.defaultAction)
            Button("Ship") { model.present(.ship(session.id)) }
                .buttonStyle(KeyButtonStyle(key: model.firstKey("ship")))
            if session.can("retry") || session.exited {
                Button("Retry") { model.retry(session.id) }
                    .buttonStyle(KeyButtonStyle(key: "f"))
            }
            Menu("More") { SessionMenu(session: session) }
                .menuStyle(.borderlessButton)
                .fixedSize()
        }
    }

    // MARK: Repository and worktree

    private var repositorySection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            Text("Repository").font(AppFont.section)
            if !session.gitSummary.isEmpty {
                Label(session.gitSummary, systemImage: "checkmark.seal")
                    .font(AppFont.body)
                    .foregroundStyle(StatusStyle.tone(session.gitTone))
            }
            if hasRepositoryDetails {
                Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: AppSpacing.page, verticalSpacing: 9) {
                    if !session.repo.isEmpty {
                        detailRow("Repository", "shippingbox") {
                            Text(session.repo)
                                .lineLimit(1).truncationMode(.middle)
                                .textSelection(.enabled)
                                .help(session.repoPath.isEmpty ? session.repo : session.repoPath)
                        }
                    }
                    if !session.branch.isEmpty {
                        detailRow("Branch", "arrow.triangle.branch") { branchValue }
                    }
                    if !session.worktree.isEmpty {
                        detailRow("Worktree", "folder") { worktreeValue }
                    }
                    if !session.startedAt.isEmpty {
                        detailRow("Started", "clock") {
                            Text(OverviewFormat.started(session.startedAt) ?? session.startedAt)
                                .textSelection(.enabled)
                                .help(session.startedAt)
                        }
                    }
                    if let url = URL(string: session.prURL), !session.prURL.isEmpty {
                        detailRow("Pull request", "arrow.triangle.pull") {
                            Link("#\(session.prNumber)\(session.prState.isEmpty ? "" : " · " + session.prState.lowercased())", destination: url)
                        }
                    }
                }
                .font(AppFont.body)
            } else {
                Text("Not in a git repository.")
                    .font(AppFont.body)
                    .foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var hasRepositoryDetails: Bool {
        !session.repo.isEmpty || !session.branch.isEmpty || !session.worktree.isEmpty
            || !session.startedAt.isEmpty || !session.prURL.isEmpty
    }

    /// One row of the repository grid: a secondary label with its icon, then the value.
    private func detailRow<Value: View>(_ title: String, _ symbol: String, @ViewBuilder value: () -> Value) -> some View {
        GridRow(alignment: .firstTextBaseline) {
            Label {
                Text(title)
            } icon: {
                Image(systemName: symbol).frame(width: 14)
            }
            .foregroundStyle(.secondary)
            .labelStyle(.titleAndIcon)
            .frame(width: 118, alignment: .leading)
            value()
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// Branch, then the base it was cut from, joined by the existing "←" relationship arrow.
    private var branchValue: some View {
        HStack(spacing: AppSpacing.sm) {
            Text(session.branch)
                .font(AppFont.code)
                .lineLimit(1).truncationMode(.middle)
                .textSelection(.enabled)
                .help(session.branch)
            if !session.baseBranch.isEmpty {
                Text("←").foregroundStyle(.secondary)
                Text(session.baseBranch)
                    .font(AppFont.code)
                    .foregroundStyle(.secondary)
                    .lineLimit(1).truncationMode(.middle)
                    .textSelection(.enabled)
                    .help("Base branch: " + session.baseBranch)
            }
            Spacer(minLength: 0)
            CopyIconButton(text: session.branch, help: "Copy branch name")
        }
    }

    private var worktreeValue: some View {
        HStack(spacing: AppSpacing.sm) {
            Text(session.worktree)
                .font(AppFont.code)
                .lineLimit(1).truncationMode(.middle)
                .textSelection(.enabled)
                .help(session.worktree)
            Spacer(minLength: 0)
            Button { model.revealInFinder(session) } label: { Image(systemName: "folder") }
                .buttonStyle(IconButtonStyle())
                .font(AppFont.meta)
                .help("Show in Finder")
                .accessibilityLabel("Show in Finder")
            CopyIconButton(text: session.worktree, help: "Copy worktree path")
        }
    }

    // MARK: Prompt and compare

    private var promptSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text("Prompt").font(AppFont.section)
            Text(session.prompt)
                .font(AppFont.body)
                .foregroundStyle(.secondary)
                .textSelection(.enabled)
                .lineLimit(8)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func compareSection(_ other: Session) -> some View {
        let pair = [session, other].sorted { ($0.tool == "claude" ? 0 : 1) < ($1.tool == "claude" ? 0 : 1) }
        return VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Compare · " + pair.map { $0.tool.capitalized }.joined(separator: " vs ")).font(AppFont.section)
            ForEach(pair) { s in
                HStack(spacing: AppSpacing.md) {
                    StatusDot(status: s.status)
                    Text(s.tool.capitalized).fontWeight(.medium)
                    Text(s.model.isEmpty ? "default model" : s.model).foregroundStyle(.secondary)
                    if !s.gitSummary.isEmpty {
                        Text(s.gitSummary).foregroundStyle(StatusStyle.tone(s.gitTone))
                    }
                }
                .font(AppFont.body)
                .lineLimit(1)
            }
            Button("Open side by side") { model.openSideBySide(session.id) }
                .buttonStyle(KeyButtonStyle(key: "", prominent: true))
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.quaternary, in: RoundedRectangle(cornerRadius: AppRadius.field))
    }
}
