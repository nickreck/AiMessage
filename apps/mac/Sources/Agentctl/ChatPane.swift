import AgentKit
import AppKit
import SwiftUI

/// Owns one chat session's thread: a snapshot from the daemon, then the numbered changes the
/// app's event stream hands over. A change that skips a number, or comes from a restarted agent,
/// triggers a fresh snapshot.
@MainActor
final class ChatController: ObservableObject {
    @Published private(set) var state = ChatState()
    @Published private(set) var loadError: String?
    let sessionID: String
    private let client: DaemonClient
    private var loading = false

    init(sessionID: String, client: DaemonClient) {
        self.sessionID = sessionID
        self.client = client
    }

    /// Fetches the whole thread. Changes that arrive meanwhile are held and applied after it.
    func load() async {
        if loading { return }
        loading = true
        defer { loading = false }
        do {
            let snap = try await client.json("GET", "/v1/sessions/\(sessionID)/chat") as? JSON ?? [:]
            loadError = nil
            if state.load(snap) == .gap { Task { await load() } }
        } catch {
            loadError = (error as? DaemonError)?.description ?? error.localizedDescription
        }
    }

    /// One `chat` event from the daemon's stream.
    func receive(_ change: JSON) {
        if state.apply(change) == .gap, !loading { Task { await load() } }
    }

    func send(_ text: String) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { return }
        Task {
            do { _ = try await client.post("/v1/sessions/\(sessionID)/chat/send", ["text": t]) } catch { AppModel.shared.showError(error) }
        }
    }

    func interrupt() {
        Task {
            do { _ = try await client.post("/v1/sessions/\(sessionID)/chat/interrupt", [:]) } catch { AppModel.shared.showError(error) }
        }
    }

    func answer(_ p: ChatPermission, allow: Bool) {
        Task {
            do {
                _ = try await client.post("/v1/sessions/\(sessionID)/chat/permission", ["id": p.id, "allow": allow])
            } catch { AppModel.shared.showError(error) }
        }
    }
}

/// iMessage's own blue: the person typing is always the blue sender, whatever the theme.
private let senderBlue = Color(red: 0.04, green: 0.52, blue: 1.0)

/// The motion of the thread, in one place so it can be tuned. Everything is short, and a reader who
/// has asked the system to reduce motion gets no movement at all.
private enum ChatMotion {
    /// A bubble landing in its spot: a quick spring with a little give, like Messages.
    static let pop = Animation.spring(response: 0.42, dampingFraction: 0.72)
    /// Things that change in place: a caption, a status icon, the Stop button.
    static let quick = Animation.easeOut(duration: 0.18)
    /// Things that open and close: a details panel, scrolling to the newest message.
    static let soft = Animation.smooth(duration: 0.3)

    static func play(_ a: Animation, _ reduce: Bool) -> Animation? { reduce ? nil : a }
}

/// Scales (and optionally lifts) a view from a corner as it appears, and back into it as it goes.
private struct PopTransition: Transition {
    var anchor: UnitPoint
    var scale: CGFloat
    /// How far below its place it starts, in points: a sent message rises from the input box.
    var rise: CGFloat = 0

    func body(content: Content, phase: TransitionPhase) -> some View {
        content
            .scaleEffect(phase.isIdentity ? 1 : scale, anchor: anchor)
            .offset(y: phase == .willAppear ? rise : 0)
            .opacity(phase.isIdentity ? 1 : 0)
    }
}

