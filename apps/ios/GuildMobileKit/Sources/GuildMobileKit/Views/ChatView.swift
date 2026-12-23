import AgentKit
import SwiftUI

/// An errand's conversation: messages, and a box to send more to the Mac that runs it.
struct ChatView: View {
    @State private var model: ChatModel
    @State private var confirmingClose = false
    @State private var confirmingMerge = false
    /// The Ship sheet, while it is open.
    @State private var shipping: ShipModel?

    init(model: ChatModel) { _model = State(initialValue: model) }

    var body: some View {
        ScrollViewReader { scroller in
            List {
                if model.session == nil {
                    ContentUnavailableView("Not shared", systemImage: "icloud.slash",
                                           description: Text("This errand is no longer shared with the repo."))
                }
                ForEach(model.messages, id: \.index) { MessageRow(message: $0) }
                ForEach(model.permissions) { permission in
                    PermissionRow(permission: permission, answering: model.isAnswering(permission)) { allow in
                        Task { await model.answer(permission, allow: allow) }
                    }
                    .waitingCard()
                }
                if model.answersOnTheMac {
                    Label("The agent waits for an answer. Give it in Guild on the Mac that runs it.",
                          systemImage: "hand.raised")
                        .waitingCard()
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
        .safeAreaInset(edge: .top, spacing: 0) { StatusStrip(items: model.strip, pullRequest: model.pullRequest) }
        .safeAreaInset(edge: .bottom) {
            if model.isReadOnly {
                HStack {
                    Text(model.session?.closed == true ? "This errand is closed." : "A master directs this agent. You can read along.")
                        .font(.footnote).foregroundStyle(.secondary)
                    if model.canReopen {
                        Button("Reopen", systemImage: "arrow.uturn.backward.circle") { Task { await model.reopen() } }
                            .buttonStyle(.bordered).font(.footnote)
                    }
                }
                .frame(maxWidth: .infinity).padding(8).background(.bar)
            } else {
                composer
            }
        }
        .navigationTitle(model.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) { PresenceFaces(viewers: model.viewers, me: model.me) }
            if !model.isReadOnly {
                ToolbarItem(placement: .primaryAction) {
                    Menu("More", systemImage: "ellipsis.circle") {
                        if model.canStop { Button("Stop", systemImage: "stop.circle") { Task { await model.stop() } } }
                        if model.canShip { Button("Ship…", systemImage: "arrow.up.circle") { shipping = model.shipSheet() } }
                        if model.canMerge {
                            Button("Merge pull request", systemImage: "arrow.triangle.merge") { confirmingMerge = true }
                        }
                        Button("Close", systemImage: "xmark.circle", role: .destructive) { confirmingClose = true }
                    }
                }
            }
        }
        .confirmationDialog("Close this errand?", isPresented: $confirmingClose, titleVisibility: .visible) {
            Button("Close the errand", role: .destructive) { Task { await model.close() } }
            Button("Keep it", role: .cancel) {}
        } message: {
            Text("It stays here to read, but the agent stops and nothing more can be sent.")
        }
        .confirmationDialog("Merge the pull request?", isPresented: $confirmingMerge, titleVisibility: .visible) {
            Button("Merge") { Task { await model.merge() } }
            Button("Not yet", role: .cancel) {}
        } message: {
            Text("The Mac that runs this errand merges it on GitHub.")
        }
        .sheet(item: $shipping) { ShipView(model: $0) }
    }

    private static let bottom = "bottom"

    private var composer: some View {
        HStack(alignment: .bottom) {
            TextField("Message", text: $model.draft, axis: .vertical).lineLimit(1...5)
                .textFieldStyle(.roundedBorder)
                .onChange(of: model.draft) { model.noteTyping() }
            Button("Send", systemImage: "arrow.up.circle.fill") { Task { await model.send() } }
                .labelStyle(.iconOnly).font(.title2)
                .disabled(model.sending || !model.canSend || model.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
        .padding(8)
        .background(.bar)
    }
}

/// What the errand costs, and for engineers its model, branch and context left, with its pull request.
private struct StatusStrip: View {
    let items: [String]
    let pullRequest: URL?

    var body: some View {
        HStack(spacing: 10) {
            Text(items.joined(separator: " · "))
            if let pullRequest { Link("Pull request", destination: pullRequest) }
            Spacer()
        }
        .font(.caption).foregroundStyle(.secondary)
        .padding(.horizontal, 12).padding(.vertical, 6)
        .background(.bar)
    }
}

/// A step the agent waits to be allowed: the tool, what it would do, and Allow and Deny, which
/// wait while an answer is on its way.
private struct PermissionRow: View {
    let permission: CloudPermission
    let answering: Bool
    let answer: (Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label("The agent asks to run a step", systemImage: "hand.raised").font(.subheadline.bold())
            if !permission.tool.isEmpty { Text(permission.tool).font(.headline) }
            if !permission.summary.isEmpty {
                Text(permission.summary).font(.callout.monospaced()).textSelection(.enabled)
            }
            HStack {
                Button("Allow") { answer(true) }
                    .buttonStyle(.borderedProminent)
                    .accessibilityLabel(ChatModel.answerTitle(permission, allow: true))
                Button("Deny", role: .destructive) { answer(false) }
                    .buttonStyle(.bordered)
                    .accessibilityLabel(ChatModel.answerTitle(permission, allow: false))
            }
            .disabled(answering)
        }
    }
}

private extension View {
    /// The card something the agent waits on is shown in.
    func waitingCard() -> some View {
        padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.orange.opacity(0.12), in: RoundedRectangle(cornerRadius: 12))
            .listRowSeparator(.hidden)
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
