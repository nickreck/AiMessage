import AgentKit
import AppKit
import SwiftUI

/// The search box at the top of the list: a small rounded field like the one in Messages, not the big composer pill.
struct ListSearchField: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @Binding var text: String
    var focus: FocusState<Bool>.Binding
    /// Return: open the first match, or the row the arrow keys are on. The Factory list is the default.
    var onSubmit: (() -> Void)?

    var body: some View {
        HStack(spacing: AppSpacing.sm) {
            Image(systemName: "magnifyingglass").font(AppFont.system(size: 12)).foregroundStyle(.secondary).accessibilityHidden(true)
            TextField("Search", text: $text)
                .textFieldStyle(.plain)
                .font(AppFont.system(size: 13))
                .focused(focus)
                .focusEffectDisabled()
                .onExitCommand { text = ""; focus.wrappedValue = false }
                .onSubmit {
                    if let onSubmit { onSubmit(); focus.wrappedValue = false; return }
                    // Return opens the first match, or the row the arrow keys are on.
                    let ids = model.navLayout.ids
                    if model.selectedID.map({ ids.contains($0) }) != true { model.selectedID = ids.first }
                    if let id = model.selectedID { model.openItem(id) }
                    focus.wrappedValue = false
                }
            if !text.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(AppFont.system(size: 12)) }
                    .buttonStyle(.plain).foregroundStyle(.tertiary).accessibilityLabel("Clear search")
            }
        }
        .padding(.horizontal, AppSpacing.md).padding(.vertical, 5)
        .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous).fill(Color.primary.opacity(focus.wrappedValue ? 0.09 : 0.06)))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous).strokeBorder(focus.wrappedValue ? theme.accent.opacity(0.6) : Color.clear, lineWidth: 1))
        .contentShape(Rectangle())
        .onTapGesture { focus.wrappedValue = true }
        .appAnimation(AppMotion.hover, value: focus.wrappedValue)
    }
}

/// The circle of a request: the icon of the step it is in inside a ring. Every choice is made by `RequestItem.mark`.
struct RequestRing: View {
    @Environment(\.appTheme) private var theme
    let item: RequestItem
    var size: CGFloat = 34

    private static let line: CGFloat = 3

    private func color(_ role: RingColor) -> Color {
        switch role {
        case .accent: return theme.accent
        case .wait: return theme.wait
        case .good: return theme.good
        case .muted: return Color.secondary
        }
    }

    private var iconColor: Color {
        if item.mark.dimmed { return Color.secondary }
        return item.isFast ? theme.accent : Color.primary
    }

    var body: some View {
        ZStack {
            Circle().stroke(Color.primary.opacity(0.14), lineWidth: Self.line)
            ring
            Image(systemName: item.mark.symbol).font(AppFont.system(size: 11, weight: .semibold)).foregroundStyle(iconColor)
        }
        .padding(2)
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }

    @ViewBuilder private var ring: some View {
        switch item.mark.ring {
        case .progress:
            if let progress = item.progress {
                Circle().trim(from: 0, to: max(0.02, progress))
                    .stroke(theme.accent, style: StrokeStyle(lineWidth: Self.line, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
        case .full(let role):
            Circle().stroke(color(role), style: StrokeStyle(lineWidth: Self.line))
        case .spinning(let role):
            SpinningArc(color: color(role), line: Self.line)
        case .empty:
            EmptyView()
        }
    }
}

/// A short arc turning round the ring, like a loading indicator. With reduce motion on it stands still.
private struct SpinningArc: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let color: Color
    let line: CGFloat
    @State private var angle = 0.0

    var body: some View {
        Circle().trim(from: 0, to: 0.28)
            .stroke(color, style: StrokeStyle(lineWidth: line, lineCap: .round))
            .rotationEffect(.degrees(angle - 90))
            .onAppear {
                guard !reduceMotion else { return }
                withAnimation(.linear(duration: 1).repeatForever(autoreverses: false)) { angle = 360 }
            }
    }
}

/// The request's right-click menu: the request page's own (planned), or the quick fix's.
struct RequestMenu: View {
    @EnvironmentObject var model: AppModel
    let id: String

    var body: some View {
        if let workID = SidebarID.workID(id), let work = model.workItem(workID) {
            WorkMenu(work: work)
        } else if let fast = model.fastLane.first(where: { $0.id == id }) {
            FastLaneMenu(item: fast)
        }
    }
}

extension AppModel {
    /// What a request has cost so far across its agents; nil when nothing was priced.
    func requestSpend(id: String) -> Double? {
        if let workID = SidebarID.workID(id) {
            let costs = sessions.filter { $0.workID == workID }.compactMap { stats[$0.id]?.costUSD }
            return costs.isEmpty ? nil : costs.reduce(0, +)
        }
        return stats[id]?.costUSD
    }
}

/// Actions for a fast lane request: it is a quick agent run, so closing it is the one real action.
struct FastLaneMenu: View {
    @EnvironmentObject var model: AppModel
    let item: FastLaneItem

    var body: some View {
        Button("Open") { model.openSession(item.id) }
        if let url = model.session(item.id).flatMap({ $0.prURL.isEmpty ? nil : URL(string: $0.prURL) }) {
            Button("Open Deliverable") { NSWorkspace.shared.open(url) }
        }
        Divider()
        Button("Close") { model.close(item.id) }
    }
}
