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

    func send(_ text: String, attachments: [DraftAttachment] = []) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty || !attachments.isEmpty else { return }
        let files: [[String: String]] = attachments.map { ["name": $0.name, "media_type": $0.mime, "data": $0.data.base64EncodedString()] }
        Task {
            do { _ = try await client.post("/v1/sessions/\(sessionID)/chat/send", ["text": t, "attachments": files] as [String: Any]) } catch { AppModel.shared.showError(error) }
        }
    }

    /// Switches how the agent decides whether to ask before a tool runs.
    func setMode(_ mode: String) {
        Task {
            do { _ = try await client.post("/v1/sessions/\(sessionID)/chat/permission-mode", ["mode": mode]) } catch { AppModel.shared.showError(error) }
        }
    }

    /// Stops something the agent has running. A command in the foreground and a subagent end with
    /// the turn, so those interrupt it; a command in the background is stopped by asking the agent to.
    func stop(_ a: ChatActivity) {
        if a.background {
            let target = a.shellID.isEmpty ? "the background command \"\(a.title)\"" : "the background command \(a.shellID) (\(a.title))"
            send("Please stop \(target) now.")
        } else {
            interrupt()
        }
    }

    func interrupt() {
        Task {
            do { _ = try await client.post("/v1/sessions/\(sessionID)/chat/interrupt", [:]) } catch { AppModel.shared.showError(error) }
        }
    }

    /// Replies to the questions an agent asked, keyed by each question's text.
    func answer(_ p: ChatPermission, answers: [String: String]) {
        Task {
            do {
                _ = try await client.post("/v1/sessions/\(sessionID)/chat/permission", ["id": p.id, "answers": answers])
            } catch { AppModel.shared.showError(error) }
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
    /// Things that change in place: a caption, a status icon, the Stop button. Shared selection timing.
    static let quick = AppMotion.select
    /// Things that open and close: a details panel, scrolling to the newest message. Shared expand timing.
    static let soft = AppMotion.expand

    static func play(_ a: Animation, _ reduce: Bool) -> Animation? { AppMotion.play(a, reduce: reduce) }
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
    @State private var attachments: [DraftAttachment] = []
    @State private var dropTargeted = false
    @FocusState private var composing: Bool
    @State private var pasteMonitor = PasteMonitor()
    @State private var position = ScrollPosition(edge: .bottom)
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Off while the thread first loads, so an old conversation does not animate in all at once.
    @State private var animated = false
    /// Counts sends, to bounce the send arrow.
    @State private var sent = 0
    /// True when the reader has scrolled well above the newest message.
    @State private var awayFromBottom = false

    var body: some View {
        VStack(spacing: 0) {
            ChatStatusBar(state: state, session: model.session(sessionID), setMode: { chat.setMode($0) })
            Rectangle().fill(theme.border).frame(height: 1)
            thread
                // Pinned over the top of the thread, so it never makes the header or the thread grow.
                .overlay(alignment: .top) {
                    if !activity.isEmpty {
                        PinnedActivity(items: activity, stop: { chat.stop($0) }) { a in
                            withAnimation(motion(ChatMotion.soft)) { position.scrollTo(id: a.messageID, anchor: .center) }
                        }
                        .transition(.move(edge: .top).combined(with: .opacity))
                    }
                }
            Rectangle().fill(theme.border).frame(height: 1)
            footer
        }
        .task(id: sessionID) {
            await chat.load()
            try? await Task.sleep(for: .milliseconds(400))
            animated = true
        }
        .onAppear { focusSoon(); pasteMonitor.start { add($0) } }
        .onDisappear { pasteMonitor.stop() }
    }

    private func motion(_ a: Animation) -> Animation? { ChatMotion.play(a, reduceMotion) }
    private var threadMotion: Animation? { animated ? motion(ChatMotion.pop) : nil }

    private var state: ChatState { chat.state }
    private var activity: [ChatActivity] { state.exited ? [] : ChatActivity.running(in: state.messages, working: state.working) }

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
                        .equatable()
                        .padding(.top, isFirstOfRun(i) ? 10 : 2)
                        // Yours floats up from the input box; theirs pops in at the left.
                        .transition(m.role == .user
                            ? PopTransition(anchor: .bottomTrailing, scale: 0.5, rise: 64)
                            : PopTransition(anchor: .bottomLeading, scale: 0.8, rise: 12))
                }
                if state.typing {
                    // The typing bubble opens from its corner, and closes back into it.
                    TypingBubble().padding(.top, AppSpacing.lg)
                        .transition(PopTransition(anchor: .bottomLeading, scale: 0.2))
                }
            }
            .scrollTargetLayout()
            .animation(threadMotion, value: state.messages.map(\.id))
            .animation(threadMotion, value: state.typing)
            .padding(.horizontal, 18)
            .padding(.vertical, AppSpacing.xl)
        }
        // Start at the newest message and keep following it while it grows, but only for a
        // reader who is already at the bottom: scrolling up to read is never undone.
        .defaultScrollAnchor(.bottom)
        .scrollPosition($position)
        // A real scroll bar, and no rubber-banding when the thread is shorter than the pane.
        .scrollIndicators(.visible)
        .scrollBounceBehavior(.basedOnSize)
        .onScrollGeometryChange(for: Bool.self) { g in
            g.contentSize.height - (g.contentOffset.y + g.containerSize.height) > 160
        } action: { _, away in
            if away != awayFromBottom { withAnimation(motion(ChatMotion.quick)) { awayFromBottom = away } }
        }
        .overlay(alignment: .bottomTrailing) {
            if awayFromBottom {
                Button {
                    withAnimation(motion(ChatMotion.soft)) { position.scrollTo(edge: .bottom) }
                } label: {
                    Image(systemName: "arrow.down")
                        .font(.system(size: 13, weight: .semibold))
                        .frame(width: 32, height: 32)
                        .glassEffect(.regular.interactive(), in: .circle)
                }
                .buttonStyle(.plain)
                .padding(AppSpacing.page)
                .help("Jump to the latest message")
                .transition(.scale(scale: 0.6).combined(with: .opacity))
            }
        }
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
            VStack(spacing: AppSpacing.lg) {
                Image(systemName: "bolt.horizontal.circle").font(.largeTitle)
                Text("Could not open the conversation").font(AppFont.section)
                Text(message).foregroundStyle(.secondary).multilineTextAlignment(.center)
                HStack {
                    Button("Back") { model.back() }
                    Button("Retry") { Task { await chat.load() } }
                }
            }
            .padding(40)
        } else {
            ChatSpinner(color: .secondary, size: 18).padding(40)
        }
    }

    private var emptyThread: some View {
        VStack(spacing: AppSpacing.sm) {
            Image(systemName: "bubble.left.and.bubble.right")
                .font(.system(size: 44, weight: .light)).foregroundStyle(.tertiary)
            Text("Say something to start").font(.title3.weight(.semibold))
            Text("Return sends. Shift-Return adds a line. Drop in files or images to attach them.")
                .font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 60)
    }

    // MARK: Footer

    @ViewBuilder
    private var footer: some View {
        VStack(spacing: AppSpacing.md) {
            ForEach(state.permissions) { p in
                Group {
                    if p.isQuestion {
                        QuestionCard(permission: p, submit: { chat.answer(p, answers: $0) }, skip: { chat.answer(p, allow: false) })
                    } else {
                        PermissionCard(permission: p, allow: { chat.answer(p, allow: true) }, deny: { chat.answer(p, allow: false) })
                    }
                }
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
        .padding(.horizontal, AppSpacing.xxl)
        .padding(.vertical, AppSpacing.xl)
    }

    private var composer: some View {
        HStack(alignment: .bottom, spacing: AppSpacing.md) {
            Button { add(DraftAttachment.choose()) } label: {
                Image(systemName: "plus").font(.system(size: 15, weight: .semibold)).frame(width: 26, height: 26)
            }
            .buttonStyle(IconButtonStyle(tint: theme.muted))
            .help("Attach photos or files, or paste or drop them here")
            .accessibilityLabel("Attach")
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                if !attachments.isEmpty {
                    AttachmentStrip(items: attachments) { a in attachments.removeAll { $0.id == a.id } }
                        .padding(.top, AppSpacing.xs)
                }
                TextField(attachments.isEmpty ? "Message" : "Add a comment or send", text: $draft, axis: .vertical)
                    .textFieldStyle(.plain)
                    .lineLimit(1...8)
                    .focused($composing)
                    .focusEffectDisabled()
                    // Return sends; Shift-Return adds a line.
                    .onKeyPress(.return, phases: .down) { press in
                        if press.modifiers.contains(.shift) {
                            // Do not rely on the field's default, which sends or drops a shifted Return:
                            // put the newline in at the cursor ourselves.
                            if let editor = NSApp.keyWindow?.firstResponder as? NSTextView {
                                editor.insertNewlineIgnoringFieldEditor(nil)
                            } else {
                                draft += "\n"
                            }
                            return .handled
                        }
                        submit()
                        return .handled
                    }
            }
            .padding(.horizontal, AppSpacing.xxl)
            .padding(.vertical, 7)
            .frame(minHeight: ComposerMetrics.control, alignment: .leading)
            .frame(maxWidth: ComposerMetrics.maxWidth, alignment: .leading)
            .glassEffect(.regular, in: RoundedRectangle(cornerRadius: ChatMetrics.radius, style: .continuous))
            // The whole pill is a click target, not just the text line inside it.
            .contentShape(RoundedRectangle(cornerRadius: ChatMetrics.radius, style: .continuous))
            .onTapGesture { composing = true }
            .overlay(
                RoundedRectangle(cornerRadius: ChatMetrics.radius, style: .continuous)
                    .strokeBorder(dropTargeted ? senderBlue : theme.text.opacity(composing ? 0.3 : 0.12), lineWidth: dropTargeted ? 2 : 1)
            )
            .animation(motion(ChatMotion.quick), value: composing)
            .animation(motion(ChatMotion.quick), value: dropTargeted)
            if state.working {
                Button { chat.interrupt() } label: {
                    Image(systemName: "stop.fill").font(.system(size: 10, weight: .bold)).frame(width: 26, height: 26)
                }
                // Solid and neutral, so Stop is never mistaken for the blue Send next to it.
                .buttonStyle(IconButtonStyle(tint: theme.background, fill: theme.text))
                .help(model.tip("Stop", "interrupt"))
                .accessibilityLabel("Stop")
                .transition(.scale(scale: 0.4).combined(with: .opacity))
            }
            Button { submit() } label: {
                Image(systemName: "arrow.up").font(.system(size: 14, weight: .bold)).frame(width: 26, height: 26)
                    .symbolEffect(.bounce, value: reduceMotion ? 0 : sent)
            }
            // Solid blue when there is something to send; a quiet grey disc while there is not.
            .buttonStyle(IconButtonStyle(tint: canSend ? .white : theme.muted, fill: canSend ? senderBlue : theme.text.opacity(0.12)))
            .disabled(!canSend)
            .help("Send (Return)")
            .accessibilityLabel("Send")
        }
        .onDrop(of: [.fileURL, .image], isTargeted: $dropTargeted) { providers in
            DraftAttachment.load(providers) { add($0) }
            return true
        }
        .onChange(of: composing) { _, on in
            // The text box's editor takes dropped files itself (it types their path); leave it
            // only text so a file dropped on the pill reaches the drop handler above.
            if on, let editor = NSApp.keyWindow?.firstResponder as? NSTextView { editor.registerForDraggedTypes([.string]) }
        }
        .animation(motion(ChatMotion.quick), value: state.working)
        .animation(motion(ChatMotion.quick), value: canSend)
    }

    private var canSend: Bool { !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !attachments.isEmpty }

    private func add(_ more: [DraftAttachment]) {
        attachments.append(contentsOf: more)
        composing = true
    }

    private func submit() {
        guard canSend else { return }
        chat.send(draft, attachments: attachments)
        draft = ""
        attachments = []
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
        HStack(spacing: AppSpacing.lg) {
            Image(systemName: state.exitCode == 0 ? "checkmark.circle" : "xmark.octagon")
            Text("The agent exited (code \(state.exitCode))")
            Spacer()
            Button("Back") { model.back() }
            Button("Reopen") { Task { await relaunch { try await model.reopen(sessionID) } } }
            Button("Retry") { Task { await relaunch { _ = try await model.client.post("/v1/sessions/\(sessionID)/retry", [:]) } } }
        }
        .padding(AppSpacing.lg)
        .background(theme.text.opacity(0.07), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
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

private struct MessageRow: View, Equatable {
    @Environment(\.appTheme) private var theme
    let message: ChatMessage
    let first: Bool
    let last: Bool
    let showDelivered: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var mine: Bool { message.role == .user }

    /// A row redraws only when its own message changes, so a streaming reply does not re-parse and
    /// re-measure every bubble above it on each update. That is what keeps scrolling smooth.
    nonisolated static func == (a: MessageRow, b: MessageRow) -> Bool {
        a.message == b.message && a.first == b.first && a.last == b.last && a.showDelivered == b.showDelivered
    }

    /// Which parts have something to show. When it changes a bubble has just appeared (a reply's first
    /// words, a tool call), so the parts animate in even though the message itself was already there.
    private var shown: [Bool] {
        message.parts.map { $0.kind == .text ? !$0.text.isEmpty : $0.kind != .thinking }
    }

    var body: some View {
        if message.role == .system {
            Text(message.text)
                .font(AppFont.meta)
                .foregroundStyle(theme.bad)
                .multilineTextAlignment(.center)
                .frame(maxWidth: .infinity)
                .padding(.vertical, AppSpacing.sm)
        } else {
            VStack(alignment: mine ? .trailing : .leading, spacing: 3) {
                ForEach(MessageBlock.blocks(in: message.parts)) { block in
                    blockView(block)
                }
                if showDelivered {
                    Text("Delivered").font(AppFont.note).foregroundStyle(.secondary).padding(.trailing, AppSpacing.xs)
                        .transition(.opacity.combined(with: .move(edge: .top)))
                }
            }
            .animation(ChatMotion.play(ChatMotion.pop, reduceMotion), value: shown)
            .animation(ChatMotion.play(ChatMotion.quick, reduceMotion), value: showDelivered)
            .frame(maxWidth: .infinity, alignment: mine ? .trailing : .leading)
            .contextMenu {
                if !message.text.isEmpty {
                    Button("Copy", systemImage: "doc.on.doc") { copyToPasteboard(message.text) }
                }
            }
        }
    }

    /// The part whose bubble carries the message's tail.
    private var lastVisible: Int {
        message.parts.lastIndex { ($0.kind == .text && !$0.text.isEmpty) } ?? -1
    }

    @ViewBuilder
    private func blockView(_ block: MessageBlock) -> some View {
        switch block {
        case .part(let i):
            partView(message.parts[i], tail: last && i == lastVisible)
        case .group(let group):
            ToolGroupView(group: group)
                .transition(PopTransition(anchor: .bottomLeading, scale: 0.85, rise: 8))
        }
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
            // Tool calls are drawn as groups (see MessageBlock), never on their own.
            EmptyView()
        case .image:
            ImageBubble(part: part)
                .transition(PopTransition(anchor: .bottomTrailing, scale: 0.8, rise: 10))
        case .file:
            FileBubble(part: part)
                .transition(PopTransition(anchor: .bottomTrailing, scale: 0.8, rise: 10))
        case .thinking:
            EmptyView()
        }
    }

    private func textView(_ text: String, tail: Bool) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            ForEach(Array(ChatText.segments(text).enumerated()), id: \.offset) { _, seg in
                if seg.code {
                    CodeBlock(text: seg.text, fill: (mine ? Color.white : theme.text).opacity(0.14))
                } else {
                    MarkdownText(text: seg.text).textSelection(.enabled)
                }
            }
        }
        .foregroundStyle(mine ? Color.white : theme.text)
        .padding(.horizontal, AppSpacing.xxl)
        .padding(.vertical, 9)
        .background(bubble(tail: tail))
        .modifier(BubbleWidth(max: ChatMetrics.maxWidth, trailing: mine))
    }

    private func bubble(tail: Bool) -> some View {
        // The bubble that ends a run squares off the corner next to its sender, like a speech tail.
        let r = ChatMetrics.radius
        let small: CGFloat = tail ? 4 : r
        return UnevenRoundedRectangle(
            topLeadingRadius: r, bottomLeadingRadius: mine ? r : small,
            bottomTrailingRadius: mine ? small : r, topTrailingRadius: r, style: .continuous)
            .fill(mine ? senderBlue : theme.text.opacity(0.1))
    }

}

