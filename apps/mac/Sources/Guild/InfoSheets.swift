import AgentKit
import AppKit
import Charts
import SwiftUI
import UniformTypeIdentifiers

// MARK: Memory

/// Honest, human-readable lines for memory_status's embedder_detail.
func embedderLines(_ d: JSON) -> [String] {
    if d.isEmpty { return [] }
    var lines: [String] = []
    let stage = d.str("stage")
    let kind = d.bool("semantic") ? "Semantic embeddings" : "Hash embeddings (matches shared words, not meaning)"
    lines.append("\(kind) · \(d.str("active")) · \(stage.isEmpty ? "unknown" : stage)")
    if stage == "downloading" {
        let p = d.str("download")
        lines.append("Downloading the embedding model" + (p.isEmpty ? "" : ": \(p)"))
    }
    if !d.str("reason").isEmpty { lines.append("Semantic embeddings are not live: \(d.str("reason"))") }
    if !d.str("runtime").isEmpty { lines.append("Runtime: \(d.str("runtime"))") }
    let v = d.obj("vectors")
    if let stale = v.int("needs_reembed"), stale > 0 {
        lines.append("\(stale) vectors are waiting to be re-embedded (\(v.int("current_model") ?? 0) current); full-text search covers them meanwhile")
    }
    return lines
}

struct MemorySheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var hits: [JSON] = []
    @State private var searched = false
    @State private var status: JSON = [:]
    @State private var review: [JSON] = []
    @State private var ingestLog: [String] = []
    @State private var error = ""
    @State private var targeted = false
    @State private var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Memory")
            statusView
            HStack {
                TextField("Search memory", text: $query).onSubmit { Task { await search() } }
                Button("Search") { Task { await search() } }.disabled(query.trimmingCharacters(in: .whitespaces).isEmpty || busy)
            }
            ErrorLine(text: error)
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    if searched && hits.isEmpty { Text("No matches.").foregroundStyle(.secondary) }
                    ForEach(hits.indices, id: \.self) { i in hit(hits[i]) }
                    if !ingestLog.isEmpty {
                        Text("Ingested").font(AppFont.section)
                        ForEach(ingestLog, id: \.self) { Text($0).font(AppFont.body) }
                    }
                    Text("Review queue").font(AppFont.section).padding(.top, AppSpacing.sm)
                    if review.isEmpty { Text("Nothing to review.").foregroundStyle(.secondary) }
                    ForEach(review.indices, id: \.self) { i in
                        VStack(alignment: .leading, spacing: 1) {
                            Text(review[i].str("name")).font(AppFont.label)
                            Text(review[i].str("reason")).font(AppFont.meta).foregroundStyle(.secondary)
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            VStack {
                Image(systemName: "square.and.arrow.down")
                Text("Drop transcripts or notes (.vtt .srt .txt .md, or a folder) here to ingest")
                    .font(AppFont.body).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, minHeight: 56)
            .background(targeted ? Color.accentColor.opacity(0.15) : Color.clear, in: RoundedRectangle(cornerRadius: AppRadius.control))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.control).strokeBorder(.separator, style: StrokeStyle(lineWidth: 1, dash: [4])))
            HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(AppSpacing.section)
        .frame(minWidth: 620, minHeight: 520)
        .onDrop(of: [.fileURL], isTargeted: $targeted) { providers in
            for p in providers {
                _ = p.loadObject(ofClass: URL.self) { url, _ in
                    guard let path = url?.path else { return }
                    Task { @MainActor in await ingest(path) }
                }
            }
            return true
        }
        .task { await refresh() }
    }

    private var statusView: some View {
        let enabled = model.settings["memory_enabled"] == nil ? true : model.settings.bool("memory_enabled")
        return VStack(alignment: .leading, spacing: AppSpacing.hairline) {
            Text("\(status.int("nodes") ?? 0) nodes · \(status.int("edges") ?? 0) edges · \(status.int("pending_jobs") ?? 0) pending · embedder \(status.str("embedder"))"
                 + (enabled ? "" : " · memory is off"))
                .font(AppFont.style(.callout).monospacedDigit())
            if !status.str("note").isEmpty { Text(status.str("note")).font(AppFont.meta).foregroundStyle(.secondary) }
            ForEach(embedderLines(status.obj("embedder_detail")), id: \.self) { line in
                Text(line).font(AppFont.meta).foregroundStyle(.secondary)
            }
            WarningLine(text: status.obj("storage_advisory").strings("signals").joined(separator: " · "))
            if status.bool("degraded") || !status.str("degraded_reason").isEmpty {
                let why = status.str("degraded_reason")
                WarningLine(text: "Memory is read-only" + (why.isEmpty ? "." : ": \(why)"))
                if !status.str("degraded_note").isEmpty {
                    Text(status.str("degraded_note")).font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
            if let p95 = status.obj("storage_advisory").double("search_p95_ms") {
                Text(String(format: "Search p95 %.0f ms", p95)).font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    private func hit(_ h: JSON) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
            HStack {
                Text(h.str("name")).font(AppFont.style(.callout).weight(.semibold))
                if !h.str("label").isEmpty { Text(h.str("label")).font(AppFont.meta).foregroundStyle(.secondary) }
                Spacer()
                Text(String(format: "%.2f", h.double("score") ?? 0)).font(AppFont.style(.caption).monospacedDigit()).foregroundStyle(.secondary)
            }
            if !h.str("summary").isEmpty { Text(h.str("summary")).font(AppFont.body).textSelection(.enabled) }
        }
        .padding(AppSpacing.md)
        .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: AppRadius.control))
    }

    private func refresh() async {
        do { status = try await model.getJSON("/v1/memory/status") } catch { self.error = errorText(error) }
        do { review = try await model.getJSON("/v1/memory/review").list("items") } catch { self.error = errorText(error) }
    }

    private func search() async {
        busy = true; error = ""
        defer { busy = false }
        do {
            hits = try await model.postJSON("/v1/memory/search", ["query": query]).list("hits")
            searched = true
        } catch { self.error = errorText(error) }
    }

    private func ingest(_ path: String) async {
        error = ""
        do {
            let out = try await model.postJSON("/v1/memory/ingest", ["path": path])
            let files = out.list("files")
            if files.isEmpty { ingestLog.append("\(path): no supported files") }
            for f in files {
                let name = (f.str("path") as NSString).lastPathComponent
                ingestLog.append(f.str("status") == "error" ? "\(name): \(f.str("error"))" : "\(name): \(f.str("status").isEmpty ? "ok" : f.str("status"))")
            }
            await refresh()
        } catch { self.error = "\((path as NSString).lastPathComponent): \(errorText(error))" }
    }
}

// MARK: To-dos

private extension Dictionary where Key == String, Value == Any {
    var todoID: String { (self["id"] as? String) ?? "" }
}

