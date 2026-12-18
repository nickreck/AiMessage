import AgentKit
import AppKit
import SwiftUI

/// The Developer view's sidebar, as it was in release 1.21.0: the session list, a start bar with the
/// quick task, repo and model menus and the `+`, and the past sessions. One click opens a session's terminal.
struct DeveloperRail: View {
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
            ForEach(model.visible) { session in
                let selected = model.selectedID == session.id
                SessionRow(session: session, isOpen: model.open?.sessionID == session.id)
                    .tag(session.id)
                    .contentShape(Rectangle())
                    .onTapGesture { model.openSession(session.id) }
                    .onHover { inside in hoveredID = inside ? session.id : (hoveredID == session.id ? nil : hoveredID) }
                    .contextMenu { SessionMenu(session: session) }
                    .listRowBackground(
                        RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                            .fill(selected ? theme.accent.opacity(0.28) : (hoveredID == session.id ? Color.primary.opacity(0.06) : Color.clear))
                            .padding(.horizontal, AppSpacing.sm)
                            .appAnimation(AppMotion.select, value: selected)
                            .appAnimation(AppMotion.hover, value: hoveredID)
                    )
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
        .task(id: "\(pastExpanded)/\(model.sessions.count)") { if pastExpanded { await loadPast() } }
        .scrollContentBackground(theme.isSystem ? .automatic : .hidden)
        .background(theme.isSystem ? Color.clear : theme.surface)
        // The hairline and a gap live in the top safe area, so rows (and their
        // highlight) start below them instead of being drawn under the search field.
        .safeAreaInset(edge: .top, spacing: 0) {
            VStack(spacing: 0) {
                Rectangle().fill(theme.border).frame(height: 1)
                StartBar()
            }
        }
        .searchable(text: $model.query, placement: .sidebar, prompt: "Search")
        .searchFocused($searchFocused)
        .onSubmit(of: .search) {
            if model.selectedID == nil { model.move(1) }
            if let id = model.selectedID { model.openSession(id) }
        }
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in model.searchActive = on }
        .overlay {
            if model.sessions.isEmpty {
                ContentUnavailableView("No sessions", systemImage: "terminal", description: Text("Press \(model.keys("new")) to start one."))
            }
        }
    }
}
