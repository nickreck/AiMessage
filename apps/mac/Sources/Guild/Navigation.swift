import AgentKit
import AppKit
import SwiftUI

// How the window moves between items: the work bar under the toolbar shows one flat row of pills, a job or a task each, with a
// filter button. Both views list the same jobs and tasks and work the same way.

extension NavEntry {
    /// A task: a session sent straight to an agent. Open, it is working or needs you (a question, or a result to review); closed
    /// (its pull request merged, or closed by hand) it is Done.
    init(session s: Session, titles: [String: String] = [:]) {
        self.init(taskID: s.id, title: s.name, subtitle: [ProjectNames.joined(s.repos, titles: titles), s.model].filter { !$0.isEmpty }.joined(separator: " · "),
                  status: s.status, exited: s.exited, closed: s.closed, prState: s.prState, repo: s.repo, extraRepos: s.extraWorktrees.map(\.repo), workAgent: s.isWorkAgent,
                  updated: s.lastPromptAt ?? SessionOrder.date(s.startedAt))
    }
}

/// What every list shows, worked out once per change: the groups after paging, the pills, and the numbers on the filter controls.
struct NavSnapshot {
    var layout: NavLayout
    /// Every match in the bar's sort order, finished ones too: the filter panel's list.
    var matches: [NavEntry]
    /// The pills: the matches, flat, without finished items you have already seen (unless Done is chosen).
    var bar: [NavEntry]
    /// How many each "Show" choice lists, with the project, kind and search as they are.
    var stateCounts: [NavStateFilter: Int]
    /// How many each kind lists, with the project, "Show" choice and search as they are.
    var kindCounts: [NavKindFilter: Int]
    /// How many each "Whose" choice lists, with every other filter and the search as they are.
    var ownerCounts: [NavOwnerFilter: Int]
    /// The other people with how many items each has, with every filter but the person as they are.
    var people: [(login: String, count: Int)]
    /// How many each project has, with the "Show" choice, kind and search as they are.
    var projectCounts: [(repo: String, count: Int)]
    /// The counts with nothing filtered or searched, for the page's summary line.
    var overallCounts: [NavStateFilter: Int]
    /// How many there are with no filter or search at all.
    var unfilteredCount: Int
}

extension AppModel {
    var navSnapshot: NavSnapshot {
        let inputs = navInputs
        if let cached = navCache, cached.inputs == inputs { return cached.snapshot }
        let fresh = Self.buildNavSnapshot(inputs, fast: SnapshotFixture.shellFast)
        navCache = (inputs, fresh)
        return fresh
    }

    /// What the list is built from, read off the model.
    private var navInputs: NavInputs<Session> {
        NavInputs(works: works, sessions: sessions, closedTasks: closedTasks, teammates: teammates, query: query,
                  stateFilter: stateFilter, kindFilter: kindFilter, projectFilter: projectFilter, ownerFilter: ownerFilter,
                  personFilter: personFilter, myLogin: myLogin, grouping: grouping, barSort: barSort, groupLimits: groupLimits,
                  seenResults: seenResults, projectTitles: projectTitles, current: navCurrentID)
    }

    /// What the page lists, narrowed by the search and filters, in groups (Needs me, then repos, status or one list), cut to the
    /// first page of each.
    var navLayout: NavLayout { navSnapshot.layout }
    var stateCounts: [NavStateFilter: Int] { navSnapshot.stateCounts }
    var kindCounts: [NavKindFilter: Int] { navSnapshot.kindCounts }
    var projectCounts: [(repo: String, count: Int)] { navSnapshot.projectCounts }
    var ownerCounts: [NavOwnerFilter: Int] { navSnapshot.ownerCounts }
    var people: [(login: String, count: Int)] { navSnapshot.people }
    var overallCounts: [NavStateFilter: Int] { navSnapshot.overallCounts }
    var unfilteredCount: Int { navSnapshot.unfilteredCount }

