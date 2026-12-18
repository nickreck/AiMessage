import AgentKit
import AppKit
import SwiftUI

/// The left navigation, in business terms: one New request button, Home, Needs you, the requests in
/// groups, Projects and Spend. The developer view (Sessions, Past sessions) joins it only when switched on.
struct Rail: View {
    @EnvironmentObject var model: AppModel
    @FocusState private var searchFocused: Bool
    @State private var hoveredID: String?
    @AppStorage("rail.pastExpanded") private var pastExpanded = false
    @State private var past: [Session] = []

    private static let pastLimit = 8

    /// Closed sessions, newest first, narrowed by the sidebar search.
    private var pastVisible: [Session] {
        let q = model.query.trimmingCharacters(in: .whitespaces).lowercased()
        return q.isEmpty ? past : past.filter { $0.searchText.contains(q) }
    }

    private func loadPast() async {
        if let rows = try? await model.getJSON("/v1/history").list("sessions").compactMap(Session.init) { past = rows }
    }

    var body: some View {
        let theme = model.theme
        List(selection: $model.selectedID) {
            Section {
                NavRow(page: .home).selectable(SidebarID.page(.home), hovered: $hoveredID)
                NavRow(page: .needs, badge: model.needsYouCount).selectable(SidebarID.page(.needs), hovered: $hoveredID)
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
            if model.requestGroups.isEmpty {
                Section("Requests") {
                    Text(model.query.isEmpty ? "No requests yet" : "No requests match")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                        .padding(.horizontal, AppSpacing.sm)
                        .selectionDisabled()
                }
            }
            Section {
                NavRow(page: .projects).selectable(SidebarID.page(.projects), hovered: $hoveredID)
                NavRow(page: .spend).selectable(SidebarID.page(.spend), hovered: $hoveredID)
            }
            if model.developerView { developerSections }
        }
        .task(id: "\(model.developerView)/\(pastExpanded)/\(model.sessions.count)") {
            if model.developerView && pastExpanded { await loadPast() }
        }
        .scrollContentBackground(theme.isSystem ? .automatic : .hidden)
        .background(theme.isSystem ? Color.clear : theme.surface)
        // The hairline and a gap live in the top safe area, so rows (and their
        // highlight) start below them instead of being drawn under the search field.
        .safeAreaInset(edge: .top, spacing: 0) {
            VStack(spacing: 0) {
                Rectangle().fill(theme.border).frame(height: 1)
                NewRequestButton()
                FastStartField()
            }
        }
        .searchable(text: $model.query, placement: .sidebar, prompt: "Search")
        .searchFocused($searchFocused)
        .onSubmit(of: .search) {
            let first = model.requestGroups.first?.rows.first?.id
            if !model.query.isEmpty, let first { model.selectedID = first }
            if let id = model.selectedID { model.openItem(id) }
        }
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in model.searchActive = on }
    }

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

    /// Under the hood: the sessions list and the closed sessions, as they were before the business shell.
    @ViewBuilder
    private var developerSections: some View {
        Section("Sessions (developer)") {
            ForEach(model.sidebarEntries) { entry in
                if case .session(let session) = entry.row {
                    SessionRow(session: session, isOpen: model.open?.sessionID == session.id)
                        .contextMenu { SessionMenu(session: session) }
                        .selectable(entry.id, hovered: $hoveredID)
                }
            }
            if model.sessions.isEmpty {
                Text("No sessions").font(AppFont.meta).foregroundStyle(.secondary).padding(.horizontal, AppSpacing.sm).selectionDisabled()
            }
        }
        Section("Past sessions", isExpanded: $pastExpanded) {
            ForEach(pastVisible.prefix(Self.pastLimit)) { s in
                PastRow(session: s) { past.removeAll { $0.id == s.id } }
            }
            if pastVisible.count > Self.pastLimit || pastVisible.isEmpty {
                Button(pastVisible.isEmpty ? "No past sessions" : "Show all \(pastVisible.count)…") { model.present(.history) }
                    .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                    .disabled(pastVisible.isEmpty)
            }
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
                    .padding(.horizontal, AppSpacing.sm)
                    .appAnimation(AppMotion.select, value: selected)
                    .appAnimation(AppMotion.hover, value: hovered)
            )
    }
}

/// The one primary entry point: New request, with its key. Full width at the top of the sidebar.
struct NewRequestButton: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Button { model.newRequest() } label: {
            HStack(spacing: AppSpacing.md) {
                Image(systemName: "plus")
                Text("New request")
                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity)
        }
        .buttonStyle(KeyButtonStyle(key: model.firstKey("new"), prominent: true))
        .padding(.horizontal, AppSpacing.md)
        .padding(.vertical, AppSpacing.md)
        .help(model.tip("New request", "new"))
        .accessibilityLabel("New request")
    }
}

/// Home, Needs you, Projects or Spend in the sidebar; Needs you carries the count of open decisions.
private struct NavRow: View {
    @Environment(\.appTheme) private var theme
    let page: ShellPage
    var badge = 0

    var body: some View {
        HStack(spacing: AppSpacing.md) {
            Image(systemName: page.symbol).frame(width: 16).foregroundStyle(.secondary).accessibilityHidden(true)
            Text(page.title).fontWeight(.medium)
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
        .padding(.vertical, 3)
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
                Text([row.stage, pieces].compactMap { $0 }.joined(separator: " · "))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                HStack(spacing: AppSpacing.sm) {
                    Text(row.project.isEmpty ? " " : row.project)
                        .font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                    Spacer(minLength: 0)
                    if let spend { Text(Fmt.dollars(spend)).font(.caption.monospacedDigit()).foregroundStyle(.secondary).layoutPriority(1) }
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 3)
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
