import AppKit
import SwiftUI

/// The session list. One click opens a session's terminal.
struct Rail: View {
    @EnvironmentObject var model: AppModel
    @FocusState private var searchFocused: Bool

    var body: some View {
        List(selection: $model.selectedID) {
            ForEach(model.visible) { session in
                SessionRow(session: session, isOpen: model.open?.sessionID == session.id)
                    .tag(session.id)
                    .contentShape(Rectangle())
                    .onTapGesture { model.openSession(session.id) }
                    .contextMenu { SessionMenu(session: session) }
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
        .navigationTitle("Sessions")
    }
}

struct SessionRow: View {
    let session: Session
    let isOpen: Bool

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: StatusStyle.glyph(session.status))
                .foregroundStyle(StatusStyle.color(session.status))
                .help(session.status)
                .padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 4) {
                    Text(session.name).fontWeight(isOpen ? .semibold : .medium).lineLimit(1)
                    if isOpen { Image(systemName: "terminal").font(.caption2).foregroundStyle(.secondary) }
                }
                if !session.subtitle.isEmpty {
                    Text(session.subtitle).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                if !session.gitSummary.isEmpty {
                    Text(session.gitSummary).font(.caption).foregroundStyle(StatusStyle.tone(session.gitTone)).lineLimit(1)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 2)
    }
}

/// Session actions shared by the row context menu and the detail pane's overflow menu.
struct SessionMenu: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    var body: some View {
        Button("Open") { model.openSession(session.id) }
        Button("Rename…") { model.present(.rename(session.id)) }
        Button("Change Model…") { model.present(.changeModel(session.id)) }
        if session.can("retry") || session.exited {
            Button("Retry") { model.retry(session.id) }
        }
        Divider()
        Button("Show Changes") { model.present(.diff(session.id)) }
        Button("Ship…") { model.present(.ship(session.id)) }
        if !session.prURL.isEmpty, let url = URL(string: session.prURL) {
            Button("Open Pull Request") { NSWorkspace.shared.open(url) }
        }
        Divider()
        Button("Open Editor") { model.openHelper(kind: "editor", title: "Editor · \(session.name)", session: session) }
        Button("Open Lazygit") { model.openHelper(kind: "lazygit", title: "lazygit · \(session.name)", session: session) }
        Button("Show in Finder") { model.revealInFinder(session) }.disabled(session.workdir.isEmpty)
        Divider()
        Button("Close") { model.close(session.id) }
        Button("Remove", role: .destructive) { model.remove(session.id) }
    }
}
