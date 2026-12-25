import AgentKit
import SwiftUI

/// One section of the commission page: what `WorkSections` lists, drawn by the view that owns it.
struct WorkSectionView: View {
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    /// The header's summary of the detail and the ledger, made once per change by the controller.
    let summary: RequestSummary
    let section: WorkSectionID
    @Environment(\.appTheme) private var theme

    var body: some View {
        switch section {
        case .needsYou: WorkNeedsSection(controller: controller, detail: detail)
        case .deliverables: WorkDeliverablesSection(controller: controller, detail: detail)
        case .summary: finalReport(detail)
        case .wholeReview: WholeChangeReviewCard(controller: controller)
        case .work: WorkBlock(controller: controller, detail: detail)
        case .history: HistoryBlock(controller: controller, detail: detail, summary: summary)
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
