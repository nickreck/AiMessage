import XCTest
@testable import AgentKit

final class RemotePairingLinkTests: XCTestCase {
    private let fp = String(repeating: "ab", count: 32)

    private func link(_ query: String) -> String { "guild://pair?\(query)" }

    private func valid(except key: String? = nil, _ replacement: String? = nil) -> String {
        let fields = [("v", "1"), ("code", "MFRGGZDFMZTWQ2LK"), ("fp", fp), ("port", "7787"),
                      ("h", "mac.local,192.168.1.5,fd7a:115c:a1e0::1")]
        return link(fields.compactMap { name, value in
            guard name == key else { return "\(name)=\(value)" }
            return replacement.map { "\(name)=\($0)" }
        }.joined(separator: "&"))
    }

    private func assertInvalid(_ text: String, _ expected: PairingLink.Invalid,
                               file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertThrowsError(try PairingLink(text), file: file, line: line) { error in
            XCTAssertEqual(error as? PairingLink.Invalid, expected, text, file: file, line: line)
        }
    }

    func testAcceptsAValidLinkAndKeepsTheHostOrder() throws {
        let parsed = try PairingLink(valid())
        XCTAssertEqual(parsed.code, "MFRGGZDFMZTWQ2LK")
        XCTAssertEqual(parsed.fingerprint, fp)
        XCTAssertEqual(parsed.port, 7787)
        XCTAssertEqual(parsed.hosts, ["mac.local", "192.168.1.5", "fd7a:115c:a1e0::1"])
    }

    func testLowercasesTheFingerprintAndDropsBlankHostsAndSurroundingSpace() throws {
        let text = "  guild://PAIR?v=1&code=C&fp=\(fp.uppercased())&port=1&h=,a.local,,%20b.local%20,\n"
        let parsed = try PairingLink(text)
        XCTAssertEqual(parsed.fingerprint, fp)
        XCTAssertEqual(parsed.hosts, ["a.local", "b.local"])
        XCTAssertEqual(parsed.port, 1)
    }

    func testRejectsAnotherSchemeOrAction() {
        assertInvalid(valid().replacingOccurrences(of: "guild://", with: "https://"), .notPairingLink)
        assertInvalid(valid().replacingOccurrences(of: "guild://pair", with: "guild://open"), .notPairingLink)
        assertInvalid("", .notPairingLink)
        assertInvalid("not a link at all", .notPairingLink)
    }

    func testRejectsAMissingOrOtherVersion() {
        assertInvalid(valid(except: "v"), .unsupportedVersion)
        assertInvalid(valid(except: "v", "2"), .unsupportedVersion)
    }

    func testRejectsAMissingCode() {
        assertInvalid(valid(except: "code"), .missingCode)
        assertInvalid(valid(except: "code", ""), .missingCode)
    }

    func testRejectsAMissingFingerprint() {
        assertInvalid(valid(except: "fp"), .missingFingerprint)
        assertInvalid(valid(except: "fp", ""), .missingFingerprint)
    }

    func testRejectsAMalformedFingerprint() {
        for bad in [String(fp.dropLast()), fp + "a", String(repeating: "g", count: 64),
                    String(repeating: "ab:", count: 32).dropLast().description, "zz"] {
            assertInvalid(valid(except: "fp", bad), .badFingerprint)
        }
    }

    func testRejectsAMissingOrOutOfRangePort() {
        for bad: String? in [nil, "", "0", "65536", "-1", "http"] {
            assertInvalid(valid(except: "port", bad), .badPort)
        }
    }

    func testRejectsAnEmptyHostList() {
        assertInvalid(valid(except: "h"), .noHosts)
        assertInvalid(valid(except: "h", ""), .noHosts)
        assertInvalid(valid(except: "h", ",%20,"), .noHosts)
    }

    func testEveryProblemHasAPlainMessage() {
        let all: [PairingLink.Invalid] = [.notPairingLink, .unsupportedVersion, .missingCode, .missingFingerprint,
                                          .badFingerprint, .badPort, .noHosts]
        for problem in all {
            XCTAssertFalse(problem.localizedDescription.isEmpty)
            XCTAssertFalse(problem.localizedDescription.contains("fingerprint"), "\(problem) is too technical")
        }
    }
}