struct TodoSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme
    @State private var todos: [JSON] = []
    @State private var repos: [String] = []
    @State private var scope = ""
    @State private var knownTags: [String] = []
    @State private var tagFilter = ""
    @State private var wizard = false
    @State private var pulling = false
    @State private var error = ""
    @State private var editing: JSON?
    /// The to-do being made into a request: the New request sheet is open on it.
    @State private var planning: JSON?
    @State private var budgetPrompt: (todo: JSON, warning: String)?
    @State private var expanded: Set<String> = []
    @State private var sel: String?
    /// To-dos whose errand is being started; their run and plan actions are off until the call returns.
    @State private var starting: Set<String> = []
    /// To-dos whose GitHub issue is being created; their button is off until the call returns.
    @State private var creatingIssue: Set<String> = []
    /// The to-do the errand chooser is open on.
    @State private var choosing: JSON?
    /// The model the over-budget warning was raised for, kept so "Run Anyway" sends the same one.
    @State private var budgetChoice: TodoRunChoice = .init()

    /// Completed to-dos shown before "Show all"; keeps a long history from swamping the list.
    private static let finishedLimit = 10
    /// Tags shown on a row before "+N"; keeps a to-do with many tags one compact row.
    private static let rowTagLimit = 5
    /// Width and height of each trailing button slot on a row, filled or not, so the buttons form columns.
    private static let actionSlot: CGFloat = 22
    /// Width of the column that holds the row checkbox and the section icon, so all text starts at one x.
    private static let leadingColumn: CGFloat = 20

    private struct Group {
        let key: String, title: String, icon: String
        let items: [JSON]
        /// Rows shown before "Show all"; nil shows everything.
        let limit: Int?
    }

    private var isIssue: (JSON) -> Bool { { ($0.int("issue_number") ?? 0) > 0 } }
    /// To-dos you made, then GitHub issues, then completed (issues included) at the bottom.
    private var groups: [Group] {
        [Group(key: "open", title: "To-dos", icon: "checklist", items: todos.filter { !$0.bool("done") && !isIssue($0) }, limit: nil),
         Group(key: "issues", title: "GitHub Issues", icon: "smallcircle.filled.circle", items: todos.filter { !$0.bool("done") && isIssue($0) }, limit: Self.finishedLimit),
         Group(key: "done", title: "Completed", icon: "checkmark.circle", items: todos.filter { $0.bool("done") }, limit: Self.finishedLimit)]
    }
    private func shown(_ g: Group) -> [JSON] {
        guard let limit = g.limit, !expanded.contains(g.key) else { return g.items }
        return Array(g.items.prefix(limit))
    }
    private static func moreID(_ key: String) -> String { "\u{0}more-" + key }
    private var rowIDs: [String] {
        groups.flatMap { g in
            shown(g).map(\.todoID) + ((g.limit.map { g.items.count > $0 } ?? false) ? [Self.moreID(g.key)] : [])
        }
    }

    private func searchText(_ id: String) -> String {
        guard let t = todos.first(where: { $0.todoID == id }) else { return "" }
        return ([t.str("title"), t.str("repo")] + t.strings("tags")).joined(separator: " ")
    }

    private func linkedTaskOpen(_ t: JSON) -> Bool {
        let link = t.obj("link")
        return !link.isEmpty && model.session(link.str("session_id")) != nil
    }

    private func canRun(_ t: JSON) -> Bool {
        !starting.contains(t.todoID) && TodoStyle.canRun(done: t.bool("done"), linkedTaskOpen: linkedTaskOpen(t))
    }

    /// Run as task and Plan as job, each while it applies.
    private func actions(_ t: JSON) -> [TodoStyle.Action] {
        TodoStyle.actions(done: t.bool("done"), workID: t.str("work_id"), linkedTaskOpen: linkedTaskOpen(t))
    }

    /// Run as task sends the to-do to a background agent and the list stays open; Plan as job opens the new job wizard.
    private func perform(_ action: TodoStyle.Action, _ t: JSON) {
        switch action {
        case .runAsTask: guard !starting.contains(t.todoID) else { return }; choosing = t
        case .planAsJob: planning = t
        }
    }

    /// The chooser is anchored to the row's start button.
    private func chooserBinding(_ t: JSON, _ action: TodoStyle.Action) -> Binding<Bool> {
        Binding(get: { action == .runAsTask && choosing?.todoID == t.todoID },
                set: { if !$0, choosing?.todoID == t.todoID { choosing = nil } })
    }

    private func canPlan(_ t: JSON) -> Bool { TodoStyle.canPlanAsWork(done: t.bool("done"), workID: t.str("work_id")) }

    /// Links the new request to the to-do it was made from, then leaves the list for the request page.
    private func linkWork(_ t: JSON, workID: String) async {
        await change(t, ["work_id": workID])
        dismiss()
    }

    /// Enter: run it as a task, or open the task already on it, or edit it.
    private func activate(_ id: String) {
        if let g = groups.first(where: { Self.moreID($0.key) == id }) {
            if expanded.contains(g.key) { expanded.remove(g.key) } else { expanded.insert(g.key) }
            return
        }
        guard let t = todos.first(where: { $0.todoID == id }) else { return }
        let session = t.obj("link").str("session_id")
        if canRun(t) { perform(.runAsTask, t) }
        else if model.session(session) != nil { model.openSession(session); dismiss() }
        else { editing = t }
    }

    private func cycle(_ options: [String], from current: String, by step: Int) -> String {
        let i = options.firstIndex { $0.lowercased() == current.lowercased() } ?? 0
        return options[(i + step + options.count) % options.count]
    }

    /// The sheet's own keys. Everything the row buttons do is here too.
    private func handleKey(_ key: String, _ id: String?) -> Bool {
        switch key {
        case "n": wizard = true
        case "t", "T": tagFilter = cycle([""] + knownTags, from: tagFilter, by: key == "t" ? 1 : -1)
        case "o", "O": scope = cycle([""] + repos, from: scope, by: key == "o" ? 1 : -1)
        default:
            guard let id, !id.hasPrefix("\u{0}more"), let t = todos.first(where: { $0.todoID == id }) else { return false }
            switch key {
            case " ", "x": Task { await change(t, ["done": !t.bool("done")]) }
            case "e": editing = t
            case "w": guard canPlan(t) else { return false }; perform(.planAsJob, t)
            case "d": Task { await remove(t) }
            case "r": guard canRun(t) else { return false }; perform(.runAsTask, t)
            case "p": Task { await change(t, ["priority": (Int(t.int("priority") ?? 0) + 1) % TodoStyle.priorities.count]) }
            default: return false
            }
        }
        return true
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "To-dos", subtitle: TodoStyle.subtitle)
            HStack {
                Picker("Repository", selection: $scope) {
                    Text("All").tag("")
                    ForEach(repos, id: \.self) { Text($0).tag($0) }
                }
                Button { wizard = true } label: { Label("New To-do…", systemImage: "plus") }
                    .keyboardShortcut("n", modifiers: .command)
                Button { Task { await pullIssues() } } label: {
                    if pulling { ProgressView().controlSize(.small) } else { Label("Pull GitHub issues", systemImage: "arrow.down.circle") }
                }
                .disabled(pulling)
                .help("Fetch open issues from GitHub as to-dos. Nothing is fetched unless you click this.")
            }
            if !knownTags.isEmpty {
                // One scrolling line, so any number of tags can't push the list down.
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: AppSpacing.sm) {
                        TagChip(name: "All", selected: tagFilter.isEmpty) { tagFilter = "" }
                        ForEach(knownTags, id: \.self) { tag in
                            TagChip(name: tag, selected: tagFilter.lowercased() == tag.lowercased()) { tagFilter = tag }
                        }
                    }
                }
            }
            ErrorLine(text: error)
            if todos.isEmpty { Text("Nothing to do.").foregroundStyle(.secondary) }
            // Keyed by to-do id: index keys repeat across sections, so a row moved between the lists kept its old view.
            PickList(ids: rowIDs, selection: $sel, activate: activate, search: searchText, keys: handleKey) { id in
                if let g = groups.first(where: { Self.moreID($0.key) == id }) {
                    Text(expanded.contains(g.key) ? "Show fewer" : "Show all \(g.items.count)").foregroundStyle(theme.accent)
                        .padding(.leading, Self.leadingColumn + AppSpacing.sm)
                } else if let t = todos.first(where: { $0.todoID == id }) {
                    row(t)
                }
            } header: { id in
                if let g = groups.first(where: { shown($0).first?.todoID == id }) { sectionHeader(g) }
            }
            .frame(minHeight: 240)
            HStack(spacing: AppSpacing.sm) {
                Text(model.keyHint("j k move · / search · ⏎ run as errand · w plan as commission · space done · e edit · d delete · n new · t tag · o project · p priority"))
                    .font(AppFont.meta).foregroundStyle(.tertiary).lineLimit(1).minimumScaleFactor(0.7)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 640, height: 580)
        .onChange(of: rowIDs) { _, ids in if sel == nil || !ids.contains(sel!) { sel = ids.first } }
        .task {
            if let r = try? await model.getJSON("/v1/repos") { repos = r.list("repos").map { $0.str("name") } }
        }
        .task(id: scope) {
            await load()
        }
        .task(id: tagFilter) { await load() }
        .onChange(of: model.todosRevision) { _, _ in Task { await load() } }
        .sheet(isPresented: $wizard) {
            TodoWizard(repos: repos, knownTags: knownTags, repo: scope.isEmpty ? model.settings.str("active_repo") : scope,
                       tag: tagFilter) {
                await load()
            }
            .environmentObject(model).themedSheet(theme)
        }
        .sheet(item: Binding(get: { editing.map { EditTarget(todo: $0) } }, set: { editing = $0?.todo })) { target in
            TodoEditor(todo: target.todo, repos: repos, knownTags: knownTags) { await load() }.environmentObject(model).themedSheet(theme)
        }
        .sheet(item: Binding(get: { planning.map { EditTarget(todo: $0) } }, set: { planning = $0?.todo })) { target in
            let t = target.todo
            NewRequestSheet(prefill: TodoStyle.workPrefill(
                title: t.str("title"), notes: t.str("notes"), prompt: t.str("prompt"), repo: t.str("repo"),
                issueNumber: t.int("issue_number") ?? 0, issueURL: t.str("issue_url"))) { id in
                await linkWork(t, workID: id)
            }
            .environmentObject(model).themedSheet(theme)
        }
        .alert("Over budget", isPresented: Binding(get: { budgetPrompt != nil }, set: { if !$0 { budgetPrompt = nil } })) {
            Button("Run Anyway") { if let t = budgetPrompt?.todo { Task { await run(t, choice: budgetChoice, confirm: true) } } }
            Button("Cancel", role: .cancel) {}
        } message: { Text(budgetPrompt?.warning ?? "") }
    }

    private struct EditTarget: Identifiable {
        let todo: JSON
        var id: String { todo.str("id") }
    }

    /// A section's title bar: a rule above, then icon, name and count on a tinted band.
    private func sectionHeader(_ g: Group) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            if g.key != groups.first(where: { !$0.items.isEmpty })?.key { Divider().padding(.top, AppSpacing.lg) }
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: g.icon).foregroundStyle(g.key == "issues" ? theme.accent : .secondary)
                    .frame(width: Self.leadingColumn)
                Text(g.title).font(AppFont.style(.subheadline).weight(.semibold))
                Text("\(g.items.count)").font(AppFont.style(.caption).weight(.medium)).foregroundStyle(.secondary)
                    .padding(.horizontal, AppSpacing.sm).padding(.vertical, 1)
                    .background(Capsule().fill(.quaternary))
                Spacer()
            }
            .padding(.bottom, AppSpacing.hairline)
        }
        .padding(.horizontal, AppSpacing.lg).padding(.bottom, AppSpacing.sm)
    }

    private func row(_ t: JSON) -> some View {
        let done = t.bool("done")
        let link = t.obj("link")
        let workLink = t.obj("work_link")
        let pri = Int(t.int("priority") ?? 0)
        let filled = TodoStyle.filledSlots(done: done, workID: t.str("work_id"), linkedTaskOpen: linkedTaskOpen(t),
                                           repo: t.str("repo"), issueNumber: t.int("issue_number") ?? 0)
        return HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
            Button { Task { await change(t, ["done": !done]) } } label: {
                Image(systemName: done ? "checkmark.circle.fill" : "circle")
            }
            .buttonStyle(.plain)
            .frame(width: Self.leadingColumn)
            .help(done ? "Reopen" : "Mark done")
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                HStack(spacing: AppSpacing.sm) {
                    Text(t.str("title")).strikethrough(done).lineLimit(2)
                        .foregroundStyle(done ? .secondary : .primary)
                    if pri > 0 && !done {
                        Text(TodoStyle.marks(pri)).fontWeight(.bold).foregroundStyle(pri == 3 ? theme.bad : theme.wait)
                            .help("\(TodoStyle.priorities[pri]) priority")
                    }
                }
                HStack(spacing: AppSpacing.md) {
                    if !t.str("repo").isEmpty {
                        Button { scope = t.str("repo") } label: { Text(t.str("repo")) }
                            .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                            .help("Show only \(t.str("repo")) to-dos")
                    }
                    if let n = t.int("issue_number"), n > 0, let url = URL(string: t.str("issue_url")) {
                        Button { NSWorkspace.shared.open(url) } label: { Label("#\(n)", systemImage: "smallcircle.filled.circle") }
                            .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(theme.accent)
                            .help("Open GitHub issue #\(n)")
                    }
                }
                let tags = t.strings("tags")
                if !tags.isEmpty {
                    FlowLayout(spacing: AppSpacing.xs) {
                        ForEach(tags.prefix(Self.rowTagLimit), id: \.self) { tag in TagChip(name: tag, small: true) { tagFilter = tag } }
                        if tags.count > Self.rowTagLimit {
                            Text("+\(tags.count - Self.rowTagLimit)").font(AppFont.note).foregroundStyle(.secondary)
                                .help(tags.dropFirst(Self.rowTagLimit).joined(separator: ", "))
                        }
                    }
                }
                if !link.isEmpty { linkLine(link) }
                if !workLink.isEmpty { workLinkLine(workLink) }
            }
            Spacer()
            if starting.contains(t.todoID) {
                HStack(spacing: AppSpacing.sm) {
                    ProgressView().controlSize(.small)
                    Text("Starting…").font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
            ForEach(TodoStyle.RowButton.allCases, id: \.self) { slot in
                slotView(slot, t, filled: filled.contains(slot)).frame(width: Self.actionSlot, height: Self.actionSlot)
            }
        }
        .contextMenu {
            ForEach(actions(t), id: \.self) { action in
                Button(action.title) { perform(action, t) }
            }
            if canCreateIssue(t) {
                Button("Create GitHub issue") { Task { await createIssue(t) } }
                    .disabled(creatingIssue.contains(t.todoID))
            }
            Divider()
            ForEach(TodoStyle.priorities.indices, id: \.self) { p in
                Button("Priority: \(TodoStyle.priorities[p])") { Task { await change(t, ["priority": p]) } }
            }
        }
    }

    /// One trailing slot of a row: its button, or nothing when the row has none there.
    @ViewBuilder private func slotView(_ slot: TodoStyle.RowButton, _ t: JSON, filled: Bool) -> some View {
        if filled {
            switch slot {
            case .run: actionButton(.runAsTask, t)
            case .plan: actionButton(.planAsJob, t)
            case .createIssue:
                if creatingIssue.contains(t.todoID) {
                    ProgressView().controlSize(.small)
                } else {
                    Button { Task { await createIssue(t) } } label: { Image(systemName: "plus.circle") }
                        .buttonStyle(.plain)
                        .help(model.tip("Create a GitHub issue for this to-do"))
                        .accessibilityLabel("Create GitHub issue")
                }
            case .edit: Button { editing = t } label: { Image(systemName: "pencil") }.buttonStyle(.plain).help("Edit")
            case .delete: Button { Task { await remove(t) } } label: { Image(systemName: "trash") }.buttonStyle(.plain).help("Delete")
            }
        }
    }

    private func actionButton(_ action: TodoStyle.Action, _ t: JSON) -> some View {
        Button { perform(action, t) } label: { Image(systemName: action.symbol) }
            .buttonStyle(.plain)
            .disabled(starting.contains(t.todoID))
            .help(model.tip(action.help))
            .accessibilityLabel(action.title)
            .popover(isPresented: chooserBinding(t, action), arrowEdge: .bottom) {
                TodoRunPanel(todo: t) { choice in await run(t, choice: choice, confirm: false) }
                    .environmentObject(model)
                    .onAppear { KeyGate.textPopoverOpen = true }
                    .onDisappear { KeyGate.textPopoverOpen = false }
            }
    }

    @ViewBuilder private func workLinkLine(_ link: JSON) -> some View {
        let text = TodoStyle.workLinkSummary(title: link.str("title"), phase: link.str("phase"), closed: link.bool("closed"))
        Button {
            let id = link.str("work_id")
            model.openWork(id)
            dismiss()
        } label: { Label(text, systemImage: "list.bullet.clipboard").lineLimit(1) }
        .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(theme.accent)
        .help("Open the commission. Delivering it finishes this to-do.")
    }

    @ViewBuilder private func linkLine(_ link: JSON) -> some View {
        let text = TodoStyle.linkSummary(
            name: link.str("name"), status: link.str("status"), prNumber: link.int("pr_number") ?? 0,
            prState: link.str("pr_state"), commit: link.str("commit"), commitSubject: link.str("commit_subject"))
        HStack(spacing: AppSpacing.md) {
            Button {
                let id = link.str("session_id")
                if model.session(id) != nil { model.openSession(id); dismiss() }
            } label: { Label(text, systemImage: "link").lineLimit(1) }
            .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(theme.accent)
            .help("Open the linked errand")
            if let url = URL(string: link.str("pr_url")), !link.str("pr_url").isEmpty {
                Button { NSWorkspace.shared.open(url) } label: { Image(systemName: "arrow.up.right.square") }
                    .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(theme.accent).help("Open the pull request")
            }
        }
    }

    private func canCreateIssue(_ t: JSON) -> Bool {
        TodoStyle.canCreateIssue(done: t.bool("done"), repo: t.str("repo"), issueNumber: t.int("issue_number") ?? 0)
    }

    /// Creates the to-do's GitHub issue; the row then shows its number.
    private func createIssue(_ t: JSON) async {
        guard !creatingIssue.contains(t.todoID) else { return }
        creatingIssue.insert(t.todoID)
        defer { creatingIssue.remove(t.todoID) }
        do {
            _ = try await model.postJSON("/v1/todos/\(t.todoID)/issue", [:])
            error = ""
            await load()
        } catch { self.error = errorText(error) }
    }

    /// Pulls GitHub issues in as to-dos. Only runs when the user asks.
    private func pullIssues() async {
        pulling = true
        defer { pulling = false }
        do {
            let r = try await model.postJSON("/v1/todos/sync", [:])
            await load()
            let failed = r.strings("errors")
            let added = r.int("created") ?? 0
            let msg = "Pulled \(added) new issue\(added == 1 ? "" : "s")"
            error = failed.isEmpty ? "" : "Could not read issues for: " + failed.joined(separator: ", ")
            model.toast = msg
        } catch { self.error = errorText(error) }
    }

    private func load() async {
        do {
            var comps = URLComponents()
            comps.queryItems = [URLQueryItem(name: "repo", value: scope), URLQueryItem(name: "tag", value: tagFilter)]
                .filter { !($0.value ?? "").isEmpty }
            let query = comps.percentEncodedQuery ?? ""
            todos = try await model.getJSON(query.isEmpty ? "/v1/todos" : "/v1/todos?" + query).list("todos")
            knownTags = try await model.getJSON("/v1/todos/tags").list("tags").map { $0.str("name") }
            // A filter on a tag nothing carries any more would show an empty list forever.
            if !tagFilter.isEmpty && !knownTags.contains(where: { $0.lowercased() == tagFilter.lowercased() }) { tagFilter = "" }
        } catch { self.error = errorText(error) }
    }

    private func change(_ t: JSON, _ fields: JSON) async {
        do { _ = try await model.postJSON("/v1/todos/\(t.str("id"))", fields); await load() } catch { self.error = errorText(error) }
    }

    private func remove(_ t: JSON) async {
        do { _ = try await model.client.delete("/v1/todos/\(t.str("id"))"); await load() } catch { self.error = errorText(error) }
    }

    /// Starts a session on the to-do and links it. It runs in the background; the list stays open.
    /// Returns an error text for the chooser to show, or "" when it started or the budget alert took over.
    @discardableResult
    private func run(_ t: JSON, choice: TodoRunChoice, confirm: Bool) async -> String {
        let id = t.todoID
        starting.insert(id)
        defer { starting.remove(id) }
        do {
            _ = try await model.postJSON("/v1/todos/\(id)/run", TodoStyle.runBody(model: choice.model, tool: choice.tool, confirm: confirm))
            UserDefaults.standard.set(choice.model, forKey: QuickStartMemory.modelKey)
            choosing = nil
            model.toast = "Errand started. It is in the work list."
            await model.reloadSessions()
            await load()
            return ""
        } catch {
            let e = error as? DaemonError
            if e?.status == 409, let warning = e?.payload.str("budget_warning"), !warning.isEmpty, !confirm {
                budgetChoice = choice
                choosing = nil
                budgetPrompt = (t, warning)
                return ""
            }
            let text = errorText(error)
            if choosing == nil { self.error = text }
            return text
        }
    }
}

