import AgentKit
import AppKit
import SwiftUI

/// The page a navigation selection shows: Home, Needs you, Projects or Spend.
struct PageHost: View {
    let page: ShellPage

    var body: some View {
        switch page {
        case .home: HomeView()
        case .needs: NeedsYouPage()
        case .projects: ProjectsPage()
        case .spend: SpendPage()
        }
    }
}

/// A scrolling column, as the request page has.
private struct PageColumn<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) { content }
                .padding(AppSpacing.wide)
                .frame(maxWidth: 820, alignment: .topLeading)
                .frame(maxWidth: .infinity, alignment: .top)
        }
    }
}

private struct LaneHeader: View {
    let title: String
    var count = 0
    var trailing: AnyView?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(title).font(AppFont.section)
            if count > 0 { Text("\(count)").font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary) }
            Spacer()
            trailing
        }
    }
}

// MARK: - Home

/// The factory floor: what needs you, what is being built, and what was delivered.
struct HomeView: View {
    @EnvironmentObject var model: AppModel

    private var inProgress: [WorkItem] { HomeLanes.inProgress(model.works) }
    private var delivered: [WorkItem] { HomeLanes.delivered(model.works) }
    private var fast: [FastLaneItem] { model.fastLane }
    private var refreshKey: String {
        (inProgress + delivered).map { "\($0.id)/\($0.phase)/\($0.needsYou)/\($0.updatedAt)" }.joined(separator: ",")
    }

    var body: some View {
        if model.loaded && model.status != "Ready" {
            EmptyHome()
        } else if HomeLanes.isEmpty(works: model.works, fast: fast) {
            FirstRequest()
        } else {
            PageColumn {
                HStack(alignment: .firstTextBaseline) {
                    Text("Home").font(.title.bold())
                    Spacer()
                }
                DecisionsLane(title: "Needs you", showsEmpty: false)
                inProgressLane
                deliveredLane
            }
            .task(id: refreshKey) {
                for w in inProgress + delivered { await model.workController(for: w.id).refresh() }
            }
        }
    }

    @ViewBuilder
    private var inProgressLane: some View {
        let running = fast.filter { $0.group == .inProgress || $0.group == .waiting }
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            LaneHeader(title: "In progress", count: inProgress.count + running.count)
            if inProgress.isEmpty && running.isEmpty {
                Text("Nothing is being built right now.").font(AppFont.body).foregroundStyle(.secondary)
            }
            ForEach(inProgress) { w in RequestCard(controller: model.workController(for: w.id), work: w) }
            ForEach(running, id: \.id) { f in FastLaneCard(item: f) }
        }
    }

    @ViewBuilder
    private var deliveredLane: some View {
        let done = fast.filter { $0.group == .delivered }.prefix(3)
        if !delivered.isEmpty || !done.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                LaneHeader(title: "Delivered", count: delivered.count + done.count)
                ForEach(delivered) { w in DeliveredCard(controller: model.workController(for: w.id), work: w) }
                ForEach(Array(done), id: \.id) { f in FastLaneCard(item: f) }
            }
        }
    }
}

/// The empty state: invite the first request.
private struct FirstRequest: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        VStack(spacing: AppSpacing.xxl) {
            Image(systemName: "list.bullet.clipboard").font(.system(size: 40)).foregroundStyle(.secondary)
            Text("What do you want built?").font(.title2.bold())
            Text("Describe it in your own words. A planner turns it into a plan, you approve it, and builders do the work. You only hear from it when it needs a decision.")
                .multilineTextAlignment(.center)
                .foregroundStyle(.secondary)
                .frame(maxWidth: 440)
            Button { model.newRequest() } label: { Text("New request") }
                .buttonStyle(KeyButtonStyle(key: model.firstKey("new"), prominent: true))
            Text("Everything you start shows up here, and under Requests on the left.").font(AppFont.meta).foregroundStyle(.tertiary)
        }
        .padding(30)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A request in progress: title, project, where it is, what it has cost against its budget, and the latest news.
private struct RequestCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let work: WorkItem

    var body: some View {
        let s = RequestSummaries.make(work: controller.detail?.work ?? work, detail: controller.detail, entries: controller.feed.entries,
                                      fallbackSpend: nil)
        Button { model.openWork(work.id) } label: {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                    Text(s.title).font(AppFont.label).lineLimit(1)
                    if s.needsYou > 0 { TonePill(text: "\(s.needsYou) for you", tone: .bad) }
                    Spacer()
                    Text(s.project).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                }
                CompactStepper(index: s.stageIndex, count: s.stageCount, paused: s.paused, label: s.stage)
                HStack(spacing: AppSpacing.xl) {
                    if !s.spendLine.isEmpty { Text(s.spendLine).font(AppFont.meta.monospacedDigit()) }
                    if let pieces = s.pieces { Text(pieces.text).font(AppFont.meta) }
                    if s.planner != "the default model" { Text("Planner: " + s.planner).font(AppFont.meta) }
                    Spacer(minLength: 0)
                }
                .foregroundStyle(.secondary)
                if let fraction = s.spendFraction {
                    ProgressView(value: fraction).controlSize(.small)
                        .tint(fraction >= 1 ? theme.bad : (fraction >= 0.8 ? theme.wait : theme.accent))
                }
                if !s.lastActivity.isEmpty {
                    Text(s.lastActivity).font(AppFont.meta).foregroundStyle(.tertiary).lineLimit(1)
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu { WorkMenu(work: work) }
    }
}

