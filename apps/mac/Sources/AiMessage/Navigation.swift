import AgentKit
import AppKit
import SwiftUI

// How the window moves between items. Four styles are compared (NavStyle); each works the same way in both views, and only
// the rows differ: a request (with its progress ring) in Factory, a session (with its status dot) in Developer.

extension NavEntry {
    init(session s: Session, seen: Set<String> = []) {
        // A manager or builder waits between turns by design and the job reports for it, so it never needs the owner.
        let mine = !s.isWorkAgent
        self.init(id: s.id, title: s.name, subtitle: [s.repo, s.model].filter { !$0.isEmpty }.joined(separator: " · "),
                  status: StatusGlyph.words(s.status), needsYou: s.needsAttention && mine ? 1 : 0, isFinished: false, sessionStatus: s.status,
                  state: NavState.session(status: s.status, exited: s.exited), repo: s.repo,
                  unseenResult: mine && s.status == "finished" && !seen.contains(s.id))
    }
}

extension AppModel {
    /// What every style lists, narrowed by the search and filters, in groups: Needs me, then repos (or one group), then Earlier.
    var navLayout: NavLayout {
        let seen = seenResults
        if developerView {
            return NavList.layout(active: visible.map { NavEntry(session: $0, seen: seen) }, byRepo: groupByRepo, repoTitle: projectTitle)
        }
        let layout = requestLayout
        func entry(_ item: RequestItem) -> NavEntry {
            NavEntry(request: item, projectTitle: item.project.isEmpty ? "" : projectTitle(item.project), seen: seen)
        }
        return NavList.layout(active: layout.active.map(entry), earlier: layout.earlier.map(entry), hiddenEarlier: layout.hiddenEarlier,
                              byRepo: groupByRepo, repoTitle: projectTitle)
    }

    /// The id of the open (or selected) item.
    var navCurrentID: String? { open?.workID.map { SidebarID.work($0) } ?? open?.sessionID ?? selectedID }

    /// The open (or selected) item, whatever the search says.
    var navCurrent: NavEntry? {
        guard let id = navCurrentID else { return nil }
        if developerView { return session(id).map { NavEntry(session: $0, seen: seenResults) } }
        return requestItems.first { $0.id == id }.map { NavEntry(request: $0, projectTitle: $0.project.isEmpty ? "" : projectTitle($0.project), seen: seenResults) }
    }

    /// "Requests" or "Sessions".
    var navNoun: String { developerView ? "Sessions" : "Jobs" }

    func startNew() { if developerView { present(.newSession(background: false, compare: false)) } else { newRequest() } }
}

// MARK: Groups

/// A group's heading: "Needs me" in the accent colour with its count, a repo or "Earlier" quiet.
struct NavGroupTitle: View {
    @Environment(\.appTheme) private var theme
    let group: NavGroup

    var body: some View {
        HStack(spacing: AppSpacing.sm) {
            Text(group.title).font(.system(size: 11, weight: .semibold))
                .foregroundStyle(group.kind == .needsMe ? theme.accent : Color.secondary)
            if group.kind == .needsMe {
                Text("\(group.entries.count)").font(.system(size: 10, weight: .semibold).monospacedDigit())
                    .foregroundStyle(theme.onAccent).padding(.horizontal, 5).padding(.vertical, 1)
                    .background(Capsule().fill(theme.accent))
            }
        }
        .textCase(nil)
    }
}

extension AppModel {
    /// Whether a repo group is open in the sidebar (the others cannot be folded).
    func groupExpanded(_ group: NavGroup) -> Binding<Bool> {
        Binding(get: { group.kind != .repo || !self.collapsedGroups.contains(group.id) },
                set: { open in
                    if open { self.collapsedGroups.remove(group.id) } else { self.collapsedGroups.insert(group.id) }
                })
    }
}

// MARK: Filter

/// The list's title and filter in one menu: a project (repo) and what to show. Both views, every navigation style.
struct NavFilterMenu: View {
    @EnvironmentObject var model: AppModel