/// Inline markdown (bold, italics, code, links) with line breaks kept; falls back to plain text.
/// Every surface that shows prose goes through here, so inline code and links look the same everywhere:
/// code is monospaced on a faint tint, and links are underlined.
func inlineMarkdown(_ text: String) -> AttributedString {
    let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
    var out = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
    for run in out.runs {
        if let intent = run.inlinePresentationIntent, intent.contains(.code) {
            out[run.range].font = .system(.callout, design: .monospaced)
            out[run.range].backgroundColor = Color.primary.opacity(0.12)
        }
        if run.link != nil {
            out[run.range].underlineStyle = .single
        }
    }
    return out
}

/// The chat's shared shape and width: every bubble, picture and code box uses these, so the thread has one radius and one line length.
enum ChatMetrics {
    /// Bubbles, pictures and file cards.
    static let radius: CGFloat = AppRadius.large
    /// Boxes inside a bubble or card: code, tool details, pasted-in drafts.
    static let inset: CGFloat = AppSpacing.lg
    /// The widest a bubble or detail box gets, about 70 characters of body text. Wider is harder to read.
    static let maxWidth: CGFloat = 560
    /// How wide the session name and provider line may run beside the header metrics before they truncate.
    static let identityMaxWidth: CGFloat = 260
}