/// Edits a to-do's description, priority, project, tags and linked session; the daemon names it.
struct TodoEditor: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let todo: JSON
    let repos: [String]
    let knownTags: [String]
    let saved: () async -> Void
    @State private var tags: [String] = []
    @State private var repo = ""
    @State private var notes = ""
    @State private var priority = 0
    @State private var sessionID = ""
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Edit to-do", subtitle: todo.str("title"))
            Text("What needs doing?").font(AppFont.meta).foregroundStyle(.secondary)
            NoteEditor(text: $notes, minHeight: 160)
            Text("Run sends this to an agent. Changing it names the to-do again.")
                .font(AppFont.meta).foregroundStyle(.secondary)
            Picker("Priority", selection: $priority) {
                ForEach(TodoStyle.priorities.indices, id: \.self) { Text(TodoStyle.priorities[$0]).tag($0) }
            }
            Picker("Repository", selection: $repo) {
                Text("None").tag("")
                ForEach(repos, id: \.self) { Text($0).tag($0) }
            }
            Text("Tags").font(AppFont.meta).foregroundStyle(.secondary)
            TagPicker(selected: $tags, known: knownTags)
            Picker("Session", selection: $sessionID) {
                Text("None").tag("")
                ForEach(model.sessions) { Text($0.name).tag($0.id) }
            }
            ErrorLine(text: error)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Save") { Task { await save() } }
                    .keyboardShortcut(.defaultAction)
                    .disabled(!TodoStyle.canSave(original: todo.str("notes"), description: notes))
            }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 520, height: 620)
        .onAppear {
            repo = todo.str("repo")
            tags = todo.strings("tags")
            notes = todo.str("notes")
            priority = Int(todo.int("priority") ?? 0)
            sessionID = todo.str("session_id")
        }
    }

    private func save() async {
        do {
            var body: JSON = ["priority": priority, "session_id": sessionID, "repo": repo, "tags": tags]
            for (key, value) in TodoStyle.editFields(original: todo.str("notes"), description: notes) { body[key] = value }
            _ = try await model.postJSON("/v1/todos/\(todo.str("id"))", body)
            await saved()
            dismiss()
        } catch { self.error = errorText(error) }
    }
}


