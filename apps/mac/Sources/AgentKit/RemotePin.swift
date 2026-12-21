import CryptoKit
import Foundation
import Security

/// Certificate pinning for the Mac's self-signed remote listener: a connection is trusted only
/// when the leaf certificate is the one the phone paired with. System trust is never consulted.
public enum RemotePin {
    /// The SHA-256 of a DER certificate, as 64 lowercase hex characters.
    public static func fingerprint(ofDER der: Data) -> String {
        SHA256.hash(data: der).map { String(format: "%02x", $0) }.joined()
    }

    /// Whether the DER leaf certificate hashes to pin.
    public static func accepts(leafDER der: Data, pin: String) -> Bool {
        fingerprint(ofDER: der) == pin.lowercased()
    }

    /// Whether the server's leaf certificate hashes to pin. A trust with no certificates fails.
    public static func accepts(_ trust: SecTrust, pin: String) -> Bool {
        guard let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate], let leaf = chain.first
        else { return false }
        return accepts(leafDER: SecCertificateCopyData(leaf) as Data, pin: pin)
    }
}

/// Answers every server-trust challenge of a URLSession with the pin, and nothing else.
final class RemotePinningDelegate: NSObject, URLSessionDelegate, Sendable {
    let pin: String

    init(pin: String) { self.pin = pin }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge)
        async -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        Self.answer(challenge, pin: pin)
    }

    static func answer(_ challenge: URLAuthenticationChallenge, pin: String)
        -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        let space = challenge.protectionSpace
        guard space.authenticationMethod == NSURLAuthenticationMethodServerTrust else {
            // The listener asks for nothing else; refuse rather than hand over a credential.
            return (.cancelAuthenticationChallenge, nil)
        }
        guard let trust = space.serverTrust, RemotePin.accepts(trust, pin: pin) else {
            return (.cancelAuthenticationChallenge, nil)
        }
        return (.useCredential, URLCredential(trust: trust))
    }
}