/// A conversation drawn like a text thread: you in blue on the right, the model on the left.
struct ChatScreen: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @ObservedObject var chat: ChatController
    let sessionID: String
    @State private var draft = ""
    @FocusState private var composing: Bool
    @State private var position = ScrollPosition(edge: .bottom)
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Off while the thread first loads, so an old conversation does not animate in all at once.
    @State private var animated = false
    /// Counts sends, to bounce the send arrow.
    @State private var sent = 0

    var body: some View {
        VStack(spacing: 0) {
            thread
            Divider().opacity(0.4)
            footer
        }
        .task(id: sessionID) {
            await chat.load()
            try? await Task.sleep(for: .milliseconds(400))
            animated = true
        }
        .onAppear { focusSoon() }
    }

    private func motion(_ a: Animation) -> Animation? { ChatMotion.play(a, reduceMotion) }
    private var threadMotion: Animation? { animated ? motion(ChatMotion.pop) : nil }

    private var state: ChatState { chat.state }

    // MARK: Thread

    private var thread: some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                if !state.loaded {
                    loadingOrFailed
                } else if state.messages.isEmpty && !state.typing {
                    emptyThread
                }
                ForEach(Array(state.messages.enumerated()), id: \.element.id) { i, m in
                    MessageRow(message: m, first: isFirstOfRun(i), last: isLastOfRun(i),
                               showDelivered: state.deliveredID == m.id)
                        .padding(.top, isFirstOfRun(i) ? 10 : 2)
                        // Yours floats up from the input box; theirs pops in at the left.
                        .transition(m.role == .user
                            ? PopTransition(anchor: .bottomTrailing, scale: 0.5, rise: 64)
                            : PopTransition(anchor: .bottomLeading, scale: 0.8, rise: 12))
                }
                if state.typing {
                    // The typing bubble opens from its corner, and closes back into it.
                    TypingBubble().padding(.top, 10)
                        .transition(PopTransition(anchor: .bottomLeading, scale: 0.2))
                }
            }
            .animation(threadMotion, value: state.messages.map(\.id))
            .animation(threadMotion, value: state.typing)
            .padding(.horizontal, 18)
            .padding(.vertical, 12)
        }
        // Start at the newest message and keep following it while it grows, but only for a
        // reader who is already at the bottom: scrolling up to read is never undone.
        .defaultScrollAnchor(.bottom)
        .scrollPosition($position)
    }

    private func isFirstOfRun(_ i: Int) -> Bool {
        i == 0 || state.messages[i - 1].role != state.messages[i].role
    }

    private func isLastOfRun(_ i: Int) -> Bool {
        i == state.messages.count - 1 || state.messages[i + 1].role != state.messages[i].role
    }

    @ViewBuilder
    private var loadingOrFailed: some View {
        if let message = chat.loadError {
            VStack(spacing: 10) {
                Image(systemName: "bolt.horizontal.circle").font(.largeTitle)
                Text("Could not open the conversation").font(.headline)
                Text(message).foregroundStyle(.secondary).multilineTextAlignment(.center)
                HStack {
                    Button("Back") { model.back() }
                    Button("Retry") { Task { await chat.load() } }
                }
            }
            .padding(40)
        } else {
            ProgressView().padding(40)
        }
    }

    private var emptyThread: some View {
        VStack(spacing: 6) {
            Image(systemName: "bubble.left.and.bubble.right").font(.largeTitle).foregroundStyle(.tertiary)
            Text("Say something to start").foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 60)
    }

    // MARK: Footer

    @ViewBuilder
    private var footer: some View {
        VStack(spacing: 8) {
            ForEach(state.permissions) { p in
                PermissionCard(permission: p, allow: { chat.answer(p, allow: true) }, deny: { chat.answer(p, allow: false) })
                    .transition(.move(edge: .bottom).combined(with: .opacity))
            }
            if state.exited {
                exitedBar.transition(.opacity)
            } else {
                composer.transition(.opacity)
            }
        }
        .animation(motion(ChatMotion.pop), value: state.permissions.map(\.id))
        .animation(motion(ChatMotion.quick), value: state.exited)
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }

    private var composer: some View {
        HStack(alignment: .bottom, spacing: 8) {
            TextField("Message", text: $draft, axis: .vertical)
                .textFieldStyle(.plain)
                .lineLimit(1...8)
                .focused($composing)
                .focusEffectDisabled()
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
                .background(
                    RoundedRectangle(cornerRadius: 18, style: .continuous)
                        .strokeBorder(theme.text.opacity(0.22), lineWidth: 1)
                )
                // Return sends; Shift-Return adds a line.
                .onKeyPress(.return, phases: .down) { press in
                    if press.modifiers.contains(.shift) { return .ignored }
                    submit()
                    return .handled
                }
            if state.working {
                Button { chat.interrupt() } label: {
                    Image(systemName: "stop.circle.fill").font(.system(size: 26)).foregroundStyle(theme.muted)
                }
                .buttonStyle(.plain)
                .help(model.tip("Stop", "interrupt"))
                .transition(.scale(scale: 0.4).combined(with: .opacity))
            }
            Button { submit() } label: {
                Image(systemName: "arrow.up.circle.fill").font(.system(size: 26))
                    .foregroundStyle(canSend ? senderBlue : theme.text.opacity(0.25))
                    .scaleEffect(canSend ? 1 : 0.9)
                    .symbolEffect(.bounce, value: reduceMotion ? 0 : sent)
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .help("Send (Return)")
        }
        .animation(motion(ChatMotion.quick), value: state.working)
        .animation(motion(ChatMotion.quick), value: canSend)
    }

    private var canSend: Bool { !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    private func submit() {
        guard canSend else { return }
        chat.send(draft)
        draft = ""
        sent += 1
        // Sending is a request to see the answer, wherever the thread was scrolled to.
        withAnimation(motion(ChatMotion.soft)) { position.scrollTo(edge: .bottom) }
    }

    private func focusSoon() {
        for delay in [0.0, 0.3, 0.8] {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { composing = true }
        }
    }

    private var exitedBar: some View {
        HStack(spacing: 10) {
            Image(systemName: state.exitCode == 0 ? "checkmark.circle" : "xmark.octagon")
            Text("The agent exited (code \(state.exitCode))")
            Spacer()
            Button("Back") { model.back() }
            Button("Reopen") { Task { await relaunch { try await model.reopen(sessionID) } } }
            Button("Retry") { Task { await relaunch { _ = try await model.client.post("/v1/sessions/\(sessionID)/retry", [:]) } } }
        }
        .padding(10)
        .background(theme.text.opacity(0.07), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    private func relaunch(_ work: () async throws -> Void) async {
        do {
            try await work()
            await model.reloadSessions()
            await chat.load()
        } catch {
            model.showError(error)
        }
    }
}

// MARK: - Rows

private struct MessageRow: View {
    @Environment(\.appTheme) private var theme
    let message: ChatMessage
    let first: Bool
    let last: Bool
    let showDelivered: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var mine: Bool { message.role == .user }

    /// Which parts have something to show. When it changes a bubble has just appeared (a reply's first
    /// words, a tool call), so the parts animate in even though the message itself was already there.
    private var shown: [Bool] {
        message.parts.map { $0.kind == .text ? !$0.text.isEmpty : $0.kind == .tool }
    }

    var body: some View {
        if message.role == .system {
            Text(message.text)
                .font(.caption)
                .foregroundStyle(theme.bad)
                .multilineTextAlignment(.center)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
        } else {
            VStack(alignment: mine ? .trailing : .leading, spacing: 3) {
                ForEach(Array(message.parts.enumerated()), id: \.offset) { i, part in
                    partView(part, tail: last && i == lastVisible)
                }
                if showDelivered {
                    Text("Delivered").font(.caption2).foregroundStyle(.secondary).padding(.trailing, 4)
                        .transition(.opacity.combined(with: .move(edge: .top)))
                }
            }
            .animation(ChatMotion.play(ChatMotion.pop, reduceMotion), value: shown)
            .animation(ChatMotion.play(ChatMotion.quick, reduceMotion), value: showDelivered)
            .frame(maxWidth: .infinity, alignment: mine ? .trailing : .leading)
        }
    }

    /// The part whose bubble carries the message's tail.
    private var lastVisible: Int {
        message.parts.lastIndex { ($0.kind == .text && !$0.text.isEmpty) } ?? -1
    }

    @ViewBuilder
    private func partView(_ part: ChatPart, tail: Bool) -> some View {
        switch part.kind {
        case .text:
            if !part.text.isEmpty {
                textView(part.text, tail: tail)
                    .transition(PopTransition(anchor: mine ? .bottomTrailing : .bottomLeading, scale: 0.8, rise: 10))
            }
        case .tool:
            ToolRow(part: part)
                .transition(PopTransition(anchor: .bottomLeading, scale: 0.85, rise: 8))
        case .thinking:
            EmptyView()
        }
    }

    private func textView(_ text: String, tail: Bool) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(Array(ChatText.segments(text).enumerated()), id: \.offset) { _, seg in
                if seg.code {
                    Text(seg.text)
                        .font(.system(.callout, design: .monospaced))
                        .textSelection(.enabled)
                        .padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background((mine ? Color.white : theme.text).opacity(0.14), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                } else {
                    Text(Self.markdown(seg.text)).textSelection(.enabled)
                }
            }
        }
        .foregroundStyle(mine ? Color.white : theme.text)
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(bubble(tail: tail))
        .frame(maxWidth: 560, alignment: mine ? .trailing : .leading)
    }

    private func bubble(tail: Bool) -> some View {
        // The bubble that ends a run squares off the corner next to its sender, like a speech tail.
        let small: CGFloat = tail ? 4 : 18
        return UnevenRoundedRectangle(
            topLeadingRadius: 18, bottomLeadingRadius: mine ? 18 : small,
            bottomTrailingRadius: mine ? small : 18, topTrailingRadius: 18, style: .continuous)
            .fill(mine ? senderBlue : theme.text.opacity(0.1))
    }

    static func markdown(_ text: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        return (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
    }
}

private struct ToolRow: View {
    @Environment(\.appTheme) private var theme
    let part: ChatPart
    @State private var open = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Button { withAnimation(ChatMotion.play(ChatMotion.soft, reduceMotion)) { open.toggle() } } label: {
                HStack(spacing: 6) {
                    ZStack {
                        if part.done {
                            Image(systemName: part.isError ? "xmark.circle.fill" : "checkmark.circle.fill")
                                .foregroundStyle(part.isError ? theme.bad : theme.good)
                                .transition(.scale(scale: 0.3).combined(with: .opacity))
                        } else {
                            ProgressView().controlSize(.mini)
                                .transition(.opacity)
                        }
                    }
                    .animation(ChatMotion.play(ChatMotion.pop, reduceMotion), value: part.done)
                    Text(part.tool).fontWeight(.semibold)
                    if !part.summary.isEmpty {
                        Text(part.summary).font(.system(.caption, design: .monospaced)).foregroundStyle(theme.muted).lineLimit(1)
                    }
                    Image(systemName: open ? "chevron.up" : "chevron.down").font(.caption2).foregroundStyle(.tertiary)
                }
                .font(.caption)
                .padding(.horizontal, 10)
                .padding(.vertical, 5)
                .background(theme.text.opacity(0.07), in: Capsule())
            }
            .buttonStyle(.plain)
            if open {
                VStack(alignment: .leading, spacing: 6) {
                    if !part.input.isEmpty { detail("Input", part.input) }
                    if !part.result.isEmpty { detail("Result", part.result) }
                    if part.input.isEmpty && part.result.isEmpty { Text("Nothing to show yet").font(.caption).foregroundStyle(.secondary) }
                }
                .padding(8)
                .frame(maxWidth: 560, alignment: .leading)
                .background(theme.text.opacity(0.05), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .transition(.opacity.combined(with: .scale(scale: 0.96, anchor: .top)))
            }
        }
    }

    private func detail(_ title: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
            ScrollView { Text(text).font(.system(.caption, design: .monospaced)).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading) }
                .frame(maxHeight: 160)
        }
    }
}