// MARK: Tags and the new to-do wizard

/// One tag, like a PR label. Tapping it runs `action` (filter, toggle).
struct TagChip: View {
    @Environment(\.appTheme) private var theme
    let name: String
    var selected = false
    var small = false
    var removable = false
    var action: () -> Void = {}

    var body: some View {
        Button(action: action) {
            HStack(spacing: AppSpacing.xs) {
                Text(name)
                if removable { Image(systemName: "xmark").font(AppFont.system(size: 8, weight: .bold)) }
            }
            .font(small ? AppFont.note : AppFont.meta)
            .padding(.horizontal, small ? 6 : 8).padding(.vertical, small ? 1 : 3)
            .foregroundStyle(selected ? theme.onAccent : theme.accent)
            .background(Capsule().fill(selected ? theme.accent : theme.accent.opacity(0.14)))
        }
        .buttonStyle(.plain)
    }
}

/// Wraps its children onto new lines.
struct FlowLayout: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(width: proposal.width ?? .infinity, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let laid = arrange(width: bounds.width, subviews)
        for (view, point) in zip(subviews, laid.points) {
            view.place(at: CGPoint(x: bounds.minX + point.x, y: bounds.minY + point.y), proposal: .unspecified)
        }
    }

    private func arrange(width: CGFloat, _ subviews: Subviews) -> (size: CGSize, points: [CGPoint]) {
        var points: [CGPoint] = []
        var x: CGFloat = 0, y: CGFloat = 0, rowHeight: CGFloat = 0, maxX: CGFloat = 0
        for view in subviews {
            let size = view.sizeThatFits(.unspecified)
            if x > 0 && x + size.width > width { x = 0; y += rowHeight + spacing; rowHeight = 0 }
            points.append(CGPoint(x: x, y: y))
            x += size.width + spacing
            rowHeight = max(rowHeight, size.height)
            maxX = max(maxX, x - spacing)
        }
        return (CGSize(width: maxX, height: y + rowHeight), points)
    }
}

