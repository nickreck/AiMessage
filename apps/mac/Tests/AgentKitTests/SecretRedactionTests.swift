import Foundation
import XCTest
@testable import AgentKit

final class SecretRedactionTests: XCTestCase {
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

    func testACloudClientNeverPrintsItsToken() throws {
        let client = try XCTUnwrap(CloudClient(baseURL: "https://d111.cloudfront.net", token: "ghu_SECRET"))
        assertHides(["ghu_SECRET"], shows: ["d111.cloudfront.net"], in: client)
        XCTAssertEqual(client.description, #"CloudClient(baseURL: https://d111.cloudfront.net, token: <redacted>)"#)
    }

    func testTokensNeverPrintEitherToken() {
        let tokens = GitHubTokens(accessToken: "ghu_SECRET", refreshToken: "ghr_SECRET",
                                  expiresAt: Date(timeIntervalSince1970: 1_800_000_000))
        assertHides(["ghu_SECRET", "ghr_SECRET"], shows: ["2027-01-15"], in: tokens)
        XCTAssertTrue(GitHubTokens(accessToken: "ghu_SECRET").description.contains("refreshToken: <none>"))
    }

    func testADeviceCodeNeverPrintsWhatTheAppPollsWith() {
        let code = GitHubDeviceCode(deviceCode: "device-code-SECRET", userCode: "ABCD-1234",
                                    verificationURI: URL(string: "https://github.com/login/device")!,
                                    expiresIn: 900, interval: 5)
        assertHides(["device-code-SECRET"], shows: ["ABCD-1234", "github.com/login/device"], in: code)
    }

    func testRedactionDoesNotChangeEquality() {
        let a = GitHubTokens(accessToken: "one")
        let b = GitHubTokens(accessToken: "two")
        XCTAssertNotEqual(a, b)
        XCTAssertEqual(a.description, b.description)
    }
}
