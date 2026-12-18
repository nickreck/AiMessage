import AppKit
import SwiftUI

/// Saves pictures of the main window, for checking layout without a screen recording permission.
/// Preview builds only, and only when AIMESSAGE_SNAPSHOT_DIR is set: it selects each id in
/// AIMESSAGE_SNAPSHOT_PAGES (comma separated, default the Factory pages), waits for the page to
/// settle, and writes <dir>/<n>-<id>.png of the whole window, title bar included.
/// AIMESSAGE_SNAPSHOT_SIZE=WxH sets the size of the fixture pages (e.g. 1400x2600) and AIMESSAGE_SNAPSHOT_APPEARANCE=dark
/// draws in the dark appearance. "fixture:request" draws SnapshotFixture's request without a daemon and "fixture:request:open"
/// the same with every collapsible section open, "fixture:chat" the same with the planner chat drawer open ("fixture:chat:sidebar" adds the pinned sidebar); "fixture:questions" (the Analytics Questions tab) and "settings:routing"
/// (the Routing pane) are drawn from fixed data too. These pages are drawn in an offscreen window of that size, so a long page
/// is not cut off by the screen.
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
        Task { @MainActor in
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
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
                } else if id.hasPrefix("fixture:") || id == "settings:routing" {
                    await writeFixture(id, want: want, to: url)
                } else {
                    AppModel.shared.openItem(id)
                    try? await Task.sleep(for: .seconds(1.5))
                    write(to: url)
                    // AIMESSAGE_SNAPSHOT_SIDEBAR=revealed also pictures the auto-hide panel held open (hover itself cannot be driven here).
                    if env["AIMESSAGE_SNAPSHOT_SIDEBAR"] == "revealed", AppModel.shared.sidebarAutoHidden {
                        AppModel.shared.sidebarSnapshotReveal = true
                        try? await Task.sleep(for: .seconds(1.5))
                        write(to: url.deletingPathExtension().appendingPathExtension("revealed.png"))
                        AppModel.shared.sidebarSnapshotReveal = false
                        try? await Task.sleep(for: .seconds(1))
                    }
                }
            }
            FileManager.default.createFile(atPath: (dir as NSString).appendingPathComponent("done"), contents: Data())
        }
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
        } else if id == "fixture:questions" {
            page = AnyView(QuestionsPanel().padding(AppSpacing.section).environmentObject(model).frame(width: width, height: height, alignment: .top))
        } else {
            let c = model.workController(for: SnapshotFixture.workID)
            SnapshotFixture.load(into: c)
            let work = WorkView(controller: c).environmentObject(model)
            if id == "fixture:chat:sidebar" {
                // The chat drawer over the request page with the sidebar pinned: the drawer must sit right of it.
                page = AnyView(HStack(spacing: 0) {
                    Rail().environmentObject(model).frame(width: AppLayout.sidebarIdeal)
                    Divider()
                    work.frame(maxWidth: .infinity)
                }.frame(width: width, height: height, alignment: .top))
            } else {
                page = AnyView(work.frame(width: width, height: height, alignment: .top))
            }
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
        try? rep.representation(using: .png, properties: [:])?.write(to: url)
    }
}
