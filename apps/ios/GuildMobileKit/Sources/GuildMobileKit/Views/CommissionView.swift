import AgentKit
import SwiftUI

/// A commission: its status, what waits on the person, its plan and what happened so far.
struct CommissionView: View {
    @State private var model: CommissionModel

    init(id: String, connection: MacConnection) {
        _model = State(initialValue: CommissionModel(id: id, connection: connection))
    }

    /// The most ledger rows shown; the Mac shows the rest.
    private static let activityLimit = 100

    var body: some View {
        List {
            if let detail = model.detail {
                Section {
                    LabeledContent("Status", value: detail.work.phaseWithPause)
                    if !detail.work.repo.isEmpty { LabeledContent("Project", value: detail.work.repo) }
                    LabeledContent("Spent", value: detail.costCapLine ?? detail.costLabel)
                }
                if !model.waiting.isEmpty {
                    Section("Needs you") {
                        ForEach(model.waiting) { DecisionView(model: model, entry: $0) }
                    }
                }
                if let plan = model.plan {
                    Section("Plan") {
                        DisclosureGroup(plan.isProposed ? "Version \(plan.version), waiting for approval" : "Version \(plan.version)") {
                            Text(PlainMarkdown.text(plan.body)).font(.callout).textSelection(.enabled)
                        }
                    }
                }
                Section("What happened") {
                    ForEach(Array(model.activity.prefix(Self.activityLimit).enumerated()), id: \.offset) { _, row in
                        Label {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(row.headline)
                                if !row.detail.isEmpty {
                                    Text(row.detail).font(.footnote).foregroundStyle(.secondary).lineLimit(4)
                                }
                            }
                        } icon: {
                            Image(systemName: row.symbol)
                        }
                        .opacity(row.quiet ? 0.6 : 1)
                    }
                }
            } else if model.error == nil {
                ProgressView()
            }
            if let error = model.error {
                Section { Text(error).foregroundStyle(.red) }
            }
        }
        .navigationTitle(model.detail?.work.title ?? "Commission")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.load() }
    }
}

/// One thing waiting on the person: a plan to approve or send back, or a question to answer.
private struct DecisionView: View {
    let model: CommissionModel
    let entry: WorkEntry
    @State private var choices = ChatAnswers()
    @State private var typed = ""
    @State private var rejecting = false
    @State private var reason = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            switch CommissionModel.decision(for: entry) {
            case .approvePlan: approval
            case .answer: question
            case .onMac:
                Text(entry.title.isEmpty ? "A budget change waits for you" : entry.title).font(.headline)
                Text("Approve budget changes in Guild on your Mac.").foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, 4)
        .disabled(model.acting)
    }

    @ViewBuilder private var approval: some View {
        Text(entry.approvalKind == "plan_revision" ? "Approve a change to the plan?" : "Approve the plan?").font(.headline)
        Text(entry.approvalKind == "plan_revision" ? "The current plan stays in force until you approve this."
                                                   : "Approving starts the work. Until then nothing is built.")
            .font(.callout).foregroundStyle(.secondary)
        if rejecting {
            TextField("What should change? The master reads this.", text: $reason, axis: .vertical).lineLimit(2...5)
            HStack {
                Button("Cancel") { rejecting = false }
                Spacer()
                Button("Send it back", role: .destructive) { Task { await model.reject(entry, reason: reason) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .buttonStyle(.bordered)
        } else {
            HStack {
                Button("Send back") { rejecting = true }.buttonStyle(.bordered)
                Spacer()
                Button("Approve") { Task { await model.approve(entry) } }.buttonStyle(.borderedProminent)
            }
        }
    }

    @ViewBuilder private var question: some View {
        Text(PieceDecisions.headline(entry) ?? "A decision for you").font(.headline)
        let context = entry.context.isEmpty ? entry.title : entry.context
        if !context.isEmpty { Text(context).font(.callout).fixedSize(horizontal: false, vertical: true) }
        if entry.questions.isEmpty {
            TextField("Your answer", text: $typed, axis: .vertical).lineLimit(1...6)
        } else {
            QuestionForm(questions: entry.questions, answers: $choices)
        }
        HStack {
            Button("You decide") { Task { await model.leaveToMaster(entry) } }.buttonStyle(.bordered)
            Spacer()
            if entry.questions.isEmpty {
                Button("Send") { Task { await model.answer(entry, text: typed) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(typed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            } else {
                Button("Send") { Task { await model.answer(entry, choices: choices) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(!choices.complete(for: entry.questions))
            }
        }
    }
}

/// Questions with options to pick and room for an answer of one's own, as the master or an agent
/// asks them.
struct QuestionForm: View {
    let questions: [ChatQuestion]
    @Binding var answers: ChatAnswers

    var body: some View {
        ForEach(questions, id: \.question) { question in
            VStack(alignment: .leading, spacing: 6) {
                if !question.header.isEmpty {
                    Text(question.header).font(.caption).foregroundStyle(.secondary)
                }
                Text(question.question).font(.subheadline.weight(.semibold)).fixedSize(horizontal: false, vertical: true)
                ForEach(question.options, id: \.label) { option in
                    Button { answers.pick(question, option.label) } label: {
                        Label {
                            VStack(alignment: .leading) {
                                Text(option.label).fixedSize(horizontal: false, vertical: true)
                                if !option.detail.isEmpty {
                                    Text(option.detail).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        } icon: {
                            Image(systemName: symbol(question, picked: answers.isPicked(question, option.label)))
                        }
                    }
                    .buttonStyle(.borderless)
                }
                TextField("Something else", text: Binding(get: { answers.other[question.question] ?? "" },
                                                          set: { answers.write(question, $0) }), axis: .vertical)
            }
        }
    }

    private func symbol(_ question: ChatQuestion, picked: Bool) -> String {
        switch (question.multiSelect, picked) {
        case (true, true): return "checkmark.square.fill"
        case (true, false): return "square"
        case (false, true): return "largecircle.fill.circle"
        case (false, false): return "circle"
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
