import AgentKit
import SwiftUI

/// What the commission delivered: its pull requests, one block per project and headed by the projects when there
/// are several, or the links the ledger recorded until the daemon has read them.
struct WorkDeliverablesSection: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail

    var body: some View {
        if controller.pullRequests.isEmpty {
            // Before the daemon has answered, or when it cannot: the link the ledger recorded.
            DeliverableCard(controller: controller, detail: detail)
        } else {
            VStack(alignment: .leading, spacing: AppSpacing.section) {
                if controller.pullRequests.count > 1 {
                    Text("Deliverables").font(AppFont.section)
                    Text("Projects: " + ProjectNames.joined(controller.pullRequests.map(\.project), titles: model.projectTitles))
                        .font(AppFont.body).foregroundStyle(.secondary)
                }
                ForEach(controller.pullRequests, id: \.project) { pr in
                    WorkProjectPullRequest(controller: controller, pr: pr, several: controller.pullRequests.count > 1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// One project's pull request: what GitHub shows of it, and what the owner may do next (Mend, ready for review, merge).
private struct WorkProjectPullRequest: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let pr: PullRequestPage
    /// Whether the commission has more than one pull request, so each section names its project.
    let several: Bool
    @State private var confirmReady = false
    @State private var confirmMerge = false
    @State private var mending = false
    @State private var busy = false
    @State private var descriptionOpen = SnapshotFixture.openAll
    @State private var mendOpen = SnapshotFixture.openAll

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.section) {
            summary(pr)
            actions(pr)
            description(pr)
            mendRuns(pr)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var projectSuffix: String { several ? " · " + model.projectTitle(pr.project) : "" }

    // MARK: Summary

    private func summary(_ pr: PullRequestPage) -> some View {
        WorkSection(title: several ? "Pull request" + projectSuffix : "Deliverables", trailing: { refreshControls }) {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                PRRow(pr: pr.json, detailed: true)
                if let note = pr.refreshNote {
                    Text(note).font(AppFont.meta).foregroundStyle(.secondary).help(pr.readError)
                }
                ErrorLine(text: controller.pullRequestError)
            }
            .padding(AppSpacing.xl)
        }
    }

    private var refreshControls: some View {
        HStack(spacing: AppSpacing.sm) {
            if controller.refreshingPullRequest { ProgressView().controlSize(.small) }
            Button { Task { await controller.refreshPullRequest(force: true) } } label: {
                Label("Refresh", systemImage: "arrow.clockwise").font(AppFont.meta)
            }
            .buttonStyle(.borderless)
            .disabled(controller.refreshingPullRequest)
            .help("Read the pull request from GitHub now")
        }
    }

    private func description(_ pr: PullRequestPage) -> some View {
        DisclosureGroup(isExpanded: $descriptionOpen) {
            OverviewCard {
                Group {
                    if pr.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text("The pull request has no description.").foregroundStyle(.secondary)
                    } else {
                        FencedMarkdownText(text: pr.body)
                    }
                }
                .font(AppFont.body)
                .textSelection(.enabled)
                .padding(AppSpacing.xl)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.top, AppSpacing.sm)
        } label: {
            Text("Description" + projectSuffix).font(AppFont.section)
        }
    }

    // MARK: Actions

    @ViewBuilder
    private func actions(_ pr: PullRequestPage) -> some View {
        if pr.canMarkReady || pr.canMerge || pr.merge != nil || pr.tweakBlockedText != nil {
            WorkSection(title: "Next step" + projectSuffix) {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    if pr.canMarkReady { readyRow(pr) }
                    if pr.canMerge { mergeRow(pr) }
                    if let reason = pr.tweakBlockedText { blockedMergeRow(reason) }
                    if let merge = pr.merge { waitingRow(merge) }
                }
                .padding(AppSpacing.xl)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private func readyRow(_ pr: PullRequestPage) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text("It is still a draft. Mark it ready for review when you are happy with it.")
                .font(AppFont.body).foregroundStyle(.secondary)
            HStack {
                Button("Mark ready for review") {
                    if pr.readyWarning == nil { run { await model.markPullRequestReady(controller.workID, project: pr.project) } } else { confirmReady = true }
                }
                .disabled(busy)
                if busy { ProgressView().controlSize(.small) }
            }
        }
        .confirmationDialog(pr.readyWarning ?? "", isPresented: $confirmReady, titleVisibility: .visible) {
            Button("Mark ready anyway") { run { await model.markPullRequestReady(controller.workID, project: pr.project) } }
            Button("Cancel", role: .cancel) {}
        }
    }

    private func blockedMergeRow(_ reason: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.lg) {
            Text(reason).font(AppFont.body).foregroundStyle(.secondary)
            Spacer(minLength: 0)
            Button("Merge", action: {})
                .disabled(true)
                .help(reason)
        }
    }

    private func mergeRow(_ pr: PullRequestPage) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text("It is in review. Merging closes this commission.").font(AppFont.body).foregroundStyle(.secondary)
            Button("Merge") { confirmMerge = true }
                .disabled(busy)
        }
        .confirmationDialog("Merge pull request #\(pr.number)? Guild merges it as soon as GitHub allows.",
                            isPresented: $confirmMerge, titleVisibility: .visible) {
            Button("Merge") { run { await model.mergePullRequest(controller.workID, project: pr.project) } }
            Button("Cancel", role: .cancel) {}
        }
    }

    private func waitingRow(_ merge: PullRequestMerge) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.lg) {
            Label(merge.line, systemImage: "hourglass").font(AppFont.body)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            Button("Cancel merge") { run { await model.cancelPullRequestMerge(controller.workID, project: pr.project) } }
                .disabled(busy)
        }
    }

    private func run(_ action: @escaping () async -> Bool) {
        busy = true
        Task {
            _ = await action()
            busy = false
        }
    }

    // MARK: Mend

    private func mendRuns(_ pr: PullRequestPage) -> some View {
        DisclosureGroup(isExpanded: $mendOpen) {
            OverviewCard {
                VStack(alignment: .leading, spacing: 0) {
                    if pr.mendRuns.isEmpty {
                        Text("No Mend run yet. It starts on its own when the checks fail, or you can start one.")
                            .font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                    }
                    ForEach(Array(pr.mendRuns.enumerated()), id: \.element.id) { i, run in
                        if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                        mendRunRow(run)
                    }
                }
            }
            .padding(.top, AppSpacing.sm)
        } label: {
            HStack(alignment: .firstTextBaseline) {
                Text("Mend" + projectSuffix).font(AppFont.section)
                Spacer()
                Button("Mend…") { mending = true }
                    .disabled(!pr.canMend)
                    .help(pr.mendBlockedText ?? "An agent fixes failing checks or review comments on the pull request's branch")
            }
        }
        .sheet(isPresented: $mending) {
            MendRunSheet(workID: controller.workID, project: pr.project, pr: pr) { mending = false }
        }
    }

    private func mendRunRow(_ run: PullRequestMendRun) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.lg) {
            VStack(alignment: .leading, spacing: 2) {
                Text(run.summary).font(AppFont.body)
                if !run.note.isEmpty { Text(run.note).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(2) }
            }
            Spacer(minLength: 0)
            if model.session(run.session) != nil {
                Button("Open") { model.openSession(run.session) }.buttonStyle(.borderless)
                    .help("Open the agent that ran it")
            }
        }
        .padding(AppSpacing.xl)
    }
}