/// Pick from existing tags or type a new one, like a PR's label menu.
struct TagPicker: View {
    @Binding var selected: [String]
    let known: [String]
    @State private var text = ""

    private var query: String { text.trimmingCharacters(in: .whitespaces) }
    private func has(_ tag: String) -> Bool { selected.contains { $0.lowercased() == tag.lowercased() } }
    private var suggestions: [String] {
        known.filter { !has($0) && (query.isEmpty || $0.lowercased().contains(query.lowercased())) }
    }
    private var canCreate: Bool { !query.isEmpty && !known.contains { $0.lowercased() == query.lowercased() } && !has(query) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if !selected.isEmpty {
                FlowLayout {
                    ForEach(selected, id: \.self) { tag in
                        TagChip(name: tag, selected: true, removable: true) { selected.removeAll { $0 == tag } }
                    }
                }
            }
            TextField("Find or create a tag", text: $text).onSubmit(commit)
            FlowLayout {
                ForEach(suggestions, id: \.self) { tag in
                    TagChip(name: tag) { selected.append(tag); text = "" }
                }
                if canCreate {
                    TagChip(name: "Create \u{201C}\(query)\u{201D}") { commit() }
                }
            }
        }
    }

    /// Return picks the single match, else creates the typed tag.
    private func commit() {
        guard !query.isEmpty else { return }
        let exact = known.first { $0.lowercased() == query.lowercased() }
        if let tag = exact ?? (suggestions.count == 1 ? suggestions[0] : nil) {
            if !has(tag) { selected.append(tag) }
        } else if !has(query) {
            selected.append(query)
        }
        text = ""
    }
}

