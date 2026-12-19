import AgentKit
import AppKit
import SwiftUI

// MARK: Title budget bar

/// The centre of the toolbar: spend capsule (or the app name when there is none), with one line per tool's monthly budget.
struct TitleBudgetBar: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        let lines = model.budget.list("tools").map(BudgetLine.init)
        let resets = resetsText(to: model.budget.str("to"))
        Button { model.present(.analytics) } label: {
            ViewThatFits(in: .horizontal) {
                // As the bar narrows, the progress bars go first: the reset times are what you look here for.
                content(lines, resets: resets, showResets: true, showBars: true).fixedSize()
                content(lines, resets: resets, showResets: true, showBars: false).fixedSize()
                content(lines, resets: resets, showResets: false, showBars: false).fixedSize()
                title.fixedSize()
            }
            .padding(.horizontal, AppSpacing.xl)
            .padding(.vertical, AppSpacing.xs)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(model.tip((lines.isEmpty ? "Analytics" : "Spend this month: open analytics")
            + (model.version.isEmpty ? "" : " · AiMessage \(model.version)"), "analytics"))
    }

    /// Shown only when there is no spend to show; the open session's name lives in the sidebar.
    private var title: some View {
        Text("AiMessage")
            .font(.system(size: 13, weight: .semibold)).lineLimit(1).truncationMode(.tail)
            .frame(maxWidth: 220)
    }

    @ViewBuilder
    private func content(_ lines: [BudgetLine], resets: String, showResets: Bool, showBars: Bool) -> some View {
        if lines.isEmpty {
            title
        } else {
            HStack(spacing: AppSpacing.xl) {
                HStack(spacing: AppSpacing.page) {
                    ForEach(lines.indices, id: \.self) { i in line(lines[i], resets: resets, showResets: showResets, showBars: showBars) }
                }
                .padding(.horizontal, AppSpacing.xl).padding(.vertical, 3)
                .background(Capsule().fill(Color.primary.opacity(0.06)))
            }
        }
    }

    private func line(_ l: BudgetLine, resets: String, showResets: Bool, showBars: Bool) -> some View {
        let tokenMode = model.budget.str("mode") == "tokens"
        let windows = l.windows
        return HStack(spacing: AppSpacing.sm) {
            Text(l.name).font(.system(size: 12, weight: .semibold))
            if windows.isEmpty {
                Text("\(l.spendDisplay) · \(Fmt.tokens(l.tokens)) tokens")
                    .font(AppFont.body.monospacedDigit()).foregroundStyle(.secondary)
            }
            ForEach(windows.indices, id: \.self) { i in
                window(windows[i], tokenMode: tokenMode, showResets: showResets, showBars: showBars, monthly: windows.count == 1, resets: resets)
            }
        }
        .help(sentence(l, tokenMode: tokenMode))
    }

    /// One window: cost is "$spent of $budget", tokens is "used of allotment", each with a progress bar.
    private func window(_ w: BudgetWindow, tokenMode: Bool, showResets: Bool, showBars: Bool, monthly: Bool, resets: String) -> some View {
        let tint = model.theme.tone(w.tone(tokenMode: tokenMode))
        let used = tokenMode ? "\(Fmt.tokens(w.tokens))" : (w.spendLabel == "unavailable" ? "spend unavailable" : w.spendLabel)
        let cap = tokenMode ? w.tokenBudget.map { Fmt.tokens($0) } : w.spendBudget.map { Fmt.dollars($0) }
        return HStack(spacing: AppSpacing.sm) {
            if !monthly { Text(w.label).font(AppFont.body).foregroundStyle(.secondary) }
            if tokenMode, w.tokenBudget == nil, let left = w.percentLeft, let ratio = w.ratio(tokenMode: true) {
                if showBars {
                    ProgressView(value: min(max(ratio, 0), 1))
                        .progressViewStyle(.linear).controlSize(.small).tint(tint).frame(width: 44)
                }
                Text("\(left)% left").font(AppFont.body.monospacedDigit()).foregroundStyle(tint)
            } else if let ratio = w.ratio(tokenMode: tokenMode), let cap {
                if showBars {
                    ProgressView(value: min(max(ratio, 0), 1))
                        .progressViewStyle(.linear).controlSize(.small).tint(tint).frame(width: 44)
                }
                Text("\(used) of \(cap)").font(AppFont.body.monospacedDigit()).foregroundStyle(tint)
            } else {
                Text(cap == nil ? (tokenMode ? "\(used) tokens · limit unknown" : "\(used) · no limit") : used)
                    .font(AppFont.body.monospacedDigit()).foregroundStyle(.secondary)
            }
            // A reset time the provider reported beats the calendar-month guess.
            let reported = !w.resetsAt.isEmpty && w.usedPercent != nil
            if showResets, (monthly && !reported) ? !resets.isEmpty : !w.resetsAt.isEmpty {
                Text((monthly && !reported) ? resets : windowReset(w)).font(AppFont.body).foregroundStyle(.tertiary)
            }
        }
    }

    private func windowReset(_ w: BudgetWindow) -> String {
        guard let d = ISO8601DateFormatter().date(from: w.resetsAt) ?? fractionalISO.date(from: w.resetsAt) else { return "" }
        let f = DateFormatter()
        f.dateFormat = w.id == "5h" ? "h:mm a" : w.id == "month" ? "MMM d" : "EEE h:mm a"
        return "resets \(f.string(from: d))"
    }

    private var fractionalISO: ISO8601DateFormatter {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }

    private func sentence(_ l: BudgetLine, tokenMode: Bool) -> String {
        var parts: [String] = []
        for w in l.windows {
            let used = tokenMode ? "\(Fmt.tokens(w.tokens)) tokens" : w.spendLabel
            let cap = tokenMode ? w.tokenBudget.map { "\(Fmt.tokens($0)) tokens" } : w.spendBudget.map { Fmt.dollars($0) }
            if tokenMode, w.tokenBudget == nil, let left = w.percentLeft {
                parts.append("\(w.label.lowercased()): \(left)% left")
                continue
            }
            parts.append("\(w.label.lowercased()): \(used)" + (cap.map { " of \($0)" } ?? ", no limit set"))
        }
        return "\(l.name) \(parts.isEmpty ? l.spendDisplay : parts.joined(separator: "; "))"
    }
}

