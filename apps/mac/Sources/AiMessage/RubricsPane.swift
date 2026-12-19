import AgentKit
import SwiftUI

enum RubricSection: String, CaseIterable, Identifiable {
    case grading = "Grading"
    case review = "Review checks"
    case questions = "Questions to the planner"
    var id: String { rawValue }
}

/// What the Rubrics tab holds: the three rubrics as saved, as drafts being edited, and what the daemon said about the last save.
@MainActor
final class RubricsEditorModel: ObservableObject {
    @Published var config: RubricConfig?
    @Published var grading = GradingDraft()
    @Published var review = ReviewDraft()
    @Published var questions = QuestionDraft()
    /// What the daemon (or the form) found wrong, per section, one line each.
    @Published var problems: [RubricSection: [String]] = [:]
    @Published var saved: RubricSection?
    @Published var busy = false
    @Published var loadError = ""

    private var loaded: RubricConfig?

    func dirty(_ s: RubricSection) -> Bool {
        guard let c = config else { return false }
        switch s {
        case .grading: return grading != c.grading
        case .review: return review != c.review
        case .questions: return questions != c.questions
        }
    }

    func customized(_ s: RubricSection) -> Bool {
        guard let c = config else { return false }
        switch s {
        case .grading: return c.gradingCustomized
        case .review: return c.reviewCustomized
        case .questions: return c.questionsCustomized
        }
    }

    /// The form's own hints for a section, shown before anything is sent.
    func hints(_ s: RubricSection) -> [String] {
        guard let c = config else { return [] }
        switch s {
        case .grading: return grading.problems
        case .review: return review.problems(categories: c.grading.categoryKeys)
        case .questions: return questions.problems(classes: c.decisionClasses)
        }
    }

    func load(_ model: AppModel) async {
        if SnapshotFixture.useFixtures { apply(RubricConfig(SnapshotFixture.routing)); return }
        do {
            apply(RubricConfig(try await model.getJSON("/v1/work/routing")))
            loadError = ""
        } catch {
            loadError = errorText(error)
        }
    }

    private func apply(_ c: RubricConfig) {
        config = c
        grading = c.grading
        review = c.review
        questions = c.questions
    }

    func revert(_ s: RubricSection) {
        guard let c = config else { return }
        switch s {
        case .grading: grading = c.grading
        case .review: review = c.review
        case .questions: questions = c.questions
        }
        problems[s] = nil
    }

    func save(_ model: AppModel, _ s: RubricSection) async {
        problems[s] = nil
        let body: JSON
        switch s {
        case .grading: grading.finalizeIDs(); body = ["grading_rubric": grading.json]
        case .review: review.finalizeIDs(); body = ["review_rubric": review.json]
        case .questions: questions.finalizeIDs(); body = ["question_rubric": questions.json]
        }
        await send(model, s, body)
    }

    func reset(_ model: AppModel, _ s: RubricSection) async {
        let part = [RubricSection.grading: "grading_rubric", .review: "review_rubric", .questions: "question_rubric"][s] ?? "all"
        problems[s] = nil
        await send(model, s, ["reset": [part]])
    }

    private func send(_ model: AppModel, _ s: RubricSection, _ body: sending JSON) async {
        if SnapshotFixture.useFixtures { return }
        busy = true
        defer { busy = false }
        do {
            let reply = try await model.postJSON("/v1/work/routing", body)
            let next = RubricConfig(reply)
            // Only the section that was saved is replaced, so edits in the others are not lost.
            let keep = (grading, review, questions)
            apply(next)
            if s != .grading { grading = keep.0 }
            if s != .review { review = keep.1 }
            if s != .questions { questions = keep.2 }
            saved = s
        } catch {
            problems[s] = RubricConfig.daemonProblems(errorText(error))
        }
    }
}