/// Create a to-do in three steps: what it is, how to organize it, then review.
struct TodoWizard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let repos: [String]
    let knownTags: [String]
    let created: () async -> Void
    @State private var step = 0
    @State private var notes = ""
    @State private var repo: String
    @State private var priority = 0
    @State private var tags: [String]
    @State private var error = ""
    @State private var busy = false

    init(repos: [String], knownTags: [String], repo: String, tag: String, created: @escaping () async -> Void) {
        self.repos = repos
        self.knownTags = knownTags
        self.created = created
        _repo = State(initialValue: repo)
        _tags = State(initialValue: tag.isEmpty ? [] : [tag])
    }

    private static let steps = ["What", "Organize", "Review"]

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            SheetHeader(title: "New to-do", subtitle: "Step \(step + 1) of 3 \u{00B7} \(Self.steps[step])")
            ProgressView(value: Double(step + 1), total: 3)
            Group {
                switch step {
                case 0: what
                case 1: organize
                default: review
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            ErrorLine(text: error)
            HStack {
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Spacer()
                if step > 0 { Button("Back") { step -= 1 } }
                if step < 2 {
                    Button("Next") { step += 1 }.keyboardShortcut(.defaultAction).disabled(!canAdvance)
                } else {
                    Button("Create") { Task { await create() } }.keyboardShortcut(.defaultAction).disabled(busy)
                }
            }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 520, height: 520)
    }

    private var canAdvance: Bool { step > 0 || !notes.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    private var what: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("What needs doing?").font(AppFont.meta).foregroundStyle(.secondary)
            NoteEditor(text: $notes, minHeight: 200)
            Text("Describe it the way you would to a colleague. It is named for you, and Run sends this to an agent.")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
    }

    private var organize: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Picker("Repository", selection: $repo) {
                Text("None").tag("")
                ForEach(repos, id: \.self) { Text($0).tag($0) }
            }
            Picker("Priority", selection: $priority) {
                ForEach(TodoStyle.priorities.indices, id: \.self) { Text(TodoStyle.priorities[$0]).tag($0) }
            }
            .pickerStyle(.segmented)
            Text("Tags").font(AppFont.meta).foregroundStyle(.secondary)
            TagPicker(selected: $tags, known: knownTags)
        }
    }

    private var review: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text(notes).lineLimit(6)
            Label(repo.isEmpty ? "No repository" : repo, systemImage: "folder").font(AppFont.body)
            Label(TodoStyle.priorities[priority] + " priority", systemImage: "exclamationmark.circle").font(AppFont.body)
            if tags.isEmpty {
                Label("No tags", systemImage: "tag").font(AppFont.body).foregroundStyle(.secondary)
            } else {
                FlowLayout { ForEach(tags, id: \.self) { TagChip(name: $0, small: true) } }
            }
        }
    }

    private func create() async {
        busy = true
        defer { busy = false }
        do {
            let body: JSON = [
                "notes": notes, "repo": repo, "priority": priority, "tags": tags,
            ]
            _ = try await model.postJSON("/v1/todos", body)
            dismiss()
            await created()
        } catch { self.error = errorText(error) }
    }
}

// MARK: Palette

