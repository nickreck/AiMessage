import AgentKit
import Foundation
import Observation

/// Redeems a pairing link with the Mac: the link, this phone's name and the GitHub token.
public typealias Pairer = @Sendable (PairingLink, String, String) async throws -> RemotePairResult

/// The pairing screen: a pairing link from the Mac's QR code, scanned or pasted, redeemed for a
/// device token that goes to the Keychain.
@MainActor
@Observable
public final class PairModel {
    /// What the person pasted.
    public var linkText = ""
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

    /// Pairs with the link that was pasted.
    public func pairWithPastedLink() async { await pair(with: linkText) }

    /// Pairs with a link, scanned or pasted. A GitHub token the Mac refuses sends the person
    /// back to sign in; any other failure is shown here.
    public func pair(with text: String) async {
        guard !pairing else { return }
        let link: PairingLink
        do {
            link = try PairingLink(text)
        } catch {
            self.error = MacConnection.text(error)
            return
        }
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
        [("linkText", redacted(linkText)), ("pairing", pairing), ("error", error as Any), ("githubToken", redacted(githubToken))]
    }
}
