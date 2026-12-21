import Foundation
import Security
import XCTest
@testable import AgentKit

final class RemotePinTests: XCTestCase {
    /// A self-signed P-256 certificate made with openssl for this test (its key was thrown away).
    private static let der = Data(base64Encoded: """
        MIIBGDCBwAIJAPkiNSAl6ZqYMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMCmd1aWxkLXRlc3QwHhcNMjYxMjIxMTUwNTM0WhcNMzYx\
        MjE4MTUwNTM0WjAVMRMwEQYDVQQDDApndWlsZC10ZXN0MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE2Brl09AH/r9qjStFJkI1\
        rODLXUrN0sYJ2I1nXe8vrdK/dCm05CTdDGRBa9KaDdCkwbkVEFoS7qySmINwQGVv9zAKBggqhkjOPQQDAgNHADBEAiB5Vki2wt7Y\
        l7BN1c3tUvIjZLnnhJ/PK2U0ZKqAgZgQAAIgLCwOOlmdkEE9cmz3FGlNLPWx04AZENH1Nfc3vWnwp+Q=
        """)!
    /// `shasum -a 256` of the certificate's DER bytes.
    private static let pin = "bd0de1c3747f0a5981de5dc4b6c31bd8d71290e68dfac26392fe4a1c4cde0362"
    private static let otherPin = String(repeating: "0", count: 64)

    private func trust() throws -> SecTrust {
        let cert = try XCTUnwrap(SecCertificateCreateWithData(nil, Self.der as CFData))
        var trust: SecTrust?
        XCTAssertEqual(SecTrustCreateWithCertificates(cert, SecPolicyCreateSSL(true, "mac.local" as CFString), &trust),
                       errSecSuccess)
        return try XCTUnwrap(trust)
    }

    func testFingerprintIsTheLowercaseHexSHA256OfTheDER() {
        XCTAssertEqual(RemotePin.fingerprint(ofDER: Self.der), Self.pin)
    }

    func testAcceptsOnlyTheMatchingLeaf() {
        XCTAssertTrue(RemotePin.accepts(leafDER: Self.der, pin: Self.pin))
        XCTAssertTrue(RemotePin.accepts(leafDER: Self.der, pin: Self.pin.uppercased()))
        XCTAssertFalse(RemotePin.accepts(leafDER: Self.der, pin: Self.otherPin))
        XCTAssertFalse(RemotePin.accepts(leafDER: Self.der, pin: ""))
        var tampered = Self.der
        tampered[tampered.count - 1] ^= 1
        XCTAssertFalse(RemotePin.accepts(leafDER: tampered, pin: Self.pin))
    }

    func testChecksTheServerTrustsLeafEvenThoughNoSystemAuthorityTrustsIt() throws {
        let trust = try trust()
        XCTAssertFalse(SecTrustEvaluateWithError(trust, nil), "the fixture must be untrusted by the system")
        XCTAssertTrue(RemotePin.accepts(trust, pin: Self.pin))
        XCTAssertFalse(RemotePin.accepts(trust, pin: Self.otherPin))
    }

    func testTheDelegateUsesThePinnedTrustAndCancelsEverythingElse() throws {
        let trust = try trust()
        let accepted = RemotePinningDelegate.answer(challenge(NSURLAuthenticationMethodServerTrust, trust), pin: Self.pin)
        XCTAssertEqual(accepted.0, .useCredential)
        XCTAssertNotNil(accepted.1)

        let refused = RemotePinningDelegate.answer(challenge(NSURLAuthenticationMethodServerTrust, trust), pin: Self.otherPin)
        XCTAssertEqual(refused.0, .cancelAuthenticationChallenge)
        XCTAssertNil(refused.1)

        let other = RemotePinningDelegate.answer(challenge(NSURLAuthenticationMethodHTTPBasic, nil), pin: Self.pin)
        XCTAssertEqual(other.0, .cancelAuthenticationChallenge)
    }

    private func challenge(_ method: String, _ trust: SecTrust?) -> URLAuthenticationChallenge {
        let space = TrustSpace(host: "mac.local", port: 7787, protocol: "https", realm: nil, authenticationMethod: method)
        space.trust = trust
        return URLAuthenticationChallenge(protectionSpace: space, proposedCredential: nil, previousFailureCount: 0,
                                          failureResponse: nil, error: nil, sender: NoSender())
    }
}

/// A protection space that carries a chosen server trust, as URLSession's own do.
private final class TrustSpace: URLProtectionSpace, @unchecked Sendable {
    var trust: SecTrust?
    override var serverTrust: SecTrust? { trust }
}

private final class NoSender: NSObject, URLAuthenticationChallengeSender {
    func use(_ credential: URLCredential, for challenge: URLAuthenticationChallenge) {}
    func continueWithoutCredential(for challenge: URLAuthenticationChallenge) {}
    func cancel(_ challenge: URLAuthenticationChallenge) {}
}
