import AgentKit
import AppKit
import SwiftUI

/// A commission's page: its header, a strip of pages and the page chosen on it. The Overview comes first
/// (what was asked, progress, the agents, spend and what needs you); then the master, one page per
/// builder and the pull request once there is one.
struct WorkView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    @Environment(\.appTheme) private var theme
    @Environment(\.colorScheme) private var scheme

    @State private var chatOpen = SnapshotFixture.openChat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var work: WorkItem? { controller.detail?.work ?? model.workItem(controller.workID) }

    var body: some View {
        Group {
            if let current = controller.current {
                loaded(current.detail, summary: current.summary)
            } else {
                ScrollView {
                    Group {
                        if let error = controller.loadError {
                            ErrorCard(text: error) { Task { await controller.refresh() } }
                        } else {
                            ProgressView().controlSize(.large).frame(maxWidth: .infinity, minHeight: 240)
                        }
                    }
                    .padding(AppSpacing.wide)
                    .readableColumn(760, fraction: 0.55, growth: 1.7)
                    .frame(maxWidth: .infinity, alignment: .top)
                }
            }
        }
        .task(id: controller.workID) {
            await model.loadWorkPolicy()
            await controller.refresh()
        }
        .onChange(of: chatOpen, initial: true) { _, open in controller.chatOpen = open }
        // The controller outlives the page: a drawer left open must not keep fetching the chat off screen.
        .onDisappear { controller.chatOpen = false }
        .overlay(alignment: .trailing) { drawer }
    }

    private func loaded(_ detail: WorkDetail, summary: RequestSummary) -> some View {
        let pages = controller.pages
        let shown = controller.shownPage
        return VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                header(detail, summary: summary)
                if detail.work.isReadOnly { ReadOnlyBanner(work: detail.work) }
                WorkPagerStrip(pages: pages, board: detail.board, selected: shown) { controller.page = $0 }
            }
            .padding(.horizontal, AppSpacing.wide).padding(.top, AppSpacing.wide).padding(.bottom, AppSpacing.lg)
            .readableColumn(760, fraction: 0.55, growth: 1.7)
            .frame(maxWidth: .infinity, alignment: .top)
            ScrollView {
                content(shown, detail: detail, summary: summary)
                    .id(shown)
                    .padding(.horizontal, AppSpacing.wide).padding(.vertical, AppSpacing.xl)
                    .readableColumn(760, fraction: 0.55, growth: 1.7)
                    .frame(maxWidth: .infinity, alignment: .top)
            }
            .background(PageSwipeCatcher { delta in
                withAnimation(AppMotion.play(.easeInOut(duration: 0.2), reduce: reduceMotion)) { controller.stepPage(delta) }
            })
        }
        // A page that went away (a piece removed from the plan) leaves the strip on the overview, and stays there.
        .onChange(of: pages) { _, _ in controller.page = controller.shownPage }
    }

    @ViewBuilder
    private func content(_ shown: WorkPage, detail: WorkDetail, summary: RequestSummary) -> some View {
        switch shown {
        case .overview: WorkOverviewPage(controller: controller, detail: detail, summary: summary)
        case .master: WorkMasterPage(controller: controller, detail: detail)
        case .piece(let id): WorkBuilderPage(controller: controller, detail: detail, pieceID: id, openChat: { setChat(true) })
        case .worker: WorkBuilderPage(controller: controller, detail: detail, pieceID: nil, openChat: { setChat(true) })
        case .pullRequest: WorkPullRequestPage(controller: controller, detail: detail)
        case .bugs: WorkBugsPage(controller: controller)
        }
    }

    // MARK: Chat panel

    private func setChat(_ open: Bool) {
        withAnimation(AppMotion.play(.easeInOut(duration: 0.24), reduce: reduceMotion)) { chatOpen = open }
    }

    /// The conversation with the planner, a panel on the right edge of the page with a faint scrim over the rest.
    @ViewBuilder
    private var drawer: some View {
        if chatOpen {
            ZStack(alignment: .trailing) {
                Rectangle().fill(Color.black.opacity(scheme == .dark ? 0.42 : 0.22))
                    .contentShape(Rectangle())
                    .onTapGesture { setChat(false) }
                    .accessibilityHidden(true)
                    .transition(.opacity)
                PlannerDrawer(controller: controller, readOnly: work?.isReadOnly ?? true, close: { setChat(false) })
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing))
            }
        }
    }

    // MARK: Header

    private func header(_ detail: WorkDetail, summary: RequestSummary) -> some View {
        let w = detail.work
        return HStack(alignment: .center, spacing: AppSpacing.xxl) {
            ZStack {
                RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(theme.accent.opacity(0.16))
                Image(systemName: "list.bullet.clipboard").font(AppFont.style(.title2)).foregroundStyle(theme.accent)
            }
            .frame(width: 56, height: 56)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text(w.title).font(AppFont.style(.title2).bold()).lineLimit(2).textSelection(.enabled)
                HStack(spacing: AppSpacing.sm) {
                    TonePill(text: w.phaseWithPause, tone: w.isReadOnly ? .quiet : (w.paused ? .wait : .good))
                    if detail.needsYou > 0 && !w.isReadOnly {
                        TonePill(text: "\(detail.needsYou) decision\(detail.needsYou == 1 ? "" : "s") for you", tone: .bad)
                    }
                    if let pieces = summary.pieces { TonePill(text: pieces.text, tone: .quiet) }
                }
                Text(["Project: " + model.projectTitle(w.repo), w.typeLabel, w.plannerModel.isEmpty && summary.planner == "the default model" ? "" : "Master: " + summary.planner]
                    .filter { $0 != "Project: " && !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.body).foregroundStyle(.secondary).lineLimit(1).textSelection(.enabled)
            }
            Spacer(minLength: 0)
            PresenceFaces(viewers: model.viewers.viewers(workID: w.id))
            chatButton(unread: detail.chatUnread)
            Menu {
                WorkMenu(work: w)
            } label: { Text("More") }
                .menuStyle(.borderlessButton).fixedSize()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func chatButton(unread: Int) -> some View {
        Button { setChat(!chatOpen) } label: {
            Label("Chat with the master", systemImage: "bubble.left.and.bubble.right")
        }
        .buttonStyle(.bordered)
        .overlay(alignment: .topTrailing) {
            if unread > 0 {
                Text(unread > 99 ? "99+" : String(unread))
                    .font(AppFont.system(size: 10, weight: .bold)).foregroundStyle(.white)
                    .padding(.horizontal, 5).frame(minWidth: 16, minHeight: 16)
                    .background(theme.bad, in: Capsule())
                    .offset(x: 6, y: -6)
                    .accessibilityLabel("\(unread) unread")
            }
        }
        .help("Chat with the master")
        .accessibilityLabel(unread > 0 ? "Chat with the master, \(unread) unread" : "Chat with the master")
    }
}
