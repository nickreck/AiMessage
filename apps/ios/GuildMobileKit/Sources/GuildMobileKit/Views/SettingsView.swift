import AgentKit
import SwiftUI

/// Settings: how much detail the pages show, teammates' notifications, the repos followed, the
/// person's Macs (to look at only) and signing out.
struct SettingsView: View {
    let app: GuildApp
    let home: HomeModel
    @Bindable var settings: SettingsModel
    @State private var managingRepos = false
    @Environment(\.dismiss) private var dismiss

    init(app: GuildApp, home: HomeModel) {
        self.app = app
        self.home = home
        _settings = Bindable(app.settings)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Show me", selection: $settings.audience) {
                        ForEach(UserAudience.allCases, id: \.self) { Text($0.title).tag($0) }
                    }
                } header: {
                    Text("Audience")
                } footer: {
                    Text(settings.audienceDetail)
                }
                Section {
                    Toggle("Notify me about teammates' work", isOn: $settings.notifyTeammates)
                } header: {
                    Text("Notifications")
                } footer: {
                    Text("Your own commissions and errands always notify you. Turn this on to hear about your teammates' too.")
                }
                Section {
                    Button("Repos") { managingRepos = true }
                }
                YourMacsSection(macs: home.machines.map { MacSummary($0) })
                Section {
                    Button("Sign out", role: .destructive) { app.signOut() }
                }
            }
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .sheet(isPresented: $managingRepos) { ReposView(home: home) }
        }
    }
}

/// The person's Macs, to look at only: it is given words, so nothing on it can change a Mac.
struct YourMacsSection: View {
    let macs: [MacSummary]

    var body: some View {
        Section {
            if macs.isEmpty {
                Text("None of your Macs syncs to Guild cloud yet.").foregroundStyle(.secondary)
            }
            ForEach(macs) { mac in
                VStack(alignment: .leading, spacing: 4) {
                    Text(mac.name).font(.body.weight(.medium))
                    Text(mac.repos).font(.footnote).foregroundStyle(.secondary)
                    LabeledContent("Last seen", value: mac.lastSeen).font(.footnote)
                }
                .accessibilityElement(children: .combine)
            }
        } header: {
            Text("Your Macs")
        } footer: {
            Text("Change what a Mac syncs, its tools and its permissions in Guild on that Mac.")
        }
    }
}
