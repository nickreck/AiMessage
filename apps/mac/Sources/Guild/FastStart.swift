import AgentKit
import SwiftUI

extension AppModel {
    /// Starts a quick fix: no planning, one cheap builder, in the background. On success it
    /// remembers the project and tells the owner where it shows. Conflicts, budget warnings and
    /// failures come back for the caller to show.
    func startFast(repo: String, text: String, model chosen: String = "", confirmBudget: Bool = false, attachments: [DraftAttachment] = [],
                   extraRepos: [String] = []) async -> CreateOutcome {
        let models = (try? await getJSON("/v1/models").list("models")) ?? []
        let builder = chosen.isEmpty ? PlannerChoices.fastLaneModel(models) : chosen
        let tool = builder.isEmpty ? "claude" : (models.first { $0.str("id") == builder }?.str("tool") ?? "claude")
        let outcome = await create(
            repo: repo, model: builder, tool: tool, name: FastStart.title(text),
            prompt: text, background: true, compare: false, confirmBudget: confirmBudget, role: "quick", attachments: attachments,
            extraRepos: extraRepos)
        if case .started = outcome {
            FastStartMemory.remember(project: repo)
            toast = "Errand started. It is in the work list."
        }
        return outcome
    }
}

enum FastStartMemory {
    static func remember(project: String, defaults: UserDefaults = .standard) {
        defaults.set(project, forKey: RequestMemory.projectKey)
        defaults.set(project, forKey: QuickStartMemory.repoKey)
    }

    static func project(names: [String], defaults: UserDefaults = .standard) -> String {
        FastStart.project(remembered: defaults.string(forKey: RequestMemory.projectKey),
                          fallback: defaults.string(forKey: QuickStartMemory.repoKey), names: names)
    }
}

/// A menu that reads as a button: quiet text with a chevron at rest, an outlined, tinted pill when hovered.
struct PickerChip<Items: View>: View {
    @Environment(\.appTheme) private var theme
    @State private var hovered = false
    let text: String
    let symbol: String?
    let help: String
    @ViewBuilder var items: Items

    var body: some View {
        Menu { items } label: {
            HStack(spacing: AppSpacing.xs) {
                if let symbol { Image(systemName: symbol).imageScale(.small) }
                Text(text).lineLimit(1).truncationMode(.middle)
                Image(systemName: "chevron.up.chevron.down").font(AppFont.system(size: 8, weight: .semibold)).foregroundStyle(.tertiary)
            }
            .font(AppFont.note)
            .foregroundStyle(hovered ? Color.primary : Color.secondary)
            .padding(.horizontal, AppSpacing.sm).padding(.vertical, 3)
            .background(
                RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                    .fill(hovered ? theme.accent.opacity(0.14) : Color.clear)
            )
            .overlay(
                RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                    .strokeBorder(hovered ? theme.accent.opacity(0.7) : Color.clear, lineWidth: 1)
            )
            .contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .onHover { hovered = $0 }
        .appAnimation(AppMotion.hover, value: hovered)
        .help(help)
        .accessibilityLabel(help)
    }
}
