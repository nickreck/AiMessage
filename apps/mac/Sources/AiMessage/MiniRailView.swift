import AgentKit
import AppKit
import SwiftUI

/// The Factory view's sidebar at rest: a slim rail instead of the request list. New request on top, one ring per
/// request in the list's order, Analytics and Settings at the bottom. HoverRail draws it, and swaps it for the request list
/// while the pointer is on the panel.
struct MiniRailView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    var body: some View {
        VStack(spacing: 0) {
            MiniRailButton(symbol: "square.and.pencil", title: "New request", tip: model.tip("New request", "new")) { model.newRequest() }
                .padding(.top, AppSpacing.md).padding(.bottom, AppSpacing.md)
            Divider().padding(.horizontal, AppSpacing.xl)
            ScrollView {
                VStack(spacing: AppSpacing.sm) {
                    ForEach(MiniRail.items(model.requestLayout)) { item in MiniRailRequest(item: item) }
                }
                .padding(.vertical, AppSpacing.md)
                .frame(maxWidth: .infinity)
            }
            .scrollIndicators(.hidden)
            Divider().padding(.horizontal, AppSpacing.xl)
            VStack(spacing: AppSpacing.xs) {
                MiniRailButton(symbol: "chart.xyaxis.line", title: "Analytics", tip: model.tip("Analytics", "analytics")) { model.present(.analytics) }
                MiniRailButton(symbol: "gearshape", title: "Settings", tip: model.tip("Settings", "settings")) { model.openSettings?() }
            }
            .padding(.top, AppSpacing.md).padding(.bottom, AppSpacing.lg)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(theme.isSystem ? Color.clear : theme.surface)
        .onChange(of: model.requestItems) { _, _ in model.updateBadge() }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Requests")
    }
}

/// The wash behind a rail icon: the accent tint when selected, a light wash under the pointer.
private struct MiniRailHighlight: View {
    @Environment(\.appTheme) private var theme
    let selected: Bool
    let hovering: Bool

    var body: some View {
        RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
            .fill(selected ? theme.accent.opacity(0.22) : (hovering ? Color.primary.opacity(0.07) : Color.clear))
            .appAnimation(AppMotion.select, value: selected)
            .appAnimation(AppMotion.hover, value: hovering)
    }
}

/// An action as one icon: New request, Analytics, Settings.
private struct MiniRailButton: View {
    @Environment(\.appTheme) private var theme
    let symbol: String
    let title: String
    let tip: String
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 16, weight: .regular))
                .foregroundStyle(Color.secondary)
                .frame(width: 40, height: 36)
                .background(MiniRailHighlight(selected: false, hovering: hovering))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help(tip)
        .accessibilityLabel(title)
    }
}

/// One request: its progress ring (a letter, or a bolt for a quick fix), a red dot when it needs you, highlighted when selected.
private struct MiniRailRequest: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let item: RequestItem
    @State private var hovering = false

    var body: some View {
        let selected = model.selectedID == item.id
        Button { model.openItem(item.id); model.collapseRail() } label: {
            RequestRing(item: item)
                .frame(width: 40, height: 40)
                .overlay(alignment: .topTrailing) {
                    if item.showsDot {
                        Circle().fill(theme.bad).frame(width: 9, height: 9)
                            .overlay(Circle().stroke(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.surface, lineWidth: 1.5))
                            .offset(x: -1, y: 2)
                            .accessibilityHidden(true)
                    }
                }
                .frame(width: 44, height: 44)
                .background(MiniRailHighlight(selected: selected, hovering: hovering))
                .opacity(item.isFinished ? 0.55 : 1)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help(MiniRail.tooltip(item, projectTitle: item.project.isEmpty ? "" : model.projectTitle(item.project)))
        .contextMenu { RequestMenu(id: item.id) }
        .accessibilityLabel(item.title)
        .accessibilityValue(MiniRail.accessibilityValue(item))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// The Factory sidebar: ONE view with ONE hover region that is the panel itself. At rest it is the 56pt mini rail; with the
/// pointer on it for a moment it grows to the full request list over the page (an overlay on the split view, so the page does
/// not move). Collapsed and expanded are the same view at two widths, so moving from the rail into the list never leaves
/// the region, and no second view writes a shared hover flag (exit and enter events across two views arrive out of order).
struct HoverRail: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    var body: some View {
        let expanded = model.railExpanded
        ZStack {
            if expanded { RequestSidebar().transition(.opacity) } else { MiniRailView().transition(.opacity) }
        }
        .frame(width: expanded ? AppLayout.sidebarIdeal : MiniRail.closedWidth)
        .frame(maxHeight: .infinity)
        .background(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.surface)
        .clipped()
        .overlay(alignment: .trailing) { Rectangle().fill(theme.border).frame(width: 1) }
        .shadow(color: .black.opacity(expanded ? 0.2 : 0), radius: 12, x: 2, y: 0)
        .contentShape(Rectangle())
        .onHover { model.railPointer($0) }
        .accessibilityElement(children: .contain)
    }
}
