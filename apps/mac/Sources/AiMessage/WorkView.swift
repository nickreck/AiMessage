import AgentKit
import AppKit
import SwiftUI

/// A request's page, laid out like the session overview: one readable column of cards. What needs you
/// comes first, then where the request stands, the plan, what was delivered, what it costs, the activity
/// and, folded away, the agents behind it.
struct WorkView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    @Environment(\.appTheme) private var theme
    @Environment(\.colorScheme) private var scheme

    @State private var level = 5
    /// The fine-tuned dials of the job; nil when it follows its preset.
    @State private var dials: WorkDials?
    @State private var chatOpen = SnapshotFixture.openChat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @AppStorage("request.agentsExpanded") private var storedAgentsOpen = false
    @AppStorage("job.behindTheScenes") private var behindOpen = false
    @State private var detailsOpen = SnapshotFixture.openAll
    private var agentsOpen: Binding<Bool> { Binding(get: { storedAgentsOpen || SnapshotFixture.openAll }, set: { storedAgentsOpen = $0 }) }

    private var work: WorkItem? { controller.detail?.work ?? model.workItem(controller.workID) }
    private var readOnly: Bool { work?.isReadOnly ?? true }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) {
                if let detail = controller.detail {
                    header(detail)
                    if readOnly { ReadOnlyBanner(work: detail.work) }
                    notices
                    finalReport(detail)
                    decisions(detail)
                    DeliverableCard(controller: controller, detail: detail)
                    waitingOnPlanner(detail)
                    stepper(detail)
                    behindTheScenes(detail)
                    SpendCard(controller: controller, detail: detail)
                    involvement(detail)
                    details(detail)
                } else if let error = controller.loadError {
                    ErrorCard(text: error) { Task { await controller.refresh() } }
                } else {
                    ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
                }
            }
            .padding(AppSpacing.wide)
            .readableColumn(760, fraction: 0.55, growth: 1.7)
            .frame(maxWidth: .infinity, alignment: .top)
        }
        .task(id: controller.workID) {
            await model.loadWorkPolicy()
            await model.reloadSkills()
            await controller.refresh()
        }
        .overlay(alignment: .trailing) { drawer }
        .onChange(of: controller.detail?.level) { _, new in if let new { level = new } }
        .onChange(of: controller.detail?.dials) { _, new in dials = new }
        .onAppear {
            if let l = controller.detail?.level { level = l }
            dials = controller.detail?.dials
        }
    }

    // MARK: Behind the scenes

    /// What the owner acts on and what comes out (decisions, the deliverable, progress) comes first. How the planner and the
    /// builders got there is one fold below, closed until asked for.
    private func behindTheScenes(_ detail: WorkDetail) -> some View {
        DisclosureGroup(isExpanded: Binding(get: { behindOpen || SnapshotFixture.openAll }, set: { behindOpen = $0 })) {
            VStack(alignment: .leading, spacing: 28) {
                LiveBox(controller: controller, detail: detail, openPlannerChat: { setChat(true) })
                PlanCard(controller: controller, detail: detail, readOnly: readOnly)
                if let board = detail.board { PiecesCard(controller: controller, board: board, readOnly: readOnly) }
                WholeChangeReviewCard(controller: controller)
                QuestionsSection(controller: controller)
                FeedCard(controller: controller)
                agents(detail)
            }
            .padding(.top, AppSpacing.xl)
        } label: {
            VStack(alignment: .leading, spacing: 2) {
                Text("Behind the scenes").font(AppFont.section)
                Text("The plan, the errands and what the planner and builders are doing.").font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    // MARK: Chat panel

    private func setChat(_ open: Bool) {
        withAnimation(AppMotion.play(.easeInOut(duration: 0.24), reduce: reduceMotion)) { chatOpen = open }
    }

    /// The conversation with the planner, a panel on the right edge of the page with a faint scrim over the rest.
    @ViewBuilder
    private var drawer: some View {
        if chatOpen {
            ZStack(alignment: .trailing) {
                Rectangle().fill(Color.black.opacity(scheme == .dark ? 0.42 : 0.22))
                    .contentShape(Rectangle())
                    .onTapGesture { setChat(false) }
                    .accessibilityHidden(true)
                    .transition(.opacity)
                PlannerDrawer(controller: controller, readOnly: readOnly, close: { setChat(false) })
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing))
            }
        }
    }

    // MARK: Header

    private func header(_ detail: WorkDetail) -> some View {
        let w = detail.work
        let summary = RequestSummaries.make(work: w, detail: detail, entries: controller.feed.entries)
        return HStack(alignment: .center, spacing: AppSpacing.xxl) {
            ZStack {
                RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(theme.accent.opacity(0.16))
                Image(systemName: "list.bullet.clipboard").font(AppFont.style(.title2)).foregroundStyle(theme.accent)
            }
            .frame(width: 56, height: 56)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text(w.title).font(AppFont.style(.title2).bold()).lineLimit(2).textSelection(.enabled)
                HStack(spacing: AppSpacing.sm) {
                    TonePill(text: w.phaseWithPause, tone: w.isReadOnly ? .quiet : (w.paused ? .wait : .good))
                    if detail.needsYou > 0 && !w.isReadOnly {
                        TonePill(text: "\(detail.needsYou) decision\(detail.needsYou == 1 ? "" : "s") for you", tone: .bad)
                    }
                    if let pieces = summary.pieces { TonePill(text: pieces.text, tone: .quiet) }
                }
                Text(["Project: " + model.projectTitle(w.repo), w.typeLabel, w.plannerModel.isEmpty && summary.planner == "the default model" ? "" : "Planner: " + summary.planner]
                    .filter { $0 != "Project: " && !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.body).foregroundStyle(.secondary).lineLimit(1).textSelection(.enabled)
            }
            Spacer(minLength: 0)
            chatButton(unread: controller.chat.unread)
            Menu {
                WorkMenu(work: w)
            } label: { Text("More") }
                .menuStyle(.borderlessButton).fixedSize()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func chatButton(unread: Int) -> some View {
        Button { setChat(!chatOpen) } label: {
            Label("Chat with the planner", systemImage: "bubble.left.and.bubble.right")
        }
        .buttonStyle(.bordered)
        .overlay(alignment: .topTrailing) {
            if unread > 0 {
                Text(unread > 99 ? "99+" : String(unread))
                    .font(AppFont.system(size: 10, weight: .bold)).foregroundStyle(.white)
                    .padding(.horizontal, 5).frame(minWidth: 16, minHeight: 16)
                    .background(theme.bad, in: Capsule())
                    .offset(x: 6, y: -6)
                    .accessibilityLabel("\(unread) unread")
            }
        }
        .help("Chat with the planner")
        .accessibilityLabel(unread > 0 ? "Chat with the planner, \(unread) unread" : "Chat with the planner")
    }

    // MARK: Decisions

    @ViewBuilder
    private var notices: some View {
        ForEach(WorkNeeds.notices(controller.feed.entries, after: controller.dismissedNotice), id: \.id) { e in
            let violation = e.kind == "violation"
            let cause = violation ? "The planner tried to change files and was stopped" : WorkNeeds.noticeTitle(e)
            HStack(alignment: .top, spacing: AppSpacing.lg) {
                Image(systemName: violation ? "lock.trianglebadge.exclamationmark" : "exclamationmark.triangle.fill")
                    .foregroundStyle(violation ? theme.bad : theme.wait)
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Text(cause).fontWeight(.semibold)
                    Text(e.body.isEmpty && !e.title.isEmpty && e.title != cause ? e.title : e.body).font(AppFont.body).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    loopRounds(e)
                    HStack {
                        if !(controller.detail?.work.managerSession ?? "").isEmpty {
                            Button("Open planner chat") { model.openSession(controller.detail?.work.managerSession ?? "") }
                        }
                        Button("Dismiss") { controller.dismissedNotice = max(controller.dismissedNotice, e.id) }
                    }
                    .controlSize(.small)
                }
                Spacer(minLength: 0)
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background((violation ? theme.bad : theme.wait).opacity(0.12), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        }
    }

    /// The recent rounds of a loop the guard stopped, and a pointer to the decision that waits for you.
    @ViewBuilder
    private func loopRounds(_ e: WorkEntry) -> some View {
        let rounds = WorkSupervision.loopRounds(e)
        if WorkSupervision.isLoop(e) {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                if let n = WorkSupervision.loopRoundCount(e) {
                    Text("\(n) rounds in a row without any new work").font(AppFont.meta).foregroundStyle(.secondary)
                }
                ForEach(Array(rounds.enumerated()), id: \.offset) { _, line in
                    Text(ActivityText.plain(line)).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(3)
                }
                if !readOnly, !WorkNeeds.items(controller.detail?.openItems ?? []).isEmpty {
                    Text("Your decision is asked for under Decisions.").font(AppFont.meta).fontWeight(.medium)
                }
            }
        }
    }

    /// Counters the orchestrator keeps, closed until asked for.
    @ViewBuilder
    private func details(_ detail: WorkDetail) -> some View {
        if let health = detail.health {
            DisclosureGroup("Details", isExpanded: $detailsOpen) {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    ForEach(Array(health.lines().enumerated()), id: \.offset) { _, line in
                        HStack {
                            Text(line.label).foregroundStyle(.secondary)
                            Spacer()
                            Text(line.value).monospacedDigit()
                        }
                    }
                }
                .font(AppFont.meta)
                .padding(.top, AppSpacing.sm)
            }
            .font(AppFont.meta)
        }
    }

    @ViewBuilder
    private func decisions(_ detail: WorkDetail) -> some View {
        let items = readOnly ? [] : WorkNeeds.items(detail.openItems)
        if !items.isEmpty {
            WorkSection(title: "Decisions") {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    ForEach(items, id: \.id) { e in
                        DecisionCard(controller: controller, entry: e)
                    }
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    /// The planner's closing report, once the request is delivered.
    @ViewBuilder
    private func finalReport(_ detail: WorkDetail) -> some View {
        if let report = WorkReport.final(controller.feed.entries, phase: detail.work.phase) {
            WorkSection(title: "Summary") {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    Label("Delivered.", systemImage: "flag.checkered")
                        .font(AppFont.label).foregroundStyle(theme.good)
                    MarkdownText(text: ActivityText.plain(report.body.isEmpty ? report.title : report.body)).textSelection(.enabled)
                    Text("The deliverable is left for you to review and merge.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    /// Builder questions the planner has not answered. They wait on the planner, so they are not decisions for you.
    @ViewBuilder
    private func waitingOnPlanner(_ detail: WorkDetail) -> some View {
        if !readOnly && !detail.openConsults.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                Label("The builder is waiting on the planner", systemImage: "bubble.left.and.bubble.right").font(AppFont.label)
                ForEach(detail.openConsults, id: \.id) { c in
                    HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                        let kind = WorkConsult.kindLabel(c.consultKind)
                        if !kind.isEmpty { TonePill(text: kind, tone: .quiet) }
                        Text(c.consultQuestion).font(AppFont.body).foregroundStyle(.secondary).lineLimit(3)
                    }
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
        }
    }

    // MARK: Stepper and involvement

    private func stepper(_ detail: WorkDetail) -> some View {
        WorkSection(title: "Progress") {
            PhaseStepper(model: WorkStepper(phase: detail.work.phase, paused: detail.work.paused))
                .padding(AppSpacing.xl)
        }
    }

    private func involvement(_ detail: WorkDetail) -> some View {
        WorkSection(title: "How involved do you want to be?") {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                JobDialsControl(level: $level, dials: $dials, enabled: !readOnly, showSummary: true, showKeyHint: true) { new, fineTuned in
                    Task {
                        // The change is sent as soon as it is made; if it fails, the sliders go back to what is stored.
                        if await !model.setAutonomy(controller.workID, level: new, dials: fineTuned) {
                            level = controller.detail?.level ?? level
                            dials = controller.detail?.dials
                        }
                    }
                }
                if !readOnly {
                    Text("A change applies at once. Decisions already waiting stay open.").font(AppFont.note).foregroundStyle(.tertiary)
                }
            }
            .padding(AppSpacing.xl)
        }
    }

    // MARK: Agents (folded away)

    private func agents(_ detail: WorkDetail) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            DisclosureGroup(isExpanded: agentsOpen) {
                OverviewCard {
                    VStack(alignment: .leading, spacing: 0) {
                        if detail.sessions.isEmpty {
                            Text("No agent is working on this commission.").font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                        }
                        ForEach(Array(detail.sessions.enumerated()), id: \.offset) { i, row in
                            if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                            if let s = model.session(row.id) ?? Session(row.json) { AgentRow(session: s) }
                        }
                    }
                }
                .padding(.top, AppSpacing.md)
            } label: {
                Text("Agents").font(AppFont.section)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// MARK: - Pieces

/// A titled group: a section heading, then a card.
private struct WorkSection<Content: View, Trailing: View>: View {
    let title: String
    let trailing: Trailing
    let content: Content

    init(title: String, @ViewBuilder trailing: () -> Trailing, @ViewBuilder content: () -> Content) {
        self.title = title
        self.trailing = trailing()
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(alignment: .firstTextBaseline) {
                Text(title).font(AppFont.section)
                Spacer()
                trailing
            }
            OverviewCard { content }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

extension WorkSection where Trailing == EmptyView {
    fileprivate init(title: String, @ViewBuilder content: () -> Content) {
        self.init(title: title, trailing: { EmptyView() }, content: content)
    }
}

private struct ErrorCard: View {
    let text: String
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            ErrorLine(text: text)
            Button("Try again", action: retry)
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }
}

private struct ReadOnlyBanner: View {
    let work: WorkItem

    var body: some View {
        Label(work.isCancelled ? "This commission was cancelled. You can read it, but not change it."
                               : "This commission is closed. You can read it, but not change it.",
              systemImage: "lock")
            .font(AppFont.body).foregroundStyle(.secondary)
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
    }
}

/// The stages as a row of dots joined by a line: done, the one it is in, and what is left.
private struct PhaseStepper: View {
    let model: WorkStepper
    @Environment(\.appTheme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            if model.cancelled {
                Label("Cancelled", systemImage: "xmark.octagon.fill").font(AppFont.label).foregroundStyle(theme.bad)
            }
            HStack(alignment: .top, spacing: 0) {
                ForEach(Array(model.steps.enumerated()), id: \.offset) { i, step in
                    VStack(spacing: AppSpacing.sm) {
                        HStack(spacing: 0) {
                            line(visible: i > 0, filled: step.state != .upcoming)
                            dot(step.state)
                            line(visible: i < model.steps.count - 1, filled: step.state == .done)
                        }
                        Text(step.label)
                            .font(step.state == .current ? AppFont.meta.weight(.semibold) : AppFont.meta)
                            .foregroundStyle(step.state == .upcoming ? Color.secondary : Color.primary)
                            .multilineTextAlignment(.center).lineLimit(2)
                    }
                    .frame(maxWidth: .infinity)
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("\(step.label), \(step.state.rawValue)")
                }
            }
            .opacity(model.cancelled ? 0.4 : 1)
            if model.paused {
                Label("Paused. The planner and builder get nothing new until you resume.", systemImage: "pause.circle.fill")
                    .font(AppFont.body).foregroundStyle(theme.wait)
            }
        }
    }

    private func line(visible: Bool, filled: Bool) -> some View {
        Rectangle().fill(visible ? (filled ? theme.accent : Color.primary.opacity(0.14)) : Color.clear).frame(height: 2)
    }

    @ViewBuilder
    private func dot(_ state: WorkStep.State) -> some View {
        switch state {
        case .done:
            Image(systemName: "checkmark.circle.fill").foregroundStyle(theme.accent)
        case .current:
            Image(systemName: "circle.inset.filled").foregroundStyle(model.paused ? theme.wait : theme.accent)
        case .upcoming:
            Image(systemName: "circle").foregroundStyle(Color.primary.opacity(0.3))
        }
    }
}

/// One agent behind the request: "Planner: Opus 5.5" or "Builder: Sonnet 4.5", how it is doing and what it cost.
private struct AgentRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let session: Session

    private var role: String { WorkRole.agentName(session.role) }

    var body: some View {
        HStack(spacing: AppSpacing.lg) {
            StatusDot(status: session.status)
            VStack(alignment: .leading, spacing: 1) {
                Text("\(role): \(ModelNames.friendly(session.model))").fontWeight(.medium)
                Text(WorkRole.agentStatusWords(role: session.role, status: session.status))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 0)
            if let cost = model.stats[session.id]?.costUSD {
                Text(Fmt.dollars(cost)).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
            }
            Button("Open session") { model.openSession(session.id) }
                .buttonStyle(KeyButtonStyle(key: ""))
        }
        .font(AppFont.body)
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
    }
}

// MARK: - Spend and deliverable

/// What the request has cost, "$x of $budget" with a bar, and how it divides between planner and builder.
private struct SpendCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let detail: WorkDetail

    var body: some View {
        let summary = RequestSummaries.make(work: detail.work, detail: detail)
        WorkSection(title: "Spend", trailing: {
            if !detail.work.isReadOnly {
                Button(detail.capMicros == nil ? "Set a budget…" : "Change budget…") { BudgetPrompt.ask(model, detail.work) }
                    .buttonStyle(.borderless).font(AppFont.meta)
            }
        }) {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                Text(summary.spendLine.isEmpty ? "Nothing spent yet" : summary.spendLine)
                    .font(AppFont.style(.title3).weight(.semibold).monospacedDigit())
                if detail.costLowerBound { Text("At least this much: some usage could not be priced.").font(AppFont.meta).foregroundStyle(.secondary) }
                if let fraction = summary.spendFraction {
                    ProgressView(value: fraction)
                        .tint((detail.capPercent ?? 0) >= 100 ? theme.bad : ((detail.capPercent ?? 0) >= 80 ? theme.wait : theme.accent))
                        .controlSize(.small)
                } else {
                    Text("No budget is set for this commission.").font(AppFont.meta).foregroundStyle(.secondary)
                }
                if let board = detail.board {
                    let line = WorkBudgetText.line(spentMicros: detail.costMicros, capMicros: detail.capMicros,
                                                   estLowMicros: board.estLowMicros, estHighMicros: board.estHighMicros)
                    if !line.isEmpty { Text(line).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
                }
                if let split = WorkCostSplit.split(detail.sessions.map { ($0.role, model.stats[$0.id]?.costUSD) }) {
                    Text(WorkCostSplit.text(split, hasWorker: detail.sessions.contains { $0.role == "worker" }))
                        .font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                        .help("What the planner and the builder have each cost at list prices")
                }
            }
            .padding(AppSpacing.xl)
        }
    }
}

/// The pull request or requests the builder opened, once they are known.
private struct DeliverableCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    @State private var retrying = false

    var body: some View {
        // The daemon's own list first; links found in the sessions and the ledger fill in for an older daemon.
        let listed = detail.deliverables
        let known = Set(listed.map(\.url))
        let links = Deliverables.from(sessions: detail.sessions.map(\.json), entries: controller.feed.entries).filter { !known.contains($0.url) }
        let prFailed = !detail.work.isReadOnly && WorkNeeds.items(detail.openItems).contains(where: PieceDecisions.isPRFailed)
        WorkSection(title: "Deliverable") {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                if prFailed {
                    Label("The pull request could not be opened. Nothing was lost.", systemImage: "exclamationmark.triangle.fill")
                        .font(AppFont.body).foregroundStyle(theme.wait)
                    HStack {
                        Button("Try again") {
                            retrying = true
                            Task {
                                await model.retryPullRequest(controller.workID)
                                retrying = false
                            }
                        }
                        .disabled(retrying)
                        if retrying { ProgressView().controlSize(.small) }
                    }
                }
                if listed.isEmpty && links.isEmpty {
                    if !prFailed {
                        Text(detail.work.phase == WorkPhase.done.rawValue ? "No link was recorded for this commission."
                             : "Nothing is ready to review yet. The link appears here when the builders have something to show.")
                            .font(AppFont.body).foregroundStyle(.secondary)
                    }
                } else {
                    ForEach(listed) { d in
                        VStack(alignment: .leading, spacing: AppSpacing.xs) {
                            if let url = URL(string: d.url) {
                                Link(destination: url) {
                                    Label(d.label, systemImage: "arrow.up.right.square").font(AppFont.label)
                                }
                            }
                            if !d.title.isEmpty { Text(d.title).font(AppFont.body).foregroundStyle(.secondary).lineLimit(2) }
                            TonePill(text: d.stateText, tone: d.state == "merged" ? .good : (d.state == "closed" ? .quiet : .wait))
                        }
                    }
                    ForEach(links) { link in
                        if let url = URL(string: link.url) {
                            Link(destination: url) {
                                Label(link.label, systemImage: "arrow.up.right.square").font(AppFont.label)
                            }
                        }
                    }
                    Text("Review it and merge it when you are happy.").font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

// MARK: - Decision cards

/// One thing waiting on you, drawn by what it is: a budget approval, the circles question, a plan approval or a question.
/// Shared by the request page, Home and Needs you.
struct DecisionCard: View {
    @ObservedObject var controller: WorkController
    let entry: WorkEntry

    var body: some View {
        if entry.isBudgetRequest {
            BudgetCard(controller: controller, entry: entry)
        } else if entry.isLoopGuard {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                OwnerQuestionCard(workID: controller.workID, entry: entry)
                Text("To redirect, type the new direction under \u{201C}Something else\u{201D}. The planner receives it as your instruction.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        } else if PieceDecisions.isPieceDecision(entry) {
            PieceDecisionCard(controller: controller, entry: entry)
        } else if entry.kind == "approval_request" {
            ApprovalCard(controller: controller, entry: entry)
        } else {
            OwnerQuestionCard(workID: controller.workID, entry: entry)
        }
    }
}

/// An open question from the planner, drawn like an agent's question in chat, with a way to hand the choice back.
struct OwnerQuestionCard: View {
    @EnvironmentObject var model: AppModel
    let workID: String
    let entry: WorkEntry
    @State private var typed = ""
    @State private var busy = false

    var body: some View {
        Group {
            if entry.questions.isEmpty {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    Label("A decision for you", systemImage: "questionmark.bubble.fill").fontWeight(.semibold).foregroundStyle(senderBlue)
                    Text(entry.context.isEmpty ? entry.title : entry.context).fixedSize(horizontal: false, vertical: true)
                    TextField("Your answer", text: $typed, axis: .vertical).textFieldStyle(.roundedBorder)
                    HStack {
                        Spacer()
                        Button("You decide") { decide() }.buttonStyle(.bordered)
                        Button("Send") { send(text: typed) }
                            .buttonStyle(.borderedProminent).tint(senderBlue)
                            .disabled(typed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
                .padding(AppSpacing.xl)
                .background(senderBlue.opacity(0.1), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
            } else {
                QuestionCard(questions: entry.questions, submit: { send(answers: $0) }, skip: {}, showsSkip: false,
                             decide: { decide() }, context: entry.context)
            }
        }
        .disabled(busy)
    }

    private func send(answers: [String: String] = [:], text: String = "") {
        busy = true
        Task {
            await model.answerWork(workID, entry: entry.id, answers: answers, text: text)
            busy = false
        }
    }

    private func decide() {
        busy = true
        Task {
            await model.answerWork(workID, entry: entry.id, youDecide: true)
            busy = false
        }
    }
}

/// A plan waiting for approval: the version, what changed and why, a diff against what it replaces,
/// and Approve or Send back (with a reason).
struct ApprovalCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let entry: WorkEntry
    @State private var showBody = SnapshotFixture.openAll
    @State private var rejecting = false
    @State private var reason = ""
    @State private var busy = false

    private var revision: Bool { entry.approvalKind == "plan_revision" }
    private var target: WorkPlan? { controller.plan(version: entry.version) }
    /// What the plan replaces: the current plan for a proposed revision, the previous version for a handoff.
    private var baseline: WorkPlan? {
        guard let target else { return nil }
        if target.isProposed { return controller.detail?.plan }
        return controller.plan(version: target.version - 1)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "hand.raised.fill").foregroundStyle(theme.wait)
                Text(revision ? "Approve a change to the plan?" : "Approve the plan?").fontWeight(.semibold)
                TonePill(text: "version \(entry.version)", tone: .wait)
                Spacer()
            }
            if let title = controller.detail?.work.title, !title.isEmpty {
                Text(title).font(AppFont.meta).foregroundStyle(.secondary)
            }
            Text(revision ? "The current plan stays in force until you approve this. The planner described the change as \(target?.changeClass.isEmpty == false ? target!.changeClass : "a revision"), but check the differences yourself."
                          : "Approving starts the work. Until then nothing is built.")
                .font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            if !entry.approvalSkills.isEmpty {
                Label("This plan gives builders access to: " + entry.approvalSkills.map { $0.name + ($0.readOnly ? " (read-only)" : "") }.joined(separator: ", "),
                      systemImage: "puzzlepiece.extension")
                    .font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            if let note = target?.changeNote, !note.isEmpty {
                Text(note).font(AppFont.body).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            if let target {
                let summary = PlanSummary(body: target.body)
                if !revision, !summary.isEmpty {
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        if !summary.heading.isEmpty { Text(summary.heading).fontWeight(.medium) }
                        if !summary.excerpt.isEmpty { Text(summary.excerpt).font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
                        Text(summary.lengthLine).font(AppFont.meta).foregroundStyle(.tertiary)
                    }
                }
                if let baseline {
                    let diff = PlanDiff.diff(old: baseline.body, new: target.body)
                    DisclosureGroup(isExpanded: $showBody) {
                        DiffText(lines: diff)
                    } label: {
                        Text("What changed from version \(baseline.version): \(PlanDiff.summary(diff))").font(AppFont.meta)
                    }
                } else {
                    DisclosureGroup("Full plan", isExpanded: $showBody) {
                        MarkdownText(text: target.body).textSelection(.enabled).padding(.top, AppSpacing.sm)
                    }
                    .font(AppFont.meta)
                }
            } else {
                Text("Loading the plan…").font(AppFont.meta).foregroundStyle(.secondary)
            }
            if rejecting {
                TextField("What should change? The planner reads this.", text: $reason, axis: .vertical)
                    .textFieldStyle(.roundedBorder).lineLimit(2...5)
            }
            HStack {
                Spacer()
                if rejecting {
                    Button("Cancel") { rejecting = false; reason = "" }
                    Button("Send it back") { act { await model.rejectPlan(controller.workID, version: entry.version, reason: reason) } }
                        .buttonStyle(.borderedProminent).tint(theme.bad)
                } else {
                    Button("Send back…") { rejecting = true }
                    Button("Approve") { act { await model.approvePlan(controller.workID, version: entry.version) } }
                        .buttonStyle(.borderedProminent)
                }
            }
            .disabled(busy)
        }
        .padding(AppSpacing.xl)
        .background(theme.wait.opacity(0.12), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .task { await controller.refresh() }
    }

    private func act(_ work: @escaping () async -> Bool) {
        busy = true
        Task {
            _ = await work()
            busy = false
        }
    }
}

/// The builder was not started because the monthly budget warning is active, or the budget was reached: approve to go on, or send it back to stop.
struct BudgetCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let entry: WorkEntry
    @State private var busy = false
    @State private var raise = ""

    private var capUSD: Double? { entry.data.double("cap_usd") }
    private var raiseResult: WorkCostCap.Raise { WorkCostCap.parseRaise(raise, cap: capUSD) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "dollarsign.circle.fill").foregroundStyle(theme.wait)
                Text(entry.isCostCapRequest ? "Raise the budget?" : "Go over budget to start building?").fontWeight(.semibold)
                Spacer()
            }
            if let title = controller.detail?.work.title, !title.isEmpty {
                Text(title).font(AppFont.meta).foregroundStyle(.secondary)
            }
            Text(ActivityText.plain(entry.budgetWarning)).font(AppFont.body).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            if let cap = WorkSupervision.capText(entry) {
                Text(ActivityText.plain(cap)).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
            }
            if entry.isCostCapRequest {
                HStack {
                    Text("Raise the budget to $")
                    TextField("", text: $raise, prompt: Text(capUSD.map { WorkCostCap.raiseText(WorkCostCap.suggestedRaise(cap: $0)) } ?? "50% more"))
                        .frame(width: 90).multilineTextAlignment(.trailing).textFieldStyle(.roundedBorder)
                    if case .invalid(let why) = raiseResult { Text(why).font(AppFont.meta).foregroundStyle(theme.bad) }
                    Spacer()
                }
                Text("Approving raises the budget and resumes the commission; empty raises it by half. Saying no keeps the commission paused: resume it, change the budget from the Spend card, or cancel.")
                    .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } else {
                Text("Approving starts the building. Saying no pauses the commission.").font(AppFont.meta).foregroundStyle(.secondary)
            }
            HStack {
                Spacer()
                Button("No") { act { await model.rejectPlan(controller.workID, version: entry.version, reason: entry.isCostCapRequest ? "Budget not raised" : "Over budget") } }
                Button("Approve") {
                    var raiseTo: Double?
                    if entry.isCostCapRequest, case .to(let v) = raiseResult { raiseTo = v }
                    act { await model.approvePlan(controller.workID, version: entry.version, raiseTo: raiseTo) }
                }
                .buttonStyle(.borderedProminent)
                .disabled({ if case .invalid = raiseResult { return true } else { return false } }())
            }
            .disabled(busy)
        }
        .padding(AppSpacing.xl)
        .background(theme.wait.opacity(0.12), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .onAppear {
            if raise.isEmpty, entry.isCostCapRequest, let cap = capUSD { raise = WorkCostCap.raiseText(WorkCostCap.suggestedRaise(cap: cap)) }
        }
    }

    private func act(_ work: @escaping () async -> Bool) {
        busy = true
        Task {
            _ = await work()
            busy = false
        }
    }
}

// MARK: - Plan

/// The text of a diff: added lines green, removed lines red, the rest plain, in a scrolling box.
private struct DiffText: View {
    let lines: [PlanDiffLine]
    @Environment(\.appTheme) private var theme

    var body: some View {
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    HStack(alignment: .top, spacing: AppSpacing.sm) {
                        Text(line.kind == .added ? "+" : (line.kind == .removed ? "−" : " ")).foregroundStyle(color(line.kind))
                        Text(line.text.isEmpty ? " " : line.text).foregroundStyle(line.kind == .same ? Color.secondary : Color.primary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .font(AppFont.codeMeta)
                    .padding(.horizontal, AppSpacing.md).padding(.vertical, 1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(line.kind == .same ? Color.clear : color(line.kind).opacity(0.14))
                }
            }
            .textSelection(.enabled)
        }
        .frame(maxHeight: 280)
        .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: AppRadius.control))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.control).stroke(.separator))
    }

    private func color(_ kind: PlanDiffLine.Kind) -> Color {
        kind == .added ? theme.good : (kind == .removed ? theme.bad : Color.secondary)
    }
}

/// The plan as one collapsed row (version, age, reading time); the full text, other versions and the line diff open from it.
private struct PlanCard: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let readOnly: Bool
    @State private var version: Int?
    @State private var diffBase: Int?
    @State private var starting = false
    @State private var showFull = SnapshotFixture.openAll

    private var shown: WorkPlan? {
        if let version, let p = controller.plan(version: version) { return p }
        return detail.plan ?? detail.proposed
    }

    private var versions: [WorkPlan] {
        controller.plans.isEmpty ? [detail.plan, detail.proposed].compactMap { $0 } : controller.plans
    }

    var body: some View {
        OverviewCard {
            if let plan = shown {
                DisclosureGroup(isExpanded: $showFull) {
                    VStack(alignment: .leading, spacing: AppSpacing.lg) {
                        if let proposed = detail.proposed, proposed.version != plan.version {
                            HStack {
                                TonePill(text: "change proposed", tone: .wait)
                                Text("Waiting for your approval above.").font(AppFont.meta).foregroundStyle(.secondary)
                                Spacer()
                                Button("Show it") { version = proposed.version }.controlSize(.small)
                            }
                        }
                        if !plan.changeNote.isEmpty {
                            Text("Latest change: " + plan.changeNote).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                        }
                        controls
                        if let base = diffBase, let old = controller.plan(version: base), base != plan.version {
                            let diff = PlanDiff.diff(old: old.body, new: plan.body)
                            Text("Against version \(base): \(PlanDiff.summary(diff))").font(AppFont.meta).foregroundStyle(.secondary)
                            DiffText(lines: diff)
                        } else {
                            MarkdownText(text: plan.body).textSelection(.enabled)
                        }
                    }
                    .padding(.top, AppSpacing.lg)
                } label: {
                    HStack(spacing: AppSpacing.md) {
                        Text("Plan").font(AppFont.section)
                        Text("Version \(plan.version)").font(AppFont.meta).foregroundStyle(.secondary)
                        if plan.isProposed { TonePill(text: "proposed", tone: .wait) }
                        if let proposed = detail.proposed, proposed.version != plan.version { TonePill(text: "change proposed", tone: .wait) }
                        if !plan.createdAt.isEmpty { Text(RelativeTime.text(plan.createdAt)).font(AppFont.meta).foregroundStyle(.secondary) }
                        Text(PlanSummary(body: plan.body).lengthLine).font(AppFont.meta).foregroundStyle(.tertiary)
                        Spacer(minLength: 0)
                    }
                    .contentShape(Rectangle())
                    .onTapGesture { showFull.toggle() }
                }
                .padding(AppSpacing.xl)
            } else {
                HStack(spacing: AppSpacing.md) {
                    Text("Plan").font(AppFont.section)
                    Text("The planner has not written a plan yet. It appears here as it takes shape.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    @ViewBuilder
    private var controls: some View {
        if versions.count > 1 {
            HStack(spacing: AppSpacing.md) {
                Menu {
                    ForEach(versions.reversed()) { p in
                        Button("Version \(p.version)" + (p.state == "current" ? "" : " · " + p.state)) { version = p.version; if diffBase == p.version { diffBase = nil } }
                    }
                } label: { Text("Version \(shown?.version ?? 0)") }
                    .menuStyle(.borderlessButton).fixedSize()
                    .help("Show another version")
                Menu {
                    Button("No comparison") { diffBase = nil }
                    Divider()
                    ForEach(versions.reversed().filter { $0.version != shown?.version }) { p in
                        Button("Compare with version \(p.version)") { diffBase = p.version }
                    }
                } label: { Text(diffBase.map { "Compared with version \($0)" } ?? "Compare versions") }
                    .menuStyle(.borderlessButton).fixedSize()
                    .help("Show what changed against an earlier version")
                Spacer()
            }
            .font(AppFont.meta)
        }
    }
}

// MARK: - Activity

/// What happened, newest first, in plain sentences, narrowed by kind. Decisions the planner made alone are hidden unless asked for.
private struct FeedCard: View {
    @ObservedObject var controller: WorkController
    @State private var filters = WorkFeedFilter.all
    @State private var showQuiet = SnapshotFixture.openAll
    @State private var limit = 40

    var body: some View {
        let rows = WorkFeedView.visible(controller.feed.entries, filters: filters, showQuiet: showQuiet)
        WorkSection(title: "Activity", trailing: { filterMenu }) {
            VStack(alignment: .leading, spacing: 0) {
                if !controller.loaded {
                    ProgressView().frame(maxWidth: .infinity).padding(AppSpacing.xl)
                } else if controller.feed.entries.isEmpty {
                    Text("Nothing yet. Findings, questions and plan versions appear here as the planner looks into your commission.")
                        .font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                } else if rows.isEmpty {
                    Text("Nothing matches the filters.").font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                } else {
                    // Relative times tick over without any change from the daemon.
                    TimelineView(.periodic(from: .now, by: 30)) { context in
                        LazyVStack(alignment: .leading, spacing: 0) {
                            ForEach(Array(rows.prefix(limit).enumerated()), id: \.element.id) { i, e in
                                if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                                FeedRow(entry: e, now: context.date, ledger: controller.feed.entries)
                            }
                        }
                    }
                    if rows.count > limit {
                        Button("Show \(min(40, rows.count - limit)) more") { limit += 40 }
                            .buttonStyle(.borderless).padding(AppSpacing.xl)
                    }
                }
            }
        }
    }

    private var filterMenu: some View {
        Menu {
            ForEach(WorkFeedFilter.allCases, id: \.self) { f in
                Toggle(f.label, isOn: Binding(
                    get: { filters.contains(f) },
                    set: { on in if on { filters.insert(f) } else { filters.remove(f) } }))
            }
            Divider()
            Toggle("Decisions the planner made alone", isOn: $showQuiet)
        } label: {
            Label(filters.count == WorkFeedFilter.allCases.count && !showQuiet ? "All" : "Filtered", systemImage: "line.3.horizontal.decrease.circle")
        }
        .menuStyle(.borderlessButton).fixedSize()
        .font(AppFont.meta)
    }
}

private struct FeedRow: View {
    let entry: WorkEntry
    let now: Date
    let ledger: [WorkEntry]
    @State private var expanded = SnapshotFixture.openAll

    var body: some View {
        let row = ActivityText.row(entry, entries: ledger)
        HStack(alignment: .top, spacing: AppSpacing.lg) {
            Image(systemName: row.symbol).foregroundStyle(.secondary).frame(width: 18)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                    Text(row.headline).font(AppFont.body).fontWeight(row.quiet ? .regular : .medium)
                        .foregroundStyle(row.quiet ? Color.secondary : Color.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    if !row.chip.isEmpty { TonePill(text: row.chip, tone: .quiet) }
                    if !row.state.isEmpty { TonePill(text: row.state, tone: row.state == "Answered" ? .good : .wait) }
                }
                if !row.detail.isEmpty {
                    Text(row.detail).font(AppFont.meta).foregroundStyle(.secondary)
                        .lineLimit(expanded ? nil : 3).fixedSize(horizontal: false, vertical: true)
                        .onTapGesture { expanded.toggle() }
                }
            }
            Spacer(minLength: 0)
            Text(SessionOrder.date(entry.at).map { RelativeTime.text(from: $0, now: now) } ?? "")
                .font(AppFont.meta).foregroundStyle(.tertiary).fixedSize()
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
        .textSelection(.enabled)
    }
}