// MARK: Toolbar

struct MainToolbar: ToolbarContent {
    @ObservedObject var model: AppModel

    var body: some ToolbarContent {
        // Both views have Analytics, Settings and the palette; To-dos and the More menu are the Developer view's (the menu bar
        // has every one of their items). Few bubbles keeps the bar narrow enough for the centred title to clear it, and
        // narrow enough that AppKit never folds the right-hand items into a ">>" menu at the smallest window width.
        ToolbarItemGroup(placement: .primaryAction) {
            Button { model.present(.analytics) } label: { Label("Analytics", systemImage: "chart.xyaxis.line") }
                .help(model.tip("Analytics", "analytics"))
            if model.developerView {
                Button { model.present(.todos) } label: { Label("To-dos", systemImage: "checklist") }
                    .help(model.tip("To-dos", "todos"))
            }
            Button { model.present(.palette) } label: { Label("Command palette", systemImage: "magnifyingglass") }
                .help(model.tip("Command palette", "palette"))
        }
        ToolbarItemGroup(placement: .primaryAction) {
            Button { model.openSettings?() } label: { Label("Settings", systemImage: "gearshape") }
                .help(model.tip("Settings", "settings"))
            if model.developerView {
                Menu {
                    Button { model.present(.doctor) } label: { Label("Doctor", systemImage: "stethoscope") }
                    Button { model.present(.memory) } label: { Label("Memory", systemImage: "brain") }
                    Button { model.present(.issue) } label: { Label("Report an Issue", systemImage: "ladybug") }
                    Button { Task { await model.reload() } } label: { Label("Refresh", systemImage: "arrow.clockwise") }
                    Button { Task { await model.checkUpdate(userInitiated: true) } } label: {
                        Label("Check for Updates", systemImage: "arrow.down.circle")
                    }
                    Divider()
                    Button { model.present(.help) } label: { Label("Keyboard Shortcuts", systemImage: "questionmark.circle") }
                    Divider()
                    Button { NSApp.terminate(nil) } label: { Label("Quit", systemImage: "power") }
                } label: {
                    Label("More", systemImage: "ellipsis")
                }
                .help("More: Doctor, Memory, Refresh, Updates, Help, Quit")
            }
        }
    }
}

