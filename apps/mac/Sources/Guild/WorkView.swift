import AgentKit
import AppKit
import SwiftUI

/// A commission's page: its header, a strip of pages and the page chosen on it. The Overview comes first
/// (what was asked, progress, the agents, spend and what needs you); then the master, one page per
/// journeyman and the pull request once there is one.
struct WorkView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    @Environment(\.appTheme) private var theme
    @Environment(\.colorScheme) private var scheme

    @State private var page = SnapshotFixture.page
    @State private var chatOpen = SnapshotFixture.openChat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var work: WorkItem? { controller.detail?.work ?? model.workItem(controller.workID) }

    var body: some View {
        Group {
            if let detail = controller.detail {
                loaded(detail)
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
            await model.reloadSkills()
            await controller.refresh()
        }
        .overlay(alignment: .trailing) { drawer }
    }

    private func loaded(_ detail: WorkDetail) -> some View {
        let pages = WorkPages.list(board: detail.board, hasWorker: hasWorker(detail), hasPullRequest: !detail.deliverables.isEmpty)
        let shown = WorkPages.resolve(page, in: pages)
        return VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                header(detail)
                if detail.work.isReadOnly { ReadOnlyBanner(work: detail.work) }
                WorkPagerStrip(pages: pages, board: detail.board, page: $page)
            }
            .padding(.horizontal, AppSpacing.wide).padding(.top, AppSpacing.wide).padding(.bottom, AppSpacing.lg)
            .readableColumn(760, fraction: 0.55, growth: 1.7)
            .frame(maxWidth: .infinity, alignment: .top)
            ScrollView {
                content(shown, detail: detail)
                    .id(shown)
                    .padding(.horizontal, AppSpacing.wide).padding(.vertical, AppSpacing.xl)
                    .readableColumn(760, fraction: 0.55, growth: 1.7)
                    .frame(maxWidth: .infinity, alignment: .top)
            }
            .background(PageSwipeCatcher { delta in
                withAnimation(AppMotion.play(.easeInOut(duration: 0.2), reduce: reduceMotion)) {
                    page = WorkPages.step(from: shown, by: delta, in: pages)
                }
            })
        }
    }

    @ViewBuilder
    private func content(_ shown: WorkPage, detail: WorkDetail) -> some View {
        switch shown {
        case .overview: WorkOverviewPage(controller: controller, detail: detail)
        case .master: WorkMasterPage(controller: controller, detail: detail, openChat: { setChat(true) })
        case .piece(let id): WorkJourneymanPage(controller: controller, detail: detail, pieceID: id, openChat: { setChat(true) })
        case .worker: WorkJourneymanPage(controller: controller, detail: detail, pieceID: nil, openChat: { setChat(true) })
        case .pullRequest: WorkPullRequestPage(controller: controller, detail: detail)
        }
    }

    /// A journeyman exists, or did: the single builder of a commission without pieces.
    private func hasWorker(_ detail: WorkDetail) -> Bool {
        !detail.work.workerSession.isEmpty || detail.sessions.contains { $0.role == "worker" }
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

    private func header(_ detail: WorkDetail) -> some View {
        let w = detail.work
        let summary = RequestSummaries.make(work: w, detail: detail, entries: controller.feed.entries)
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
            chatButton(unread: controller.chat.unread)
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
