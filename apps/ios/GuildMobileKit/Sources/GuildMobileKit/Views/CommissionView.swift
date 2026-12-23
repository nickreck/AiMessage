import AgentKit
import SwiftUI

/// A commission as one scrolling page, in the order of the Mac's overview.
struct CommissionView: View {
    @State private var model: CommissionModel
    @State private var note = ""
    @State private var changingBudget = false
    @State private var budgetText = ""
    @State private var confirmingCancel = false
    @State private var confirmingMerge = false
    @State private var confirmingReady = false
    @State private var mendFix = MendFix.both
    @State private var mendNote = ""
    @State private var mendModel = ""
    @State private var bugText = ""
    /// The piece being asked about skipping.
    @State private var skipping: CloudPiece?
    /// The agent being asked about restarting.
    @State private var restarting: CloudRestart?

    init(model: CommissionModel) { _model = State(initialValue: model) }

    var body: some View {
        List {
            if let work = model.work {
                ForEach(model.sections, id: \.self) { section in sectionView(section, work) }
            } else {
                ContentUnavailableView("Not shared", systemImage: "icloud.slash",
                                       description: Text("This commission is no longer shared with the repo."))
            }
            if let error = model.error {
                Section { Text(error).foregroundStyle(.red) }
            }
        }
        .navigationTitle(model.work?.title ?? "Commission")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) { PresenceFaces(viewers: model.viewers, me: model.me) }
            if !model.isReadOnly { ToolbarItem(placement: .primaryAction) { moreMenu } }
        }
        .alert("Change budget", isPresented: $changingBudget) {
            TextField("Dollars", text: $budgetText).keyboardType(.decimalPad)
            Button("Change") { Task { await model.changeBudget(text: budgetText) } }
            Button("Not now", role: .cancel) {}
        } message: {
            Text("The most this commission may spend, in dollars.")
        }
        .confirmationDialog("Cancel this commission?", isPresented: $confirmingCancel, titleVisibility: .visible) {
            Button("Cancel the commission", role: .destructive) { Task { await model.cancel() } }
            Button("Keep it", role: .cancel) {}
        } message: {
            Text("The master and builders stop. Nothing more is built.")
        }
        .confirmationDialog(model.readyWarning ?? "", isPresented: $confirmingReady, titleVisibility: .visible) {
            Button("Mark ready") { Task { await model.markReady() } }
            Button("Not now", role: .cancel) {}
        }
        .confirmationDialog(skipping.map { "Skip \u{201C}\($0.title)\u{201D}?" } ?? "", isPresented: Binding(
            get: { skipping != nil }, set: { if !$0 { skipping = nil } }), titleVisibility: .visible) {
            Button("Skip it", role: .destructive) {
                if let piece = skipping { Task { await model.skip(piece) } }
                skipping = nil
            }
            Button("Keep it", role: .cancel) { skipping = nil }
        } message: {
            Text(skipping.map(model.skipWarning) ?? "")
        }
        .confirmationDialog(restarting.map(model.restartQuestion) ?? "", isPresented: Binding(
            get: { restarting != nil }, set: { if !$0 { restarting = nil } }), titleVisibility: .visible) {
            Button(restarting.map(CommissionModel.restartTitle) ?? "Restart", role: .destructive) {
                if let restart = restarting { Task { await model.restart(restart) } }
                restarting = nil
            }
            Button("Not now", role: .cancel) { restarting = nil }
        } message: {
            Text(CommissionModel.restartWarning)
        }
        .confirmationDialog("Merge the pull request?", isPresented: $confirmingMerge, titleVisibility: .visible) {
            Button("Merge") { Task { await model.mergePullRequest() } }
            Button("Not now", role: .cancel) {}
        } message: {
            Text("It merges as soon as GitHub allows.")
        }
    }

    private var moreMenu: some View {
        Menu {
            Button(model.isPaused ? "Resume" : "Pause", systemImage: model.isPaused ? "play" : "pause") {
                Task { if model.isPaused { await model.resume() } else { await model.pause() } }
            }
            Button("Change budget", systemImage: "dollarsign.circle") {
                budgetText = ""
                changingBudget = true
            }
            Button(CommissionModel.restartTitle(.manager), systemImage: "arrow.clockwise") { restarting = .manager }
            Button("Cancel", systemImage: "xmark.circle", role: .destructive) { confirmingCancel = true }
            Button("Close", systemImage: "archivebox") { Task { await model.close() } }
        } label: {
            Label("More", systemImage: "ellipsis.circle")
        }
        .disabled(model.acting)
    }

    @ViewBuilder
    private func sectionView(_ section: CommissionSection, _ work: CloudWork) -> some View {
        switch section {
        case .sent:
            if let command = model.lastCommand { Section("You sent") { SentRow(command: command) } }
        case .decisions: decisions
        case .overlaps:
            Section("Overlapping work") {
                ForEach(work.overlaps, id: \.name) { overlap in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(overlap.name)
                        let files = model.overlapFiles(overlap)
                        if !files.isEmpty { Text(files.joined(separator: ", ")).font(.footnote).foregroundStyle(.secondary) }
                    }
                }
            }
        case .builderWaiting:
            Section("A builder is waiting on the master") {
                ForEach(work.consults) { Text($0.question) }
            }
        case .asked: Section("What you asked for") { Text(work.objective).textSelection(.enabled) }
        case .progress: progress(work)
        case .pieces:
            Section("Pieces") {
                ForEach(work.pieces) { piece in pieceRow(piece) }
            }
            .disabled(model.acting)
            .task { await model.loadOptions() }
        case .pullRequest: pullRequest(work)
        case .bugs: bugs(work)
        case .agents:
            Section("Agents") {
                ForEach(work.agents) { agent in
                    NavigationLink(value: Destination.errand(repo: model.repo, id: agent.sessionID)) {
                        Text(model.agentWords(agent))
                    }
                }
            }
        case .spend:
            Section("Spend") {
                Text(model.spendWords)
                if let share = model.spendShare { ProgressView(value: share) }
            }
        case .summary:
            if let report = work.finalReport {
                Section("Summary") { Text(PlainMarkdown.text(report.body)).textSelection(.enabled) }
            }
        case .involvement: involvement
        case .message:
            Section("Message the master") {
                TextField("What should the master know?", text: $note, axis: .vertical).lineLimit(1...5)
                    .onChange(of: note) { _, _ in model.noteTyping() }
                Button("Send") { Task { if await model.message(note) { note = "" } } }
                    .disabled(model.acting || note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        case .activity: ActivitySection(model: model)
        case .details:
            DisclosureGroup("Details") {
                ForEach(model.detailLines, id: \.label) { LabeledContent($0.label, value: $0.value) }
            }
        }
    }

    @ViewBuilder
    private var decisions: some View {
        Section("Waiting for you") {
            if let plan = model.planWaiting {
                ApprovalCard(model: model, title: plan.version > 1 ? "Approve a change to the plan?" : "Approve the plan?",
                             detail: plan.version > 1 ? "The current plan stays in force until you approve this."
                                                      : "Approving starts the work. Until then nothing is built.",
                             onApprove: { await model.approve(plan) },
                             onSendBack: { await model.reject(plan, reason: $0) })
            }
            if let budget = model.budgetWaiting {
                ApprovalCard(model: model, title: model.budgetWords ?? "",
                             detail: budget.capUSD > 0 ? "The budget is \(budget.capUSD.formatted(.currency(code: "USD"))). Approving lets the work go on." : "",
                             onApprove: { await model.approve(budget) },
                             onSendBack: { await model.reject(budget, reason: $0) })
            }
            ForEach(model.questions) { QuestionView(model: model, question: $0) }
        }
    }

    private func progress(_ work: CloudWork) -> some View {
        Section("Progress") {
            LabeledContent("Stage", value: WorkPhase.label(work.phase, closed: model.isReadOnly))
            if let stepper = model.stepper {
                ForEach(stepper.steps, id: \.label) { step in
                    Label(step.label, systemImage: step.state == .done ? "checkmark.circle.fill" : step.state == .current ? "circle.inset.filled" : "circle")
                }
            }
            if let words = model.piecesWords {
                ProgressView(value: model.progress) { Text(words).font(.footnote) }
            }
            if model.isPaused { Text("Paused. Resume it from More.").foregroundStyle(.orange) }
        }
    }

    private var involvement: some View {
        Section("How involved do you want to be?") { DialsView(model: model) }
    }
}

