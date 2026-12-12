import AppKit
import SwiftUI

@main
struct AgentctlApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var model = AppModel.shared

    var body: some Scene {
        WindowGroup("Agentctl", id: "main") {
            RootView()
                .environmentObject(model)
                .frame(minWidth: 960, minHeight: 640)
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
            Button("New Session…") { model.present(.newSession(background: false, compare: false)) }.shortcut("new", in: km)
            Button("New Session in Background…") { model.present(.newSession(background: true, compare: false)) }
                .shortcut("new_background", in: km)
            Button("Compare Claude and Grok…") { model.present(.newSession(background: false, compare: true)) }
                .shortcut("compare", in: km)
        }
        CommandGroup(after: .sidebar) {
            Button("Command Palette") { model.present(.palette) }.shortcut("palette", in: km)
            Button("Back to List") { model.back() }.shortcut("back", in: km).disabled(model.open == nil)
            Button("Next Session") { model.cycleOpen(1) }.shortcut("next", in: km)
            Button("Previous Session") { model.cycleOpen(-1) }.shortcut("prev", in: km)
            Button(model.splitCompare ? "Show Compare Sessions One at a Time" : "Show Compare Sessions Side by Side") {
                model.splitCompare.toggle()
            }
            .disabled(model.comparePair.count != 2)
            Button("Refresh") { Task { await model.reload() } }
            Divider()
        }
        CommandMenu("Session") {
            Button("Open") { if let id = current?.id { model.openSession(id) } }.disabled(current == nil)
            Button("Ship…") { if let id = current?.id { model.present(.ship(id)) } }
                .shortcut("ship", in: km).disabled(current == nil)
            Button("Change Model…") { if let id = current?.id { model.present(.changeModel(id)) } }
                .shortcut("model", in: km).disabled(current == nil)
            Button("Rename…") { if let id = current?.id { model.present(.rename(id)) } }.disabled(current == nil)
            Button("Show Changes") { if let id = current?.id { model.present(.diff(id)) } }.disabled(current == nil)
            Button("Retry") { if let id = current?.id { model.retry(id) } }.disabled(current == nil)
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
        CommandMenu("Go") {
            Button("History") { model.present(.history) }.shortcut("history", in: km)
            Button("Analytics") { model.present(.analytics) }.shortcut("analytics", in: km)
            Button("Memory") { model.present(.memory) }.shortcut("memory", in: km)
            Button("To-dos") { model.present(.todos) }.shortcut("todos", in: km)
            Button("Doctor") { model.present(.doctor) }.shortcut("doctor", in: km)
        }
        CommandGroup(replacing: .help) {
            Button("Keyboard Shortcuts") { model.present(.help) }.shortcut("help", in: km)
            Button("Report an Issue…") { model.present(.issue) }
            Button("Check for Updates…") { Task { await model.checkUpdate(userInitiated: true) } }
            Divider()
            Button("Quit Daemon and App") { NSApp.terminate(nil) }
        }
    }
}
