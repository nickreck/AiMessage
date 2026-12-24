import AgentKit
import SwiftUI

/// The page a commission opens on: what was asked, how far it is, who is working on it and what it costs,
/// with what needs the owner first.
struct WorkOverviewPage: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    /// The header's summary of the detail and the ledger, made once per change by the controller.
    let summary: RequestSummary
    @Environment(\.appTheme) private var theme

    @State private var level = 5
    /// The fine-tuned dials of the job; nil when it follows its preset.
    @State private var dials: WorkDials?
    @State private var detailsOpen = SnapshotFixture.openAll

    private var readOnly: Bool { detail.work.isReadOnly }

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            notices
            decisions(detail)
            overlaps(detail)
            if !readOnly { RelatedWorkSection(itemID: detail.work.id, repo: detail.work.repo) }
            waitingOnPlanner(detail)
            prompt
            progress
            agents
            SpendCard(controller: controller, detail: detail, summary: summary)
            finalReport(detail)
            involvement(detail)
            details(detail)
        }
        .onChange(of: detail.level) { _, new in level = new }
        .onChange(of: detail.dials) { _, new in dials = new }
        .onAppear {
            level = detail.level
            dials = detail.dials
        }
    }

    // MARK: Prompt, progress, agents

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

    /// The bar is pieces merged over all pieces, or where the phase sits when there are no pieces.
    private var progress: some View {
        let fraction = RequestList.fraction(phase: detail.work.phase, pieces: detail.pieces, closed: detail.work.closed)
        return WorkSection(title: "Progress", trailing: {
            if let pieces = detail.pieces { Text(pieces.text).font(AppFont.meta).foregroundStyle(.secondary) }
        }) {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                if let fraction {
                    ProgressView(value: fraction).tint(theme.accent)
                        .accessibilityLabel("Progress")
                        .accessibilityValue("\(Int((fraction * 100).rounded())) percent")
                }
                PhaseStepper(model: WorkStepper(phase: detail.work.phase, paused: detail.work.paused, closed: detail.work.closed))
            }
            .padding(AppSpacing.xl)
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

    // MARK: Decisions

    @ViewBuilder
    private var notices: some View {
        ForEach(WorkNeeds.notices(controller.feed.entries, after: controller.dismissedNotice), id: \.id) { e in
            let violation = e.kind == "violation"
            let cause = violation ? "The master tried to change files and was stopped" : WorkNeeds.noticeTitle(e)
            HStack(alignment: .top, spacing: AppSpacing.lg) {
                Image(systemName: violation ? "lock.trianglebadge.exclamationmark" : "exclamationmark.triangle.fill")
                    .foregroundStyle(violation ? theme.bad : theme.wait)
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Text(cause).fontWeight(.semibold)
                    Text(e.body.isEmpty && !e.title.isEmpty && e.title != cause ? e.title : e.body).font(AppFont.body).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    loopRounds(e)
                    HStack {
                        if !(controller.detail?.work.managerSession ?? "").isEmpty {
                            Button("Open master chat") { model.openSession(controller.detail?.work.managerSession ?? "") }
                        }
                        Button("Dismiss") { controller.dismissedNotice = max(controller.dismissedNotice, e.id) }
                    }
                    .controlSize(.small)
                }
                Spacer(minLength: 0)
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background((violation ? theme.bad : theme.wait).opacity(0.12), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        }
    }

    /// The recent rounds of a loop the guard stopped, and a pointer to the decision that waits for you.
    @ViewBuilder
    private func loopRounds(_ e: WorkEntry) -> some View {
        let rounds = WorkSupervision.loopRounds(e)
        if WorkSupervision.isLoop(e) {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                if let n = WorkSupervision.loopRoundCount(e) {
                    Text("\(n) rounds in a row without any new work").font(AppFont.meta).foregroundStyle(.secondary)
                }
                ForEach(Array(rounds.enumerated()), id: \.offset) { _, line in
                    Text(ActivityText.plain(line)).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(3)
                }
                if !readOnly, !WorkNeeds.items(controller.detail?.openItems ?? []).isEmpty {
                    Text("Your decision is asked for under Decisions.").font(AppFont.meta).fontWeight(.medium)
                }
            }
        }
    }

    /// Counters the orchestrator keeps, closed until asked for.
    @ViewBuilder
    private func details(_ detail: WorkDetail) -> some View {
        if let health = detail.health {
            DisclosureGroup("Details", isExpanded: $detailsOpen) {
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

    @ViewBuilder
    private func decisions(_ detail: WorkDetail) -> some View {
        let items = readOnly ? [] : WorkNeeds.items(detail.openItems)
        if !items.isEmpty {
            WorkSection(title: "Decisions") {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    ForEach(items, id: \.id) { e in
                        DecisionCard(controller: controller, entry: e)
                    }
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    /// Other commissions and errands in the repo that change the same files.
    @ViewBuilder
    private func overlaps(_ detail: WorkDetail) -> some View {
        if !readOnly && !detail.overlaps.isEmpty {
            WorkSection(title: "Overlapping work") {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    ForEach(detail.overlaps, id: \.id) { o in
                        VStack(alignment: .leading, spacing: AppSpacing.sm) {
                            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                                Text(OverlapText.name(o)).font(AppFont.label)
                                TonePill(text: OverlapText.kindLabel(o), tone: .quiet)
                            }
                            Text(OverlapText.detail(o, audience: model.audience))
                                .font(AppFont.meta).foregroundStyle(.secondary).textSelection(.enabled)
                        }
                    }
                }
                .padding(AppSpacing.xl)
                .frame(maxWidth: .infinity, alignment: .leading)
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

    /// Builder questions the planner has not answered. They wait on the planner, so they are not decisions for you.
    @ViewBuilder
    private func waitingOnPlanner(_ detail: WorkDetail) -> some View {
        if !readOnly && !detail.openConsults.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                Label("The builder is waiting on the master", systemImage: "bubble.left.and.bubble.right").font(AppFont.label)
                ForEach(detail.openConsults, id: \.id) { c in
                    HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                        let kind = WorkConsult.kindLabel(c.consultKind)
                        if !kind.isEmpty { TonePill(text: kind, tone: .quiet) }
                        Text(c.consultQuestion).font(AppFont.body).foregroundStyle(.secondary).lineLimit(3)
                    }
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
        }
    }

    // MARK: Involvement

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
