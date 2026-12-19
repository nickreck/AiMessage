import AgentKit
import AppKit
import SwiftUI

/// The Factory view's left column, like the conversation list in Messages: a project filter and a compose button at the top,
/// a search field, then every request as one row. What needs you comes first, then the most recent; finished requests stay
/// below an "Earlier" heading, greyed. It is what the mini rail expands into on hover (HoverRail).
struct RequestSidebar: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @FocusState private var searchFocused: Bool

    /// What the list selects. A click or an arrow key shows the request on the right; a quick fix opens its chat.
    private var selection: Binding<String?> {
        Binding(
            get: { model.selectedID },
            set: { id in
                if id != nil { model.collapseRail() }
                guard let id, id != model.selectedID || model.open != nil else { return }
                if SidebarID.workID(id) != nil {
                    model.selectedID = id
                    model.open = nil
                    model.workPair = []
                } else {
                    model.openSession(id)
                }
            })
    }

    var body: some View {
        let layout = model.requestLayout
        List(selection: selection) {
            ForEach(layout.active) { item in row(item) }
            if !layout.earlier.isEmpty {
                Section {
                    ForEach(layout.earlier) { item in row(item) }
                    if layout.hiddenEarlier > 0 {
                        Button("Show more (\(layout.hiddenEarlier))") { model.earlierShown += RequestList.earlierPage }
                            .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                            .padding(.vertical, AppSpacing.xs)
                    }
                } header: {
                    Text("Earlier").font(.system(size: 11, weight: .semibold)).foregroundStyle(.secondary)
                }
            }
        }
        .listStyle(.sidebar)
        .scrollContentBackground(theme.isSystem ? .automatic : .hidden)
        .background(theme.isSystem ? Color.clear : theme.surface)
        .safeAreaInset(edge: .top, spacing: 0) { header }
        .overlay { if layout.isEmpty { emptyList } }
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in
            model.searchActive = on
            model.railFocus(on)
        }
        .onChange(of: model.query) { _, _ in model.earlierShown = RequestList.earlierPage }
        .onChange(of: model.requestItems) { _, _ in model.updateBadge() }
        .accessibilityLabel("Requests")
    }

    private func row(_ item: RequestItem) -> some View {
        RequestListRow(item: item)
            .tag(item.id)
            .contextMenu { RequestMenu(id: item.id) }
    }

    // MARK: Top of the list

    private var header: some View {
        VStack(spacing: AppSpacing.md) {
            HStack(spacing: AppSpacing.md) {
                ProjectFilterMenu()
                Spacer(minLength: 0)
                Button { model.newRequest(); model.collapseRail() } label: {
                    Image(systemName: "square.and.pencil")
                        .font(.system(size: 15, weight: .regular))
                        .frame(width: 28, height: 26)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(model.tip("New request", "new"))
                .accessibilityLabel("New request")
            }
            ListSearchField(text: $model.query, focus: $searchFocused)
        }
        .padding(.horizontal, AppSpacing.xl)
        .padding(.top, AppSpacing.md).padding(.bottom, AppSpacing.md)
        .background(theme.isSystem ? Color.clear : theme.surface)
    }

    @ViewBuilder
    private var emptyList: some View {
        let searching = !model.query.trimmingCharacters(in: .whitespaces).isEmpty
        if searching {
            Text("No requests match.").font(AppFont.body).foregroundStyle(.secondary)
        } else if !model.projectFilter.isEmpty {
            Text("No requests in this project yet.").font(AppFont.body).foregroundStyle(.secondary)
        } else {
            Text("No requests yet.").font(AppFont.body).foregroundStyle(.secondary)
        }
    }
}

/// "All projects" with a chevron: a menu of the projects. The choice is remembered.
private struct ProjectFilterMenu: View {
    @EnvironmentObject var model: AppModel

    private var title: String { model.projectFilter.isEmpty ? "All projects" : model.projectTitle(model.projectFilter) }

