import AgentKit
import AppKit
import SwiftUI
import UserNotifications

/// Entry point. `AiMessage --post-notification <title> <body>` posts one notification under the
/// app's own identity (so it carries the app icon) and exits; the daemon uses it when no window is open.
@main
enum Launcher {
    static func main() {
        let args = CommandLine.arguments
        if args.count == 4, args[1] == "--post-notification" {
            exit(postNotification(title: args[2], body: args[3]))
        }
        AiMessageApp.main()
    }

    private static func postNotification(title: String, body: String) -> Int32 {
        guard Bundle.main.bundleIdentifier != nil else { return 2 }
        let center = UNUserNotificationCenter.current()
        let done = DispatchSemaphore(value: 0)
        var status: Int32 = 1
        center.requestAuthorization(options: [.alert, .sound]) { granted, _ in
            guard granted else { status = 3; done.signal(); return }
            let content = UNMutableNotificationContent()
            content.title = title
            content.body = body
            content.sound = .default
            center.add(UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil)) { error in
                status = error == nil ? 0 : 1
                done.signal()
            }
        }
        _ = done.wait(timeout: .now() + 10)
        return status
    }
}

struct AiMessageApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var model = AppModel.shared

    var body: some Scene {
        WindowGroup("AiMessage", id: "main") {
            RootView()
                .environmentObject(model)
                .frame(minWidth: AppLayout.windowMin, minHeight: 520)
        }
        // A new window opens at a size that suits the display: most of a laptop screen, a generous window on a big monitor.
        .defaultWindowPlacement { _, context in
            let area = context.defaultDisplay.visibleRect
            let size = CGSize(width: min(max(area.width * 0.8, AppLayout.windowMin), 2000),
                              height: min(max(area.height * 0.85, 520), 1400))
            return WindowPlacement(size: size)
        }
        .commands { AppCommands(model: model) }

        Settings {
            SettingsView().environmentObject(model)
        }
    }
}

struct AppCommands: Commands {
    @ObservedObject var model: AppModel