/// Starts a Mend run on the commission's pull request: which agent model, what to fix, and a note for it.
private struct MendRunSheet: View {
    @EnvironmentObject var model: AppModel
    let workID: String
    let project: String
    let pr: PullRequestPage
    let close: () -> Void
    @StateObject private var catalog = ModelCatalog()
    @State private var modelID = ""
    @State private var fix: MendFix
    @State private var note = ""
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""

    init(workID: String, project: String, pr: PullRequestPage, close: @escaping () -> Void) {
        self.workID = workID
        self.project = project
        self.pr = pr
        self.close = close
        _fix = State(initialValue: MendStatus.defaultFix(ci: pr.ci, review: pr.json.str("review")))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Mend pull request #\(pr.number)").font(AppFont.title)
            Text("An agent fixes what you pick on the pull request's own branch, then reports back here.")
                .font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            Picker("Fix", selection: $fix) {
                ForEach(MendFix.allCases) { Text($0.label).tag($0) }
            }
            .pickerStyle(.segmented)
            .help("What the agent fixes")
            HStack {
                Text("Model").font(AppFont.body).foregroundStyle(.secondary)
                ModelMenu(modelID: $modelID, models: catalog.models, purpose: "mending the pull request")
                Spacer(minLength: 0)
            }
            ErrorLine(text: catalog.error)
            TextField("Anything it should know", text: $note, axis: .vertical)
                .lineLimit(1...4)
                .textFieldStyle(.roundedBorder)
            ErrorLine(text: error)
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Cancel", action: close).keyboardShortcut(.cancelAction)
                Button("Start") { Task { await start() } }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(busy)
            }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 440)
        .task { await catalog.load(from: model) }
        .sheet(isPresented: Binding(get: { !budgetWarning.isEmpty }, set: { if !$0 { budgetWarning = "" } })) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { budgetWarning = ""; Task { await start(confirmBudget: true) } },
                          onCancel: { budgetWarning = "" })
        }
    }

    private func start(confirmBudget: Bool = false) async {
        busy = true
        error = ""
        defer { busy = false }
        switch await model.startMend(workID: workID, project: project, model: modelID, fix: fix, note: note, confirmBudget: confirmBudget) {
        case .started:
            model.toast = "Mending PR #\(pr.number). It is in the work list."
            close()
        case .budgetWarning(let text): budgetWarning = text
        case .failed(let text): error = text
        }
    }
}