/// What happened, newest first, in the Mac's plain sentences, narrowed by kind.
private struct ActivitySection: View {
    @Bindable var model: CommissionModel

    var body: some View {
        Section {
            ForEach(model.activityLines) { line in
                VStack(alignment: .leading, spacing: 2) {
                    Label(line.row.headline, systemImage: line.row.symbol)
                        .foregroundStyle(line.row.quiet ? Color.secondary : Color.primary)
                    if !line.row.detail.isEmpty {
                        Text(line.row.detail).font(.footnote).foregroundStyle(.secondary).lineLimit(4)
                    }
                    if let at = line.at { Text(at, style: .relative).font(.caption).foregroundStyle(.secondary) }
                }
            }
            if model.moreActivity > 0 {
                Button("Show \(model.moreActivity) more") { model.showMoreActivity() }
            }
        } header: {
            HStack {
                Text("Activity")
                Spacer()
                Menu {
                    ForEach(WorkFeedFilter.allCases, id: \.self) { kind in
                        Toggle(kind.label, isOn: Binding(
                            get: { model.filters.contains(kind) },
                            set: { on in if on { model.filters.insert(kind) } else { model.filters.remove(kind) } }))
                    }
                    Divider()
                    Toggle("Decisions the master made alone", isOn: $model.showQuiet)
                } label: {
                    Label("Filter", systemImage: "line.3.horizontal.decrease.circle")
                }
            }
        }
    }
}

