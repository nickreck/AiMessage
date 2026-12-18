import AppKit

/// Saves pictures of the main window, for checking layout without a screen recording permission.
/// Preview builds only, and only when AIMESSAGE_SNAPSHOT_DIR is set: it selects each id in
/// AIMESSAGE_SNAPSHOT_PAGES (comma separated, default the Factory pages), waits for the page to
/// settle, and writes <dir>/<n>-<id>.png of the whole window, title bar included.
/// "sheet:new" opens the New request sheet and pictures it ("sheet:new-options" is the same: the options are always shown).
@MainActor
enum Snapshot {
    static func runIfAsked() {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["AIMESSAGE_SNAPSHOT_DIR"], !dir.isEmpty,
              (Bundle.main.bundleURL.lastPathComponent).contains("Preview") else { return }
        let pages = (env["AIMESSAGE_SNAPSHOT_PAGES"] ?? "p:home,p:needs,p:projects,p:history")
            .split(separator: ",").map { String($0).trimmingCharacters(in: .whitespaces) }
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
                } else if id == "fixture:request" {
                    let c = AppModel.shared.workController(for: SnapshotFixture.workID)
                    SnapshotFixture.load(into: c)
                    AppModel.shared.openWork(SnapshotFixture.workID)
                    try? await Task.sleep(for: .seconds(1.5))
                    write(to: url)
                } else {
                    AppModel.shared.openItem(id)
                    try? await Task.sleep(for: .seconds(1.5))
                    write(to: url)
                }
            }
            FileManager.default.createFile(atPath: (dir as NSString).appendingPathComponent("done"), contents: Data())
        }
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
