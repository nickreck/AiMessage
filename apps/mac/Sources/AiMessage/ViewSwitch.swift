import AgentKit
import SwiftUI

/// The window header's switch between the Factory and Developer views: a two-segment capsule with a
/// sliding thumb. It sits beside the sidebar toggle, so it is there in both views and in every theme.
struct ViewSwitch: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Namespace private var thumb
    @State private var hovered: ViewMode?

    private static let spring = Animation.spring(response: 0.32, dampingFraction: 0.82)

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
        .animation(reduceMotion ? nil : Self.spring, value: model.viewMode)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("View")
        .padding(.horizontal, AppSpacing.sm)
        .frame(maxHeight: .infinity)
    }

    private func segment(_ mode: ViewMode, theme: AppTheme) -> some View {
        let selected = model.viewMode == mode
        return Button { model.setViewMode(mode) } label: {
            HStack(spacing: AppSpacing.xs) {
                Image(systemName: mode.symbol).font(.system(size: 11, weight: .semibold))
                Text(mode.title).font(.system(size: 12, weight: .medium))
            }
            .foregroundStyle(selected ? theme.onAccent : Color.primary.opacity(0.8))
            .padding(.horizontal, AppSpacing.lg)
            .frame(height: 24)
            .background {
                if selected {
                    Capsule().fill(theme.accent).matchedGeometryEffect(id: "thumb", in: thumb)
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