/// An approval waiting on the person: approve it or send it back with what should change.
private struct ApprovalCard: View {
    let model: CommissionModel
    let title: String
    let detail: String
    let onApprove: () async -> Void
    let onSendBack: (String) async -> Void
    @State private var rejecting = false
    @State private var reason = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.headline)
            if !detail.isEmpty { Text(detail).font(.callout).foregroundStyle(.secondary) }
            if rejecting {
                TextField("What should change? The master reads this.", text: $reason, axis: .vertical).lineLimit(2...5)
                    .onChange(of: reason) { _, _ in model.noteTyping() }
                HStack {
                    Button("Cancel") { rejecting = false }
                    Spacer()
                    Button("Send it back", role: .destructive) { Task { await onSendBack(reason) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                .buttonStyle(.bordered)
            } else {
                HStack {
                    Button("Send back") { rejecting = true }.buttonStyle(.bordered)
                    Spacer()
                    Button("Approve") { Task { await onApprove() } }.buttonStyle(.borderedProminent)
                }
            }
        }
        .padding(.vertical, 4)
        .disabled(model.acting)
    }
}

/// A question for the person: pick an option or write an answer for each of its parts, or leave
/// it to the master.
private struct QuestionView: View {
    let model: CommissionModel
    let question: OpenQuestion
    /// The answer to each part, keyed by its text.
    @State private var choices: [String: String] = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !question.context.isEmpty {
                Text(question.context).font(.callout).fixedSize(horizontal: false, vertical: true)
            }
            ForEach(question.parts, id: \.text) { part in
                VStack(alignment: .leading, spacing: 6) {
                    Text(part.text).font(.subheadline.weight(.semibold)).fixedSize(horizontal: false, vertical: true)
                    ForEach(part.options, id: \.self) { option in
                        Button { choices[part.text] = option } label: {
                            Label(option, systemImage: choices[part.text] == option ? "largecircle.fill.circle" : "circle")
                        }
                        .buttonStyle(.borderless)
                    }
                    TextField(part.options.isEmpty ? "Your answer" : "Something else",
                              text: Binding(get: { part.options.contains(choices[part.text] ?? "") ? "" : choices[part.text] ?? "" },
                                            set: { choices[part.text] = $0 }),
                              axis: .vertical)
                        .lineLimit(1...6)
                        .onChange(of: choices[part.text]) { _, _ in model.noteTyping() }
                }
            }
            HStack {
                Button("You decide") { Task { await model.leaveToMaster(question) } }.buttonStyle(.bordered)
                Spacer()
                Button("Send") { Task { await send() } }
                    .buttonStyle(.borderedProminent)
                    .disabled(!complete)
            }
        }
        .padding(.vertical, 4)
        .disabled(model.acting)
    }

    private var complete: Bool {
        question.parts.allSatisfy { !(choices[$0.text] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    private func send() async {
        if question.isFreeText {
            await model.answer(question, text: choices[question.parts[0].text] ?? "")
        } else {
            await model.answer(question, choices: choices)
        }
    }
}

/// "Change builder": the Mac's models for a piece, then the effort that model takes.
private struct PieceRouteMenu: View {
    let model: CommissionModel
    let piece: CloudPiece

    var body: some View {
        Menu("Change builder") {
            ForEach(model.options.models) { choice in
                let efforts = model.options.efforts(of: choice.id)
                if efforts.isEmpty {
                    Button(MachineOptionsModel.label(choice)) { Task { await model.route(piece, model: choice.id) } }
                } else {
                    Menu(MachineOptionsModel.label(choice)) {
                        ForEach(efforts, id: \.self) { effort in
                            Button(MachineOptionsModel.effortLabel(effort)) { Task { await model.route(piece, model: choice.id, effort: effort) } }
                        }
                    }
                }
            }
        }
    }
}

/// Markdown as styled text, with its line breaks kept.
enum PlainMarkdown {
    static func text(_ markdown: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        return (try? AttributedString(markdown: markdown, options: options)) ?? AttributedString(markdown)
    }
}

extension CommissionView {
    @ViewBuilder
    fileprivate func pullRequest(_ work: CloudWork) -> some View {
        Section("Pull request") {
            if let pr = work.pullRequest {
                if let url = URL(string: pr.url) { Link("Pull request #\(pr.number)", destination: url) }
                LabeledContent("State", value: pr.state.capitalized)
                if !pr.checks.isEmpty, pr.checks != "none" { LabeledContent("Checks", value: pr.checks.capitalized) }
            }
            if model.mergeWaiting { Text("Waiting to merge. Guild merges it as soon as GitHub allows.").foregroundStyle(.secondary) }
            if model.canMarkReady { Button("Ready for review") {
                    if model.readyWarning == nil { Task { await model.markReady() } } else { confirmingReady = true }
                } }
            if model.canMerge { Button("Merge") { confirmingMerge = true } }
            if model.mergeWaiting { Button("Cancel merge") { Task { await model.cancelMerge() } } }
            if model.canRetryPullRequest {
                Text("The pull request could not be opened.").foregroundStyle(.secondary)
                Button("Try again") { Task { await model.retryPullRequest() } }
            }
            if let blocked = model.mendBlockedText { Text(blocked).foregroundStyle(.secondary) }
            if model.canMend { mend }
        }
        .disabled(model.acting)
    }

    private func pieceRow(_ piece: CloudPiece) -> some View {
        let controls = model.controls(for: piece)
        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(piece.title)
                Spacer()
                Text(piece.state.replacingOccurrences(of: "_", with: " ")).foregroundStyle(.secondary)
            }
            if let engineerLine = model.pieceModel(piece) {
                Text(engineerLine).font(.footnote).foregroundStyle(.secondary)
            }
            if controls.canReroute { PieceRouteMenu(model: model, piece: piece) }
            HStack {
                if controls.canRetry { Button("Try again") { Task { await model.retry(piece) } } }
                if controls.canSkip { Button("Skip…") { skipping = piece } }
                if controls.canRestartBuilder {
                    Button(CommissionModel.restartTitle(.worker(piece: piece.id)) + "…") { restarting = .worker(piece: piece.id) }
                }
            }
            .buttonStyle(.bordered).controlSize(.small)
        }
    }

    private var mend: some View {
        DisclosureGroup("Mend this pull request") {
            Picker("Fix", selection: $mendFix) { ForEach(MendFix.allCases) { Text($0.label).tag($0) } }
            ModelPicker(options: model.options, selection: $mendModel)
            TextField("Anything the fixer should know", text: $mendNote, axis: .vertical).lineLimit(1...4)
            Button("Mend") { Task { if await model.mend(fix: mendFix, note: mendNote, model: mendModel) { mendNote = "" } } }
        }
        .task { await model.loadOptions() }
    }

    @ViewBuilder
    fileprivate func bugs(_ work: CloudWork) -> some View {
        Section("Bugs") {
            ForEach(work.bugs) { bug in
                VStack(alignment: .leading, spacing: 6) {
                    Text(bug.title.isEmpty ? "Naming this bug…" : bug.title)
                    Text(model.bugLine(bug)).font(.footnote).foregroundStyle(.secondary)
                    bugButtons(bug)
                }
            }
            if !model.isReadOnly {
                TextField("What went wrong?", text: $bugText, axis: .vertical).lineLimit(1...5)
                Button("Report a bug") { Task { if await model.fileBug(bugText) { bugText = "" } } }
                    .disabled(model.acting || bugText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    @ViewBuilder
    private func bugButtons(_ bug: CloudBug) -> some View {
        HStack {
            if bug.canStart {
                let other: CloudWorkKind = bug.suggestedFix == .errand ? .commission : .errand
                Button("Start fix as \(bug.suggestedFix.rawValue)") { Task { await model.startFix(bug, as: bug.suggestedFix) } }
                Button("As \(other.rawValue)") { Task { await model.startFix(bug, as: other) } }
            }
            if bug.canMarkDeployed { Button("Mark deployed") { Task { await model.markDeployed(bug) } } }
            if bug.canReopen { Button("Reopen") { Task { await model.reopen(bug) } } }
        }
        .buttonStyle(.bordered).controlSize(.small).disabled(model.isReadOnly || model.acting)
    }
}