    /// A job as an entry.
    private static func jobEntry(_ work: WorkItem, seen: Set<String>, titles: [String: String]) -> (item: RequestItem, entry: NavEntry) {
        let item = RequestList.item(work: work)
        let title = ProjectNames.joined([item.project] + item.extraProjects, titles: titles)
        return (item, NavEntry(request: item, projectTitle: title, seen: seen))
    }

    /// Builds the list from its arguments alone, so the cache keyed on `inputs` can never go stale. `fast` is the snapshot
    /// fixture's quick requests, listed instead of the errands when set.
    private static func buildNavSnapshot(_ inputs: NavInputs<Session>, fast: [FastLaneItem]?) -> NavSnapshot {
        let seen = inputs.seenResults, titles = inputs.projectTitles, query = inputs.query
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        let state = inputs.stateFilter, project = inputs.projectFilter, kind = inputs.kindFilter
        let owner = inputs.ownerFilter, person = inputs.personFilter, me = inputs.myLogin
        func projectTitle(_ name: String) -> String { ProjectNames.title(name, titles: titles) }
        func inProject(_ e: NavEntry) -> Bool { project.isEmpty || e.repos.contains(project) }
        func ownedBy(_ e: NavEntry) -> Bool { NavList.matchesOwner(e, owner: owner, person: person, me: me) }

        var all: [NavEntry] = []
        var searched: [NavEntry] = []
        for work in inputs.works {
            let (item, entry) = jobEntry(work, seen: seen, titles: titles)
            all.append(entry)
            if q.isEmpty || RequestList.matches(item, project: "", query: query, projectTitle: ProjectNames.joined(item.projects, titles: titles)) { searched.append(entry) }
        }
        if let fixed = fast {
            for f in fixed {
                let entry = NavEntry(request: RequestList.item(fast: f), projectTitle: f.project.isEmpty ? "" : projectTitle(f.project), seen: seen)
                all.append(entry)
                searched.append(entry)
            }
        } else {
            for s in inputs.sessions.filter(isTask) + inputs.closedTasks {
                let entry = NavEntry(session: s, titles: titles)
                all.append(entry)
                if q.isEmpty || s.searchText.contains(q) { searched.append(entry) }
            }
        }
        for t in inputs.teammates {
            let title = projectTitle(t.project)
            let entry = CloudTeammates.entry(t, projectTitle: title)
            all.append(entry)
            if q.isEmpty || CloudTeammates.matches(t, query: query, projectTitle: title) { searched.append(entry) }
        }
        let whose = NavList.ownerControls(searched.filter { inProject($0) && state.matches($0) && kind.matches($0) }, owner: owner, me: me)
        let shown = searched.filter { inProject($0) && state.matches($0) && kind.matches($0) && ownedBy($0) }

        // Needs me first and the newest first; finished work is "Earlier", and the paging below cuts it like any other group.
        let ordered = NavList.sorted(shown, by: .attention, repoTitle: projectTitle)
        let raw = NavList.layout(active: ordered.filter { $0.state != .finished }, earlier: ordered.filter { $0.state == .finished },
                                 grouping: inputs.grouping, repoTitle: projectTitle)
        return NavSnapshot(layout: NavList.page(raw, extra: inputs.groupLimits),
                           matches: NavList.sorted(shown, by: inputs.barSort, repoTitle: projectTitle),
                           bar: NavList.barEntries(shown, sort: inputs.barSort, includeFinished: state == .finished, current: inputs.current,
                                                   repoTitle: projectTitle),
                           stateCounts: NavList.counts(searched.filter { inProject($0) && kind.matches($0) && ownedBy($0) }),
                           kindCounts: NavList.kindCounts(searched.filter { inProject($0) && state.matches($0) && ownedBy($0) }),
                           ownerCounts: whose.counts, people: whose.people,
                           projectCounts: NavList.projects(searched.filter { state.matches($0) && kind.matches($0) && ownedBy($0) }),
                           overallCounts: NavList.counts(all), unfilteredCount: all.count)
    }

