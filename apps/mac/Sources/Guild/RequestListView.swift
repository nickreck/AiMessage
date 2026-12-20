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

/// A progress ring with a letter (or a bolt, for a quick fix) in the middle. A finished request has a full grey ring. Once the
/// draft is ready the letter becomes the pull request icon, and the ring turns green when it can be merged.
struct RequestRing: View {
    @Environment(\.appTheme) private var theme
    let item: RequestItem
    var size: CGFloat = 34

    private var showsPullRequest: Bool {
        !item.isFinished && (item.ringStage == .draftReady || item.ringStage == .readyToMerge)
    }

    var body: some View {
        ZStack {
            Circle().stroke(Color.primary.opacity(0.14), lineWidth: 3)
            if let progress = item.progress, !item.isFinished {
                Circle().trim(from: 0, to: max(0.02, progress))
                    .stroke(item.ringStage == .readyToMerge ? theme.good : theme.accent, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            if item.isFast {
                Image(systemName: "bolt.fill").font(AppFont.system(size: 11, weight: .semibold)).foregroundStyle(item.isFinished ? Color.secondary : theme.accent)
            } else if showsPullRequest {
                Image(systemName: "arrow.triangle.pull").font(AppFont.system(size: 11, weight: .semibold)).foregroundStyle(Color.primary)
            } else {
                Text(item.monogram).font(AppFont.system(size: 13, weight: .semibold, design: .rounded))
                    .foregroundStyle(item.isFinished ? Color.secondary : Color.primary)
            }
        }
        .padding(2)
        .frame(width: size, height: size)
        .accessibilityHidden(true)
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
