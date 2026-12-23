import AgentKit
import SwiftUI

/// Questions, as the Mac's: every question builders and reviewers asked a master, newest first, whatever the period.
/// Tapping one shows what it was doing and the answers.
struct AnalyticsQuestionsTab: View {
    let model: AnalyticsModel
    /// What opens a commission, when the phone can.
    let opener: (String) -> (() -> Void)?

    var body: some View {
        Asked(model: model, asks: [.report(.questions)]) {
            if let list = model.questions {
                let s = list.summary
                VStack(alignment: .leading, spacing: 16) {
                    TileGrid {
                        FigureTile(label: "Asked", value: "\(s.asked)", note: "by builders and reviewers")
                        FigureTile(label: "Answered alone", value: "\(s.answeredAlone)", note: "the master decided")
                        FigureTile(label: "Answered and told you", value: "\(s.answeredAndTold)")
                        FigureTile(label: "Sent to you", value: "\(s.sentToOwner)")
                        FigureTile(label: "Waiting", value: "\(s.waiting)")
                        FigureTile(label: "Typical wait", value: s.asked - s.waiting > 0 ? s.typicalWait : "None yet", note: "until the answer")
                    }
                    if list.items.isEmpty {
                        ContentUnavailableView("No questions yet", systemImage: "questionmark.bubble",
                                               description: Text("When a builder or reviewer asks the master something, it shows up here."))
                    } else {
                        ReportCard {
                            ForEach(Array(list.items.enumerated()), id: \.element.id) { i, q in
                                if i > 0 { Divider() }
                                QuestionRow(question: q, open: opener(q.workID))
                            }
                        }
                    }
                }
            }
        }
    }
}

/// One question: what was asked, by whom, of which commission and how it ended; open, also what it was doing and the
/// answers.
private struct QuestionRow: View {
    let question: QuestionItem
    /// Opens its commission; nil when the phone can't.
    let open: (() -> Void)?
    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button { withAnimation(.easeOut(duration: 0.15)) { expanded.toggle() } } label: {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                    VStack(alignment: .leading, spacing: 3) {
                        Text(question.question).font(.subheadline).lineLimit(expanded ? nil : 2).multilineTextAlignment(.leading)
                        Text(question.workTitle.isEmpty ? question.askerLine : "\(question.askerLine) · \(question.workTitle)")
                            .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        Text(question.outcome).font(.caption.weight(.medium)).foregroundStyle(Color(tone: question.tone))
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(expanded ? "Expanded" : "Collapsed")
            if expanded {
                VStack(alignment: .leading, spacing: 8) {
                    if !question.context.isEmpty { labelled("What it was doing", question.context) }
                    if !question.answer.isEmpty { labelled("The master's answer", question.answer) }
                    if !question.ownerAnswer.isEmpty { labelled("Your answer", question.ownerAnswer) }
                    if !question.hasAnswer { Text("No answer yet.").font(.caption).foregroundStyle(.secondary) }
                    if let open { Button("Open the commission", action: open).font(.caption) }
                }
                .padding(.leading, 18)
            }
        }
        .padding(.vertical, 4)
    }

    private func labelled(_ label: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            Text(text).font(.subheadline).textSelection(.enabled)
        }
    }
}
