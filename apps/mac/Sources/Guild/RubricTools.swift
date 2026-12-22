import AgentKit
import SwiftUI

/// What Settings, Rubrics holds besides the files: the sensitive paths and the routing tryout. The saved paths, the draft
/// being edited and the last tryout.
@MainActor
final class RoutingToolsModel: ObservableObject {
    @Published var config: RoutingConfig?
    @Published var draft = SensitivePathsDraft()
    @Published var error = ""
    @Published var saved = false
    @Published var busy = false
    @Published var simulation: RoutingSimulation?
    @Published var simulationError = ""

    private var loadedDraft = SensitivePathsDraft()

    var dirty: Bool { draft.changed(from: loadedDraft) }
    var canSave: Bool { dirty && !busy && draft.problems.isEmpty }

    func load(_ model: AppModel) async {
        if SnapshotFixture.useFixtures {
            apply(RoutingConfig(SnapshotFixture.routing))
            simulation = RoutingSimulation(SnapshotFixture.simulation)
            return
        }
        do {
            apply(RoutingConfig(try await model.getJSON("/v1/work/routing")))
            error = ""
        } catch {
            self.error = "Could not load the sensitive paths: \(errorText(error))"
        }
    }

    private func apply(_ c: RoutingConfig) {
        config = c
        draft = c.current
        loadedDraft = c.current
    }

    func save(_ model: AppModel) async {
        guard draft.problems.isEmpty else { error = draft.problems.joined(separator: " "); return }
        if let body = draft.saveBody(against: loadedDraft) { await send(model, body) }
    }

    /// Puts the sensitive paths back to the shipped list.
    func reset(_ model: AppModel) async { await send(model, ["reset": ["sensitive_paths"]]) }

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

    func simulate(_ model: AppModel, kind: String, facts: Set<String>, scope: [String]) async {
        busy = true
        defer { busy = false }
        do {
            simulation = RoutingSimulation(try await model.postJSON("/v1/work/routing/simulate", RoutingSimulationRequest.body(kind: kind, facts: facts, scope: scope)))
            simulationError = ""
        } catch {
            simulation = nil
            simulationError = errorText(error)
        }
    }
}

