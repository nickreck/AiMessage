import AgentKit
import SwiftUI

/// The live box under the progress stepper: what the planner (or a builder or reviewer) is thinking as it
/// streams, and what it is doing right now. It follows one agent at a time, the chip that is selected, and
/// lets go of it when the page goes away. Its height never changes: text that streams in is cut off at the
/// top and fades, so nothing around it moves (a content-driven height here once sent the hosting view into
/// an update-constraints loop).
struct LiveBox: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let openPlannerChat: () -> Void
    /// Follow only this session (an agent's own page); nil follows every agent, with a chip to pick one.
    var only: String?

    @State private var selected = ""

    private var agents: [LiveAgent] {
        let all = LiveAgent.chips(sessions: detail.sessions, board: detail.board, plannerSession: detail.work.managerSession)
        guard let only else { return all }
        return all.filter { $0.id == only }
    }

    private var current: LiveAgent? { agents.first { $0.id == selected } ?? agents.first }

    var body: some View {
        Group {
            if SnapshotFixture.useFixtures {
                LiveBoxCard(agents: agents, selected: current?.id ?? "", select: { selected = $0 }, snapshot: SnapshotFixture.live,
                            waiting: false, loadFailed: false, openFull: { open(current) })
            } else if let agent = current {
                LiveBoxFollowing(chat: model.chat(for: agent.id), agents: agents, selected: agent.id, plannerWaitsOnBuilder: plannerWaitsOnBuilder,
                                 role: agent.role, select: { selected = $0 }, openFull: { open(agent) })
                    .id(agent.id)
            } else {
                LiveBoxCard(agents: [], selected: "", select: { _ in }, snapshot: .empty, waiting: false, loadFailed: false, openFull: openPlannerChat)
            }
        }
        .onChange(of: selected) { old, _ in
            if !old.isEmpty { model.releaseChat(for: old) }
        }
        .onDisappear {
            if let id = current?.id { model.releaseChat(for: id) }
        }
    }

    /// The planner is quiet while a builder works on its pieces.
    private var plannerWaitsOnBuilder: Bool {
        detail.sessions.contains { $0.role == "worker" && !$0.json.bool("exited") && $0.json.str("status") == "working" }
    }

    private func open(_ agent: LiveAgent?) {
        guard let agent, !agent.isPlanner else { openPlannerChat(); return }
        model.openSession(agent.id)
    }
}

/// Follows one agent's thread and hands the latest of it to the card.
private struct LiveBoxFollowing: View {
    @ObservedObject var chat: ChatController
    let agents: [LiveAgent]
    let selected: String
    let plannerWaitsOnBuilder: Bool
    let role: String
    let select: (String) -> Void
    let openFull: () -> Void

    var body: some View {
        let snapshot = LiveSnapshot(messages: chat.state.messages, working: chat.state.working)
        LiveBoxCard(agents: agents, selected: selected, select: select, snapshot: snapshot,
                    waiting: role == "manager" && !snapshot.working && plannerWaitsOnBuilder,
                    loadFailed: chat.loadError != nil && !chat.state.loaded, openFull: openFull)
            .task { await chat.load() }
    }
}

private struct LiveBoxCard: View {
    @Environment(\.appTheme) private var theme
    let agents: [LiveAgent]
    let selected: String
    let select: (String) -> Void
    let snapshot: LiveSnapshot
    let waiting: Bool
    let loadFailed: Bool
    let openFull: () -> Void

    /// The card's height: the remembered size the owner dragged it to, never anything the content decides.
    @State private var height = CGFloat(LiveBoxSize.saved())
    @State private var dragStart: CGFloat?
    /// What the chips, the status line, the spacing and the padding take; the thought gets the rest.
    private static let chrome: CGFloat = 90
    private var thinkingHeight: CGFloat { max(40, height - Self.chrome) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            chips
            thinking
            statusLine
        }
        .padding(.horizontal, AppSpacing.xl)
        .padding(.vertical, AppSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .frame(height: height, alignment: .topLeading)
        .overviewCardBackground()
        .overlay(alignment: .bottom) { resizeHandle }
    }

    /// A small grip on the bottom edge. The drag is measured in the window's space, not the card's, so the
    /// card growing under the pointer never feeds back into the gesture.
    private var resizeHandle: some View {
        Capsule().fill(theme.text.opacity(0.22)).frame(width: 36, height: 4)
            .frame(maxWidth: .infinity).frame(height: 14)
            .contentShape(Rectangle())
            .pointerStyle(.rowResize)
            .gesture(DragGesture(minimumDistance: 1, coordinateSpace: .global)
                .onChanged { v in
                    let start = dragStart ?? height
                    dragStart = start
                    height = CGFloat(LiveBoxSize.clamp(Double(start + v.translation.height)))
                }
                .onEnded { _ in
                    dragStart = nil
                    LiveBoxSize.save(Double(height))
                })
            .help("Drag to resize")
            .accessibilityLabel("Resize the live box")
    }

    private var chips: some View {
        HStack(spacing: AppSpacing.sm) {
            ForEach(agents) { a in
                Button { select(a.id) } label: {
                    Text(a.label)
                        .font(AppFont.meta.weight(.medium))
                        .lineLimit(1)
                        .padding(.horizontal, AppSpacing.lg).padding(.vertical, 3)
                        .foregroundStyle(a.id == selected ? Color.white : theme.text.opacity(0.75))
                        .background(a.id == selected ? theme.accent : theme.text.opacity(0.08), in: Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(a.id == selected ? .isSelected : [])
            }
            Spacer(minLength: 0)
        }
        .frame(height: 22)
        .clipped()
    }

    private var thinking: some View {
        let text = snapshot.thinking
        return Group {
            if text.isEmpty {
                Text(loadFailed ? "Nothing to show yet." : (snapshot.working ? "Starting to think…" : "Nothing in progress."))
                    .font(AppFont.body).foregroundStyle(.tertiary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                // Cut off at the top, so a long thought scrolls by instead of growing the box.
                Text(text)
                    .font(AppFont.body).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .frame(height: thinkingHeight, alignment: .bottomLeading)
                    .clipped()
                    .mask(LinearGradient(stops: [.init(color: .clear, location: 0), .init(color: .black.opacity(0.35), location: 0.28),
                                                 .init(color: .black, location: 0.7)], startPoint: .top, endPoint: .bottom))
            }
        }
        .frame(height: thinkingHeight, alignment: .bottomLeading)
        .clipped()
        .textSelection(.disabled)
    }

    private var statusLine: some View {
        HStack(spacing: AppSpacing.md) {
            ZStack {
                if snapshot.working { ChatSpinner(color: theme.accent, size: 10) } else {
                    Circle().fill(theme.muted.opacity(0.5)).frame(width: 6, height: 6)
                }
            }
            .frame(width: 14, height: 14)
            Text(statusText).font(AppFont.meta.weight(.medium)).lineLimit(1).truncationMode(.middle)
                .foregroundStyle(snapshot.working ? theme.text : theme.muted)
            Spacer(minLength: AppSpacing.md)
            Button("Open full conversation", action: openFull)
                .buttonStyle(.link).font(AppFont.meta)
        }
        .frame(height: 18)
    }

    private var statusText: String {
        if snapshot.working { return snapshot.doing.isEmpty ? "Thinking" : snapshot.doing }
        if waiting { return "Waiting for the journeyman" }
        return snapshot.last.isEmpty ? "Idle" : "Idle · last: " + snapshot.last
    }
}
