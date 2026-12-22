import AgentKit
import AppKit
import SwiftUI

/// Settings > Cloud sync: the GitHub sign-in (and the cloud's address, when none ships with Guild or you use your own), which projects sync, which of your sessions stay
/// private, and what teammates share with you (approve code before it runs here, set a shared skill's secrets).
struct CloudSyncPane: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject private var cloud = AppModel.shared.cloudSync
    @State private var url = ""
    @State private var signInTask: Task<Void, Never>?

    private var status: CloudSyncStatus? { cloud.status }
    private var signedIn: Bool { status?.signedIn == true }
    /// The address you set yourself; empty when Guild's own cloud is in use.
    private var customURL: String { status?.custom == true ? status?.url ?? "" : "" }
    /// Whether the cloud that ships with Guild is in use, so there is no address to enter.
    private var usesShippedCloud: Bool { status?.custom == false && status?.url.isEmpty == false }

    var body: some View {
        Form {
            if !cloud.error.isEmpty || !(status?.error ?? "").isEmpty {
                Section {
                    ErrorLine(text: cloud.error)
                    WarningLine(text: status?.error ?? "")
                }
            }
            addressSection
            accountSection
            projectsSection
            privateSection
            sharedSection
        }
        .formStyle(.grouped)
        .overlay { if status == nil && cloud.error.isEmpty { ProgressView() } }
        .task {
            await cloud.load()
            url = customURL
            await cloud.pollSignIn() // a sign-in started before the pane was opened
        }
        .task(id: model.cloudRevision) { if status != nil { await cloud.load() } }
        .onDisappear { signInTask?.cancel() }
    }

    // MARK: Address

    @ViewBuilder private var addressSection: some View {
        if usesShippedCloud {
            Section {
                DisclosureGroup("Use a different cloud") { addressField }
            } header: { Text("Cloud") } footer: {
                Text("Guild's own cloud is used. Nothing leaves this Mac until you sign in and switch on a project.")
            }
        } else {
            Section {
                addressField
            } header: { Text("Cloud") } footer: {
                Text(status?.custom == true
                     ? "Your own cloud is used. Leave the address empty to go back to Guild's own cloud."
                     : "The address of your team's Guild cloud, from its deploy summary. Nothing leaves this Mac until you sign in and switch on a project.")
            }
        }
    }

    private var addressField: some View {
        HStack {
            TextField("Cloud address", text: $url, prompt: Text("https://d111111abcdef8.cloudfront.net"))
                .onSubmit(saveURL)
            Button("Save", action: saveURL).disabled(url.trimmingCharacters(in: .whitespaces) == customURL || cloud.busy)
        }
    }

    private func saveURL() {
        Task {
            await cloud.saveURL(url)
            if cloud.error.isEmpty { url = customURL }
        }
    }

    // MARK: Account

    private var accountSection: some View {
        Section {
            if signedIn {
                LabeledContent("Signed in as", value: status?.login.isEmpty == false ? status!.login : "your GitHub account")
                if let name = status?.machineName, !name.isEmpty {
                    LabeledContent("This Mac shows as", value: name)
                }
                Button("Sign out") { Task { await cloud.signOut() } }.disabled(cloud.busy)
            } else if let code = cloud.signIn {
                signInCode(code)
            } else {
                Button("Sign in with GitHub") {
                    signInTask?.cancel()
                    signInTask = Task { await cloud.startSignIn() }
                }
                .disabled(status?.url.isEmpty != false || cloud.busy)
            }
        } header: { Text("GitHub account") } footer: {
            Text("Your GitHub account says which repos you can see and change. Guild asks only for your account's name; it never sees your password or your code.")
        }
    }

    private func signInCode(_ code: CloudSignIn) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Enter this code on GitHub:").font(AppFont.body)
            Text(code.userCode).font(AppFont.system(size: 24, weight: .semibold, design: .monospaced)).textSelection(.enabled)
                .accessibilityLabel("Code \(code.userCode)")
            HStack {
                Button("Copy code") { copyToPasteboard(code.userCode) }
                if let link = code.gitHubLink {
                    Button("Open GitHub") { NSWorkspace.shared.open(link) }
                } else {
                    Text("Open github.com/login/device in your browser.").font(AppFont.body)
                }
                Spacer()
                ProgressView().controlSize(.small)
                Text("Waiting for you to enter it").font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }

    // MARK: Projects

    private var projectsSection: some View {
        Section {
            if let repos = status?.repos, !repos.isEmpty {
                ForEach(repos) { repo in
                    Toggle(isOn: Binding(get: { repo.on }, set: { on in Task { await cloud.setRepo(repo.name, on: on) } })) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(model.projectTitle(repo.name)).font(AppFont.label)
                            Text(repo.line).font(AppFont.meta).foregroundStyle(repo.error.isEmpty ? Color.secondary : Color.orange)
                        }
                    }
                    .disabled(!repo.syncable || (!repo.on && !signedIn) || cloud.busy)
                }
            } else if status != nil {
                Text("Add a project in Settings, Projects, to sync it.").font(AppFont.body).foregroundStyle(.secondary)
            }
        } header: { Text("Projects") } footer: {
            Text("A project that syncs shares its commissions, errands, chats, to-dos, project memory and shared rubrics and skills with everyone who can see its repo on GitHub. Secrets and folder names on this Mac are left out. Teammates with write access to the repo can answer questions, approve plans, write to your errands, and allow or deny their tool use on this Mac.")
        }
    }

    // MARK: Private sessions

    /// Your open sessions in projects that sync: each can be kept off the cloud.
    private var syncedSessions: [Session] {
        let synced = Set(status?.synced.map(\.name) ?? [])
        return model.sessions.filter { synced.contains($0.repo) && !$0.closed }
    }

    @ViewBuilder
    private var privateSection: some View {
        if !syncedSessions.isEmpty {
            Section {
                ForEach(syncedSessions) { s in
                    Toggle(isOn: Binding(get: { s.isPrivate }, set: { on in
                        Task {
                            await cloud.setPrivate(session: s.id, on)
                            await model.reloadSessions()
                        }
                    })) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(s.name).font(AppFont.label).lineLimit(1)
                            Text(model.projectTitle(s.repo)).font(AppFont.meta).foregroundStyle(.secondary)
                        }
                    }
                    .accessibilityLabel("Keep \(s.name) private")
                }
            } header: { Text("Private sessions") } footer: {
                Text("A private session never leaves this Mac: its chat is not shared and teammates don't see it.")
            }
        }
    }

    // MARK: Shared with you

    @ViewBuilder
    private var sharedSection: some View {
        if !cloud.shared.isEmpty {
            Section {
                ForEach(cloud.shared) { item in SharedItemRow(item: item, cloud: cloud) }
            } header: { Text("Shared with you") } footer: {
                Text("Rubrics, skills and memory rules your teammates share through a project's repo. Your own of the same name is always used instead. A script, or a skill that connects to a service, is used only once you approve the exact version you read here; a change needs your approval again.")
            }
        }
    }
}

