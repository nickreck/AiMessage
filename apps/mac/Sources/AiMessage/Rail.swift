import AgentKit
import AppKit
import SwiftUI

/// The session list. One click opens a session's terminal.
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

/// A closed session in the sidebar: click to reopen it.
struct PastRow: View {
    @EnvironmentObject var model: AppModel
    let session: Session
    var onForget: () -> Void
    @State private var hover = false

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(session.name).lineLimit(1)
            Text(session.subtitle + (session.startedAt.isEmpty ? "" : " · " + String(session.startedAt.prefix(10))))
                .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
        }
        .padding(.vertical, 3).padding(.horizontal, AppSpacing.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
            .fill(hover ? Color.primary.opacity(0.06) : Color.clear))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture { Task { await reopen() } }
        .help("Reopen this session")
        .contextMenu {
            Button("Reopen") { Task { await reopen() } }
            if !session.workdir.isEmpty { Button("Show in Finder") { model.revealInFinder(path: session.workdir) } }
            Divider()
            Button("Forget", role: .destructive) {
                Task { if (try? await model.forget(session.id)) != nil { onForget() } }
            }
        }
    }

    private func reopen() async {
        do {
            try await model.reopen(session.id)
            model.openSession(session.id)
        } catch { model.toast = errorText(error) }
    }
}

struct SessionRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let session: Session
    let isOpen: Bool
    @State private var hover = false

    /// Selection is a light accent tint (as in PickList), so text stays in the normal primary and secondary colours.
    private var secondary: Color { .secondary }
    private var stat: SessionStat? { model.stats[session.id] }

    /// Repo and model: what the session is, without the branch and git noise.
    private var detail: String { [session.repo, session.model].filter { !$0.isEmpty }.joined(separator: " · ") }

    /// CI icon, checks passed of total, and the PR number.
    private func prLine(_ s: SessionStat) -> some View {
        let (symbol, tone) = ciLook(s)
        let color: Color = theme.tone(tone)
        return HStack(spacing: AppSpacing.xs) {
            Image(systemName: symbol).foregroundStyle(color)
            if s.checksTotal > 0 { Text("\(s.checksPassed)/\(s.checksTotal) checks") }
            Text("#\(s.prNumber)")
            if s.prState.uppercased() == "MERGED" { Text("merged") }
        }
        .font(.caption.monospacedDigit())
        .foregroundStyle(secondary)
        .lineLimit(1)
        .help("Pull request #\(s.prNumber): \(s.checksPassed) of \(s.checksTotal) checks passing")
    }

    private func ciLook(_ s: SessionStat) -> (String, Tone) {
        switch s.ci {
        case "passing": return ("checkmark.circle.fill", .good)
        case "failing": return ("xmark.circle.fill", .bad)
        case "pending": return ("clock.fill", .wait)
        default: return ("arrow.triangle.pull", .quiet)
        }
    }

    private func spendLine(_ s: SessionStat) -> some View {
        HStack(spacing: AppSpacing.sm) {
            if let cost = s.costUSD { Text(Fmt.dollars(cost)) }
            if s.tokens > 0 { Text("\(Fmt.tokens(s.tokens)) tokens") }
        }
        .font(.caption.monospacedDigit())
        .foregroundStyle(secondary)
        .lineLimit(1)
        // Cost and tokens keep their width; a long branch name truncates before they do.
        .layoutPriority(1)
    }

    /// Tertiary line, always one row tall: the pull request (or the branch when there is none)
    /// on the left, cost and tokens on the right.
    private var metaLine: some View {
        HStack(spacing: AppSpacing.sm) {
            if let stat, stat.prNumber > 0 {
                prLine(stat)
            } else if !session.branch.isEmpty {
                Text(session.branch)
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            } else {
                Text(" ").font(AppFont.meta)
            }
            Spacer(minLength: 0)
            if let stat, stat.costUSD != nil || stat.tokens > 0 { spendLine(stat) }
        }
    }

    var body: some View {
        HStack(alignment: .top, spacing: AppSpacing.md) {
            StatusDot(status: session.status)
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: AppSpacing.sm) {
                    Text(session.name)
                        .fontWeight(isOpen ? .semibold : .medium)
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                        .help(session.name)
                    if session.isQuick {
                        Image(systemName: "bolt.fill").font(AppFont.note).foregroundStyle(theme.accent)
                            .help("Quick session").accessibilityLabel("Quick session")
                    }
                    if session.pinned {
                        Image(systemName: "pin.fill").font(AppFont.note).foregroundStyle(secondary).help("Pinned")
                    }
                    if model.isCompare(session.id) {
                        HStack(spacing: AppSpacing.hairline) {
                            Image(systemName: "square.split.2x1")
                            Text(session.tool.capitalized)
                        }
                        .font(AppFont.note)
                        .foregroundStyle(secondary)
                        .help("Part of a compare pair")
                    }
                }
                // A blank placeholder keeps every row the same height when a line has no text.
                Text(detail.isEmpty ? " " : detail).font(AppFont.meta).foregroundStyle(secondary).lineLimit(1)
                metaLine
            }
            Spacer(minLength: 0)
            if hover {
                Button {
                    if session.exited { model.remove(session.id) } else { model.close(session.id) }
                } label: {
                    Image(systemName: "xmark").font(.caption.weight(.semibold)).padding(AppSpacing.xs)
                }
                .buttonStyle(IconButtonStyle(tint: secondary))
                .transition(.opacity.combined(with: .scale(scale: 0.8)))
                .help(session.exited ? "Remove this session" : "Close this session")
            }
        }
        .padding(.vertical, 3)
        .padding(.horizontal, AppSpacing.sm)
        .appAnimation(AppMotion.hover, value: hover)
        .onHover { hover = $0 }
    }
}

/// Session actions shared by the row context menu and the detail pane's overflow menu.
/// Each action selects its session first so menu commands that act on the selection agree.
struct SessionMenu: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    private func act(_ work: @escaping () -> Void) -> () -> Void {
        { model.selectedID = session.id; work() }
    }

    var body: some View {
        Button("Open", action: act { model.openSession(session.id) })
        if model.isCompare(session.id) {
            Button("Open Side by Side", action: act { model.openSideBySide(session.id) })
        }
        Button(session.pinned ? "Unpin" : "Pin to Top", action: act { model.setPinned(session.id, !session.pinned) })
        Button("Rename…", action: act { model.present(.rename(session.id)) })
        Button("Change Model…", action: act { model.present(.changeModel(session.id)) })
        if session.can("retry") || session.exited {
            Button("Retry", action: act { model.retry(session.id) })
        }
        Divider()
        Button("Show Changes", action: act { model.present(.diff(session.id)) })
        Button("Ship…", action: act { model.present(.ship(session.id)) })
        if !session.prURL.isEmpty, let url = URL(string: session.prURL) {
            Button("Open Pull Request", action: act { NSWorkspace.shared.open(url) })
        }
        Divider()
        Button("Open Editor", action: act { model.openHelper(kind: "editor", title: "Editor · \(session.name)", session: session) })
        Button("Open Lazygit", action: act { model.openHelper(kind: "lazygit", title: "lazygit · \(session.name)", session: session) })
        Button("Show in Finder", action: act { model.revealInFinder(session) }).disabled(session.workdir.isEmpty)
        Divider()
        Button("Close", action: act { model.close(session.id) })
        Button("Remove", role: .destructive, action: act { model.remove(session.id) })
    }
}