    var body: some View {
        Menu {
            Button { model.projectFilter = "" } label: {
                if model.projectFilter.isEmpty { Label("All projects", systemImage: "checkmark") } else { Text("All projects") }
            }
            if !model.projectNames.isEmpty { Divider() }
            ForEach(model.projectNames, id: \.self) { name in
                Button { model.projectFilter = name } label: {
                    if model.projectFilter == name { Label(model.projectTitle(name), systemImage: "checkmark") } else { Text(model.projectTitle(name)) }
                }
            }
        } label: {
            Text(title).font(.system(size: 13, weight: .semibold)).lineLimit(1)
        }
        .menuStyle(.borderlessButton)
        .fixedSize()
        .help("Show the requests of one project")
        .accessibilityLabel("Project filter")
        .accessibilityValue(title)
    }
}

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
            Image(systemName: "magnifyingglass").font(.system(size: 12)).foregroundStyle(.secondary).accessibilityHidden(true)
            TextField("Search", text: $text)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .focused(focus)
                .focusEffectDisabled()
                .onExitCommand { text = ""; focus.wrappedValue = false }
                .onSubmit {
                    if let onSubmit { onSubmit(); focus.wrappedValue = false; return }
                    // Return opens the first match, or the row the arrow keys are on.
                    let ids = model.requestLayout.ids
                    if model.selectedID.map({ ids.contains($0) }) != true { model.selectedID = ids.first }
                    if let id = model.selectedID { model.openItem(id) }
                    focus.wrappedValue = false
                }
            if !text.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(.system(size: 12)) }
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

// MARK: Rows

/// One request: its progress ring, the title and when it last moved, the project, and where it stands.
struct RequestListRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let item: RequestItem

    var body: some View {
        HStack(alignment: .top, spacing: AppSpacing.xl) {
            RequestRing(item: item).padding(.top, 1)
            VStack(alignment: .leading, spacing: 1) {
                Text(item.title).font(.system(size: 13, weight: .semibold)).lineLimit(2)
                // The time sits beside the project, not the title, so a long title keeps the whole row width.
                HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                    Text(item.project.isEmpty ? "" : model.projectTitle(item.project)).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
                    Spacer(minLength: AppSpacing.sm)
                    Text(RequestList.relativeTime(item.updatedAt)).font(.system(size: 11)).foregroundStyle(.secondary).lineLimit(1).fixedSize()
                }
                HStack(spacing: AppSpacing.md) {
                    Text(item.status).font(.system(size: 12)).foregroundStyle(item.showsDot ? Color.primary : Color.secondary).lineLimit(1)
                    Spacer(minLength: AppSpacing.sm)
                    if item.showsDot { NeedsYouMark(count: item.needsYou) }
                }
            }
        }
        .padding(.vertical, 3)
        .opacity(item.isFinished ? 0.55 : 1)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityText)
        .help(tooltip)
    }

    private var accessibilityText: String {
        var parts = [item.title]
        if !item.project.isEmpty { parts.append(model.projectTitle(item.project)) }
        parts.append(item.status)
        if item.showsDot { parts.append(item.needsYou == 1 ? "needs you" : "needs you, \(item.needsYou) waiting") }
        return parts.joined(separator: ", ")
    }

    private var tooltip: String {
        var lines = [item.title, item.status]
        if !item.project.isEmpty { lines.append("Project: " + model.projectTitle(item.project)) }
        if let spend = model.requestSpend(id: item.id) { lines.append(Fmt.dollars(spend)) }
        return lines.filter { !$0.isEmpty }.joined(separator: "\n")
    }
}

/// The red mark on a request that needs you: a dot for one decision, the count for more.
private struct NeedsYouMark: View {
    @Environment(\.appTheme) private var theme
    let count: Int

    var body: some View {
        if count > 1, let text = RequestList.badge(count) {
            Text(text)
                .font(.system(size: 10, weight: .semibold).monospacedDigit())
                .padding(.horizontal, 5).padding(.vertical, 1)
                .foregroundStyle(theme.onAccent)
                .background(theme.bad, in: Capsule())
                .fixedSize()
        } else {
            Circle().fill(theme.bad).frame(width: 9, height: 9)
        }
    }
}

/// A progress ring with a letter (or a bolt, for a quick fix) in the middle. A finished request has a full grey ring.
struct RequestRing: View {
    @Environment(\.appTheme) private var theme
    let item: RequestItem
    var size: CGFloat = 34

    var body: some View {
        ZStack {
            Circle().stroke(Color.primary.opacity(0.14), lineWidth: 3)
            if let progress = item.progress, !item.isFinished {
                Circle().trim(from: 0, to: max(0.02, progress))
                    .stroke(theme.accent, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            if item.isFast {
                Image(systemName: "bolt.fill").font(.system(size: 11, weight: .semibold)).foregroundStyle(item.isFinished ? Color.secondary : theme.accent)
            } else {
                Text(item.monogram).font(.system(size: 13, weight: .semibold, design: .rounded))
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
