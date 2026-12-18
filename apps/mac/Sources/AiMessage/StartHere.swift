import AgentKit
import SwiftUI

/// The Home with nothing active: the title, the one composer, three steps of how it goes,
/// and, when there is no project yet, the one thing to do first: add one.
struct StartHere<Below: View>: View {
    @State private var needsProject = false
    private let below: Below

    init(@ViewBuilder below: () -> Below) { self.below = below() }

    var body: some View {
        ScrollView {
            VStack(spacing: AppSpacing.wide) {
                VStack(spacing: AppSpacing.sm) {
                    Text("What do you want built?").font(.largeTitle.weight(.bold))
                    Text(subtitle).font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                HomeComposer(needsProject: $needsProject)
                steps
                below.padding(.top, AppSpacing.section)
            }
            .padding(AppSpacing.wide)
            .frame(maxWidth: ChatMetrics.maxWidth + 2 * AppSpacing.wide)
            .frame(maxWidth: .infinity, minHeight: 0)
            .padding(.top, 72)
        }
    }

    private var subtitle: String {
        needsProject
            ? "First, add the project you want built or changed."
            : "Say it in your own words. Plan first, or pick Quick fix for a small change."
    }

    // MARK: The three steps

    private var steps: some View {
        HStack(alignment: .top, spacing: AppSpacing.page) {
            ForEach(Array(HomeSteps.all.enumerated()), id: \.offset) { _, step in
                VStack(spacing: AppSpacing.sm) {
                    IconTile(symbol: step.symbol, size: 36).padding(.bottom, AppSpacing.xs)
                    Text(step.title).font(AppFont.label)
                    Text(step.detail).font(AppFont.meta).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .top)
            }
        }
        .padding(.top, AppSpacing.section)
    }
}