struct PaletteSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var sel = 0
    @FocusState private var focused: Bool

    private struct Item: Identifiable {
        let id: String
        let group: String
        let icon: String
        let title: String
        var subtitle = ""
        let hint: String
        let run: @MainActor () -> Void
    }

    private var items: [Item] {
        let m = model
        var out: [Item] = []
        for w in m.works {
            let sub = [ProjectNames.joined([w.repo] + w.extraRepos, titles: m.projectTitles), w.phaseWithPause, w.needsYou > 0 ? "\(w.needsYou) need you" : ""].filter { !$0.isEmpty }.joined(separator: " · ")
            out.append(Item(id: "w-" + w.id, group: "Commissions", icon: "list.bullet.clipboard", title: w.title, subtitle: sub, hint: "") {
                m.openWork(w.id); m.sheet = nil
            })
        }
        for s in m.sessions {
            let open = m.open?.sessionID == s.id
            let sub = [s.subtitle(titles: m.projectTitles), StatusGlyph.words(s.status)].filter { !$0.isEmpty }.joined(separator: " · ")
            out.append(Item(id: "s-" + s.id, group: "Errands", icon: open ? "terminal.fill" : "terminal",
                            title: s.name, subtitle: sub, hint: "") {
                m.selectedID = s.id; m.openSession(s.id); m.sheet = nil
            })
        }
        out += [
            Item(id: "new_job", group: "Start", icon: "list.bullet.clipboard", title: "New commission",
                 subtitle: "Describe what you want; a master plans, builds, reviews and tests it", hint: m.keys("new_job")) { m.newRequest() },
            Item(id: "new", group: "Start", icon: "plus", title: "New errand", subtitle: "One agent works on it straight away",
                 hint: m.keys("new")) { m.newTask() },
            Item(id: "bg", group: "Start", icon: "plus.square.on.square", title: "New errand in background", hint: m.keys("new_background")) { m.present(.newSession(background: true, compare: false)) },
            Item(id: "quick", group: "Start", icon: "bolt", title: "Quick errand", hint: m.keys("quick")) { m.sheet = nil; m.openQuick() },
            Item(id: "mend", group: "Start", icon: "bandage", title: "Mend a PR",
                 subtitle: "Fix failing checks or review comments on an open pull request", hint: "") { m.sheet = nil; m.openMend() },
            Item(id: "attach_bug", group: "Start", icon: "ladybug", title: "Attach bug",
                 subtitle: "Describe a bug; an assistant looks for the commission or errand it came from", hint: "") { m.sheet = nil; m.openAttachBug() },
            Item(id: "bugs", group: "Start", icon: "list.bullet.rectangle", title: "Bugs",
                 subtitle: "Every bug, grouped by where it was found", hint: "") { m.present(.bugs) },
            Item(id: "work_map", group: "Start", icon: "point.3.connected.trianglepath.dotted", title: "Work map",
                 subtitle: "How the work in a project builds on itself", hint: "") {
                m.present(.workMap(m.selected?.repo ?? m.selectedWork?.repo ?? m.projectNames.first ?? ""))
            },
            Item(id: "compare", group: "Start", icon: "square.split.2x1", title: "Compare Claude and Grok", hint: m.keys("compare")) { m.present(.newSession(background: false, compare: true)) },
            Item(id: "history", group: "Start", icon: "clock.arrow.circlepath", title: "History", hint: m.keys("history")) { m.present(.history) },
            Item(id: "todos", group: "Start", icon: "checklist", title: "To-dos", hint: m.keys("todos")) { m.present(.todos) },
            Item(id: "switcher", group: "Start", icon: "square.grid.2x2", title: "Quick switcher",
                 subtitle: "Every commission and errand as a tile, grouped by project", hint: m.keyHint("⌘P")) { m.present(.switcher) },
            Item(id: "filter", group: "View", icon: "line.3.horizontal.decrease.circle",
                 title: "Show: \(NavStateFilter.allCases[(NavStateFilter.allCases.firstIndex(of: m.stateFilter)! + 1) % NavStateFilter.allCases.count].title)",
                 subtitle: "Filter the list (now: \(m.stateFilter.title)); repeat to go on", hint: "") {
                m.sheet = nil
                m.stateFilter = NavStateFilter.allCases[(NavStateFilter.allCases.firstIndex(of: m.stateFilter)! + 1) % NavStateFilter.allCases.count]
            },
            Item(id: "nav", group: "View", icon: m.navStyle.symbol, title: "Navigation: \(m.navStyle.title) → \(NavStyle.allCases[(NavStyle.allCases.firstIndex(of: m.navStyle)! + 1) % NavStyle.allCases.count].title)",
                 subtitle: "Try the next way to move between items", hint: "") {
                m.sheet = nil
                m.setNavStyle(NavStyle.allCases[(NavStyle.allCases.firstIndex(of: m.navStyle)! + 1) % NavStyle.allCases.count])
            },
        ]
        if let s = m.selected {
            let g = "This errand"
            out += [
                Item(id: "ship", group: g, icon: "arrow.up.circle", title: "Ship \(s.name)", hint: m.keys("ship")) { m.present(.ship(s.id)) },
            ]
            if s.canChangeModel {
                out.append(Item(id: "model", group: g, icon: "cpu", title: "Change model", hint: m.keys("model")) { m.present(.changeModel(s.id)) })
            }
            out += [
                Item(id: "rename", group: g, icon: "pencil", title: "Rename", hint: m.keys("rename")) { m.present(.rename(s.id)) },
                Item(id: "diff", group: g, icon: "doc.text.magnifyingglass", title: "Show changes", hint: "") { m.present(.diff(s.id)) },
                Item(id: "editor", group: g, icon: "chevron.left.forwardslash.chevron.right", title: "Open in editor", hint: "") { m.sheet = nil; m.openEditor(s) },
                Item(id: "lazygit", group: g, icon: "arrow.triangle.branch", title: "Open lazygit", hint: "") { m.openHelper(kind: "lazygit", title: "lazygit · \(s.name)", session: s) },
                Item(id: "finder", group: g, icon: "folder", title: "Show in Finder", hint: "") { m.sheet = nil; m.revealInFinder(s) },
                Item(id: "retry", group: g, icon: "arrow.triangle.2.circlepath", title: "Retry", hint: m.keys("retry")) { m.sheet = nil; m.retry(s.id) },
                Item(id: "close", group: g, icon: "xmark.circle", title: "Close errand", hint: m.keys("close")) { m.sheet = nil; m.close(s.id) },
            ]
            if m.isCompare(s.id) {
                out.append(Item(id: "sbs", group: g, icon: "rectangle.split.2x1", title: "Open side by side", hint: "") {
                    m.sheet = nil; m.openSideBySide(s.id)
                })
            }
        }
        out += [
            Item(id: "analytics", group: "Reports", icon: "chart.xyaxis.line", title: "Analytics", hint: m.keys("analytics")) { m.present(.analytics) },
            Item(id: "memory", group: "Reports", icon: "brain", title: "Memory", hint: m.keys("memory")) { m.present(.memory) },
            Item(id: "doctor", group: "Reports", icon: "stethoscope", title: "Doctor", hint: m.keys("doctor")) { m.present(.doctor) },
            Item(id: "setup", group: "Reports", icon: "checklist", title: "Set up again…", hint: "") { m.present(.setup) },
            Item(id: "issue", group: "Reports", icon: "ladybug", title: "Report an issue", hint: m.keys("feedback")) { m.present(.issue) },
            Item(id: "refresh", group: "Reports", icon: "arrow.clockwise", title: "Refresh", hint: m.keys("refresh")) { m.sheet = nil; Task { await m.reload() } },
            Item(id: "settings", group: "Help", icon: "gearshape", title: "Settings", hint: m.keys("settings")) {
                m.sheet = nil
                m.openSettings?()
            },
            Item(id: "update", group: "Help", icon: "arrow.down.circle", title: "Check for updates", hint: "") { m.sheet = nil; Task { await m.checkUpdate(userInitiated: true) } },
            Item(id: "quit", group: "Help", icon: "power", title: "Quit Guild", hint: m.keys("quit")) { NSApp.terminate(nil) },
        ]
        // A domain expert sees no key hints, so the keyboard help is not offered (? still opens it).
        if m.isEngineer {
            out.append(Item(id: "help", group: "Help", icon: "questionmark.circle", title: "Keyboard help", hint: m.keys("help")) { m.present(.help) })
        }
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        // The palette is Vim's command line too: ":q" is Quit, and so is "q" once : has opened it.
        if q == ":q" { return out.filter { $0.id == "quit" } }
        let found = q.isEmpty ? out : out.filter {
            $0.title.lowercased().contains(q) || $0.subtitle.lowercased().contains(q) || $0.group.lowercased().contains(q)
        }
        if q == "q", m.keyStyle == KeyPresets.vimStyle {
            return found.filter { $0.id == "quit" } + found.filter { $0.id != "quit" }
        }
        return found
    }

    var body: some View {
        let list = items
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            Text("Go to or do anything").font(AppFont.title)
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("Type to search", text: $query)
                    .textFieldStyle(.plain)
                    .focused($focused)
                    .onSubmit { run(list) }
                    .onKeyPress(.upArrow) { sel = max(sel - 1, 0); return .handled }
                    .onKeyPress(.downArrow) { sel = min(sel + 1, max(list.count - 1, 0)); return .handled }
            }
            .padding(AppSpacing.md)
            .background(Color.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: AppRadius.control))
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(Array(list.enumerated()), id: \.element.id) { i, item in
                            row(item, selected: i == sel)
                                .id(item.id)
                                .onTapGesture { item.run() }
                        }
                    }
                }
                .onChange(of: sel) { _, n in
                    if list.indices.contains(n) { proxy.scrollTo(list[n].id) }
                }
            }
            Text(model.isEngineer ? "Type to search · ↑ ↓ move · ⏎ or click does it · esc closes" : "Type to search, then click what you want")
                .font(AppFont.meta).foregroundStyle(.tertiary)
        }
        .padding(AppSpacing.page)
        .zoomedFrame(width: 560, height: 460)
        .onAppear { focused = true }
        .onChange(of: query) { _, _ in sel = 0 }
        .onExitCommand { dismiss() }
    }

    private func run(_ list: [Item]) {
        if list.indices.contains(sel) { list[sel].run() }
    }

    private func row(_ item: Item, selected: Bool) -> some View {
        HStack(spacing: AppSpacing.lg) {
            Image(systemName: item.icon).frame(width: 18).foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: 1) {
                Text(item.title).lineLimit(1)
                if !item.subtitle.isEmpty {
                    Text(item.subtitle).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            Spacer()
            if !item.hint.isEmpty {
                KeyChip(text: item.hint)
            } else {
                Text(item.group).font(AppFont.note).foregroundStyle(.tertiary)
            }
        }
        .padding(.horizontal, AppSpacing.md)
        .padding(.vertical, 5)
        .background(selected ? Color.accentColor.opacity(0.25) : Color.clear, in: RoundedRectangle(cornerRadius: AppRadius.control))
        .contentShape(Rectangle())
    }
}