    private var title: String {
        NavStateFilter.title(state: model.stateFilter, project: model.projectFilter.isEmpty ? "" : model.projectTitle(model.projectFilter),
                             unfiltered: model.developerView ? "All repos" : "All projects")
    }

    var body: some View {
        Menu {
            Section(model.developerView ? "Repo" : "Project") {
                check("All", on: model.projectFilter.isEmpty) { model.projectFilter = "" }
                ForEach(model.projectNames, id: \.self) { name in
                    check(model.projectTitle(name), on: model.projectFilter == name) { model.projectFilter = name }
                }
            }
            Section("Show") {
                ForEach(NavStateFilter.allCases, id: \.self) { f in
                    check(f.title, on: model.stateFilter == f) { model.stateFilter = f }
                }
            }
            Section("List") {
                check(model.developerView ? "Group by repo" : "Group by project", on: model.groupByRepo) { model.groupByRepo.toggle() }
            }
            if model.filtersActive {
                Divider()
                Button("Clear Filters") { model.clearFilters() }
            }
        } label: {
            HStack(spacing: AppSpacing.xs) {
                Text(title).font(.system(size: 13, weight: .semibold)).lineLimit(1)
                if model.filtersActive { Image(systemName: "line.3.horizontal.decrease.circle.fill").font(.system(size: 11)).foregroundStyle(.secondary) }
            }
        }
        .menuStyle(.borderlessButton)
        .fixedSize()
        .help("Show only some of the list")
        .accessibilityLabel("Filter")
        .accessibilityValue(title)
    }

    private func check(_ title: String, on: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) { if on { Label(title, systemImage: "checkmark") } else { Text(title) } }
    }
}

/// What a list says when the filters leave nothing.
struct NavNoMatch: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        VStack(spacing: AppSpacing.md) {
            Text(model.filtersActive ? "Nothing matches these filters." : (model.query.isEmpty ? "Nothing here yet." : "Nothing matches."))
                .font(AppFont.body).foregroundStyle(.secondary)
            if model.filtersActive {
                Button("Clear Filters") { model.clearFilters() }.buttonStyle(.link)
            }
        }
        .padding(AppSpacing.xl)
    }
}

// MARK: Pieces

/// The ring of a request or the dot of a session.
private struct NavMark: View {
    let entry: NavEntry
    var size: CGFloat = 28

    var body: some View {
        if let request = entry.request {
            RequestRing(item: request, size: size)
        } else {
            StatusDot(status: entry.sessionStatus).frame(width: size * 0.7, height: size)
        }
    }
}

private struct NeedsYouDot: View {
    @Environment(\.appTheme) private var theme
    var body: some View { Circle().fill(theme.bad).frame(width: 8, height: 8).accessibilityLabel("Needs you") }
}

/// The right-click menu of an entry: the request's or the session's own.
struct NavMenu: View {
    @EnvironmentObject var model: AppModel
    let entry: NavEntry

    var body: some View {
        if model.developerView, let s = model.session(entry.id) { SessionMenu(session: s) } else { RequestMenu(id: entry.id) }
    }
}

private func line(_ entry: NavEntry) -> String { [entry.subtitle, entry.statusLine].filter { !$0.isEmpty }.joined(separator: " · ") }

