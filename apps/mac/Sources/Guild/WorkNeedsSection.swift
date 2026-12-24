import AgentKit
import SwiftUI

/// What needs the owner: the stall and violation notices, the decisions, a builder waiting on the master and
/// other work that changes the same files.
struct WorkNeedsSection: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    @Environment(\.appTheme) private var theme

    private var readOnly: Bool { detail.work.isReadOnly }

    var body: some View {
        VStack(alignment: .leading, spacing: 28) {
            notices
            decisions(detail)
            waitingOnPlanner(detail)
            overlaps(detail)
        }
    }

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
}
