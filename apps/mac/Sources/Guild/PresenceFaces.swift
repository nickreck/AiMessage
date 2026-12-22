import AgentKit
import SwiftUI

// Who else is looking at an item right now (the daemon's presence): a row of initials on the item's page and its home card
// or row. A person who is typing in it has a solid ring; one who is only looking has a thin one.

extension AppModel {
    /// Reads who is looking from the daemon, once a burst of presence changes has come in.
    func reloadViewers() {
        viewersReload?.cancel()
        viewersReload = Task {
            let fresh = await CloudPresence.load(client)
            if Task.isCancelled { return }
            if fresh != viewers { viewers = fresh }
        }
    }

    /// Who is looking at a home card's or row's item: a teammate's by its list id, this Mac's commission or errand by its kind.
    func viewers(of entry: NavEntry) -> [CloudViewer] {
        if CloudTeammates.isTeammate(entry.id) {
            return teammate(entry.id).map { viewers.viewers(of: $0) } ?? []
        }
        if let workID = SidebarID.workID(entry.id) { return viewers.viewers(workID: workID) }
        return viewers.viewers(sessionID: entry.id)
    }
}

/// Up to three initials of the people looking, then "+N". Each one says who, and what they are doing, in its tooltip.
struct PresenceFaces: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.appTheme) private var theme
    let viewers: [CloudViewer]
    var size: CGFloat = 22

    private static let tints: [Color] = [.blue, .teal, .purple, .orange, .pink, .green, .indigo, .brown]

    var body: some View {
        if !viewers.isEmpty {
            let faces = CloudPresence.faces(viewers)
            HStack(spacing: AppSpacing.xs) {
                ForEach(Array(faces.shown.enumerated()), id: \.offset) { _, viewer in face(viewer) }
                if faces.more > 0 {
                    Text("+\(faces.more)")
                        .font(AppFont.system(size: 11, weight: .semibold)).foregroundStyle(.secondary)
                        .help("\(faces.more) more people are looking")
                        .accessibilityLabel("\(faces.more) more people are looking")
                }
            }
        }
    }

    private func face(_ viewer: CloudViewer) -> some View {
        let label = CloudPresence.label(viewer, me: model.myLogin)
        let tint = Self.tints[CloudPresence.tint(login: viewer.login) % Self.tints.count]
        return Text(viewer.login.first.map { String($0).uppercased() } ?? "?")
            .font(AppFont.system(size: size * 0.45, weight: .semibold)).foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(Circle().fill(tint.opacity(0.85)))
            .overlay(Circle().strokeBorder(viewer.active ? theme.accent : theme.border, lineWidth: viewer.active ? 2 : 1))
            .help(label)
            .accessibilityLabel(label)
    }
}
