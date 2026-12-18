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

    /// Developer view: the toggle's state. Factory view: the icon rail is always there.
    private var columnVisibility: Binding<NavigationSplitViewVisibility> {
        Binding(
            get: { model.developerView ? model.columns : .all },
            set: { new in if model.developerView { model.columns = new } }
            )
    }

    /// The sidebar column's widths: fixed for the rail, the usual range for the Developer view.
    private var sidebarWidth: (min: CGFloat, ideal: CGFloat, max: CGFloat) {
        !model.developerView ? (IconRail.width, IconRail.width, IconRail.width) : (AppLayout.sidebarMin, AppLayout.sidebarIdeal, AppLayout.sidebarMax)
    }

    private var main: some View {
        let theme = model.theme
        return VStack(spacing: 0) {
            if let info = model.update { UpdateBanner(info: info) }
            NavigationSplitView(columnVisibility: columnVisibility) {
                Group {
                    if model.developerView { DeveloperRail() } else { IconRail() }
                }
                    .navigationSplitViewColumnWidth(min: sidebarWidth.min, ideal: sidebarWidth.ideal, max: sidebarWidth.max)
            } detail: {
                content
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.background)
                    // Hairlines under the toolbar and beside the sidebar, so the panes read as separate.
                    .overlay(alignment: .top) { Rectangle().fill(theme.border).frame(height: 1) }
                    .overlay(alignment: .leading) { Rectangle().fill(theme.border).frame(width: 1) }
            }
            .toolbar(removing: .sidebarToggle)
            // The rail's wide panel lies over the page and the rail's own column, so opening it moves nothing.
            .overlay(alignment: .leading) {
                if !model.developerView { RailOverlay(hover: model.railHover) }
            }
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
        .overlay(alignment: .bottom) { toastView }
    }

    @ViewBuilder
    private var content: some View {
        if let target = model.open {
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
        } else if let page = model.selectedPage {
            PageHost(page: page).id(SidebarID.page(page))
        } else if let id = SidebarID.workID(model.selectedID) {
            // j and k move the selection and the page follows it; Return (or a click) opens it for typing.
            WorkView(controller: model.workController(for: id)).id(SidebarID.work(id))
        } else if let session = model.selected {
            DetailView(session: session)
        } else {
            PageHost(page: .home)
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
        case .analytics: AnalyticsSheet()
        case .memory: MemorySheet()
        case .todos: TodoSheet()
        case .palette: PaletteSheet()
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
