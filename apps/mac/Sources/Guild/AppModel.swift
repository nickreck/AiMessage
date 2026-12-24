import AgentKit
import AppKit
import SwiftUI
import UserNotifications

@MainActor
final class AppModel: ObservableObject {
    static let shared = AppModel()

    @Published private(set) var sessions: [Session] = []
    /// The open work items (GET /v1/work), newest first as the daemon sends them.
    @Published var works: [WorkItem] = []
    /// The autonomy presets (GET /v1/work/policy); empty until first loaded.
    @Published var policySet = WorkPolicySet()
    @Published private(set) var budget: JSON = [:]
    /// Display names of the projects that have one, by project name (the repo's identifier).
    @Published private(set) var projectTitles: [String: String] = [:]
    @Published private(set) var settings: JSON = [:] {
        didSet {
            keymap = Self.keymap(for: settings)
            activeScheme = Self.activeScheme(in: settings)
            theme = AppTheme(activeScheme)
            syncAppAppearance()
        }
    }
    /// Per-session PR/CI and cost figures for the session list.
    @Published private(set) var stats: [String: SessionStat] = [:]
    /// What the sidebar highlights: a request ("w:<id>") or a session id. Nothing selected (the start box) at first.
    @Published var selectedID: String?
    @Published var open: OpenTarget? {
        didSet {
            if open != nil { showingPage = false }
            if open != oldValue { Task { await reportViewing() } }
        }
    }
    /// The two sessions of the last compare run, and whether they show side by side.
    @Published var comparePair: [String] = []
    /// The manager and worker sessions of a work item opened side by side; empty when none is.
    @Published var workPair: [String] = []
    @Published var splitCompare = true {
        didSet { if splitCompare != oldValue { Task { await reportViewing() } } }
    }
    @Published var sheet: SheetKind?
    @Published var status = "Connecting"
    @Published var toast: String?
    /// Goes up when the daemon changes to-dos on its own (a to-do named from its description), so open lists reload.
    @Published var todosRevision = 0
    /// Counts the `bugs` events, so the all-bugs sheet reloads when a bug changes.
    @Published var bugsRevision = 0
    /// Counts the `links` events once a burst has settled, so each Related work section reloads when a link changes.
    @Published var linksRevision = 0
    /// The pending bump of `linksRevision`, so a burst of link changes reloads the sections once.
    var linksReload: Task<Void, Never>?
    /// Teammates' commissions and errands in the projects that sync (CloudTeammates), for the one list.
    @Published var teammates: [CloudTeammateItem] = []
    /// Counts the `cloud` events, so the Cloud sync pane and teammates' pages read the mirror again.
    @Published var cloudRevision = 0
    /// The data of the last `cloud` event (nil for a reconnect), for the teammate page to tell whether it is about it.
    var lastCloudEvent: CloudEvent?
    /// The state of cloud sync and what the synced repos share: one for the Cloud sync pane and every Share with repo
    /// menu, so a share or an approval shows everywhere at once.
    lazy var cloudSync = CloudSyncModel(daemon: client)
    /// The pending reload of `teammates`, so a burst of cloud events reads the mirror once.
    var teammatesReload: Task<Void, Never>?
    /// Who else is looking at this Mac's and teammates' synced items right now (GET /v1/cloud/presence), for the faces.
    @Published var viewers: [CloudViewer] = []
    /// The pending reload of `viewers`, so a burst of presence changes reads the daemon once.
    var viewersReload: Task<Void, Never>?
    @Published var update: JSON?
    @Published var query = "" {
        didSet { if query != oldValue { resetPaging() } }
    }
    @Published var searchActive = false
    @Published var focusSearch = false
    /// Set by New request: the start box takes it and puts the cursor in its box.
    @Published var composeFocusPending = false
    /// Set with New job or New task: which mode the start box opens in (the box takes it with the cursor).
    @Published var composeMode: StartMode?
    /// A request to open the Quick task panel; the New menu on the work page takes it, and it expires if none does.
    @Published var quickRequest = PendingRequest()
    /// The main window.
    weak var window: NSWindow?

    /// Fades the whole window from what it shows now to what the next layout change makes it show. The sidebar width,
    /// the page, the hint bar and the toolbar items all change at once; the dissolve makes that one calm change
    /// instead of several things snapping. Skipped when Reduce Motion is on.
    func dissolveWindow() {
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion,
              let layer = window?.contentView?.superview?.layer ?? window?.contentView?.layer else { return }
        let fade = CATransition()
        fade.type = .fade
        fade.duration = 0.25
        fade.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
        layer.add(fade, forKey: "navDissolve")
    }

    /// How the window moves between items: a row of pills with a filter, or the page only.
    @Published private(set) var navStyle = NavStyle.resolve(stored: UserDefaults.standard.string(forKey: NavStyle.storageKey))
    /// Whether the work bar's filter panel is open.
    @Published var navListOpen = false

    /// How big text, icons and the columns that hold text are drawn: 1 is 100%. Remembered across launches.
    @Published private(set) var zoom = Zoom.resolve(stored: UserDefaults.standard.object(forKey: Zoom.storageKey) as? Double)

    func setZoom(_ value: Double) {
        let next = Zoom.clamp(value)
        guard next != zoom else { return }
        UserDefaults.standard.set(next, forKey: Zoom.storageKey)
        zoom = next
    }
    func zoomIn() { setZoom(Zoom.zoomIn(zoom)) }
    func zoomOut() { setZoom(Zoom.zoomOut(zoom)) }
    func resetZoom() { setZoom(Zoom.standard) }

    /// Changes the navigation style, dissolving between the two layouts.
    func setNavStyle(_ style: NavStyle) {
        guard style != navStyle else { return }
        dissolveWindow()
        UserDefaults.standard.set(style.rawValue, forKey: NavStyle.storageKey)
        navListOpen = false
        navStyle = style
    }

