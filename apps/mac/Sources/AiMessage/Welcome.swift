import AgentKit
import AppKit
import SwiftUI

/// The first-boot wizard: which agents to use (installing and signing in from here, no terminal),
/// the folder that holds your repositories, and memory. Installs and sign-ins run in the daemon as
/// background jobs this view polls; Finish saves the choices and wires memory.
struct OnboardingSheet: View {
    enum Step: Int, CaseIterable { case agents, folder, model, spend, memory, done }

    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss

    @State private var step: Step = .agents
    @State private var status: JSON = [:]
    @State private var loading = true
    @State private var enabled: Set<String> = []
    @State private var jobs: [String: JSON] = [:]  // tool -> latest job
    @State private var reposDir = ""
    @State private var models: [JSON] = []
    @State private var defaultModel = ""
    @State private var usageMode = "cost"
    @State private var memory = true
    @State private var error = ""
    @State private var saving = false

    private var tools: [JSON] { status.list("tools") }
    private var anyUsable: Bool {
        // Cursor Agent has no switch of its own: it counts when grok is on.
        tools.contains { enabled.contains($0.str("name") == "cursor" ? "grok" : $0.str("name")) && $0.bool("found") && $0.bool("authenticated") }
    }
    private var busy: Bool { jobs.values.contains { $0.str("state") == "running" } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header.padding([.horizontal, .top], 20).padding(.bottom, 10)
            Divider()
            VStack(alignment: .leading, spacing: 12) {
                content
                    .id(step)
                    .transition(.opacity)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                ErrorLine(text: error)
            }
            .padding(20)
            Divider()
            footer.padding(.horizontal, 20).padding(.vertical, 12)
        }
        .frame(width: 620, height: 520)
        .task { await load(initial: true) }
    }

    // MARK: chrome

    private var header: some View {
        VStack(alignment: .leading, spacing: 8) {
            StepProgress(names: Step.allCases.map(name), index: step.rawValue)
        }
    }

    private func name(_ s: Step) -> String {
        switch s {
        case .agents: return "Agents"
        case .folder: return "Repositories"
        case .model: return "Model"
        case .spend: return "Spend"
        case .memory: return "Memory"
        case .done: return "Done"
        }
    }

    private var footer: some View {
        HStack {
            // Esc goes back, and on the first step skips the wizard.
            if step == .agents {
                Button("Skip for now") { markSeen(); dismiss() }.disabled(saving).keyboardShortcut(.cancelAction)
            } else {
                Button("Skip for now") { markSeen(); dismiss() }.disabled(saving)
            }
            Text(step == .agents ? "esc skips" : "esc goes back").font(.caption).foregroundStyle(.tertiary)
            Spacer()
            if saving || busy { ProgressView().controlSize(.small) }
            if step != .agents {
                Button("Back") { go(-1) }.disabled(saving).keyboardShortcut(.cancelAction)
            }
            if step == .done {
                Button("Finish") { Task { await finish() } }
                    .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                    .keyboardShortcut(.defaultAction).disabled(saving || busy)
            } else {
                Button("Next") { go(1) }
                    .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                    .keyboardShortcut(.defaultAction).disabled(busy)
            }
        }
    }

    private func go(_ delta: Int) {
        error = ""
        withAnimation(.easeInOut(duration: 0.18)) {
            step = Step(rawValue: min(max(step.rawValue + delta, 0), Step.allCases.count - 1)) ?? step
        }
    }

    @ViewBuilder private var content: some View {
        switch step {
        case .agents: agentsPane
        case .folder: folderPane
        case .model: modelPane
        case .spend: spendPane
        case .memory: memoryPane
        case .done: donePane
        }
    }

    // MARK: agents

    private var agentsPane: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Which agents do you want to use?").font(.title3.bold())
            Text("AiMessage runs Claude Code and Grok. Grok can run through the Grok CLI or Cursor Agent, each with its own account. Install and sign in to any of them here; at least one needs to be ready.")
                .font(.callout).foregroundStyle(.secondary)
            if loading && tools.isEmpty { ProgressView().frame(maxWidth: .infinity) }
            ForEach(tools.indices, id: \.self) { i in agentRow(tools[i]) }
            if !tools.isEmpty && !anyUsable && !busy {
                Label("No agent is installed and signed in yet. You can continue and finish this later in Settings.",
                      systemImage: "info.circle").font(.callout).foregroundStyle(.secondary)
            }
        }
    }

    private func agentRow(_ tool: JSON) -> some View {
        let tname = tool.str("name")
        let found = tool.bool("found")
        let signedIn = tool.bool("authenticated")
        let job = jobs[tname]
        let running = job?.str("state") == "running"
        return VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .top, spacing: 10) {
                if tname == "cursor" {
                    Color.clear.frame(width: 22, height: 1)  // follows the Grok switch
                } else {
                    Toggle("", isOn: Binding(
                        get: { enabled.contains(tname) },
                        set: { on in if on { enabled.insert(tname) } else { enabled.remove(tname) } }
                    )).labelsHidden().help("Use \(tname.capitalized)")
                }
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(tname == "cursor" ? "Cursor Agent (Grok models)" : tname.capitalized).font(.headline)
                        if !tool.str("version").isEmpty {
                            Text(tool.str("version")).font(.caption.monospaced()).foregroundStyle(.secondary)
                        }
                    }
                    Label(signedIn ? "Installed and signed in" : (found ? "Installed, not signed in" : "Not installed"),
                          systemImage: signedIn ? "checkmark.circle.fill" : (found ? "exclamationmark.circle" : "xmark.circle"))
                        .font(.callout).foregroundStyle(signedIn ? .green : .orange)
                    if !found && tname == "grok" && !status.bool("brew") {
                        Text("Installing Grok needs Homebrew (brew.sh).").font(.caption).foregroundStyle(.secondary)
                    }
                }
                Spacer()
                if running {
                    ProgressView().controlSize(.small)
                } else if !found {
                    Button("Install") { Task { await start("install", tname) } }
                        .disabled(busy || (tname == "grok" && !status.bool("brew")))
                } else if !signedIn {
                    Button("Sign in") { Task { await start("login", tname) } }.disabled(busy)
                }
            }
            if let job { jobDetail(job, running: running) }
        }
        .padding(10)
        .background(.quaternary.opacity(0.4), in: RoundedRectangle(cornerRadius: 8))
    }

    @ViewBuilder private func jobDetail(_ job: JSON, running: Bool) -> some View {
        let output = job.str("output").trimmingCharacters(in: .whitespacesAndNewlines)
        let failed = job.str("state") == "failed"
        if running {
            Text(job.str("kind") == "login"
                 ? "Finish signing in in your browser. This updates when you are done."
                 : "Installing…")
                .font(.caption).foregroundStyle(.secondary)
        }
        if failed {
            ErrorLine(text: job.str("error"))
        }
        if let url = firstURL(in: output), running {
            Link("Open the sign-in page", destination: url).font(.caption)
        }
        if !output.isEmpty && (running || failed) {
            Text(String(output.suffix(600)))
                .font(.caption2.monospaced()).foregroundStyle(.secondary)
                .lineLimit(6).textSelection(.enabled)
        }
    }

    private func firstURL(in text: String) -> URL? {
        text.split(whereSeparator: { $0.isWhitespace }).lazy
            .compactMap { w -> URL? in
                let s = String(w)
                return s.hasPrefix("https://") ? URL(string: s) : nil
            }.first
    }

    // MARK: other steps

    private var folderPane: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Where are your git repositories?").font(.title3.bold())
            Text("Pick the folder that holds your checkouts. Sessions start from the repos in it. You can change this in Settings.")
                .font(.callout).foregroundStyle(.secondary)
            PathField(label: "Repositories folder", text: $reposDir, prompt: "optional", kind: .folder,
                      panelMessage: "Choose the folder that holds your git repositories")
        }
    }

    private var modelPane: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Which model should new sessions use?").font(.title3.bold())
            Text("You can pick a different model for any session. This is only the starting point, and you can change it in Settings.")
                .font(.callout).foregroundStyle(.secondary)
            Picker("Default model", selection: $defaultModel) {
                Text("Agent's own default").tag("")
                ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                    Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                }
            }
            if models.isEmpty {
                Text("No models found yet. Install and sign in to an agent first, or leave this on the agent's default.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private var spendPane: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("How do you want to track AI spend?").font(.title3.bold())
            Text("Choose what the usage meter in the toolbar counts. Dollars are estimated from provider usage and prices; usage without a price stays unavailable rather than counting as $0.00. You can change this any time in Settings under Budgets.")
                .font(.callout).foregroundStyle(.secondary)
            Picker("Track spend as", selection: $usageMode) {
                Text("Money (dollars)").tag("cost")
                Text("Tokens").tag("tokens")
            }
            .pickerStyle(.segmented).labelsHidden()
            Text(usageMode == "cost"
                 ? "Spend is shown in dollars against your monthly dollar budget."
                 : "Usage is shown in tokens against your token allotment, which suits subscription plans with token limits.")
                .font(.callout).foregroundStyle(.secondary)
        }
    }

    private var memoryPane: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Remember across sessions?").font(.title3.bold())
            Text("Memory keeps decisions and lessons from past sessions and shares them with both agents. It adds hooks and an MCP server to Claude and Grok, and stays on this Mac.")
                .font(.callout).foregroundStyle(.secondary)
            Toggle("Turn on memory", isOn: $memory)
            if status.bool("memory_wired") && memory {
                Label("Already installed for this app.", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
            }
        }
    }

    private var donePane: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Ready to go").font(.title3.bold())
            summary("Agents", enabled.isEmpty ? "none selected" : enabled.sorted().map { $0.capitalized }.joined(separator: ", "))
            summary("Repositories", reposDir.isEmpty ? "not set" : reposDir)
            summary("Model", defaultModel.isEmpty ? "agent's own default" : defaultModel)
            summary("Spend", usageMode == "tokens" ? "tokens" : "money (dollars)")
            summary("Memory", memory ? "on" : "off")
            Text("Finish saves these choices. You can change any of them later in Settings.")
                .font(.callout).foregroundStyle(.secondary)
        }
    }

    private func summary(_ label: String, _ value: String) -> some View {
        HStack(alignment: .top) {
            Text(label).foregroundStyle(.secondary).frame(width: 100, alignment: .leading)
            Text(value).textSelection(.enabled)
        }
    }

    // MARK: daemon calls

    private func load(initial: Bool = false) async {
        loading = true
        defer { loading = false }
        do {
            status = try await model.getJSON("/v1/setup")
            models = (try? await model.getJSON("/v1/models").list("models")) ?? []
            if initial {
                let names = tools.map { $0.str("name") }.filter { $0 != "cursor" }
                enabled = Set(tools.filter { $0.str("name") != "cursor" && ($0.bool("found") || $0.bool("enabled")) }.map { $0.str("name") })
                if enabled.isEmpty { enabled = Set(names) }
                defaultModel = model.settings.str("model")
                usageMode = model.settings.str("usage_mode") == "tokens" ? "tokens" : "cost"
                reposDir = status.str("repos_dir")
                memory = status["memory_enabled"] == nil ? true : status.bool("memory_enabled")
            }
        } catch {
            self.error = errorText(error)
        }
    }

    private func start(_ kind: String, _ tool: String) async {
        error = ""
        do {
            var job = try await model.postJSON("/v1/setup/jobs", ["kind": kind, "tool": tool])
            jobs[tool] = job
            if tool != "cursor" { enabled.insert(tool) }
            let jobID = job.str("id")
            while job.str("state") == "running" {
                try? await Task.sleep(for: .milliseconds(700))
                job = try await model.getJSON("/v1/setup/jobs/\(jobID)")
                jobs[tool] = job
            }
            await load()
            if job.str("state") == "done" { jobs[tool] = nil }
        } catch {
            self.error = errorText(error)
            jobs[tool] = nil
        }
    }

    private func markSeen() { UserDefaults.standard.set(true, forKey: AppModel.onboardingSeenKey) }

    private func finish() async {
        saving = true; error = ""
        defer { saving = false }
        do {
            _ = try await model.postJSON("/v1/setup/finish", [
                "tools": enabled.sorted(), "repos_dir": reposDir, "memory": memory, "model": defaultModel,
                "usage_mode": usageMode,
            ])
            markSeen()
            await model.reload()
            dismiss()
        } catch {
            self.error = errorText(error)
        }
    }
}
