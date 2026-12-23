import AgentKit
import Foundation

/// Tells the cloud what this phone has on screen, as a Mac does: while the app is in the
/// foreground with a commission or errand open, it puts that item every few seconds, active
/// when the person typed or sent in it within the last minute. Closing the page or leaving the
/// foreground puts nothing for the repo, so the face goes at once. A repo that refuses this phone
/// (the person has too many) is not reported again until the next launch.
@MainActor
final class PresenceReporter {
    /// What is on screen: a commission (work) or an errand (session) of a repo.
    struct Target: Hashable, Sendable {
        let repo: CloudRepo
        let kind: String
        let id: String
    }

    /// Puts the items on screen in a repo and answers who is looking there now.
    typealias Put = @MainActor (CloudRepo, [CloudPresenceItem]) async throws -> [CloudViewer]

    /// How often the item on screen is put again, as the Mac reports.
    static let interval = Duration.seconds(5)
    /// How long typing or sending counts as active.
    static let activeFor: TimeInterval = 60

    private let put: Put
    /// Takes each answer: who is looking in the repo now.
    var onHeard: @MainActor (CloudRepo, [CloudViewer]) -> Void = { _, _ in }
    private let now: @Sendable () -> Date
    private let wait: @Sendable (Duration) async throws -> Void

    /// The item on screen, whether or not the app is in the foreground.
    private(set) var target: Target?
    private var foreground = true
    private var lastActivity: Date?
    /// The repos that refused this phone.
    private(set) var refused: Set<CloudRepo> = []
    /// The repo whose last put named an item, so leaving it puts nothing there once.
    private var reported: CloudRepo?
    /// The reporting under way; each new one waits for the one before to end, so puts never
    /// overtake each other.
    private var run: Task<Void, Never>?
    private var stopped = false

    /// put sends, now is the clock activity is measured on, and wait is the pause between puts.
    init(put: @escaping Put, now: @escaping @Sendable () -> Date, wait: @escaping @Sendable (Duration) async throws -> Void) {
        self.put = put
        self.now = now
        self.wait = wait
    }

    /// A page opened (or nil: it closed).
    func show(_ next: Target?) {
        guard next != target else { return }
        target = next
        restart()
    }

    /// The app moved to or from the foreground.
    func setForeground(_ on: Bool) {
        guard on != foreground else { return }
        foreground = on
        restart()
    }

    /// The person typed or sent something on the page on screen.
    func noteActivity() { lastActivity = now() }

    /// Lets go for good: the item on screen is put away once, and nothing more is put.
    func stop() {
        guard !stopped else { return }
        stopped = true
        let previous = run
        previous?.cancel()
        run = Task { [self] in
            await previous?.value
            await clear(unless: nil)
        }
    }

    /// Ends once the last put queued so far has been made.
    func settled() async { await run?.value }

    private func restart() {
        guard !stopped else { return }
        let previous = run
        previous?.cancel()
        let next = foreground ? target : nil
        run = Task { [weak self] in
            await previous?.value
            await self?.report(next)
        }
    }

    private func report(_ next: Target?) async {
        await clear(unless: next?.repo)
        guard let next, !refused.contains(next.repo) else { return }
        while !Task.isCancelled, !stopped {
            let item = CloudPresenceItem(kind: next.kind, id: next.id, active: isActive)
            // Set before the put: one whose answer was lost may still have reached the cloud.
            reported = next.repo
            do {
                let viewers = try await put(next.repo, [item])
                onHeard(next.repo, viewers)
            } catch CloudError.tooManyDevices {
                refused.insert(next.repo)
                reported = nil
                return
            } catch {
                // A lost put is made good by the next one.
            }
            do { try await wait(Self.interval) } catch { return }
        }
    }

    /// Puts nothing in the repo last reported, unless it is kept, the repo the next put names.
    private func clear(unless kept: CloudRepo?) async {
        guard let left = reported, left != kept else { return }
        reported = nil
        // Lost, the old item still goes: the cloud lets presence expire unless it is put again.
        _ = try? await put(left, [])
    }

    private var isActive: Bool {
        guard let lastActivity else { return false }
        return now().timeIntervalSince(lastActivity) < Self.activeFor
    }
}