/// One shared item: what it is, where it comes from, what this Mac makes of it, and what you can do about it.
private struct SharedItemRow: View {
    let item: CloudSharedItem
    @ObservedObject var cloud: CloudSyncModel
    @State private var reading = false
    @State private var secrets: [String: String] = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.name.isEmpty ? item.kindTitle : item.name).font(AppFont.label)
                    Text([item.kindTitle, item.slug?.slug ?? item.repo, item.login.isEmpty ? "" : "shared by \(item.login)"]
                        .filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                Spacer()
                Text(item.state.title).font(AppFont.meta).foregroundStyle(item.state == .ready ? Color.secondary : Color.orange)
            }
            if [.invalid, .needsApproval, .needsSecret].contains(item.state) {
                WarningLine(text: item.reason)
            }
            if item.needsApproval {
                DisclosureGroup("Read what it does", isExpanded: $reading) {
                    MonoText(text: item.content).frame(minHeight: 120, maxHeight: 240)
                }
                HStack {
                    Spacer()
                    if item.approved {
                        Button("Withdraw approval") { Task { await cloud.approve(item, false) } }
                    } else {
                        Button("Approve this version") { Task { await cloud.approve(item, true) } }
                            .disabled(item.state == .invalid)
                    }
                }
                .disabled(cloud.busy)
            }
            if item.state == .needsSecret || item.state == .ready {
                ForEach(item.secretNames, id: \.self) { name in secretRow(name) }
            }
        }
        .padding(.vertical, AppSpacing.xs)
    }

    private func secretRow(_ name: String) -> some View {
        HStack {
            Text(name).font(AppFont.code)
            SecureField("Secret", text: Binding(get: { secrets[name] ?? "" }, set: { secrets[name] = $0 }))
                .accessibilityLabel("Value of \(name)")
            Button("Set") {
                let value = secrets[name] ?? ""
                Task {
                    await cloud.setSecret(name, of: item, to: value)
                    if cloud.error.isEmpty { secrets[name] = nil }
                }
            }
            .disabled((secrets[name] ?? "").isEmpty || cloud.busy)
        }
        .help("Kept in this Mac's Keychain for this project's copy of the skill only, never with your own skills.")
    }
}
