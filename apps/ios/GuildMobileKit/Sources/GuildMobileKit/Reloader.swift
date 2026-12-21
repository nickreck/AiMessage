/// Runs a reload when asked, and once more if asked again while it ran, so a burst of events
/// costs at most two reloads and none is missed.
@MainActor
final class Reloader {
    /// The reload under way, if any; tests wait on it.
    private(set) var running: Task<Void, Never>?
    private var again = false
    private let reload: @MainActor () async -> Void

    init(_ reload: @escaping @MainActor () async -> Void) { self.reload = reload }

    func request() {
        guard running == nil else {
            again = true
            return
        }
        running = Task {
            repeat {
                again = false
                await reload()
            } while again
            running = nil
        }
    }
}