/// The composer's controls: one diameter for the attach, stop and send buttons, and the pill is at
/// least as tall, so a single line of text sits level with them.
enum ComposerMetrics {
    static let control: CGFloat = 32
    /// The widest the composer pill gets, about 90 characters of typing. On a wide window it stays
    /// centred in the footer instead of stretching to the window edge.
    static let maxWidth: CGFloat = 720
}

/// Sizes a bubble to its content: as wide as the text wants, never wider than `max` or the room
/// there is. Text that fits on one line gives a snug bubble; longer text widens it up to the cap and
/// then wraps. A fixed frame can't do this, because a block inside (code) that asks for all the
/// width would pull the whole bubble out to the cap.
private struct BubbleWidth: ViewModifier {
    let max: CGFloat
    let trailing: Bool

    func body(content: Content) -> some View {
        BubbleLayout(max: max, trailing: trailing) { content }
    }
}

private struct BubbleLayout: Layout {
    let max: CGFloat
    let trailing: Bool

    private func width(_ subviews: Subviews, _ proposal: ProposedViewSize) -> CGFloat {
        let ideal = subviews.first?.sizeThatFits(.unspecified).width ?? 0
        return Swift.min(ideal, max, proposal.width ?? max)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let sub = subviews.first else { return .zero }
        let w = width(subviews, proposal)
        return CGSize(width: w, height: sub.sizeThatFits(ProposedViewSize(width: w, height: nil)).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let sub = subviews.first else { return }
        let w = Swift.min(width(subviews, proposal), bounds.width)
        let size = sub.sizeThatFits(ProposedViewSize(width: w, height: nil))
        sub.place(at: CGPoint(x: trailing ? bounds.maxX - w : bounds.minX, y: bounds.minY),
                  proposal: ProposedViewSize(width: w, height: size.height))
    }
}

private struct ToolRow: View {
    @Environment(\.appTheme) private var theme
    let part: ChatPart
    @State private var open = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Button { withAnimation(ChatMotion.play(ChatMotion.soft, reduceMotion)) { open.toggle() } } label: {
                HStack(spacing: AppSpacing.sm) {
                    ZStack {
                        if part.done {
                            Image(systemName: part.isError ? "xmark.circle.fill" : "checkmark.circle.fill")
                                .foregroundStyle(part.isError ? theme.bad : theme.good)
                                .transition(.scale(scale: 0.3).combined(with: .opacity))
                        } else {
                            ChatSpinner(color: theme.muted)
                                .transition(.opacity)
                        }
                    }
                    .animation(ChatMotion.play(ChatMotion.pop, reduceMotion), value: part.done)
                    Text(part.tool).fontWeight(.semibold).foregroundStyle(part.done && part.isError ? theme.bad : theme.text)
                    if !part.summary.isEmpty {
                        Text(part.summary).font(AppFont.codeMeta).foregroundStyle(theme.muted).lineLimit(1)
                    }
                    Image(systemName: open ? "chevron.up" : "chevron.down").font(AppFont.note).foregroundStyle(.tertiary)
                }
                .font(AppFont.meta)
                .padding(.horizontal, AppSpacing.lg)
                .padding(.vertical, 5)
                .background(theme.text.opacity(0.07), in: Capsule())
            }
            .buttonStyle(.plain)
            if open {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    if let fields = ToolDetail.fields(part.input) {
                        ForEach(Array(fields.enumerated()), id: \.offset) { _, f in field(f.label, f.value, mono: f.mono) }
                    } else if !part.input.isEmpty {
                        field("Input", part.input, mono: true)
                    }
                    if !part.result.isEmpty {
                        field(part.isError ? "Error" : "Result", ToolDetail.result(part.result), mono: true, error: part.isError)
                    } else if !part.done {
                        Label("Running…", systemImage: "ellipsis").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                    if part.input.isEmpty && part.result.isEmpty && part.done {
                        Text("Nothing to show").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                    if !part.toolID.isEmpty {
                        Text("ID \(part.toolID)").font(.caption2.monospaced()).foregroundStyle(.tertiary).textSelection(.enabled)
                    }
                }
                .padding(AppSpacing.lg)
                .frame(maxWidth: ChatMetrics.maxWidth, alignment: .leading)
                .background(theme.text.opacity(0.05), in: RoundedRectangle(cornerRadius: ChatMetrics.inset, style: .continuous))
                .transition(.opacity.combined(with: .scale(scale: 0.96, anchor: .top)))
            }
        }
    }

