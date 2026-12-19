import AgentKit
import SwiftUI

/// Home: the start screen. A title, the one composer and, in Job mode, its options under the box; when there is no project
/// yet, the one thing to do first: add one. Nothing else lives here: what is going on is in the rail, Needs you and History.
struct StartHere: View {
    @State private var needsProject = false

    var body: some View {
        ScrollView {
            VStack(spacing: AppSpacing.wide) {
                // A start screen, not a page that begins at the top: the box sits a fifth of the way down the window.
                // The gap follows the window, never the content, so a growing box cannot move it.
                Color.clear.frame(height: 0)
                    .containerRelativeFrame(.vertical) { height, _ in max(0, height * 0.16) }
                VStack(spacing: AppSpacing.sm) {
                    Text("What do you want built?").font(AppFont.style(.largeTitle).weight(.bold))
                    Text(subtitle).font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                HomeComposer(needsProject: $needsProject)
            }
            .padding(.horizontal, AppSpacing.wide).padding(.bottom, AppSpacing.wide)
            .readableColumn(ChatMetrics.maxWidth + 2 * AppSpacing.wide, fraction: 0.4, growth: 1.5, alignment: .center)
            .frame(maxWidth: .infinity, alignment: .top)
        }
    }

    private var subtitle: String {
        needsProject
            ? "First, add the project you want built or changed."
            : "Say it in your own words. Start a commission, or pick Errand for something quick."
    }
}
