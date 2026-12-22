import AgentKit
import SwiftUI

/// A commission as one scrolling page, in the order of the Mac's overview.
struct CommissionView: View {
    @State private var model: CommissionModel
    @State private var note = ""
    @State private var changingBudget = false
    @State private var budgetText = ""
    @State private var confirmingCancel = false

    init(repo: CloudRepo, id: String, home: HomeModel, audience: UserAudience = .engineer) {
        _model = State(initialValue: CommissionModel(repo: repo, id: id, home: home, audience: audience))
    }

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
            Button("Change") { Task { await model.changeBudget(usd: Double(budgetText) ?? 0) } }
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
                ForEach(work.pieces) { piece in
                    VStack(alignment: .leading, spacing: 2) {
                        HStack {
                            Text(piece.title)
                            Spacer()
                            Text(piece.state.replacingOccurrences(of: "_", with: " ")).foregroundStyle(.secondary)
                        }
                        if let engineerLine = model.pieceModel(piece) {
                            Text(engineerLine).font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
            }
        case .pullRequest:
            if let pr = work.pullRequest {
                Section("Pull request") {
                    if let url = URL(string: pr.url) { Link("Pull request #\(pr.number)", destination: url) }
                    LabeledContent("State", value: pr.state.capitalized)
                    if !pr.checks.isEmpty, pr.checks != "none" { LabeledContent("Checks", value: pr.checks.capitalized) }
                }
            }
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
        if let command = model.lastCommand {
            Section("You sent") { SentRow(command: command) }
        }
        Section("Waiting for you") {
            if let plan = model.planWaiting { PlanApproval(model: model, plan: plan) }
            if let budget = model.budgetWaiting { BudgetApproval(model: model, budget: budget) }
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
        Section("How involved do you want to be?") {
            Stepper("Level \(model.involvement) of 9", value: Binding(get: { model.involvement },
                                                                         set: { level in Task { await model.setInvolvement(level) } }),
                    in: WorkPolicySet.minLevel...WorkPolicySet.maxLevel)
                .disabled(model.acting)
            Text(AutonomyExamples.summary(model.involvement)).font(.footnote).foregroundStyle(.secondary)
        }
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

/// A budget waiting for approval: approve it or send it back with what should change.
private struct BudgetApproval: View {
    let model: CommissionModel
    let budget: CloudBudgetWaiting
    @State private var rejecting = false
    @State private var reason = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(model.budgetWords ?? "").font(.headline)
            if budget.capUSD > 0 {
                Text("The budget is \(budget.capUSD.formatted(.currency(code: "USD"))). Approving lets the work go on.")
                    .font(.callout).foregroundStyle(.secondary)
            }
            if rejecting {
                TextField("What should change? The master reads this.", text: $reason, axis: .vertical).lineLimit(2...5)
                    .onChange(of: reason) { _, _ in model.noteTyping() }
                HStack {
                    Button("Cancel") { rejecting = false }
                    Spacer()
                    Button("Send it back", role: .destructive) { Task { await model.reject(budget, reason: reason) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                .buttonStyle(.bordered)
            } else {
                HStack {
                    Button("Send back") { rejecting = true }.buttonStyle(.bordered)
                    Spacer()
                    Button("Approve") { Task { await model.approve(budget) } }.buttonStyle(.borderedProminent)
                }
            }
        }
        .padding(.vertical, 4)
        .disabled(model.acting)
    }
}

/// A plan waiting for approval: approve it or send it back with what should change.
private struct PlanApproval: View {
    let model: CommissionModel
    let plan: CloudPlan
    @State private var rejecting = false
    @State private var reason = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(plan.version > 1 ? "Approve a change to the plan?" : "Approve the plan?").font(.headline)
            Text(plan.version > 1 ? "The current plan stays in force until you approve this."
                                  : "Approving starts the work. Until then nothing is built.")
                .font(.callout).foregroundStyle(.secondary)
            if rejecting {
                TextField("What should change? The master reads this.", text: $reason, axis: .vertical).lineLimit(2...5)
                    .onChange(of: reason) { _, _ in model.noteTyping() }
                HStack {
                    Button("Cancel") { rejecting = false }
                    Spacer()
                    Button("Send it back", role: .destructive) { Task { await model.reject(plan, reason: reason) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                .buttonStyle(.bordered)
            } else {
                HStack {
                    Button("Send back") { rejecting = true }.buttonStyle(.bordered)
                    Spacer()
                    Button("Approve") { Task { await model.approve(plan) } }.buttonStyle(.borderedProminent)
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

/// Markdown as styled text, with its line breaks kept.
enum PlainMarkdown {
    static func text(_ markdown: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        return (try? AttributedString(markdown: markdown, options: options)) ?? AttributedString(markdown)
    }
}
