import AppKit

/// Saves pictures of the main window, for checking layout without a screen recording permission.
/// Preview builds only, and only when AIMESSAGE_SNAPSHOT_DIR is set: it selects each id in
/// AIMESSAGE_SNAPSHOT_PAGES (comma separated, default the Factory pages), waits for the page to
/// settle, and writes <dir>/<n>-<id>.png of the whole window, title bar included.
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
                AppModel.shared.openItem(id)
                try? await Task.sleep(for: .seconds(1.5))
                let name = id.replacingOccurrences(of: ":", with: "-")
                write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(i + 1)-\(name).png"))
            }
            FileManager.default.createFile(atPath: (dir as NSString).appendingPathComponent("done"), contents: Data())
        }
    }

    private static func write(to url: URL) {
        guard let window = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil }),
              let frame = window.contentView?.superview ?? window.contentView,
              let rep = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else { return }
        frame.cacheDisplay(in: frame.bounds, to: rep)
        try? rep.representation(using: .png, properties: [:])?.write(to: url)
    }
}
