import Foundation

/// The Factory view's sidebar has two states: the full request list (open) and a slim rail of one icon per request (closed).
/// This holds what is decided without a view: the remembered choice, the closed width, the rail's items and their words.
public enum MiniRail {
    public static let storageKey = "factory.sidebarOpen"
    /// The closed column's fixed width.
    public static let closedWidth: CGFloat = 56

    /// The remembered choice; open when nothing was saved.
    public static func isOpen(_ defaults: UserDefaults = .standard) -> Bool {
        defaults.object(forKey: storageKey) as? Bool ?? true
    }

    public static func save(open: Bool, _ defaults: UserDefaults = .standard) {
        defaults.set(open, forKey: storageKey)
    }

    /// One icon per request, in the list's order.
    public static func items(_ layout: RequestListLayout) -> [RequestItem] { layout.active + layout.earlier }

    /// The tooltip: the title, where it stands, and the project when there is one.
    public static func tooltip(_ item: RequestItem, projectTitle: String = "") -> String {
        var lines = [item.title, item.status]
        if !projectTitle.isEmpty { lines.append("Project: " + projectTitle) }
        return lines.filter { !$0.isEmpty }.joined(separator: "\n")
    }

    /// What VoiceOver reads after the title: the status, and that it needs the owner.
    public static func accessibilityValue(_ item: RequestItem) -> String {
        guard item.showsDot else { return item.status }
        let waiting = item.needsYou == 1 ? "needs you" : "needs you, \(item.needsYou) waiting"
        return item.status.isEmpty ? waiting : "\(item.status), \(waiting)"
    }
}
