import AgentKit
import SwiftUI

/// One card of the commission page's overview, as `WorkSections` lists them. Each card is short; a click on it or on
/// one of its rows opens the full view in the inspector (`WorkInspectorPanel`).
struct WorkSectionView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    /// The header's summary of the detail and the ledger, made once per change by the controller.
    let summary: RequestSummary
    let section: WorkSectionID
    @Environment(\.appTheme) private var theme

    var body: some View {
        switch section {
        case .needsYou: WorkNeedsSection(controller: controller, detail: detail)
        case .deliverable: deliverable
        case .work: work
        case .spend: spend
        case .links: links
        }
    }

    // MARK: Deliverable

    private var deliverable: some View {
        WorkSection(title: "Deliverable") {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(controller.deliverableRows.enumerated()), id: \.element) { i, row in
                    if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                    WorkOverviewRow(controller: controller, target: row) { deliverableRow(row) }
                }
            }
        }
    }

    @ViewBuilder
    private func deliverableRow(_ row: WorkInspector) -> some View {
        switch row {
        case .pullRequest(let project):
            if let pr = controller.pullRequests.first(where: { $0.project == project }) {
                deliverableLine(WorkDeliverableLine(pr), project: controller.pullRequests.count > 1 ? model.projectTitle(project) : nil)
            }
        default:
            summaryRow
        }
    }

    private var summaryRow: some View {
        let lines = controller.pullRequests.isEmpty ? fallbackLines : []
        let prFailed = !detail.work.isReadOnly && WorkNeeds.items(detail.openItems).contains(where: PieceDecisions.isPRFailed)
        let report = WorkReport.final(controller.feed.entries, phase: detail.work.phase)
        return VStack(alignment: .leading, spacing: AppSpacing.sm) {
            if prFailed && controller.pullRequests.isEmpty && lines.isEmpty {
                Label("The pull request could not be opened. Nothing was lost.", systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(theme.wait)
            }
            ForEach(Array(lines.enumerated()), id: \.offset) { _, line in deliverableLine(line, project: nil) }
            if let report {
                Label {
                    Text(ActivityText.plain(report.body.isEmpty ? report.title : report.body)).lineLimit(2)
                } icon: { Image(systemName: "flag.checkered").foregroundStyle(theme.good) }
            }
        }
    }

    private func deliverableLine(_ line: WorkDeliverableLine, project: String?) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            HStack(spacing: AppSpacing.sm) {
                Text(line.title).font(AppFont.label)
                TonePill(text: line.state, tone: tone(line.state))
            }
            if let project { Text(project).font(AppFont.meta).foregroundStyle(.secondary) }
            if let checks = line.checks { Text(checks).font(AppFont.meta).foregroundStyle(.secondary) }
            if let next = line.next { Text(next).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
        }
    }

    /// Until the daemon has read the pull requests: the ones the detail names, then the links the ledger recorded.
    private var fallbackLines: [WorkDeliverableLine] {
        if !detail.deliverables.isEmpty { return detail.deliverables.map(WorkDeliverableLine.init) }
        return Deliverables.from(sessions: detail.sessions.map(\.json), entries: controller.feed.entries)
            .map { WorkDeliverableLine(title: $0.label, state: "Ready for your review", checks: nil, next: nil) }
    }

    private func tone(_ state: String) -> Tone {
        switch state {
        case "Merged": return .good
        case "Closed without merging", "Draft": return .quiet
        default: return .wait
        }
    }

    // MARK: The work

    private var work: some View {
        WorkSection(title: "The work", trailing: {
            if let board = detail.board { Text(board.summary).font(AppFont.meta).foregroundStyle(.secondary) }
        }) {
            VStack(alignment: .leading, spacing: 0) {
                if detail.board?.stale == true {
                    Label("The plan changed after these pieces were made. They update when the master sends them again.",
                          systemImage: "exclamationmark.triangle").font(AppFont.meta).foregroundStyle(theme.wait)
                        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
                    Divider()
                }
                ForEach(Array(controller.workRows.enumerated()), id: \.element) { i, row in
                    if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                    WorkOverviewRow(controller: controller, target: row) { workRow(row) }
                }
            }
        }
    }

    @ViewBuilder
    private func workRow(_ row: WorkInspector) -> some View {
        switch row {
        case .request:
            line("What you asked for", detail: detail.work.objective.isEmpty ? "No description was recorded." : detail.work.objective)
        case .plan:
            line("Plan", detail: WorkSections.planLine(current: detail.plan, proposed: detail.proposed))
        case .piece(let id):
            if let board = detail.board, let piece = board.piece(id) {
                line(piece.title, detail: piece.builderText + (piece.overridden ? " (your choice)" : "")) {
                    TonePill(text: board.statusText(piece), tone: PieceText.tone(piece.status)).help(board.waitingHelp(piece))
                }
            }
        case .wholeReview:
            if let review = PieceReview.wholeChange(controller.feed.entries) {
                line("Review of the whole change", detail: review.summary) {
                    TonePill(text: review.verdictText, tone: ReviewText.tone(review.verdict))
                }
            }
        case .deliverables, .pullRequest, .agents, .agent, .spend, .activity, .questions, .bugs:
            EmptyView()
        }
    }

    private func line(_ title: String, detail: String, @ViewBuilder trailing: () -> some View = { EmptyView() }) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(AppFont.label).lineLimit(1)
                if !detail.isEmpty { Text(ActivityText.plain(detail)).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1) }
            }
            .layoutPriority(1)
            Spacer(minLength: AppSpacing.md)
            trailing()
        }
    }

    // MARK: Spend

    private var spend: some View {
        WorkSection(title: "Spend") {
            WorkOverviewRow(controller: controller, target: .spend) {
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    Text(summary.spendLine.isEmpty ? "Nothing spent yet" : summary.spendLine)
                        .font(AppFont.label.monospacedDigit())
                    if let fraction = summary.spendFraction {
                        ProgressView(value: fraction)
                            .tint((detail.capPercent ?? 0) >= 100 ? theme.bad : ((detail.capPercent ?? 0) >= 80 ? theme.wait : theme.accent))
                            .controlSize(.small)
                            .accessibilityLabel("Budget used")
                    } else {
                        Text("No budget is set for this commission.").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    // MARK: Links

    private var links: some View {
        HStack(spacing: AppSpacing.md) {
            ForEach(WorkSections.links, id: \.self) { target in
                let count = linkCount(target)
                Button { controller.inspect(target) } label: {
                    HStack(spacing: AppSpacing.xs) {
                        Text(target.title)
                        if let count { Text("\(count)").monospacedDigit().foregroundStyle(.secondary) }
                    }
                }
                .buttonStyle(.bordered)
                .tint(controller.panel?.inspector?.opens(from: target) == true ? theme.accent : nil)
                .accessibilityLabel(count.map { "\(target.title), \($0)" } ?? target.title)
            }
            Spacer(minLength: 0)
            if controller.questions.summary.waiting > 0 {
                TonePill(text: "\(controller.questions.summary.waiting) question\(controller.questions.summary.waiting == 1 ? "" : "s") waiting", tone: .wait)
            }
        }
    }

    private func linkCount(_ target: WorkInspector) -> Int? {
        switch target {
        case .agents: return controller.agentLines.count
        case .questions: return controller.questions.items.count
        case .bugs: return controller.bugs.bugs.count
        default: return nil
        }
    }
}

/// A row or card of the overview that opens `target` in the inspector, marked while the inspector shows it.
struct WorkOverviewRow<Content: View>: View {
    @ObservedObject var controller: WorkController
    let target: WorkInspector
    @ViewBuilder let content: Content
    @Environment(\.appTheme) private var theme
    @State private var hovering = false

    private var selected: Bool { controller.panel == .inspector(target) }

    var body: some View {
        Button { controller.inspect(target) } label: {
            HStack(spacing: AppSpacing.md) {
                content.frame(maxWidth: .infinity, alignment: .leading)
                Image(systemName: "chevron.right").font(AppFont.meta).foregroundStyle(.tertiary).accessibilityHidden(true)
            }
            .font(AppFont.body)
            .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
            .contentShape(Rectangle())
            .background(selected ? theme.accent.opacity(0.12) : (hovering ? Color.primary.opacity(0.04) : Color.clear))
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .accessibilityHint("Shows the details")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
