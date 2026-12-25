import AgentKit
import AppKit
import SwiftUI

/// Request actions for the sidebar row's context menu and the request page's overflow menu.
struct WorkMenu: View {
    @EnvironmentObject var model: AppModel
    let work: WorkItem

    var body: some View {
        Button("Open") { model.openWork(work.id) }
        if !work.isReadOnly {
            Button(WorkMenuText.pauseTitle(paused: work.paused)) { model.pauseOrResume(work) }
                .help(WorkMenuText.resumeHelp)
            Button("Budget…") { askCostCap(work) }
        }
        agents
        Button("Commission settings…") { model.present(.workSettings(work.id)) }
            .help("How involved you want to be, and the work this commission is related to")
        if !work.isReadOnly {
            Divider()
            Button("Cancel Commission…") {
                if confirmAction("Cancel \u{201C}\(work.title)\u{201D}?", "The master stops and its scratch copy is removed. The activity and plan stay readable.", "Cancel Commission") {
                    Task { await model.cancelWork(work.id) }
                }
            }
        }
        Button("Close", role: .destructive) {
            if confirmAction("Close \u{201C}\(work.title)\u{201D}?", "It leaves the sidebar and its agents are closed.", "Close") {
                if model.open?.workID == work.id { model.open = nil }
                Task { await model.closeWork(work.id) }
            }
        }
    }

    /// The agents behind the request: open one (its chat or terminal), or restart one.
    @ViewBuilder
    private var agents: some View {
        let pair = model.workPair(for: work.id)
        Menu("Open session") {
            if !work.managerSession.isEmpty {
                Button("Master chat") { model.openSession(work.managerSession) }
            }
            if !work.workerSession.isEmpty {
                Button("Builder chat") { model.openSession(work.workerSession) }
            }
            Button("Master and builder side by side") { model.openWorkSideBySide(work.id) }
                .disabled(pair == nil)
        }
        if !work.isReadOnly {
            Menu("Restart an agent") {
                ForEach(WorkMenuText.restartRoles(workerSession: work.workerSession), id: \.self) { role in
                    Button(WorkMenuText.restartTitle(role) + "…") {
                        if confirmAction("\(WorkMenuText.restartTitle(role)) for \u{201C}\(work.title)\u{201D}?",
                                         "It starts again on a fresh conversation built from the plan and the activity. What it was doing is not carried over.",
                                         WorkMenuText.restartTitle(role)) {
                            Task { await model.restartWork(work.id, role: role) }
                        }
                    }
                }
            }
        }
    }

    private func askCostCap(_ work: WorkItem) { BudgetPrompt.ask(model, work) }
}

/// A small field for a request's own budget in dollars. 0 removes it, so the Settings default applies.
@MainActor
enum BudgetPrompt {
    static func ask(_ model: AppModel, _ work: WorkItem) {
        let current = model.workController(for: work.id).detail
        let initial = current?.capUSD.map { WorkCostCap.raiseText($0) } ?? ""
        let message = (current?.costCapLine.map { "Now: \($0). " } ?? "No budget is set. ")
            + "Dollars at list price for everything this commission spends. 0 removes this commission's own budget, so the Settings default applies."
        guard let text = promptText("Budget for \u{201C}\(work.title)\u{201D}", message, "Set Budget", initial: initial, placeholder: "Dollars, for example 5") else { return }
        guard let usd = WorkCostCap.parseCap(text), !text.trimmingCharacters(in: .whitespaces).isEmpty else {
            model.toast = "Use a number of dollars, 0 or more."
            return
        }
        Task { await model.setWorkCap(work.id, usd: usd) }
    }
}

/// A modal with one text field; nil when cancelled.
@MainActor
func promptText(_ title: String, _ message: String, _ button: String, initial: String = "", placeholder: String = "") -> String? {
    let alert = NSAlert()
    alert.messageText = title
    alert.informativeText = message
    alert.addButton(withTitle: button)
    alert.addButton(withTitle: "Not Now")
    let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 220, height: 24))
    field.stringValue = initial
    field.placeholderString = placeholder
    alert.accessoryView = field
    alert.window.initialFirstResponder = field
    return alert.runModal() == .alertFirstButtonReturn ? field.stringValue : nil
}

/// A modal yes or no for an action that ends something.
@MainActor
func confirmAction(_ title: String, _ message: String, _ button: String) -> Bool {
    let alert = NSAlert()
    alert.messageText = title
    alert.informativeText = message
    alert.addButton(withTitle: button)
    alert.addButton(withTitle: "Not Now")
    return alert.runModal() == .alertFirstButtonReturn
}

/// Session actions shared by the row context menu and the detail pane's overflow menu.
/// Each action selects its session first so menu commands that act on the selection agree.
struct SessionMenu: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    private func act(_ work: @escaping () -> Void) -> () -> Void {
        { model.selectedID = session.id; work() }
    }

    var body: some View {
        Button("Open", action: act { model.openSession(session.id) })
        if let work = model.work(of: session) {
            Button("Open Work", action: { model.openWork(work.id) })
        }
        if model.isCompare(session.id) {
            Button("Open Side by Side", action: act { model.openSideBySide(session.id) })
        }
        Button(session.pinned ? "Unpin" : "Pin to Top", action: act { model.setPinned(session.id, !session.pinned) })
        Button("Rename…", action: act { model.present(.rename(session.id)) })
        if session.canChangeModel {
            Button("Change Model…", action: act { model.present(.changeModel(session.id)) })
        }
        if session.can("retry") || session.exited {
            Button("Retry", action: act { model.retry(session.id) })
        }
        Divider()
        Button("Show Changes", action: act { model.present(.diff(session.id)) })
        Button("Ship…", action: act { model.present(.ship(session.id)) })
        if !session.prURL.isEmpty, let url = URL(string: session.prURL) {
            Button("Open Pull Request", action: act { NSWorkspace.shared.open(url) })
        }
        Divider()
        Button("Open Editor", action: act { model.openHelper(kind: "editor", title: "Editor · \(session.name)", session: session) })
        Button("Open Lazygit", action: act { model.openHelper(kind: "lazygit", title: "lazygit · \(session.name)", session: session) })
        Button("Show in Finder", action: act { model.revealInFinder(session) }).disabled(session.workdir.isEmpty)
        Divider()
        Button("Close", action: act { model.close(session.id) })
        Button("Remove", role: .destructive, action: act { model.remove(session.id) })
    }
}
