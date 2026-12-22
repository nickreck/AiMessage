import AgentKit
import SwiftUI

/// Up to three initials of the people looking, each with a laptop or iPhone badge, then "+N", as
/// the Mac draws them. A person typing in the item has a solid ring; one only looking, a thin one.
struct PresenceFaces: View {
    let viewers: [CloudViewer]
    /// The signed-in login, so the person's own other devices read "You, on …".
    let me: String
    var size: CGFloat = 22

    private static let tints: [Color] = [.blue, .teal, .purple, .orange, .pink, .green, .indigo, .brown]

    var body: some View {
        if !viewers.isEmpty {
            let faces = CloudPresence.faces(viewers)
            HStack(spacing: 4) {
                ForEach(Array(faces.shown.enumerated()), id: \.offset) { _, viewer in face(viewer) }
                if faces.more > 0 {
                    Text("+\(faces.more)")
                        .font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
                        .accessibilityLabel(CloudPresence.moreWords(faces.more))
                }
            }
        }
    }

    private func face(_ viewer: CloudViewer) -> some View {
        let tint = Self.tints[CloudPresence.tint(login: viewer.login) % Self.tints.count]
        return Text(viewer.login.first.map { String($0).uppercased() } ?? "?")
            .font(.system(size: size * 0.45, weight: .semibold)).foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(Circle().fill(tint.opacity(0.85)))
            .overlay(Circle().strokeBorder(viewer.active ? Color.accentColor : Color.secondary.opacity(0.4),
                                           lineWidth: viewer.active ? 2 : 1))
            .overlay(alignment: .bottomTrailing) {
                Image(systemName: CloudPresence.symbol(for: viewer))
                    .font(.system(size: size * 0.32, weight: .bold))
                    .padding(1.5)
                    .background(Circle().fill(Color(.systemBackground)))
                    .offset(x: 3, y: 3)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(CloudPresence.label(viewer, me: me))
    }
}
