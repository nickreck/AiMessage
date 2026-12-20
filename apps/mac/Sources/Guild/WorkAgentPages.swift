import AgentKit
import SwiftUI

/// The master's page: the plan as it takes shape, what the master is thinking right now, the pieces it made,
/// its questions and the ledger entries it sent or received.
struct WorkMasterPage: View {
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let openChat: () -> Void

    private var readOnly: Bool { detail.work.isReadOnly }

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            LiveBox(controller: controller, detail: detail, openPlannerChat: openChat, only: detail.work.managerSession)
            PlanCard(controller: controller, detail: detail, readOnly: readOnly)
            if let board = detail.board { PiecesCard(controller: controller, board: board, readOnly: readOnly) }
            WholeChangeReviewCard(controller: controller)
            QuestionsSection(controller: controller)
            FeedCard(controller: controller, title: "Master's ledger", include: WorkLedger.manager,
                     emptyText: "Nothing yet. What the master sends and receives appears here.")
        }
    }
}

/// One journeyman's page. With pieces it is the piece: the task, the criteria it is held to, the files it may
/// touch, the inspector's reviews, what the builder is thinking and the ledger entries about it. Without
/// pieces the plan is the task.
struct WorkJourneymanPage: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    /// The piece this page is about; nil for the single journeyman of a commission without pieces.
    let pieceID: String?
    let openChat: () -> Void

    private var piece: PieceRow? { pieceID.flatMap { detail.board?.piece($0) } }
    private var readOnly: Bool { detail.work.isReadOnly }

    private var session: String {
        if let piece, !piece.builderSession.isEmpty { return piece.builderSession }
        return pieceID == nil ? (detail.sessions.first { $0.role == "worker" }?.id ?? detail.work.workerSession) : ""
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            if let piece, let board = detail.board {
                task(piece, board: board)
                PieceReviewBlock(controller: controller, piece: piece)
            } else if pieceID == nil {
                plan
            } else {
                Text("This task is no longer part of the plan.").font(AppFont.body).foregroundStyle(.secondary)
            }
            if session.isEmpty {
                Text("No journeyman has started on this yet.").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                LiveBox(controller: controller, detail: detail, openPlannerChat: openChat, only: session)
            }
            FeedCard(controller: controller, title: "Journeyman's ledger",
                     include: { entries in pieceID.map { WorkLedger.piece(entries, id: $0) } ?? WorkLedger.worker(entries) },
                     emptyText: "Nothing yet. What this journeyman sends and receives appears here.")
        }
    }

    private func task(_ piece: PieceRow, board: PieceBoard) -> some View {
        WorkSection(title: piece.title) {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                HStack(spacing: AppSpacing.sm) {
                    TonePill(text: board.statusText(piece), tone: PieceText.tone(piece.status))
                    TonePill(text: piece.kindText, tone: .quiet)
                    Text(piece.builderText).font(AppFont.meta).foregroundStyle(.secondary)
                }
                if !piece.costText.isEmpty {
                    Text(piece.costText).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                }
                let needs = board.dependsText(piece)
                if !needs.isEmpty && !piece.isFinished { Text(needs).font(AppFont.meta).foregroundStyle(.tertiary) }
                list("Criteria it has to meet", piece.acceptance, symbol: "checkmark.circle")
                list("Where it may work", piece.scope, symbol: "folder", mono: true)
                if !piece.problem.isEmpty {
                    Text(ActivityText.plain(piece.problem)).font(AppFont.meta).foregroundStyle(theme.bad)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if !readOnly && piece.canRetry {
                    Button("Try again") { Task { await model.retryPiece(controller.workID, piece: piece.id) } }.controlSize(.small)
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder
    private func list(_ title: String, _ items: [String], symbol: String, mono: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Text(title).font(AppFont.label)
            if items.isEmpty {
                Text("None were set.").font(AppFont.meta).foregroundStyle(.secondary)
            }
            ForEach(items, id: \.self) { item in
                HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                    Image(systemName: symbol).foregroundStyle(.secondary).accessibilityHidden(true)
                    Text(item).font(mono ? AppFont.codeMeta : AppFont.body).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private var plan: some View {
        WorkSection(title: "The task") {
            Group {
                if let plan = detail.plan {
                    MarkdownText(text: plan.body)
                } else {
                    Text("There is no plan yet.").foregroundStyle(.secondary)
                }
            }
            .font(AppFont.body).textSelection(.enabled)
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// The pull request the commission delivered. Its own page follows with the PR lifecycle.
struct WorkPullRequestPage: View {
    @ObservedObject var controller: WorkController
    let detail: WorkDetail

    var body: some View { DeliverableCard(controller: controller, detail: detail) }
}
