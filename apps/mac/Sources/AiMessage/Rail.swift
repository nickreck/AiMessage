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
        if !work.isReadOnly {
            Divider()
            Button("Cancel Request…") {
                if confirmAction("Cancel \u{201C}\(work.title)\u{201D}?", "The planner stops and its scratch copy is removed. The activity and plan stay readable.", "Cancel Request") {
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

    /// The agents behind the request: open one in the developer view (works with the toggle off), or restart one.
    @ViewBuilder
    private var agents: some View {
        let pair = model.workPair(for: work.id)
        Menu("Open in developer view") {
            if !work.managerSession.isEmpty {
                Button("Planner chat") { model.openInDeveloperView(work.managerSession) }
            }
            if !work.workerSession.isEmpty {
                Button("Builder chat") { model.openInDeveloperView(work.workerSession) }
            }
            Button("Planner and builder side by side") { model.openWorkSideBySide(work.id) }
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
            + "Dollars at list price for everything this request spends. 0 removes this request's own budget, so the Settings default applies."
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

/// A closed session in the sidebar: click to reopen it.
struct PastRow: View {
    @EnvironmentObject var model: AppModel
    let session: Session
    var onForget: () -> Void
    @State private var hover = false

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(session.name).lineLimit(1)
            Text(session.subtitle + (session.startedAt.isEmpty ? "" : " · " + String(session.startedAt.prefix(10))))
                .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
        }
        .padding(.vertical, 3).padding(.horizontal, AppSpacing.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
            .fill(hover ? Color.primary.opacity(0.06) : Color.clear))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture { Task { await reopen() } }
        .help("Reopen this session")
        .contextMenu {
            Button("Reopen") { Task { await reopen() } }
            if !session.workdir.isEmpty { Button("Show in Finder") { model.revealInFinder(path: session.workdir) } }
            Divider()
            Button("Forget", role: .destructive) {
                Task { if (try? await model.forget(session.id)) != nil { onForget() } }
            }
        }
    }

    private func reopen() async {
        do {
            try await model.reopen(session.id)
            model.openSession(session.id)
        } catch { model.toast = errorText(error) }
    }
}

struct SessionRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let session: Session
    let isOpen: Bool
    @State private var hover = false

    /// Selection is a light accent tint (as in PickList), so text stays in the normal primary and secondary colours.
    private var secondary: Color { .secondary }
    private var stat: SessionStat? { model.stats[session.id] }

    /// Repo and model: what the session is, without the branch and git noise.
    private var detail: String { [session.repo, session.model].filter { !$0.isEmpty }.joined(separator: " · ") }

    /// CI icon, checks passed of total, and the PR number.
    private func prLine(_ s: SessionStat) -> some View {
        let (symbol, tone) = ciLook(s)
        let color: Color = theme.tone(tone)
        return HStack(spacing: AppSpacing.xs) {
            Image(systemName: symbol).foregroundStyle(color)
            if s.checksTotal > 0 { Text("\(s.checksPassed)/\(s.checksTotal) checks") }
            Text("#\(s.prNumber)")
            if s.prState.uppercased() == "MERGED" { Text("merged") }
        }
        .font(.caption.monospacedDigit())
        .foregroundStyle(secondary)
        .lineLimit(1)
        .help("Pull request #\(s.prNumber): \(s.checksPassed) of \(s.checksTotal) checks passing")
    }

    private func ciLook(_ s: SessionStat) -> (String, Tone) {
        switch s.ci {
        case "passing": return ("checkmark.circle.fill", .good)
        case "failing": return ("xmark.circle.fill", .bad)
        case "pending": return ("clock.fill", .wait)
        default: return ("arrow.triangle.pull", .quiet)
        }
    }

    private func spendLine(_ s: SessionStat) -> some View {
        HStack(spacing: AppSpacing.sm) {
            if let cost = s.costUSD { Text(Fmt.dollars(cost)) }
            if s.tokens > 0 { Text("\(Fmt.tokens(s.tokens)) tokens") }
        }
        .font(.caption.monospacedDigit())
        .foregroundStyle(secondary)
        .lineLimit(1)
        // Cost and tokens keep their width; a long branch name truncates before they do.
        .layoutPriority(1)
    }

    /// Tertiary line, always one row tall: the pull request (or the branch when there is none)
    /// on the left, cost and tokens on the right.
    private var metaLine: some View {
        HStack(spacing: AppSpacing.sm) {
            if let stat, stat.prNumber > 0 {
                prLine(stat)
            } else if !session.branch.isEmpty {
                Text(session.branch)
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            } else {
                Text(" ").font(AppFont.meta)
            }
            Spacer(minLength: 0)
            if let stat, stat.costUSD != nil || stat.tokens > 0 { spendLine(stat) }
        }
    }

    var body: some View {
        HStack(alignment: .top, spacing: AppSpacing.md) {
            StatusDot(status: session.status)
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: AppSpacing.sm) {
                    Text(session.name)
                        .fontWeight(isOpen ? .semibold : .medium)
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                        .help(session.name)
                    if session.isQuick {
                        Image(systemName: "bolt.fill").font(AppFont.note).foregroundStyle(theme.accent)
                            .help("Quick session").accessibilityLabel("Quick session")
                    }
                    if session.pinned {
                        Image(systemName: "pin.fill").font(AppFont.note).foregroundStyle(secondary).help("Pinned")
                    }
                    if model.isCompare(session.id) {
                        HStack(spacing: AppSpacing.hairline) {
                            Image(systemName: "square.split.2x1")
                            Text(session.tool.capitalized)
                        }
                        .font(AppFont.note)
                        .foregroundStyle(secondary)
                        .help("Part of a compare pair")
                    }
                }
                // A blank placeholder keeps every row the same height when a line has no text.
                Text(detail.isEmpty ? " " : detail).font(AppFont.meta).foregroundStyle(secondary).lineLimit(1)
                metaLine
            }
            Spacer(minLength: 0)
            if hover {
                Button {
                    if session.exited { model.remove(session.id) } else { model.close(session.id) }
                } label: {
                    Image(systemName: "xmark").font(.caption.weight(.semibold)).padding(AppSpacing.xs)
                }
                .buttonStyle(IconButtonStyle(tint: secondary))
                .transition(.opacity.combined(with: .scale(scale: 0.8)))
                .help(session.exited ? "Remove this session" : "Close this session")
            }
        }
        .padding(.vertical, 3)
        .padding(.horizontal, AppSpacing.sm)
        .appAnimation(AppMotion.hover, value: hover)
        .onHover { hover = $0 }
    }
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
