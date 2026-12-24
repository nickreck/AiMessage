import AgentKit
import SwiftUI

/// What a signed-in Mac sends the Guild cloud every 5 minutes, as it would send it now: one plain line per field, when
/// it was last sent while signed in, and the exact report for engineers. Shared by the setup wizard's Cloud step and
/// Settings > Cloud sync.
struct UsageStatisticsView: View {
    /// Whose eyes: an engineer also gets the exact report.
    let audience: UserAudience
    /// What is sent, when, why, and what never is: the text around the view.
    static let explanation = "While you are signed in, this Mac sends the Guild project a few facts about how you use Guild every 5 minutes: counts, version numbers, the agents you use and estimated spend, as listed here. It also sends the grade, model, cost and time of each piece you finish, so the Guild cloud can learn better estimates for everyone. They show how many people use Guild, which versions they run and roughly what it costs. Nothing you write, no names, no project or file names, no code and no secrets. Signing out stops it."
    @EnvironmentObject var model: AppModel
    @ObservedObject private var cloud = AppModel.shared.cloudSync
    @State private var preview: UsageReportPreview?
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if let preview {
                let sections = preview.sections(audience: audience)
                rows(preview.report.rows() + (preview.costHistory?.rows() ?? []))
                if sections.showsLastSent {
                    LabeledContent("Last sent", value: preview.lastSentText())
                }
                if sections.showsExactReport {
                    DisclosureGroup("Exact report") {
                        MonoText(text: preview.exactReport).frame(minHeight: 120, maxHeight: 240)
                            .defaultScrollAnchor(.topLeading, for: .alignment)
                    }
                }
                if sections.showsExampleCostRecord, let example = preview.exampleCostRecord {
                    DisclosureGroup("Example cost record") {
                        MonoText(text: example).frame(minHeight: 120, maxHeight: 240)
                            .defaultScrollAnchor(.topLeading, for: .alignment)
                    }
                }
            } else if !error.isEmpty {
                ErrorLine(text: error)
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .font(AppFont.body)
        .task(id: cloud.status?.signedIn) { await load() }
    }

    private func rows(_ rows: [UsageReportRow]) -> some View {
        Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: AppSpacing.lg, verticalSpacing: AppSpacing.xs) {
            ForEach(rows) { row in
                GridRow {
                    Text(row.label).foregroundStyle(.secondary)
                    Text(row.value).textSelection(.enabled)
                }
            }
        }
    }

    private func load() async {
        do {
            preview = try await UsageReportPreview.load(from: model.client)
            error = ""
        } catch {
            if Task.isCancelled { return }
            preview = nil // an old report would read as what is sent now
            self.error = CloudSyncModel.words(error)
        }
    }
}