/// Settings > Rubrics: the yes or no questions that grade a task, the checks a reviewer makes and the questions the planner
/// states when it answers a builder. Each part saves on its own and changes only requests made afterwards.
struct RubricsPane: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var editor = RubricsEditorModel()
    /// nil is "Your rubrics", the written ones; the others are the structured rubrics.
    @State private var tab: RubricSection? = SnapshotFixture.useFixtures ? SnapshotFixture.rubricSection : nil
    private var section: RubricSection { tab ?? .grading }
    @State private var confirmReset = false
    @State private var openCategories: Set<Int> = []

    var body: some View {
        VStack(spacing: 0) {
            Picker("Rubric", selection: $tab) {
                Text("Your rubrics").tag(RubricSection?.none)
                ForEach(RubricSection.allCases) { Text($0.rawValue).tag(Optional($0)) }
            }
            .pickerStyle(.segmented).labelsHidden()
            .padding([.horizontal, .top])
            if tab == nil {
                RubricLibraryView()
            } else if let config = editor.config {
                Form {
                    switch section {
                    case .grading: gradingForm(config)
                    case .review: reviewForm(config)
                    case .questions: questionsForm(config)
                    }
                    problemsSection
                }
                .formStyle(.grouped)
                footer
            } else if editor.loadError.isEmpty {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                VStack(spacing: AppSpacing.xl) {
                    ErrorLine(text: editor.loadError)
                    Button("Try again") { Task { await editor.load(model) } }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .task { await editor.load(model) }
        .confirmationDialog("Go back to the shipped \(section.rawValue.lowercased())?", isPresented: $confirmReset, titleVisibility: .visible) {
            Button("Reset to defaults", role: .destructive) { Task { await editor.reset(model, section) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This replaces everything you changed here. Commissions already running keep the rules they started with.")
        }
    }

    // MARK: Footer, problems

    private var footer: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text("Changes apply to new commissions. Commissions already running keep the rules they started with.")
                .font(AppFont.meta).foregroundStyle(.secondary)
            HStack {
                Button("Reset to defaults…") { confirmReset = true }
                    .disabled(editor.busy || !(editor.customized(section) || editor.dirty(section)))
                Button("Revert unsaved changes") { editor.revert(section) }
                    .disabled(!editor.dirty(section))
                Spacer()
                if editor.saved == section && !editor.dirty(section) && (editor.problems[section] ?? []).isEmpty {
                    Label("Saved", systemImage: "checkmark").foregroundStyle(.green).font(AppFont.body)
                }
                Button("Save") { Task { await editor.save(model, section) } }
                    .keyboardShortcut("s", modifiers: .command)
                    .disabled(!editor.dirty(section) || editor.busy || !editor.hints(section).isEmpty)
            }
        }
        .padding([.horizontal, .bottom])
        .padding(.top, AppSpacing.sm)
    }

    @ViewBuilder
    private var problemsSection: some View {
        let list = (editor.problems[section] ?? []).isEmpty ? editor.hints(section) : (editor.problems[section] ?? [])
        if !list.isEmpty {
            Section {
                ForEach(list, id: \.self) { p in
                    Label(p, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.orange).font(AppFont.body)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
            } header: { Text((editor.problems[section] ?? []).isEmpty ? "Fix before saving" : "Not saved") }
        }
    }

    // MARK: Grading

    /// A text field with its words inside it and running from the left, so a row reads like a sentence.
    private func wordsField(_ prompt: String, _ text: Binding<String>) -> some View {
        TextField("", text: text, prompt: Text(prompt), axis: .vertical)
            .labelsHidden().textFieldStyle(.roundedBorder).multilineTextAlignment(.leading).lineLimit(1...3)
    }

    private func categoryPicker(_ binding: Binding<String>) -> some View {
        Picker("Category", selection: binding) {
            if !binding.wrappedValue.isEmpty && !editor.grading.categoryKeys.contains(binding.wrappedValue) {
                Text(RubricText.category(binding.wrappedValue) + " (gone)").tag(binding.wrappedValue)
            }
            ForEach(editor.grading.categories) { c in Text(c.label.isEmpty ? c.key : c.label).tag(c.key) }
        }
        .labelsHidden().fixedSize()
    }

    private func numberPicker(_ title: String, _ binding: Binding<Int>, _ range: ClosedRange<Int>) -> some View {
        Picker(title, selection: binding) { ForEach(Array(range), id: \.self) { Text("\($0)").tag($0) } }
            .labelsHidden().fixedSize()
    }

    private func arrows(_ up: @escaping () -> Void, _ down: @escaping () -> Void, _ remove: @escaping () -> Void, noun: String) -> some View {
        HStack(spacing: AppSpacing.sm) {
            Button(action: up) { Image(systemName: "chevron.up") }.help("Move \(noun) earlier")
            Button(action: down) { Image(systemName: "chevron.down") }.help("Move \(noun) later")
            Button(action: remove) { Image(systemName: "minus.circle") }.help("Remove \(noun)")
        }
        .buttonStyle(.borderless)
    }

    @ViewBuilder
    private func gradingForm(_ config: RubricConfig) -> some View {
        Section {
            Text("Each errand is graded from 1 to 5. The planner answers yes or no to every fact below. A category scores as high as its highest fact that is yes, and 1 when none is. The grade is the weighted average of the categories.")
                .font(AppFont.body).foregroundStyle(.secondary)
        }
        Section {
            ForEach($editor.grading.categories) { $c in
                DisclosureGroup(isExpanded: Binding(
                    get: { SnapshotFixture.openAll || openCategories.contains(c.uid) },
                    set: { if $0 { openCategories.insert(c.uid) } else { openCategories.remove(c.uid) } })) {
                    categoryBody($c)
                } label: {
                    HStack {
                        Text(c.label.isEmpty ? "Unnamed category" : c.label).font(AppFont.label)
                        Spacer()
                        Text("\(editor.grading.weightShare(c.uid))% · \(c.facts.count) fact\(c.facts.count == 1 ? "" : "s")")
                            .font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary)
                    }
                }
            }
            Button("Add a category") {
                editor.grading.addCategory()
                if let last = editor.grading.categories.last { openCategories.insert(last.uid) }
            }
            .buttonStyle(.borderless)
        } header: { Text("Categories and facts") } footer: {
            Text("A weight says how much a category counts. Weights do not have to add up to anything; the percentage is each one's share.")
        }
        floorsSection
        riskSection
        contextSection
        codeFactsSection
        Section {
            Text("The paths that count as sensitive, and the fact each sets, are in the Routing tab. They pick from the facts here.")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
    }

    private func categoryBody(_ c: Binding<GradingCategoryRow>) -> some View {
        let uid = c.wrappedValue.uid
        return VStack(alignment: .leading, spacing: AppSpacing.md) {
            HStack {
                wordsField("Name", c.label)
                Text("Weight").font(AppFont.meta).foregroundStyle(.secondary)
                TextField("", value: c.weight, format: .number).textFieldStyle(.roundedBorder).frame(width: 60).multilineTextAlignment(.trailing)
                arrows({ editor.grading.moveCategory(uid: uid, by: -1) }, { editor.grading.moveCategory(uid: uid, by: 1) },
                       { editor.grading.removeCategory(uid: uid) }, noun: "this category")
            }
            wordsField("What a high score means (the planner reads this)", c.description)
            Text("Facts").font(AppFont.label)
            ForEach(c.facts) { $f in
                HStack(alignment: .firstTextBaseline) {
                    numberPicker("Level", $f.level, 2...5).help("Level: the score this fact gives when it is yes")
                    wordsField("A yes or no question about the errand", $f.question)
                    arrows({ editor.grading.moveFact(uid: f.uid, by: -1) }, { editor.grading.moveFact(uid: f.uid, by: 1) },
                           { editor.grading.removeFact(uid: f.uid) }, noun: "this fact")
                }
            }
            Button("Add a fact") { editor.grading.addFact(to: uid) }.buttonStyle(.borderless)
        }
        .padding(.vertical, AppSpacing.sm)
    }

    private var floorsSection: some View {
        Section {
            if editor.grading.floors.isEmpty { Text("None.").foregroundStyle(.secondary) }
            ForEach($editor.grading.floors) { $f in
                HStack {
                    Text("At least grade")
                    numberPicker("Grade", $f.grade, 2...5)
                    Text("when")
                    categoryPicker($f.category)
                    Text("is at least")
                    numberPicker("Score", $f.atLeast, 1...5)
                    Spacer(minLength: 0)
                    Button { editor.grading.floors.removeAll { $0.uid == f.uid } } label: { Image(systemName: "minus.circle") }.buttonStyle(.borderless)
                }
            }
            Button("Add a minimum grade") { editor.grading.addFloor() }.buttonStyle(.borderless)
        } header: { Text("Minimum grades") } footer: {
            Text("A high score in one category can lift the grade even when the average is low. The errand gets the highest minimum that applies.")
        }
    }

    private func rules(_ title: String, _ path: WritableKeyPath<GradingDraft, [GradingRuleRow]>, tail: String = "") -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text(title).font(AppFont.label)
            ForEach(editor.grading[keyPath: path]) { r in
                let bind = Binding<GradingRuleRow>(
                    get: { editor.grading[keyPath: path].first { $0.uid == r.uid } ?? r },
                    set: { new in if let i = editor.grading[keyPath: path].firstIndex(where: { $0.uid == r.uid }) { editor.grading[keyPath: path][i] = new } })
                HStack {
                    categoryPicker(bind.category)
                    Text("is at least")
                    numberPicker("Score", bind.atLeast, 1...5)
                    Spacer(minLength: 0)
                    Button { editor.grading[keyPath: path].removeAll { $0.uid == r.uid } } label: { Image(systemName: "minus.circle") }.buttonStyle(.borderless)
                }
            }
            Button("Add a rule") { editor.grading.addRule(path) }.buttonStyle(.borderless)
            if !tail.isEmpty { Text(tail).font(AppFont.meta).foregroundStyle(.secondary) }
        }
    }

    private var riskSection: some View {
        Section {
            rules("High risk when any of these is true", \.riskHigh)
            rules("Some risk when any of these is true", \.riskMedium)
        } header: { Text("Risk") } footer: {
            Text("Otherwise the errand is low risk. Risk helps pick a builder and is shown on each errand.")
        }
    }

    private var contextSection: some View {
        Section {
            rules("A lot to read when any of these is true", \.contextLarge)
            scopeRow("or the errand names more than", $editor.grading.largeScopeOver)
            rules("A fair amount to read when any of these is true", \.contextMedium)
            scopeRow("or the errand names more than", $editor.grading.mediumScopeOver)
        } header: { Text("How much there is to read") } footer: {
            Text("Otherwise there is little to read. This sets how much an errand is expected to cost.")
        }
    }

    private func scopeRow(_ text: String, _ value: Binding<Int>) -> some View {
        HStack {
            Text(text)
            TextField("", value: value, format: .number).textFieldStyle(.roundedBorder).frame(width: 56).multilineTextAlignment(.trailing)
            Text("files or folders. 0 turns this off.")
        }
        .font(AppFont.body)
    }

    private var codeFactsSection: some View {
        Section {
            codeFactRow("The errand changes more than one file", $editor.grading.codeFacts.severalFiles, tail: nil)
            codeFactRow("Other errands depend on it", $editor.grading.codeFacts.sharedCode, tail: ("at least", $editor.grading.codeFacts.sharedDependents, "other errands"))
            codeFactRow("It covers several areas of the code", $editor.grading.codeFacts.spansLayers, tail: ("at least", $editor.grading.codeFacts.layerAreas, "areas"))
            codeFactRow("It is cross-cutting", $editor.grading.codeFacts.crossCutting, tail: ("the whole repository, or at least", $editor.grading.codeFacts.crossCuttingAreas, "areas"))
        } header: { Text("Facts the app answers itself") } footer: {
            Text("The app looks at the errand's files and answers these without asking the planner. Each one can only raise a score. Pick the fact it counts as, or Off.")
        }
    }

    private func codeFactRow(_ text: String, _ fact: Binding<String>, tail: (String, Binding<Int>, String)?) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            HStack {
                Text(text)
                Spacer()
                Picker(text, selection: fact) {
                    Text("Off").tag("")
                    if !fact.wrappedValue.isEmpty && !editor.grading.factKeys.contains(fact.wrappedValue) {
                        Text(RubricText.sentence(fact.wrappedValue) + " (gone)").tag(fact.wrappedValue)
                    }
                    ForEach(editor.grading.categories) { c in
                        Section(c.label) { ForEach(c.facts) { f in Text(f.question.isEmpty ? f.key : f.question).tag(f.key) } }
                    }
                }
                .labelsHidden().frame(maxWidth: 270)
            }
            if let tail, !fact.wrappedValue.isEmpty {
                HStack(spacing: AppSpacing.sm) {
                    Text(tail.0)
                    TextField("", value: tail.1, format: .number).textFieldStyle(.roundedBorder).frame(width: 56).multilineTextAlignment(.trailing)
                    Text(tail.2)
                }
                .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    // MARK: Review checks

    @ViewBuilder
    private func reviewForm(_ config: RubricConfig) -> some View {
        Section {
            Text("When a builder says an errand is done, a separate reviewer checks it against this list and the planner's own requirements. A check marked Must pass blocks the errand until it does.")
                .font(AppFont.body).foregroundStyle(.secondary)
        }
        Section {
            ForEach($editor.review.checks) { $item in
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    HStack(alignment: .firstTextBaseline) {
                        wordsField("What the reviewer checks", $item.question)
                        arrows({ editor.review.move(uid: item.uid, by: -1) }, { editor.review.move(uid: item.uid, by: 1) },
                               { editor.review.remove(uid: item.uid) }, noun: "this check")
                    }
                    HStack {
                        Toggle("Must pass", isOn: $item.required)
                        Spacer()
                        Picker("Applies", selection: $item.whenCategory) {
                            Text("To every errand").tag("")
                            if !item.whenCategory.isEmpty && !config.grading.categoryKeys.contains(item.whenCategory) {
                                Text(RubricText.category(item.whenCategory) + " (gone)").tag(item.whenCategory)
                            }
                            ForEach(config.grading.categories) { c in Text("Only when " + c.label).tag(c.key) }
                        }
                        .labelsHidden().fixedSize()
                        if !item.whenCategory.isEmpty {
                            Text("is at least")
                            numberPicker("Score", $item.whenLevel, 1...5)
                        }
                    }
                    .font(AppFont.body)
                }
                .padding(.vertical, AppSpacing.xs)
            }
            Button("Add a check") { editor.review.add() }.buttonStyle(.borderless)
        } header: { Text("What the reviewer checks") } footer: {
            Text("A check can apply only to risky errands: choose a category and the score from which it applies. The reviewer's model and how many times an errand is sent back are in the Routing tab.")
        }
    }

    // MARK: Questions

    @ViewBuilder
    private func questionsForm(_ config: RubricConfig) -> some View {
        Section {
            Text("When a builder asks the planner a question, the planner answers a few yes or no questions about its own answer. They decide whether the answer is a decision you are asked about or one the planner settles itself.")
                .font(AppFont.body).foregroundStyle(.secondary)
        }
        Section {
            ForEach($editor.questions.facts) { $f in
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    HStack(alignment: .firstTextBaseline) {
                        wordsField("A yes or no question about the planner's answer", $f.question)
                        arrows({ editor.questions.moveFact(uid: f.uid, by: -1) }, { editor.questions.moveFact(uid: f.uid, by: 1) },
                               { editor.questions.removeFact(uid: f.uid) }, noun: "this question")
                    }
                    HStack {
                        Text("If yes, it is")
                        Picker("Kind of decision", selection: $f.forcesClass) {
                            Text("Whatever the planner said").tag("")
                            ForEach(config.decisionClasses, id: \.self) { Text(RubricEditing.decisionClass($0)).tag($0) }
                        }
                        .labelsHidden().fixedSize()
                        Spacer()
                        Toggle("Important", isOn: $f.important)
                    }
                    .font(AppFont.body)
                }
                .padding(.vertical, AppSpacing.xs)
            }
            Button("Add a question") { editor.questions.addFact() }.buttonStyle(.borderless)
        } header: { Text("Questions about the answer") } footer: {
            Text("When several questions force a kind of decision, the strongest wins. An important decision is raised with you more readily.")
        }
        Section {
            HStack {
                Text("Otherwise it counts as")
                Picker("Default", selection: $editor.questions.defaultClass) {
                    ForEach(config.decisionClasses, id: \.self) { Text(RubricEditing.decisionClass($0)).tag($0) }
                }
                .labelsHidden().fixedSize()
            }
            ForEach($editor.questions.byFact) { $r in
                HStack {
                    Text("When")
                    Picker("Question", selection: $r.fact) {
                        ForEach(editor.questions.facts, id: \.key) { f in Text(f.question.isEmpty ? f.key : f.question).tag(f.key) }
                    }
                    .labelsHidden().frame(maxWidth: 240)
                    Text("is yes, it counts as")
                    Picker("Kind of decision", selection: $r.decisionClass) {
                        ForEach(config.decisionClasses, id: \.self) { Text(RubricEditing.decisionClass($0)).tag($0) }
                    }
                    .labelsHidden().fixedSize()
                    Spacer(minLength: 0)
                    Button { editor.questions.byFact.removeAll { $0.uid == r.uid } } label: { Image(systemName: "minus.circle") }.buttonStyle(.borderless)
                }
            }
            Button("Add an exception") { editor.questions.addRule() }.buttonStyle(.borderless).disabled(editor.questions.facts.isEmpty)
        } header: { Text("Plain lookups") } footer: {
            Text("A plain lookup is a question with a factual answer, like which file holds something. If any of the questions above is still yes for one, it is a decision after all. Pick which kind. The first exception that applies wins.")
        }
    }
}