/// The six stages as small dots with the current stage's name.
private struct CompactStepper: View {
    @Environment(\.appTheme) private var theme
    let index: Int?
    let count: Int
    let paused: Bool
    let label: String

    var body: some View {
        HStack(spacing: AppSpacing.md) {
            HStack(spacing: AppSpacing.xs) {
                ForEach(0..<count, id: \.self) { i in
                    Capsule()
                        .fill(i <= (index ?? -1) ? (paused ? theme.wait : theme.accent) : Color.primary.opacity(0.14))
                        .frame(width: 18, height: 4)
                }
            }
            Text(label).font(AppFont.meta.weight(.medium))
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Stage: \(label)")
    }
}

/// A delivered request: its deliverable links, what it cost and how long it took.
private struct DeliveredCard: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let work: WorkItem

    var body: some View {
        let s = RequestSummaries.make(work: controller.detail?.work ?? work, detail: controller.detail, entries: controller.feed.entries)
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            HStack(alignment: .firstTextBaseline) {
                Button { model.openWork(work.id) } label: { Text(s.title).font(AppFont.label).lineLimit(1) }
                    .buttonStyle(.plain)
                Spacer()
                Text(s.project).font(AppFont.meta).foregroundStyle(.secondary)
            }
            HStack(spacing: AppSpacing.xl) {
                ForEach(s.deliverables) { link in
                    if let url = URL(string: link.url) {
                        Link(destination: url) { Label(link.label, systemImage: "arrow.up.right.square") }
                    }
                }
                if s.deliverables.isEmpty { Text("No link recorded").foregroundStyle(.tertiary) }
                Spacer(minLength: 0)
                if !s.spendLine.isEmpty { Text(s.spendLine).monospacedDigit() }
                if !s.duration.isEmpty { Text(s.duration) }
            }
            .font(AppFont.meta).foregroundStyle(.secondary)
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }
}

/// A fast lane request: one quick builder, no plan.
private struct FastLaneCard: View {
    @EnvironmentObject var model: AppModel
    let item: FastLaneItem

    var body: some View {
        let session = model.session(item.id)
        Button { model.openSession(item.id) } label: {
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                    Image(systemName: "bolt.fill").foregroundStyle(.secondary)
                    Text(item.name).font(AppFont.label).lineLimit(1)
                    TonePill(text: "Fast lane", tone: .quiet)
                    Spacer()
                    Text(item.project).font(AppFont.meta).foregroundStyle(.secondary)
                }
                HStack(spacing: AppSpacing.xl) {
                    Text(item.stage).font(AppFont.meta.weight(.medium))
                    if let cost = model.stats[item.id]?.costUSD { Text(Fmt.dollars(cost)).font(AppFont.meta.monospacedDigit()) }
                    if let url = session.flatMap({ $0.prURL.isEmpty ? nil : URL(string: $0.prURL) }) {
                        Link(destination: url) { Label("Deliverable", systemImage: "arrow.up.right.square") }.font(AppFont.meta)
                    }
                    Spacer(minLength: 0)
                }
                .foregroundStyle(.secondary)
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu { FastLaneMenu(item: item) }
    }
}

// MARK: - Decisions

/// Every decision waiting on you, grouped by request, answerable right here with the same cards as the request page.
struct DecisionsLane: View {
    @EnvironmentObject var model: AppModel
    let title: String
    var showsEmpty = true

    private var waiting: [WorkItem] { model.works.filter { !$0.isReadOnly && $0.needsYou > 0 } }
    private var fastWaiting: [FastLaneItem] { model.fastLane.filter { $0.status == "approval" && !$0.exited } }
    private var key: String { waiting.map { "\($0.id)/\($0.needsYou)/\($0.updatedAt)" }.joined(separator: ",") }

