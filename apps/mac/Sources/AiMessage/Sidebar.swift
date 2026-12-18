import AgentKit
import AppKit
import SwiftUI

/// The left navigation, in business terms: Home, Needs you, Projects and History as one group, then the
/// requests in groups (starting work is Home's composer). The Developer view has its own sidebar (DeveloperRail).
struct Rail: View {
    @EnvironmentObject var model: AppModel
    @FocusState private var searchFocused: Bool
    @State private var hoveredID: String?

    var body: some View {
        let theme = model.theme
        // No list selection: the rows draw their own highlight, so the native one never doubles it.
        List {
            Section {
                NavRow(page: .home).selectable(SidebarID.page(.home), hovered: $hoveredID)
                NavRow(page: .needs, badge: model.needsYouCount).selectable(SidebarID.page(.needs), hovered: $hoveredID)
                NavRow(page: .projects).selectable(SidebarID.page(.projects), hovered: $hoveredID)
                NavRow(page: .history).selectable(SidebarID.page(.history), hovered: $hoveredID)
            }
            ForEach(model.requestGroups, id: \.kind) { group in
                Section(group.title) {
                    ForEach(group.rows) { row in
                        RequestRowView(row: row, isOpen: isOpen(row))
                            .contextMenu { menu(for: row) }
                            .selectable(row.id, hovered: $hoveredID)
                    }
                }
            }
            // Nothing in flight needs no words here: Home already invites the next request.
            if model.requestGroups.isEmpty && !model.query.isEmpty {
                Section {
                    Text("No requests match").font(AppFont.meta).foregroundStyle(.secondary)
                        .padding(.horizontal, AppSpacing.sm)
                        .selectionDisabled()
                }
            }
        }
        .scrollContentBackground(theme.isSystem ? .automatic : .hidden)
        .background(theme.isSystem ? Color.clear : theme.surface)
        // The hairline and a gap live in the top safe area, so rows (and their
        // highlight) start below them instead of being drawn under the search field.
        // The hairline, then a gap, live in the top safe area, so the first row's highlight never touches it.
        .safeAreaInset(edge: .top, spacing: 0) {
            VStack(spacing: 0) {
                Rectangle().fill(theme.border).frame(height: 1)
                Color.clear.frame(height: AppSpacing.md)
            }
        }
        .modifier(RailSearch(visible: showsSearch, query: $model.query, focused: $searchFocused) {
            let first = model.requestGroups.first?.rows.first?.id
            if !model.query.isEmpty, let first { model.selectedID = first }
            if let id = model.selectedID { model.openItem(id) }
        })
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in model.searchActive = on }
    }

    /// Search earns its place once there is a list to search. Until then it is only another box at the top.
    private var showsSearch: Bool {
        model.works.count + model.fastLane.count >= Self.searchThreshold || !model.query.isEmpty
    }

    static let searchThreshold = 8

    private func isOpen(_ row: RequestRow) -> Bool {
        switch row.source {
        case .work(let w): return model.open?.workID == w.id || model.selectedID == row.id
        case .fast(let f): return model.open?.sessionID == f.id
        }
    }

    @ViewBuilder
    private func menu(for row: RequestRow) -> some View {
        switch row.source {
        case .work(let w): WorkMenu(work: w)
        case .fast(let f): FastLaneMenu(item: f)
        }
    }
}

/// The sidebar search field, present only when `visible`.
private struct RailSearch: ViewModifier {
    let visible: Bool
    @Binding var query: String
    var focused: FocusState<Bool>.Binding
    let onSubmit: () -> Void

    @ViewBuilder
    func body(content: Content) -> some View {
        if visible {
            content
                .searchable(text: $query, placement: .sidebar, prompt: "Search")
                .searchFocused(focused)
                .onSubmit(of: .search, onSubmit)
        } else {
            content
        }
    }
}

private extension View {
    /// A list row that opens on click and shows the accent tint when selected and a wash when hovered.
    func selectable(_ id: String, hovered: Binding<String?>) -> some View {
        modifier(SelectableRow(id: id, hovered: hovered))
    }
}