    /// The project filter: a project name, or "" for every project. Remembered across launches.
    @Published var projectFilter = UserDefaults.standard.string(forKey: AppModel.projectFilterKey) ?? "" {
        didSet {
            guard projectFilter != oldValue else { return }
            UserDefaults.standard.set(projectFilter, forKey: Self.projectFilterKey)
            resetPaging()
        }
    }
    static let projectFilterKey = "factory.projectFilter"
    /// The "Show" filter (needs you, working, finished). Not remembered: a filter should never hide things
    /// after a relaunch.
    @Published var stateFilter = NavStateFilter.all {
        didSet { if stateFilter != oldValue { resetPaging() } }
    }
    /// The "Kind" filter (jobs, tasks). Not remembered, like the Show filter.
    @Published var kindFilter = NavKindFilter.all {
        didSet { if kindFilter != oldValue { resetPaging() } }
    }
    /// The "Whose" filter (all, mine, others). Not remembered, like the Kind filter.
    @Published var ownerFilter = NavOwnerFilter.all {
        didSet {
            guard ownerFilter != oldValue else { return }
            if ownerFilter != .others { personFilter = "" }
            resetPaging()
        }
    }
    /// One other person's login to show, or "" for anyone. Choosing a person shows Others. Not remembered.
    @Published var personFilter = "" {
        didSet {
            guard personFilter != oldValue else { return }
            if !personFilter.isEmpty { ownerFilter = .others }
            resetPaging()
        }
    }
    /// The login this Mac is signed in to Guild Cloud as; empty when signed out. Decides which synced items are mine.
    @Published var myLogin = ""
    /// How the work bar orders its pills. Remembered.
    @Published var barSort = NavSort.resolve(stored: UserDefaults.standard.string(forKey: NavSort.storageKey)) {
        didSet { if barSort != oldValue { UserDefaults.standard.set(barSort.rawValue, forKey: NavSort.storageKey) } }
    }
    /// Group the lists by repo (project), under the Needs me group. Remembered.
    @Published var grouping = NavGrouping.resolve(
        stored: UserDefaults.standard.string(forKey: NavGrouping.storageKey),
        legacyByRepo: UserDefaults.standard.object(forKey: NavGrouping.legacyKey) as? Bool) {
        didSet {
            guard grouping != oldValue else { return }
            UserDefaults.standard.set(grouping.rawValue, forKey: NavGrouping.storageKey)
            resetPaging()
        }
    }
    /// Cards or rows on the page. Remembered.
    @Published var pageLayout = NavPageLayout.resolve(stored: UserDefaults.standard.string(forKey: NavPageLayout.storageKey)) {
        didSet { if pageLayout != oldValue { UserDefaults.standard.set(pageLayout.rawValue, forKey: NavPageLayout.storageKey) } }
    }
    /// The Work page is on screen: the home, until something is opened.
    @Published var showingPage = true
    /// Repo groups folded away in the sidebar (by group id). Remembered.
    @Published var collapsedGroups = Set(UserDefaults.standard.stringArray(forKey: AppModel.collapsedGroupsKey) ?? []) {
        didSet { if collapsedGroups != oldValue { UserDefaults.standard.set(Array(collapsedGroups), forKey: Self.collapsedGroupsKey) } }
    }
    static let collapsedGroupsKey = "ui.collapsedGroups"
    /// Results (delivered jobs, finished sessions) the owner has looked at. A result not in here is under Needs me. Remembered,
    /// newest last, capped.
    @Published private(set) var seenResults: Set<String> = Set(UserDefaults.standard.stringArray(forKey: AppModel.seenResultsKey) ?? [])
    private var seenOrder = UserDefaults.standard.stringArray(forKey: AppModel.seenResultsKey) ?? []
    static let seenResultsKey = "ui.seenResults"

    func markSeen(_ id: String) {
        guard !seenResults.contains(id) else { return }
        seenResults.insert(id)
        seenOrder.append(id)
        if seenOrder.count > 500 { seenOrder.removeFirst(seenOrder.count - 500); seenResults = Set(seenOrder) }
        UserDefaults.standard.set(seenOrder, forKey: Self.seenResultsKey)
        updateBadge()
    }

    /// Any filter set: the project (repo), the "Show" choice, the kind or whose.
    var filtersActive: Bool { activeFilterCount > 0 }
    /// How many filters are set, for the badge on the bar's filter button. Whose counts once, with or without a person.
    var activeFilterCount: Int {
        [stateFilter != .all, kindFilter != .all, !projectFilter.isEmpty, ownerFilter != .all].filter { $0 }.count
    }
    func clearFilters() {
        stateFilter = .all
        kindFilter = .all
        ownerFilter = .all
        personFilter = ""
        projectFilter = ""
    }
    /// Rows asked for beyond the first page, by group id ("Show more"). Transient: a search, a filter or another grouping starts
    /// again from the first page, so a long list never stays open behind a filter.
    @Published var groupLimits: [String: Int] = [:]
    func resetPaging() { if !groupLimits.isEmpty { groupLimits = [:] } }
    func showMore(_ group: NavGroup, all: Bool = false) { groupLimits[group.id, default: 0] += all ? group.hidden : NavList.pageSize }
    /// The list, its counts and its first pages, with the inputs they were built from: built again only when those change.
    var navCache: (inputs: NavInputs<Session>, snapshot: NavSnapshot)?
    /// The skill library, for naming the skills a task uses. Empty until a request page asks for it.
    @Published private(set) var skillLibrary: [SkillItem] = []
    /// The projects, by name, in the order the daemon lists them.
    @Published private(set) var projectNames: [String] = []
    /// True after the first attempt to load sessions, whether or not it worked.
    @Published private(set) var loaded = false
    /// True once the settings (and so the colour scheme) have been read, or the attempt failed. The window stays hidden until then.
    @Published private(set) var themeReady = false
    @Published private(set) var version = ""

    let client = DaemonClient(socketPath: DaemonClient.defaultSocket())
    var openWindow: (() -> Void)?
    /// Set by the root view from @Environment(\.openSettings).
    var openSettings: (() -> Void)?
    /// True once the daemon said it is quitting, so the app should close without asking it again.
    private(set) var daemonQuit = false
    private var booted = false
    /// The pending reload of the lists events changed: it waits for a burst to settle, then reads `pendingReload`.
    private var reloadTask: Task<Void, Never>?
    /// The lists events asked to read again that no reload has read yet.
    private var pendingReload: ReloadPlan = []
    /// True while a reload reads the lists; events meanwhile add to `pendingReload` and it reads them before it ends.
    private var reloading = false

    private init() {}

    // MARK: Chat sessions

    /// One thread per chat session, kept for the life of the app so changes keep arriving while it is off screen.
    private var chats: [String: ChatController] = [:]

    func chat(for id: String) -> ChatController {
        if let c = chats[id] { return c }
        let c = ChatController(sessionID: id, client: client)
        chats[id] = c
        return c
    }

    /// Stops following a session's thread when nothing shows it: the request page's live box follows
    /// one agent at a time and lets go of it when it moves on. A session that is open stays followed.
    func releaseChat(for id: String) {
        guard selectedID != id, splitPartner != id else { return }
        chats[id] = nil
    }

    /// After the stream reconnects, anything may have been missed.
    private func resyncChats() {
        for c in chats.values { Task { await c.load() } }
    }

    // MARK: Work controllers

    /// One controller per work item, kept for the life of the app so the ledger keeps merging while off screen.
    private var workControllers: [String: WorkController] = [:]

    func workController(for id: String) -> WorkController {
        if let c = workControllers[id] { return c }
        let c = WorkController(workID: id, client: client)
        workControllers[id] = c
        return c
    }

    /// Refetches every work item the app has looked at: after a reconnect, events may have been missed.
    func resyncWork() {
        for c in workControllers.values { Task { await c.refresh() } }
    }

    func workChanged(_ id: String) {
        workControllers[id]?.receive()
    }

    // MARK: Derived state

    /// Closed tasks (merged or closed), newest first: listed as Done. Loaded apart from the open sessions.
    @Published var closedTasks: [Session] = []
    private var closedTasksLoaded = false
    private var openSessionIDs: Set<String> = []

    /// A task: a session sent straight to an agent, that belongs to no job (a job's manager, builder and reviewer are part of it).
    static func isTask(_ s: Session) -> Bool { s.workID.isEmpty && !s.isWorkAgent }

    /// Fast lane requests: quick sessions that belong to no job, as the request list (and the Dock badge) counts them.
    var fastLane: [FastLaneItem] {
        if let fixed = SnapshotFixture.shellFast { return fixed }
        return sessions.filter { $0.isQuick && $0.workID.isEmpty }.map {
            FastLaneItem(id: $0.id, name: $0.name, project: $0.repo, status: $0.status, exited: $0.exited,
                         updatedAt: $0.startedAt, costUSD: stats[$0.id]?.costUSD)
        }
    }