// MARK: Window-centred title

private struct PinnedTitle: View {
    @ObservedObject var model: AppModel
    var body: some View {
        TitleBudgetBar().environmentObject(model).themedClear(model.theme)
    }
}

extension NSView {
    /// Hosted titlebar content swallows the system's double-click-to-zoom; restore it for
    /// clicks the content itself didn't handle (buttons take theirs first).
    fileprivate func titlebarMouseDown(_ event: NSEvent, _ passOn: (NSEvent) -> Void) {
        if event.clickCount == 2 { window?.performZoom(nil) } else { passOn(event) }
    }
}

private final class TitlebarHostingView<Content: View>: NSHostingView<Content> {
    override func mouseDown(with event: NSEvent) { titlebarMouseDown(event, super.mouseDown) }

    /// A titlebar accessory keeps the width it was given. The controls change width (the Developer view adds the sidebar
    /// and side-by-side buttons), so follow the content, or the bubbles are cut off at the old edge.
    override func invalidateIntrinsicContentSize() {
        super.invalidateIntrinsicContentSize()
        let width = fittingSize.width
        if width > 0, abs(frame.width - width) > 0.5 {
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.setFrameSize(NSSize(width: width, height: self.frame.height))
            }
        }
    }
}

/// Hosts the title; ignores clicks outside the content and hides itself when the
/// titlebar is too narrow to fit it clear of the toolbar items on both sides.
private final class PinnedTitleHost: NSHostingView<PinnedTitle> {
    override func mouseDown(with event: NSEvent) { titlebarMouseDown(event, super.mouseDown) }
    /// Space reserved on each side for the sidebar button / traffic lights and toolbar buttons.
    static let sideReserve: CGFloat = 345
    static let minTitleWidth: CGFloat = 130
    override func layout() {
        super.layout()
        guard let bar = superview else { return }
        // The host is width-capped to the space between the sides, so ViewThatFits drops
        // the budget lines first; only hide when even the bare name and version won't fit.
        let fits = bar.bounds.width - 2 * Self.sideReserve >= Self.minTitleWidth
        // Changing visibility inside layout asks the window for a constraint update, which
        // AppKit rejects mid-pass (NSInternalInconsistencyException); do it after the pass.
        if isHidden == fits {
            DispatchQueue.main.async { [weak self] in
                guard let self, let bar = self.superview else { return }
                let fits = bar.bounds.width - 2 * Self.sideReserve >= Self.minTitleWidth
                if self.isHidden == fits { self.isHidden = !fits }
            }
        }
    }
}

@MainActor
enum PinnedTitleBar {
    static let identifier = NSUserInterfaceItemIdentifier("aimessage.pinnedTitle")

    /// Pins the title to the centre of the whole titlebar, independent of the sidebar split.
    static func install(in window: NSWindow) {
        guard let bar = window.standardWindowButton(.closeButton)?.superview else { return }
        if bar.subviews.contains(where: { $0.identifier == identifier }) { return }
        let host = PinnedTitleHost(rootView: PinnedTitle(model: AppModel.shared))
        host.identifier = identifier
        // The default min/max-size options make SwiftUI request constraint updates from
        // inside layout; only the intrinsic size is needed here.
        host.sizingOptions = [.intrinsicContentSize]
        host.translatesAutoresizingMaskIntoConstraints = false
        host.wantsLayer = true
        host.layer?.backgroundColor = NSColor.clear.cgColor
        bar.addSubview(host, positioned: .below, relativeTo: nil)
        NSLayoutConstraint.activate([
            host.centerXAnchor.constraint(equalTo: bar.centerXAnchor),
            host.centerYAnchor.constraint(equalTo: bar.centerYAnchor),
            host.widthAnchor.constraint(lessThanOrEqualTo: bar.widthAnchor, constant: -2 * PinnedTitleHost.sideReserve),
        ])
    }
}

