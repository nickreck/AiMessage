import XCTest
@testable import GuildMobileKit

@MainActor
final class ReloaderTests: XCTestCase {
    func testRequestsDuringAReloadCostExactlyOneMore() async throws {
        var runs = 0
        var reloader: Reloader!
        reloader = Reloader {
            runs += 1
            // Events arriving while the first reload runs.
            if runs == 1 {
                reloader.request()
                reloader.request()
            }
        }
        reloader.request()
        reloader.request() // before the first reload started: it will see the newest state anyway
        await reloader.running?.value
        XCTAssertEqual(runs, 2)
        XCTAssertNil(reloader.running)

        reloader.request()
        await reloader.running?.value
        XCTAssertEqual(runs, 3, "a later request runs again")
    }
}
