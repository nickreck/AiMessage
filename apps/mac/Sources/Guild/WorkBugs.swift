import AgentKit
import SwiftUI

// MARK: - Actions

extension AppModel {
    /// Files a bug in a commission. Returns why it failed, or nil. The daemon answers at once; triage finishes later and
    /// arrives as a `bugs` event.
    func fileBug(workID: String, body: JSON) async -> String? {
        await bugCall(workID) { _ = try await self.postJSON(BugRequests.list(work: workID), body) }
    }

    /// Starts a fix for a bug as an errand or a commission. A budget warning comes back so the caller can confirm it.
    /// `workID` is the commission the bug belongs to, empty for a bug that is linked to an errand or to nothing.
    func startBug(_ bug: BugItem, workID: String, as kind: BugFixKind, model: String, confirmBudget: Bool = false) async -> MendOutcome {
        do {
            let row = try await postJSON(BugRequests.start(bug.id), BugRequests.start(as: kind, model: model, confirmBudget: confirmBudget))
            await reloadSessions()
            await reloadWorks()
            if !workID.isEmpty { workController(for: workID).receiveBugs() }
            return .started(row.str("id"))
        } catch {
            let e = error as? DaemonError
            if e?.status == 409, let warning = e?.payload.str("budget_warning"), !warning.isEmpty, !confirmBudget {
                return .budgetWarning(warning)
            }
            return .failed(errorText(error))
        }
    }

    /// Changes a bug's fields (title, severity, category, impact, area) or ends it (won't fix, duplicate). Returns why it
    /// failed, or nil.
    func changeBug(_ bug: BugItem, workID: String, body: JSON) async -> String? {
        await bugCall(workID) { _ = try await self.patchJSON(BugRequests.patch(bug.id), body) }
    }

    func reopenBug(_ bug: BugItem, workID: String) async -> String? {
        await bugCall(workID) { _ = try await self.postJSON(BugRequests.reopen(bug.id)) }
    }

    /// Says a bug's fix is deployed, for a bug waiting for its deploy. Returns why it failed, or nil.
    func markBugDeployed(_ bug: BugItem, workID: String) async -> String? {
        await bugCall(workID) { _ = try await self.postJSON(BugRequests.deployed(bug.id)) }
    }

    private func bugCall(_ workID: String, _ call: () async throws -> Void) async -> String? {
        defer { if !workID.isEmpty { workController(for: workID).receiveBugs() } }
        do {
            try await call()
            return nil
        } catch {
            return errorText(error)
        }
    }
}

// MARK: - Section

/// The commission's Bugs section, closed until asked for: what was found after delivery, with a way to attach one
/// and to start its fix. The bugs and the model list are read only while it is open.
struct WorkBugsSection: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    @StateObject private var catalog = ModelCatalog()
    @State private var modelID = ""
    @State private var open = SnapshotFixture.openAll
    @State private var attaching = SnapshotFixture.openAll

    private var bugs: BugList { controller.bugs }

    var body: some View {
        DisclosureGroup(isExpanded: $open) {
            VStack(alignment: .leading, spacing: AppSpacing.section) {
                OverviewCard {
                    VStack(alignment: .leading, spacing: AppSpacing.lg) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(bugs.isEmpty ? "No bug has been attached to this commission." : bugs.summary)
                                .font(AppFont.body).foregroundStyle(.secondary)
                            Spacer()
                            Button(attaching ? "Cancel" : "Attach bug") { attaching.toggle() }
                                .help("Record a bug found in this commission's work")
                        }
                        ErrorLine(text: controller.bugsError)
                        ErrorLine(text: catalog.error)
                    }
                    .padding(AppSpacing.xl)
                }
                if attaching { AttachBugForm(controller: controller) { attaching = false } }
                ForEach(bugs.bugs) { bug in
                    BugCard(bug: bug, all: bugs, modelID: $modelID, models: catalog.models) { controller.receiveBugs() }
                }
            }
            .padding(.top, AppSpacing.sm)
        } label: {
            HStack(spacing: AppSpacing.sm) {
                Text("Bugs").font(AppFont.section)
                if !bugs.isEmpty { Text("\(bugs.bugs.count)").font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit() }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onChange(of: open) { _, now in controller.bugsOpen = now }
        .onAppear { controller.bugsOpen = open }
        .onDisappear { controller.bugsOpen = false }
        .task(id: open) { if open { await catalog.load(from: model) } }
    }
}

// MARK: - Attach

