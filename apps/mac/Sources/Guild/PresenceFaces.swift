import AgentKit
import SwiftUI

// Who else is looking at an item right now (the daemon's presence): a row of initials on the item's page and its home card
// or row. A person who is typing in it has a solid ring; one who is only looking has a thin one.

extension AppModel {
    /// Reads who is looking from the daemon once a burst of presence changes has settled.
    func reloadViewers() {
        viewersReload?.cancel()
        viewersReload = Task {
            try? await Task.sleep(for: .milliseconds(300))
            if Task.isCancelled { return }
            let fresh = await CloudPresence.load(client)
            if Task.isCancelled { return }
            if fresh != viewers { viewers = fresh }
        }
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
                        .help(CloudPresence.moreWords(faces.more))
                        .accessibilityLabel(CloudPresence.moreWords(faces.more))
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
            .overlay(alignment: .bottomTrailing) { device(viewer) }
            .help(label)
            .accessibilityLabel(label)
    }

    /// The small laptop or iPhone glyph on a face, so you can tell which device the person is on.
    private func device(_ viewer: CloudViewer) -> some View {
        let side = max(12, size * 0.4)
        return Image(systemName: CloudPresence.symbol(for: viewer))
            .font(AppFont.system(size: max(8, size * 0.22), weight: .bold))
            .foregroundStyle(theme.text)
            .frame(width: side, height: side)
            .background(Circle().fill(theme.background))
            .overlay(Circle().strokeBorder(theme.border, lineWidth: 1))
            .offset(x: size * 0.1, y: size * 0.1)
            .accessibilityHidden(true)
    }
}
