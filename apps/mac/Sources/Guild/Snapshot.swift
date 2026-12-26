import AgentKit
import AppKit
import SwiftUI

/// Saves pictures of the main window, for checking layout without a screen recording permission.
/// Preview builds only, and only when GUILD_SNAPSHOT_DIR is set: it selects each id in
/// GUILD_SNAPSHOT_PAGES (comma separated, default the request list pages), waits for the page to
/// settle, and writes <dir>/<n>-<id>.png of the whole window, title bar included.
/// With GUILD_SNAPSHOT_LIST=1 the request list is filled with fixture requests, quick fixes and projects. Its pages: "list" (nothing
/// selected: the start box), "list:selected" (the fixture request open), "list:compose" (New request), "list:filtered" (one project),
/// "list:search" (a search typed) and "list:more" (every finished request shown). "settings:projects" draws Settings > Projects.
/// GUILD_SNAPSHOT_AUDIENCE=domain_expert draws as a domain expert would see it (no key hints).
/// GUILD_SNAPSHOT_SIZE=WxH sets the size of the fixture pages (e.g. 1400x2600) and GUILD_SNAPSHOT_APPEARANCE=dark (or light)
/// draws in the dark appearance. "fixture:request" draws SnapshotFixture's request page without a daemon and "fixture:request:open"
/// the same with every collapsible section open (Deliverables' Description and Mend, each piece's Details, Questions and Bugs), "fixture:chat" the same with the planner chat panel open; "fixture:request:inspect:<name>" the same with the inspector open on plan, piece (the first), agent (the first), deliverables, pr (the first pull request), spend, activity, questions, bugs, request or review; "fixture:work-settings" the commission settings sheet; "fixture:request:pr:<state>" draws the Deliverables section with the pull request in the state green (draft ready), review (in review, Merge offered), merge (a merge waiting), tweak (a tweak round builds on the branch) stale (the last refresh failed) or projects (two pull requests, one per project); "fixture:session-pr" draws the pull request rows of a session's overview; "fixture:analytics" (the Analytics window's Overview; "fixture:analytics:<tab>" any other tab, e.g. fixture:analytics:agents), "fixture:delivery" (its Delivery tab), "fixture:analytics:quality" (its Quality tab; add ":empty" for a period with nothing in it), "fixture:report" (its Costs tab; the business report's PDF is written next to the picture), "fixture:questions" (the Analytics Questions tab) and "settings:rubrics:open"
/// (the Rubrics pane, with its sensitive paths and tryout) are drawn from fixed data too. These pages are drawn in an offscreen window of that size, so a long page
/// is not cut off by the screen.
/// GUILD_SNAPSHOT_WINDOW=WxH sets the live window's content size (820 is the narrowest it goes), and <dir>/toolbar.txt then says
/// per live page whether the toolbar shows its ">>" overflow chevron.
/// "sheet:new" opens the New request sheet and pictures it ("sheet:new-options" is the same: the options are always shown).
@MainActor
enum Snapshot {
    static func runIfAsked() {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["GUILD_SNAPSHOT_DIR"], !dir.isEmpty,
              (Bundle.main.bundleURL.lastPathComponent).contains("Preview") else { return }
        let pages = (env["GUILD_SNAPSHOT_PAGES"] ?? "list,list:selected,list:compose,list:filtered,list:search")
            .split(separator: ",").map { String($0).trimmingCharacters(in: .whitespaces) }
        let size = (env["GUILD_SNAPSHOT_SIZE"] ?? "").split(separator: "x").compactMap { Double($0) }
        let want = size.count == 2 ? CGSize(width: size[0], height: size[1]) : nil
        if let a = env["GUILD_SNAPSHOT_AUDIENCE"] { AppModel.shared.setSnapshotAudience(UserAudience(setting: a)) }
        switch env["GUILD_SNAPSHOT_APPEARANCE"] {
        case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
        case "light": NSApp.appearance = NSAppearance(named: .aqua)
        default: break
        }
        if env["GUILD_SNAPSHOT_LIST"] == "1" {
            SnapshotFixture.shellWorks = SnapshotFixture.makeShellWorks()
            SnapshotFixture.shellFast = SnapshotFixture.makeShellFast()
            SnapshotFixture.shellProjects = SnapshotFixture.makeShellProjects()
        }
        let windowSize = (env["GUILD_SNAPSHOT_WINDOW"] ?? "").split(separator: "x").compactMap { Double($0) }
        Task { @MainActor in
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            if windowSize.count == 2, let w = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil && $0.sheetParent == nil }) {
                w.setContentSize(NSSize(width: windowSize[0], height: windowSize[1]))
            }
            // Let the daemon connect and the first lists load.
            try? await Task.sleep(for: .seconds(4))
            for (i, id) in pages.enumerated() {
                let url = URL(fileURLWithPath: dir).appendingPathComponent("\(i + 1)-\(id.replacingOccurrences(of: ":", with: "-")).png")
                if id.hasPrefix("sheet:new") {
                    AppModel.shared.present(.newRequest)
                    try? await Task.sleep(for: .seconds(2.5))
                    write(to: url, sheet: true)
                    AppModel.shared.sheet = nil
                    try? await Task.sleep(for: .seconds(1))
                } else if id.hasPrefix("list") {
                    let model = AppModel.shared
                    model.projectFilter = ""
                    model.query = ""
                    SnapshotFixture.useFixtures = true
                    SnapshotFixture.load(into: model.workController(for: SnapshotFixture.workID))
                    await model.reloadProjects()
                    model.setNavStyle(.tabs)
                    model.showPage()
                    switch id {
                    case "list:closed": model.openItem(SidebarID.work(SnapshotFixture.workID))
                    case "list:selected", "list:hover": model.openItem(SidebarID.work(SnapshotFixture.workID))
                    case "list:compose": model.newRequest()
                    case "list:filtered": model.projectFilter = "api"; model.selectedID = nil; model.open = nil
                    case "list:search": model.selectedID = nil; model.open = nil; model.query = "login"; model.focusSearch = true
                    default: model.selectedID = nil; model.open = nil
                    }
                    try? await Task.sleep(for: .seconds(2))
                    write(to: url)
                    logToolbar(id, dir: dir)
                    model.projectFilter = ""
                    model.query = ""
                } else if id.hasPrefix("nav:") {
                    // "nav:<style>" (sidebar, switcher, tabs, overview) lists the fixture requests; "nav:<style>:open" also opens one.
                    let parts = id.split(separator: ":").map(String.init)
                    let model = AppModel.shared
                    model.projectFilter = ""
                    model.query = ""
                    SnapshotFixture.useFixtures = true
                    SnapshotFixture.load(into: model.workController(for: SnapshotFixture.workID))
                    await model.reloadProjects()
                    model.setNavStyle(NavStyle(rawValue: parts.count > 1 ? parts[1] : "") ?? .tabs)
                    model.stateFilter = .all
                    model.grouping = .project
                    model.pageLayout = .cards
                    if parts.count > 2, parts[2] == "open" {
                        model.openItem(SidebarID.work(SnapshotFixture.workID))
                    } else {
                        model.selectedID = nil
                        model.showPage()
                    }
                    // "nav:<style>:big" adds 2,000 jobs, to see the first page and "Show more" of a long list.
                    if parts.count > 2, parts[2] == "big" {
                        let base = SnapshotFixture.shellWorks ?? model.works
                        let extra = (0..<2000).compactMap { i -> WorkItem? in
                            WorkItem(["id": "big\(i)", "title": "Generated commission \(i)", "repo": "repo\(i % 6)", "phase": i % 5 == 0 ? "done" : "implementing",
                                      "needs_you": i % 40 == 0 ? 1 : 0, "created_at": "2026-12-10T08:00:00Z", "updated_at": "2026-12-1\(i % 9)T10:00:00Z"])
                        }
                        SnapshotFixture.shellWorks = base + extra
                        model.works = base + extra
                    }
                    // "nav:<style>:listview", ":status" and ":filtered" show the page in rows, grouped by status, and narrowed.
                    if parts.count > 2, parts[2] == "listview" { model.pageLayout = .list }
                    if parts.count > 2, parts[2] == "status" { model.grouping = .status }
                    if parts.count > 2, parts[2] == "filtered" { model.stateFilter = .needsYou; model.projectFilter = model.projectNames.first ?? "" }
                    if parts.count > 2, parts[2] == "list" { model.navListOpen = true }
                    if parts.count > 2, parts[2] == "alerts" {
                        model.postAlert(AppAlert(id: "a1", title: "Add a login page with lockout", body: "Needs your decision", kind: .needsMe,
                                                 workID: SnapshotFixture.workID, sessionID: ""))
                        model.postAlert(AppAlert(id: "a2", title: "Fix the broken footer link", body: "Delivered", kind: .done,
                                                 workID: "", sessionID: "x"))
                        model.postAlert(AppAlert(id: "a3", title: "Rename the settings page", body: "Closed", kind: .closed,
                                                 workID: "", sessionID: "y"))
                    }
                    if parts.count > 2, parts[2] == "switcher" {
                        model.present(.switcher)
                        try? await Task.sleep(for: .seconds(2.5))
                        write(to: url, sheet: true)
                        model.sheet = nil
                        try? await Task.sleep(for: .seconds(1))
                        continue
                    }
                    try? await Task.sleep(for: .seconds(2))
                    write(to: url)
                    logToolbar(id, dir: dir)
                    model.navListOpen = false
                    for a in model.alerts { model.dismissAlert(a.id) }
                } else if id.hasPrefix("ui:") {
                    // "ui:request" and "ui:chat" open the fixture request.
                    let model = AppModel.shared
                    SnapshotFixture.useFixtures = true
                    SnapshotFixture.load(into: model.workController(for: SnapshotFixture.workID))
                    model.selectedID = nil
                    try? await Task.sleep(for: .seconds(0.8))
                    SnapshotFixture.openChat = id == "ui:chat"
                    model.openItem(SidebarID.work(SnapshotFixture.workID))
                    try? await Task.sleep(for: .seconds(2))
                    write(to: url)
                    logToolbar(id, dir: dir)
                    SnapshotFixture.openChat = false
                } else if id.hasPrefix("fixture:") || id.hasPrefix("settings:") {
                    await writeFixture(id, want: want, to: url)
                } else {
                    AppModel.shared.openItem(id)
                    try? await Task.sleep(for: .seconds(1.5))
                    write(to: url)
                    logToolbar(id, dir: dir)
                }
            }
            FileManager.default.createFile(atPath: (dir as NSString).appendingPathComponent("done"), contents: Data())
        }
    }

    /// Appends the window width, the toolbar's items and whether it shows its ">>" overflow chevron to <dir>/toolbar.txt.
    private static func logToolbar(_ id: String, dir: String) {
        guard let w = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil && $0.sheetParent == nil }),
              let tb = w.toolbar else { return }
        var chevron = false
        func find(_ v: NSView) {
            if String(describing: type(of: v)) == "NSToolbarClippedItemsIndicator" { chevron = true }
            v.subviews.forEach(find)
        }
        if let root = w.contentView?.superview { find(root) }
        let items = tb.items.map { "\($0.itemIdentifier.rawValue.suffix(24))(hidden=\($0.isHidden))" }
        let line = "\(id) width=\(Int(w.frame.width)) chevron=\(chevron) items=\(items)\n"
        let path = (dir as NSString).appendingPathComponent("toolbar.txt")
        if let h = FileHandle(forWritingAtPath: path) { h.seekToEndOfFile(); h.write(Data(line.utf8)); try? h.close() }
        else { try? line.write(toFile: path, atomically: true, encoding: .utf8) }
    }

    private static func writeFixture(_ id: String, want: CGSize?, to url: URL) async {
        SnapshotFixture.useFixtures = true
        SnapshotFixture.openAll = id.hasSuffix(":open") || id.hasPrefix("fixture:analytics") || id == "fixture:questions" || id == "settings:rubrics:open" || id == "settings:skill-sheet-edit"
        SnapshotFixture.openChat = id.hasPrefix("fixture:chat")
        let request = FixturePageRequest(id)
        SnapshotFixture.pullRequestVariant = request?.variant ?? ""
        SnapshotFixture.qualityEmpty = id.hasSuffix(":empty")
        defer {
            SnapshotFixture.pullRequestVariant = ""
            SnapshotFixture.useFixtures = false
            SnapshotFixture.openAll = false
            SnapshotFixture.openChat = false
            SnapshotFixture.qualityEmpty = false
        }
        let model = AppModel.shared
        let width = want?.width ?? 1000, height = want?.height ?? 1600
        let page: AnyView
        if id == "settings:projects" {
            await model.reloadProjects()
            page = AnyView(ProjectsPane().environmentObject(model).frame(width: 680, height: 420, alignment: .top))
        } else if id == "settings:skills" {
            page = AnyView(SkillsPane().environmentObject(model).frame(width: 680, height: 520, alignment: .top))
        } else if id.hasPrefix("settings:skill-sheet") {
            SnapshotFixture.shellProjects = SnapshotFixture.makeShellProjects()
            await model.reloadProjects()
            let editor = SkillsEditorModel()
            await editor.load(model)
            let mode: SkillSheetMode = id.hasSuffix("-import") ? .importFrom("/Users/me/Downloads/pg-skill.zip") : id.hasSuffix("-server") ? .toolServer : .edit("prod-db")
            page = AnyView(SkillFormSheet(mode: mode, editor: editor) {}.environmentObject(model))
        } else if id == "settings:rubrics-editor" {
            let use = RubricLibrary(SnapshotFixture.rubricFiles).uses[0]
            page = AnyView(RubricEditorSheet(files: RubricFilesModel(), draft: RubricFileDraft(use: use.id, file: use.files[0])) {}.environmentObject(model))
        } else if id == "settings:rubrics" || id == "settings:rubrics:open" {
            page = AnyView(RubricsPane().environmentObject(model).frame(width: 680, height: height, alignment: .top))
        } else if let tab = analyticsTab(id) {
            if tab == .costs {
                let report = BusinessReport(SnapshotFixture.businessReport)
                _ = BusinessReportExport.writePDF(report, theme: model.theme, to: url.deletingPathExtension().appendingPathExtension("pdf"))
            }
            page = AnyView(AnalyticsWindow(tab: tab, snapshot: true).environmentObject(model).frame(width: max(width, 1000)))
        } else if id == "fixture:session-pr" {
            // The pull request rows as a session's overview lists them: the shared row in its ordinary mode.
            let rows = [SnapshotFixture.pullRequest(variant: "green"), SnapshotFixture.pullRequest(variant: "")]
            page = AnyView(OverviewCard {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(rows.indices, id: \.self) { i in
                        if i > 0 { Divider() }
                        PRRow(pr: rows[i]).environmentObject(model).padding(AppSpacing.xl)
                    }
                }
            }.padding(AppSpacing.section).frame(width: width, alignment: .top))
        } else if id == "fixture:questions" {
            page = AnyView(QuestionsPanel().padding(AppSpacing.section).environmentObject(model).frame(width: width, height: height, alignment: .top))
        } else if id == "fixture:work-settings" {
            let c = model.workController(for: SnapshotFixture.workID)
            SnapshotFixture.load(into: c)
            page = AnyView(WorkSettingsSheet(controller: c).environmentObject(model).frame(width: 680, height: 640, alignment: .top))
        } else {
            let c = model.workController(for: SnapshotFixture.workID)
            SnapshotFixture.load(into: c)
            let panel = SnapshotFixture.openChat ? WorkPanel.chat : SnapshotFixture.inspector(request?.inspect ?? "", in: c).map(WorkPanel.inspector)
            // Set once this page shows: the previous page's view of the same controller closes its panel as it goes.
            let work = WorkView(controller: c).environmentObject(model)
                .task { try? await Task.sleep(for: .milliseconds(500)); c.panel = panel }
            page = AnyView(work.frame(width: width, height: height, alignment: .top))
        }
        await writeOffscreen(AnyView(page.background(Color(nsColor: .windowBackgroundColor)).themed(model.theme)), to: url)
    }

    /// The Analytics window tab a fixture page draws: "fixture:analytics" (Overview, or "fixture:analytics:<tab>" for any tab),
    /// "fixture:report" (Costs) and "fixture:delivery" (Delivery).
    static func analyticsTab(_ id: String) -> AnalyticsTab? {
        switch id {
        case "fixture:analytics": return .overview
        case "fixture:report": return .costs
        case "fixture:delivery": return .delivery
        default:
            let prefix = "fixture:analytics:"
            // A trailing ":empty" draws the tab for a period with nothing in it.
            let name = String(id.dropFirst(prefix.count)).replacingOccurrences(of: ":empty", with: "")
            return id.hasPrefix(prefix) ? AnalyticsTab(rawValue: name) : nil
        }
    }

    /// Draws a view in a window nobody sees and saves it.
    private static func writeOffscreen(_ view: AnyView, to url: URL) async {
        let host = NSHostingView(rootView: view)
        let size = host.fittingSize
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: size.width, height: size.height),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        // Only when GUILD_SNAPSHOT_APPEARANCE is set (the snapshot hook): the app's own appearance sync can reset NSApp.appearance once settings load, so the pictured window keeps what was asked for.
        switch ProcessInfo.processInfo.environment["GUILD_SNAPSHOT_APPEARANCE"] {
        case "dark": window.appearance = NSAppearance(named: .darkAqua)
        case "light": window.appearance = NSAppearance(named: .aqua)
        default: window.appearance = NSApp.appearance
        }
        window.setFrameOrigin(NSPoint(x: -30000, y: -30000))
        window.orderBack(nil)
        try? await Task.sleep(for: .seconds(2))
        host.frame = NSRect(origin: .zero, size: host.fittingSize)
        host.layoutSubtreeIfNeeded()
        if let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) {
            host.cacheDisplay(in: host.bounds, to: rep)
            try? trimmed(rep).representation(using: .png, properties: [:])?.write(to: url)
        }
        window.orderOut(nil)
    }

    /// Cuts the empty page colour off the bottom, keeping a margin.
    private static func trimmed(_ rep: NSBitmapImageRep) -> NSBitmapImageRep {
        guard let bg = rep.colorAt(x: 2, y: rep.pixelsHigh - 2) else { return rep }
        var last = 0
        for y in stride(from: rep.pixelsHigh - 1, through: 0, by: -1) {
            if stride(from: 0, to: rep.pixelsWide, by: 3).contains(where: { rep.colorAt(x: $0, y: y) != bg }) { last = y; break }
        }
        let h = min(rep.pixelsHigh, last + 60)
        guard h < rep.pixelsHigh, let cg = rep.cgImage?.cropping(to: CGRect(x: 0, y: 0, width: rep.pixelsWide, height: h)) else { return rep }
        return NSBitmapImageRep(cgImage: cg)
    }

    private static func write(to url: URL, sheet: Bool = false) {
        guard let main = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil && $0.sheetParent == nil }) else { return }
        let window = sheet ? (main.attachedSheet ?? main) : main
        guard let frame = window.contentView?.superview ?? window.contentView,
              let rep = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else { return }
        frame.cacheDisplay(in: frame.bounds, to: rep)
        try? withLiveLists(rep, in: frame).representation(using: .png, properties: [:])?.write(to: url)
    }

    /// A sidebar list in the live window comes out as a blank column in `cacheDisplay` of the window: the sidebar column
    /// sits in a floating glass layer and the list's rows are layer-hosted, which `cacheDisplay` does not walk (the rows
    /// are in the view tree and draw on screen: the table has them and the offscreen render shows them). So each list's
    /// own layer tree is rendered with Core Animation and drawn over its place in the picture.
    private static func withLiveLists(_ rep: NSBitmapImageRep, in frame: NSView) -> NSBitmapImageRep {
        var lists: [NSTableView] = []
        func find(_ v: NSView) {
            if let table = v as? NSTableView { lists.append(table) }
            v.subviews.forEach(find)
        }
        find(frame)
        guard !lists.isEmpty, let base = rep.cgImage else { return rep }
        let scale = CGFloat(rep.pixelsWide) / frame.bounds.width
        guard let ctx = CGContext(data: nil, width: rep.pixelsWide, height: rep.pixelsHigh, bitsPerComponent: 8, bytesPerRow: 0,
                                  space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return rep }
        ctx.draw(base, in: CGRect(x: 0, y: 0, width: rep.pixelsWide, height: rep.pixelsHigh))
        for list in lists {
            guard let layer = list.layer else { continue }
            let r = list.convert(list.bounds, to: frame)
            ctx.saveGState()
            // A table is a flipped view: its layer's origin is the top left.
            ctx.translateBy(x: r.minX * scale, y: (list.isFlipped ? r.maxY : r.minY) * scale)
            ctx.scaleBy(x: scale, y: list.isFlipped ? -scale : scale)
            layer.render(in: ctx)
            ctx.restoreGState()
        }
        guard let image = ctx.makeImage() else { return rep }
        return NSBitmapImageRep(cgImage: image)
    }
}