/// One row of the switcher's list.
private struct NavRow: View {
    @Environment(\.appTheme) private var theme
    let entry: NavEntry
    let selected: Bool
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: AppSpacing.lg) {
                NavMark(entry: entry, size: 26)
                VStack(alignment: .leading, spacing: 1) {
                    Text(entry.title).font(.system(size: 13, weight: .semibold)).lineLimit(1)
                    Text(line(entry)).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer(minLength: AppSpacing.sm)
                if entry.needsAttention { NeedsYouDot() }
            }
            .padding(.horizontal, AppSpacing.md).padding(.vertical, 5)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                .fill(selected ? theme.accent.opacity(0.22) : (hover ? Color.primary.opacity(0.07) : Color.clear)))
            .opacity(entry.isFinished ? 0.55 : 1)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(entry.title + ", " + line(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

// MARK: The searchable list (Switcher and Tabs)

/// What the switcher bar and the tabs' "…" open: new, a search box, then every item. The arrow keys move, Return opens.
struct NavListPanel: View {
    @EnvironmentObject var model: AppModel
    @FocusState private var searchFocused: Bool

    private func open(_ id: String) {
        model.openItem(id)
        model.navListOpen = false
    }

    private func step(_ delta: Int) {
        if let next = ShellNav.move(model.navLayout.ids, from: model.selectedID, by: delta) { model.selectedID = next }
    }

    var body: some View {
        let layout = model.navLayout
        VStack(spacing: AppSpacing.md) {
            HStack(spacing: AppSpacing.md) {
                NavFilterMenu()
                Spacer(minLength: 0)
                Button { model.navListOpen = false; model.startNew() } label: {
                    Image(systemName: "square.and.pencil").font(.system(size: 15)).frame(width: 28, height: 26).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(model.tip(model.developerView ? "New session…" : "New job", "new"))
                .accessibilityLabel(model.developerView ? "New session" : "New job")
            }
            ListSearchField(text: $model.query, focus: $searchFocused) {
                if model.selectedID.map({ layout.ids.contains($0) }) != true { model.selectedID = layout.ids.first }
                if let id = model.selectedID { open(id) }
            }
            .onKeyPress(.downArrow) { step(1); return .handled }
            .onKeyPress(.upArrow) { step(-1); return .handled }
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
                        ForEach(layout.groups) { group in
                            if !group.title.isEmpty {
                                NavGroupTitle(group: group).padding(.horizontal, AppSpacing.md).padding(.top, AppSpacing.md)
                            }
                            ForEach(group.entries) { e in NavRow(entry: e, selected: model.selectedID == e.id) { open(e.id) }.id(e.id) }
                        }
                        if layout.hiddenEarlier > 0 {
                            footer("Show more (\(layout.hiddenEarlier))") { model.earlierShown += RequestList.earlierPage }
                        }
                        if model.developerView { footer("Past sessions…") { model.navListOpen = false; model.present(.history) } }
                        if layout.isEmpty { NavNoMatch() }
                    }
                }
                .onChange(of: model.selectedID) { _, id in if let id { proxy.scrollTo(id) } }
            }
        }
        .padding(AppSpacing.lg)
        .frame(width: 360, height: 440)
        .onAppear { searchFocused = true }
        .onDisappear { model.query = ""; model.earlierShown = RequestList.earlierPage }
        .accessibilityLabel(model.navNoun)
    }

    private func footer(_ title: String, action: @escaping () -> Void) -> some View {
        Button(title, action: action).buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
            .padding(.horizontal, AppSpacing.md).padding(.vertical, AppSpacing.sm)
    }
}

// MARK: The bar under the toolbar

