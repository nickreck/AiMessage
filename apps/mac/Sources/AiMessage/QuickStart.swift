import AgentKit
import SwiftUI

/// Remembered choices for the developer view's new-session wizard. The New request composer keeps its own (RequestMemory).
enum QuickStartMemory {
    static let repoKey = "quickStart.repo"
    static let modelKey = "quickStart.model"
    static let effortKey = "quickStart.effort"
    static let backgroundKey = "quickStart.background"

    /// Records what the new-session wizard just started, so the next wizard opens on it.
    /// A compare run has two models, so it only remembers the repo.
    static func remember(repo: String, model: String, effort: String, background: Bool, compare: Bool) {
        let d = UserDefaults.standard
        if !repo.isEmpty { d.set(repo, forKey: repoKey) }
        guard !compare else { return }
        d.set(model, forKey: modelKey)
        d.set(effort, forKey: effortKey)
        d.set(background, forKey: backgroundKey)
    }
}
