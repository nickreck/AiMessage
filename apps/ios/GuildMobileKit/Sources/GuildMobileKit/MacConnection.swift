import AgentKit
import Foundation
import Observation

/// Waits between reconnects. The app sleeps; tests record the wait and return at once.
public typealias Wait = @Sendable (Duration) async throws -> Void

/// How the phone's link to the Mac is doing, for the banner over every screen.
public enum ConnectionState: Equatable, Sendable {
    case connecting
    case connected
    case reconnecting
    /// The Mac answers but cannot ask GitHub whether the sign-in is still good.
    case githubUnreachable

    /// What the banner says; nil when all is well.
    public var banner: String? {
        switch self {
        case .connecting: return "Connecting to your Mac…"
        case .connected: return nil
        case .reconnecting: return "Reconnecting to your Mac…"
        case .githubUnreachable: return RemoteError.githubUnreachable.errorDescription
        }
    }
}

/// One event from the Mac's stream ("hello", "work", "chat", ...) and its data.
public struct MacEvent {
    public let type: String
    public let data: JSON

    init?(_ payload: Data) {
        guard let event = (try? JSONSerialization.jsonObject(with: payload)) as? JSON else { return nil }
        type = event.str("type")
        data = event.obj("data")
    }
}

/// A view model that follows the Mac's events while it is alive.
@MainActor
protocol MacEventReceiver: AnyObject {
    func receive(_ event: MacEvent)
}

/// The phone's link to its paired Mac: requests, what a failure means, and the event stream that
/// keeps the screens current.
@MainActor
@Observable
public final class MacConnection {
    public private(set) var state: ConnectionState = .connecting

    @ObservationIgnored let transport: any DaemonTransport
    @ObservationIgnored private let wait: Wait
    /// Runs once, on the first 401: the part says which sign-in to redo.
    @ObservationIgnored var onRefused: (RemoteAuthPart) -> Void = { _ in }
    @ObservationIgnored private var backoff = RemoteBackoff()
    /// The task reading the event stream; internal so tests can wait for it to end.
    @ObservationIgnored private(set) var listener: Task<Void, Never>?
    @ObservationIgnored private var receivers: [WeakReceiver] = []
    /// Set once the Mac refused a sign-in or the app let go of this connection: nothing it does
    /// afterwards sends the person anywhere.
    @ObservationIgnored private var stopped = false

    init(transport: any DaemonTransport, wait: @escaping Wait) {
        self.transport = transport
        self.wait = wait
    }

    // MARK: Requests

    /// Sends a request and returns its JSON object; an empty body reads as an empty object.
    func json(_ method: String, _ path: String, _ body: sending JSON? = nil) async throws -> JSON {
        let data = try await transport.call(method, path, body)
        if data.isEmpty { return [:] }
        return try JSONSerialization.jsonObject(with: data) as? JSON ?? [:]
    }

    /// The words to show for a failed request. A refused sign-in also sends the person back to
    /// sign in or pair; a Mac that can't reach GitHub shows in the banner as well.
    func explain(_ error: Error) -> String {
        switch error {
        case RemoteError.unauthorized(let part): refuse(part)
        case RemoteError.githubUnreachable: state = .githubUnreachable
        default: break
        }
        return Self.text(error)
    }

    static func text(_ error: Error) -> String {
        (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
    }

    private func refuse(_ part: RemoteAuthPart) {
        guard !stopped else { return }
        stop()
        onRefused(part)
    }

    // MARK: Events

    func register(_ receiver: MacEventReceiver) {
        receivers.removeAll { $0.value == nil }
        receivers.append(WeakReceiver(value: receiver))
    }

    /// Starts following the Mac's events.
    public func start() {
        guard listener == nil, !stopped else { return }
        listener = Task { await self.listen() }
    }

    /// Drops the stream and opens a new one at once: the app came back to the foreground or the
    /// network changed, so the old connection may be dead without knowing it.
    public func reconnect() {
        guard !stopped else { return }
        listener?.cancel()
        listener = nil
        backoff.reset()
        state = .connecting
        start()
    }

    /// Lets go of the Mac for good: no more events, and no more sending the person anywhere.
    public func stop() {
        stopped = true
        listener?.cancel()
        listener = nil
    }

    /// Reads the event stream until it is cancelled or the Mac refuses a sign-in. The transport
    /// retries drops by itself; a stream that ends anyway is opened again after a backoff that
    /// starts over once an event gets through.
    func listen() async {
        while !Task.isCancelled {
            guard await follow(transport.events()) == .ended else { return }
            state = .reconnecting
            do { try await wait(backoff.next()) } catch { return }
        }
    }

    private enum StreamEnd { case ended, refused, cancelled }

    private func follow(_ stream: AsyncStream<Data>) async -> StreamEnd {
        for await payload in stream {
            if Task.isCancelled { return .cancelled }
            guard let event = MacEvent(payload) else { continue }
            switch event.type {
            case RemoteError.eventType:
                guard let error = RemoteError(event: payload) else { continue }
                _ = explain(error)
                if case .unauthorized = error { return .refused }
            case "_disconnected":
                state = .reconnecting
            default:
                backoff.reset()
                state = .connected
                receivers.forEach { $0.value?.receive(event) }
            }
        }
        return Task.isCancelled ? .cancelled : .ended
    }
}

private struct WeakReceiver {
    weak var value: (any MacEventReceiver)?
}
