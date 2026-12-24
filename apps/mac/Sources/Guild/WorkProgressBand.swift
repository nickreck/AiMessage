import AgentKit
import SwiftUI

/// Where the commission stands, pinned under the header: the work list's status sentence, the bar (pieces merged over
/// all pieces, or where the phase sits when there are no pieces) and the steps.
struct WorkProgressBand: View {
    let work: WorkItem
    let pieces: PieceProgress?
    @Environment(\.appTheme) private var theme

    var body: some View {
        let fraction = RequestList.fraction(phase: work.phase, pieces: pieces, closed: work.closed)
        let status = RequestList.item(work: work).status
        OverviewCard {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                Text(status).font(AppFont.label)
                if let fraction {
                    ProgressView(value: fraction).tint(theme.accent)
                        .accessibilityLabel("Progress")
                        .accessibilityValue("\(Int((fraction * 100).rounded())) percent")
                }
                PhaseStepper(model: WorkStepper(phase: work.phase, paused: work.paused, closed: work.closed))
            }
            .padding(AppSpacing.xl)
        }
    }
}
