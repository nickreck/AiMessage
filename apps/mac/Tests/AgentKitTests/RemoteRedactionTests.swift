import Foundation
import XCTest
@testable import AgentKit

final class RemoteRedactionTests: XCTestCase {
    private static let fp = String(repeating: "ef", count: 32)

    /// Every way a value can end up in a log or a test failure.
    private func printed(_ value: Any) -> [String] {
        var dumped = ""
        dump(value, to: &dumped)
        return [String(describing: value), String(reflecting: value), "\(value)", dumped,
                String(describing: [value]), String(describing: Optional(value))]
    }

    private func assertHides(_ secrets: [String], shows visible: [String], in value: Any,
                             file: StaticString = #filePath, line: UInt = #line) {
        for text in printed(value) {
            for secret in secrets {
                XCTAssertFalse(text.contains(secret), "printed a secret: \(text)", file: file, line: line)
            }
            XCTAssertTrue(text.contains("<redacted>"), text, file: file, line: line)
            for field in visible {
                XCTAssertTrue(text.contains(field), "\(field) is missing from \(text)", file: file, line: line)
            }
        }
    }

    func testAPairResultNeverPrintsItsDeviceToken() {
        let result = RemotePairResult(deviceID: "d1", token: "device-token-SECRET", githubLogin: "octo")
        assertHides(["device-token-SECRET"], shows: ["d1", "octo"], in: result)
        XCTAssertEqual(result.description, #"RemotePairResult(deviceID: "d1", githubLogin: "octo", token: <redacted>)"#)
    }

    func testAClientNeverPrintsItsTokens() {
        let client = RemoteDaemonClient(hosts: ["mac.local"], port: 7787, deviceToken: "device-token-SECRET",
                                        githubToken: "gho_SECRET", fingerprint: Self.fp)
        assertHides(["device-token-SECRET", "gho_SECRET"], shows: ["mac.local", "7787", Self.fp], in: client)
    }

    func testAPairingClientShowsItHasNoDeviceToken() {
        let client = RemoteDaemonClient(hosts: ["mac.local"], port: 7787, deviceToken: "", githubToken: "gho_SECRET",
                                        fingerprint: Self.fp)
        XCTAssertTrue(client.description.contains("deviceToken: <none>"), client.description)
        XCTAssertTrue(client.description.contains("githubToken: <redacted>"), client.description)
    }

    func testPairingCodesAndLinksNeverPrintTheCode() throws {
        let url = "guild://pair?v=1&code=PAIRCODESECRET&fp=\(Self.fp)&port=7787&h=mac.local"
        let code = RemotePairingCode(code: "PAIRCODESECRET", expiresAt: "2026-12-21T10:05:00Z", fingerprint: Self.fp,
                                     port: 7787, hosts: ["mac.local"], url: url)
        assertHides(["PAIRCODESECRET"], shows: ["2026-12-21T10:05:00Z", "mac.local"], in: code)
        assertHides(["PAIRCODESECRET"], shows: [Self.fp, "mac.local"], in: try PairingLink(url))
    }

    func testADeviceCodeNeverPrintsWhatTheAppPollsWith() {
        let code = GitHubDeviceCode(deviceCode: "device-code-SECRET", userCode: "ABCD-1234",
                                    verificationURI: URL(string: "https://github.com/login/device")!,
                                    expiresIn: 900, interval: 5)
        assertHides(["device-code-SECRET"], shows: ["ABCD-1234", "github.com/login/device"], in: code)
    }

    func testRedactionDoesNotChangeEquality() {
        let a = RemotePairResult(deviceID: "d1", token: "one", githubLogin: "octo")
        let b = RemotePairResult(deviceID: "d1", token: "two", githubLogin: "octo")
        XCTAssertNotEqual(a, b)
        XCTAssertEqual(a.description, b.description)
    }
}
