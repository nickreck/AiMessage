import CoreGraphics
import CoreImage
import Foundation

/// What the Mac's Settings > Remote access pane shows and does: the remote status, the paired
/// phones and the live pairing code, kept in step with the daemon over the local routes
/// (GET/POST /v1/remote, POST /v1/remote/pairing, GET /v1/remote/devices, DELETE /v1/remote/devices/{id}).
///
/// The pairing code and its link are secrets: they are held only while valid, never cached or logged.
@MainActor
public final class RemoteAccessController: ObservableObject {
    @Published public private(set) var status: RemoteStatus?
    @Published public private(set) var devices: [RemoteDevice] = []
    /// The live pairing code; nil before one is made, once a phone has used it and after it expires.
    @Published public private(set) var pairing: RemotePairingCode?
    /// Why the last action failed, in the daemon's words; cleared when the next action starts.
    @Published public private(set) var error = ""

    private let transport: DaemonTransport
    private let now: @Sendable () -> Date
    private var expiry: Task<Void, Never>?
    private var watcher: Task<Void, Never>?

    public init(transport: DaemonTransport, now: @escaping @Sendable () -> Date = { Date() }) {
        self.transport = transport
        self.now = now
    }

    /// The port as the pane's field shows it: the daemon's port, or empty before the status is loaded.
    public var portText: String { status.map { String($0.port) } ?? "" }

    // MARK: Reading

    /// Reads the status and the paired phones. A failure is shown as the error.
    public func load() async {
        error = ""
        await run {
            try await self.loadStatus()
            try await self.loadDevices()
        }
    }

    /// Keeps the device list current: the daemon says so on its event stream when a phone pairs or is
    /// revoked, and a reconnect (hello) reloads everything. Starts once; the stream lives as long as
    /// the controller, because an event stream cannot be closed from outside.
    public func startWatching() {
        guard watcher == nil else { return }
        let events = transport.events()
        watcher = Task { [weak self] in
            for await data in events {
                guard let self else { return }
                switch ((try? JSONSerialization.jsonObject(with: data)) as? JSON)?.str("type") {
                case "remote_devices": await self.refreshDevices()
                case "hello": await self.load()
                default: break
                }
            }
        }
    }

    /// Stops watching events, so a test can end the stream's reader.
    public func stopWatching() {
        watcher?.cancel()
        watcher = nil
    }

    private func refreshDevices() async {
        await run { try await self.loadDevices() }
    }

    private func loadStatus() async throws {
        let data = try await transport.get("/v1/remote")
        apply(try JSONDecoder().decode(RemoteStatus.self, from: data))
    }

    private func loadDevices() async throws {
        struct List: Decodable { var devices: [RemoteDevice]? }
        let data = try await transport.get("/v1/remote/devices")
        let next = try JSONDecoder().decode(List.self, from: data).devices ?? []
        // A new phone means the code was used.
        if !Set(next.map(\.id)).subtracting(devices.map(\.id)).isEmpty { dropPairing() }
        devices = next
    }

    private func apply(_ next: RemoteStatus) {
        status = next
        if !next.listening { dropPairing() }
    }

    // MARK: Changing

    /// Turns remote access on or off.
    public func setEnabled(_ enabled: Bool) async {
        await update(["enabled": enabled])
    }

    /// Moves the listener to another port; 0 lets the Mac pick a free one.
    public func setPort(_ port: Int) async {
        await update(["port": port])
    }

    /// Lets one more GitHub account use a paired phone. The accounts already allowed stay, so an
    /// account that was only allowed by default (the Mac's own) is kept.
    public func addLogin(_ login: String) async {
        let login = login.trimmingCharacters(in: .whitespacesAndNewlines)
        // Without the current list the new one would drop the default account.
        if status == nil { await load() }
        guard let current = status?.allowedLogins else { return }
        guard !login.isEmpty, !current.contains(where: { $0.caseInsensitiveCompare(login) == .orderedSame }) else { return }
        await update(["github_logins": current + [login]])
    }

    /// Stops one GitHub account from using a paired phone. The last one stays: with none listed the
    /// daemon would fall back to the Mac's own account, which is not what the person asked for.
    public func removeLogin(_ login: String) async {
        let rest = (status?.allowedLogins ?? []).filter { $0.caseInsensitiveCompare(login) != .orderedSame }
        guard !rest.isEmpty else {
            error = "At least one GitHub account has to stay allowed."
            return
        }
        await update(["github_logins": rest])
    }

    private func update(_ change: [String: any Sendable]) async {
        error = ""
        await run {
            let data = try await self.transport.post("/v1/remote", change)
            self.apply(try JSONDecoder().decode(RemoteStatus.self, from: data))
        }
    }

    // MARK: Pairing and devices

    /// Makes a new pairing code, which replaces the last one. The daemon refuses while it is not listening.
    public func makePairing() async {
        error = ""
        await run {
            let data = try await self.transport.post("/v1/remote/pairing", nil)
            let code = try JSONDecoder().decode(RemotePairingCode.self, from: data)
            self.dropPairing()
            self.pairing = code
            self.expire(code)
        }
    }

    /// Cuts a phone off for good; it has to pair again.
    public func revoke(_ device: RemoteDevice) async {
        error = ""
        await run {
            _ = try await self.transport.delete("/v1/remote/devices/\(device.id)")
            try await self.loadDevices()
        }
    }

    private func dropPairing() {
        expiry?.cancel()
        expiry = nil
        pairing = nil
    }

    private func expire(_ code: RemotePairingCode) {
        guard let at = SessionOrder.date(code.expiresAt) else { return }
        expiry = Task { [weak self, now] in
            let wait = at.timeIntervalSince(now())
            if wait > 0 { try? await Task.sleep(for: .seconds(wait)) }
            guard !Task.isCancelled else { return }
            self?.dropPairing()
        }
    }

    private func run(_ work: @MainActor () async throws -> Void) async {
        do { try await work() } catch {
            self.error = (error as? DaemonError)?.description ?? error.localizedDescription
        }
    }
}

/// A QR code for a piece of text.
public enum QRCode {
    /// The code as a white-backed image with a quiet border, each square `scale` pixels wide; nil
    /// for text a QR code cannot hold.
    public static func image(for text: String, scale: Int = 8) -> CGImage? {
        guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
        filter.setValue(Data(text.utf8), forKey: "inputMessage")
        filter.setValue("M", forKey: "inputCorrectionLevel")
        guard let code = filter.outputImage else { return nil }
        let size = code.extent.integral
        let sized = code.samplingNearest().transformed(by: CGAffineTransform(scaleX: CGFloat(scale), y: CGFloat(scale)))
        let border = CGFloat(scale * 4)
        let canvas = CGRect(x: sized.extent.minX - border, y: sized.extent.minY - border,
                            width: size.width * CGFloat(scale) + 2 * border, height: size.height * CGFloat(scale) + 2 * border)
        let white = CIImage(color: .white).cropped(to: canvas)
        return CIContext().createCGImage(sized.composited(over: white), from: canvas)
    }
}
