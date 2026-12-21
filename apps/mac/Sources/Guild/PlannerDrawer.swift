import AgentKit
import SwiftUI

/// The panel that slides in from the right edge of a request page: a Messages-style conversation with the
/// planner. Questions the planner asks appear as cards you answer in place; checkpoints and decisions as
/// small lines. Everything else still goes through the planner's own tools, so this is for changing your
/// mind about the design or adding requirements.
struct PlannerDrawer: View {
    static let width: CGFloat = 420
    /// The composer pill's least height. At the session composer's 32pt the glass surface's hairline draws stray ticks at both
    /// ends of the pill (its radius of 18 leaves no straight side); from 44pt up it is clean.
    static let fieldHeight: CGFloat = 44

    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ObservedObject var controller: WorkController
    let readOnly: Bool
    let close: () -> Void

    @State private var draft = ""
    @State private var sending = false
    @State private var animated = false
    @State private var position = ScrollPosition(edge: .bottom)
    @FocusState private var composing: Bool

    private var work: WorkItem? { controller.detail?.work ?? model.workItem(controller.workID) }

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            thread
            Divider()
            composer
        }
        .frame(width: Self.width)
        .frame(maxHeight: .infinity)
        .background(Color(nsColor: .windowBackgroundColor))
        .overlay(alignment: .leading) { Rectangle().fill(theme.border).frame(width: 1) }
        .shadow(color: .black.opacity(0.18), radius: 14, x: -4, y: 0)
        // Esc closes it, wherever the focus is.
        .background(Button("Close", action: close).keyboardShortcut(.escape, modifiers: []).opacity(0).accessibilityHidden(true))
        .task {
            await controller.refreshChat()
            await controller.markChatRead()
            try? await Task.sleep(for: .milliseconds(350))
            animated = true
            if !readOnly { composing = true }
        }
        // A reply that lands while the drawer is open is read as it arrives.
        .onChange(of: controller.chat.newestID) { _, _ in Task { await controller.markChatRead() } }
    }

    // MARK: Header

    private var header: some View {
        HStack(spacing: AppSpacing.xl) {
            ZStack {
                Circle().fill(theme.accent.opacity(0.16))
                Image(systemName: "sparkles").font(AppFont.system(size: 14, weight: .semibold)).foregroundStyle(theme.accent)
            }
            .frame(width: 34, height: 34)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text("Master").font(AppFont.section)
                Text([modelName, statusWords].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 0)
            Button(action: close) {
                Image(systemName: "xmark").font(AppFont.system(size: 12, weight: .semibold)).frame(width: 24, height: 24)
            }
            .buttonStyle(IconButtonStyle(tint: theme.muted))
            .help(model.tip("Close the chat", literalKeys: "Esc"))
            .accessibilityLabel("Close the chat")
        }
        .padding(.horizontal, AppSpacing.page).padding(.vertical, AppSpacing.xl)
    }

    private var modelName: String {
        let id = work?.plannerModel ?? ""
        return id.isEmpty ? "" : ModelNames.friendly(id)
    }

    private var statusWords: String {
        guard let s = model.session(work?.managerSession ?? "") else {
            return SnapshotFixture.useFixtures ? "Working" : ""
        }
        return WorkRole.agentStatusWords(role: "manager", status: s.status)
    }

    /// Whether the master is working right now, shown as typing dots under the last line.
    private var plannerWorking: Bool {
        guard let s = model.session(work?.managerSession ?? "") else { return SnapshotFixture.useFixtures }
        return !s.exited && s.status == "working"
    }

    // MARK: Thread

    private var thread: some View {
        let rows = controller.chat.rows()
        return ScrollView {
            LazyVStack(spacing: 0) {
                if rows.isEmpty { emptyThread }
                ForEach(rows) { row in
                    VStack(spacing: 0) {
                        if let t = row.time { TimeLabel(date: t).padding(.top, AppSpacing.xl).padding(.bottom, AppSpacing.sm) }
                        PlannerChatRow(controller: controller, item: row.item, tail: row.last)
                            .padding(.top, row.first ? 8 : 2)
                    }
                    .transition(row.item.isMine ? PopTransition(anchor: .bottomTrailing, scale: 0.5, rise: 48)
                                                : PopTransition(anchor: .bottomLeading, scale: 0.8, rise: 10))
                }
                if plannerWorking {
                    // The master is working, like the other person typing in Messages.
                    TypingBubble().padding(.top, AppSpacing.lg)
                        .transition(PopTransition(anchor: .bottomLeading, scale: 0.2))
                        .accessibilityElement()
                        .accessibilityLabel("The master is working")
                }
            }
            .animation(animated ? ChatMotion.play(ChatMotion.pop, reduceMotion) : nil, value: rows.map(\.id))
            .animation(animated ? ChatMotion.play(ChatMotion.pop, reduceMotion) : nil, value: plannerWorking)
            .padding(.horizontal, AppSpacing.page)
            .padding(.vertical, AppSpacing.xl)
        }
        .defaultScrollAnchor(.bottom)
        .scrollPosition($position)
        .scrollBounceBehavior(.basedOnSize)
        .frame(maxHeight: .infinity)
    }

    private var emptyThread: some View {
        Text("Tell the master what changed. It replies here and updates the plan if needed.")
            .font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, AppSpacing.wide).padding(.top, 60)
    }

    // MARK: Composer

    private var canSend: Bool { !readOnly && !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    private var composer: some View {
        VStack(spacing: AppSpacing.sm) {
            HStack(alignment: .bottom, spacing: AppSpacing.md) {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    TextField(readOnly ? "Read-only" : "Message the master", text: $draft, axis: .vertical)
                        .textFieldStyle(.plain)
                        .lineLimit(1...6)
                        .focused($composing)
                        .focusEffectDisabled()
                        .disabled(readOnly)
                        // Return sends; Shift-Return adds a line.
                        .onKeyPress(.return, phases: .down) { press in
                            if press.modifiers.contains(.shift) {
                                if let editor = NSApp.keyWindow?.firstResponder as? NSTextView {
                                    editor.insertNewlineIgnoringFieldEditor(nil)
                                } else {
                                    draft += "\n"
                                }
                                return .handled
                            }
                            send()
                            return .handled
                        }
                }
                    .padding(.horizontal, AppSpacing.xxl)
                    .padding(.vertical, 7)
                    .frame(minHeight: Self.fieldHeight, alignment: .leading)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .inputSurface(focused: composing)
                    .onTapGesture { if !readOnly { composing = true } }
                SendButton(enabled: canSend, busy: sending, help: model.tip("Send", literalKeys: "Return")) { send() }
                    .accessibilityLabel("Send")
                    .padding(.bottom, (Self.fieldHeight - 26) / 2)
            }
            if readOnly {
                Text("This commission is read-only, so the master takes no new messages.")
                    .font(AppFont.meta).foregroundStyle(theme.muted)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.horizontal, AppSpacing.page).padding(.vertical, AppSpacing.xl)
    }

    private func send() {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard canSend, !sending else { return }
        sending = true
        Task {
            if await model.messageManager(controller.workID, text: text) {
                draft = ""
                await controller.refreshChat()
                await controller.markChatRead()
            }
            sending = false
        }
    }
}

