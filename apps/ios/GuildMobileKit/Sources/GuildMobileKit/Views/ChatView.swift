import AgentKit
import SwiftUI

/// An errand's conversation: messages, and a box to send more to the Mac that runs it.
struct ChatView: View {
    @State private var model: ChatModel

    init(repo: CloudRepo, sessionID: String, home: HomeModel) {
        _model = State(initialValue: ChatModel(repo: repo, sessionID: sessionID, home: home))
    }

    var body: some View {
        ScrollViewReader { scroller in
            List {
                if model.session == nil {
                    ContentUnavailableView("Not shared", systemImage: "icloud.slash",
                                           description: Text("This errand is no longer shared with the repo."))
                }
                ForEach(model.messages, id: \.index) { MessageRow(message: $0) }
                if model.waitsForPermission {
                    Label("The agent asks to run a step. Allow or deny it in Guild on the Mac that runs it.",
                          systemImage: "hand.raised")
                        .padding(10)
                        .background(Color.orange.opacity(0.12), in: RoundedRectangle(cornerRadius: 12))
                        .listRowSeparator(.hidden)
                }
                if let command = model.lastCommand {
                    SentRow(command: command).listRowSeparator(.hidden)
                }
                if let error = model.error {
                    Text(error).foregroundStyle(.red)
                }
                Color.clear.frame(height: 1).id(Self.bottom).listRowSeparator(.hidden)
            }
            .listStyle(.plain)
            .onChange(of: model.messages.last?.index) { scroller.scrollTo(Self.bottom) }
        }
        .safeAreaInset(edge: .bottom) { composer }
        .navigationTitle(model.name)
        .navigationBarTitleDisplayMode(.inline)
    }

    private static let bottom = "bottom"

    private var composer: some View {
        HStack(alignment: .bottom) {
            TextField("Message", text: $model.draft, axis: .vertical).lineLimit(1...5)
                .textFieldStyle(.roundedBorder)
            Button("Send", systemImage: "arrow.up.circle.fill") { Task { await model.send() } }
                .labelStyle(.iconOnly).font(.title2)
                .disabled(model.sending || !model.canSend || model.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
        .padding(8)
        .background(.bar)
    }
}

/// One message: its text, and its attachments by name.
private struct MessageRow: View {
    let message: CloudChatMessage

    private var isUser: Bool { message.role == "user" }

    var body: some View {
        VStack(alignment: isUser ? .trailing : .leading, spacing: 4) {
            ForEach(Array(message.parts.enumerated()), id: \.offset) { _, part in
                switch part {
                case .text(let text) where !text.isEmpty:
                    Text(PlainMarkdown.text(text))
                        .padding(10)
                        .foregroundStyle(isUser ? Color.white : Color.primary)
                        .background(isUser ? Color.blue : Color.secondary.opacity(0.15), in: RoundedRectangle(cornerRadius: 14))
                        .textSelection(.enabled)
                case .attachment(let name):
                    Label(name, systemImage: "paperclip").font(.caption).foregroundStyle(.secondary)
                default:
                    EmptyView()
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: isUser ? .trailing : .leading)
        .listRowSeparator(.hidden)
    }
}