/// The strip under the toolbar for the Switcher, Tabs and Overview styles (none for Sidebar).
struct NavBar: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    var body: some View {
        if model.navStyle != .sidebar, !(model.navStyle == .overview && model.open == nil) {
            VStack(spacing: 0) {
                HStack(spacing: AppSpacing.md) {
                    switch model.navStyle {
                    case .switcher: switcher
                    case .tabs: tabs
                    default: back
                    }
                    Spacer(minLength: 0)
                    actions
                }
                .padding(.horizontal, AppSpacing.xl)
                .frame(height: 40)
                Rectangle().fill(theme.border).frame(height: 1)
            }
            .background(theme.isSystem ? Color.clear : theme.surface)
            .onChange(of: model.focusSearch) { _, on in
                if on {
                    model.navListOpen = true
                    model.focusSearch = false
                }
            }
            .onChange(of: model.navListOpen) { _, on in
                KeyGate.textPopoverOpen = on
                model.searchActive = on
            }
        }
    }

    /// Switcher: what is open, as a capsule; click for the list.
    private var switcher: some View {
        Button { model.navListOpen.toggle() } label: {
            HStack(spacing: AppSpacing.md) {
                if let current = model.navCurrent { NavMark(entry: current, size: 22) }
                Text(model.navCurrent?.title ?? model.navNoun).font(.system(size: 13, weight: .semibold)).lineLimit(1)
                if let current = model.navCurrent, current.needsAttention { NeedsYouDot() }
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 10, weight: .semibold)).foregroundStyle(.secondary)
            }
            .padding(.horizontal, AppSpacing.xl).padding(.vertical, 4)
            .background(Capsule().fill(Color.primary.opacity(0.07)))
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .help("Switch between \(model.navNoun.lowercased())")
        .accessibilityLabel("Switch between \(model.navNoun.lowercased())")
        .popover(isPresented: $model.navListOpen, arrowEdge: .bottom) { NavListPanel() }
    }

    /// Tabs: one per item that is going, and the full list behind "…".
    private var tabs: some View {
        HStack(spacing: AppSpacing.md) {
            ScrollViewReader { proxy in
                ScrollView(.horizontal) {
                    HStack(spacing: AppSpacing.sm) {
                        ForEach(model.navLayout.groups.filter { $0.kind != .earlier }) { group in
                            if group.kind != .needsMe, group.id != model.navLayout.groups.first?.id {
                                Rectangle().fill(theme.border).frame(width: 1, height: 18).padding(.horizontal, AppSpacing.xs)
                            }
                            ForEach(group.entries) { e in NavTab(entry: e, selected: model.selectedID == e.id).id(e.id) }
                            if group.kind == .needsMe {
                                Rectangle().fill(theme.border).frame(width: 1, height: 18).padding(.horizontal, AppSpacing.xs)
                            }
                        }
                    }
                    .padding(.vertical, 2)
                }
                .scrollIndicators(.hidden)
                .onChange(of: model.selectedID) { _, id in if let id { withAnimation { proxy.scrollTo(id) } } }
            }
            Button { model.navListOpen.toggle() } label: {
                Image(systemName: "ellipsis").font(.system(size: 14)).frame(width: 28, height: 26).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Search and see all \(model.navNoun.lowercased())")
            .accessibilityLabel("All \(model.navNoun.lowercased())")
            .popover(isPresented: $model.navListOpen, arrowEdge: .bottom) { NavListPanel() }
        }
    }

    /// Overview, with something open: a way back to the grid.
    private var back: some View {
        HStack(spacing: AppSpacing.md) {
            Button { model.back() } label: {
                HStack(spacing: AppSpacing.xs) {
                    Image(systemName: "chevron.left").font(.system(size: 11, weight: .semibold))
                    Text("All \(model.navNoun.lowercased())").font(.system(size: 13))
                }
                .padding(.horizontal, AppSpacing.lg).padding(.vertical, 4)
                .background(Capsule().fill(Color.primary.opacity(0.07)))
                .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .help(model.tip("Back to all \(model.navNoun.lowercased())", "back"))
            if let current = model.navCurrent {
                Text(current.title).font(.system(size: 13, weight: .semibold)).lineLimit(1)
            }
        }
    }

    @ViewBuilder
    private var actions: some View {
        if model.developerView {
            StartBar()
        } else {
            Button { model.newRequest() } label: {
                Image(systemName: "square.and.pencil").font(.system(size: 15)).frame(width: 28, height: 26).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(model.tip("New job", "new"))
            .accessibilityLabel("New job")
        }
    }
}

private struct NavTab: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let entry: NavEntry
    let selected: Bool
    @State private var hover = false

    var body: some View {
        Button { model.openItem(entry.id) } label: {
            HStack(spacing: AppSpacing.md) {
                NavMark(entry: entry, size: 20)
                Text(NavList.tabTitle(entry.title)).font(.system(size: 12, weight: selected ? .semibold : .regular)).lineLimit(1)
                if entry.needsAttention { NeedsYouDot() }
            }
            .padding(.horizontal, AppSpacing.lg).padding(.vertical, 4)
            .background(Capsule().fill(selected ? theme.accent.opacity(0.22) : (hover ? Color.primary.opacity(0.08) : Color.primary.opacity(0.04))))
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help(entry.title + "\n" + line(entry))
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityLabel(entry.title + ", " + line(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

// MARK: Overview

/// The Overview style's page when nothing is open: the way to start something, then a card for every item.
struct NavOverview: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @FocusState private var searchFocused: Bool
    private let columns = [GridItem(.adaptive(minimum: 240, maximum: 380), spacing: AppSpacing.xl, alignment: .top)]

    var body: some View {
        let layout = model.navLayout
        ScrollView {
            VStack(alignment: .leading, spacing: AppSpacing.section) {
                HStack {
                    Text(model.navNoun).font(.title2.weight(.bold))
                    Spacer(minLength: 0)
                    if model.developerView {
                        StartBar()
                    } else {
                        Button { model.newRequest() } label: {
                            Label("New job", systemImage: "square.and.pencil")
                                .font(.system(size: 13, weight: .semibold))
                                .foregroundStyle(theme.onAccent)
                                .padding(.horizontal, AppSpacing.xl).padding(.vertical, 6)
                                .background(Capsule().fill(theme.accent))
                        }
                        .buttonStyle(.plain)
                        .help(model.tip("New job", "new"))
                    }
                }
                HStack(spacing: AppSpacing.xl) {
                    ListSearchField(text: $model.query, focus: $searchFocused) {
                        if let id = model.selectedID ?? layout.ids.first { model.openItem(id) }
                    }
                    .frame(maxWidth: 420)
                    NavFilterMenu()
                }
                if layout.isEmpty { NavNoMatch() }
                ForEach(layout.groups) { group in
                    if !group.title.isEmpty { NavGroupTitle(group: group) }
                    grid(group.entries)
                }
                if layout.hiddenEarlier > 0 {
                    Button("Show more (\(layout.hiddenEarlier))") { model.earlierShown += RequestList.earlierPage }
                        .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                }
                if model.developerView {
                    Button("Past sessions…") { model.present(.history) }.buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
            .padding(AppSpacing.wide)
            .frame(maxWidth: 1100)
            .frame(maxWidth: .infinity)
        }
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in model.searchActive = on }
    }

    private func grid(_ entries: [NavEntry]) -> some View {
        LazyVGrid(columns: columns, alignment: .leading, spacing: AppSpacing.xl) {
            ForEach(entries) { e in NavCard(entry: e, selected: model.selectedID == e.id) }
        }
    }
}

private struct NavCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let entry: NavEntry
    let selected: Bool
    @State private var hover = false

    var body: some View {
        Button { model.openItem(entry.id) } label: {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                HStack {
                    NavMark(entry: entry, size: 34)
                    Spacer(minLength: 0)
                    if entry.needsAttention { NeedsYouDot() }
                }
                Text(entry.title).font(.system(size: 14, weight: .semibold)).lineLimit(2).multilineTextAlignment(.leading)
                if !entry.subtitle.isEmpty {
                    Text(entry.subtitle).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
                }
                HStack(spacing: AppSpacing.md) {
                    Text(entry.status).font(.system(size: 12)).foregroundStyle(entry.needsAttention ? Color.primary : Color.secondary).lineLimit(1)
                    Spacer(minLength: 0)
                    if let spend = model.requestSpend(id: entry.id) {
                        Text(Fmt.dollars(spend)).font(.system(size: 11).monospacedDigit()).foregroundStyle(.secondary)
                    }
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous)
                .fill(Color.primary.opacity(hover ? 0.08 : 0.05)))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous)
                .strokeBorder(selected ? theme.accent.opacity(0.7) : theme.border, lineWidth: selected ? 2 : 1))
            .opacity(entry.isFinished ? 0.6 : 1)
            .contentShape(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityLabel(entry.title + ", " + line(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

// MARK: Quick switcher

/// Everything at once, like a window manager's overview: a tile for each job (Factory) or session (Developer), Needs me first,
/// then each repo. Type to narrow it, arrows move, Return opens.
struct SwitcherSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme
    @FocusState private var focused: Bool
    @State private var sel: String?

    /// Fixed, so up and down move a row.
    private static let columns = 3
    private let grid = Array(repeating: GridItem(.flexible(), spacing: AppSpacing.xl, alignment: .top), count: SwitcherSheet.columns)

    private func open(_ id: String) {
        model.openItem(id)
        dismiss()
    }

    private func step(_ delta: Int, _ ids: [String]) {
        if let next = ShellNav.move(ids, from: sel, by: delta) { sel = next }
    }

    var body: some View {
        let layout = model.navLayout
        let ids = layout.ids
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(spacing: AppSpacing.lg) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField(model.developerView ? "Jump to a session" : "Jump to a job", text: $model.query)
                    .textFieldStyle(.plain).font(.system(size: 17))
                    .focused($focused)
                    .onSubmit { if let id = sel ?? ids.first { open(id) } }
                    .onKeyPress(.leftArrow) { step(-1, ids); return .handled }
                    .onKeyPress(.rightArrow) { step(1, ids); return .handled }
                    .onKeyPress(.upArrow) { step(-Self.columns, ids); return .handled }
                    .onKeyPress(.downArrow) { step(Self.columns, ids); return .handled }
                NavFilterMenu()
            }
            .padding(AppSpacing.lg)
            .background(Color.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: AppRadius.field))
            ScrollViewReader { proxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: AppSpacing.section) {
                        ForEach(layout.groups) { group in
                            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                                if !group.title.isEmpty { NavGroupTitle(group: group) }
                                LazyVGrid(columns: grid, alignment: .leading, spacing: AppSpacing.xl) {
                                    ForEach(group.entries) { e in SwitcherTile(entry: e, selected: sel == e.id) { open(e.id) }.id(e.id) }
                                }
                            }
                        }
                        if layout.isEmpty { NavNoMatch().frame(maxWidth: .infinity) }
                    }
                    .padding(.vertical, AppSpacing.xs)
                }
                .onChange(of: sel) { _, id in if let id { proxy.scrollTo(id) } }
            }
            Text("Type to narrow · arrows move · ⏎ opens · esc closes")
                .font(AppFont.meta).foregroundStyle(.tertiary)
        }
        .padding(AppSpacing.section)
        .frame(width: 880, height: 580)
        .onAppear {
            focused = true
            model.query = ""
            sel = model.navCurrentID.flatMap { ids.contains($0) ? $0 : nil } ?? ids.first
        }
        .onChange(of: model.query) { _, _ in sel = model.navLayout.ids.first }
        .onDisappear { model.query = ""; model.earlierShown = RequestList.earlierPage }
        .onExitCommand { dismiss() }
        .accessibilityLabel("Quick switcher")
    }
}

private struct SwitcherTile: View {
    @Environment(\.appTheme) private var theme
    let entry: NavEntry
    let selected: Bool
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                HStack {
                    NavMark(entry: entry, size: 30)
                    Spacer(minLength: 0)
                    if entry.needsAttention { NeedsYouDot() }
                }
                Text(entry.title).font(.system(size: 13, weight: .semibold)).lineLimit(2).multilineTextAlignment(.leading)
                Text(line(entry)).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(2).multilineTextAlignment(.leading)
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, minHeight: 112, alignment: .topLeading)
            .background(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(Color.primary.opacity(hover || selected ? 0.09 : 0.05)))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous)
                .strokeBorder(selected ? theme.accent : theme.border, lineWidth: selected ? 2 : 1))
            .opacity(entry.isFinished && !entry.unseenResult ? 0.6 : 1)
            .contentShape(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityLabel(entry.title + ", " + line(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
