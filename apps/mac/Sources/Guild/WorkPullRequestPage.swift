import AgentKit
import SwiftUI

/// The commission's pull request: what GitHub shows of it, and what the owner may do next (Mend, ready for review, merge).
struct WorkPullRequestPage: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    @State private var confirmReady = false
    @State private var confirmMerge = false
    @State private var mending = false
    @State private var busy = false

    var body: some View {
        if let pr = controller.pullRequest {
            VStack(alignment: .leading, spacing: AppSpacing.section) {
                summary(pr)
                description(pr)
                actions(pr)
                mendRuns(pr)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        } else {
            // Before the daemon has answered, or when it cannot: the link the ledger recorded.
            DeliverableCard(controller: controller, detail: detail)
        }
    }

    // MARK: Summary

    private func summary(_ pr: PullRequestPage) -> some View {
        WorkSection(title: "Pull request", trailing: { refreshControls }) {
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
        WorkSection(title: "Description") {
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
    }

    // MARK: Actions

    @ViewBuilder
    private func actions(_ pr: PullRequestPage) -> some View {
        if pr.canMarkReady || pr.canMerge || pr.merge != nil {
            WorkSection(title: "Next step") {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    if pr.canMarkReady { readyRow(pr) }
                    if pr.canMerge { mergeRow(pr) }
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
                    if pr.readyWarning == nil { run { await model.markPullRequestReady(controller.workID) } } else { confirmReady = true }
                }
                .disabled(busy)
                if busy { ProgressView().controlSize(.small) }
            }
        }
        .confirmationDialog(pr.readyWarning ?? "", isPresented: $confirmReady, titleVisibility: .visible) {
            Button("Mark ready anyway") { run { await model.markPullRequestReady(controller.workID) } }
            Button("Cancel", role: .cancel) {}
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
            Button("Merge") { run { await model.mergePullRequest(controller.workID) } }
            Button("Cancel", role: .cancel) {}
        }
    }

    private func waitingRow(_ merge: PullRequestMerge) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.lg) {
            Label(merge.line, systemImage: "hourglass").font(AppFont.body)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            Button("Cancel merge") { run { await model.cancelPullRequestMerge(controller.workID) } }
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
        WorkSection(title: "Mend", trailing: {
            Button("Mend…") { mending = true }
                .disabled(!pr.canMend)
                .help(pr.mendBlockedText ?? "An agent fixes failing checks or review comments on the pull request's branch")
        }) {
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
        .sheet(isPresented: $mending) {
            MendRunSheet(workID: controller.workID, pr: pr) { mending = false }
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
    let pr: PullRequestPage
    let close: () -> Void
    @State private var models: [JSON] = []
    @State private var modelID = ""
    @State private var fix: MendFix
    @State private var note = ""
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""

    init(workID: String, pr: PullRequestPage, close: @escaping () -> Void) {
        self.workID = workID
        self.pr = pr
        self.close = close
        _fix = State(initialValue: MendStatus.defaultFix(ci: pr.ci, review: pr.json.str("review")))
    }

    private var chosenModel: JSON? { models.first { $0.str("id") == modelID } }
    private var modelTitle: String { chosenModel.map { ModelChoice.label($0) } ?? (modelID.isEmpty ? "Default" : modelID) }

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
            Menu {
                Picker("Model", selection: $modelID) {
                    Text("Default").tag("")
                    if !modelID.isEmpty && chosenModel == nil { Text(modelID).tag(modelID) }
                    ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                        Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                    }
                }
                .pickerStyle(.inline)
            } label: { Text("Model: \(modelTitle)").lineLimit(1) }
                .menuStyle(.button).controlSize(.small)
                .help("Model for mending the pull request")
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
        .task { models = (try? await model.getJSON("/v1/models").list("models")) ?? [] }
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
        switch await model.startMend(workID: workID, model: modelID, fix: fix, note: note, confirmBudget: confirmBudget) {
        case .started:
            model.toast = "Mending PR #\(pr.number). It is in the work list."
            close()
        case .budgetWarning(let text): budgetWarning = text
        case .failed(let text): error = text
        }
    }
}
