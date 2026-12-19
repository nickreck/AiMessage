import AgentKit
import SwiftUI

/// The window header's switch between the Factory and Developer views: a two-segment capsule; the window
/// dissolves between the views (AppModel.dissolveWindow). It sits beside the sidebar toggle, so it is there in both views and in every theme.
struct ViewSwitch: View {
    @EnvironmentObject var model: AppModel
    @State private var hovered: ViewMode?

    var body: some View {
        let theme = model.theme
        HStack(spacing: 2) {
            ForEach(ViewMode.allCases, id: \.self) { mode in segment(mode, theme: theme) }
        }
        .padding(3)
        .background {
            if theme.isSystem {
                Capsule().fill(.thinMaterial)
            } else {
                Capsule().fill(theme.surface)
            }
        }
        .overlay(Capsule().strokeBorder(theme.border, lineWidth: 1))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("View")
        .padding(.horizontal, AppSpacing.sm)
        .frame(maxHeight: .infinity)
    }

    private func segment(_ mode: ViewMode, theme: AppTheme) -> some View {
        let selected = model.viewMode == mode
        return Button { model.setViewMode(mode) } label: {
            Image(systemName: mode.symbol)
                .font(AppFont.system(size: 12, weight: .semibold))
                .foregroundStyle(selected ? theme.onAccent : Color.primary.opacity(0.8))
                .frame(width: 30, height: 24)
            .background {
                if selected {
                    Capsule().fill(theme.accent)
                } else if hovered == mode {
                    Capsule().fill(Color.primary.opacity(0.08))
                }
            }
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { inside in hovered = inside ? mode : (hovered == mode ? nil : hovered) }
        .help(selected ? "\(mode.title) view" : model.tip("Switch to the \(mode.title) view", "developer"))
        .accessibilityLabel("\(mode.title) view")
        .accessibilityValue(selected ? "selected" : "not selected")
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
    }
}
