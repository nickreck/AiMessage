import AgentKit
import AppKit
import SwiftUI

/// A work item's page, laid out like the session overview: one readable column of cards. What needs
/// you comes first, then where the work stands, the plan, the live ledger and the agents.
struct WorkView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    @Environment(\.appTheme) private var theme

    @State private var level = 3
    @State private var draft = ""
    @State private var sending = false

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
                    needsYou(detail)
                    waitingOnManager(detail)
                    stepper(detail)
                    autonomy(detail)
                    PlanCard(controller: controller, detail: detail, readOnly: readOnly)
                    composer(detail)
                    FeedCard(controller: controller)
                    agents(detail)
                    details(detail)
                } else if let error = controller.loadError {
                    ErrorCard(text: error) { Task { await controller.refresh() } }
                } else {
                    ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
                }
            }
            .padding(AppSpacing.wide)
            .frame(maxWidth: 760, alignment: .topLeading)
            .frame(maxWidth: .infinity, alignment: .top)
        }
        .task(id: controller.workID) {
            await model.loadWorkPolicy()
            await controller.refresh()
        }
        .onChange(of: controller.detail?.level) { _, new in if let new { level = new } }
        .onAppear { if let l = controller.detail?.level { level = l } }
    }

    // MARK: Header

    private func header(_ detail: WorkDetail) -> some View {
        let w = detail.work
        return HStack(alignment: .center, spacing: AppSpacing.xxl) {
            ZStack {
                RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(theme.accent.opacity(0.16))
                Image(systemName: "list.bullet.clipboard").font(.title2).foregroundStyle(theme.accent)
            }
            .frame(width: 56, height: 56)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text(w.title).font(.title2.bold()).lineLimit(2).textSelection(.enabled)
                HStack(spacing: AppSpacing.sm) {
                    TonePill(text: w.phaseWithPause, tone: w.isReadOnly ? .quiet : (w.paused ? .wait : .good))
                    if detail.needsYou > 0 && !w.isReadOnly { TonePill(text: "\(detail.needsYou) need you", tone: .bad) }
                }
                Text([w.repo, w.base].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.body).foregroundStyle(.secondary).lineLimit(1).textSelection(.enabled)
            }
            Spacer(minLength: 0)
            Menu {
                WorkMenu(work: w)
                if !w.managerSession.isEmpty {
                    Divider()
                    Button("Open Manager Chat") { model.openSession(w.managerSession) }
                }
            } label: { Text("More") }
                .menuStyle(.borderlessButton).fixedSize()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // MARK: Needs you

    @ViewBuilder
    private var notices: some View {
        ForEach(WorkNeeds.notices(controller.feed.entries, after: controller.dismissedNotice), id: \.id) { e in
            let violation = e.kind == "violation"
            let cause = WorkNeeds.noticeTitle(e)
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
                            Button("Open manager chat") { model.openSession(controller.detail?.work.managerSession ?? "") }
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

    /// The recent manager and worker rounds of a loop the guard stopped, and a pointer to the question that waits for you.
    @ViewBuilder
    private func loopRounds(_ e: WorkEntry) -> some View {
        let rounds = WorkSupervision.loopRounds(e)
        if WorkSupervision.isLoop(e) {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                if let n = WorkSupervision.loopRoundCount(e) {
                    Text("\(n) rounds in a row without the worker's branch changing").font(AppFont.meta).foregroundStyle(.secondary)
                }
                ForEach(Array(rounds.enumerated()), id: \.offset) { _, line in
                    Text(line).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(3)
                }
                if !readOnly, !WorkNeeds.items(controller.detail?.openItems ?? []).isEmpty {
                    Text("Your decision is asked for under Needs you.").font(AppFont.meta).fontWeight(.medium)
                }
            }
        }
    }

    /// Counters the orchestrator keeps, closed until asked for.
    @ViewBuilder
    private func details(_ detail: WorkDetail) -> some View {
        if let health = detail.health {
            DisclosureGroup("Details") {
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
    private func needsYou(_ detail: WorkDetail) -> some View {
        let items = readOnly ? [] : WorkNeeds.items(detail.openItems)
        if !items.isEmpty {
            WorkSection(title: "Needs you") {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    ForEach(items, id: \.id) { e in
                        if e.isBudgetRequest {
                            BudgetCard(controller: controller, entry: e)
                        } else if e.isLoopGuard {
                            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                                OwnerQuestionCard(workID: controller.workID, entry: e)
                                Text("To redirect, type the new direction under \u{201C}Something else\u{201D}. The manager receives it as your directive.")
                                    .font(AppFont.meta).foregroundStyle(.secondary)
                            }
                        } else if e.kind == "approval_request" {
                            ApprovalCard(controller: controller, entry: e)
                        } else {
                            OwnerQuestionCard(workID: controller.workID, entry: e)
                        }
                    }
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    /// The manager's closing report, once the work is done.
    @ViewBuilder
    private func finalReport(_ detail: WorkDetail) -> some View {
        if let report = WorkReport.final(controller.feed.entries, phase: detail.work.phase) {
            WorkSection(title: "Final report") {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    Label("The manager completed this work.", systemImage: "flag.checkered")
                        .font(AppFont.label).foregroundStyle(theme.good)
                    MarkdownText(text: report.body.isEmpty ? report.title : report.body).textSelection(.enabled)
                    Text("The worker's branch and pull request are left for you to review and merge.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    /// Worker questions the manager has not answered. They wait on the manager, so they are not part of Needs you.
    @ViewBuilder
    private func waitingOnManager(_ detail: WorkDetail) -> some View {
        if !readOnly && !detail.openConsults.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                Label("Worker is waiting on the manager", systemImage: "bubble.left.and.bubble.right").font(AppFont.label)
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

    // MARK: Stepper and autonomy

    private func stepper(_ detail: WorkDetail) -> some View {
        WorkSection(title: "Progress") {
            PhaseStepper(model: WorkStepper(phase: detail.work.phase, paused: detail.work.paused))
                .padding(AppSpacing.xl)
        }
    }

    private func autonomy(_ detail: WorkDetail) -> some View {
        WorkSection(title: "Autonomy") {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                AutonomySlider(level: $level, policy: model.policySet, enabled: !readOnly) { new in
                    Task {
                        // The change is sent as soon as it is made; if it fails, the slider goes back to what is stored.
                        if await !model.setAutonomy(controller.workID, level: new) { level = controller.detail?.level ?? level }
                    }
                }
                if !readOnly {
                    Text("A change applies at once. Questions already waiting stay open.").font(AppFont.note).foregroundStyle(.tertiary)
                }
            }
            .padding(AppSpacing.xl)
        }
    }

    // MARK: Message the manager

    private func composer(_ detail: WorkDetail) -> some View {
        WorkSection(title: "Message the manager") {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                NoteEditor(text: $draft, minHeight: 64)
                    .disabled(readOnly)
                HStack {
                    Text(readOnly ? "This work is read-only." : "It reads this at its next step. It answers in the feed or asks you a question.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                    Spacer()
                    if sending { ProgressView().controlSize(.small) }
                    Button("Send") { send() }
                        .buttonStyle(KeyButtonStyle(key: "", prominent: true))
                        .disabled(readOnly || sending || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .padding(AppSpacing.xl)
        }
    }

    private func send() {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        sending = true
        Task {
            if await model.messageManager(controller.workID, text: text) { draft = "" }
            sending = false
        }
    }

    // MARK: Agents

    private func agents(_ detail: WorkDetail) -> some View {
        WorkSection(title: "Agents", trailing: {
            Text("Spent " + detail.costLabel).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
        }) {
            VStack(alignment: .leading, spacing: 0) {
                if let line = detail.costCapLine {
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        Text(line).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                        ProgressView(value: WorkCostCap.fraction(percent: detail.capPercent))
                            .tint((detail.capPercent ?? 0) >= 100 ? theme.bad : ((detail.capPercent ?? 0) >= 80 ? theme.wait : theme.accent))
                            .controlSize(.small)
                    }
                    .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.md)
                    .help("What the work has cost against its cost cap, at list prices")
                    Divider()
                }
                if let split = WorkCostSplit.split(detail.sessions.map { ($0.role, model.stats[$0.id]?.costUSD) }) {
                    Text(WorkCostSplit.text(split, hasWorker: detail.sessions.contains { $0.role == "worker" }))
                        .font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.md)
                        .help("What the manager and the worker have each cost at list prices")
                    Divider()
                }
                if detail.sessions.isEmpty {
                    Text("No agent is running for this work.").font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                }
                ForEach(Array(detail.sessions.enumerated()), id: \.offset) { i, row in
                    if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                    if let s = model.session(row.id) ?? Session(row.json) { AgentRow(session: s, managerStatus: detail.work.managerStatus) }
                }
            }
        }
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
        Label(work.isCancelled ? "This work was cancelled. You can read it, but not change it."
                               : "This work is closed. You can read it, but not change it.",
              systemImage: "lock")
            .font(AppFont.body).foregroundStyle(.secondary)
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
    }
}

/// The phases as a row of dots joined by a line: done, the one it is in, and what is left.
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
                Label("Paused. Nothing is delivered to the manager until you resume.", systemImage: "pause.circle.fill")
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

private struct AgentRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let session: Session
    let managerStatus: String

    var body: some View {
        HStack(spacing: AppSpacing.lg) {
            StatusDot(status: session.status)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: AppSpacing.sm) {
                    Text(WorkRole.chip(session.role) ?? "Session").fontWeight(.medium)
                    Text(session.name).foregroundStyle(.secondary).lineLimit(1)
                }
                Text([StatusGlyph.words(session.status), session.model].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 0)
            if let cost = model.stats[session.id]?.costUSD {
                Text(Fmt.dollars(cost)).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
            }
            Button("Open chat") { model.openSession(session.id) }
                .buttonStyle(KeyButtonStyle(key: ""))
        }
        .font(AppFont.body)
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
    }
}

// MARK: - Needs you cards

/// An open question from the manager, drawn like an agent's question in chat, with a way to hand the choice back.
private struct OwnerQuestionCard: View {
    @EnvironmentObject var model: AppModel
    let workID: String
    let entry: WorkEntry
    @State private var typed = ""
    @State private var busy = false

    var body: some View {
        Group {
            if entry.questions.isEmpty {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    Label("A question", systemImage: "questionmark.bubble.fill").fontWeight(.semibold).foregroundStyle(senderBlue)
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
/// and Approve or Reject (with a reason).
private struct ApprovalCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let entry: WorkEntry
    @State private var showBody = false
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
                Text(revision ? "Approve a plan revision?" : "Approve the plan?").fontWeight(.semibold)
                TonePill(text: "v\(entry.version)", tone: .wait)
                Spacer()
            }
            Text(revision ? "The current plan stays in force until you approve this. The manager reported the change as \(target?.changeClass.isEmpty == false ? target!.changeClass : "a revision"), but check the diff yourself."
                          : "Approving hands the plan on. Until then nothing is built.")
                .font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            if let note = target?.changeNote, !note.isEmpty {
                Text(note).font(AppFont.body).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            if let target {
                if let baseline {
                    let diff = PlanDiff.diff(old: baseline.body, new: target.body)
                    DisclosureGroup(isExpanded: $showBody) {
                        DiffText(lines: diff)
                    } label: {
                        Text("Changes from v\(baseline.version): \(PlanDiff.summary(diff))").font(AppFont.meta)
                    }
                } else {
                    DisclosureGroup("Plan v\(target.version)", isExpanded: $showBody) {
                        MarkdownText(text: target.body).textSelection(.enabled).padding(.top, AppSpacing.sm)
                    }
                    .font(AppFont.meta)
                }
            } else {
                Text("Loading the plan…").font(AppFont.meta).foregroundStyle(.secondary)
            }
            if rejecting {
                TextField("Why not? The manager reads this.", text: $reason, axis: .vertical)
                    .textFieldStyle(.roundedBorder).lineLimit(2...5)
            }
            HStack {
                Spacer()
                if rejecting {
                    Button("Cancel") { rejecting = false; reason = "" }
                    Button("Send rejection") { act { await model.rejectPlan(controller.workID, version: entry.version, reason: reason) } }
                        .buttonStyle(.borderedProminent).tint(theme.bad)
                } else {
                    Button("Reject…") { rejecting = true }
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

/// The worker was not started because the monthly budget warning is active: approve to start it, or reject to pause the work.
private struct BudgetCard: View {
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
                Text(entry.isCostCapRequest ? "Raise the cost cap?" : "Start the worker over budget?").fontWeight(.semibold)
                TonePill(text: "plan v\(entry.version)", tone: .wait)
                Spacer()
            }
            Text(entry.budgetWarning).font(AppFont.body).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            if let cap = WorkSupervision.capText(entry) {
                Text(cap).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
            }
            if entry.isCostCapRequest {
                HStack {
                    Text("Raise cap to $")
                    TextField("", text: $raise, prompt: Text(capUSD.map { WorkCostCap.raiseText(WorkCostCap.suggestedRaise(cap: $0)) } ?? "50% more"))
                        .frame(width: 90).multilineTextAlignment(.trailing).textFieldStyle(.roundedBorder)
                    if case .invalid(let why) = raiseResult { Text(why).font(AppFont.meta).foregroundStyle(theme.bad) }
                    Spacer()
                }
                Text("Approving raises the cap and resumes the work; empty raises it by half. Rejecting keeps the work paused: resume it, raise the cap from the work menu, or cancel.")
                    .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } else {
                Text("Approving starts the worker. Rejecting pauses the work.").font(AppFont.meta).foregroundStyle(.secondary)
            }
            HStack {
                Spacer()
                Button("Reject") { act { await model.rejectPlan(controller.workID, version: entry.version, reason: entry.isCostCapRequest ? "Cost cap not raised" : "Over budget") } }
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

/// The plan as the manager wrote it, any version of it, and a line diff between two versions.
private struct PlanCard: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let readOnly: Bool
    @State private var version: Int?
    @State private var diffBase: Int?
    @State private var starting = false

    private var shown: WorkPlan? {
        if let version, let p = controller.plan(version: version) { return p }
        return detail.plan ?? detail.proposed
    }

    private var versions: [WorkPlan] {
        controller.plans.isEmpty ? [detail.plan, detail.proposed].compactMap { $0 } : controller.plans
    }

    var body: some View {
        WorkSection(title: "Plan", trailing: { controls }) {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                if let proposed = detail.proposed, proposed.version != shown?.version {
                    HStack {
                        TonePill(text: "v\(proposed.version) proposed", tone: .wait)
                        Text("Waiting for your approval above.").font(AppFont.meta).foregroundStyle(.secondary)
                        Spacer()
                        Button("Show it") { version = proposed.version }.controlSize(.small)
                    }
                }
                if let plan = shown {
                    HStack(spacing: AppSpacing.sm) {
                        Text("Version \(plan.version)").font(AppFont.label)
                        TonePill(text: plan.state.isEmpty ? "current" : plan.state, tone: plan.isProposed ? .wait : (plan.state == "current" ? .good : .quiet))
                        if !plan.createdAt.isEmpty { Text(RelativeTime.text(plan.createdAt)).font(AppFont.meta).foregroundStyle(.secondary) }
                    }
                    if !plan.changeNote.isEmpty {
                        Text(plan.changeNote).font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                    if let base = diffBase, let old = controller.plan(version: base), base != plan.version {
                        let diff = PlanDiff.diff(old: old.body, new: plan.body)
                        Text("Against version \(base): \(PlanDiff.summary(diff))").font(AppFont.meta).foregroundStyle(.secondary)
                        DiffText(lines: diff)
                    } else {
                        MarkdownText(text: plan.body).textSelection(.enabled)
                    }
                } else {
                    Text("The manager has not written a plan yet. It will appear here as it takes shape.")
                        .font(AppFont.body).foregroundStyle(.secondary)
                }
                if detail.plan != nil && detail.work.canStartSeparateSession {
                    HStack {
                        Spacer()
                        if starting { ProgressView().controlSize(.small) }
                        Button("Start a separate session from this plan") {
                            starting = true
                            Task { await model.handoffSession(controller.workID); starting = false }
                        }
                        .buttonStyle(.borderless).foregroundStyle(.secondary).font(AppFont.meta)
                        .disabled(starting)
                        .help("Opens an ordinary session whose first message is this plan, apart from the worker. The worker starts by itself when the plan is handed off.")
                    }
                }
            }
            .padding(AppSpacing.xl)
        }
    }

    @ViewBuilder
    private var controls: some View {
        if versions.count > 1 {
            HStack(spacing: AppSpacing.md) {
                Menu {
                    ForEach(versions.reversed()) { p in
                        Button("v\(p.version) · \(p.state)") { version = p.version; if diffBase == p.version { diffBase = nil } }
                    }
                } label: { Text("v\(shown?.version ?? 0)") }
                    .menuStyle(.borderlessButton).fixedSize()
                    .help("Show another version")
                Menu {
                    Button("No diff") { diffBase = nil }
                    Divider()
                    ForEach(versions.reversed().filter { $0.version != shown?.version }) { p in
                        Button("Diff with version \(p.version)") { diffBase = p.version }
                    }
                } label: { Text(diffBase.map { "Diff with v\($0)" } ?? "Diff") }
                    .menuStyle(.borderlessButton).fixedSize()
                    .help("Show what changed against an earlier version")
            }
            .font(AppFont.meta)
        }
    }
}

// MARK: - Activity

/// The ledger, newest first, narrowed by kind. Quiet decisions (logged, not reported) are hidden unless asked for.
private struct FeedCard: View {
    @ObservedObject var controller: WorkController
    @State private var filters = WorkFeedFilter.all
    @State private var showQuiet = false
    @State private var limit = 40

    var body: some View {
        let rows = WorkFeedView.visible(controller.feed.entries, filters: filters, showQuiet: showQuiet)
        WorkSection(title: "Activity", trailing: { filterMenu }) {
            VStack(alignment: .leading, spacing: 0) {
                if !controller.loaded {
                    ProgressView().frame(maxWidth: .infinity).padding(AppSpacing.xl)
                } else if controller.feed.entries.isEmpty {
                    Text("Nothing yet. Checkpoints, questions and plan versions appear here as the manager investigates.")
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
            Toggle("Decisions made alone", isOn: $showQuiet)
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
    @State private var expanded = false

    var body: some View {
        let row = WorkFeedView.row(entry, entries: ledger)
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
