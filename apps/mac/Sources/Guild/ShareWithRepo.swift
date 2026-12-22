import AgentKit
import SwiftUI

/// Share with repo: puts one of your rubrics or skills, or a project's memory rules, in the shared settings of a project
/// that syncs, so teammates who can see its repo get it, or takes it out again. `cloud` is the app's one CloudSyncModel,
/// which the pane showing the menu loads when it appears.
struct ShareWithRepoMenu: View {
    let item: CloudShareItem
    @ObservedObject var cloud: CloudSyncModel

    var body: some View {
        let targets = cloud.targets(for: item)
        Menu {
            if targets.isEmpty {
                Text("Turn on syncing for a project in Settings, Cloud sync, to share with its repo.")
            }
            ForEach(targets) { target in
                Button(title(target)) { Task { await cloud.share(item, with: target) } }
            }
        } label: {
            Image(systemName: targets.contains(where: \.shared) ? "person.2.fill" : "person.2")
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .fixedSize()
        .disabled(cloud.busy)
        .help("Share with repo")
        .accessibilityLabel("Share with repo")
    }

    private func title(_ target: CloudShareTarget) -> String {
        switch (item, target.shared) {
        case (.memoryRule, false): return "Share \(target.project)'s memory rules with \(target.repo.slug)"
        case (.memoryRule, true): return "Stop sharing \(target.project)'s memory rules"
        case (_, false): return "Share with \(target.repo.slug)"
        case (_, true): return "Stop sharing with \(target.repo.slug)"
        }
    }
}

extension CloudSyncModel {
    /// Loads what the share menus need; snapshots of the panes stay off the daemon.
    func loadForSharing() async {
        if !SnapshotFixture.useFixtures { await load() }
    }
}

/// The error of the last share, once the cloud state has loaded (a Mac that does not sync sees no error here).
struct ShareErrorLine: View {
    @ObservedObject var cloud: CloudSyncModel

    var body: some View {
        if cloud.status != nil { ErrorLine(text: cloud.error) }
    }
}

/// Settings > Memory: share a project's memory rules (its name, other names and the folders memory leaves out) with its
/// repo, so teammates' memory files the project's knowledge the same way.
struct MemoryRulesShareSection: View {
    @ObservedObject private var cloud = AppModel.shared.cloudSync

    var body: some View {
        Section {
            HStack {
                Text("Share a project's memory rules").font(AppFont.body)
                Spacer()
                ShareWithRepoMenu(item: .memoryRule, cloud: cloud)
            }
            ShareErrorLine(cloud: cloud)
        } header: { Text("Project rules") } footer: {
            Text("A project's own rules always win over the ones its repo shares.")
        }
        .task { await cloud.loadForSharing() }
    }
}
