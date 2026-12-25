import AgentKit
import SwiftUI

/// The settings of one commission, kept off its page: how involved the owner wants to be, and the work related to it.
struct CommissionSettingsSheet: View {
    @ObservedObject var controller: WorkController

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            SheetHeader(title: "Commission settings", subtitle: controller.detail?.work.title ?? "")
            if let detail = controller.detail {
                InvolvementSection(controller: controller, detail: detail)
                if !detail.work.isReadOnly { RelatedWorkSection(itemID: detail.work.id, repo: detail.work.repo) }
            }
        }
        .padding(AppSpacing.section)
        .frame(minWidth: 560)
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
