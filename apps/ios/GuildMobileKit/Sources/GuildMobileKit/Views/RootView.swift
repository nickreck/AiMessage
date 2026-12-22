import Network
import SwiftUI

/// The whole app: sign in, or the repos' work. It reconnects when the app comes back to the
/// foreground and when the network changes.
public struct RootView: View {
    let app: GuildApp
    @Environment(\.scenePhase) private var scenePhase

    public init(app: GuildApp) { self.app = app }

    public var body: some View {
        Group {
            switch app.screen {
            case .signIn(let model): SignInView(model: model)
            case .home(let home): HomeView(app: app, home: home)
            }
        }
        .onChange(of: scenePhase) { _, phase in
            if case .home(let home) = app.screen, phase != .inactive { home.setForeground(phase == .active) }
            if phase == .active { Task { await app.resume() } }
        }
        .task {
            // The first path is the network as it is at launch, not a change.
            var first = true
            for await _ in NetworkChanges.stream() {
                if first { first = false } else { await app.resume() }
            }
        }
    }
}

/// The phone's network paths as they change: Wi-Fi to cellular, and so on.
enum NetworkChanges {
    static func stream() -> AsyncStream<Void> {
        AsyncStream { continuation in
            let monitor = NWPathMonitor()
            monitor.pathUpdateHandler = { _ in continuation.yield() }
            monitor.start(queue: DispatchQueue(label: "dev.guild.mobile.network"))
            continuation.onTermination = { _ in monitor.cancel() }
        }
    }
}

/// How the link to the cloud is doing, over the top of Home; nothing while all is well.
struct ConnectionBanner: View {
    let state: ConnectionState

    var body: some View {
        if let text = state.banner {
            Label(text, systemImage: state == .githubUnreachable ? "exclamationmark.triangle" : "arrow.triangle.2.circlepath")
                .font(.footnote)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
                .background(state == .githubUnreachable ? Color.orange.opacity(0.25) : Color.secondary.opacity(0.15))
        }
    }
}