// MARK: - Rows

/// A time above a run of lines, shown only after a gap, like Messages.
private struct TimeLabel: View {
    let date: Date

    var body: some View {
        Text(Self.text(date)).font(AppFont.note).foregroundStyle(.secondary).frame(maxWidth: .infinity)
    }

    static func text(_ d: Date) -> String {
        let time = d.formatted(date: .omitted, time: .shortened)
        if Calendar.current.isDateInToday(d) { return "Today " + time }
        if Calendar.current.isDateInYesterday(d) { return "Yesterday " + time }
        return d.formatted(.dateTime.month(.abbreviated).day()) + ", " + time
    }
}

/// One line of the conversation: a bubble, a question card or a small update line.
private struct PlannerChatRow: View {
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let item: PlannerChatItem
    let tail: Bool

    var body: some View {
        switch item.kind {
        case .message, .reply, .answer:
            bubble
        case .question:
            PlannerQuestionRow(controller: controller, item: item)
        case .update:
            UpdateLine(item: item)
        }
    }

    private var bubble: some View {
        let mine = item.isMine
        let r = ChatMetrics.radius
        let small: CGFloat = tail ? 4 : r
        return MarkdownText(text: item.text)
            .textSelection(.enabled)
            .foregroundStyle(mine ? Color.white : theme.text)
            .padding(.horizontal, AppSpacing.xxl).padding(.vertical, 9)
            .background(
                UnevenRoundedRectangle(topLeadingRadius: r, bottomLeadingRadius: mine ? r : small,
                                       bottomTrailingRadius: mine ? small : r, topTrailingRadius: r, style: .continuous)
                    .fill(mine ? senderBlue : theme.text.opacity(0.1)))
            .modifier(BubbleWidth(max: PlannerDrawer.width - 90, trailing: mine, measureIdeal: item.text.count < 1500))
            .frame(maxWidth: .infinity, alignment: mine ? .trailing : .leading)
            .contextMenu { Button("Copy", systemImage: "doc.on.doc") { copyToPasteboard(item.text) } }
    }
}

/// A question from the planner: the card to answer while it is open, a quiet "Answered" once it is.
private struct PlannerQuestionRow: View {
    @Environment(\.appTheme) private var theme
    @ObservedObject var controller: WorkController
    let item: PlannerChatItem

    var body: some View {
        Group {
            if item.open, let entry = item.questionEntry {
                OwnerQuestionCard(workID: controller.workID, entry: entry)
            } else {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Label("Answered", systemImage: "checkmark.circle.fill").font(AppFont.meta.weight(.semibold)).foregroundStyle(theme.good)
                    Text(item.questionEntry?.questions.first?.question ?? (item.title.isEmpty ? item.text : item.title))
                        .font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                .padding(.horizontal, AppSpacing.xxl).padding(.vertical, AppSpacing.lg)
                .background(theme.text.opacity(0.06), in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
            }
        }
        .frame(maxWidth: PlannerDrawer.width - 50, alignment: .leading)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A checkpoint or decision: one small grey line with its title, open to read the rest.
private struct UpdateLine: View {
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let item: PlannerChatItem
    @State private var open = SnapshotFixture.openAll

    private var title: String { item.title.isEmpty ? item.text : item.title }
    private var hasMore: Bool { !item.title.isEmpty && !item.text.isEmpty }

    var body: some View {
        VStack(spacing: AppSpacing.xs) {
            Button {
                guard hasMore else { return }
                withAnimation(ChatMotion.play(ChatMotion.soft, reduceMotion)) { open.toggle() }
            } label: {
                HStack(spacing: AppSpacing.xs) {
                    Text(title).lineLimit(open ? nil : 2).multilineTextAlignment(.center)
                    if hasMore { Image(systemName: open ? "chevron.up" : "chevron.down").font(AppFont.system(size: 8, weight: .bold)) }
                }
                .font(AppFont.meta).foregroundStyle(theme.muted)
                .padding(.horizontal, AppSpacing.xl).padding(.vertical, 3)
            }
            .buttonStyle(.plain)
            if open && hasMore {
                Text(item.text).font(AppFont.meta).foregroundStyle(theme.muted).multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    .padding(.horizontal, AppSpacing.xl)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, AppSpacing.xs)
    }
}
