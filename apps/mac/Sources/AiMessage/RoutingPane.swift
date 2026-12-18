import AgentKit
import SwiftUI

/// What the Routing tab holds: the saved configuration, the draft being edited and the last simulation.
@MainActor
final class RoutingEditorModel: ObservableObject {
    @Published var config: RoutingConfig?
    @Published var draft = RoutingDraft()
    @Published var error = ""
    @Published var saved = false
    @Published var busy = false
    @Published var simulation: RoutingSimulation?
    @Published var simulationError = ""

    private var loadedDraft = RoutingDraft()

    var dirty: Bool { !draft.changedParts(from: loadedDraft).isEmpty }

    func load(_ model: AppModel) async {
        do {
            apply(RoutingConfig(try await model.getJSON("/v1/work/routing")))
            error = ""
        } catch {
            self.error = errorText(error)
        }
    }

    private func apply(_ c: RoutingConfig) {
        config = c
        draft = c.current
        loadedDraft = c.current
    }

    func save(_ model: AppModel) async {
        let problems = draft.problems
        guard problems.isEmpty else { error = problems.joined(separator: " "); return }
        guard let body = draft.saveBody(against: loadedDraft) else { return }
        await send(model, body)
    }

    /// Returns every part to what ships with the app.
    func reset(_ model: AppModel) async { await send(model, ["reset": ["all"]]) }

    private func send(_ model: AppModel, _ body: JSON) async {
        busy = true
        defer { busy = false }
        do {
            apply(RoutingConfig(try await model.postJSON("/v1/work/routing", body)))
            error = ""
            saved = true
        } catch {
            self.error = errorText(error)
        }
    }

    func simulate(_ model: AppModel, kind: String, grade: Int, risk: String, context: String) async {
        busy = true
        defer { busy = false }
        do {
            let body = RoutingSimulationRequest.body(kind: kind, grade: grade, risk: risk, context: context)
            simulation = RoutingSimulation(try await model.postJSON("/v1/work/routing/simulate", body))
            simulationError = ""
        } catch {
            simulation = nil
            simulationError = errorText(error)
        }
    }
}

