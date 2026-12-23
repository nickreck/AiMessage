import AgentKit
import AppKit
import SwiftUI

/// The first-boot wizard: how you work (engineer or domain expert), which agents to use (installing and signing in from here, no terminal),
/// the folder that holds your repositories, the Guild cloud, and memory. Installs and sign-ins run in the daemon as
/// background jobs this view polls; Finish saves the choices and wires memory.
struct OnboardingSheet: View {
    enum Step: Int, CaseIterable { case audience, agents, folder, model, spend, cloud, chrome, memory, rubrics, skills, done }

    /// True when opened again from a running app: it starts at what is not set up yet and can turn pieces off.
    var rerun = false

    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ObservedObject private var cloud = AppModel.shared.cloudSync

    @State private var step: Step = .audience
    /// Engineer or domain expert; saved as `audience` by Finish.
    @State private var audience: UserAudience = .engineer
    @State private var status: JSON = [:]
    @State private var loading = true
    @State private var enabled: Set<String> = []
    @State private var jobs: [String: JSON] = [:]  // tool -> latest job
    @State private var reposDir = ""
    @State private var models: [JSON] = []
    @State private var defaultModel = ""
    @State private var usageMode = "cost"
    @State private var memory = true
    @State private var chrome = false
    @State private var clearRepos = false
    @State private var error = ""
    @State private var saving = false
    /// How many written rubrics and skills exist, for the summary; read when the last step opens.
    @State private var rubricCount = 0
    @State private var skillCount = 0