    /// A small caption over a value; code-like values sit in a scrollable monospaced box with a copy button.
    private func field(_ title: String, _ text: String, mono: Bool, error: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(title.uppercased()).font(.caption2.weight(.semibold)).foregroundStyle(error ? theme.bad : theme.muted)
                Spacer()
                if mono {
                    Button { copyToPasteboard(text) } label: { Image(systemName: "doc.on.doc") }
                        .buttonStyle(.plain).foregroundStyle(.tertiary).font(AppFont.note).help("Copy")
                }
            }
            if mono {
                ScrollView {
                    Text(text).font(AppFont.codeMeta).textSelection(.enabled)
                        .foregroundStyle(error ? theme.bad : theme.text)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(AppSpacing.md)
                }
                .frame(maxHeight: 180)
                .fixedSize(horizontal: false, vertical: text.count < 400 && text.filter { $0 == "\n" }.count < 8)
                .background(theme.text.opacity(0.06), in: RoundedRectangle(cornerRadius: ChatMetrics.inset, style: .continuous))
            } else {
                Text(text).font(AppFont.body).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }
}

/// Consecutive tool calls as one unit. Two or more get a header with the summary, the overall state and
/// a toggle; the calls sit under it, indented. A lone call is just its row. The list is open by default
/// and the header only appears with the second call, so a group that is streaming in never flips
/// between hidden and shown.
private struct ToolGroupView: View {
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let group: ToolGroup
    @State private var collapsed = false

    private var nested: Bool { group.calls.count > 1 }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            if nested { header }
            if !nested || !collapsed {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    ForEach(Array(group.calls.enumerated()), id: \.offset) { _, call in
                        ToolRow(part: call)
                    }
                }
                .padding(.leading, nested ? 14 : 0)
            }
        }
    }

    private var header: some View {
        Button { withAnimation(ChatMotion.play(ChatMotion.soft, reduceMotion)) { collapsed.toggle() } } label: {
            HStack(spacing: AppSpacing.sm) {
                statusIcon
                Text(group.summary).fontWeight(.semibold).lineLimit(1)
                Text("\(group.calls.count) operations").font(AppFont.meta).foregroundStyle(theme.muted)
                    .lineLimit(1)
                if group.runningCount > 0 {
                    Text("\(group.runningCount) running").font(AppFont.meta).foregroundStyle(theme.muted)
                }
                if group.failedCount > 0 {
                    Text("\(group.failedCount) failed").font(AppFont.meta).foregroundStyle(theme.bad)
                }
                Image(systemName: collapsed ? "chevron.down" : "chevron.up").font(AppFont.note).foregroundStyle(.tertiary)
            }
            .font(AppFont.meta)
            .padding(.horizontal, AppSpacing.lg)
            .padding(.vertical, 5)
            .background(theme.text.opacity(0.07), in: Capsule())
        }
        .buttonStyle(.plain)
        .help(collapsed ? "Show the \(group.calls.count) tool calls" : "Hide the tool calls")
        .accessibilityLabel("\(group.summary), \(group.calls.count) operations")
        .accessibilityValue(collapsed ? "Collapsed" : "Expanded")
    }

    /// The overall state: a spinner while any call runs, else a red cross when one failed, else a green tick.
    @ViewBuilder
    private var statusIcon: some View {
        switch group.state {
        case .running:
            ChatSpinner(color: theme.muted)
        case .failed:
            Image(systemName: "xmark.circle.fill").foregroundStyle(theme.bad)
        case .completed:
            Image(systemName: "checkmark.circle.fill").foregroundStyle(theme.good)
        }
    }
}

