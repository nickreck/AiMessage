import AgentKit
import SwiftUI

/// The work itself: what was asked for, the plan, the agents inside it and the pieces. It starts folded once the commission
/// is delivered, behind one line that says where the pieces stand.
struct WorkBlock: View {
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    @State private var open: Bool

    init(controller: WorkController, detail: WorkDetail) {
        self.controller = controller
        self.detail = detail
        _open = State(initialValue: WorkPageStage(phase: detail.work.phase).workStartsOpen || SnapshotFixture.openAll)
    }

    private var stage: WorkPageStage { WorkPageStage(phase: detail.work.phase) }

    private var team: WorkTeam {
        WorkTeam.group(sessions: detail.sessions.map { (id: $0.id, role: $0.role) },
                       pieces: detail.board?.pieces.map { (id: $0.id, builder: $0.builderSession, reviewer: $0.reviewerSession) } ?? [])
    }

    var body: some View {
        if stage.workStartsOpen {
            content
        } else {
            OverviewCard {
                DisclosureGroup(isExpanded: $open) {
                    content.padding(.top, AppSpacing.lg)
                } label: {
                    HStack(spacing: AppSpacing.md) {
                        Text("The work").font(AppFont.section)
                        Text(detail.board?.summary ?? "").font(AppFont.meta).foregroundStyle(.secondary)
                        Spacer(minLength: 0)
                    }
                    .contentShape(Rectangle())
                    .onTapGesture { open.toggle() }
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    private var content: some View {
        let team = team
        return VStack(alignment: .leading, spacing: 28) {
            RequestCard(objective: detail.work.objective, startsOpen: stage.requestStartsOpen)
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                PlanCard(controller: controller, detail: detail, readOnly: detail.work.isReadOnly, startsOpen: stage.planStartsOpen)
                agents(team.master + team.workers)
            }
            if let board = detail.board {
                PiecesCard(controller: controller, detail: detail, board: board, team: team, readOnly: detail.work.isReadOnly)
            }
            if !team.others.isEmpty {
                WorkSection(title: "Other agents") { AgentRows(ids: team.others, detail: detail) }
            }
        }
    }

    @ViewBuilder
    private func agents(_ ids: [String]) -> some View {
        if ids.isEmpty {
            EmptyView()
        } else {
            OverviewCard { AgentRows(ids: ids, detail: detail) }
        }
    }
}

/// What the owner asked for, as it was written, folded once the plan is made.
private struct RequestCard: View {
    let objective: String
    @State private var open: Bool

    init(objective: String, startsOpen: Bool) {
        self.objective = objective
        _open = State(initialValue: startsOpen || SnapshotFixture.openAll)
    }

    var body: some View {
        OverviewCard {
            DisclosureGroup(isExpanded: $open) {
                Group {
                    if objective.isEmpty {
                        Text("No description was recorded.").foregroundStyle(.secondary)
                    } else {
                        MarkdownText(text: objective)
                    }
                }
                .font(AppFont.body)
                .textSelection(.enabled)
                .padding(.top, AppSpacing.lg)
                .frame(maxWidth: .infinity, alignment: .leading)
            } label: {
                Text("What you asked for").font(AppFont.section)
                    .contentShape(Rectangle())
                    .onTapGesture { open.toggle() }
            }
            .padding(AppSpacing.xl)
        }
    }
}

/// How the commission was made and what it cost, folded: the spend line stays on the label, and so does a waiting question.
struct HistoryBlock: View {
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let summary: RequestSummary
    @State private var open = SnapshotFixture.openAll

    var body: some View {
        let waiting = controller.questions.summary.waiting
        DisclosureGroup(isExpanded: $open) {
            VStack(alignment: .leading, spacing: 28) {
                SpendCard(controller: controller, detail: detail, summary: summary)
                FeedCard(controller: controller)
                QuestionsSection(controller: controller)
                WorkBugsSection(controller: controller)
            }
            .padding(.top, AppSpacing.xl)
        } label: {
            HStack(spacing: AppSpacing.md) {
                Text("History and spend").font(AppFont.section)
                Text(summary.spendLine.isEmpty ? "Nothing spent yet" : summary.spendLine)
                    .font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                if waiting > 0 { TonePill(text: "\(waiting) question\(waiting == 1 ? "" : "s") waiting", tone: .wait) }
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
            .onTapGesture { open.toggle() }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onAppear { controller.questionsOpen = true }
        .onDisappear { controller.questionsOpen = false }
    }
}