    /// The id of the open (or selected) item. An agent of a job counts as the job.
    var navCurrentID: String? {
        if let work = open?.workID { return SidebarID.work(work) }
        if let sid = open?.sessionID {
            if let s = session(sid), !s.workID.isEmpty { return SidebarID.work(s.workID) }
            return sid
        }
        return selectedID
    }

    /// The open (or selected) item, whatever the search says.
    var navCurrent: NavEntry? {
        guard let id = navCurrentID else { return nil }
        if let workID = SidebarID.workID(id) { return workItem(workID).map { Self.jobEntry($0, seen: seenResults, titles: projectTitles).entry } }
        return (session(id) ?? closedTask(id)).map { NavEntry(session: $0, titles: projectTitles) }
    }

    /// What the page and the bar call everything: jobs and tasks together.
    var navNoun: String { "Work" }

    /// The empty list's button: the start box, which starts a job or a task.
    func startNew() { newRequest() }
}

// MARK: Groups

/// A group's heading: "Needs me" in the accent colour with its count, a repo or "Earlier" quiet.
struct NavGroupTitle: View {
    @Environment(\.appTheme) private var theme
    let group: NavGroup

    var body: some View {
        HStack(spacing: AppSpacing.sm) {
            Text(group.title).font(AppFont.system(size: 11, weight: .semibold))
                .foregroundStyle(group.kind == .needsMe ? theme.accent : Color.secondary)
            if group.kind == .needsMe {
                Text("\(group.entries.count + group.hidden)").font(AppFont.system(size: 10, weight: .semibold).monospacedDigit())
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

// MARK: Empty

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

/// Under a group that has more rows than shown: the next page, or all of it when what is left is not huge.
struct NavShowMore: View {
    @EnvironmentObject var model: AppModel
    let group: NavGroup
    /// "Show all" is offered up to this many.
    private static let allLimit = 200

    var body: some View {
        if group.hidden > 0 {
            HStack(spacing: AppSpacing.xl) {
                Button("Show \(min(NavList.pageSize, group.hidden)) more (\(group.hidden) left)") { model.showMore(group) }
                if group.hidden <= Self.allLimit && group.hidden > NavList.pageSize {
                    Button("Show all") { model.showMore(group, all: true) }
                }
            }
            .buttonStyle(.link).font(AppFont.meta)
            .padding(.horizontal, AppSpacing.md).padding(.vertical, AppSpacing.xs)
        }
    }
}

// MARK: Pieces

/// The ring of a request or the dot of a session.
struct NavMark: View {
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

struct NeedsYouDot: View {
    @Environment(\.appTheme) private var theme
    var body: some View { Circle().fill(theme.bad).frame(width: 8, height: 8).accessibilityLabel("Needs you") }
}

/// The right-click menu of an entry: a job's or a task's own.
struct NavMenu: View {
    @EnvironmentObject var model: AppModel
    let entry: NavEntry

    var body: some View {
        if entry.kind == .task, let s = model.session(entry.id) { SessionMenu(session: s) } else { RequestMenu(id: entry.id) }
    }
}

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
                    Text(entry.title).font(AppFont.system(size: 13, weight: .semibold)).lineLimit(1)
                    Text(navLine(entry)).font(AppFont.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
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
        .accessibilityLabel(entry.title + ", " + navLine(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

// MARK: The filter panel

/// What the bar's filter button opens: a search box, the filters and the sort, then every match (finished ones too) in the
/// chosen order. The arrow keys move, Return opens.
struct NavFilterPanel: View {
    @EnvironmentObject var model: AppModel
    @FocusState private var searchFocused: Bool

    private func open(_ id: String) {
        model.openItem(id)
        model.navListOpen = false
    }

    private func step(_ delta: Int) {
        if let next = ShellNav.move(model.navSnapshot.matches.map(\.id), from: model.selectedID, by: delta) { model.selectedID = next }
    }

    var body: some View {
        let matches = model.navSnapshot.matches
        VStack(spacing: AppSpacing.md) {
            ListSearchField(text: $model.query, focus: $searchFocused) {
                if model.selectedID.map({ id in matches.contains { $0.id == id } }) != true { model.selectedID = matches.first?.id }
                if let id = model.selectedID { open(id) }
            }
            .onKeyPress(.downArrow) { step(1); return .handled }
            .onKeyPress(.upArrow) { step(-1); return .handled }
            NavControls(style: .panel, showsLayout: false)
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
                        ForEach(matches) { e in NavRow(entry: e, selected: model.selectedID == e.id) { open(e.id) }.id(e.id) }
                        footer("Past errands…") { model.navListOpen = false; model.present(.history) }
                        if matches.isEmpty { NavNoMatch() }
                    }
                }
                .onChange(of: model.selectedID) { _, id in if let id { proxy.scrollTo(id) } }
            }
        }
        .padding(AppSpacing.lg)
        .zoomedFrame(width: 420, height: 520)
        .onAppear { searchFocused = true }
        .onDisappear { model.query = "" }
        .accessibilityLabel("Filter \(model.navNoun.lowercased())")
    }

    private func footer(_ title: String, action: @escaping () -> Void) -> some View {
        Button(title, action: action).buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
            .padding(.horizontal, AppSpacing.md).padding(.vertical, AppSpacing.sm)
    }
}

// MARK: The bar under the toolbar

/// The strip under the toolbar while something is open (not on the page): a way back to the page, a filter button, then one
/// flat row of pills, a job or a task each. Nothing is grouped or folded; the filter narrows and sorts them.
struct NavBar: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    var body: some View {
        if !model.showingPage {
            VStack(spacing: 0) {
                HStack(spacing: AppSpacing.md) {
                    pageButton
                    if model.navStyle == .overview {
                        title
                    } else {
                        filterButton
                        pills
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
                if on, model.navStyle != .overview {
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

    /// ‹ Work: back to the page.
    private var pageButton: some View {
        Button { model.showPage() } label: {
            HStack(spacing: AppSpacing.xs) {
                Image(systemName: "chevron.left").font(AppFont.system(size: 11, weight: .semibold))
                Text(model.navNoun).font(AppFont.system(size: 13))
            }
            .padding(.horizontal, AppSpacing.lg).padding(.vertical, 4)
            .background(Capsule().fill(Color.primary.opacity(0.07)))
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .help(model.tip("Back to all work", "sidebar"))
        .accessibilityLabel("All work")
    }

    /// Page only: the open item's name.
    @ViewBuilder
    private var title: some View {
        if let current = model.navCurrent {
            Text(current.title).font(AppFont.system(size: 13, weight: .semibold)).lineLimit(1)
        } else {
            Text("New commission or errand").font(AppFont.system(size: 13, weight: .semibold))
        }
    }

    /// Filter, sort and search: opens the panel. Filled, with a count, while a filter is on.
    private var filterButton: some View {
        let on = model.filtersActive
        return Button { model.navListOpen.toggle() } label: {
            HStack(spacing: AppSpacing.xs) {
                Image(systemName: on ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle")
                    .font(AppFont.system(size: 16)).foregroundStyle(on ? theme.accent : Color.primary)
                if on {
                    Text("\(model.activeFilterCount)").font(AppFont.system(size: 11, weight: .semibold).monospacedDigit())
                        .foregroundStyle(theme.onAccent).padding(.horizontal, 5).padding(.vertical, 1)
                        .background(Capsule().fill(theme.accent))
                }
            }
            .frame(minWidth: 28, minHeight: 26).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Filter, sort and search your work")
        .accessibilityLabel("Filter work")
        .accessibilityValue(on ? "\(model.activeFilterCount) on" : "none on")
        .popover(isPresented: $model.navListOpen, arrowEdge: .bottom) { NavFilterPanel() }
    }

    /// Every job and task that matches, one pill each, in the chosen order.
    private var pills: some View {
        let bar = model.navSnapshot.bar
        return ScrollViewReader { proxy in
            ScrollView(.horizontal) {
                LazyHStack(spacing: AppSpacing.sm) {
                    ForEach(bar) { e in NavTab(entry: e, selected: model.navCurrentID == e.id).id(e.id) }
                    if bar.isEmpty {
                        Text(model.filtersActive ? "Nothing matches these filters" : "Nothing open yet")
                            .font(AppFont.system(size: 12)).foregroundStyle(.secondary).padding(.horizontal, AppSpacing.md)
                    }
                }
                .padding(.vertical, 2)
            }
            .scrollIndicators(.hidden)
            .onChange(of: model.navCurrentID) { _, id in if let id { withAnimation { proxy.scrollTo(id) } } }
        }
    }

    @ViewBuilder
    private var actions: some View {
        StartBar()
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
                Text(NavList.tabTitle(entry.title)).font(AppFont.system(size: 12, weight: selected ? .semibold : .regular)).lineLimit(1)
                if entry.needsAttention { NeedsYouDot() }
            }
            .padding(.horizontal, AppSpacing.lg).padding(.vertical, 4)
            .background(Capsule().fill(selected ? theme.accent.opacity(0.22) : (hover ? Color.primary.opacity(0.08) : Color.primary.opacity(0.04))))
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help(entry.title + "\n" + navLine(entry))
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityLabel(entry.title + ", " + navLine(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

// MARK: Quick switcher

/// Everything at once, like a window manager's overview: a tile for each job and task, Needs me first, then each repo. Type to narrow it, arrows move, Return opens.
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
                TextField("Jump to a commission or errand", text: $model.query)
                    .textFieldStyle(.plain).font(AppFont.system(size: 17))
                    .focused($focused)
                    .onSubmit { if let id = sel ?? ids.first { open(id) } }
                    .onKeyPress(.leftArrow) { step(-1, ids); return .handled }
                    .onKeyPress(.rightArrow) { step(1, ids); return .handled }
                    .onKeyPress(.upArrow) { step(-Self.columns, ids); return .handled }
                    .onKeyPress(.downArrow) { step(Self.columns, ids); return .handled }
            }
            .padding(AppSpacing.lg)
            .background(Color.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: AppRadius.field))
            NavControls(style: .page, showsLayout: false)
            ScrollViewReader { proxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: AppSpacing.section) {
                        ForEach(layout.groups) { group in
                            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                                if !group.title.isEmpty { NavGroupTitle(group: group) }
                                LazyVGrid(columns: grid, alignment: .leading, spacing: AppSpacing.xl) {
                                    ForEach(group.entries) { e in SwitcherTile(entry: e, selected: sel == e.id) { open(e.id) }.id(e.id) }
                                }
                                NavShowMore(group: group)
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
        .zoomedFrame(width: 880, height: 580)
        .onAppear {
            focused = true
            model.query = ""
            sel = model.navCurrentID.flatMap { ids.contains($0) ? $0 : nil } ?? ids.first
        }
        .onChange(of: model.query) { _, _ in sel = model.navLayout.ids.first }
        .onDisappear { model.query = "" }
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
                Text(entry.title).font(AppFont.system(size: 13, weight: .semibold)).lineLimit(2).multilineTextAlignment(.leading)
                Text(navLine(entry)).font(AppFont.system(size: 12)).foregroundStyle(.secondary).lineLimit(2).multilineTextAlignment(.leading)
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
        .accessibilityLabel(entry.title + ", " + navLine(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
