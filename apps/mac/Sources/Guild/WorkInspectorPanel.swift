import AgentKit
import SwiftUI

/// The panel on the right of the commission page that shows the full view behind one overview row or card: the
/// plan, a piece with its details and review, an agent, the deliverables, the spend, the activity, the questions or
/// the bugs. It takes the chat's place; Esc, its close button or a click on the dimmed page closes it.
struct WorkInspectorPanel: View {
    static let width: CGFloat = 500

    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let target: WorkInspector
    let close: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            ScrollView {
                content
                    .padding(AppSpacing.xl)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            .id(target)
        }
        .frame(width: Self.width)
        .frame(maxHeight: .infinity)
        .background(Color(nsColor: .windowBackgroundColor))
        .overlay(alignment: .leading) { Rectangle().fill(theme.border).frame(width: 1) }
        .shadow(color: .black.opacity(0.18), radius: 14, x: -4, y: 0)
        // Esc closes it, wherever the focus is.
        .background(Button("Close", action: close).keyboardShortcut(.escape, modifiers: []).opacity(0).accessibilityHidden(true))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(target.title)
    }

    private var header: some View {
        HStack(spacing: AppSpacing.md) {
            Text(controller.detail?.work.title ?? "").font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            Spacer(minLength: 0)
            Button(action: close) {
                Image(systemName: "xmark").font(AppFont.system(size: 12, weight: .semibold)).frame(width: 24, height: 24)
            }
            .buttonStyle(IconButtonStyle(tint: theme.muted))
            .help(model.tip("Close the details", literalKeys: "Esc"))
            .accessibilityLabel("Close " + target.title)
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
    }

    @ViewBuilder
    private var content: some View {
        if let current = controller.current {
            let detail = current.detail
            let readOnly = detail.work.isReadOnly
            switch target {
            case .deliverables:
                VStack(alignment: .leading, spacing: AppSpacing.section) {
                    if controller.pullRequests.isEmpty { DeliverableCard(controller: controller, detail: detail) }
                    WorkFinalReport(controller: controller, detail: detail)
                }
            case .pullRequest(let project):
                if let pr = controller.pullRequests.first(where: { $0.project == project }) {
                    WorkProjectPullRequest(controller: controller, pr: pr, several: controller.pullRequests.count > 1)
                }
            case .request: WorkRequestCard(detail: detail)
            case .plan: PlanCard(controller: controller, detail: detail, readOnly: readOnly, open: true)
            case .piece(let id):
                if let board = detail.board, let piece = board.piece(id) {
                    PieceCard(controller: controller, board: board, piece: piece, sessions: model.workSessions(detail), readOnly: readOnly)
                }
            case .agents: WorkAgentsList(controller: controller, detail: detail)
            case .agent(let id):
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    Button { controller.inspect(.agents) } label: { Label("All agents", systemImage: "chevron.left") }
                        .buttonStyle(.link)
                    if let s = model.workSessions(detail)[id] {
                        WorkSection(title: WorkRole.agentName(s.role)) { AgentRow(session: s, readOnly: readOnly) }
                    }
                }
            case .wholeReview: WholeChangeReviewCard(controller: controller)
            case .spend: SpendCard(controller: controller, detail: detail, summary: current.summary)
            case .activity: FeedCard(controller: controller)
            case .questions: QuestionsSection(controller: controller, startOpen: true)
            case .bugs: WorkBugsSection(controller: controller, startOpen: true)
            }
        }
    }
}

/// Every agent of the commission, the master first, each with the pieces it builds or reviews. A click opens the agent.
struct WorkAgentsList: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail

    var body: some View {
        let sessions = model.workSessions(detail)
        let lines = controller.agentLines.filter { sessions[$0.id] != nil }
        WorkSection(title: "Agents") {
            VStack(alignment: .leading, spacing: 0) {
                if lines.isEmpty {
                    Text("No agents have started yet.").font(AppFont.meta).foregroundStyle(.secondary)
                        .padding(AppSpacing.xl)
                }
                ForEach(Array(lines.enumerated()), id: \.element.id) { i, line in
                    if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                    if let s = sessions[line.id] {
                        WorkOverviewRow(controller: controller, target: .agent(line.id)) { row(s, pieces: line.pieces) }
                    }
                }
            }
        }
    }

    private func row(_ s: Session, pieces: [String]) -> some View {
        let titles = pieces.compactMap { detail.board?.piece($0)?.title }
        let status = s.closed ? WorkRole.agentStatusWords(role: s.role, status: s.status)
            : (s.progress?.words ?? WorkRole.agentStatusWords(role: s.role, status: s.status))
        return HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            VStack(alignment: .leading, spacing: 2) {
                Text("\(WorkRole.agentName(s.role)): \(ModelNames.friendly(s.model))").font(AppFont.label).lineLimit(1)
                Text(ActivityText.plain(titles.isEmpty ? status : titles.joined(separator: ", ") + " · " + status))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            .layoutPriority(1)
            Spacer(minLength: AppSpacing.md)
            StatusDot(status: s.status)
        }
    }
}

/// What the owner asked for, as it was written.
struct WorkRequestCard: View {
    let detail: WorkDetail

    var body: some View {
        WorkSection(title: "What you asked for") {
            Group {
                if detail.work.objective.isEmpty {
                    Text("No description was recorded.").foregroundStyle(.secondary)
                } else {
                    MarkdownText(text: detail.work.objective)
                }
            }
            .font(AppFont.body)
            .textSelection(.enabled)
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// The master's closing report, once the commission is delivered.
struct WorkFinalReport: View {
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    @Environment(\.appTheme) private var theme

    var body: some View {
        if let report = WorkReport.final(controller.feed.entries, phase: detail.work.phase) {
            WorkSection(title: "Summary") {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    Label("Delivered.", systemImage: "flag.checkered")
                        .font(AppFont.label).foregroundStyle(theme.good)
                    MarkdownText(text: ActivityText.plain(report.body.isEmpty ? report.title : report.body)).textSelection(.enabled)
                    Text("The deliverable is left for you to review and merge.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                .padding(AppSpacing.xl)
            }
        }
    }
}