    var body: some Commands {
        let km = model.keymap
        let current = model.selected
        CommandGroup(replacing: .newItem) {
            if model.developerView {
                Button("New Session…") { model.present(.newSession(background: false, compare: false)) }.shortcut("new", in: km)
                Button("New Session in Background…") { model.present(.newSession(background: true, compare: false)) }
                    .shortcut("new_background", in: km)
                Button("Quick Task…") { model.openQuick() }.shortcut("quick", in: km)
                Button("Compare Claude and Grok…") { model.present(.newSession(background: false, compare: true)) }
                    .shortcut("compare", in: km)
            } else {
                Button("New Job…") { model.newRequest() }.shortcut("new", in: km)
                Button("New Task…") { model.newTask() }
            }
        }
        CommandGroup(before: .toolbar) {
            Button(model.developerView ? "Sessions Page" : "Jobs Page") { model.showPage() }.shortcut("sidebar", in: km)
            Menu("Navigation") {
                ForEach(NavStyle.allCases, id: \.self) { style in
                    Button { model.setNavStyle(style) } label: {
                        if model.navStyle == style { Label(style.title, systemImage: "checkmark") } else { Text(style.title) }
                    }
                }
            }
            // Menu commands, not keymap entries: the keymap is shared with the CLI.
            Button("Zoom In") { model.zoomIn() }.keyboardShortcut("+", modifiers: .command).disabled(!Zoom.canZoomIn(model.zoom))
            Button("Zoom Out") { model.zoomOut() }.keyboardShortcut("-", modifiers: .command).disabled(!Zoom.canZoomOut(model.zoom))
            Button("Actual Size") { model.resetZoom() }.keyboardShortcut("0", modifiers: .command).disabled(model.zoom == Zoom.standard)
            Divider()
            Button("Command Palette") { model.present(.palette) }.shortcut("palette", in: km)
            // A menu command, not a keymap entry: the keymap is shared with the CLI. Pressing it again closes the switcher.
            Button("Quick Switcher") { if case .switcher = model.sheet { model.sheet = nil } else { model.present(.switcher) } }
                .keyboardShortcut("p", modifiers: .command)
            Button(model.viewMode.other == .developer ? "Switch to Developer View" : "Switch to Factory View") { model.toggleViewMode() }
                .shortcut("developer", in: km)
            Divider()
        }
        if !model.developerView {
            CommandGroup(after: .textEditing) {
                Button("Search Jobs") { model.focusSearch = true }.keyboardShortcut("f", modifiers: .command)
            }
            CommandMenu("Go") {
                ForEach(1...9, id: \.self) { n in
                    Button(model.navTitle(row: n) ?? "—") { model.jump(to: n) }
                        .keyboardShortcut(KeyEquivalent(Character("\(n)")), modifiers: .command)
                        .disabled(model.navTitle(row: n) == nil)
                }
                Divider()
                Button("Previous Item") { model.cycleOpen(-1) }.shortcut("prev", in: km)
                Button("Next Item") { model.cycleOpen(1) }.shortcut("next", in: km)
            }
        }
        if model.developerView {
            CommandMenu("Session") {
                Button("Open") { if let id = current?.id { model.openSession(id) } }.disabled(current == nil)
                Button("Ship…") { if let id = current?.id { model.present(.ship(id)) } }
                    .shortcut("ship", in: km).disabled(current == nil)
                Button("Change Model…") { if let id = current?.id { model.present(.changeModel(id)) } }
                    .shortcut("model", in: km).disabled(current?.canChangeModel != true)
                Button("Rename…") { if let id = current?.id { model.present(.rename(id)) } }.disabled(current == nil)
                Button("Show Changes") { if let id = current?.id { model.present(.diff(id)) } }.disabled(current == nil)
                Button("Retry") { if let id = current?.id { model.retry(id) } }.disabled(current == nil)
                Button(model.splitCompare ? "Show Sessions One at a Time" : "Show Sessions Side by Side") {
                    model.splitCompare.toggle()
                }
                .disabled(!model.canSplit)
                Divider()
                Button("Session Overview") { model.toggleOverview() }.shortcut("back", in: km).disabled(model.open == nil && model.selectedID == nil)
                Button("Previous Session") { model.cycleOpen(-1) }.shortcut("prev", in: km)
                Button("Next Session") { model.cycleOpen(1) }.shortcut("next", in: km)
                Divider()
                ForEach(1...9, id: \.self) { n in
                    Button("Session \(n)") { model.jump(to: n) }
                        .keyboardShortcut(KeyEquivalent(Character("\(n)")), modifiers: .command)
                }
                Divider()
                Button("Open Editor") { if let s = current { model.openHelper(kind: "editor", title: "Editor · \(s.name)", session: s) } }
                    .disabled(current == nil)
                Button("Open Lazygit") { if let s = current { model.openHelper(kind: "lazygit", title: "lazygit · \(s.name)", session: s) } }
                    .disabled(current == nil)
                Button("Show in Finder") { if let s = current { model.revealInFinder(s) } }
                    .disabled(current == nil || current?.workdir.isEmpty == true)
                Divider()
                Button("Close") { if let id = current?.id { model.close(id) } }.disabled(current == nil)
                Button("Remove") { if let id = current?.id { model.remove(id) } }.disabled(current == nil)
            }
        }
        CommandMenu("Reports") {
            Button("Analytics") { model.present(.analytics) }.shortcut("analytics", in: km)
            Button("History") { model.present(.history) }.shortcut("history", in: km)
            Button("Memory") { model.present(.memory) }.shortcut("memory", in: km)
            Button("To-dos") { model.present(.todos) }.shortcut("todos", in: km)
            Button("Doctor") { model.present(.doctor) }.shortcut("doctor", in: km)
            Button("Refresh") { Task { await model.reload() } }
        }
        CommandGroup(replacing: .help) {
            Button("Keyboard Shortcuts") { model.present(.help) }.shortcut("help", in: km)
            Button("Set Up Again…") { model.present(.setup) }
            Button("Report an Issue…") { model.present(.issue) }
            Button("Check for Updates…") { Task { await model.checkUpdate(userInitiated: true) } }
        }
    }
}