// MARK: Pinned session controls

/// Sidebar toggle and side-by-side. Hosted as a titlebar accessory next to the
/// traffic lights, because toolbar items in a split view slide with the sidebar divider.
struct SessionControls: View {
    @EnvironmentObject var model: AppModel

    private var canSplit: Bool {
        model.canSplit
    }

    var body: some View {
        HStack(spacing: 0) {
            // The view switch comes first and never moves: it is what you click to change views, so the Developer view's
            // sidebar and side-by-side buttons (the Factory sidebar is a rail that follows the pointer) grow out to its right.
            ViewSwitch()
            if model.developerView {
                HStack(spacing: AppSpacing.hairline) {
                    control("sidebar.leading", model.tip("Show or hide the sidebar", "sidebar")) { model.toggleSidebar() }
                    control(model.splitCompare ? "rectangle.split.2x1.fill" : "rectangle.split.2x1",
                            model.tip(model.splitCompare ? "Show one session at a time" : "Show sessions side by side")) {
                        model.splitCompare.toggle()
                    }
                    .disabled(!canSplit)
                }
                .padding(.horizontal, 3)
                .padding(.vertical, 3)
                .modifier(ToolbarBubble())
                .padding(.horizontal, AppSpacing.sm)
                .frame(maxHeight: .infinity)
                .transition(.opacity)
            }
        }
    }

    private func control(_ symbol: String, _ tip: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
        }
        .buttonStyle(TitlebarIconStyle())
        .help(tip)
    }
}

/// The rounded "bubble" the system draws around grouped toolbar items.
private struct ToolbarBubble: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            content.glassEffect(.regular, in: Capsule())
        } else {
            content
                .background(.regularMaterial, in: Capsule())
                .overlay(Capsule().strokeBorder(Color.primary.opacity(0.12)))
        }
    }
}

/// Icon-only button that matches the system toolbar buttons beside it.
private struct TitlebarIconStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        Inner(configuration: configuration)
    }

    private struct Inner: View {
        let configuration: ButtonStyle.Configuration
        @State private var hover = false
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            configuration.label
                .font(.system(size: 15, weight: .regular))
                .foregroundStyle(enabled ? .primary : .tertiary)
                .frame(width: 34, height: 32)
                .background(
                    Capsule()
                        .fill(Color.primary.opacity(configuration.isPressed ? 0.18 : hover ? 0.09 : 0))
                )
                .contentShape(Rectangle())
                .onHover { hover = $0 }
                .appAnimation(AppMotion.hover, value: hover)
                .appAnimation(AppMotion.press, value: configuration.isPressed)
        }
    }
}

@MainActor
enum SidebarAccessory {
    static let identifier = NSUserInterfaceItemIdentifier("aimessage.sessionControls")

    static func install(in window: NSWindow) {
        if window.titlebarAccessoryViewControllers.contains(where: { $0.identifier == identifier }) { return }
        let host = TitlebarHostingView(rootView: SessionControls().environmentObject(AppModel.shared).themedClear(AppModel.shared.theme))
        host.sizingOptions = [.intrinsicContentSize]
        host.frame.size = host.fittingSize
        let vc = NSTitlebarAccessoryViewController()
        vc.identifier = identifier
        vc.layoutAttribute = .leading
        vc.view = host
        window.addTitlebarAccessoryViewController(vc)
    }