private struct TypingBubble: View {
    @Environment(\.appTheme) private var theme

    var body: some View {
        TimelineView(.animation(minimumInterval: 0.12)) { context in
            let t = context.date.timeIntervalSinceReferenceDate
            HStack(spacing: 5) {
                ForEach(0..<3, id: \.self) { i in
                    Circle()
                        .fill(theme.text.opacity(0.35 + 0.35 * max(0, sin(t * 5 - Double(i) * 0.9))))
                        .frame(width: 8, height: 8)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 12)
            .background(
                UnevenRoundedRectangle(topLeadingRadius: 18, bottomLeadingRadius: 4, bottomTrailingRadius: 18, topTrailingRadius: 18, style: .continuous)
                    .fill(theme.text.opacity(0.1)))
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct PermissionCard: View {
    @Environment(\.appTheme) private var theme
    let permission: ChatPermission
    let allow: () -> Void
    let deny: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "hand.raised.fill").foregroundStyle(theme.wait)
            VStack(alignment: .leading, spacing: 1) {
                Text("Wants to use \(permission.tool)").fontWeight(.semibold)
                if !permission.summary.isEmpty {
                    Text(permission.summary).font(.system(.caption, design: .monospaced)).foregroundStyle(theme.muted).lineLimit(2)
                }
            }
            Spacer()
            Button("Deny", action: deny).buttonStyle(.bordered)
            Button("Allow", action: allow).buttonStyle(.borderedProminent).tint(senderBlue)
        }
        .padding(10)
        .background(theme.wait.opacity(0.14), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}
