import AgentKit
import AppKit
import SwiftUI

/// The Developer view's sidebar, as it was in release 1.21.0: the session list, a start bar with the
/// quick task, repo and model menus and the `+`, and the past sessions. One click opens a session's terminal.
struct DeveloperRail: View {
    @EnvironmentObject var model: AppModel
    @FocusState private var searchFocused: Bool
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
        let layout = model.navLayout
        List(selection: $model.selectedID) {
            ForEach(layout.groups) { group in groupSection(group) }
            Section(isExpanded: $pastExpanded) {
                ForEach(pastVisible.prefix(Self.pastLimit)) { s in
                    PastRow(session: s) { past.removeAll { $0.id == s.id } }
                }
                if pastVisible.count > Self.pastLimit || pastVisible.isEmpty {
                    Button(pastVisible.isEmpty ? "No past sessions" : "Show all \(pastVisible.count)…") { model.present(.history) }
                        .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                        .disabled(pastVisible.isEmpty)
                }
            } header: {
                Text("Past sessions").font(.system(size: 11, weight: .semibold)).foregroundStyle(.secondary)
            }
        }
        .listStyle(.sidebar)
        .task(id: "\(pastExpanded)/\(model.sessions.count)") { if pastExpanded { await loadPast() } }
        .scrollContentBackground(theme.isSystem ? .automatic : .hidden)
        .background(theme.isSystem ? Color.clear : theme.surface)
        .safeAreaInset(edge: .top, spacing: 0) { header }
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in model.searchActive = on }
        .overlay {
            if !model.sessions.isEmpty && model.visible.isEmpty {
                NavNoMatch()
            } else if model.sessions.isEmpty {
                Text("No sessions yet. Press \(model.keys("new")) to start one.")
                    .font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center).padding(AppSpacing.xl)
            }
        }
        .accessibilityLabel("Sessions")
    }

    /// One group: Needs me is a plain section, a repo can be folded away, and an ungrouped list has no heading.
    @ViewBuilder
    private func groupSection(_ group: NavGroup) -> some View {
        if group.kind == .repo {
            Section(isExpanded: model.groupExpanded(group)) { rows(group) } header: { NavGroupTitle(group: group) }
        } else if group.title.isEmpty {
            Section { rows(group) }
        } else {
            Section { rows(group) } header: { NavGroupTitle(group: group) }
        }
    }

    @ViewBuilder
    private func rows(_ group: NavGroup) -> some View {
        ForEach(group.entries) { entry in
            if let session = model.session(entry.id) {
                SessionRow(session: session, isOpen: model.open?.sessionID == session.id)
                    .tag(session.id)
                    .contentShape(Rectangle())
                    .onTapGesture { model.openSession(session.id) }
                    .contextMenu { SessionMenu(session: session) }
            }
        }
    }

    /// The same header as the Factory request list: the filter menu and the start buttons, then the search field.
    private var header: some View {
        VStack(spacing: AppSpacing.md) {
            HStack(spacing: AppSpacing.md) {
                NavFilterMenu()
                Spacer(minLength: 0)
                StartBar()
            }
            ListSearchField(text: $model.query, focus: $searchFocused) {
                if model.selectedID == nil { model.move(1) }
                if let id = model.selectedID { model.openSession(id) }
            }
        }
        .padding(.horizontal, AppSpacing.xl)
        .padding(.top, AppSpacing.md).padding(.bottom, AppSpacing.md)
        .background(model.theme.isSystem ? Color.clear : model.theme.surface)
    }
}