/// Records a bug: described in words, or an issue of the project's GitHub repository by its number.
private struct AttachBugForm: View {
    private enum Source: String, CaseIterable, Identifiable {
        case words = "Describe it", issue = "From a GitHub issue"
        var id: String { rawValue }
    }

    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let done: () -> Void
    @State private var source = Source.words
    @State private var text = ""
    @State private var issue = ""
    @State private var busy = false
    @State private var error = ""

    private var request: JSON? { source == .words ? BugRequests.file(description: text) : BugRequests.file(issue: issue) }

    var body: some View {
        WorkSection(title: "Attach a bug") {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                Picker("Source", selection: $source) {
                    ForEach(Source.allCases) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                .accessibilityLabel("Where the bug comes from")
                if source == .words {
                    TextField("What went wrong, and where you saw it", text: $text, axis: .vertical)
                        .lineLimit(3...8).textFieldStyle(.roundedBorder)
                } else {
                    TextField("Issue number, such as 42", text: $issue).textFieldStyle(.roundedBorder).frame(maxWidth: 240)
                    Text("The issue is read from the project's GitHub repository. Guild never changes or closes it.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                Text("An assistant then names the bug, rates how serious it is and suggests how to fix it.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
                ErrorLine(text: error)
                HStack {
                    if busy { ProgressView().controlSize(.small) }
                    Spacer()
                    Button("Attach") { attach() }.buttonStyle(.borderedProminent).disabled(busy || request == nil)
                }
            }
            .padding(AppSpacing.xl)
        }
    }

    private func attach() {
        guard let body = request else { return }
        busy = true
        error = ""
        Task {
            let failure = await model.fileBug(workID: controller.workID, body: body)
            busy = false
            if let failure { error = failure } else { done() }
        }
    }
}

// MARK: - One bug

/// One bug with what the owner may do with it. It works inside a commission and in the all-bugs sheet alike: `all` is
/// the list the bug sits in (for "Duplicate of…") and `refresh` reloads that list after a change.
struct BugCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let bug: BugItem
    let all: BugList
    @Binding var modelID: String
    let models: [JSON]
    let refresh: () -> Void
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""
    @State private var budgetKind = BugFixKind.errand
    /// The area as typed, until it is saved.
    @State private var areaText = ""

    private var work: String { bug.workID }

    var body: some View {
        OverviewCard {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                header
                meta
                classification
                link
                if !bug.description.isEmpty {
                    Text(bug.description).font(AppFont.body).foregroundStyle(.secondary).lineLimit(6).textSelection(.enabled)
                }
                triage
                fix
                deploy
                if bug.canStart { start }
                actions
                ErrorLine(text: error)
            }
            .padding(AppSpacing.xl)
        }
        .accessibilityElement(children: .contain)
        .sheet(isPresented: Binding(get: { !budgetWarning.isEmpty }, set: { if !$0 { budgetWarning = "" } })) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { budgetWarning = ""; begin(budgetKind, confirmBudget: true) },
                          onCancel: { budgetWarning = "" })
        }
    }

    // MARK: Parts

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(bug.displayTitle).font(AppFont.label).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            TonePill(text: bug.statusText, tone: Self.tone(bug.status))
            severityMenu
        }
    }

    private var severityMenu: some View {
        Menu {
            ForEach(BugSeverity.allCases) { s in
                Button { change(BugRequests.severity(s)) } label: {
                    if s == bug.severity { Label(s.label, systemImage: "checkmark") } else { Text(s.label) }
                }
                .help(s.meaning)
            }
        } label: {
            Text(bug.severityText).foregroundStyle(theme.tone(Self.tone(bug.severity)))
        }
        .menuStyle(.button).controlSize(.small).fixedSize()
        .disabled(!bug.canChangeFields || busy)
        .help(bug.severity.map { "\($0.meaning) \(bug.severityNote). Click to change it." } ?? "Click to rate how serious it is")
        .accessibilityLabel("Severity: \(bug.severityText)")
    }

    private var meta: some View {
        HStack(spacing: AppSpacing.sm) {
            if let n = bug.issueNumber, let url = URL(string: bug.issueURL) {
                Link("GitHub issue #\(n)", destination: url).help("Open the issue on GitHub")
            } else {
                Text(bug.sourceText)
            }
            Text("·")
            Text("Found " + BusinessFormat.day(bug.foundAt))
            if !bug.reopenText.isEmpty { Text("·"); Text(bug.reopenText).foregroundStyle(theme.tone(.wait)) }
            if !bug.severityNote.isEmpty { Text("·"); Text(bug.severityNote) }
        }
        .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
    }

    /// What kind of bug it is, who it hits and where it is. The menus change them; the area is typed.
    private var classification: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.lg) {
                ChoiceMenu(name: "Kind of bug", title: bug.categoryText, current: bug.category, suggested: bug.suggestedCategory,
                           disabled: !bug.canChangeFields || busy) { change(BugRequests.category($0)) }
                ChoiceMenu(name: "Who it hits", title: bug.impactText, current: bug.impact, suggested: bug.suggestedImpact,
                           disabled: !bug.canChangeFields || busy) { change(BugRequests.impact($0)) }
                areaField
            }
            if !bug.classificationNote.isEmpty {
                Text(bug.classificationNote).font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    /// Where the bug is, typed in a few words: saved on Return or with Save, and kept as the daemon cleans it.
    private var areaField: some View {
        HStack(spacing: AppSpacing.sm) {
            TextField("Where it is, such as Mac app: settings", text: $areaText)
                .textFieldStyle(.roundedBorder).frame(maxWidth: 260)
                .onSubmit { saveArea() }
                .disabled(!bug.canChangeFields || busy)
                .help("Where in the product it is. Up to \(BugArea.maxLength) characters.")
                .accessibilityLabel("Area: \(bug.areaText)")
            if areaText != bug.area {
                Button("Save") { saveArea() }.buttonStyle(.bordered).controlSize(.small)
                    .disabled(!BugArea.isValid(areaText) || busy)
            }
        }
        .onAppear { areaText = bug.area }
        .onChange(of: bug.area) { _, new in areaText = new }
    }

    /// Where the assistant found the bug came from: "Looking for where it came from…" while it reads, then its reason.
    @ViewBuilder private var link: some View {
        if bug.isLinking {
            HStack(spacing: AppSpacing.sm) {
                ProgressView().controlSize(.small)
                Text(bug.linkText).font(AppFont.meta).foregroundStyle(.secondary)
            }
        } else if !bug.linkText.isEmpty {
            Label(bug.linkText, systemImage: bug.linkState == "linked" ? "link" : "link.badge.plus")
                .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    /// "Sorting…" while the cheap model reads it; the suggestion once it has.
    @ViewBuilder private var triage: some View {
        if bug.isSorting {
            HStack(spacing: AppSpacing.sm) {
                ProgressView().controlSize(.small)
                Text("Sorting…").font(AppFont.meta).foregroundStyle(.secondary)
            }
        } else if let s = bug.suggestion {
            Label(s.line, systemImage: "lightbulb")
                .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    @ViewBuilder private var fix: some View {
        if let fix = bug.fix {
            HStack(spacing: AppSpacing.md) {
                Image(systemName: "wrench.and.screwdriver").foregroundStyle(.secondary)
                Text(bug.fixText).font(AppFont.body)
                switch fix {
                case .errand(let id):
                    if model.session(id) != nil { Button("Open errand") { model.openSession(id) }.buttonStyle(.borderless) }
                case .commission(let id):
                    Button("Open commission") { model.openWork(id) }.buttonStyle(.borderless)
                }
                if bug.status != .awaitingDeploy, let n = bug.fixPRNumber, let url = URL(string: bug.fixPRURL) {
                    Link("Pull request #\(n)", destination: url).font(AppFont.meta)
                }
            }
        }
        if bug.status == .duplicate, let original = all.bugs.first(where: { $0.id == bug.duplicateOf }) {
            Label("Duplicate of \(original.displayTitle)", systemImage: "doc.on.doc").font(AppFont.body).foregroundStyle(.secondary)
        }
    }

    /// A deployment bug's fix is merged but not yet live: the fix's pull request, the last deploy run and its failures,
    /// and the owner's way to count it fixed by hand.
    @ViewBuilder private var deploy: some View {
        if bug.canMarkDeployed {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                Label("The change is merged. The bug counts as fixed once it is live.", systemImage: "shippingbox")
                    .font(AppFont.body).foregroundStyle(.secondary)
                HStack(spacing: AppSpacing.lg) {
                    if let n = bug.fixPRNumber, let url = URL(string: bug.fixPRURL) {
                        Link("Pull request #\(n)", destination: url).font(AppFont.meta)
                    }
                    if let url = URL(string: bug.deployRunURL), !bug.deployRunURL.isEmpty {
                        Link("Last deploy", destination: url).font(AppFont.meta)
                    }
                    if !bug.deployFailureText.isEmpty {
                        Text(bug.deployFailureText).font(AppFont.meta).foregroundStyle(theme.tone(.bad))
                    }
                    Spacer(minLength: 0)
                    Button("Mark deployed") { markDeployed() }
                        .buttonStyle(.bordered).disabled(busy)
                        .help("Count the fix as live now, without waiting for the deploy to finish.")
                }
            }
        }
    }

    /// The two ways to fix it; the suggested one is the main button, the other flips it. Without a suggestion neither is.
    private var start: some View {
        let suggested = bug.suggestion?.kind
        return HStack(spacing: AppSpacing.md) {
            ForEach(BugFixKind.allCases) { kind in
                Button(kind.startLabel) { begin(kind) }
                    .modifier(MainWhen(main: suggested == kind))
                    .disabled(busy)
                    .accessibilityLabel(suggested == kind ? "\(kind.startLabel), suggested" : kind.startLabel)
                    .help(kind == .errand ? "One agent fixes it straight away" : "A new commission with its own plan and pieces")
            }
            Text("Model").font(AppFont.meta).foregroundStyle(.secondary)
            ModelMenu(modelID: $modelID, models: models, purpose: "fixing the bug")
            if busy { ProgressView().controlSize(.small) }
        }
    }

    private var actions: some View {
        HStack(spacing: AppSpacing.lg) {
            if bug.canClose {
                Button("Won't fix") { change(BugRequests.wontFix) }.buttonStyle(.borderless).disabled(busy)
                    .help("Close it without fixing")
                let others = all.duplicateCandidates(of: bug)
                Menu("Duplicate of…") {
                    ForEach(others) { other in
                        Button(other.displayTitle) { change(BugRequests.duplicate(of: other.id)) }
                    }
                }
                .menuStyle(.borderlessButton).fixedSize().disabled(others.isEmpty || busy)
                .help(others.isEmpty ? "There is no other bug to point at" : "Close it as the same problem as another bug")
            }
            if bug.canReopen {
                Button("Reopen") { reopen() }.buttonStyle(.borderless).disabled(busy)
                    .help("The problem is back, or it was closed by mistake")
            }
        }
    }

    // MARK: Actions

    private func begin(_ kind: BugFixKind, confirmBudget: Bool = false) {
        busy = true
        error = ""
        budgetKind = kind
        Task {
            switch await model.startBug(bug, workID: work, as: kind, model: modelID, confirmBudget: confirmBudget) {
            case .started: refresh(); model.toast = kind == .errand ? "Fixing the bug. The errand is in the work list." : "Fixing the bug. The new commission is in the work list."
            case .budgetWarning(let text): budgetWarning = text
            case .failed(let text): error = text
            }
            busy = false
        }
    }

    private func change(_ body: JSON) {
        run { await model.changeBug(bug, workID: work, body: body) }
    }

    private func saveArea() {
        guard let body = BugRequests.area(areaText) else {
            error = BugArea.clean(areaText).isEmpty ? "" : "An area can be at most \(BugArea.maxLength) characters."
            return
        }
        change(body)
    }

    private func markDeployed() {
        run { await model.markBugDeployed(bug, workID: work) }
    }

    private func reopen() {
        run { await model.reopenBug(bug, workID: work) }
    }

    private func run(_ call: @escaping () async -> String?) {
        busy = true
        error = ""
        Task {
            error = await call() ?? ""
            busy = false
            refresh()
        }
    }

    // MARK: Tones

    static func tone(_ status: BugStatus) -> Tone {
        switch status {
        case .open, .fixing, .awaitingDeploy: return .wait
        case .fixed: return .good
        case .wontFix, .duplicate: return .quiet
        }
    }

    static func tone(_ severity: BugSeverity?) -> Tone {
        switch severity {
        case .high, .critical: return .bad
        case .medium: return .wait
        case .low, nil: return .quiet
        }
    }
}

/// A menu that sets one short-list value of a bug. The one set is ticked and the one the assistant suggested is marked.
private struct ChoiceMenu<Choice: BugChoice>: View {
    let name: String
    let title: String
    let current: Choice?
    let suggested: Choice?
    let disabled: Bool
    let pick: (Choice) -> Void

    var body: some View {
        Menu {
            ForEach(Array(Choice.allCases)) { choice in
                Button { pick(choice) } label: {
                    let text = choice == suggested ? "\(choice.label) (suggested)" : choice.label
                    if choice == current { Label(text, systemImage: "checkmark") } else { Text(text) }
                }
                .help(choice.meaning)
            }
        } label: {
            Text("\(name): \(title)")
        }
        .menuStyle(.button).controlSize(.small).fixedSize()
        .disabled(disabled)
        .help("Click to change it")
        .accessibilityLabel("\(name): \(title)")
    }
}

/// The main button of a row when it is the suggested one, an ordinary one otherwise.
private struct MainWhen: ViewModifier {
    let main: Bool
    func body(content: Content) -> some View {
        if main { content.buttonStyle(.borderedProminent) } else { content.buttonStyle(.bordered) }
    }
}