    var body: some View {
        if waiting.isEmpty && fastWaiting.isEmpty {
            if showsEmpty {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    LaneHeader(title: title)
                    Text("Nothing needs you right now.").font(AppFont.body).foregroundStyle(.secondary)
                }
            }
        } else {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                LaneHeader(title: title, count: model.needsYouCount)
                ForEach(waiting) { w in
                    RequestDecisions(controller: model.workController(for: w.id), work: w)
                }
                ForEach(fastWaiting, id: \.id) { f in
                    HStack {
                        Label(f.name, systemImage: "bolt.fill").font(AppFont.label)
                        Text("needs your approval").font(AppFont.meta).foregroundStyle(.secondary)
                        Spacer()
                        Button("Open") { model.openSession(f.id) }
                    }
                    .padding(AppSpacing.xl)
                    .overviewCardBackground()
                }
            }
            .task(id: key) {
                for w in waiting { await model.workController(for: w.id).refresh() }
            }
        }
    }
}

/// One request's waiting decisions, each answerable inline, under the request's name.
private struct RequestDecisions: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let work: WorkItem

    var body: some View {
        let items = WorkNeeds.items(controller.detail?.openItems ?? [])
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(alignment: .firstTextBaseline) {
                Text(work.title).font(AppFont.label).lineLimit(1)
                Text(work.repo).font(AppFont.meta).foregroundStyle(.secondary)
                Spacer()
                Button("Open request") { model.openWork(work.id) }.buttonStyle(.borderless).font(AppFont.meta)
            }
            if items.isEmpty {
                // The detail is on its way, or the item changed: one click goes to the request.
                HStack(spacing: AppSpacing.md) {
                    if controller.detail == nil { ProgressView().controlSize(.small) }
                    Text("\(work.needsYou) decision\(work.needsYou == 1 ? "" : "s") waiting for you").font(AppFont.body).foregroundStyle(.secondary)
                }
            }
            ForEach(items, id: \.id) { e in DecisionCard(controller: controller, entry: e) }
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }
}

/// Needs you as a page of its own: the same decisions as Home's first lane.
struct NeedsYouPage: View {
    var body: some View {
        PageColumn {
            Text("Needs you").font(.title.bold())
            DecisionsLane(title: "Decisions and approvals")
        }
    }
}

// MARK: - Projects

/// Projects: the repos you work in, with how many requests are going and delivered and what they cost.
struct ProjectsPage: View {
    @EnvironmentObject var model: AppModel
    @State private var repos: [(name: String, path: String)] = []
    @State private var selected: String?
    @State private var error = ""
    @State private var busy = false

    private var spend: [String: Double] {
        var out: [String: Double] = [:]
        for w in model.works {
            if let micros = model.workController(for: w.id).detail?.costMicros { out[w.id] = Double(micros) / 1_000_000 }
        }
        return out
    }

    private var projects: [ProjectSummary] { Projects.summarize(repos: repos, works: model.works, spend: spend) }

    var body: some View {
        PageColumn {
            HStack(alignment: .firstTextBaseline) {
                Text("Projects").font(.title.bold())
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                Menu("Add a project") {
                    Button("Choose a folder…") { addFolder() }
                    Button("Copy from a web address…") { addFromURL() }
                }
                .menuStyle(.button).fixedSize()
            }
            ErrorLine(text: error)
            if projects.isEmpty {
                Text("No projects yet. Add the folder of a project you want built or changed, or copy one from a web address.")
                    .font(AppFont.body).foregroundStyle(.secondary)
            }
            ForEach(projects) { p in
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    Button { selected = selected == p.name ? nil : p.name } label: {
                        HStack(spacing: AppSpacing.lg) {
                            Image(systemName: "folder").foregroundStyle(.secondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(p.name).font(AppFont.label)
                                Text(p.line).font(AppFont.meta).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Image(systemName: selected == p.name ? "chevron.up" : "chevron.down").foregroundStyle(.tertiary)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    if selected == p.name { requests(of: p) }
                }
                .padding(AppSpacing.xl)
                .frame(maxWidth: .infinity, alignment: .leading)
                .overviewCardBackground()
            }
        }
        .task { await load() }
    }

    @ViewBuilder
    private func requests(of p: ProjectSummary) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Divider()
            if p.requestIDs.isEmpty {
                Text("No requests for this project yet.").font(AppFont.body).foregroundStyle(.secondary).padding(.vertical, AppSpacing.lg)
            }
            ForEach(p.requestIDs, id: \.self) { id in
                if let w = model.workItem(id) {
                    Button { model.openWork(id) } label: {
                        HStack {
                            Text(w.title).lineLimit(1)
                            Spacer()
                            Text(w.phaseWithPause).font(AppFont.meta).foregroundStyle(.secondary)
                        }
                        .padding(.vertical, AppSpacing.md)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    Divider()
                }
            }
            HStack {
                Button("New request in \(p.name)") {
                    UserDefaults.standard.set(p.name, forKey: RequestMemory.projectKey)
                    model.newRequest()
                }
                .buttonStyle(.borderless)
                if !p.path.isEmpty {
                    Button("Show in Finder") { model.revealInFinder(path: p.path) }.buttonStyle(.borderless)
                }
            }
            .font(AppFont.meta).padding(.top, AppSpacing.md)
        }
    }

    private func load() async {
        do {
            let r = try await RepoSteps.repos(model)
            repos = r.repos.map { ($0.str("name"), $0.str("path")) }
        } catch { self.error = "Could not load projects: \(errorText(error))" }
    }

    private func addFolder() {
        guard let path = RepoSteps.chooseFolder(model) else { return }
        Task { await add(path: path) }
    }

    private func addFromURL() {
        guard let url = promptText("Copy a project from the web", "A git address. It is copied into your projects folder.", "Add", placeholder: "https://github.com/owner/repo.git") else { return }
        let trimmed = url.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return }
        Task { await add(url: trimmed) }
    }