    /// Every request, planned or quick, as the list shows it (before the project filter and the search).
    var requestItems: [RequestItem] { RequestList.items(works: works, fast: fastLane) }

    /// Every session, in display order (every session, each work agent too). The search narrows it.
    var sidebarEntries: [SidebarEntry] {
        SidebarEntry.build(sessions: sessions, works: [], query: query)
    }

    /// The ids ⌘-number, j/k and next/previous walk, in display order: the groups top to bottom, leaving out the rows of a
    /// project folded away on the page.
    var navIDs: [String] {
        let layout = navLayout
        guard showingPage else { return layout.ids }
        return layout.groups.filter { $0.kind != .repo || !collapsedGroups.contains($0.id) }.flatMap { $0.entries.map(\.id) }
    }

    /// Decisions waiting on you across all requests: open questions and approvals, plus fast lane runs waiting for approval.
    var needsYouCount: Int {
        WorkNeeds.total(works) + fastLane.filter { $0.status == "approval" && !$0.exited }.count
    }

    var selected: Session? { sessions.first { $0.id == selectedID } }
    var selectedWork: WorkItem? {
        guard let id = SidebarID.workID(selectedID) else { return nil }
        return works.first { $0.id == id }
    }

    /// The commission whose page is on screen, if any.
    var shownWorkID: String? {
        WorkPages.shownWorkID(showingPage: showingPage, open: open.map { $0.workID.map(OpenedTarget.work) ?? .other }, selection: selectedID)
    }

    /// Moves the commission on screen to its next or previous page.
    func stepWorkPage(_ delta: Int) {
        guard let id = shownWorkID else { return }
        workController(for: id).stepPage(delta)
    }

    func session(_ id: String) -> Session? { sessions.first { $0.id == id } }
    /// A closed task, as listed under Done.
    func closedTask(_ id: String) -> Session? { closedTasks.first { $0.id == id } }

    /// The keymap in force: the preset of the key style (Vim unless set to Classic) with the user's overrides over it. Worked out
    /// when the settings change, as every key press and many views read it.
    private(set) var keymap = AppModel.keymap(for: [:])

    private static func keymap(for settings: JSON) -> [String: [String]] {
        KeyPresets.effective(style: KeyPresets.style(settings.str("key_style")), overrides: parseKeymap(settings["keymap"]))
    }

    /// "vim" or "classic", from the `key_style` setting; empty means Vim.
    var keyStyle: String { KeyPresets.style(settings.str("key_style")) }

    /// Who the user is, from the `audience` setting; missing means engineer.
    /// Set only by the snapshot hook, which must keep its audience when settings load from the daemon.
    private var snapshotAudience: UserAudience?
    var audience: UserAudience { snapshotAudience ?? UserAudience(setting: settings.str("audience")) }

    /// Engineers see the key hints; domain experts don't (every key still works for them).
    var isEngineer: Bool { audience.showsKeys }

    /// The first key label for an action, or "" when it has none or keys are hidden.
    func firstKey(_ action: String) -> String {
        KeyHints.firstKey(keymap[action] ?? [], for: audience)
    }

    /// Every key label of an action, or "" when it has none or keys are hidden.
    func keys(_ action: String) -> String {
        KeyHints.keys(keymap[action] ?? [], for: audience)
    }

    /// A key written out by hand ("⌘P"), or "" when keys are hidden.
    func keyHint(_ text: String) -> String {
        KeyHints.literal(text, for: audience)
    }

    /// Tooltip text: the control's name, then its hotkeys when it has any and keys are shown.
    func tip(_ name: String, _ action: String? = nil) -> String {
        KeyHints.tip(name, keys: action.flatMap { keymap[$0] } ?? [], for: audience)
    }

    /// Tooltip for a control with no keymap action: the name, then the hand-written key, for engineers only.
    func tip(_ name: String, literalKeys key: String) -> String {
        KeyHints.tip(name, literalKeys: key, for: audience)
    }

    /// A caption: the plain sentence, then the hand-written key sentence, for engineers only.
    func caption(_ sentence: String, keys: String) -> String {
        KeyHints.caption(sentence, keys: keys, for: audience)
    }

    /// For the snapshot hook: draws the pages as the given audience would see them.
    func setSnapshotAudience(_ audience: UserAudience) { snapshotAudience = audience }

    var notifyEnabled: Bool { settings["notify"] == nil ? true : settings.bool("notify") }

    /// The colours of the active scheme, worked out when the settings change.
    private(set) var theme = AppTheme()

    /// Alerts, confirmation dialogs, menus and file panels are AppKit and follow the app
    /// appearance, not SwiftUI's color scheme, so keep it in step with the theme. This runs
    /// only when settings change and only writes a different value: setting it from inside
    /// a view update re-triggers every hosting view's environment and loops the layout pass.
    private func syncAppAppearance() {
        let name = theme.appAppearanceName
        guard NSApp.appearance?.name != name else { return }
        NSApp.appearance = name.flatMap(NSAppearance.init(named:))
    }

    /// The colour scheme chosen in Settings, nil for the system's; worked out when the settings change.
    private(set) var activeScheme: JSON?

    private static func activeScheme(in settings: JSON) -> JSON? {
        let name = settings.str("active_scheme")
        return settings.list("schemes").first { $0.str("name") == name }
    }

    // MARK: Lifecycle

    func boot() async {
        guard !booted else { return }
        booted = true
        await ensureDaemon()
        await reloadSettings()
        themeReady = true
        await reload()
        await checkHealth()
        listen()
        startBudgetPoll()
        startViewingLoop()
        await checkUpdate(userInitiated: false)
        await checkOnboarding()
    }

    /// Reads the version, and cancels a quit an earlier run left scheduled in the daemon.
    private func checkHealth() async {
        guard let obj = try? await client.json("GET", "/v1/health") as? JSON else { return }
        if !obj.str("version").isEmpty { version = obj.str("version") }
        if obj.bool("quit_pending") {
            _ = try? await client.post("/v1/quit", ["when": "cancel"])
            toast = "Cancelled the scheduled quit; Guild keeps running"
        }
    }