    /// Hides the system's own sidebar toggle items so only ours shows, and keeps them hidden. AppKit puts the item
    /// back to visible whenever the toolbar re-syncs (for instance when a text field takes focus), and a visible
    /// zero-width item counts as clipped, so the toolbar grows a ">>" overflow chevron next to search.
    static func hideSystemToggle(in window: NSWindow) {
        hideNow(in: window)
        guard objc_getAssociatedObject(window, &watchKey) == nil else { return }
        let token = NotificationCenter.default.addObserver(forName: NSWindow.didUpdateNotification, object: window, queue: .main) { note in
            guard let window = note.object as? NSWindow else { return }
            MainActor.assumeIsolated { hideNow(in: window) }
        }
        objc_setAssociatedObject(window, &watchKey, WatchToken(token), .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
    }

    private static func hideNow(in window: NSWindow) {
        for item in window.toolbar?.items ?? [] where item.itemIdentifier.rawValue.contains("toggleSidebar") && !item.isHidden {
            item.isHidden = true
        }
    }

    private static var watchKey: UInt8 = 0

    /// Removes the observer when the window goes away.
    private final class WatchToken {
        let token: NSObjectProtocol
        init(_ token: NSObjectProtocol) { self.token = token }
        deinit { NotificationCenter.default.removeObserver(token) }
    }
}

// MARK: Hint bar

struct HintBar: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject private var vim = VimText.shared

    var body: some View {
        VStack(spacing: 0) {
            Divider()
            HStack(spacing: AppSpacing.xxl) {
                if let id = model.open?.sessionID {
                    hint("back", "overview")
                    hint("palette", "go to…")
                    hint("new", model.developerView ? "new" : "new request")
                    HStack(spacing: AppSpacing.xs) {
                        KeyChip(text: "⌘[")
                        KeyChip(text: "⌘]")
                        Text("previous · next")
                    }
                    if model.isCompare(id), model.comparePartner(of: id) != nil {
                        Text(model.splitCompare ? "side by side" : "one at a time")
                    }
                } else if model.open?.workID != nil {
                    hint("palette", "go to…")
                    hint("new", "new request")
                    HStack(spacing: AppSpacing.xs) {
                        KeyChip(text: "⌘[")
                        KeyChip(text: "⌘]")
                        Text("previous · next")
                    }
                } else if model.open != nil {
                    hint("back", "overview")
                    hint("palette", "go to…")
                } else {
                    HStack(spacing: AppSpacing.xs) {
                        KeyChip(text: model.firstKey("down"))
                        KeyChip(text: model.firstKey("up"))
                        Text("move")
                    }
                    hint("open", "open")
                    if model.developerView {
                        hint("new", "new session")
                        hint("quick", "quick task")
                        hint("compare", "compare")
                        hint("ship", "ship")
                    } else {
                        hint("new", "new request")
                    }
                    hint("search", "search")
                    hint("palette", "everything")
                    hint("developer", model.viewMode.other == .developer ? "developer view" : "factory view")
                }
                hint("hints", "click anything")
                hint("help", "help")
                Spacer()
                if !vim.label.isEmpty {
                    Text(vim.label).font(.caption.monospaced().weight(.bold)).foregroundStyle(model.theme.accent)
                }
                if model.status != "Ready" {
                    Text(model.status).foregroundStyle(.secondary)
                }
                if !model.version.isEmpty {
                    Text("v\(model.version.hasPrefix("v") ? String(model.version.dropFirst()) : model.version)")
                        .monospacedDigit().foregroundStyle(.tertiary)
                }
                GitHubLink()
            }
            .font(AppFont.meta)
            .foregroundStyle(.secondary)
            .padding(.horizontal, AppSpacing.xxl)
            .padding(.vertical, AppSpacing.sm)
            .lineLimit(1)
        }
        .background(model.theme.isSystem ? AnyShapeStyle(.bar) : AnyShapeStyle(model.theme.surface))
        .contentShape(Rectangle())
        .onTapGesture { model.present(.help) }
    }

