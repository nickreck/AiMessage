import AgentKit
import AppKit
import SwiftUI

// MARK: - Decision cards

/// One thing waiting on you, drawn by what it is: a budget approval, the circles question, a plan approval or a question.
/// Shared by the request page, Home and Needs you.
struct DecisionCard: View {
    @ObservedObject var controller: WorkController
    let entry: WorkEntry

    var body: some View {
        if entry.isBudgetRequest {
            BudgetCard(controller: controller, entry: entry)
        } else if entry.isErrandRequest {
            ErrandCard(controller: controller, entry: entry)
        } else if entry.isLoopGuard {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                OwnerQuestionCard(workID: controller.workID, entry: entry)
                Text("To redirect, type the new direction under \u{201C}Something else\u{201D}. The master receives it as your instruction.")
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
            Text(revision ? "The current plan stays in force until you approve this. The master described the change as \(target?.changeClass.isEmpty == false ? target!.changeClass : "a revision"), but check the differences yourself."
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
                TextField("What should change? The master reads this.", text: $reason, axis: .vertical)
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

/// The master wants to start an errand (one agent, working at once) for side work: what it would do and
/// why, with Start errand or Don't start (with an optional reason the master reads). Nothing starts until you approve.
struct ErrandCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let entry: WorkEntry
    @State private var declining = false
    @State private var reason = ""
    @State private var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "figure.walk").foregroundStyle(theme.wait)
                Text("Start an errand?").fontWeight(.semibold)
                Spacer()
            }
            Text("The master found side work that is not part of this commission. An errand is one agent that works on it straight away, on its own. Nothing starts until you say so.")
                .font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            if !entry.errandTitle.isEmpty { Text(entry.errandTitle).fontWeight(.medium) }
            if !entry.errandReason.isEmpty {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Text("Why").font(AppFont.meta).foregroundStyle(.secondary)
                    Text(entry.errandReason).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
            }
            DisclosureGroup("What the errand is asked to do") {
                Text(entry.errandPrompt).font(AppFont.body).fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading).padding(.top, AppSpacing.sm)
            }
            .font(AppFont.meta)
            if declining {
                TextField("Why not? The master reads this (optional).", text: $reason, axis: .vertical)
                    .textFieldStyle(.roundedBorder).lineLimit(2...5)
            }
            HStack {
                Spacer()
                if declining {
                    Button("Cancel") { declining = false; reason = "" }
                    Button("Don\u{2019}t start it") { decide(false) }.buttonStyle(.borderedProminent).tint(theme.bad)
                } else {
                    Button("Don\u{2019}t start\u{2026}") { declining = true }
                    Button("Start errand") { decide(true) }.buttonStyle(.borderedProminent)
                }
            }
            .disabled(busy)
        }
        .padding(AppSpacing.xl)
        .background(theme.wait.opacity(0.12), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
    }

    private func decide(_ approve: Bool) {
        busy = true
        Task {
            _ = await model.decideErrand(controller.workID, entry: entry.id, approve: approve, reason: reason)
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
