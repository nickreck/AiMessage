import AgentKit
import AppKit
import SwiftUI

/// A commission's page: its header and a progress band that stay put, and under them a short overview of cards
/// (`WorkSections`): what needs you, the deliverable, the work, the spend and links to the rest. A click on a card or
/// row opens its full view in the inspector on the right, which takes the place of the chat with the master.
struct WorkView: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    @Environment(\.appTheme) private var theme
    @Environment(\.colorScheme) private var scheme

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
        .onAppear { controller.pageAppeared() }
        .onDisappear { controller.pageDisappeared() }
        .overlay(alignment: .trailing) { drawer }
        .animation(AppMotion.play(.easeInOut(duration: 0.24), reduce: reduceMotion), value: controller.panel)
    }

    private func loaded(_ detail: WorkDetail, summary: RequestSummary) -> some View {
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                header(detail, summary: summary)
                if detail.work.isReadOnly { ReadOnlyBanner(work: detail.work) }
                WorkProgressBand(work: detail.work, pieces: detail.pieces)
            }
            .padding(.horizontal, AppSpacing.wide).padding(.top, AppSpacing.wide).padding(.bottom, AppSpacing.lg)
            .readableColumn(760, fraction: 0.55, growth: 1.7)
            .frame(maxWidth: .infinity, alignment: .top)
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.section) {
                    ForEach(controller.sections, id: \.self) { section in
                        WorkSectionView(controller: controller, detail: detail, summary: summary, section: section).id(section)
                    }
                }
                .scrollTargetLayout()
                .padding(.horizontal, AppSpacing.wide).padding(.vertical, AppSpacing.xl)
                .readableColumn(760, fraction: 0.55, growth: 1.7)
                .frame(maxWidth: .infinity, alignment: .top)
            }
            .scrollPosition(id: $controller.section, anchor: .top)
        }
    }

    // MARK: Side panel

    private func closePanel() { controller.panel = nil }

    /// The chat with the master or the inspector, a panel on the right edge of the page with a faint scrim over the rest.
    /// One shows at a time.
    @ViewBuilder
    private var drawer: some View {
        if let panel = controller.panel {
            ZStack(alignment: .trailing) {
                Rectangle().fill(Color.black.opacity(scheme == .dark ? 0.42 : 0.22))
                    .contentShape(Rectangle())
                    .onTapGesture { closePanel() }
                    .accessibilityHidden(true)
                    .transition(.opacity)
                Group {
                    switch panel {
                    case .chat:
                        PlannerDrawer(controller: controller, readOnly: work?.isReadOnly ?? true, close: closePanel)
                    case .inspector(let target):
                        WorkInspectorPanel(controller: controller, target: target, close: closePanel)
                    }
                }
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
                let projects = ProjectNames.joined([w.repo] + w.extraRepos, titles: model.projectTitles)
                Text([(w.extraRepos.isEmpty ? "Project: " : "Projects: ") + projects, w.typeLabel, w.plannerModel.isEmpty && summary.planner == "the default model" ? "" : "Master: " + summary.planner]
                    .filter { $0 != "Project: " && $0 != "Projects: " && !$0.isEmpty }.joined(separator: " · "))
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
        Button { controller.panel = controller.panel == .chat ? nil : .chat } label: {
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