    private func add(path: String = "", url: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url)
            repos = added.repos.map { ($0.str("name"), $0.str("path")) }
            selected = added.name
        } catch { self.error = errorText(error) }
    }
}

// MARK: - Spend

/// Spend: this month against your budget, what each request cost, and a way into the full analytics.
struct SpendPage: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    private var lines: [BudgetLine] { model.budget.list("tools").map(BudgetLine.init) }
    private var tokenMode: Bool { model.budget.str("mode") == "tokens" }

    /// Dollars by request from what each request's page holds; the biggest first.
    private var perRequest: [(work: WorkItem, usd: Double)] {
        model.works.compactMap { w in
            model.workController(for: w.id).detail?.costMicros.map { (w, Double($0) / 1_000_000) }
        }
        .filter { $0.1 > 0 }
        .sorted { $0.1 > $1.1 }
    }

    var body: some View {
        PageColumn {
            HStack(alignment: .firstTextBaseline) {
                Text("Spend").font(.title.bold())
                Spacer()
                Button("Open full analytics") { model.present(.analytics) }
                    .buttonStyle(KeyButtonStyle(key: model.firstKey("analytics")))
            }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Text("This month").font(AppFont.section)
                if lines.isEmpty {
                    Text("No spend to show yet.").font(AppFont.body).foregroundStyle(.secondary)
                }
                ForEach(lines.indices, id: \.self) { i in budgetCard(lines[i]) }
            }
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Text("By request").font(AppFont.section)
                if perRequest.isEmpty {
                    Text("Requests show here once they have cost something.").font(AppFont.body).foregroundStyle(.secondary)
                }
                ForEach(perRequest, id: \.work.id) { row in
                    Button { model.openWork(row.work.id) } label: {
                        HStack {
                            Text(row.work.title).lineLimit(1)
                            Text(row.work.repo).font(AppFont.meta).foregroundStyle(.secondary)
                            Spacer()
                            Text(Fmt.dollars(row.usd)).font(AppFont.body.monospacedDigit())
                        }
                        .padding(.vertical, AppSpacing.xs)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
        }
        .task {
            await model.reloadBudget()
            for w in model.works where model.workController(for: w.id).detail == nil { await model.workController(for: w.id).refresh() }
        }
    }

    @ViewBuilder
    private func budgetCard(_ l: BudgetLine) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            Text(l.name).font(AppFont.label)
            if l.windows.isEmpty {
                Text("\(l.spendDisplay) · \(Fmt.tokens(l.tokens)) tokens").font(.title3.weight(.semibold).monospacedDigit())
            }
            ForEach(l.windows.indices, id: \.self) { i in
                let w = l.windows[i]
                let tint = theme.tone(w.tone(tokenMode: tokenMode))
                let used = tokenMode ? Fmt.tokens(w.tokens) : (w.spendLabel == "unavailable" ? "spend unavailable" : w.spendLabel)
                let cap = tokenMode ? w.tokenBudget.map { Fmt.tokens($0) } : w.spendBudget.map { Fmt.dollars($0) }
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    if l.windows.count > 1 { Text(w.label).font(AppFont.meta).foregroundStyle(.secondary) }
                    Text(cap.map { "\(used) of \($0)" } ?? used).font(.title3.weight(.semibold).monospacedDigit()).foregroundStyle(tint)
                    if let ratio = w.ratio(tokenMode: tokenMode) {
                        ProgressView(value: min(max(ratio, 0), 1)).tint(tint)
                    } else if cap == nil {
                        Text(tokenMode ? "limit unknown" : "no limit set").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
            }
            if l.windows.count == 1 || !l.windows.isEmpty, !resetsText(to: model.budget.str("to")).isEmpty {
                Text(resetsText(to: model.budget.str("to"))).font(AppFont.meta).foregroundStyle(.tertiary)
            }
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }
}
