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
            VStack(alignment: .leading, spacing: 28) {
                identity
                actions
                repositorySection
                ActivitySection(session: session)
                SessionAnalyticsSection(session: session)
                if RelatedWorkSection.isLinkable(session) { RelatedWorkSection(itemID: session.id, repo: session.repo) }
                if model.isCompare(session.id), let other = model.comparePartner(of: session.id) {
                    compareSection(other)
                }
                if !session.prompt.isEmpty { promptSection }
            }
            .padding(AppSpacing.wide)
            // A readable column: centred and capped, so wide windows don't stretch every row.
            .readableColumn(760, fraction: 0.55, growth: 1.7)
            .frame(maxWidth: .infinity, alignment: .top)
        }
    }

    // MARK: Identity

    private var identity: some View {
        HStack(alignment: .center, spacing: AppSpacing.xxl) {
            agentTile
            VStack(alignment: .leading, spacing: 4) {
                Text(session.name)
                    .font(AppFont.style(.title2).bold())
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
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// The agent's mark on a rounded tile tinted by status, like an app icon in System Settings.
    private var agentTile: some View {
        let tone = model.theme.tone(StatusGlyph.tone(session.status))
        return ZStack {
            RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(tone.opacity(0.16))
            if let image = AgentLogo.image(for: session.tool) {
                Image(nsImage: image).renderingMode(.template).resizable().scaledToFit()
                    .frame(width: 26, height: 26).foregroundStyle(tone)
            } else {
                Image(systemName: "sparkles").font(AppFont.style(.title2)).foregroundStyle(tone)
            }
        }
        .frame(width: 56, height: 56)
        .accessibilityHidden(true)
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
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Repository").font(AppFont.section)
            OverviewCard {
                VStack(alignment: .leading, spacing: 0) {
                    if !session.gitSummary.isEmpty {
                        let tone = StatusStyle.tone(session.gitTone)
                        Label(session.gitSummary, systemImage: "checkmark.seal.fill")
                            .font(AppFont.label)
                            .foregroundStyle(tone)
                            .padding(.horizontal, AppSpacing.xl)
                            .padding(.vertical, AppSpacing.md)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(tone.opacity(0.1))
                        Divider()
                    }
                    if hasRepositoryDetails {
                        let rows = repositoryRows
                        ForEach(rows.indices, id: \.self) { i in
                            if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                            rows[i]
                        }
                    } else {
                        Text("Not in a git repository.")
                            .font(AppFont.body)
                            .foregroundStyle(.secondary)
                            .padding(AppSpacing.xl)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var repositoryRows: [AnyView] {
        var rows: [AnyView] = []
        if !session.repo.isEmpty {
            let several = session.repos.count > 1
            let paths = ([session.repoPath] + session.extraWorktrees.map(\.repoPath)).filter { !$0.isEmpty }
            rows.append(AnyView(detailRow(several ? "Projects" : "Repository", "shippingbox") {
                Text(ProjectNames.joined(session.repos, titles: model.projectTitles))
                    .lineLimit(1).truncationMode(.middle)
                    .textSelection(.enabled)
                    .help(paths.isEmpty ? session.repos.joined(separator: " + ") : paths.joined(separator: "\n"))
            }))
        }
        if !session.branch.isEmpty { rows.append(AnyView(detailRow("Branch", "arrow.triangle.branch") { branchValue })) }
        if !session.worktree.isEmpty { rows.append(AnyView(detailRow("Worktree", "folder") { worktreeValue })) }
        if !session.startedAt.isEmpty {
            rows.append(AnyView(detailRow("Started", "clock") {
                Text(OverviewFormat.started(session.startedAt) ?? session.startedAt)
                    .textSelection(.enabled)
                    .help(session.startedAt)
            }))
        }
        return rows
    }

    private var hasRepositoryDetails: Bool {
        !session.repo.isEmpty || !session.branch.isEmpty || !session.worktree.isEmpty
            || !session.startedAt.isEmpty
    }

    /// One row of the repository card: a secondary label with its icon, then the value.
    private func detailRow<Value: View>(_ title: String, _ symbol: String, @ViewBuilder value: () -> Value) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.xl) {
            Label {
                Text(title)
            } icon: {
                Image(systemName: symbol).frame(width: 16)
            }
            .foregroundStyle(.secondary)
            .labelStyle(.titleAndIcon)
            .zoomedFrame(width: 124, alignment: .leading)
            value()
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .font(AppFont.body)
        .padding(.horizontal, AppSpacing.xl)
        .padding(.vertical, AppSpacing.lg)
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
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Prompt").font(AppFont.section)
            OverviewCard {
                Text(session.prompt)
                    .font(AppFont.body)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .lineLimit(8)
                    .padding(AppSpacing.xl)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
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
        .overviewCardBackground()
    }
}

/// A grouped panel for the overview: the theme's surface colour, a continuous card corner and a hairline
/// edge, like a group in System Settings. Rows inside separate themselves with dividers.
struct OverviewCard<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
    }
}

private struct OverviewCardBackground: ViewModifier {
    @Environment(\.appTheme) private var theme

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous)
        content
            .background(theme.surface, in: shape)
            .clipShape(shape)
            .overlay(shape.strokeBorder(theme.border.opacity(0.6), lineWidth: 0.5))
    }
}

extension View {
    func overviewCardBackground() -> some View { modifier(OverviewCardBackground()) }
}

/// A closed task (its pull request merged or closed, or closed by hand): Done, and read-only. What it was, where it stands, and
/// Reopen to carry on with it.
struct ClosedTaskView: View {
    @EnvironmentObject var model: AppModel
    let session: Session
    @State private var busy = false
    @State private var error = ""

    private var standing: (state: NavState, label: String) {
        TaskStanding.of(status: session.status, exited: session.exited, closed: true, prState: session.prState)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) {
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    Text(session.name).font(AppFont.style(.title2).bold()).lineLimit(2).textSelection(.enabled)
                    Label("Done · " + standing.label, systemImage: standing.label == "Merged" ? "checkmark.seal.fill" : "checkmark.circle")
                        .font(AppFont.label).foregroundStyle(.secondary)
                    if !session.subtitle(titles: model.projectTitles).isEmpty {
                        Text(session.subtitle(titles: model.projectTitles)).font(AppFont.body).foregroundStyle(.secondary).lineLimit(1).textSelection(.enabled)
                    }
                }
                HStack(spacing: AppSpacing.md) {
                    Button("Reopen") { Task { await reopen() } }
                        .buttonStyle(KeyButtonStyle(key: "↩", prominent: true))
                        .keyboardShortcut(.defaultAction)
                        .disabled(busy)
                    if session.prNumber > 0, let url = URL(string: session.prURL) {
                        Button("Pull request #\(session.prNumber)") { NSWorkspace.shared.open(url) }
                            .buttonStyle(KeyButtonStyle(key: ""))
                    }
                    if busy { ProgressView().controlSize(.small) }
                }
                ErrorLine(text: error)
                if !session.prompt.isEmpty {
                    VStack(alignment: .leading, spacing: AppSpacing.xl) {
                        Text("Prompt").font(AppFont.section)
                        OverviewCard {
                            Text(session.prompt).font(AppFont.body).foregroundStyle(.secondary).textSelection(.enabled)
                                .lineLimit(12).padding(AppSpacing.xl).frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
                Text("A closed errand is read-only. Reopen it to send it more work.").font(AppFont.meta).foregroundStyle(.tertiary)
            }
            .padding(AppSpacing.wide)
            .readableColumn(760, fraction: 0.55, growth: 1.7)
            .frame(maxWidth: .infinity, alignment: .top)
        }
    }

    private func reopen() async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            try await model.reopen(session.id)
            await model.reloadClosedTasks()
            if model.session(session.id) != nil { model.openSession(session.id) }
        } catch {
            self.error = (error as? DaemonError)?.description ?? error.localizedDescription
        }
    }
}
