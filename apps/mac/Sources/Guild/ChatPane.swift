import AgentKit
import AppKit
import SwiftUI

/// Owns one chat session's thread: a snapshot from the daemon, then the numbered changes the
/// app's event stream hands over. A change that skips a number, or comes from a restarted agent,
/// triggers a fresh snapshot.
@MainActor
final class ChatController: ObservableObject {
    @Published private(set) var state = ChatState() {
        didSet {
            activity = ChatActivity.running(in: state)
            blocks = Dictionary(zip(state.messages.map(\.id), MessageBlock.thread(state.messages)), uniquingKeysWith: { a, _ in a })
        }
    }
    /// What each message draws, by message id: its parts, with the tool calls of consecutive messages joined into
    /// one group. Worked out once per change to the thread rather than per redraw.
    private(set) var blocks: [String: [MessageBlock]] = [:]
    /// What the agent has running, worked out once per change to the thread rather than per redraw.
    private(set) var activity: [ChatActivity] = []
    @Published private(set) var loadError: String?
    let sessionID: String
    private let client: DaemonClient
    private var loading = false
    /// Holds back the copies of a streamed message so the thread redraws a few times a second.
    private var coalescer = ChatCoalescer()
    /// Applies the held copies once they are due.
    private var flushTask: Task<Void, Never>?
    /// True while a page of older or newer messages is on its way.
    @Published private(set) var paging = false

    init(sessionID: String, client: DaemonClient) {
        self.sessionID = sessionID
        self.client = client
    }

    deinit { flushTask?.cancel() }

    /// Fetches the newest messages (the thread holds a sliding window, see `ChatState.windowCap`). Changes that arrive meanwhile are held and applied after it.
    func load() async {
        if loading { return }
        loading = true
        defer { loading = false }
        do {
            let snap = try await client.json("GET", "/v1/sessions/\(sessionID)/chat?limit=\(ChatState.initialLimit)") as? JSON ?? [:]
            loadError = nil
            if state.load(snap) == .gap { Task { await load() } }
        } catch {
            loadError = (error as? DaemonError)?.description ?? error.localizedDescription
        }
    }

    /// Loads the page before the first message held. Returns the id that was first, so the view
    /// can keep the reader's place on it, or nil when nothing was added.
    func loadOlder() async -> String? {
        guard !loading, !paging, state.hasOlder, let first = state.messages.first?.id else { return nil }
        paging = true
        defer { paging = false }
        guard let page = await fetchPage("before", first), page.str("epoch") == state.epoch, state.messages.first?.id == first else { return nil }
        return state.prepend(page) ? first : nil
    }

    /// Loads the page after the last message held. Returns the id that was last, or nil.
    func loadNewer() async -> String? {
        guard !loading, !paging, state.hasNewer, let last = state.messages.last?.id else { return nil }
        paging = true
        defer { paging = false }
        guard let page = await fetchPage("after", last), page.str("epoch") == state.epoch, state.messages.last?.id == last else { return nil }
        let stale = state.appendNewer(page)
        if stale { Task { await load() } }
        return last
    }

    private func fetchPage(_ direction: String, _ id: String) async -> JSON? {
        let q = id.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? id
        return try? await client.json("GET", "/v1/sessions/\(sessionID)/chat/messages?\(direction)=\(q)&limit=\(ChatState.pageSize)") as? JSON
    }

    /// Back to the live end of a thread that was scrolled away from it.
    func jumpToLatest() async {
        if state.hasNewer { await load() }
    }

    /// One `chat` event from the daemon's stream.
    func receive(_ change: JSON) {
        apply(coalescer.take(change, at: Date()))
        scheduleFlush()
    }

