import XCTest
@testable import AgentKit

final class ChatScrollTests: XCTestCase {
    func testAwayOnlyPastTheDistance() {
        XCTAssertFalse(ChatScroll.isAway(contentHeight: 2000, offsetY: 1300, containerHeight: 600))
        XCTAssertTrue(ChatScroll.isAway(contentHeight: 2000, offsetY: 1000, containerHeight: 600))
    }

    func testNoPageWhileTheLayoutMovesOnItsOwn() {
        let edge = ChatScroll.edgeToLoad(offsetY: 0, contentHeight: 5000, containerHeight: 600,
                                         userScrolling: false, hasOlder: true, hasNewer: true, paging: false)
        XCTAssertNil(edge)
    }

    func testOlderPageNearTheTop() {
        let edge = ChatScroll.edgeToLoad(offsetY: 120, contentHeight: 5000, containerHeight: 600,
                                         userScrolling: true, hasOlder: true, hasNewer: false, paging: false)
        XCTAssertEqual(edge, .older)
    }

    func testNewerPageNearTheBottom() {
        let edge = ChatScroll.edgeToLoad(offsetY: 4300, contentHeight: 5000, containerHeight: 600,
                                         userScrolling: true, hasOlder: false, hasNewer: true, paging: false)
        XCTAssertEqual(edge, .newer)
    }

    func testNothingWhilePagingOrWithNoMorePages() {
        XCTAssertNil(ChatScroll.edgeToLoad(offsetY: 0, contentHeight: 5000, containerHeight: 600,
                                           userScrolling: true, hasOlder: true, hasNewer: true, paging: true))
        XCTAssertNil(ChatScroll.edgeToLoad(offsetY: 0, contentHeight: 5000, containerHeight: 600,
                                           userScrolling: true, hasOlder: false, hasNewer: false, paging: false))
    }

    func testMiddleOfTheThreadLoadsNothing() {
        XCTAssertNil(ChatScroll.edgeToLoad(offsetY: 2000, contentHeight: 5000, containerHeight: 600,
                                           userScrolling: true, hasOlder: true, hasNewer: true, paging: false))
    }
}
