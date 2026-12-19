import AgentKit
import AppKit
import SwiftUI

struct RootView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    @State private var keys = ListKeyMonitor()
    @State private var window: NSWindow?

    var body: some View {
        Group {
            if model.loaded { main } else { LoadingView() }
        }
        .background(WindowAccessor { window in
            keys.install(window: window, model: model)
            self.window = window
            model.window = window
            window?.alphaValue = model.themeReady ? 1 : 0
            if let window {
                CloseGuard.install(on: window)
                TitlebarZoom.shared.install(on: window)
                SidebarAccessory.install(in: window)
                PinnedTitleBar.install(in: window)
                SidebarAccessory.hideSystemToggle(in: window)
            }
        })
        .onChange(of: model.themeReady) { _, ready in window?.alphaValue = ready ? 1 : 0 }
        .onAppear {
            model.openWindow = { openWindow(id: "main") }
            model.openSettings = { openSettings() }
        }
    }

    private func page(_ theme: AppTheme) -> some View {
        VStack(spacing: 0) {
            NavBar()
            content.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
            // A result counts as looked at once its page has been on screen for a moment, not while j and k pass over it.
            .task(id: model.navCurrentID) {
                guard let id = model.navCurrentID else { return }
                try? await Task.sleep(for: .seconds(1.2))
                if !Task.isCancelled { model.markSeen(id) }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.background)
            // Hairlines under the toolbar and beside the sidebar, so the panes read as separate.
            .overlay(alignment: .top) { Rectangle().fill(theme.border).frame(height: 1) }
            .overlay(alignment: .leading) { Rectangle().fill(theme.border).frame(width: 1) }
    }

    /// Only the Sidebar style has a column; the other styles hide it (they navigate from the bar under the toolbar).
    private var columnVisibility: Binding<NavigationSplitViewVisibility> {
        Binding(get: { model.navStyle.hasSidebar ? model.columns : .detailOnly },
                set: { if model.navStyle.hasSidebar { model.columns = $0 } })
    }

    /// The sidebar column: the same list in both views, requests in Factory and sessions in Developer.
    @ViewBuilder
    private var sidebar: some View {
        Group {
            // Other styles hide the column, so it builds nothing at all.
            if !model.navStyle.hasSidebar { Color.clear } else if model.developerView { DeveloperRail() } else { RequestSidebar() }
        }
        .navigationSplitViewColumnWidth(min: AppLayout.sidebarMin, ideal: AppLayout.sidebarIdeal, max: AppLayout.sidebarMax)
    }

    private var main: some View {
        let theme = model.theme
        return VStack(spacing: 0) {
            if let info = model.update { UpdateBanner(info: info) }
            // One split view for both views: the sidebar column is the session list (Developer) or the request list (Factory),
            // and the toolbar's sidebar button hides and shows it. The other navigation styles have no column.
            NavigationSplitView(columnVisibility: columnVisibility) {
                sidebar
                    .background(SidebarWidthSetter(ideal: AppLayout.sidebarIdeal))
            } detail: {
                page(theme)
            }
            .toolbar(removing: .sidebarToggle)
            // The key hints are for the Developer view; the Factory view is for people who point and click.
            if model.developerView { HintBar() }
        }
        .themed(theme)
        // Every scrolling area gets the same behaviour: a real scroll bar, no bounce when the
        // content fits, and a soft fade where content slides under a bar.
        .scrollIndicators(.visible)
        .scrollBounceBehavior(.basedOnSize)
        .scrollEdgeEffectStyle(.soft, for: .vertical)
        .navigationTitle("")
        .toolbarBackground(theme.isSystem ? AnyShapeStyle(.bar) : AnyShapeStyle(theme.surface), for: .windowToolbar)
        .toolbarBackgroundVisibility(.visible, for: .windowToolbar)
        .toolbar {
            MainToolbar(model: model)
        }
        .sheet(item: $model.sheet) { kind in
            sheet(for: kind).environmentObject(model).themedSheet(theme)
        }
        .overlay { AlertStack() }
        .overlay(alignment: .bottom) { toastView }
    }

    @ViewBuilder
    private var content: some View {
        if model.navStyle == .overview, model.open == nil, !(model.loaded && model.status != "Ready") {
            NavOverview()
        } else if let target = model.open {
            if let workID = target.workID, !model.developerView {
                WorkView(controller: model.workController(for: workID))
                    .id(target.key)
            } else if model.splitPartner != nil {
                // Compare, or a work item's manager and worker: both sessions side by side.
                HSplitView {
                    ForEach(model.splitLanes, id: \.self) { sid in
                        lane(sid)
                            .id(OpenTarget.session(sid).key)
                            .frame(minWidth: 320)
                    }
                }
            } else if let sid = target.sessionID, model.session(sid)?.isChat == true {
                ChatScreen(chat: model.chat(for: sid), sessionID: sid)
                    .id(target.key)
            } else {
                TerminalScreen(target: target)
                    .id(target.key)
            }
        } else if model.developerView {
            // The Developer view has no pages or requests: a session's overview, or the empty state.
            if let session = model.selected { DetailView(session: session) } else { DeveloperEmptyHome() }
        } else if let id = SidebarID.workID(model.selectedID) {
            // j and k move the selection and the page follows it; Return (or a click) opens it for typing.
            WorkView(controller: model.workController(for: id)).id(SidebarID.work(id))
        } else if let session = model.selected {
            DetailView(session: session)
        } else if model.loaded && model.status != "Ready" {
            EmptyHome()
        } else {
            // Nothing selected, or New request: the start box.
            StartHere()
        }
    }

    @ViewBuilder
    private var toastView: some View {
        if let toast = model.toast {
            Text(toast)
                .padding(AppSpacing.lg)
                .background(.regularMaterial, in: Capsule())
                .padding(.bottom, 52)
                .onTapGesture { model.toast = nil }
                .task(id: toast) {
                    try? await Task.sleep(for: .seconds(4))
                    if model.toast == toast { model.toast = nil }
                }
        }
    }

    /// One lane of the split view: a chat session shows its chat, any other its terminal.
    @ViewBuilder
    private func lane(_ sid: String) -> some View {
        if model.session(sid)?.isChat == true {
            ChatScreen(chat: model.chat(for: sid), sessionID: sid)
        } else {
            TerminalScreen(target: .session(sid), lane: true)
        }
    }

    @ViewBuilder
    private func sheet(for kind: SheetKind) -> some View {
        switch kind {
        case .newSession(let background, let compare): NewSessionSheet(background: background, compare: compare)
        case .newRequest: NewRequestSheet()
        case .ship(let id): ShipSheet(sessionID: id)
        case .changeModel(let id): ChangeModelSheet(sessionID: id)
        case .rename(let id): RenameSheet(sessionID: id)
        case .diff(let id): DiffSheet(sessionID: id)
        case .analytics: if model.developerView { AnalyticsSheet() } else { BusinessReportSheet() }
        case .memory: MemorySheet()
        case .todos: TodoSheet()
        case .palette: PaletteSheet()
        case .switcher: SwitcherSheet()
        case .history: HistorySheet()
        case .doctor: DoctorSheet()
        case .help: HelpSheet()
        case .issue: IssueSheet()
        case .update: UpdateSheet()
        case .onboarding: OnboardingSheet()
        case .setup: OnboardingSheet(rerun: true)
        }
    }
}
