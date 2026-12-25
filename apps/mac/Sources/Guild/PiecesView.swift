import AgentKit
import SwiftUI

/// The plan graph of a request as a list of pieces: what each one is, who builds it, where it stands and
/// what it costs. The owner can change a piece's builder, run a stuck piece again or skip it.
struct PiecesCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let board: PieceBoard
    let team: WorkTeam
    let readOnly: Bool
    @State private var skipping: PieceRow?

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(alignment: .firstTextBaseline) {
                Text("Pieces").font(AppFont.section)
                Spacer()
                Text(board.summary).font(AppFont.meta).foregroundStyle(.secondary)
            }
            OverviewCard {
                VStack(alignment: .leading, spacing: 0) {
                    if board.stale {
                        Label("The plan changed after these pieces were made. They update when the master sends them again.",
                              systemImage: "exclamationmark.triangle").font(AppFont.meta).foregroundStyle(theme.wait)
                            .padding(AppSpacing.xl)
                        Divider()
                    }
                    ForEach(Array(board.pieces.enumerated()), id: \.element.id) { i, piece in
                        if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                        PieceRowView(controller: controller, detail: detail, board: board, piece: piece, agents: team.pieces[piece.id] ?? [], readOnly: readOnly) { skipping = piece }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        // The skill chips need the library's names; it is read here, where they show, once pieces have skills.
        .task(id: board.pieces.contains { !$0.skills.isEmpty }) {
            if model.skillLibrary.isEmpty, board.pieces.contains(where: { !$0.skills.isEmpty }) { await model.reloadSkills() }
        }
        .confirmationDialog(skipping.map { "Skip \u{201C}\($0.title)\u{201D}?" } ?? "Skip this piece?", isPresented: Binding(
            get: { skipping != nil }, set: { if !$0 { skipping = nil } }), titleVisibility: .visible, presenting: skipping) { piece in
            Button("Skip it", role: .destructive) {
                Task { await model.skipPiece(controller.workID, piece: piece.id) }
            }
            Button("Keep it", role: .cancel) {}
        } message: { piece in
            let others = board.dependents(of: piece.id)
            Text(others.isEmpty ? "What it has done so far is left behind."
                 : "What it has done so far is left behind, and \(PieceText.list(others)) will go ahead without it.")
        }
    }
}

/// What a piece was given to do and what the ledger says about it. Drawn only while the
/// piece's Details are open, so a folded piece does not read the ledger.
private struct PieceDetails: View {
    @ObservedObject var controller: WorkController
    let piece: PieceRow

    var body: some View {
        let entries = WorkFeedView.visible(WorkLedger.piece(controller.feed.entries, id: piece.id))
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            list("Criteria it has to meet", piece.acceptance, symbol: "checkmark.circle")
            list("Where it may work", piece.scope, symbol: "folder", mono: true)
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                Text("Activity").font(AppFont.label)
                if entries.isEmpty {
                    Text("Nothing yet. What this piece sends and receives appears here.").font(AppFont.meta).foregroundStyle(.secondary)
                } else {
                    FeedRows(rows: entries, answers: WorkConsult.answers(in: controller.feed.entries))
                }
            }
        }
        .padding(.top, AppSpacing.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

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
}

private struct PieceRowView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let board: PieceBoard
    let piece: PieceRow
    /// The session ids of the piece's builder and reviewer.
    let agents: [String]
    let readOnly: Bool
    let skip: () -> Void
    @State private var busy = false
    @State private var detailsOpen = SnapshotFixture.openAll

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            summary
            if !agents.isEmpty {
                Divider().padding(.leading, AppSpacing.xl)
                AgentRows(ids: agents, detail: detail)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
    }

    private var summary: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                Text(piece.title).font(AppFont.label).fixedSize(horizontal: false, vertical: true)
                    .layoutPriority(1)
                Spacer(minLength: AppSpacing.md)
                TonePill(text: board.statusText(piece), tone: PieceText.tone(piece.status))
                    .help(board.waitingHelp(piece))
            }
            HStack(spacing: AppSpacing.sm) {
                TonePill(text: piece.kindText, tone: .quiet)
                if !piece.gradeText.isEmpty { TonePill(text: piece.gradeText, tone: .quiet) }
                if !piece.breakdown.riskText.isEmpty && piece.breakdown.risk != "low" {
                    TonePill(text: piece.breakdown.riskText, tone: piece.breakdown.risk == "high" ? .bad : .wait)
                }
                Text(piece.builderText + (piece.overridden ? " (your choice)" : ""))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            if !piece.skills.isEmpty { skillChips }
            if !piece.costText.isEmpty {
                Text(piece.costText).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
            }
            let needs = board.dependsText(piece)
            if !needs.isEmpty && !piece.isFinished {
                Text(needs).font(AppFont.meta).foregroundStyle(.tertiary).fixedSize(horizontal: false, vertical: true)
            }
            PieceReviewBlock(controller: controller, piece: piece).padding(.top, AppSpacing.sm)
            PieceGradeDetail(piece: piece)
            if !piece.problem.isEmpty {
                Text(ActivityText.plain(piece.problem)).font(AppFont.meta).foregroundStyle(theme.bad)
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            if !readOnly && (piece.canReroute || piece.canRetry) {
                HStack(spacing: AppSpacing.md) {
                    if piece.canReroute { builderMenu }
                    if piece.canRetry {
                        Button("Try again") { run { await model.retryPiece(controller.workID, piece: piece.id) } }
                        Button("Skip…", action: skip)
                    }
                    if busy { ProgressView().controlSize(.small) }
                }
                .controlSize(.small)
                .disabled(busy)
            }
            DisclosureGroup("Details", isExpanded: $detailsOpen) { PieceDetails(controller: controller, piece: piece) }
                .font(AppFont.meta)
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// The skills this task's builder is given: small chips with the skill's name, and a lock for a read-only one.
    private var skillChips: some View {
        HStack(spacing: AppSpacing.sm) {
            ForEach(piece.skills, id: \.self) { id in
                let skill = model.skillLibrary.first { $0.id == id }
                HStack(spacing: 3) {
                    Image(systemName: skill?.readOnly == true ? "lock.fill" : "puzzlepiece.extension").font(AppFont.system(size: 9))
                    Text(skill?.name ?? id).lineLimit(1)
                }
                .font(AppFont.style(.caption).weight(.medium))
                .padding(.horizontal, 6).padding(.vertical, 1)
                .foregroundStyle(.secondary)
                .background(.quaternary.opacity(0.6), in: Capsule())
                .help(skill?.readOnly == true ? "Read-only skill" : "Skill")
                .accessibilityLabel((skill?.name ?? id) + (skill?.readOnly == true ? ", read-only skill" : ", skill"))
            }
        }
    }

    /// The builders routing considered for this piece, with what each would cost. Your choice sticks.
    private var builderMenu: some View {
        Menu("Change builder") {
            ForEach(piece.choices) { c in
                Button {
                    run { await model.routePiece(controller.workID, piece: piece.id, model: c.model, effort: c.effort) }
                } label: {
                    Text((c.current ? "\u{2713} " : "") + c.label)
                }
            }
        }
        .menuStyle(.borderlessButton).fixedSize()
        .help("Pick which builder takes this piece. Your choice is kept, even if the master changes the plan.")
    }

    private func run(_ work: @escaping () async -> Bool) {
        busy = true
        Task {
            _ = await work()
            busy = false
        }
    }
}

// MARK: - Decisions about pieces and delivery

/// A decision the factory asks for: a piece nobody can build, a piece that failed or clashed with other work,
/// or a pull request that could not be opened. The answer is a button that acts, not a typed reply.
struct PieceDecisionCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let entry: WorkEntry
    @State private var busy = false
    @State private var confirmSkip = false

    private var piece: PieceRow? { controller.detail?.board?.piece(PieceDecisions.pieceID(entry)) }
    private var isPR: Bool { PieceDecisions.isPRFailed(entry) }
    private var pieceID: String { PieceDecisions.pieceID(entry) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(theme.wait)
                Text(PieceDecisions.headline(entry, pieceTitle: piece?.title ?? "") ?? "A decision for you")
                    .fontWeight(.semibold).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            if let title = controller.detail?.work.title, !title.isEmpty {
                Text(title).font(AppFont.meta).foregroundStyle(.secondary)
            }
            if let reason = piece?.problem, !reason.isEmpty {
                Text(ActivityText.plain(reason)).font(AppFont.body).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            Text(helpText).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            HStack {
                Spacer()
                if !isPR && !pieceID.isEmpty {
                    Button("Skip it…") { confirmSkip = true }
                }
                Button(isPR ? "Try again" : "Try the piece again") { act() }
                    .buttonStyle(.borderedProminent)
            }
            .disabled(busy)
        }
        .padding(AppSpacing.xl)
        .background(theme.wait.opacity(0.12), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .confirmationDialog("Skip this piece?", isPresented: $confirmSkip, titleVisibility: .visible) {
            Button("Skip it", role: .destructive) { skip() }
            Button("Keep it", role: .cancel) {}
        } message: {
            let others = piece.flatMap { p in controller.detail?.board?.dependents(of: p.id) } ?? []
            Text(others.isEmpty ? "What it has done so far is left behind."
                 : "What it has done so far is left behind, and \(PieceText.list(others)) will go ahead without it.")
        }
    }

    private var helpText: String {
        switch entry.data.str("kind") {
        case "piece_blocked": return "Raise the budget or pick another builder under Pieces, then try again."
        case "merge_conflict": return "Trying again has a builder sort out the clash. You can also skip the piece."
        case "pr_failed": return "Nothing was lost. Fix the cause (for example, sign in to GitHub again) and try again."
        default: return "Trying again starts the piece over on a fresh builder. Skipping lets the pieces that need it go ahead without it."
        }
    }

    private func act() {
        busy = true
        Task {
            if isPR { await model.retryPullRequest(controller.workID) } else if !pieceID.isEmpty {
                await model.retryPiece(controller.workID, piece: pieceID)
            }
            busy = false
        }
    }

    private func skip() {
        guard !pieceID.isEmpty else { return }
        busy = true
        Task {
            await model.skipPiece(controller.workID, piece: pieceID)
            busy = false
        }
    }
}
