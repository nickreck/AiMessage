import AgentKit
import AppKit
import SwiftUI

/// Saves pictures of the main window, for checking layout without a screen recording permission.
/// Preview builds only, and only when AIMESSAGE_SNAPSHOT_DIR is set: it selects each id in
/// AIMESSAGE_SNAPSHOT_PAGES (comma separated, default the Factory pages), waits for the page to
/// settle, and writes <dir>/<n>-<id>.png of the whole window, title bar included.
/// AIMESSAGE_SNAPSHOT_SIZE=WxH sets the size of the fixture pages (e.g. 1400x2600) and AIMESSAGE_SNAPSHOT_APPEARANCE=dark
/// draws in the dark appearance. "fixture:request" draws SnapshotFixture's request without a daemon and "fixture:request:open"
/// the same with every collapsible section open, "fixture:chat" the same with the planner chat panel open; "fixture:report" (the Factory view's business report; its PDF is written next to the picture), "fixture:questions" (the Analytics Questions tab) and "settings:routing"
/// (the Routing pane) are drawn from fixed data too. These pages are drawn in an offscreen window of that size, so a long page
/// is not cut off by the screen.
/// AIMESSAGE_SNAPSHOT_WINDOW=WxH sets the live window's content size (820 is the narrowest it goes), and <dir>/toolbar.txt then says
/// per live page whether the toolbar shows its ">>" overflow chevron.
/// "sheet:new" opens the New request sheet and pictures it ("sheet:new-options" is the same: the options are always shown).
@MainActor
enum Snapshot {
    static func runIfAsked() {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["AIMESSAGE_SNAPSHOT_DIR"], !dir.isEmpty,
              (Bundle.main.bundleURL.lastPathComponent).contains("Preview") else { return }
        let pages = (env["AIMESSAGE_SNAPSHOT_PAGES"] ?? "p:home,p:needs,p:projects,p:history")
            .split(separator: ",").map { String($0).trimmingCharacters(in: .whitespaces) }
        let size = (env["AIMESSAGE_SNAPSHOT_SIZE"] ?? "").split(separator: "x").compactMap { Double($0) }
        let want = size.count == 2 ? CGSize(width: size[0], height: size[1]) : nil
        if env["AIMESSAGE_SNAPSHOT_APPEARANCE"] == "dark" { NSApp.appearance = NSAppearance(named: .darkAqua) }
        if env["AIMESSAGE_SNAPSHOT_RAIL"] == "1" { SnapshotFixture.shellWorks = SnapshotFixture.makeShellWorks() }
        let windowSize = (env["AIMESSAGE_SNAPSHOT_WINDOW"] ?? "").split(separator: "x").compactMap { Double($0) }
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
                } else if id.hasPrefix("ui:") {
                    // "ui:rail" shows the Factory view's rail as it rests and "ui:rail:open" the wide panel it opens into (preview builds
                    // only, since no pointer is there); "ui:request" and "ui:chat" open the fixture request.
                    let model = AppModel.shared
                    switch id {
                    case "ui:rail": model.railHover.focus(false)
                    case "ui:rail:open": model.railHover.focus(true)
                    case "ui:rail:path": model.railHover.focus(false); await drivePointer()
                    default:
                        model.railHover.focus(false)
                        SnapshotFixture.useFixtures = true
                        SnapshotFixture.load(into: model.workController(for: SnapshotFixture.workID))
                        model.openItem(SidebarID.page(.home))
                        try? await Task.sleep(for: .seconds(0.8))
                        SnapshotFixture.openChat = id == "ui:chat"
                        model.openItem(SidebarID.work(SnapshotFixture.workID))
                    }
                    try? await Task.sleep(for: .seconds(2))
                    write(to: url)
                    logToolbar(id, dir: dir)
                    SnapshotFixture.openChat = false
                } else if id.hasPrefix("fixture:") || id == "settings:routing" {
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

    /// Moves the real cursor along off rail, Home icon (rest 1s), right into the panel, back over the rail edge, off; the hover trace
    /// (AIMESSAGE_DEBUG_RAIL) then shows what the rail's hover regions did. Needs the window on screen.
    private static func drivePointer() async {
        guard let w = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil && $0.sheetParent == nil }),
              let screen = w.screen else { return }
        NSApp.activate(ignoringOtherApps: true)
        w.makeKeyAndOrderFront(nil)
        try? await Task.sleep(for: .seconds(1))
        // Window-content coordinates: x from the left edge, y below the top of the content area.
        var cur = CGPoint(x: 700, y: 400)
        func move(_ x: CGFloat, _ y: CGFloat, _ label: String) async {
            RailDebug.log("-- pointer to \(label) (\(Int(x)),\(Int(y)))")
            let from = cur
            for i in 1...8 {
                let t = CGFloat(i) / 8
                let q = CGPoint(x: from.x + (x - from.x) * t, y: from.y + (y - from.y) * t)
                cur = q
                let local = NSPoint(x: q.x, y: w.contentLayoutRect.maxY - q.y)
                // A mouseMoved event sent straight to the window, and the real cursor moved to the same place when a display is there.
                let screenPoint = w.convertPoint(toScreen: local)
                CGWarpMouseCursorPosition(CGPoint(x: screenPoint.x, y: screen.frame.maxY - screenPoint.y))
                if let e = NSEvent.mouseEvent(with: .mouseMoved, location: local, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                              windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: 0, pressure: 0) { w.sendEvent(e) }
                try? await Task.sleep(for: .milliseconds(25))
            }
        }
        try? await Task.sleep(for: .seconds(2)); await move(500, 300, "off rail"); try? await Task.sleep(for: .seconds(0.6))
        await move(30, 34, "Home icon"); try? await Task.sleep(for: .seconds(1))
        await move(150, 34, "panel (Home row)"); try? await Task.sleep(for: .seconds(1))
        await move(230, 140, "panel lower"); try? await Task.sleep(for: .seconds(0.8))
        await move(58, 140, "rail edge"); try? await Task.sleep(for: .seconds(0.8))
        await move(30, 140, "rail"); try? await Task.sleep(for: .seconds(0.8))
        await move(500, 300, "off"); try? await Task.sleep(for: .seconds(1))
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
        SnapshotFixture.openAll = id.hasSuffix(":open") || id == "fixture:questions" || id == "settings:routing"
        SnapshotFixture.openChat = id.hasPrefix("fixture:chat")
        defer {
            SnapshotFixture.useFixtures = false
            SnapshotFixture.openAll = false
            SnapshotFixture.openChat = false
        }
        let model = AppModel.shared
        let width = want?.width ?? 1000, height = want?.height ?? 1600
        let page: AnyView
        if id == "settings:routing" {
            page = AnyView(RoutingPane().environmentObject(model).frame(width: 680, height: height, alignment: .top))
        } else if id == "fixture:report" {
            let report = BusinessReport(SnapshotFixture.businessReport)
            _ = BusinessReportExport.writePDF(report, theme: model.theme, to: url.deletingPathExtension().appendingPathExtension("pdf"))
            page = AnyView(BusinessReportView().padding(.bottom, AppSpacing.wide).environmentObject(model).frame(width: width, height: height, alignment: .top))
        } else if id == "fixture:questions" {
            page = AnyView(QuestionsPanel().padding(AppSpacing.section).environmentObject(model).frame(width: width, height: height, alignment: .top))
        } else {
            let c = model.workController(for: SnapshotFixture.workID)
            SnapshotFixture.load(into: c)
            let work = WorkView(controller: c).environmentObject(model)
            page = AnyView(work.frame(width: width, height: height, alignment: .top))
        }
        await writeOffscreen(AnyView(page.background(Color(nsColor: .windowBackgroundColor)).themed(model.theme)), to: url)
    }

    /// Draws a view in a window nobody sees and saves it.
    private static func writeOffscreen(_ view: AnyView, to url: URL) async {
        let host = NSHostingView(rootView: view)
        let size = host.fittingSize
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: size.width, height: size.height),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        window.appearance = NSApp.appearance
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
