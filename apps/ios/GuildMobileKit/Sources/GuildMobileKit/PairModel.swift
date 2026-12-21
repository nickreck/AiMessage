import AgentKit
import Foundation
import Observation

/// Redeems a pairing link with the Mac: the link, this phone's name and the GitHub token.
typealias Pairer = @Sendable (PairingLink, String, String) async throws -> RemotePairResult

/// The pairing screen: a pairing link from the Mac's QR code, scanned, pasted or opened from
/// outside the app, redeemed for a device token that goes to the Keychain.
///
/// Pairing sends the GitHub token to the addresses in the link, and the pin comes from the same
/// link, so a link never pairs by itself: it waits in `pending` until the person confirms it.
@MainActor
@Observable
public final class PairModel {
    /// What the person pasted.
    public var linkText = ""
    /// A link waiting for the person to confirm it; nothing has been sent for it.
    public private(set) var pending: PairingLink?
    public private(set) var pairing = false
    public private(set) var error: String?
    /// Why the person is here again, e.g. "This phone was disconnected. Pair again."; nil the first time.
    public let notice: String?

    @ObservationIgnored private let credentials: CredentialStore
    @ObservationIgnored private let githubToken: String
    @ObservationIgnored private let deviceName: String
    @ObservationIgnored private let pair: Pairer
    /// Runs once the pairing is stored.
    @ObservationIgnored var onPaired: () -> Void = {}
    /// Runs when the Mac refuses the GitHub token: the person signs in again.
    @ObservationIgnored var onRefused: (RemoteAuthPart) -> Void = { _ in }

    init(credentials: CredentialStore, githubToken: String, deviceName: String, notice: String?, pair: @escaping Pairer) {
        self.credentials = credentials
        self.githubToken = githubToken
        self.deviceName = deviceName
        self.notice = notice
        self.pair = pair
    }

    /// Checks the pasted link and asks to confirm it.
    public func reviewPastedLink() { review(linkText) }

    /// Checks a link, scanned, pasted or opened from outside, and asks to confirm it. An invalid
    /// link shows why; nothing is sent either way.
    public func review(_ text: String) {
        guard !pairing else { return }
        do {
            pending = try PairingLink(text)
            error = nil
        } catch {
            pending = nil
            self.error = MacConnection.text(error)
        }
    }

    /// What the confirmation asks, naming where the GitHub token would go.
    public var confirmation: String? {
        guard let pending, let first = pending.hosts.first else { return nil }
        let others = pending.hosts.count - 1
        let place = others == 0 ? first : "\(first) (and \(others) other address\(others == 1 ? "" : "es"))"
        return "Connect to \(place)? Only continue if you just made this code on your own Mac."
    }

    public func cancelPending() { pending = nil }

    /// Pairs with the confirmed link. A GitHub token the Mac refuses sends the person back to
    /// sign in; any other failure is shown here.
    public func confirm() async {
        guard let link = pending, !pairing else { return }
        pending = nil
        pairing = true
        defer { pairing = false }
        do {
            let result = try await pair(link, deviceName, githubToken)
            let mac = PairedMac(hosts: link.hosts, port: link.port, fingerprint: link.fingerprint,
                                deviceID: result.deviceID, githubLogin: result.githubLogin)
            try credentials.savePairing(mac, deviceToken: result.token)
            error = nil
            linkText = ""
            onPaired()
        } catch RemoteError.unauthorized(.github) {
            onRefused(.github)
        } catch RemoteError.unreachable {
            error = Self.unreachable
        } catch {
            self.error = MacConnection.text(error)
        }
    }

    static let unreachable = "Can't reach your Mac. Check that it is awake, that Remote access is on, "
        + "and that this phone is on the same network or on Tailscale."
}

extension PairModel: @MainActor SecretRedacting {
    /// A pasted link carries the one-time pairing code.
    public var redactedFields: [(String, Any)] {
        [("linkText", redacted(linkText)), ("pending", pending as Any), ("pairing", pairing), ("error", error as Any),
         ("githubToken", redacted(githubToken))]
    }
}
