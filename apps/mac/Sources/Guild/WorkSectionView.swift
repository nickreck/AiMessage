import AgentKit
import SwiftUI

/// One section of the commission page: what `WorkSections` lists, drawn by the view that owns it.
struct WorkSectionView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    /// The header's summary of the detail and the ledger, made once per change by the controller.
    let summary: RequestSummary
    let section: WorkSectionID
    @Environment(\.appTheme) private var theme

    private var readOnly: Bool { detail.work.isReadOnly }

    var body: some View {
        switch section {
        case .needsYou: WorkNeedsSection(controller: controller, detail: detail)
        case .deliverables: WorkDeliverablesSection(controller: controller, detail: detail)
        case .summary: finalReport(detail)
        case .agents: agents
        case .request: prompt
        case .plan: PlanCard(controller: controller, detail: detail, readOnly: readOnly)
        case .pieces: if let board = detail.board { PiecesCard(controller: controller, board: board, readOnly: readOnly) }
        case .wholeReview: WholeChangeReviewCard(controller: controller)
        case .spend: SpendCard(controller: controller, detail: detail, summary: summary)
        case .activity: FeedCard(controller: controller)
        case .questions: QuestionsSection(controller: controller)
        case .bugs: WorkBugsSection(controller: controller)
        case .related: RelatedWorkSection(itemID: detail.work.id, repo: detail.work.repo)
        case .involvement: InvolvementSection(controller: controller, detail: detail)
        case .details: DetailsSection(health: detail.health)
        }
    }

    /// What the owner asked for, as it was written.
    private var prompt: some View {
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

    private var agents: some View {
        WorkSection(title: "Agents") {
            VStack(alignment: .leading, spacing: 0) {
                if detail.sessions.isEmpty {
                    Text("No agent is working on this commission.").font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                }
                ForEach(Array(detail.sessions.enumerated()), id: \.offset) { i, row in
                    if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                    if let s = model.session(row.id) ?? Session(row.json) { AgentRow(session: s, readOnly: detail.work.isReadOnly) }
                }
            }
        }
    }

    /// The planner's closing report, once the request is delivered.
    @ViewBuilder
    private func finalReport(_ detail: WorkDetail) -> some View {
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

/// How much the owner wants to decide; a change applies at once.
private struct InvolvementSection: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    @State private var level = 5
    /// The fine-tuned dials of the job; nil when it follows its preset.
    @State private var dials: WorkDials?

    private var readOnly: Bool { detail.work.isReadOnly }

    var body: some View {
        involvement(detail)
            .onChange(of: detail.level) { _, new in level = new }
            .onChange(of: detail.dials) { _, new in dials = new }
            .onAppear {
                level = detail.level
                dials = detail.dials
            }
    }

    private func involvement(_ detail: WorkDetail) -> some View {
        WorkSection(title: "How involved do you want to be?") {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                JobFormInvolvementControl(level: $level, dials: $dials, enabled: !readOnly) { new, fineTuned in
                    Task {
                        // The change is sent as soon as it is made; if it fails, the dials go back to what is stored.
                        if await !model.setAutonomy(controller.workID, level: new, dials: fineTuned) {
                            level = controller.detail?.level ?? level
                            dials = controller.detail?.dials
                        }
                    }
                }
                if !readOnly {
                    Text("A change applies at once. Decisions already waiting stay open.").font(AppFont.note).foregroundStyle(.tertiary)
                }
            }
            .padding(AppSpacing.xl)
        }
    }
}

/// Counters the orchestrator keeps, closed until asked for.
private struct DetailsSection: View {
    let health: WorkSupervision.Health?
    @State private var open = SnapshotFixture.openAll

    var body: some View {
        if let health {
            DisclosureGroup("Details", isExpanded: $open) {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    ForEach(Array(health.lines().enumerated()), id: \.offset) { _, line in
                        HStack {
                            Text(line.label).foregroundStyle(.secondary)
                            Spacer()
                            Text(line.value).monospacedDigit()
                        }
                    }
                }
                .font(AppFont.meta)
                .padding(.top, AppSpacing.sm)
            }
            .font(AppFont.meta)
        }
    }
}