    @ViewBuilder
    private func hint(_ action: String, _ word: String) -> some View {
        let key = model.firstKey(action)
        if !key.isEmpty {
            HStack(spacing: AppSpacing.xs) {
                KeyChip(text: key)
                Text(word)
            }
        }
    }
}

/// The GitHub mark (Octicons mark-github) as a template image, linking to the repo.
private struct GitHubLink: View {
    private static let svg = """
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" width="16" height="16"><path fill="#000" d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z"/></svg>
    """
    private static let mark: NSImage? = {
        guard let img = NSImage(data: Data(svg.utf8)) else { return nil }
        img.isTemplate = true
        return img
    }()

    var body: some View {
        Link(destination: URL(string: "https://github.com/nickreck/AiMessage")!) {
            if let mark = Self.mark {
                Image(nsImage: mark).renderingMode(.template).resizable().frame(width: 13, height: 13)
            } else {
                Text("GitHub")
            }
        }
        .buttonStyle(.plain)
        .foregroundStyle(.secondary)
        .help("AiMessage on GitHub")
    }
}

// MARK: Update banner

struct UpdateBanner: View {
    @EnvironmentObject var model: AppModel
    let info: JSON

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: AppSpacing.md) {
                Image(systemName: "arrow.down.circle.fill").foregroundStyle(.yellow)
                let latest = info.str("latest")
                switch info.str("state") {
                case "installing":
                    Text("Updating AiMessage in the background…")
                    Spacer()
                    ProgressView().controlSize(.small)
                case "ready":
                    Text("AiMessage \(latest.isEmpty ? "update" : latest) is installed. Restart to use it.")
                    Spacer()
                    Button("Restart") { model.restartForUpdate() }
                    Button("Later") { model.dismissUpdateBanner() }
                case "failed":
                    Text("The update failed. \(info.str("error"))").lineLimit(2)
                    Spacer()
                    Button("Try again") { model.installUpdate() }
                    Button("Dismiss") { model.dismissUpdateBanner() }
                default:
                    Text("AiMessage \(latest.isEmpty ? "update" : latest) is out.")
                    Spacer()
                    Button("Update") { model.installUpdate() }
                    Button("Dismiss") { model.dismissUpdateBanner() }
                }
            }
            .padding(.horizontal, AppSpacing.xxl)
            .padding(.vertical, AppSpacing.sm)
            .background(Color.yellow.opacity(0.15))
            Divider()
        }
    }
}

// MARK: Loading and empty states

struct LoadingView: View {
    var body: some View {
        ProgressView()
            .controlSize(.large)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// Shown instead of Home when the daemon cannot be reached.
struct EmptyHome: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        ContentUnavailableView {
            Label("Can't reach the AiMessage daemon", systemImage: "exclamationmark.triangle")
        } description: {
            Text(model.status)
        } actions: {
            Button("Restart daemon") { Task { await model.ensureDaemon(); await model.reload() } }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The Developer view's empty state, as in release 1.21.0: shown when no session is selected.
struct DeveloperEmptyHome: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        if model.loaded && model.status != "Ready" {
            EmptyHome()
        } else {
            VStack(spacing: AppSpacing.xxl) {
                Image(systemName: "terminal").font(.system(size: 40)).foregroundStyle(.secondary)
                Text("Your sessions live here").font(.title2.bold())
                Text("A session is an AI agent (Claude or Grok) working in a repo. Start one and it shows up on the left.")
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: 420)
                HStack(spacing: AppSpacing.lg) {
                    Button { model.present(.newSession(background: false, compare: false)) } label: { Text("New session") }
                        .buttonStyle(KeyButtonStyle(key: model.firstKey("new"), prominent: true))
                    Button { model.present(.newSession(background: false, compare: true)) } label: { Text("Compare Claude and Grok") }
                        .buttonStyle(KeyButtonStyle(key: model.firstKey("compare")))
                }
                Text("Older sessions are under History.").font(AppFont.meta).foregroundStyle(.tertiary)
            }
            .padding(30)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}
