import XCTest
@testable import AgentKit

final class SplitPairingTests: XCTestCase {
    private let all: (String) -> Bool = { _ in true }

    func testWorkPairNeedsBothRolesAndPutsTheManagerFirst() {
        XCTAssertEqual(SplitPairing.workPair([("w", "worker"), ("m", "manager")]), ["m", "w"])
        XCTAssertNil(SplitPairing.workPair([("m", "manager")]))
        XCTAssertNil(SplitPairing.workPair([("w", "worker"), ("q", "quick")]))
        XCTAssertNil(SplitPairing.workPair([]))
    }

    func testPartnerOfEitherSideOfAPair() {
        let pairs = [["a", "b"]]
        XCTAssertEqual(SplitPairing.partner(of: "a", in: pairs, enabled: true, exists: all), "b")
        XCTAssertEqual(SplitPairing.partner(of: "b", in: pairs, enabled: true, exists: all), "a")
        XCTAssertNil(SplitPairing.partner(of: "c", in: pairs, enabled: true, exists: all))
        XCTAssertNil(SplitPairing.partner(of: nil, in: pairs, enabled: true, exists: all))
    }

    func testSwitchedOffShowsNoPartnerButStillCanSplit() {
        let pairs = [["a", "b"]]
        XCTAssertNil(SplitPairing.partner(of: "a", in: pairs, enabled: false, exists: all))
        XCTAssertTrue(SplitPairing.canSplit(open: "a", in: pairs, exists: all))
    }

    func testAPairWithAMissingSessionIsNoPair() {
        let pairs = [["a", "b"]]
        XCTAssertNil(SplitPairing.partner(of: "a", in: pairs, enabled: true, exists: { $0 == "a" }))
        XCTAssertFalse(SplitPairing.canSplit(open: "a", in: pairs, exists: { $0 == "a" }))
        XCTAssertEqual(SplitPairing.pruned(["a", "b"], exists: { $0 == "a" }), [])
        XCTAssertEqual(SplitPairing.pruned(["a", "b"], exists: all), ["a", "b"])
    }

    func testTheFirstPairHoldingTheSessionWins() {
        // A compare pair and a work pair never share a session, but the lookup must not mix them up.
        let pairs = [["c1", "c2"], ["m", "w"]]
        XCTAssertEqual(SplitPairing.pair(containing: "w", in: pairs, enabled: true, exists: all), ["m", "w"])
        XCTAssertEqual(SplitPairing.pair(containing: "c2", in: pairs, enabled: true, exists: all), ["c1", "c2"])
    }

    func testMalformedPairsAreIgnored() {
        XCTAssertNil(SplitPairing.partner(of: "a", in: [["a"]], enabled: true, exists: all))
        XCTAssertNil(SplitPairing.partner(of: "a", in: [[]], enabled: true, exists: all))
    }
}