/// Settings, Routing: which builder takes which level of piece, how pieces are graded and how their cost is
/// estimated, with a way to try a piece and see who would build it.
struct RoutingPane: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var editor = RoutingEditorModel()
    @State private var confirmReset = false
    @State private var simKind = "backend"
    @State private var simGrade = 3
    @State private var simRisk = "low"
    @State private var simContext = "medium"

    var body: some View {
        VStack(spacing: 0) {
            if let config = editor.config {
                Form {
                    Section {
                        Text("Each piece of a request is graded from 1 to 5, and the grade picks a level. The cheapest builder listed for that level that can run right now takes the piece.")
                            .font(AppFont.body).foregroundStyle(.secondary)
                    }
                    ForEach(RoutingDraft.tiers, id: \.self) { tier in tierSection(tier, config) }
                    weightsSection
                    estimatesSection
                    simulateSection(config)
                }
                .formStyle(.grouped)
                footer
            } else if editor.error.isEmpty {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                VStack(spacing: AppSpacing.xl) {
                    ErrorLine(text: editor.error)
                    Button("Try again") { Task { await editor.load(model) } }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .task { await editor.load(model) }
        .confirmationDialog("Go back to the builders and numbers that ship with AiMessage?", isPresented: $confirmReset, titleVisibility: .visible) {
            Button("Reset to defaults", role: .destructive) { Task { await editor.reset(model) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This replaces your builders, weights and cost numbers. Requests already planned keep the builders they were given.")
        }
    }

    // MARK: Footer

    private var footer: some View {
        HStack {
            Button("Reset to defaults") { confirmReset = true }
                .disabled(editor.busy || !(editor.config?.customized ?? false) && !editor.dirty)
            Spacer()
            StatusRow(error: editor.error, saved: $editor.saved, canSave: editor.dirty && !editor.busy && editor.draft.problems.isEmpty) {
                Task { await editor.save(model) }
            }
        }
        .padding([.horizontal, .bottom])
    }

    // MARK: Builders by level

    private func tierName(_ tier: Int) -> String {
        ["Level 1: simplest pieces", "Level 2: easy pieces", "Level 3: ordinary pieces", "Level 4: demanding pieces", "Level 5: hardest pieces"][tier - 1]
    }

    private func tierSection(_ tier: Int, _ config: RoutingConfig) -> some View {
        let list = editor.draft.table[tier] ?? []
        return Section {
            if list.isEmpty { Text("No builder. Add one below.").foregroundStyle(.secondary) }
            ForEach(list) { c in candidateRow(tier: tier, candidate: c, count: list.count, config: config) }
            Menu("Add a builder") {
                ForEach(config.modelChoices(including: "")) { m in
                    Button(m.label) { editor.draft.add(tier: tier, model: m.model, effort: "") }
                }
            }
            .menuStyle(.borderlessButton).fixedSize()
        } header: { Text(tierName(tier)) } footer: {
            if tier == 1 { Text("When more than one builder is listed, the one that costs least takes the piece. A tie goes to the one listed first.") }
        }
    }

    private func candidateRow(tier: Int, candidate c: RoutingCandidate, count: Int, config: RoutingConfig) -> some View {
        let bind = Binding<RoutingCandidate>(
            get: { editor.draft.table[tier]?.first { $0.uid == c.uid } ?? c },
            set: { new in
                guard let i = editor.draft.table[tier]?.firstIndex(where: { $0.uid == c.uid }) else { return }
                editor.draft.table[tier]?[i] = new
            })
        return HStack(spacing: AppSpacing.md) {
            Picker("Builder", selection: bind.model) {
                ForEach(config.modelChoices(including: c.model)) { m in Text(m.label).tag(m.model) }
            }
            .labelsHidden().frame(maxWidth: 210)
            Picker("Thinking", selection: bind.effort) {
                Text("Default").tag("")
                ForEach(config.efforts, id: \.self) { e in Text(PieceText.effort(e).capitalized).tag(e) }
            }
            .labelsHidden().frame(maxWidth: 130)
            Menu(c.kinds.isEmpty ? "Any piece" : "\(c.kinds.count) kind\(c.kinds.count == 1 ? "" : "s")") {
                Button("Any piece") { bind.wrappedValue.kinds = [] }
                Divider()
                ForEach(config.kinds, id: \.self) { k in
                    Toggle(PieceText.kind(k), isOn: Binding(
                        get: { bind.wrappedValue.kinds.contains(k) },
                        set: { on in
                            var kinds = bind.wrappedValue.kinds.filter { $0 != k }
                            if on { kinds.append(k) }
                            bind.wrappedValue.kinds = config.kinds.filter { kinds.contains($0) }
                        }))
                }
            }
            .menuStyle(.borderlessButton).fixedSize()
            .help("Limit this builder to some kinds of piece")
            Spacer(minLength: 0)
            Button { editor.draft.move(tier: tier, uid: c.uid, by: -1) } label: { Image(systemName: "chevron.up") }
                .disabled(editor.draft.table[tier]?.first?.uid == c.uid)
                .help("List it earlier")
            Button { editor.draft.move(tier: tier, uid: c.uid, by: 1) } label: { Image(systemName: "chevron.down") }
                .disabled(editor.draft.table[tier]?.last?.uid == c.uid)
                .help("List it later")
            Button { editor.draft.remove(tier: tier, uid: c.uid) } label: { Image(systemName: "minus.circle") }
                .help("Remove this builder")
        }
        .buttonStyle(.borderless)
    }

    // MARK: Weights and cost numbers

    private var weightsSection: some View {
        Section {
            ForEach(RoutingDraft.weightKeys, id: \.key) { w in
                LabeledContent {
                    HStack {
                        TextField("", value: weightBinding(w.key), format: .number).frame(width: 60).multilineTextAlignment(.trailing)
                        Text("\(editor.draft.weightShare(w.key))%").foregroundStyle(.secondary).monospacedDigit().frame(width: 40, alignment: .trailing)
                    }
                } label: {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(w.label)
                        Text(w.help).font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
            }
        } header: { Text("How pieces are graded") } footer: {
            Text("Each piece is scored from 1 to 5 on each of these eight, from yes or no facts about it. The weights say how much each counts. They do not have to add up to anything.")
        }
    }

    private func weightBinding(_ key: String) -> Binding<Double> {
        Binding(get: { editor.draft.weights[key] ?? 0 }, set: { editor.draft.weights[key] = $0 })
    }

    private var estimatesSection: some View {
        Section {
            DisclosureGroup("How much work a piece is expected to be") {
                ForEach(RoutingDraft.tiers, id: \.self) { grade in
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        Text("Grade \(grade)").font(AppFont.label)
                        HStack(spacing: AppSpacing.md) {
                            numberField("Reads", tokenBinding(grade, \.input))
                            numberField("Writes", tokenBinding(grade, \.output))
                            numberField("Re-reads", tokenBinding(grade, \.cacheRead))
                            numberField("Steps", tokenBinding(grade, \.requests))
                        }
                    }
                }
                scaleGroup("By kind of piece", \.kindScale, order: editor.config?.kinds ?? [], name: PieceText.kind)
                scaleGroup("By how hard the builder thinks", \.effortScale, order: editor.config?.efforts ?? [], name: { PieceText.effort($0).capitalized })
                scaleGroup("By how much there is to read", \.contextScale, order: editor.config?.contexts ?? [], name: RoutingSimulationRequest.contextText)
                HStack(spacing: AppSpacing.md) {
                    numberField("Low guess (times)", Binding(get: { editor.draft.lowFactor }, set: { editor.draft.lowFactor = $0 }))
                    numberField("High guess (times)", Binding(get: { editor.draft.highFactor }, set: { editor.draft.highFactor = $0 }))
                }
            }
        } header: { Text("Cost estimates") } footer: {
            Text("Used for the cost range you see before approving a plan. Reads, writes and re-reads are tokens (the small units models count); steps is how many times the builder asks the model.")
        }
    }

    private func numberField(_ label: String, _ value: Binding<Double>) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(label).font(AppFont.meta).foregroundStyle(.secondary)
            TextField("", value: value, format: .number).textFieldStyle(.roundedBorder).multilineTextAlignment(.trailing)
        }
    }

    private func tokenBinding(_ grade: Int, _ path: WritableKeyPath<TokenEstimate, Double>) -> Binding<Double> {
        Binding(get: { editor.draft.tokens[grade]?[keyPath: path] ?? 0 },
                set: { editor.draft.tokens[grade, default: TokenEstimate(input: 0, output: 0, cacheRead: 0, requests: 0)][keyPath: path] = $0 })
    }

    @ViewBuilder
    private func scaleGroup(_ title: String, _ path: WritableKeyPath<RoutingDraft, [String: Double]>, order: [String], name: @escaping (String) -> String) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Text(title).font(AppFont.label)
            HStack(spacing: AppSpacing.md) {
                ForEach(order.filter { editor.draft[keyPath: path][$0] != nil }, id: \.self) { key in
                    numberField(name(key), Binding(get: { editor.draft[keyPath: path][key] ?? 1 }, set: { editor.draft[keyPath: path][key] = $0 }))
                }
            }
        }
    }

    // MARK: Simulate

    private func simulateSection(_ config: RoutingConfig) -> some View {
        Section {
            Picker("Kind of piece", selection: $simKind) {
                ForEach(config.kinds, id: \.self) { Text(PieceText.kind($0)).tag($0) }
            }
            Picker("Grade", selection: $simGrade) {
                ForEach(1...5, id: \.self) { Text("\($0)" + ($0 == 1 ? " (easiest)" : ($0 == 5 ? " (hardest)" : ""))).tag($0) }
            }
            Picker("Risk", selection: $simRisk) {
                ForEach(config.risks, id: \.self) { Text(RoutingSimulationRequest.riskText($0)).tag($0) }
            }
            Picker("How much to read", selection: $simContext) {
                ForEach(config.contexts, id: \.self) { Text(RoutingSimulationRequest.contextText($0)).tag($0) }
            }
            HStack {
                Button("Simulate routing") {
                    Task { await editor.simulate(model, kind: simKind, grade: simGrade, risk: simRisk, context: simContext) }
                }
                .disabled(editor.busy)
                if editor.dirty { Text("Uses what is saved, not your unsaved changes.").font(AppFont.meta).foregroundStyle(.secondary) }
            }
            ErrorLine(text: editor.simulationError)
            if let sim = editor.simulation { simulationResult(sim) }
        } header: { Text("Try it") } footer: {
            Text("Shows who would build a piece like this one right now, and why.")
        }
    }

    private func simulationResult(_ sim: RoutingSimulation) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text(sim.headline).font(AppFont.label).foregroundStyle(sim.blocked ? Color.red : Color.primary)
            Text([sim.levelText, sim.costText].filter { !$0.isEmpty }.joined(separator: " · "))
                .font(AppFont.body).foregroundStyle(.secondary)
            if !sim.reason.isEmpty {
                Text(ActivityText.plain(sim.reason)).font(AppFont.meta).foregroundStyle(.secondary).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            ForEach(sim.candidates) { c in
                Text(c.text).font(AppFont.meta).foregroundStyle(c.chosen ? Color.primary : Color.secondary)
            }
        }
    }
}