    func ensureDaemon() async {
        if (try? await client.get("/v1/health")) != nil { return }
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: daemonBinary())
        proc.arguments = ["daemon"]
        proc.standardOutput = FileHandle.nullDevice
        proc.standardError = FileHandle.nullDevice
        do { try proc.run() } catch {
            status = "Could not start the daemon: \(error.localizedDescription)"
            return
        }
        for _ in 0..<50 {
            if (try? await client.get("/v1/health")) != nil { return }
            try? await Task.sleep(for: .milliseconds(100))
        }
        status = "The daemon did not start"
    }

    private func daemonBinary() -> String {
        let beside = Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/guild-cli").path
        if FileManager.default.isExecutableFile(atPath: beside) { return beside }
        for candidate in ["/opt/homebrew/bin/guild", "/usr/local/bin/guild"]
        where FileManager.default.isExecutableFile(atPath: candidate) {
            return candidate
        }
        return beside
    }

    func reload() async {
        await reloadSessions()
        // Refresh fixes a stale Done list too: reloadSessions fetches the closed tasks only when the open ones change.
        await reloadClosedTasks()
        await reloadWorks()
        await reloadStats()
        await reloadBudget()
        await reloadSettings()
        await reloadProjects()
    }

    func reloadSkills() async {
        if SnapshotFixture.useFixtures { skillLibrary = SkillItem.list(SnapshotFixture.skills); return }
        guard let obj = try? await getJSON("/v1/skills") else { return }
        let next = SkillItem.list(obj)
        if next != skillLibrary { skillLibrary = next }
    }

    /// What to show for a project: its display name, else its name.
    func projectTitle(_ name: String) -> String { ProjectNames.title(name, titles: projectTitles) }

    func reloadProjects() async {
        guard let obj = try? await client.json("GET", "/v1/repos") as? JSON else { return }
        let repos = SnapshotFixture.shellProjects ?? obj.list("repos")
        let next = ProjectNames.titles(from: repos)
        if next != projectTitles { projectTitles = next }
        let names = repos.map { $0.str("name") }
        if names != projectNames { projectNames = names }
        // A filter on a project that was removed would show an empty list with no way to see why.
        if !projectFilter.isEmpty, !names.contains(projectFilter) { projectFilter = "" }
    }

    /// Sets a project's display name; an empty title goes back to showing its name.
    func renameProject(_ name: String, to title: String) async throws {
        let path = "/v1/repos/" + (name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? name)
        _ = try await client.json("PATCH", path, ["title": title])
        await reloadProjects()
    }

    func reloadSessions() async {
        do {
            let obj = try await client.json("GET", "/v1/sessions") as? JSON ?? [:]
            let next = SessionOrder.sorted(obj.list("sessions").compactMap(Session.init),
                                           pinned: \.pinned, status: \.status, prompted: \.lastPromptAt)
            if next != sessions { sessions = next }
            if status != "Ready" { status = "Ready" }
            // The closed tasks change only when an open one closes (or one is reopened): fetch them again then, without holding
            // up this refresh.
            let ids = Set(sessions.map(\.id))
            if ids != openSessionIDs || !closedTasksLoaded {
                openSessionIDs = ids
                Task { await reloadClosedTasks() }
            }
        } catch {
            let message = "\(error)"
            if status != message { status = message }
        }
        if !loaded { loaded = true }
        // A selection that is gone falls back to nothing selected (the start box). A task that just closed stays selected: it is
        // listed as Done.
        if let id = selectedID, session(id) == nil, closedTask(id) == nil, SidebarID.isSession(id), !CloudTeammates.isTeammate(id) { selectedID = nil }
        if let id = open?.sessionID, session(id) == nil { open = nil }
        if !comparePair.isEmpty {
            let kept = comparePair.filter { session($0) != nil }
            let pruned = kept.count < 2 ? [] : kept
            if pruned != comparePair { comparePair = pruned }
        }
        if !workPair.isEmpty {
            let pruned = SplitPairing.pruned(workPair) { session($0) != nil }
            if pruned != workPair { workPair = pruned }
        }
        updateBadge()
        reclassifyAlerts()
    }

    /// Closed tasks, newest first, as GET /v1/sessions?closed=1 lists them (the newest 200). A task is listed as Done once closed.
    func reloadClosedTasks() async {
        guard let obj = try? await client.json("GET", "/v1/sessions?closed=1") as? JSON else { return }
        let open = Set(sessions.map(\.id))
        let next = obj.list("sessions").compactMap(Session.init)
            .filter { $0.closed && !open.contains($0.id) && $0.workID.isEmpty && !$0.isWorkAgent }
        closedTasksLoaded = true
        if next != closedTasks { closedTasks = next }
        updateBadge()
        reclassifyAlerts()
    }

    func reloadBudget() async {
        if let obj = try? await client.json("GET", "/v1/budget") as? JSON, !sameJSON(obj, budget) { budget = obj }
    }

    func reloadStats() async {
        guard let obj = try? await client.json("GET", "/v1/sessions/stats") as? JSON else { return }
        var next: [String: SessionStat] = [:]
        for (id, value) in obj.obj("sessions") { if let row = value as? JSON { next[id] = SessionStat(row) } }
        if next != stats { stats = next }
    }

    func reloadSettings() async {
        if let obj = try? await client.json("GET", "/v1/settings") as? JSON, !sameJSON(obj, settings) { settings = obj }
    }

    /// Spend changes while agents run, and no event reloads the budget (see ReloadPlan),
    /// so the title bar would freeze. Poll it while the app lives.
    private func startBudgetPoll() {
        Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(15))
                guard let self else { return }
                await self.reloadBudget()
                await self.reloadStats()
            }
        }
    }

    /// Reads the lists of `plan` again once a burst of events has settled. A reload never overlaps another: what arrives while
    /// one runs is read by it once more before it ends.
    private func scheduleReload(_ plan: ReloadPlan) {
        guard !plan.isEmpty else { return }
        pendingReload.formUnion(plan)
        guard !reloading else { return }
        reloadTask?.cancel()
        reloadTask = Task {
            try? await Task.sleep(for: .milliseconds(150))
            if Task.isCancelled { return }
            await runPendingReloads()
        }
    }

    private func runPendingReloads() async {
        reloading = true
        defer { reloading = false }
        while !pendingReload.isEmpty {
            let plan = pendingReload
            pendingReload = []
            if plan.contains(.sessions) { await reloadSessions() }
            if plan.contains(.works) { await reloadWorks() }
        }
    }

    private func refreshMyLogin() {
        Task {
            guard let login = await CloudTeammates.signedInLogin(daemon: client), login != myLogin else { return }
            myLogin = login
        }
    }

    private func listen() {
        let stream = client.events()
        Task {
            for await data in stream {
                guard let ev = (try? JSONSerialization.jsonObject(with: data)) as? JSON else { continue }
                let type = ev.str("type")
                scheduleReload(ReloadPlan.after(event: type))
                switch type {
                case "hello":
                    status = "Ready"
                    cloudChanged(nil)
                    refreshMyLogin()
                    resyncChats()
                    resyncWork()
                case "chat":
                    let change = ev.obj("data")
                    chats[change.str("session")]?.receive(change)
                case "work":
                    workChanged(ev.obj("data").str("id"))
                case "bugs":
                    bugsRevision += 1
                    workControllers[ev.obj("data").str("work_id")]?.receiveBugs()
                case "links":
                    scheduleLinksReload()
                case "todos":
                    todosRevision += 1
                case "cloud":
                    let event = CloudEvent(ev.obj("data"))
                    cloudChanged(event)
                    if event.repo.isEmpty { refreshMyLogin() } // a sign-in or status change, not a record
                case "quit":
                    if !quitting {
                        daemonQuit = true
                        NSApp.terminate(nil)
                    }
                case "_disconnected":
                    status = "Disconnected from the daemon"
                case "notify":
                    notify(ev.obj("data"))
                case "toast":
                    let message = ev.obj("data").str("message")
                    if !message.isEmpty { toast = message }
                default:
                    break
                }
            }
        }
    }

    // MARK: Compare and navigation helpers

    func isCompare(_ id: String) -> Bool { comparePair.count == 2 && comparePair.contains(id) }

    func comparePartner(of id: String) -> Session? {
        guard isCompare(id), let other = comparePair.first(where: { $0 != id }) else { return nil }
        return session(other)
    }

    func openSideBySide(_ id: String) {
        splitCompare = true
        openSession(id)
    }

    /// Opens the nth row of the sidebar (1-based): a request or a session.
    func jump(to n: Int) {
        guard let id = ShellNav.jump(navIDs, to: n) else { return }
        openItem(id)
    }

    /// The words for the nth row (1-based) of the sidebar, for the Go menu; nil past the last row.
    func navTitle(row n: Int) -> String? {
        guard let id = ShellNav.jump(navIDs, to: n) else { return nil }
        if let w = SidebarID.workID(id) { return workItem(w)?.title }
        if let t = teammate(id) { return t.title }
        return session(id)?.name
    }

    /// Opens a job (its page) or a task (its chat or terminal) by its id.
    func openItem(_ id: String) {
        if CloudTeammates.isTeammate(id) { present(.teammate(id)) } else if let work = SidebarID.workID(id) { openWork(work) } else { openSession(id) }
    }

    /// Opens the Quick task panel under the New menu, on the work page (so a New menu is on screen to take it).
    func openQuick() {
        showPage()
        let token = quickRequest.request()
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(1))
            self?.quickRequest.expire(token)
        }
    }

    /// New job: shows the start box on the right and puts the cursor in it.
    func newRequest() { startComposing(.plan) }

    /// Vim's i: the cursor in the start box, in the mode it has, bringing the box up if another page shows.
    func startTyping() { startComposing(nil) }

    /// New task: the New task sheet, with the agent, model, project and options to pick.
    func newTask() { present(.newSession(background: false, compare: false)) }

    /// The start box on the right, in Job or Task mode, with the cursor in it.
    /// nil keeps the mode the box has (Vim's i: start typing).
    func startComposing(_ mode: StartMode?) {
        if let mode { composeMode = mode }
        workPair = []
        selectedID = nil
        open = nil
        // Page only has no bar to come back from the start box with, so the job is described in the sheet.
        if navStyle == .overview {
            present(.newRequest)
            showingPage = true
            return
        }
        showingPage = false
        composeFocusPending = true
    }

    /// Goes to the Work page.
    func showPage() {
        workPair = []
        open = nil
        showingPage = true
    }

    // MARK: Viewing, badge, notifications

    /// Every pair that can be shown side by side: a compare run's two lanes, a work item's manager and worker.
    private var pairs: [[String]] { [comparePair, workPair] }

    /// The partner of the open session (its compare lane, or the other agent of its work item) while the split view is on.
    var splitPartner: String? {
        SplitPairing.partner(of: open?.sessionID, in: pairs, enabled: splitCompare) { session($0) != nil }
    }

    /// The sessions drawn as lanes of the split view, in the pair's order; empty when the open session is shown alone.
    var splitLanes: [String] {
        SplitPairing.pair(containing: open?.sessionID, in: pairs, enabled: splitCompare) { session($0) != nil } ?? []
    }

    /// True when the open session has a partner to show next to it, whether or not the split is on.
    var canSplit: Bool {
        SplitPairing.canSplit(open: open?.sessionID, in: pairs) { session($0) != nil }
    }

    /// A work item's manager and worker session ids, manager first; nil until the worker has started.
    func workPair(for workID: String) -> [String]? {
        SplitPairing.workPair(sessions.filter { $0.workID == workID }.map { ($0.id, $0.role) })
    }

    /// The work item the selected session or the open page belongs to.
    var currentWorkID: String? {
        if let id = open?.workID { return id }
        if let id = SidebarID.workID(selectedID) { return id }
        let sid = open?.sessionID ?? selectedID
        return sid.flatMap { session($0) }.flatMap { $0.workID.isEmpty ? nil : $0.workID }
    }

    /// Shows a work item's manager and worker next to each other, starting on the manager.
    func openWorkSideBySide(_ workID: String) {
        guard let pair = workPair(for: workID) else {
            toast = "The builder has not started yet."
            return
        }
        workPair = pair
        splitCompare = true
        selectedID = pair[0]
        open = .session(pair[0])
    }

    /// True when the user can actually see the main window: the app is frontmost, not hidden,
    /// and a main window is on screen (not closed, minimized or fully covered).
    var windowIsShowing: Bool {
        guard NSApp.isActive, !NSApp.isHidden else { return false }
        let mains = NSApp.windows.filter { $0.canBecomeMain && $0.identifier?.rawValue.hasPrefix("main") == true }
        // Fall back to any main-capable window if SwiftUI names it differently.
        let candidates = mains.isEmpty ? NSApp.windows.filter(\.canBecomeMain) : mains
        return candidates.contains { $0.isVisible && !$0.isMiniaturized && $0.occlusionState.contains(.visible) }
    }

    /// Sessions on screen right now: the open one, and its compare partner in the split view.
    var viewingIDs: [String] {
        guard windowIsShowing, let id = open?.sessionID else { return [] }
        return [id] + (splitPartner.map { [$0] } ?? [])
    }

    /// Request pages on screen right now (WorkView), while the app is frontmost.
    var viewingWorkIDs: [String] {
        guard windowIsShowing, let id = open?.workID ?? SidebarID.workID(selectedID) else { return [] }
        return [id]
    }

    /// Tells the daemon which sessions are visible so it only notifies about the others.
    /// The daemon forgets a session a few seconds after the last report, so going quiet is enough
    /// to start notifications again. The call runs off the main actor.
    func reportViewing() async {
        // `work_ids` is the request pages on screen, which the daemon counts as the owner's time on that request; older daemons ignore it.
        // `cloud` is the teammate page on screen, so its owner's Mac can show who is looking.
        guard let body = ViewingReport.body(ids: viewingIDs, workIDs: viewingWorkIDs, cloud: viewingCloud.map { [$0] } ?? []) else { return }
        _ = try? await client.post("/v1/viewing", body)
    }

    /// The teammate's commission or errand whose page is on screen, while the window shows.
    var viewingCloud: CloudTeammateItem? {
        guard windowIsShowing, case .teammate(let id)? = sheet else { return nil }
        return teammate(id)
    }

    private func startViewingLoop() {
        Task {
            while true {
                try? await Task.sleep(for: .seconds(2))
                await reportViewing()
            }
        }
    }

    /// App focus, hide/show, and window close/minimize/occlusion all land here.
    func appActivityChanged() {
        updateBadge()
        Task {
            // A closing window is still visible when its notification fires; look again a beat later.
            try? await Task.sleep(for: .milliseconds(60))
            await reportViewing()
        }
    }

    /// The Dock icon counts what the "Needs me" filter lists (each job or task once), in or out of the app, and clears at zero.
    func updateBadge() {
        NSApp.dockTile.badgeLabel = RequestList.dockBadge(waiting: overallCounts[.needsYou] ?? 0)
    }

    /// A `notify` event from the daemon: a session or job that needs the owner, or finished. Looking at it already: nothing. In the
    /// app, looking at something else: an alert in the window. Out of the app: a system notification.
    private func notify(_ data: JSON) {
        let id = data.str("id")
        let isWork = data.str("kind") == "work"
        let name = data.str("name").isEmpty ? NotifyText.fallbackTitle(isWork: isWork) : data.str("name")
        let status = data.str("status")
        let viewing = isWork ? viewingWorkIDs.contains(id) || (windowIsShowing && open?.workID == id) : viewingIDs.contains(id)
        let route = NotifyRoute.route(enabled: notifyEnabled, windowShowing: windowIsShowing, viewingTarget: viewing)
        guard route != .none else { return }
        if route == .system { guard Bundle.main.bundleIdentifier != nil else { return } }
        Task {
            // The notice only names the item. When it is waiting on the owner, fetch what it asks so the notice can show it and
            // take the answer; if that fails, it is the plain notice as before.
            let fetched = await noticeDetails(id: id, isWork: isWork, status: status, entryKind: data.str("entry"), entryID: data.str("entry_id"))
            // The id of a work notification is the WORK id, not a session id; its text comes from the entry kind. The entry behind
            // it says more than its kind (a budget approval is not a plan approval, the closing report is a delivery). A task's
            // text comes from its status.
            let known = isWork ? fetched.entry ?? workControllers[id]?.feed.entries.first { String($0.id) == data.str("entry_id") } : nil
            let text = NotifyText.text(isWork: isWork, status: status, entry: known, entryKind: data.str("entry"),
                                       closed: isNoticeTargetClosed(workID: isWork ? id : "", sessionID: isWork ? "" : id))
            // A closed item cannot be answered, so it keeps no buttons.
            let prompt = text.kind == .closed ? nil : fetched.prompt
            let body = text.kind == .closed ? text.body : prompt?.body ?? fetched.plainBody ?? text.body
            switch route {
            case .none: return
            case .inApp:
                postAlert(AppAlert(id: (isWork ? "work-" : "session-") + id, title: name, body: body, kind: text.kind,
                                   workID: isWork ? id : "", sessionID: isWork ? "" : id, prompt: prompt))
            case .system:
                postSystemNotification(data, id: id, isWork: isWork, title: name, body: body, prompt: prompt)
            }
        }
    }

    // MARK: In-app alerts

    @Published private(set) var alerts: [AppAlert] = []
    private var alertTimers: [String: Task<Void, Never>] = [:]

    /// Shows an alert at the top right; a newer one for the same item replaces the old, and only the newest few stay.
    func postAlert(_ alert: AppAlert) {
        alertTimers[alert.id]?.cancel()
        let reduce = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        withAnimation(AppMotion.play(AppMotion.expand, reduce: reduce)) {
            alerts.removeAll { $0.id == alert.id }
            alerts.append(alert)
            if alerts.count > 3 { alertTimers[alerts[0].id]?.cancel(); alerts.removeFirst(alerts.count - 3) }
        }
        armAlertTimer(alert)
    }

    private func armAlertTimer(_ alert: AppAlert) {
        // An alert that can be answered stays until it is answered, dismissed or opened.
        guard alert.prompt == nil else { return }
        let seconds: Double = alert.kind == .needsMe ? 12 : 8
        alertTimers[alert.id]?.cancel()
        alertTimers[alert.id] = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled else { return }
            self?.dismissAlert(alert.id)
        }
    }

    func dismissAlert(_ id: String) {
        alertTimers[id]?.cancel()
        alertTimers[id] = nil
        withAnimation(AppMotion.play(AppMotion.expand, reduce: NSWorkspace.shared.accessibilityDisplayShouldReduceMotion)) {
            alerts.removeAll { $0.id == id }
        }
    }

    /// Whether what a notice is about is closed: a task that left the open list (once the lists have loaded), or a commission
    /// closed or cancelled without a delivery (`orGone`: also one that is no longer listed at all). A delivered commission is not closed here: its page shows the deliverable.
    func isNoticeTargetClosed(workID: String, sessionID: String, orGone: Bool = false) -> Bool {
        if !workID.isEmpty {
            guard let item = workItem(workID) else { return false }
            return NotifyText.isClosedUndelivered(closed: item.closed, phase: item.phase)
        }
        if !sessionID.isEmpty {
            if let s = session(sessionID) { return s.closed }
            return closedTask(sessionID) != nil || (orGone && loaded)
        }
        return false
    }

    /// After sessions, closed tasks or commissions reload: an alert on screen whose item has closed becomes a closed notice,
    /// without buttons, and goes away on its own.
    func reclassifyAlerts() {
        for alert in alerts where alert.kind != .closed && isNoticeTargetClosed(workID: alert.workID, sessionID: alert.sessionID) {
            guard let index = alerts.firstIndex(where: { $0.id == alert.id }) else { continue }
            alerts[index].kind = .closed
            alerts[index].body = "Closed"
            alerts[index].prompt = nil
            armAlertTimer(alerts[index])
        }
    }

    /// A click on an alert: open what it is about. A closed item has nothing to open: the notice just goes away.
    func openAlert(_ alert: AppAlert) {
        dismissAlert(alert.id)
        guard alert.kind.opensOnClick else { return }
        openNoticeTarget(workID: alert.workID, sessionID: alert.sessionID)
    }

    /// Opens the item a notice is about, or says it is closed and opens nothing.
    func openNoticeTarget(workID: String, sessionID: String) {
        if isNoticeTargetClosed(workID: workID, sessionID: sessionID, orGone: true) {
            toast = workID.isEmpty ? "This errand is closed." : "This commission is closed."
            return
        }
        if !workID.isEmpty { openWork(workID) } else if !sessionID.isEmpty { openSession(sessionID) }
    }

    private func postSystemNotification(_ data: JSON, id: String, isWork: Bool, title: String, body: String, prompt: NotifyPrompt?) {
        let content = UNMutableNotificationContent()
        content.sound = .default
        content.title = title
        content.body = body
        let identifier = isWork ? "guild-work-\(id)-\(data.str("entry_id"))" : "guild-\(id)"
        content.userInfo = isWork ? ["work": id] : ["session": id]
        if let prompt {
            // The buttons are registered before the notification is added, and everything needed to answer rides along with it.
            content.userInfo["prompt"] = prompt.userInfo
            content.categoryIdentifier = NotifyCategories.shared.register(prompt, request: identifier)
        }
        let request = UNNotificationRequest(identifier: identifier, content: content, trigger: nil)
        let center = UNUserNotificationCenter.current()
        Task {
            // While the app is connected the daemon stays quiet, so a notification the system
            // drops here is lost. Say why instead of failing silently.
            let settings = await center.notificationSettings()
            switch settings.authorizationStatus {
            case .denied:
                toast = "Notifications are off for Guild. Turn them on in System Settings > Notifications."
                return
            case .notDetermined:
                _ = try? await center.requestAuthorization(options: [.alert, .sound, .badge])
            default:
                break
            }
            do {
                try await center.add(request)
            } catch {
                toast = "Could not post a notification: \(error.localizedDescription)"
            }
        }
    }

    // MARK: Navigation

    /// Turns Claude in Chrome on or off for a Claude session. Claude restarts on the same
    /// conversation, since the flag only applies when it starts.
    func setChrome(_ id: String, on: Bool) {
        Task {
            do {
                _ = try await postJSON("/v1/sessions/\(id)/chrome", ["on": on])
                await reloadSessions()
            } catch {
                showError(error)
            }
        }
    }

    func openSession(_ id: String) {
        // A closed task has no chat or terminal to type in: it shows its read-only page, with Reopen.
        if session(id) == nil, closedTask(id) != nil {
            workPair = []
            selectedID = id
            open = nil
            showingPage = false
            return
        }
        if !workPair.contains(id) { workPair = [] }
        selectedID = id
        open = .session(id)
    }

    /// Back from an open session's chat or terminal to its overview.
    func back() {
        open = nil
    }

    /// Flips between the open session and its overview page. A work item's page is its own overview.
    func toggleOverview() {
        if open?.workID != nil || !SidebarID.isSession(selectedID) || CloudTeammates.isTeammate(selectedID ?? "") { return }
        if open != nil { open = nil } else if let id = selectedID { openSession(id) }
    }

    func move(_ delta: Int) {
        if let next = ShellNav.move(navIDs, from: selectedID, by: delta) { selectedID = next }
    }

    func selectEdge(first: Bool) {
        let list = navIDs
        selectedID = first ? list.first : list.last
    }

    func cycleOpen(_ delta: Int) {
        move(delta)
        if open != nil, let id = selectedID { openItem(id) }
    }

    func present(_ kind: SheetKind) {
        if sheet != nil {
            sheet = nil
            Task {
                try? await Task.sleep(for: .milliseconds(250))
                sheet = kind
            }
        } else {
            sheet = kind
        }
    }

    func showError(_ error: Error) {
        toast = (error as? DaemonError)?.description ?? error.localizedDescription
    }

    // MARK: Session actions

    func run(_ work: @escaping () async throws -> Void) {
        Task {
            do { try await work() } catch { showError(error) }
            await reloadSessions()
        }
    }

    func close(_ id: String) {
        if open?.sessionID == id { open = nil }
        run { _ = try await self.client.post("/v1/sessions/\(id)/close", [:]) }
    }

    func remove(_ id: String) {
        if open?.sessionID == id { open = nil }
        run { _ = try await self.client.post("/v1/sessions/\(id)/remove", [:]) }
    }

    func setPinned(_ id: String, _ pinned: Bool) {
        run { _ = try await self.client.post("/v1/sessions/\(id)/pin", ["pinned": pinned]) }
    }

    func retry(_ id: String) {
        run { _ = try await self.client.post("/v1/sessions/\(id)/retry", [:]) }
    }

    func reopen(_ id: String) async throws {
        _ = try await client.post("/v1/history/\(id)/reopen", [:])
        await reloadSessions()
    }

    /// Removes a past session from history for good (the daemon keeps its memory and analytics).
    func forget(_ id: String) async throws {
        _ = try await client.post("/v1/history/\(id)/forget", [:])
    }

    /// Shows the session's worktree (or repo folder) in Finder.
    func revealInFinder(_ session: Session) {
        let dir = session.workdir
        guard !dir.isEmpty else { toast = "This errand has no folder to show"; return }
        revealInFinder(path: dir)
    }

    func revealInFinder(path: String) {
        var isDir: ObjCBool = false
        guard FileManager.default.fileExists(atPath: path, isDirectory: &isDir) else {
            toast = "\(path) no longer exists"
            return
        }
        let url = URL(fileURLWithPath: path)
        if isDir.boolValue {
            NSWorkspace.shared.open(url)
        } else {
            NSWorkspace.shared.activateFileViewerSelecting([url])
        }
    }

    /// Opens the tool's own sign-in flow in a helper terminal.
    func signIn(tool: String, path: String) {
        let argv = tool == "claude" ? [path, "auth", "login"] : [path, "login"]
        Task { await startHelper(kind: "login", title: tool == "grok" ? "Sign in to Grok Build" : "Sign in to \(tool.capitalized)", session: nil, argv: argv) }
    }

    /// Runs a tool's installer in a helper terminal and shows it in the main window.
    func installTool(_ tool: String) async {
        do {
            let obj = try await client.json("POST", "/v1/tools/\(tool)/install", [:]) as? JSON ?? [:]
            let id = obj.str("id")
            guard !id.isEmpty else { throw DaemonError.connect("the daemon did not return a terminal id") }
            sheet = nil
            open = .helper(id: id, title: "Install \(tool.capitalized)")
            (NSApp.delegate as? AppDelegate)?.showMainWindow()
        } catch {
            showError(error)
        }
    }

    func rename(_ id: String, to name: String) async throws {
        _ = try await client.post("/v1/sessions/\(id)/rename", ["name": name])
        await reloadSessions()
    }

    /// Starts a helper terminal (nvim, vim, lazygit, setup, update) and shows it in the terminal pane.
    /// GUI editors ("editor" with a GUI preference, "code", "cursor", "zed") open outside the app instead.
    func openHelper(kind: String, title: String, session: Session? = nil) {
        if kind == "editor" || Editors.isGUI(kind), let session {
            openEditor(session, kind: kind == "editor" ? nil : kind, title: title)
            return
        }
        Task { await startHelper(kind: kind, title: title, session: session, argv: nil) }
    }

    private func startHelper(kind: String, title: String, session: Session?, argv: [String]?) async {
        var body: JSON = ["kind": kind]
        if let session {
            body["dir"] = session.workdir
            body["session"] = session.id
        }
        if let argv { body["argv"] = argv }
        do {
            let obj = try await client.json("POST", "/v1/terminals", body) as? JSON ?? [:]
            let id = obj.str("id")
            guard !id.isEmpty else { throw DaemonError.connect("the daemon did not return a terminal id") }
            sheet = nil
            open = .helper(id: id, title: title)
            (NSApp.delegate as? AppDelegate)?.showMainWindow()
        } catch {
            showError(error)
        }
    }

    /// Opens the session folder in the user's editor: a GUI app through NSWorkspace, or nvim/vim in a helper terminal.
    func openEditor(_ session: Session, kind: String? = nil, title: String? = nil) {
        let dir = session.workdir
        guard !dir.isEmpty else { toast = "This errand has no folder to open"; return }
        let choice = kind ?? Editors.preferred()
        let label = title ?? "Editor · \(session.name)"
        if Editors.isGUI(choice) {
            Task {
                do { try await Editors.openGUI(choice, folder: dir) } catch { showError(error) }
            }
        } else {
            let bin = choice == "auto" ? "nvim" : choice
            Task { await startHelper(kind: "editor", title: label, session: session, argv: ["/usr/bin/env", bin, "."]) }
        }
    }

    /// Saves one setting. The daemon parses the value as JSON, so values go through settingText.
    /// Pass nil to clear a dotted key such as monthly_budget.claude.
    func setSetting(_ key: String, _ value: Any?) async throws {
        let text = value.map { settingText($0) } ?? ""
        let obj = try await client.json("POST", "/v1/settings", ["key": key, "value": text]) as? JSON
        if let obj, !obj.isEmpty, !sameJSON(obj, settings) { settings = obj }
    }

    /// Tells the Related work sections to reload once a burst of link changes has settled.
    func scheduleLinksReload() {
        linksReload?.cancel()
        linksReload = Task {
            try? await Task.sleep(for: .milliseconds(300))
            if Task.isCancelled { return }
            linksRevision += 1
        }
    }

    func getJSON(_ path: String) async throws -> JSON {
        try await client.json("GET", path) as? JSON ?? [:]
    }

    /// An Analytics answer: from the window's cache when there is one (the current period stays fresh for a minute), else
    /// straight from the daemon.
    func cachedJSON(_ path: String, cache: AnalyticsCache?) async throws -> JSON {
        guard let cache else { return try await getJSON(path) }
        return try await cache.json(path, live: AnalyticsPaths.isLive(path: path), fetch: getJSON)
    }

    func postJSON(_ path: String, _ body: sending JSON = [:]) async throws -> JSON {
        try await client.json("POST", path, body) as? JSON ?? [:]
    }

    func patchJSON(_ path: String, _ body: sending JSON) async throws -> JSON {
        try await client.json("PATCH", path, body) as? JSON ?? [:]
    }

    // MARK: Create

    /// The attachments of a create request, as the daemon takes them: name, type and base64 bytes.
    static func createAttachments(_ items: [DraftAttachment]) -> [[String: String]] {
        items.map { ["name": $0.name, "media_type": $0.mime, "data": $0.data.base64EncodedString()] }
    }

    enum CreateOutcome {
        case started([String])
        case conflicts([String])
        case budgetWarning(String)
        case failed(String)
    }

    /// Preflights, then creates a session (or one per tool in compare mode).
    /// Conflicts and budget warnings come back to the caller so the sheet can show them; errors also toast.
    @discardableResult
    func create(repo: String, model: String, tool: String, name: String, prompt: String, base: String = "", branch: String = "",
                background: Bool, compare: Bool, compareModels: [String: String]? = nil,
                effort: String = "", compareEfforts: [String: String]? = nil,
                confirmBudget: Bool = false, role: String = "", attachments: [DraftAttachment] = []) async -> CreateOutcome {
        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        if compare && trimmedPrompt.isEmpty {
            let msg = "Compare needs a prompt so both agents get the same errand."
            toast = msg
            return .failed(msg)
        }
        let requests: [JSON] = (compare ? Compare.tools : [tool]).map { t in
            [
                "repo": repo,
                "model": compare ? (compareModels?[t] ?? Compare.model(model, for: t)) : model,
                "tool": t,
                "effort": compare ? (compareEfforts?[t] ?? "") : effort,
                "name": compare ? Compare.name(name, tool: t) : name,
                "prompt": trimmedPrompt,
                "base": compare && !branch.isEmpty ? branch : base,
                // Two compared agents cannot share a branch, so each gets its own, starting from the PR's.
                "branch": compare ? "" : branch,
                "new_branch": compare || branch.isEmpty,
                "no_repo": repo.isEmpty,
                // Compare shows both agents side by side as terminals; otherwise the daemon's default view applies.
                // A quick session is always a chat, so its attachments and question limit apply.
                "mode": compare ? "terminal" : (role == "quick" ? "chat" : ""),
                "role": role,
                "confirm_budget": confirmBudget,
            ] as JSON
        }
        do {
            var conflicts: [String] = []
            var warning = ""
            for req in requests {
                let pre = try await postJSON("/v1/sessions/preflight", req)
                let found = pre.strings("conflicts")
                conflicts += compare ? found.map { "\(req.str("tool")): \($0)" } : found
                if warning.isEmpty { warning = pre.str("budget_warning") }
            }
            if !conflicts.isEmpty { return .conflicts(conflicts) }
            if !warning.isEmpty && !confirmBudget { return .budgetWarning(warning) }
        } catch {
            showError(error)
            return .failed("\(error)")
        }
        var ids: [String] = []
        let files = Self.createAttachments(attachments)
        for var req in requests {
            if !files.isEmpty { req["attachments"] = files }
            do {
                let row = try await postJSON("/v1/sessions", req)
                if !row.str("id").isEmpty { ids.append(row.str("id")) }
            } catch {
                let payload = (error as? DaemonError)?.payload ?? [:]
                if (error as? DaemonError)?.status == 409, ids.isEmpty, !payload.str("budget_warning").isEmpty, !confirmBudget {
                    return .budgetWarning(payload.str("budget_warning"))
                }
                await reloadSessions()
                let who = compare ? "\(req.str("tool")): " : ""
                let msg = who + ((error as? DaemonError)?.description ?? error.localizedDescription)
                toast = msg
                return .failed(msg)
            }
        }
        await reloadSessions()
        if compare && ids.count == 2 {
            comparePair = ids
            splitCompare = true
        }
        if let first = ids.first {
            if background {
                selectedID = first
                toast = ids.count > 1 ? "Started \(ids.count) errands in the background" : "Started in the background"
            } else {
                openSession(first)
            }
        }
        return .started(ids)
    }

    // MARK: Startup checks

    func checkUpdate(userInitiated: Bool) async {
        guard let info = try? await client.json("GET", userInitiated ? "/v1/update?refresh=1" : "/v1/update") as? JSON else {
            if userInitiated { toast = "Could not check for updates" }
            return
        }
        let latest = info.str("latest")
        let available = info.bool("available") || (!latest.isEmpty && latest != info.str("version"))
        if userInitiated {
            update = info
            present(.update)
        } else if available {
            update = info
        }
    }

    func dismissUpdateBanner() { update = nil }

    /// Upgrades the cask in the daemon's background, then polls until it is ready to load or has failed.
    func installUpdate() {
        guard update?.str("state") != "installing" else { return }
        Task {
            guard let info = try? await client.json("POST", "/v1/update/install", [:]) as? JSON else {
                toast = "Could not start the update"
                return
            }
            update = info
            sheet = nil
            var state = info.str("state")
            while state == "installing" {
                try? await Task.sleep(for: .seconds(2))
                guard let next = try? await client.json("GET", "/v1/update") as? JSON else { continue }
                update = next
                state = next.str("state")
            }
        }
    }

    /// Quits (asking first if sessions are busy) and opens the freshly installed build from the same path.
    func restartForUpdate() {
        let pid = ProcessInfo.processInfo.processIdentifier
        let path = Bundle.main.bundlePath
        let script = "while kill -0 \(pid) 2>/dev/null; do sleep 0.2; done; /usr/bin/open \"$1\""
        let relauncher = Process()
        relauncher.executableURL = URL(fileURLWithPath: "/bin/sh")
        relauncher.arguments = ["-c", script, "sh", path]
        relauncher.standardInput = FileHandle.nullDevice
        relauncher.standardOutput = FileHandle.nullDevice
        relauncher.standardError = FileHandle.nullDevice
        do { try relauncher.run() } catch { showError(error); return }
        NSApp.terminate(nil)
    }

    private func checkOnboarding() async {
        guard let obj = try? await client.json("GET", "/v1/tools") as? JSON else { return }
        let ready = obj.list("tools").contains { !$0.str("path").isEmpty && $0.bool("authenticated") }
        // First boot: offer setup (install agents, sign in, wire memory) once, even when an agent is already usable.
        let firstBoot = !settings.bool("setup_complete") && !UserDefaults.standard.bool(forKey: AppModel.onboardingSeenKey)
        if (!ready || firstBoot), sheet == nil { sheet = .onboarding }
    }

    static let onboardingSeenKey = "onboardingSeen"

    // MARK: Quit

    private(set) var quitting = false

    /// Sessions that quitting now would interrupt (see QuitPolicy).
    var busySessions: [Session] {
        sessions.filter { QuitPolicy.isBusy(status: $0.status, exited: $0.exited) }
    }

    /// Asks the daemon to quit, now or once every session is idle, giving up after two seconds.
    func quitDaemon(whenIdle: Bool = false, then done: @escaping @MainActor () -> Void) {
        guard !quitting else { done(); return }
        quitting = true
        var finished = false
        let finish = {
            if finished { return }
            finished = true
            done()
        }
        Task {
            _ = try? await client.post("/v1/quit", ["when": whenIdle ? "idle" : "now"])
            finish()
        }
        Task {
            try? await Task.sleep(for: .seconds(2))
            finish()
        }
    }
}