private struct SelectableRow: ViewModifier {
    @EnvironmentObject var model: AppModel
    let id: String
    @Binding var hovered: String?

    func body(content: Content) -> some View {
        let selected = model.selectedID == id
        content
            .tag(id)
            .contentShape(Rectangle())
            .onTapGesture { model.openItem(id) }
            .onHover { inside in hovered = inside ? id : (hovered == id ? nil : hovered) }
            .listRowBackground(
                RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                    .fill(selected ? model.theme.accent.opacity(0.28) : (hovered == id ? Color.primary.opacity(0.06) : Color.clear))
                    .padding(.horizontal, AppSpacing.lg)
                    .padding(.vertical, AppSpacing.hairline)
                    .appAnimation(AppMotion.select, value: selected)
                    .appAnimation(AppMotion.hover, value: hovered)
            )
    }
}

/// Home, Needs you, Projects or History in the sidebar; Needs you carries the count of open decisions.
private struct NavRow: View {
    @Environment(\.appTheme) private var theme
    let page: ShellPage
    var badge = 0

    var body: some View {
        HStack(spacing: AppSpacing.md) {
            Image(systemName: page.symbol).frame(width: 16).foregroundStyle(.secondary).accessibilityHidden(true)
            Text(page.title)
            Spacer(minLength: 0)
            if badge > 0 {
                Text("\(badge)")
                    .font(.caption.weight(.semibold).monospacedDigit())
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .foregroundStyle(theme.onAccent)
                    .background(theme.bad, in: Capsule())
                    .accessibilityLabel("\(badge) waiting for you")
            }
        }
        .padding(.vertical, AppSpacing.sm)
        .padding(.horizontal, AppSpacing.sm)
    }
}

/// A request in the sidebar: its title, project and stage, what it has cost, and "n of m pieces" when the plan has pieces.
struct RequestRowView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let row: RequestRow
    let isOpen: Bool

    private var tone: Tone {
        switch row.source {
        case .work(let w):
            if w.isReadOnly { return .quiet }
            if w.needsYou > 0 { return .bad }
            return w.isWorking ? .good : (w.paused ? .quiet : .wait)
        case .fast(let f):
            if f.exited { return .quiet }
            return f.status == "approval" ? .bad : (f.status == "working" ? .good : .quiet)
        }
    }

    private var spend: Double? {
        switch row.source {
        case .work(let w):
            let costs = model.sessions.filter { $0.workID == w.id }.compactMap { model.stats[$0.id]?.costUSD }
            return costs.isEmpty ? nil : costs.reduce(0, +)
        case .fast(let f): return model.stats[f.id]?.costUSD
        }
    }

    private var pieces: String? {
        if case .work(let w) = row.source { return w.pieces?.text }
        return nil
    }

    var body: some View {
        HStack(alignment: .top, spacing: AppSpacing.md) {
            Image(systemName: row.isFast ? "bolt.fill" : "list.bullet.clipboard")
                .foregroundStyle(theme.tone(tone))
                .frame(width: 14)
                .padding(.top, 1)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: AppSpacing.sm) {
                    Text(row.title)
                        .fontWeight(isOpen ? .semibold : .medium)
                        .lineLimit(1)
                        .help(row.title)
                    if row.needsYou > 0 {
                        Text("\(row.needsYou)")
                            .font(.caption.weight(.semibold).monospacedDigit())
                            .padding(.horizontal, 6).padding(.vertical, 1)
                            .foregroundStyle(theme.onAccent)
                            .background(theme.bad, in: Capsule())
                            .fixedSize()
                            .accessibilityLabel("\(row.needsYou) waiting for you")
                    }
                }
                HStack(spacing: AppSpacing.sm) {
                    Text([row.stage, pieces, row.project.isEmpty ? nil : row.project].compactMap { $0 }.joined(separator: " · "))
                        .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1).truncationMode(.tail)
                    Spacer(minLength: 0)
                    if let spend { Text(Fmt.dollars(spend)).font(AppFont.meta.monospacedDigit()).foregroundStyle(.tertiary).layoutPriority(1) }
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, AppSpacing.sm)
        .padding(.horizontal, AppSpacing.sm)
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