    private func scheduleFlush() {
        guard flushTask == nil, let due = coalescer.due else { return }
        flushTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(max(0, due.timeIntervalSinceNow)))
            guard let self else { return }
            flushTask = nil
            apply(coalescer.flush())
        }
    }

    /// Applies changes to a copy of the thread and publishes it once.
    private func apply(_ changes: [JSON]) {
        guard !changes.isEmpty else { return }
        var next = state
        let gap = changes.reduce(false) { found, change in next.apply(change) == .gap || found }
        state = next
        if gap, !loading { Task { await load() } }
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
let senderBlue = Color(red: 0.04, green: 0.52, blue: 1.0)

/// The motion of the thread, in one place so it can be tuned. Everything is short, and a reader who
/// has asked the system to reduce motion gets no movement at all.
enum ChatMotion {
    /// A bubble landing in its spot: a quick spring with a little give, like Messages.
    static let pop = Animation.spring(response: 0.42, dampingFraction: 0.72)
    /// Things that change in place: a caption, a status icon, the Stop button. Shared selection timing.
    static let quick = AppMotion.select
    /// Things that open and close: a details panel, scrolling to the newest message. Shared expand timing.
    static let soft = AppMotion.expand

    static func play(_ a: Animation, _ reduce: Bool) -> Animation? { AppMotion.play(a, reduce: reduce) }
}

/// Scales (and optionally lifts) a view from a corner as it appears, and back into it as it goes.
struct PopTransition: Transition {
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
    @State private var picker = CommandPicker()
    @State private var pasteMonitor = PasteMonitor()
    @State private var position = ScrollPosition(edge: .bottom)
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Off while the thread first loads, so an old conversation does not animate in all at once.
    @State private var animated = false
    /// Counts sends, to bounce the send arrow.
    @State private var sent = 0
    /// Foreground commands that have run long enough to be pinned in the activity bar.
    @State private var settled: Set<String> = []

    var body: some View {
        VStack(spacing: 0) {
            SessionHeader(state: state, session: model.session(sessionID), setMode: { chat.setMode($0) })
            Rectangle().fill(theme.border).frame(height: 1)
            thread
                // Pinned over the top of the thread, so it never makes the header or the thread grow.
                .overlay(alignment: .top) {
                    if !pinned.isEmpty {
                        PinnedActivity(items: pinned, stop: { chat.stop($0) }) { a in
                            // A message that has left the window is not drawn, so there is nowhere to scroll.
                            guard state.messages.contains(where: { $0.id == a.messageID }) else { return }
                            withAnimation(motion(ChatMotion.soft)) { position.scrollTo(id: a.messageID, anchor: .center) }
                        }
                        .transition(.move(edge: .top).combined(with: .opacity))
                    }
                }
            Rectangle().fill(theme.border).frame(height: 1)
            footer
        }
        // A foreground command joins the bar only after it has run a while, so quick ones do not flash it.
        .task(id: activity.map(\.id)) {
            let ids = Set(activity.filter { !$0.background && $0.kind == .process }.map(\.id))
            guard !ids.isEmpty else { return }
            try? await Task.sleep(for: .seconds(3))
            guard !Task.isCancelled else { return }
            settled.formUnion(ids)
        }
        .task(id: sessionID) {
            settled = []
            await chat.load()
            try? await Task.sleep(for: .milliseconds(400))
            animated = true
        }
        .onAppear { focusSoon(); pasteMonitor.start(when: { model.splitPartner == nil || composing }) { add($0) } }
        .onDisappear { pasteMonitor.stop() }
    }

    private func motion(_ a: Animation) -> Animation? { ChatMotion.play(a, reduceMotion) }

    private var state: ChatState { chat.state }
    private var activity: [ChatActivity] { chat.activity }
    private var pinned: [ChatActivity] { ChatActivity.pinned(activity, settled: settled) }

    // MARK: Thread

    private var thread: some View {
        ChatThread(position: $position, rowsKey: state.messages.map(\.id), typing: state.typing, animated: animated,
                   hasOlder: state.loaded && state.hasOlder, hasNewer: state.hasNewer, paging: chat.paging,
                   loadOlder: { await pageOlder() }, loadNewer: { await pageNewer() },
                   jumpToLatest: { jumpToLatest() }) {
            if !state.loaded {
                loadingOrFailed
            } else if state.messages.isEmpty && !state.typing {
                emptyThread
            }
            if state.loaded && state.hasOlder {
                // The row keeps its space so the thread never moves, but spins only while a page loads:
                // an idle spinner up here would animate off screen for as long as the chat is open.
                Color.clear.frame(height: 16).padding(.vertical, 12)
                    .overlay { if chat.paging { ChatSpinner(color: .secondary, size: 14) } }
            }
            ForEach(Array(state.messages.enumerated()), id: \.element.id) { i, m in
                let blocks = chat.blocks[m.id] ?? []
                MessageRow(message: m, blocks: blocks, first: isFirstOfRun(i), last: isLastOfRun(i),
                           showDelivered: state.deliveredID == m.id)
                    .equatable()
                    // A reply whose calls all joined the group above draws nothing, and takes no space either.
                    .padding(.top, blocks.isEmpty && m.role == .assistant ? 0 : isFirstOfRun(i) ? 10 : 2)
                    // Yours floats up from the input box; theirs pops in at the left.
                    .transition(m.role == .user
                        ? PopTransition(anchor: .bottomTrailing, scale: 0.5, rise: 64)
                        : PopTransition(anchor: .bottomLeading, scale: 0.8, rise: 12))
            }
            if state.hasNewer {
                ChatSpinner(color: .secondary, size: 14).padding(.vertical, 12)
            }
        }
    }

    /// Loads older messages and puts the reader back on the one they were looking at, with no animation.
    private func pageOlder() async {
        guard let id = await chat.loadOlder() else { return }
        position.scrollTo(id: id, anchor: .top)
    }

    private func pageNewer() async {
        guard let id = await chat.loadNewer() else { return }
        position.scrollTo(id: id, anchor: .bottom)
    }

    private func jumpToLatest() {
        Task {
            await chat.jumpToLatest()
            withAnimation(motion(ChatMotion.soft)) { position.scrollTo(edge: .bottom) }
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
                Image(systemName: "bolt.horizontal.circle").font(AppFont.style(.largeTitle))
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
                .font(AppFont.system(size: 44, weight: .light)).foregroundStyle(.tertiary)
            Text("Say something to start").font(AppFont.style(.title3).weight(.semibold))
            Text(model.caption("Drop in files or images to attach them.", keys: "Return sends. Shift-Return adds a line."))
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
                        QuestionCard(questions: p.questions, submit: { chat.answer(p, answers: $0) }, skip: { chat.answer(p, allow: false) })
                    } else {
                        PermissionCard(permission: p, allow: { chat.answer(p, allow: true) }, deny: { chat.answer(p, allow: false) })
                    }
                }
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
            if state.exited {
                exitedBar.transition(.opacity)
            } else {
                if listShowing { commandList.transition(.opacity) }
                composer.transition(.opacity)
                if let hint = WorkRole.composerHint(role: model.session(sessionID)?.role ?? "") {
                    Text(hint).font(AppFont.meta).foregroundStyle(theme.muted)
                        .frame(maxWidth: .infinity, alignment: .center)
                }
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
                Image(systemName: "plus").font(AppFont.system(size: 15, weight: .semibold)).frame(width: 26, height: 26)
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
                    .onKeyPress(.upArrow, phases: .down) { _ in
                        guard listShowing else { return .ignored }
                        picker.move(-1, count: suggestions.count)
                        return .handled
                    }
                    .onKeyPress(.downArrow, phases: .down) { _ in
                        guard listShowing else { return .ignored }
                        picker.move(1, count: suggestions.count)
                        return .handled
                    }
                    .onKeyPress(.tab, phases: .down) { _ in
                        guard listShowing, let c = picker.highlighted(in: suggestions) else { return .ignored }
                        choose(c)
                        return .handled
                    }
                    .onKeyPress(.escape, phases: .down) { _ in
                        guard listShowing else { return .ignored }
                        picker.dismiss(draft)
                        return .handled
                    }
                    .onKeyPress(.return, phases: .down) { press in
                        if listShowing, !press.modifiers.contains(.shift), let c = picker.highlighted(in: suggestions) {
                            choose(c)
                            return .handled
                        }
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
            .readableColumn(ComposerMetrics.maxWidth, fraction: 0.5, growth: 1.5, alignment: .leading)
            .inputSurface(focused: composing, highlighted: dropTargeted)
            .onTapGesture { composing = true }
            .animation(motion(ChatMotion.quick), value: composing)
            .animation(motion(ChatMotion.quick), value: dropTargeted)
            if state.working {
                Button { chat.interrupt() } label: {
                    Image(systemName: "stop.fill").font(AppFont.system(size: 10, weight: .bold)).frame(width: 26, height: 26)
                }
                // Solid and neutral, so Stop is never mistaken for the blue Send next to it.
                .buttonStyle(IconButtonStyle(tint: theme.background, fill: theme.text))
                .help(model.tip("Stop", "interrupt"))
                .accessibilityLabel("Stop")
                .transition(.scale(scale: 0.4).combined(with: .opacity))
            }
            Button { submit() } label: {
                Image(systemName: "arrow.up").font(AppFont.system(size: 14, weight: .bold)).frame(width: 26, height: 26)
                    .symbolEffect(.bounce, value: reduceMotion ? 0 : sent)
            }
            // Solid blue when there is something to send; a quiet grey disc while there is not.
            .buttonStyle(IconButtonStyle(tint: canSend ? .white : theme.muted, fill: canSend ? senderBlue : theme.text.opacity(0.12)))
            .disabled(!canSend)
            .help(model.tip("Send", literalKeys: "Return"))
            .accessibilityLabel("Send")
        }
        .onDrop(of: [.fileURL, .image], isTargeted: $dropTargeted) { providers in
            DraftAttachment.load(providers) { add($0) }
            return true
        }
        .onChange(of: draft) { _, _ in picker.textChanged() }
        .onChange(of: composing) { _, on in
            // The text box's editor takes dropped files itself (it types their path); leave it
            // only text so a file dropped on the pill reaches the drop handler above.
            if on, let editor = NSApp.keyWindow?.firstResponder as? NSTextView { editor.registerForDraggedTypes([.string]) }
        }
        .animation(motion(ChatMotion.quick), value: state.working)
        .animation(motion(ChatMotion.quick), value: canSend)
    }

    private var listShowing: Bool { picker.showing(draft, count: suggestions.count) }

    private var suggestions: [ChatCommand] { ChatCommand.suggestions(state.commands, for: draft) }

    /// The agent's commands that match what is typed after the slash; choosing one fills the composer.
    private var commandList: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(suggestions.enumerated()), id: \.element.id) { i, c in
                    Button { choose(c) } label: {
                        HStack(spacing: AppSpacing.md) {
                            Text("/" + c.name).font(AppFont.system(size: 13, weight: .semibold)).foregroundStyle(theme.text)
                            Text(c.hint.isEmpty ? c.description : c.description.isEmpty ? c.hint : c.description + " (" + c.hint + ")")
                                .font(AppFont.meta).foregroundStyle(theme.muted).lineLimit(1)
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, AppSpacing.lg).padding(.vertical, 5)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(i == picker.index ? theme.text.opacity(0.1) : .clear)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Command " + c.name)
                }
            }
        }
        .frame(maxHeight: 180)
        .fixedSize(horizontal: false, vertical: true)
        .background(theme.text.opacity(0.06), in: RoundedRectangle(cornerRadius: 10))
        .readableColumn(ComposerMetrics.maxWidth, fraction: 0.5, growth: 1.5, alignment: .leading)
    }

    private func choose(_ c: ChatCommand) {
        draft = "/" + c.name + " "
        composing = true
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
        jumpToLatest()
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
    /// What the message draws, worked out across the thread (see `MessageBlock.thread`).
    let blocks: [MessageBlock]
    let first: Bool
    let last: Bool
    let showDelivered: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var mine: Bool { message.role == .user }

    /// A row redraws only when its own message changes, so a streaming reply does not re-parse and
    /// re-measure every bubble above it on each update. That is what keeps scrolling smooth.
    nonisolated static func == (a: MessageRow, b: MessageRow) -> Bool {
        a.message == b.message && a.blocks == b.blocks && a.first == b.first && a.last == b.last && a.showDelivered == b.showDelivered
    }

    /// When it changes a bubble or group has just appeared (a reply's first words, a new run of tool
    /// calls), so the parts animate in even though the message itself was already there. A call joining
    /// a group does not change it: the thread scrolls to fit at once, and a spring would overlap the rows.
    private var shown: [String] { MessageBlock.animationKey(blocks: blocks, parts: message.parts) }

    var body: some View {
        if message.role == .system {
            Text(message.text)
                .font(AppFont.meta)
                .foregroundStyle(theme.bad)
                .multilineTextAlignment(.center)
                .frame(maxWidth: .infinity)
                .padding(.vertical, AppSpacing.sm)
        } else if mine, let label = WorkRole.sourceLabel(message.source) {
            // Not typed by the owner: a labelled row that reads as part of the work, not as the owner's bubble.
            sourceRow(label)
        } else {
            VStack(alignment: mine ? .trailing : .leading, spacing: 3) {
                ForEach(blocks) { block in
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

    /// A message from the manager, the worker or the system: full width, labelled, quiet.
    private func sourceRow(_ label: String) -> some View {
        let text = WorkRole.stripSourceTag(message.text)
        return VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Label(label, systemImage: message.source == "system" ? "gearshape" : "arrow.turn.down.right")
                .font(AppFont.meta.weight(.semibold))
                .foregroundStyle(theme.muted)
            if text.isEmpty {
                Text("(no text)").font(AppFont.meta).foregroundStyle(theme.muted)
            } else {
                MarkdownText(text: text).font(AppFont.body).foregroundStyle(theme.text.opacity(0.85)).textSelection(.enabled)
            }
        }
        .padding(.horizontal, AppSpacing.xxl).padding(.vertical, AppSpacing.lg)
        .readableColumn(ChatMetrics.maxWidth, fraction: 0.4, growth: 1.5, alignment: .leading)
        .background(theme.text.opacity(0.05), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).strokeBorder(theme.border.opacity(0.6), lineWidth: 0.5))
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .contextMenu {
            if !text.isEmpty { Button("Copy", systemImage: "doc.on.doc") { copyToPasteboard(text) } }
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
        .modifier(BubbleWidth(max: ChatMetrics.maxWidth, trailing: mine, measureIdeal: text.count < 1500))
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
struct BubbleWidth: ViewModifier {
    let max: CGFloat
    let trailing: Bool
    /// False for a wall of text, which always fills the bubble to the cap: measuring its one-line
    /// width would lay out the whole reply as a single very long line, on every streaming update.
    var measureIdeal = true
    @Environment(\.appZoom) private var zoom
    @Environment(\.windowWidth) private var windowWidth

    func body(content: Content) -> some View {
        // `max` is the designed width: bigger text gets a wider bubble, and a wide window a wider one still.
        let cap = ReadableColumn.width(base: max, available: windowWidth, zoom: zoom, fraction: 0.4, growth: 1.5)
        BubbleLayout(max: cap, trailing: trailing, measureIdeal: measureIdeal) { content }
    }
}

private struct BubbleLayout: Layout {
    let max: CGFloat
    let trailing: Bool
    let measureIdeal: Bool

    /// Measurements for one pass. SwiftUI rebuilds it when the content changes, so it never goes stale,
    /// and sizing and placing share one measurement instead of laying the text out again each time.
    struct Cache {
        var ideal: CGFloat?
        var heights: [CGFloat: CGFloat] = [:]
    }

    func makeCache(subviews: Subviews) -> Cache { Cache() }

    private func width(_ subviews: Subviews, _ proposal: ProposedViewSize, _ cache: inout Cache) -> CGFloat {
        let cap = Swift.min(max, proposal.width ?? max)
        guard measureIdeal, let first = subviews.first else { return cap }
        let ideal = cache.ideal ?? first.sizeThatFits(.unspecified).width
        cache.ideal = ideal
        return Swift.min(ideal, cap)
    }

    private func height(_ sub: LayoutSubview, at w: CGFloat, _ cache: inout Cache) -> CGFloat {
        if let h = cache.heights[w] { return h }
        let h = sub.sizeThatFits(ProposedViewSize(width: w, height: nil)).height
        cache.heights[w] = h
        return h
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGSize {
        guard let sub = subviews.first else { return .zero }
        let w = width(subviews, proposal, &cache)
        return CGSize(width: w, height: height(sub, at: w, &cache))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) {
        guard let sub = subviews.first else { return }
        let w = Swift.min(width(subviews, proposal, &cache), bounds.width)
        sub.place(at: CGPoint(x: trailing ? bounds.maxX - w : bounds.minX, y: bounds.minY),
                  proposal: ProposedViewSize(width: w, height: height(sub, at: w, &cache)))
    }
}

private struct ToolRow: View, Equatable {
    @Environment(\.appTheme) private var theme
    let part: ChatPart
    @State private var open = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// A row redraws only when its own call changes, so a call joining the group does not re-parse the others.
    nonisolated static func == (a: ToolRow, b: ToolRow) -> Bool { a.part == b.part }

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
                    let head = ToolDetail.headline(input: part.input, summary: part.summary)
                    if !head.text.isEmpty {
                        Text(head.text).font(head.mono ? AppFont.codeMeta : AppFont.meta)
                            .foregroundStyle(theme.muted).lineLimit(1)
                            .help(head.mono ? "" : part.summary)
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
                        Text("ID \(part.toolID)").font(AppFont.style(.caption2).monospaced()).foregroundStyle(.tertiary).textSelection(.enabled)
                    }
                }
                .padding(AppSpacing.lg)
                .readableColumn(ChatMetrics.maxWidth, fraction: 0.4, growth: 1.5, alignment: .leading)
                .background(theme.text.opacity(0.05), in: RoundedRectangle(cornerRadius: ChatMetrics.inset, style: .continuous))
                .transition(.opacity.combined(with: .scale(scale: 0.96, anchor: .top)))
            }
        }
    }

    /// A small caption over a value; code-like values sit in a scrollable monospaced box with a copy button.
    private func field(_ title: String, _ text: String, mono: Bool, error: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(title.uppercased()).font(AppFont.style(.caption2).weight(.semibold)).foregroundStyle(error ? theme.bad : theme.muted)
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

/// The tool calls between two messages as one closed "Tools" dropdown. While calls are still coming in it
/// shows moving dots; open it for the chain of calls. A closed group draws no rows, so a long run of
/// calls costs one header, not a parsed row per call.
private struct ToolGroupView: View {
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let group: ToolGroup
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            header
            if open {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    ForEach(Array(group.calls.enumerated()), id: \.offset) { _, call in
                        ToolRow(part: call).equatable()
                    }
                }
                .padding(.leading, 14)
            }
        }
    }

    private var header: some View {
        Button { withAnimation(ChatMotion.play(ChatMotion.soft, reduceMotion)) { open.toggle() } } label: {
            HStack(spacing: AppSpacing.sm) {
                statusIcon
                Text("Tools").fontWeight(.semibold)
                Text(group.summary).font(AppFont.meta).foregroundStyle(theme.muted).lineLimit(1)
                Text(group.countLabel).font(AppFont.meta).foregroundStyle(theme.muted).lineLimit(1)
                if group.failedCount > 0 {
                    Text("\(group.failedCount) failed").font(AppFont.meta).foregroundStyle(theme.bad)
                }
                Image(systemName: open ? "chevron.up" : "chevron.down").font(AppFont.note).foregroundStyle(.tertiary)
            }
            .font(AppFont.meta)
            .padding(.horizontal, AppSpacing.lg)
            .padding(.vertical, 5)
            .background(theme.text.opacity(0.07), in: Capsule())
        }
        .buttonStyle(.plain)
        .help(open ? "Hide the tool calls" : "Show the tool calls")
        .accessibilityLabel("Tools, \(group.summary), \(group.countLabel)")
        .accessibilityValue(open ? "Expanded" : "Collapsed")
    }

    /// Moving dots while any call runs, else a red cross when one failed, else a green tick.
    @ViewBuilder
    private var statusIcon: some View {
        switch group.state {
        case .running:
            ChatDots(color: theme.muted, size: 4)
        case .failed:
            Image(systemName: "xmark.circle.fill").foregroundStyle(theme.bad)
        case .completed:
            Image(systemName: "checkmark.circle.fill").foregroundStyle(theme.good)
        }
    }
}

/// Three dots that rise and fall in turn: the agent is working. Used by the typing bubble and the Tools header.
struct ChatDots: View {
    var color: Color
    var size: CGFloat = 8
    /// The dots' strength at their dimmest and brightest, so the bubble and the header can differ.
    var base: Double = 0.35

    var body: some View {
        TimelineView(.animation(minimumInterval: 0.12)) { context in
            let t = context.date.timeIntervalSinceReferenceDate
            HStack(spacing: size * 0.6) {
                ForEach(0..<3, id: \.self) { i in
                    Circle()
                        .fill(color.opacity(base + 0.35 * max(0, sin(t * 5 - Double(i) * 0.9))))
                        .frame(width: size, height: size)
                }
            }
        }
    }
}

/// A small spinner drawn in SwiftUI. The system `ProgressView` is an AppKit progress indicator, and
/// inside a bubble that is scaling in (or a row that is being laid out) it can render at a wildly wrong
/// size, blowing up over the thread. A plain rotating arc has no such view to misbehave.
struct ChatSpinner: View {
    var color: Color
    var size: CGFloat = 10

    var body: some View {
        // Capped at 30 frames a second: the display rate redraws far more often for no visible gain.
        TimelineView(.animation(minimumInterval: 1.0 / 30)) { context in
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

struct TypingBubble: View {
    @Environment(\.appTheme) private var theme

    var body: some View {
        ChatDots(color: theme.text, size: 8)
            .padding(.horizontal, AppSpacing.xxl)
            .padding(.vertical, AppSpacing.xl)
            .background(
                UnevenRoundedRectangle(topLeadingRadius: ChatMetrics.radius, bottomLeadingRadius: 4, bottomTrailingRadius: ChatMetrics.radius, topTrailingRadius: ChatMetrics.radius, style: .continuous)
                    .fill(theme.text.opacity(0.1)))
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
struct QuestionCard: View {
    @Environment(\.appTheme) private var theme
    let questions: [ChatQuestion]
    let submit: ([String: String]) -> Void
    let skip: () -> Void
    /// The label of the button that skips; a work question has no skip, only "You decide".
    var skipLabel = "Skip"
    var showsSkip = true
    /// Hands the decision back to the asker. Shown as a button next to Send when set.
    var decide: (() -> Void)?
    /// Why the question is asked, shown above the questions.
    var context = ""
    @State private var answers = ChatAnswers()
    @State private var typed: [String: String] = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            HStack(spacing: AppSpacing.sm) {
                Image(systemName: "questionmark.bubble.fill").foregroundStyle(senderBlue)
                Text(questions.count > 1 ? "A few questions" : "A question").fontWeight(.semibold)
                Spacer()
                if showsSkip { Button(skipLabel, action: skip).buttonStyle(.borderless).foregroundStyle(theme.muted) }
            }
            if !context.isEmpty {
                Text(context).font(AppFont.body).foregroundStyle(theme.muted).fixedSize(horizontal: false, vertical: true)
            }
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                    ForEach(questions, id: \.question) { q in question(q) }
                }
            }
            .frame(maxHeight: 340)
            HStack {
                Spacer()
                if let decide {
                    Button("You decide", action: decide)
                        .buttonStyle(.bordered)
                        .help("Leave this one to the master")
                }
                Button("Send answers") { submit(answers.reply(for: questions)) }
                    .buttonStyle(.borderedProminent)
                    .tint(senderBlue)
                    .disabled(!answers.complete(for: questions))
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
                    Text(q.header).font(AppFont.style(.caption2).weight(.semibold)).foregroundStyle(senderBlue)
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
                    Text(a.title.isEmpty ? label(a) : a.title).lineLimit(1).truncationMode(.tail).frame(maxWidth: 220, alignment: .leading)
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
                        Text(f.label.uppercased()).font(AppFont.style(.caption2).weight(.semibold)).foregroundStyle(theme.muted)
                        Text(f.value).font(f.mono ? AppFont.codeMeta : AppFont.body)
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
        .zoomedFrame(width: 340)
    }
}
