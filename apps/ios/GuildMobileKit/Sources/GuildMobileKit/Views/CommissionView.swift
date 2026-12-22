import AgentKit
import SwiftUI

/// A commission: its status, what waits on the person, its plan and what happened so far.
struct CommissionView: View {
    @State private var model: CommissionModel
    @State private var note = ""

    init(repo: CloudRepo, id: String, home: HomeModel) {
        _model = State(initialValue: CommissionModel(repo: repo, id: id, home: home))
    }

    var body: some View {
        List {
            if let item = model.item {
                let work = item.body
                Section {
                    LabeledContent("Status", value: WorkPhase.label(work.phase, closed: model.isReadOnly))
                    LabeledContent("Repo", value: model.repo.slug)
                    if !item.record.login.isEmpty { LabeledContent("Runs on", value: "\(item.record.login)'s Mac") }
                    LabeledContent("Spent", value: work.spendUSD.formatted(.currency(code: "USD")))
                }
                if let command = model.lastCommand {
                    Section("You sent") { SentRow(command: command) }
                }
                if let plan = model.planWaiting {
                    Section("Needs you") { PlanApproval(model: model, plan: plan) }
                }
                if !model.questions.isEmpty {
                    Section(model.planWaiting == nil ? "Needs you" : "Questions") {
                        ForEach(model.questions) { QuestionView(model: model, question: $0) }
                    }
                }
                if let plan = work.plan {
                    Section("Plan") {
                        DisclosureGroup("Version \(plan.version)") {
                            Text(PlainMarkdown.text(plan.body)).font(.callout).textSelection(.enabled)
                        }
                    }
                }
                if !model.isReadOnly {
                    Section("Message the master") {
                        TextField("What should the master know?", text: $note, axis: .vertical).lineLimit(1...5)
                        Button("Send") { Task { if await model.message(note) { note = "" } } }
                            .disabled(model.acting || note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
                Section("What happened") {
                    ForEach(model.activity, id: \.id) { entry in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(entry.title.isEmpty ? Self.firstLine(entry.body) : entry.title)
                            if !entry.title.isEmpty && !entry.body.isEmpty {
                                Text(entry.body).font(.footnote).foregroundStyle(.secondary).lineLimit(4)
                            }
                        }
                    }
                }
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
    }

    private static func firstLine(_ text: String) -> String {
        String(text.split(separator: "\n", maxSplits: 1).first ?? "")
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