/// A small spinner drawn in SwiftUI. The system `ProgressView` is an AppKit progress indicator, and
/// inside a bubble that is scaling in (or a row that is being laid out) it can render at a wildly wrong
/// size, blowing up over the thread. A plain rotating arc has no such view to misbehave.
private struct ChatSpinner: View {
    var color: Color
    var size: CGFloat = 10

    var body: some View {
        TimelineView(.animation) { context in
            let t = context.date.timeIntervalSinceReferenceDate
            Circle()
                .trim(from: 0.0, to: 0.75)
                .stroke(color, style: StrokeStyle(lineWidth: 1.5, lineCap: .round))
                .rotationEffect(.degrees((t * 360).truncatingRemainder(dividingBy: 360)))
                .frame(width: size, height: size)
        }
        .frame(width: size + 2, height: size + 2)
        .fixedSize()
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
            .padding(.horizontal, AppSpacing.xxl)
            .padding(.vertical, AppSpacing.xl)
            .background(
                UnevenRoundedRectangle(topLeadingRadius: ChatMetrics.radius, bottomLeadingRadius: 4, bottomTrailingRadius: ChatMetrics.radius, topTrailingRadius: ChatMetrics.radius, style: .continuous)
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
        HStack(spacing: AppSpacing.lg) {
            Image(systemName: "hand.raised.fill").foregroundStyle(theme.wait)
            VStack(alignment: .leading, spacing: 1) {
                Text("Wants to use \(permission.tool)").fontWeight(.semibold)
                if !permission.summary.isEmpty {
                    Text(permission.summary).font(AppFont.codeMeta).foregroundStyle(theme.muted).lineLimit(2)
                }
            }
            Spacer()
            Button("Deny", action: deny).buttonStyle(.bordered)
            Button("Allow", action: allow).buttonStyle(.borderedProminent).tint(senderBlue)
        }
        .padding(AppSpacing.lg)
        .background(theme.wait.opacity(0.14), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
    }
}

// MARK: - Questions from the agent

/// An agent asking the user something: each question with its options to pick from, and a field
/// for an answer of one's own. Sending is possible once every question has an answer.
private struct QuestionCard: View {
    @Environment(\.appTheme) private var theme
    let permission: ChatPermission
    let submit: ([String: String]) -> Void
    let skip: () -> Void
    @State private var answers = ChatAnswers()
    @State private var typed: [String: String] = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "questionmark.bubble.fill").foregroundStyle(senderBlue)
                Text(permission.questions.count > 1 ? "A few questions" : "A question").fontWeight(.semibold)
                Spacer()
                Button("Skip", action: skip).buttonStyle(.borderless).foregroundStyle(theme.muted)
            }
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                    ForEach(permission.questions, id: \.question) { q in question(q) }
                }
            }
            .frame(maxHeight: 340)
            HStack {
                Spacer()
                Button("Send answers") { submit(answers.reply(for: permission.questions)) }
                    .buttonStyle(.borderedProminent)
                    .tint(senderBlue)
                    .disabled(!answers.complete(for: permission.questions))
            }
        }
        .padding(AppSpacing.xl)
        .background(senderBlue.opacity(0.1), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .appAnimation(AppMotion.select, value: answers)
    }

    private func question(_ q: ChatQuestion) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(spacing: AppSpacing.sm) {
                if !q.header.isEmpty {
                    Text(q.header).font(.caption2.weight(.semibold)).foregroundStyle(senderBlue)
                        .padding(.horizontal, 7).padding(.vertical, AppSpacing.hairline)
                        .background(senderBlue.opacity(0.15), in: Capsule())
                }
                Text(q.question).fontWeight(.medium).fixedSize(horizontal: false, vertical: true)
            }
            if q.multiSelect { Text("Pick any that apply").font(AppFont.meta).foregroundStyle(theme.muted) }
            VStack(alignment: .leading, spacing: 5) {
                ForEach(q.options, id: \.label) { o in option(q, o) }
            }
            TextField(q.options.isEmpty ? "Your answer" : "Something else", text: Binding(
                get: { typed[q.question] ?? "" },
                set: { typed[q.question] = $0; answers.write(q, $0) }))
                .textFieldStyle(.plain)
                .padding(.horizontal, AppSpacing.lg).padding(.vertical, AppSpacing.sm)
                .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous).strokeBorder(theme.text.opacity(0.2), lineWidth: 1))
        }
    }

    private func option(_ q: ChatQuestion, _ o: ChatOption) -> some View {
        let on = answers.isPicked(q, o.label)
        return Button {
            answers.pick(q, o.label)
            if !q.multiSelect { typed[q.question] = "" }
        } label: {
            HStack(alignment: .top, spacing: AppSpacing.md) {
                Image(systemName: on ? (q.multiSelect ? "checkmark.square.fill" : "largecircle.fill.circle") : (q.multiSelect ? "square" : "circle"))
                    .foregroundStyle(on ? senderBlue : theme.muted)
                VStack(alignment: .leading, spacing: 1) {
                    Text(o.label)
                    if !o.detail.isEmpty && o.detail != o.label {
                        Text(o.detail).font(AppFont.meta).foregroundStyle(theme.muted).fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, AppSpacing.lg).padding(.vertical, AppSpacing.sm)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(on ? senderBlue.opacity(0.18) : theme.text.opacity(0.06), in: RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Header

/// The top of the conversation, like the header of a Messages thread: who this is and what it is
/// doing, how it decides whether to ask, and what the conversation has cost and filled so far.
private struct ChatStatusBar: View {
    @Environment(\.appTheme) private var theme
    let state: ChatState
    let session: Session?
    let setMode: (String) -> Void
    /// The daemon's model list, so the model row can show a model's name rather than its id.
    @State private var models: [JSON] = []
    /// The metric whose breakdown popover is open, if any.
    @State private var panel: MetricPanel?

    /// The two rows of the session toolbar. Row one is what the session is and what it has used;
    /// row two is the model it runs on and the controls that change how it runs.
    var body: some View {
        VStack(spacing: 0) {
            identityRow
            runtimeRow
        }
        .task { models = (try? await AppModel.shared.getJSON("/v1/models").list("models")) ?? [] }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.text.opacity(0.04))
        .overlay(alignment: .bottom) { Rectangle().fill(theme.border).frame(height: 1) }
        .appAnimation(AppMotion.expand, value: state.working)
    }

    // MARK: Row one: identity and resource metrics

    /// Identity and metrics sit side by side while there is room for both. Narrower than that, the
    /// metrics drop to their own line under the identity, so the name keeps its width and nothing overlaps.
    private var identityRow: some View {
        IdentityMetricsLayout(gap: AppSpacing.page, stackedGap: AppSpacing.sm, identityMax: ChatMetrics.identityMaxWidth) {
            identity
            metrics
        }
        .padding(.horizontal, AppSpacing.page)
        .padding(.top, AppSpacing.md)
        .padding(.bottom, AppSpacing.sm)
    }

    /// The session icon, name and provider line. The name truncates in the middle and keeps its full text as a tooltip.
    private var identity: some View {
        HStack(spacing: AppSpacing.md) {
            sessionIcon
            VStack(alignment: .leading, spacing: 1) {
                Text(sessionName)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .help(sessionName)
                if !metadata.isEmpty {
                    Text(metadata)
                        .font(AppFont.codeMeta)
                        .foregroundStyle(theme.muted)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .help(metadata)
                }
            }
        }
    }

    /// Cost, tokens and context as one run of native-looking figures separated by hairlines.
    /// Each opens a small popover with its breakdown.
    private var metrics: some View {
        HStack(spacing: 0) {
            metric("Cost", ChatFormat.cost(state.costUSD), panel: .cost, help: "Cost of this conversation at list prices")
            separator
            if state.usage.total > 0 {
                metric("Tokens", ChatFormat.tokens(state.usage.total), panel: .tokens, help: "Tokens used in this conversation")
                separator
            }
            if let f = ChatFormat.contextFraction(used: state.context, window: state.contextWindow), state.context > 0 {
                contextMetric(f)
            } else {
                metric("Context", "—", panel: .context, help: "Context window usage")
            }
        }
    }

    private var separator: some View {
        Rectangle().fill(theme.border).frame(width: 1, height: 14).padding(.horizontal, AppSpacing.xl)
    }

    private func metric(_ label: String, _ value: String, panel p: MetricPanel, help: String) -> some View {
        Button { panel = panel == p ? nil : p } label: {
            HStack(spacing: 5) {
                Text(label).font(AppFont.meta).foregroundStyle(theme.muted)
                Text(value).font(AppFont.label).monospacedDigit()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help)
        .accessibilityLabel(label)
        .accessibilityValue(value)
        .popover(isPresented: binding(p), arrowEdge: .top) { detail(for: p) }
    }

    private func contextMetric(_ f: Double) -> some View {
        Button { panel = panel == .context ? nil : .context } label: {
            HStack(spacing: AppSpacing.sm) {
                Text("Context").font(AppFont.meta).foregroundStyle(theme.muted)
                Capsule().fill(theme.text.opacity(0.12)).frame(width: 36, height: 4)
                    .overlay(alignment: .leading) {
                        Capsule().fill(f > 0.85 ? theme.bad : (f > 0.6 ? theme.wait : theme.accent))
                            .frame(width: max(3, 36 * f), height: 4)
                    }
                Text("\(Int(((1 - f) * 100).rounded()))% left").font(AppFont.label).monospacedDigit()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("\(ChatFormat.tokens(state.context)) of \(ChatFormat.tokens(state.contextWindow)) tokens in the context window")
        .accessibilityLabel("Context")
        .accessibilityValue("\(Int(((1 - f) * 100).rounded())) percent left")
        .popover(isPresented: binding(.context), arrowEdge: .top) { detail(for: .context) }
    }

    private func binding(_ p: MetricPanel) -> Binding<Bool> {
        Binding(get: { panel == p }, set: { if !$0 { panel = nil } })
    }

    // MARK: Row two: model and runtime controls

    private var runtimeRow: some View {
        HStack(alignment: .center, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.md) {
                avatar
                Text(title)
                    .font(.callout.weight(.semibold))
                    .lineLimit(1)
                    .truncationMode(.tail)
                HStack(spacing: 5) {
                    Circle().fill(tone).frame(width: 6, height: 6)
                    Text(statusText).font(AppFont.meta).foregroundStyle(theme.muted)
                    if state.working {
                        ChatSpinner(color: theme.muted, size: 9)
                    }
                }
                .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: AppSpacing.sm) {
                chromeControl
                overviewControl
                if !state.permissionMode.isEmpty { modeMenu }
            }
            .fixedSize(horizontal: true, vertical: false)
            // The controls keep their width; the model name and status give way first.
            .layoutPriority(1)
        }
        .padding(.horizontal, AppSpacing.page)
        .padding(.bottom, AppSpacing.md)
        .padding(.top, AppSpacing.hairline)
    }

    // MARK: Identity

    private var sessionName: String {
        guard let s = session, !s.name.isEmpty else { return "Conversation" }
        return s.name
    }

    /// Provider, repository and branch, in the order a developer scans for them.
    private var metadata: String {
        guard let s = session else { return "" }
        return [s.tool.capitalized, s.repo, s.branch].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var sessionIcon: some View {
        Group {
            if let logo = AgentLogo.image(for: session?.tool ?? "") {
                Image(nsImage: logo).renderingMode(.template).resizable().scaledToFit()
            } else {
                Image(systemName: "square.stack.3d.up")
            }
        }
        .frame(width: 16, height: 16)
        .foregroundStyle(theme.muted)
    }

    /// The model is what the conversation is with, shown by the name the model picker uses.
    private var title: String {
        let id = modelName
        if !id.isEmpty {
            if let m = models.first(where: { $0.str("id") == id }) { return ModelChoice.label(m) }
            return id
        }
        guard let s = session else { return "Conversation" }
        return s.tool.isEmpty ? "Conversation" : s.tool.capitalized
    }

    private var modelName: String { state.model.isEmpty ? (session?.model ?? "") : state.model }

    private var statusText: String {
        if state.exited { return "Exited" }
        if !state.permissions.isEmpty { return "Waiting for you" }
        return state.working ? "Working" : "Ready"
    }

    private var tone: Color {
        if state.exited { return theme.muted }
        if !state.permissions.isEmpty { return theme.wait }
        return state.working ? theme.accent : theme.good
    }

    private var avatar: some View {
        ZStack {
            Circle().fill(LinearGradient(colors: [tone.opacity(0.85), tone.opacity(0.55)], startPoint: .top, endPoint: .bottom))
            if let logo = AgentLogo.image(for: session?.tool ?? "") {
                Image(nsImage: logo).renderingMode(.template).resizable().scaledToFit()
                    .frame(width: 12, height: 12).foregroundStyle(.white)
            } else {
                Text(String(title.prefix(1)).uppercased())
                    .font(.system(size: 10, weight: .semibold, design: .rounded)).foregroundStyle(.white)
            }
        }
        .frame(width: 20, height: 20)
    }

    // MARK: Runtime controls

    /// Opens the session overview: git status, pull requests, CI, worktree and this session's analytics.
    @ViewBuilder
    private var overviewControl: some View {
        if session != nil {
            Button { AppModel.shared.back() } label: {
                HeaderControl { HStack(spacing: 5) {
                    Image(systemName: "rectangle.grid.1x2").font(AppFont.meta)
                    Text("Overview").fontWeight(.medium)
                } }
            }
            .buttonStyle(.plain)
            .help(AppModel.shared.tip("Session overview: git status, pull requests, CI, worktree and analytics", "back"))
            .accessibilityLabel("Session overview")
        }
    }

    /// Claude in Chrome: lets Claude drive the browser. Only Claude has it. Switching restarts
    /// Claude on the same conversation, so the help text says so.
    @ViewBuilder
    private var chromeControl: some View {
        if let s = session, s.tool == "claude" {
            Button { AppModel.shared.setChrome(s.id, on: !s.chrome) } label: {
                HeaderControl(active: s.chrome, tint: s.chrome ? senderBlue : nil) { HStack(spacing: 5) {
                    Image(systemName: "globe").font(AppFont.meta)
                    Text("Chrome").fontWeight(.medium)
                } }
            }
            .buttonStyle(.plain)
            .help(s.chrome ? "Claude can use your Chrome browser. Click to turn off; Claude restarts on this conversation."
                           : "Let Claude use your Chrome browser (Claude in Chrome). Claude restarts on this conversation.")
            .accessibilityLabel("Claude in Chrome")
            .accessibilityValue(s.chrome ? "On" : "Off")
        }
    }

    /// How the agent decides whether to ask before a tool runs, changeable on the spot.
    private var modeMenu: some View {
        Menu {
            ForEach(ChatFormat.modes, id: \.id) { m in
                Button { setMode(m.id) } label: {
                    Label {
                        Text("\(ChatFormat.mode(m.id)) — \(m.detail)")
                    } icon: {
                        if m.id == state.permissionMode { Image(systemName: "checkmark") }
                    }
                }
            }
        } label: {
            HeaderControl { HStack(spacing: 5) {
                Image(systemName: "hand.raised.fill").font(AppFont.meta)
                Text(ChatFormat.mode(state.permissionMode)).fontWeight(.medium)
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 8, weight: .semibold)).foregroundStyle(theme.muted)
            } }
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Permission mode: \(ChatFormat.mode(state.permissionMode)). Click to change how it decides whether to ask.")
        .accessibilityLabel("Permission mode")
        .accessibilityValue(ChatFormat.mode(state.permissionMode))
    }

    // MARK: Breakdown popovers

    @ViewBuilder
    private func detail(for p: MetricPanel) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            switch p {
            case .cost:
                Text("Session cost").font(AppFont.section)
                detailRow("Total", ChatFormat.cost(state.costUSD))
                if !modelName.isEmpty { detailRow("Model", title) }
                Text("The agent reports one total for this conversation, so cost is not split by input, output or cache.")
                    .font(AppFont.meta).foregroundStyle(theme.muted).fixedSize(horizontal: false, vertical: true)
            case .tokens:
                Text("Tokens").font(AppFont.section)
                let u = state.usage
                detailRow("Input", ChatFormat.tokens(u.input))
                detailRow("Output", ChatFormat.tokens(u.output))
                detailRow("Cache read", ChatFormat.tokens(u.cacheRead))
                detailRow("Cache write", ChatFormat.tokens(u.cacheCreate))
                Divider()
                detailRow("Total", ChatFormat.tokens(u.total))
            case .context:
                Text("Context window").font(AppFont.section)
                let used = state.context
                let window = state.contextWindow
                detailRow("Capacity", ChatFormat.tokens(window))
                detailRow("Used", ChatFormat.tokens(used))
                detailRow("Remaining", ChatFormat.tokens(max(0, window - used)))
                if let f = ChatFormat.contextFraction(used: used, window: window) {
                    detailRow("Utilization", "\(Int((f * 100).rounded()))%")
                }
            }
        }
        .padding(AppSpacing.xl)
        .frame(width: 260, alignment: .leading)
    }

    private func detailRow(_ label: String, _ value: String) -> some View {
        HStack {
            Text(label).foregroundStyle(theme.muted)
            Spacer(minLength: 12)
            Text(value).fontWeight(.medium).monospacedDigit()
        }
        .font(AppFont.body)
    }
}

/// The metric breakdowns the session toolbar can open.
private enum MetricPanel: Hashable { case cost, tokens, context }

/// A runtime control in the session toolbar: one height, one radius, a subtle hover surface.
private struct HeaderControl<Content: View>: View {
    @Environment(\.appTheme) private var theme
    var active = false
    var tint: Color?
    @State private var hovering = false
    @ViewBuilder var content: Content

    init(active: Bool = false, tint: Color? = nil, @ViewBuilder content: () -> Content) {
        self.active = active
        self.tint = tint
        self.content = content()
    }

    var body: some View {
        content
            .font(AppFont.body)
            .foregroundStyle(tint ?? theme.text)
            .padding(.horizontal, AppSpacing.md)
            .frame(height: 24)
            .background(
                theme.text.opacity(active ? 0.16 : (hovering ? 0.12 : 0.07)),
                in: RoundedRectangle(cornerRadius: AppRadius.control, style: .continuous)
            )
            .contentShape(RoundedRectangle(cornerRadius: AppRadius.control, style: .continuous))
            .onHover { hovering = $0 }
            .appAnimation(AppMotion.hover, value: hovering)
    }
}

// MARK: - Pinned activity

/// Subagents and commands that are running, pinned under the header like Messages pins
/// conversations: small capsules that appear while there is something going and leave when
/// it is done. Click one for its details and to stop it, or to jump to where it started.
private struct PinnedActivity: View {
    @Environment(\.appTheme) private var theme
    let items: [ChatActivity]
    let stop: (ChatActivity) -> Void
    let open: (ChatActivity) -> Void
    @State private var shown: String?

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: AppSpacing.md) {
                ForEach(items) { a in capsule(a).transition(.scale(scale: 0.8).combined(with: .opacity)) }
            }
            .padding(.horizontal, AppSpacing.xxl).padding(.vertical, AppSpacing.sm)
        }
        .background(.regularMaterial)
        .overlay(alignment: .bottom) { Rectangle().fill(theme.border).frame(height: 1) }
        .appAnimation(AppMotion.expand, value: items.map(\.id))
    }

    private func label(_ a: ChatActivity) -> String {
        a.kind == .subagent ? "Subagent" : (a.background ? "Background command" : "Command")
    }

    private func capsule(_ a: ChatActivity) -> some View {
        HStack(spacing: 0) {
            Button { shown = a.id } label: {
                HStack(spacing: AppSpacing.sm) {
                    ChatSpinner(color: theme.muted, size: 9)
                    Image(systemName: a.kind == .subagent ? "person.2.fill" : "terminal.fill")
                        .font(AppFont.note).foregroundStyle(theme.muted)
                    Text(a.title).lineLimit(1).truncationMode(.tail).frame(maxWidth: 220, alignment: .leading)
                }
                .padding(.leading, AppSpacing.lg).padding(.vertical, 5)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("\(label(a)): \(a.title). Click for details.")
            .accessibilityLabel("\(label(a)) running: \(a.title)")
            Button { stop(a) } label: {
                Image(systemName: "xmark.circle.fill").font(AppFont.meta).foregroundStyle(theme.muted)
                    .padding(.horizontal, AppSpacing.md).padding(.vertical, 5).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(a.background ? "Ask the agent to stop this command" : "Stop")
            .accessibilityLabel("Stop \(a.title)")
        }
        .font(AppFont.meta)
        .background(.regularMaterial, in: Capsule())
        .overlay(Capsule().strokeBorder(theme.text.opacity(0.12), lineWidth: 0.5))
        .popover(isPresented: Binding(get: { shown == a.id }, set: { if !$0 { shown = nil } }), arrowEdge: .bottom) {
            ProcessDetail(activity: a, kind: label(a),
                          stop: { stop(a); shown = nil },
                          reveal: { shown = nil; open(a) })
        }
    }
}

/// What one running subagent or command is: what it was given, with buttons to stop it or to
/// find it in the thread.
private struct ProcessDetail: View {
    @Environment(\.appTheme) private var theme
    let activity: ChatActivity
    let kind: String
    let stop: () -> Void
    let reveal: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(spacing: AppSpacing.md) {
                ChatSpinner(color: theme.muted, size: 14)
                VStack(alignment: .leading, spacing: 1) {
                    Text(activity.title).font(AppFont.section).lineLimit(2)
                    Text("\(kind) · running").font(AppFont.meta).foregroundStyle(theme.muted)
                }
            }
            if let fields = ToolDetail.fields(activity.input), !fields.isEmpty {
                ForEach(Array(fields.enumerated()), id: \.offset) { _, f in
                    VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                        Text(f.label.uppercased()).font(.caption2.weight(.semibold)).foregroundStyle(theme.muted)
                        Text(f.value).font(f.mono ? .system(.caption, design: .monospaced) : .callout)
                            .textSelection(.enabled).lineLimit(8)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            if !activity.shellID.isEmpty {
                Text("ID \(activity.shellID)").font(AppFont.codeMeta).foregroundStyle(theme.muted)
            }
            HStack {
                Button("Show in thread", action: reveal)
                Spacer()
                Button(activity.background ? "Ask to stop" : "Stop", role: .destructive, action: stop)
                    .buttonStyle(.borderedProminent).tint(theme.bad)
            }
        }
        .padding(AppSpacing.xxl)
        .frame(width: 340)
    }
}

/// Places the identity and the metrics side by side while both fit at their natural size, and
/// stacks the metrics under the identity otherwise. One measuring pass with no duplicate view
/// trees, unlike `ViewThatFits`, which lays out every alternative on each layout pass.
struct IdentityMetricsLayout: Layout {
    var gap: CGFloat
    var stackedGap: CGFloat
    var identityMax: CGFloat

    private func sizes(_ subviews: Subviews) -> (identity: CGSize, metrics: CGSize) {
        var i = subviews[0].sizeThatFits(.unspecified)
        i.width = min(i.width, identityMax)
        return (i, subviews[1].sizeThatFits(.unspecified))
    }

    private func sideBySide(_ s: (identity: CGSize, metrics: CGSize), width: CGFloat?) -> Bool {
        guard let width else { return true }
        return s.identity.width + gap + s.metrics.width <= width
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard subviews.count == 2 else { return .zero }
        let s = sizes(subviews)
        if sideBySide(s, width: proposal.width) {
            return CGSize(width: s.identity.width + gap + s.metrics.width, height: max(s.identity.height, s.metrics.height))
        }
        let w = proposal.width ?? s.identity.width
        return CGSize(width: w, height: s.identity.height + stackedGap + s.metrics.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard subviews.count == 2 else { return }
        let s = sizes(subviews)
        if sideBySide(s, width: bounds.width) {
            let h = max(s.identity.height, s.metrics.height)
            subviews[0].place(at: CGPoint(x: bounds.minX, y: bounds.minY + (h - s.identity.height) / 2), anchor: .topLeading,
                              proposal: ProposedViewSize(width: s.identity.width, height: s.identity.height))
            subviews[1].place(at: CGPoint(x: bounds.maxX - s.metrics.width, y: bounds.minY + (h - s.metrics.height) / 2), anchor: .topLeading,
                              proposal: ProposedViewSize(s.metrics))
        } else {
            subviews[0].place(at: bounds.origin, anchor: .topLeading, proposal: ProposedViewSize(width: bounds.width, height: s.identity.height))
            subviews[1].place(at: CGPoint(x: bounds.minX, y: bounds.minY + s.identity.height + stackedGap), anchor: .topLeading,
                              proposal: ProposedViewSize(s.metrics))
        }
    }
}
