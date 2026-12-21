import AgentKit
import SwiftUI

/// An errand's conversation: messages, a box to send more, Stop, and the agent's requests.
struct ChatView: View {
    @State private var model: ChatModel
    let name: String

    init(sessionID: String, name: String, connection: MacConnection) {
        _model = State(initialValue: ChatModel(sessionID: sessionID, connection: connection))
        self.name = name
    }

    var body: some View {
        ScrollViewReader { scroller in
            List {
                ForEach(model.state.messages) { MessageRow(message: $0) }
                ForEach(model.state.permissions) { PermissionView(model: model, permission: $0) }
                if let error = model.error {
                    Text(error).foregroundStyle(.red)
                }
                Color.clear.frame(height: 1).id(Self.bottom).listRowSeparator(.hidden)
            }
            .listStyle(.plain)
            .onChange(of: model.state.messages.last?.id) { scroller.scrollTo(Self.bottom) }
        }
        .safeAreaInset(edge: .bottom) { composer }
        .navigationTitle(name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if model.state.working {
                Button("Stop", systemImage: "stop.circle", role: .destructive) { Task { await model.interrupt() } }
            }
        }
        .task { await model.load() }
    }

    private static let bottom = "bottom"

    private var composer: some View {
        HStack(alignment: .bottom) {
            TextField("Message", text: $model.draft, axis: .vertical).lineLimit(1...5)
                .textFieldStyle(.roundedBorder)
            Button("Send", systemImage: "arrow.up.circle.fill") { Task { await model.send() } }
                .labelStyle(.iconOnly).font(.title2)
                .disabled(model.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || model.state.exited)
        }
        .padding(8)
        .background(.bar)
    }
}

private struct MessageRow: View {
    let message: ChatMessage

    var body: some View {
        let tools = message.parts.filter { $0.kind == .tool }
        VStack(alignment: message.role == .user ? .trailing : .leading, spacing: 4) {
            if !message.text.isEmpty {
                Text(PlainMarkdown.text(message.text))
                    .padding(10)
                    .foregroundStyle(message.role == .user ? Color.white : Color.primary)
                    .background(message.role == .user ? Color.blue : Color.secondary.opacity(0.15),
                                in: RoundedRectangle(cornerRadius: 14))
                    .textSelection(.enabled)
            }
            ForEach(Array(tools.enumerated()), id: \.offset) { _, tool in
                Label(tool.summary.isEmpty ? tool.tool : tool.summary, systemImage: "wrench.and.screwdriver")
                    .font(.caption).foregroundStyle(.secondary).lineLimit(2)
            }
        }
        .frame(maxWidth: .infinity, alignment: message.role == .user ? .trailing : .leading)
        .listRowSeparator(.hidden)
    }
}

/// A step the agent wants to run, to allow or deny, or questions it asks.
private struct PermissionView: View {
    let model: ChatModel
    let permission: ChatPermission
    @State private var answers = ChatAnswers()

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if permission.isQuestion {
                QuestionForm(questions: permission.questions, answers: $answers)
                Button("Send") { Task { await model.reply(permission, answers: answers) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(!answers.complete(for: permission.questions))
            } else {
                Label("The agent asks to use \(permission.tool)", systemImage: "hand.raised").font(.headline)
                if !permission.summary.isEmpty {
                    Text(permission.summary).font(.callout.monospaced()).lineLimit(6)
                }
                HStack {
                    Button("Deny", role: .destructive) { Task { await model.reply(permission, allow: false) } }
                        .buttonStyle(.bordered)
                    Spacer()
                    Button("Allow") { Task { await model.reply(permission, allow: true) } }
                        .buttonStyle(.borderedProminent)
                }
            }
        }
        .padding(10)
        .background(Color.orange.opacity(0.12), in: RoundedRectangle(cornerRadius: 12))
        .listRowSeparator(.hidden)
    }
}