// MARK: History

struct HistorySheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var rows: [Session] = []
    @State private var forgetTarget: Session?
    @State private var loading = true
    @State private var error = ""
    @State private var sel: String?

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "History")
            ErrorLine(text: error)
            if loading { ProgressView() }
            else if rows.isEmpty { Text("No past errands.").foregroundStyle(.secondary) }
            PickList(ids: rows.map(\.id), selection: $sel, activate: { id in
                if let s = session(id) { Task { await reopen(s) } }
            }, search: { id in session(id)?.searchText ?? "" }, keys: handleKey) { id in
                if let s = session(id) { historyRow(s) }
            }
            HStack(spacing: AppSpacing.sm) {
                Text(model.keyHint("j k move · / search · ⏎ reopen · f show in Finder · x forget"))
                    .font(AppFont.meta).foregroundStyle(.tertiary).lineLimit(1)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 560, height: 460)
        .onChange(of: rows.count) { _, _ in if sel == nil || session(sel!) == nil { sel = rows.first?.id } }
        .confirmationDialog("Forget \"\(forgetTarget?.name ?? "")\"?", isPresented: Binding(
            get: { forgetTarget != nil }, set: { if !$0 { forgetTarget = nil } }), titleVisibility: .visible) {
            Button("Forget", role: .destructive) {
                if let s = forgetTarget { Task { await forget(s) } }
                forgetTarget = nil
            }
            Button("Cancel", role: .cancel) { forgetTarget = nil }
        } message: {
            Text("It disappears from history. Its worktree and branch are not touched.")
        }
        .task {
            do { rows = try await model.getJSON("/v1/history").list("sessions").compactMap(Session.init) }
            catch { self.error = errorText(error) }
            loading = false
        }
    }

    private func session(_ id: String) -> Session? { rows.first { $0.id == id } }

    private func historyRow(_ s: Session) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                Text(s.name).font(AppFont.label)
                Text(s.subtitle(titles: model.projectTitles) + (s.startedAt.isEmpty ? "" : " · " + String(s.startedAt.prefix(10))))
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
            Spacer()
            if !s.workdir.isEmpty {
                Button { model.revealInFinder(path: s.workdir) } label: { Image(systemName: "folder") }
                    .buttonStyle(.borderless).help("Show in Finder (f)")
            }
            Button("Reopen") { Task { await reopen(s) } }
            Button("Forget", role: .destructive) { forgetTarget = s }.help("Remove from history (x)")
        }
    }

    private func handleKey(_ key: String, _ id: String?) -> Bool {
        guard let id, let s = session(id) else { return false }
        switch key {
        case "r": Task { await reopen(s) }
        case "f": if s.workdir.isEmpty { return false }; model.revealInFinder(path: s.workdir)
        case "x", "d": forgetTarget = s
        default: return false
        }
        return true
    }

    private func forget(_ s: Session) async {
        do {
            try await model.forget(s.id)
            rows.removeAll { $0.id == s.id }
            error = ""
        } catch { self.error = errorText(error) }
    }

    private func reopen(_ s: Session) async {
        do {
            try await model.reopen(s.id)
            model.openSession(s.id)
            dismiss()
        } catch { self.error = errorText(error) }
    }
}

// MARK: Help

struct HelpSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss

    private struct Row: Identifiable {
        let id = UUID()
        let key: String
        let text: String
    }

    private func rows(_ actions: [String]) -> [Row] {
        // Not model.keys: the help opens only from its key for a domain expert, who asked to see them.
        actions.compactMap { a in
            let k = (model.keymap[a] ?? []).map(Keymap.label).joined(separator: " ")
            return k.isEmpty ? nil : Row(key: k, text: Keymap.titles[a] ?? a)
        }
    }

    private var whereLine: String {
        model.open != nil
            ? "You are inside an agent's chat or terminal. The keys for it come first."
            : "You are in the sidebar. The keys for it come first."
    }

    var body: some View {
        let list = rows(["open", "new", "new_job", "insert", "search", "search_next", "search_prev", "next", "prev",
                         "history", "todos", "memory", "analytics", "budget", "usage"])
        let inside = rows(["back", "prev", "next", "work_page_prev", "work_page_next", "palette"])
        let anywhere = rows(["command", "palette", "help", "settings", "refresh", "sidebar", "doctor", "feedback", "quit"])
            + [Row(key: "⌘1–⌘9", text: "Jump to row 1 to 9 of the sidebar: Home, Needs you, your commissions, Projects, Spend")]
        let cmp = rows(["new_background", "quick", "compare", "ship", "model", "rename", "close", "retry"]) + [
            Row(key: "Side by side", text: "Toolbar or View menu toggles both lanes at once"),
            Row(key: "Lanes", text: "Click a lane's strip to focus that agent"),
        ]
        let move = rows(["down", "up", "top", "bottom", "half_down", "half_up", "hints"])
            + [Row(key: "Text boxes", text: "Vim: Esc for normal mode, then h j k l w b e 0 $ gg G x dd cw yy p u v and more; i or a to type again")]
        let sections: [(String, [Row])] = model.open != nil
            ? [("Inside an agent", inside), ("In the sidebar", list), ("Move and click", move), ("Anywhere", anywhere), ("Errands", cmp)]
            : [("In the sidebar", list), ("Move and click", move), ("Inside an agent", inside), ("Anywhere", anywhere), ("Errands", cmp)]
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Keyboard help", subtitle: model.keyStyle == KeyPresets.classicStyle
                ? "Classic keys. Switch to Vim keys or change any of them in Settings, Keys."
                : "Vim keys: two keys in a row, like gg or dd, make one command. Switch to Classic or change any of them in Settings, Keys.")
            Text(whereLine).foregroundStyle(.secondary)
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.page) {
                    ForEach(sections, id: \.0) { section in
                        VStack(alignment: .leading, spacing: AppSpacing.sm) {
                            Text(section.0).font(AppFont.section)
                            ForEach(section.1) { r in
                                HStack(alignment: .firstTextBaseline) {
                                    Text(r.key).font(AppFont.code).zoomedFrame(width: 130, alignment: .leading)
                                    Text(r.text)
                                }
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack { Spacer(); Button("Close") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 600, height: 560)
    }
}