    private var tools: [JSON] { status.list("tools") }
    private var anyUsable: Bool {
        tools.contains { enabled.contains($0.str("name")) && $0.bool("found") && $0.bool("authenticated") }
    }
    /// Where a repeat run starts: the first piece that is not set up yet, or the first step.
    private var firstUnfinished: Step {
        if status.str("audience").isEmpty { return .audience }
        if !anyUsable { return .agents }
        if reposDir.isEmpty { return .folder }
        if enabled.contains("claude") && !chromeStatus.bool("host_ready") && !chrome { return .chrome }
        if !status.bool("memory_wired") && memory { return .memory }
        return .agents
    }
    private var busy: Bool { jobs.values.contains { $0.str("state") == "running" } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header.padding([.horizontal, .top], AppSpacing.section).padding(.bottom, AppSpacing.lg)
            Divider()
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                content
                    .id(step)
                    .transition(.opacity)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                ErrorLine(text: error)
            }
            .padding(AppSpacing.section)
            Divider()
            footer.padding(.horizontal, AppSpacing.section).padding(.vertical, AppSpacing.xl)
        }
        .zoomedFrame(width: 620, height: 520)
        .task { await load(initial: true) }
        .task {
            await cloud.load()
            await cloud.pollSignIn() // a sign-in started before the wizard was opened
        }
    }

    // MARK: chrome

    private var header: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            StepProgress(names: Step.allCases.map(name), index: step.rawValue)
        }
    }

    private func name(_ s: Step) -> String {
        switch s {
        case .audience: return "You"
        case .agents: return "Agents"
        case .folder: return "Repositories"
        case .model: return "Model"
        case .spend: return "Spend"
        case .cloud: return "Cloud"
        case .chrome: return "Chrome"
        case .memory: return "Memory"
        case .rubrics: return "Rubrics"
        case .skills: return "Skills"
        case .done: return "Done"
        }
    }

    private var footer: some View {
        HStack {
            // Esc goes back, and on the first step skips the wizard.
            let leave = rerun ? "Cancel" : "Skip for now"
            if step == .audience {
                Button(leave) { markSeen(); dismiss() }.disabled(saving).keyboardShortcut(.cancelAction)
            } else {
                Button(leave) { markSeen(); dismiss() }.disabled(saving)
            }
            Text(model.keyHint(step == .audience ? (rerun ? "esc cancels" : "esc skips") : "esc goes back")).font(AppFont.meta).foregroundStyle(.tertiary)
            Spacer()
            if saving || busy { ProgressView().controlSize(.small) }
            if step != .audience {
                Button("Back") { go(-1) }.disabled(saving).keyboardShortcut(.cancelAction)
            }
            if step == .done {
                Button(rerun ? "Save" : "Finish") { Task { await finish() } }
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
        withAnimation(AppMotion.play(AppMotion.expand, reduce: reduceMotion)) {
            step = Step(rawValue: min(max(step.rawValue + delta, 0), Step.allCases.count - 1)) ?? step
        }
        if step == .done { Task { await countLibraries() } }
    }

    /// Rubrics and skills save as you add them, so the summary only reads how many there are.
    private func countLibraries() async {
        if SnapshotFixture.useFixtures { return }
        rubricCount = (try? await RubricLibrary(model.getJSON(RubricFiles.path())).fileCount) ?? rubricCount
        skillCount = (try? await model.getJSON("/v1/skills").list("skills").count) ?? skillCount
    }

    @ViewBuilder private var content: some View {
        switch step {
        case .audience: audiencePane
        case .agents: agentsPane
        case .folder: folderPane
        case .model: modelPane
        case .spend: spendPane
        case .cloud: cloudPane
        case .chrome: chromePane
        case .memory: memoryPane
        case .rubrics: rubricsPane
        case .skills: skillsPane
        case .done: donePane
        }
    }

    // MARK: audience

    private var audiencePane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("How do you work?").font(AppFont.title)
            Text("This sets how much technical detail you see and what the master asks you. You can change it any time in Settings under General.")
                .font(AppFont.body).foregroundStyle(.secondary)
            ForEach(UserAudience.allCases, id: \.self) { choice in audienceCard(choice) }
        }
    }

    private func audienceCard(_ choice: UserAudience) -> some View {
        let on = audience == choice
        return Button { audience = choice } label: {
            HStack(alignment: .top, spacing: AppSpacing.lg) {
                Image(systemName: on ? "largecircle.fill.circle" : "circle")
                    .foregroundStyle(on ? Color.accentColor : .secondary)
                VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                    Text(choice.title).font(AppFont.section)
                    Text(choice.detail).font(AppFont.body).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
            }
            .padding(AppSpacing.xl)
            .background(on ? Color.accentColor.opacity(0.12) : Color.primary.opacity(0.04),
                        in: RoundedRectangle(cornerRadius: AppRadius.field))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.field)
                .strokeBorder(on ? Color.accentColor.opacity(0.6) : Color.secondary.opacity(0.2)))
            .contentShape(RoundedRectangle(cornerRadius: AppRadius.field))
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    // MARK: agents

    private var agentsPane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Which agents do you want to use?").font(AppFont.title)
            Text("Guild runs Claude Code and Grok Build. Install and sign in to either here; at least one needs to be ready. If Cursor Agent is installed, installing Grok Build upgrades it.")
                .font(AppFont.body).foregroundStyle(.secondary)
            if loading && tools.isEmpty { ProgressView().frame(maxWidth: .infinity) }
            ForEach(tools.indices, id: \.self) { i in agentRow(tools[i]) }
            if !tools.isEmpty && !anyUsable && !busy {
                Label("No agent is installed and signed in yet. You can continue and finish this later in Settings.",
                      systemImage: "info.circle").font(AppFont.body).foregroundStyle(.secondary)
            }
        }
    }

    private func agentRow(_ tool: JSON) -> some View {
        let tname = tool.str("name")
        let found = tool.bool("found")
        let signedIn = tool.bool("authenticated")
        let job = jobs[tname]
        let running = job?.str("state") == "running"
        return VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(alignment: .top, spacing: AppSpacing.lg) {
                Toggle("", isOn: Binding(
                    get: { enabled.contains(tname) },
                    set: { on in if on { enabled.insert(tname) } else { enabled.remove(tname) } }
                )).labelsHidden().help("Use \(tname == "grok" ? "Grok Build" : tname.capitalized)")
                VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                    HStack(spacing: AppSpacing.sm) {
                        Text(tname == "grok" ? "Grok Build" : tname.capitalized).font(AppFont.section)
                        if !tool.str("version").isEmpty {
                            Text(tool.str("version")).font(AppFont.codeMeta).foregroundStyle(.secondary)
                        }
                    }
                    Label(signedIn ? "Installed and signed in" : (found ? "Installed, not signed in" : "Not installed"),
                          systemImage: signedIn ? "checkmark.circle.fill" : (found ? "exclamationmark.circle" : "xmark.circle"))
                        .font(AppFont.body).foregroundStyle(signedIn ? .green : .orange)
                    if !found && tname == "grok" && !status.bool("brew") {
                        Text("Installing Grok needs Homebrew (brew.sh).").font(AppFont.meta).foregroundStyle(.secondary)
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
        .padding(AppSpacing.lg)
        .background(.quaternary.opacity(0.4), in: RoundedRectangle(cornerRadius: AppRadius.field))
    }

    @ViewBuilder private func jobDetail(_ job: JSON, running: Bool) -> some View {
        let output = job.str("output").trimmingCharacters(in: .whitespacesAndNewlines)
        let failed = job.str("state") == "failed"
        if running {
            Text(job.str("kind") == "login"
                 ? "Finish signing in in your browser. This updates when you are done."
                 : "Installing…")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
        if failed {
            ErrorLine(text: job.str("error"))
        }
        if let url = firstURL(in: output), running {
            Link("Open the sign-in page", destination: url).font(AppFont.meta)
        }
        if !output.isEmpty && (running || failed) {
            Text(String(output.suffix(600)))
                .font(AppFont.style(.caption2).monospaced()).foregroundStyle(.secondary)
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
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Where are your git repositories?").font(AppFont.title)
            Text("Pick the folder that holds your checkouts. Errands start from the repos in it. You can change this in Settings.")
                .font(AppFont.body).foregroundStyle(.secondary)
            PathField(label: "Repositories folder", text: $reposDir, prompt: "optional", kind: .folder,
                      panelMessage: "Choose the folder that holds your git repositories")
                .onChange(of: reposDir) { _, new in if !new.isEmpty { clearRepos = false } }
            if rerun && !reposDir.isEmpty {
                Button("Forget this folder") { reposDir = ""; clearRepos = true }
                    .help("Clears the setting. Your repositories are not touched.")
            } else if clearRepos {
                Text("The folder is forgotten when you save. Your repositories are not touched.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    private var modelPane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Which model should new errands use?").font(AppFont.title)
            Text("You can pick a different model for any errand. This is only the starting point, and you can change it in Settings.")
                .font(AppFont.body).foregroundStyle(.secondary)
            Picker("Default model", selection: $defaultModel) {
                Text("Agent's own default").tag("")
                ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                    Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                }
            }
            if models.isEmpty {
                Text("No models found yet. Install and sign in to an agent first, or leave this on the agent's default.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    private var spendPane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("How do you want to track AI spend?").font(AppFont.title)
            Text("Choose what the usage meter in the toolbar counts. Dollars are estimated from provider usage and prices; usage without a price stays unavailable rather than counting as $0.00. You can change this any time in Settings under Budgets.")
                .font(AppFont.body).foregroundStyle(.secondary)
            Picker("Track spend as", selection: $usageMode) {
                Text("Money (dollars)").tag("cost")
                Text("Tokens").tag("tokens")
            }
            .pickerStyle(.segmented).labelsHidden()
            Text(usageMode == "cost"
                 ? "Spend is shown in dollars against your monthly dollar budget."
                 : "Usage is shown in tokens against your token allotment, which suits subscription plans with token limits.")
                .font(AppFont.body).foregroundStyle(.secondary)
        }
    }

    private var cloudSignedIn: Bool { cloud.status?.signedIn == true }

    private var cloudPane: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                Text("Connect to the Guild cloud?").font(AppFont.title)
                Text("Connecting means signing in with GitHub. \(UsageStatisticsView.explanation) Your projects are not shared: you can switch each one on later in Settings under Cloud sync.")
                    .font(AppFont.body).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                cloudAccount
                ErrorLine(text: cloud.error)
                Text("What is sent").font(AppFont.section)
                UsageStatisticsView(audience: audience)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder private var cloudAccount: some View {
        if cloudSignedIn {
            Label("Signed in as \(CloudSignInView.account(cloud.status))", systemImage: "checkmark.circle.fill").font(AppFont.body).foregroundStyle(.green)
        } else if cloud.status?.url.isEmpty == true {
            Text("This copy of Guild has no cloud to connect to. You can set one later in Settings under Cloud sync.")
                .font(AppFont.body).foregroundStyle(.secondary)
        } else {
            HStack(alignment: .top) {
                CloudSignInView(cloud: cloud)
                if cloud.signIn == nil {
                    Button("Not now") { go(1) }
                }
            }
        }
    }

    private var chromeStatus: JSON { status.obj("chrome") }
    private var claudeOn: Bool { enabled.contains("claude") }

    private var chromePane: some View {
        let browser = chromeStatus.str("browser")
        let hostReady = chromeStatus.bool("host_ready")
        return VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Let Claude use your browser?").font(AppFont.title)
            Text("Claude in Chrome lets Claude open pages, click, fill in forms and read what is on screen in your own Chrome, signed in as you. It needs Chrome (or Edge or Brave), the Claude extension, and Claude Code signed in with a Claude account, not an API key.")
                .font(AppFont.body).foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                chromeRow(browser.isEmpty ? "No Chromium browser found" : "\(browser) is installed",
                          ok: !browser.isEmpty)
                chromeRow(hostReady ? "Claude has connected to your browser before" : "The extension has not been connected yet",
                          ok: hostReady)
                if !hostReady {
                    HStack {
                        if let url = URL(string: chromeStatus.str("store_url")) {
                            Link("Get the Claude extension", destination: url)
                        }
                        Text("Then turn Chrome on below, and start an errand.").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
            }
            .padding(AppSpacing.lg)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.quaternary.opacity(0.4), in: RoundedRectangle(cornerRadius: AppRadius.field))
            Toggle("Always turn Chrome on for Claude", isOn: $chrome).disabled(!claudeOn)
            Text(claudeOn
                 ? "Every Claude errand starts with Chrome on, here and in a plain `claude` in Terminal, so you can just ask it to open a page. This sets CLAUDE_CODE_ENABLE_CFC in ~/.claude/settings.json; turning it off removes that line. You can still switch it per chat from the header."
                 : "Turn on Claude Code in the first step to use this.")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
    }

    private func chromeRow(_ text: String, ok: Bool) -> some View {
        Label(text, systemImage: ok ? "checkmark.circle.fill" : "exclamationmark.circle")
            .font(AppFont.body).foregroundStyle(ok ? .green : .orange)
    }

    private var memoryPane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Remember across errands?").font(AppFont.title)
            Text("Memory keeps decisions and lessons from past errands and shares them with both agents. It adds hooks and an MCP server to Claude and Grok, and stays on this Mac.")
                .font(AppFont.body).foregroundStyle(.secondary)
            Toggle("Turn on memory", isOn: $memory)
            if status.bool("memory_wired") && memory {
                Label("Already installed for this app.", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
            }
            if rerun && status.bool("memory_wired") && !memory {
                Text("Saving removes the hooks and the memory server Guild added to Claude and Grok. Your other settings there are kept.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    private var rubricsPane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Rules for your work (optional)").font(AppFont.title)
            Text("Write rules in plain text for each part of the work: how it is reviewed, how its cost and time are estimated, and how builders and reviewers are picked. You can add Python scripts too, or drop files in from Finder. You can have none, and add more later in Settings. Each file is kept when you save it.")
                .font(AppFont.body).foregroundStyle(.secondary)
            RubricsPane().frame(maxHeight: .infinity)
        }
    }

    private var skillsPane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Skills for your agents (optional)").font(AppFont.title)
            Text("A skill tells agents how to do something your way, or gives them a tool such as database access. Write one here, or add it later in Settings. These save as you add them.")
                .font(AppFont.body).foregroundStyle(.secondary)
            SkillsPane().frame(maxHeight: .infinity)
        }
    }

    private var donePane: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            Text("Ready to go").font(AppFont.title)
            summary("You", audience.title)
            summary("Agents", enabled.isEmpty ? "none selected" : enabled.sorted().map { $0.capitalized }.joined(separator: ", "))
            summary("Repositories", reposDir.isEmpty ? "not set" : reposDir)
            summary("Model", defaultModel.isEmpty ? "agent's own default" : defaultModel)
            summary("Spend", usageMode == "tokens" ? "tokens" : "money (dollars)")
            summary("Cloud", cloudSignedIn ? "signed in as \(CloudSignInView.account(cloud.status))" : "not connected")
            summary("Chrome", chrome && claudeOn ? "always on, including in Terminal" : "off")
            summary("Memory", memory ? "on" : "off")
            summary("Rubrics", RubricFiles.count(rubricCount))
            summary("Skills", skillCount == 0 ? "none" : skillCount == 1 ? "1 skill" : "\(skillCount) skills")
            Text(rerun ? "Save applies these choices. Anything you turned off is removed; what is already installed stays as it is."
                       : "Finish saves these choices. You can change any of them later in Settings.")
                .font(AppFont.body).foregroundStyle(.secondary)
        }
    }

    private func summary(_ label: String, _ value: String) -> some View {
        HStack(alignment: .top) {
            Text(label).foregroundStyle(.secondary).zoomedFrame(width: 100, alignment: .leading)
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
                let names = tools.map { $0.str("name") }
                enabled = Set(tools.filter { ($0.bool("found") || $0.bool("enabled")) }.map { $0.str("name") })
                if enabled.isEmpty { enabled = Set(names) }
                defaultModel = model.settings.str("model")
                usageMode = model.settings.str("usage_mode") == "tokens" ? "tokens" : "cost"
                let saved = status.str("audience")
                audience = UserAudience(setting: saved.isEmpty ? model.settings.str("audience") : saved)
                reposDir = status.str("repos_dir")
                memory = status["memory_enabled"] == nil ? true : status.bool("memory_enabled")
                // Always on is the starting point; a repeat run shows what is set now.
                chrome = rerun ? chromeStatus.bool("enabled") : true
                if rerun { step = firstUnfinished }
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
            enabled.insert(tool)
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
                "usage_mode": usageMode, "audience": audience.setting, "chrome": chrome && claudeOn, "clear_repos_dir": clearRepos && reposDir.isEmpty,
            ] as [String: Any])
            markSeen()
            await model.reload()
            dismiss()
        } catch {
            self.error = errorText(error)
        }
    }
}
