import AgentKit
import AppKit

/// GUI editors open through NSWorkspace; terminal editors run in a helper PTY.
enum Editors {
    struct GUI {
        let kind: String
        let title: String
        let bundleID: String
        let appName: String
    }

    static let gui: [GUI] = [
        GUI(kind: "code", title: "Visual Studio Code", bundleID: "com.microsoft.VSCode", appName: "Visual Studio Code"),
        GUI(kind: "cursor", title: "Cursor", bundleID: "com.todesktop.230313mzl4w4u92", appName: "Cursor"),
        GUI(kind: "zed", title: "Zed", bundleID: "dev.zed.Zed", appName: "Zed"),
    ]

    static let terminal: [(kind: String, title: String)] = [("nvim", "Neovim"), ("vim", "Vim")]
    static let defaultsKey = "editor"

    static func isGUI(_ kind: String) -> Bool { gui.contains { $0.kind == kind } }

    static func appURL(_ editor: GUI) -> URL? {
        NSWorkspace.shared.urlForApplication(withBundleIdentifier: editor.bundleID)
    }

    /// The saved choice, with "auto" resolved to the first installed GUI editor, else nvim.
    static func preferred() -> String {
        let saved = UserDefaults.standard.string(forKey: defaultsKey) ?? "auto"
        if saved != "auto" { return saved }
        return gui.first { appURL($0) != nil }?.kind ?? "nvim"
    }

    @MainActor
    static func openGUI(_ kind: String, folder: String) async throws {
        guard let editor = gui.first(where: { $0.kind == kind }) else { return }
        let url = URL(fileURLWithPath: folder)
        if let app = appURL(editor) {
            let config = NSWorkspace.OpenConfiguration()
            config.activates = true
            _ = try await NSWorkspace.shared.open([url], withApplicationAt: app, configuration: config)
            return
        }
        // Not found by bundle id: let `open -a` look it up by name.
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: "/usr/bin/open")
        proc.arguments = ["-a", editor.appName, folder]
        proc.standardError = Pipe()
        // Wait for `open` off the main actor so the UI never freezes.
        let status: Int32 = try await withCheckedThrowingContinuation { cont in
            proc.terminationHandler = { cont.resume(returning: $0.terminationStatus) }
            do { try proc.run() } catch { proc.terminationHandler = nil; cont.resume(throwing: error) }
        }
        if status != 0 {
            throw DaemonError.connect("\(editor.title) is not installed")
        }
    }
}
