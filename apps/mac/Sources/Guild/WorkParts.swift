import AgentKit
import AppKit
import SwiftUI

// MARK: - Shared parts

/// A titled group: a section heading, then a card.
struct WorkSection<Content: View, Trailing: View>: View {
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
    init(title: String, @ViewBuilder content: () -> Content) {
        self.init(title: title, trailing: { EmptyView() }, content: content)
    }
}

struct ErrorCard: View {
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

struct ReadOnlyBanner: View {
    let work: WorkItem

    private var text: String {
        switch WorkPhase(rawValue: work.phase) {
        case .cancelled: return "This commission was cancelled. You can read it, but not change it."
        case .merged: return "This commission is finished: its pull request was merged. You can read it, but not change it."
        case .notMerged: return "This commission is closed: its pull request was closed without being merged. You can read it, but not change it."
        default: return "This commission is closed. You can read it, but not change it."
        }
    }

    var body: some View {
        Label(text, systemImage: "lock")
            .font(AppFont.body).foregroundStyle(.secondary)
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overviewCardBackground()
    }
}

/// The stages as a row of dots joined by a line: done, the one it is in, and what is left.
struct PhaseStepper: View {
    let model: WorkStepper
    @Environment(\.appTheme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            if model.cancelled {
                Label("Cancelled", systemImage: "xmark.octagon.fill").font(AppFont.label).foregroundStyle(theme.bad)
            }
            if model.notMerged {
                Label("Closed, not merged", systemImage: "xmark.circle.fill").font(AppFont.label).foregroundStyle(theme.wait)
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
            .opacity(model.cancelled || model.notMerged ? 0.4 : 1)
            if model.paused {
                Label("Paused. The master and builder get nothing new until you resume.", systemImage: "pause.circle.fill")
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
struct AgentRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let session: Session
    /// The commission is finished or cancelled, so its planner's model can no longer change.
    var readOnly = false

    private var role: String { WorkRole.agentName(session.role) }
    /// The agent's step count, shown while the session is open.
    private var progress: AgentProgress? { session.closed ? nil : session.progress }

    var body: some View {
        HStack(spacing: AppSpacing.lg) {
            StatusDot(status: session.status)
            VStack(alignment: .leading, spacing: 1) {
                Text("\(role): \(ModelNames.friendly(session.model))").fontWeight(.medium)
                Text(progress?.words ?? WorkRole.agentStatusWords(role: session.role, status: session.status))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                if let progress {
                    ProgressView(value: progress.fraction).tint(theme.accent).controlSize(.small)
                        .accessibilityLabel("Progress")
                        .accessibilityValue("\(Int((progress.fraction * 100).rounded())) percent")
                }
            }
            Spacer(minLength: 0)
            if let cost = model.stats[session.id]?.costUSD {
                Text(Fmt.dollars(cost)).font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
            }
            if session.role == "manager" && !readOnly && !session.closed {
                Button("Change model") { model.present(.changeModel(session.id)) }
                    .buttonStyle(KeyButtonStyle(key: ""))
            }
            Button("Open session") { model.openSession(session.id) }
                .buttonStyle(KeyButtonStyle(key: ""))
        }
        .font(AppFont.body)
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
    }
}

/// The agent rows of the sessions `ids` names, in that order, one under the other. A session the app cannot read is skipped, since there is no row to draw.
struct AgentRows: View {
    @EnvironmentObject var model: AppModel
    let ids: [String]
    let detail: WorkDetail

    var body: some View {
        let rows = Dictionary(detail.sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let sessions = ids.compactMap { id in rows[id].flatMap { model.session(id) ?? Session($0.json) } }
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(sessions.enumerated()), id: \.element.id) { i, session in
                if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                AgentRow(session: session, readOnly: detail.work.isReadOnly)
            }
        }
    }
}

// MARK: - Spend and deliverable

/// What the request has cost, "$x of $budget" with a bar, and how it divides between planner and builder.
struct SpendCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let summary: RequestSummary

    var body: some View {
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
                                                   estLowMicros: board.estLowMicros, estHighMicros: board.estHighMicros,
                                                   estLikelyMicros: board.estLikelyMicros, timeText: board.timeText)
                    if !line.isEmpty { Text(line).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
                } else if detail.work.phase == "planning", let estimate = detail.planningEstimate {
                    Text(estimate.text).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if let split = WorkCostSplit.split(detail.sessions.map { ($0.role, model.stats[$0.id]?.costUSD) }) {
                    Text(WorkCostSplit.text(split, hasWorker: detail.sessions.contains { $0.role == "worker" }))
                        .font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                        .help("What the master and the builder have each cost at list prices")
                }
            }
            .padding(AppSpacing.xl)
        }
    }
}

/// The pull request or requests the builder opened, once they are known.
struct DeliverableCard: View {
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
        WorkSection(title: "Deliverables") {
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
                        Text(WorkPhase(rawValue: detail.work.phase)?.masterFinished == true ? "No link was recorded for this commission."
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