/// The sensitive paths: when a piece may touch a file matching a pattern, the fact beside it counts as yes. They set facts
/// before grading, so they sit with the estimating rubrics.
struct SensitivePathsSection: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var tools: RoutingToolsModel
    @State private var confirmReset = false

    var body: some View {
        Section {
            if let config = tools.config {
                if tools.draft.paths.isEmpty { Text("None. No path raises a grade by itself.").foregroundStyle(.secondary) }
                ForEach(tools.draft.paths) { item in row(item, config) }
                HStack {
                    Button("Add a path") { tools.draft.add(fact: config.factIDs.first ?? "") }.disabled(config.factIDs.isEmpty)
                    Button("Back to Guild's list") { confirmReset = true }
                        .disabled(tools.busy || !(config.customized && tools.draft != config.defaults))
                    Spacer()
                    StatusRow(error: tools.error, saved: $tools.saved, canSave: tools.canSave) { Task { await tools.save(model) } }
                }
                .buttonStyle(.borderless)
            } else {
                if tools.error.isEmpty { ProgressView() } else { ErrorLine(text: tools.error) }
            }
        } header: { Text("Sensitive paths") } footer: {
            Text(verbatim: "When a piece may touch a file matching a pattern, the fact beside it counts as yes, whatever the master said. Patterns look like **/auth/** or internal/store/schema.go.")
        }
        .confirmationDialog("Go back to the sensitive paths that ship with Guild?", isPresented: $confirmReset, titleVisibility: .visible) {
            Button("Replace my list", role: .destructive) { Task { await tools.reset(model) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Commissions already planned keep the grades they were given.")
        }
    }

    private func row(_ item: SensitivePath, _ config: RoutingConfig) -> some View {
        let bind = Binding<SensitivePath>(
            get: { tools.draft.paths.first { $0.uid == item.uid } ?? item },
            set: { new in
                guard let i = tools.draft.paths.firstIndex(where: { $0.uid == item.uid }) else { return }
                tools.draft.paths[i] = new
            })
        return HStack(spacing: AppSpacing.md) {
            TextField("Pattern", text: bind.path).textFieldStyle(.roundedBorder).font(AppFont.code).labelsHidden()
            Picker("Fact", selection: bind.fact) {
                if !bind.wrappedValue.fact.isEmpty && !config.factIDs.contains(bind.wrappedValue.fact) {
                    Text(RubricText.sentence(bind.wrappedValue.fact)).tag(bind.wrappedValue.fact)
                }
                ForEach(config.rubric) { c in
                    Section(c.name) {
                        ForEach(c.facts) { f in Text(RubricText.sentence(f.id)).tag(f.id) }
                    }
                }
            }
            .labelsHidden().frame(maxWidth: 250)
            Button { tools.draft.paths.removeAll { $0.uid == item.uid } } label: { Image(systemName: "minus.circle") }
                .buttonStyle(.borderless).help("Remove this path")
        }
    }
}

/// Try a piece against the routing scripts that are on: tick the facts that are true for it, say which files it touches,
/// and see who would build and review it, or why nobody would.
struct RoutingTryItSection: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var tools: RoutingToolsModel
    @State private var kind = "backend"
    @State private var facts: Set<String> = SnapshotFixture.useFixtures ? ["touches_auth_or_permissions", "changes_public_api_or_cli"] : []
    @State private var scope = ""
    @State private var openFacts = SnapshotFixture.openAll

    var body: some View {
        Section {
            if let config = tools.config {
                Picker("Kind of piece", selection: $kind) {
                    ForEach(config.kinds, id: \.self) { Text(PieceText.kind($0)).tag($0) }
                }
                TextField("Files it touches, separated by commas", text: $scope).textFieldStyle(.roundedBorder)
                DisclosureGroup("Facts that are true for this piece (\(facts.count))", isExpanded: $openFacts) {
                    VStack(alignment: .leading, spacing: AppSpacing.lg) {
                        ForEach(config.rubric) { c in
                            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                                Text(c.name).font(AppFont.label)
                                ForEach(c.facts) { f in
                                    Toggle(f.question, isOn: Binding(
                                        get: { facts.contains(f.id) },
                                        set: { on in if on { facts.insert(f.id) } else { facts.remove(f.id) } }))
                                        .font(AppFont.meta)
                                }
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.top, AppSpacing.sm)
                }
                Button("Try it") {
                    Task { await tools.simulate(model, kind: kind, facts: facts, scope: RoutingSimulationRequest.scope(from: scope)) }
                }
                .disabled(tools.busy)
                ErrorLine(text: tools.simulationError)
                if let sim = tools.simulation { result(sim) }
            }
        } header: { Text("Try it") } footer: {
            Text("Runs the routing scripts that are switched on, as they run for a new plan, and shows who would build the piece and who would review it. Only scripts take part: the plain rubrics above guide the master, which cannot be tried here. A piece nobody chose a builder for, or whose builder cannot run, waits for you. Facts you leave unticked count as no.")
        }
    }

    private func result(_ sim: RoutingSimulation) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            if !sim.gradeText.isEmpty {
                Text(sim.gradeText + (sim.raisedText.isEmpty ? "" : " (" + sim.raisedText + ")")).font(AppFont.label)
            }
            Text(sim.headline).font(AppFont.label).foregroundStyle(sim.blocked ? Color.red : Color.primary)
            Text([sim.levelText, sim.costText].filter { !$0.isEmpty }.joined(separator: " · "))
                .font(AppFont.body).foregroundStyle(.secondary)
            if !sim.whoText.isEmpty { Text(sim.whoText).font(AppFont.body).foregroundStyle(.secondary) }
            if sim.blocked && !sim.reason.isEmpty {
                Text(ActivityText.plain(sim.reason)).font(AppFont.meta).foregroundStyle(.secondary).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            ForEach(sim.problemLines, id: \.self) { WarningLine(text: $0) }
        }
    }
}
