import XCTest
@testable import AgentKit

final class WorkRefreshTests: XCTestCase {
    private let pages: [WorkPage] = [.overview, .master, .piece("api"), .worker, .pullRequest, .bugs]

    /// What each page reads besides the detail, the ledger and the plans, with the drawer closed.
    private func ownResources(_ page: WorkPage, hasPullRequest: Bool) -> Set<WorkResource> {
        switch page {
        case .master: return [.questions]
        case .bugs: return [.bugs]
        case .pullRequest: return hasPullRequest ? [.pullRequest] : []
        case .overview, .piece, .worker: return []
        }
    }

    func testEveryPageFetchesThePlansAndOnlyWhatItShows() {
        for page in pages {
            for hasPullRequest in [false, true] {
                for chatOpen in [false, true] {
                    let got = WorkRefresh.resources(page: page, chatOpen: chatOpen, hasPullRequest: hasPullRequest)
                    var want: Set<WorkResource> = [.plans]
                    want.formUnion(ownResources(page, hasPullRequest: hasPullRequest))
                    if chatOpen { want.insert(.chat) }
                    XCTAssertEqual(got, want, "page \(page), drawer open \(chatOpen), pull request \(hasPullRequest)")
                }
            }
        }
    }

    func testTheChatIsFetchedOnlyWhileTheDrawerIsOpen() {
        for page in pages {
            XCTAssertFalse(WorkRefresh.resources(page: page, chatOpen: false, hasPullRequest: true).contains(.chat), "\(page)")
            XCTAssertTrue(WorkRefresh.resources(page: page, chatOpen: true, hasPullRequest: true).contains(.chat), "\(page)")
        }
    }

    func testTheOverviewFetchesNothingButThePlans() {
        XCTAssertEqual(WorkRefresh.resources(page: .overview, chatOpen: false, hasPullRequest: true), [.plans])
    }

    func testThePullRequestIsFetchedOnlyOnItsPageAndOnlyOnceThereIsOne() {
        XCTAssertEqual(WorkRefresh.resources(page: .pullRequest, chatOpen: false, hasPullRequest: true), [.plans, .pullRequest])
        XCTAssertEqual(WorkRefresh.resources(page: .pullRequest, chatOpen: false, hasPullRequest: false), [.plans])
        for page in pages where page != .pullRequest {
            XCTAssertFalse(WorkRefresh.resources(page: page, chatOpen: true, hasPullRequest: true).contains(.pullRequest), "\(page)")
        }
    }

    func testQuestionsAndBugsOnlyOnTheirPages() {
        for page in pages {
            let got = WorkRefresh.resources(page: page, chatOpen: true, hasPullRequest: true)
            XCTAssertEqual(got.contains(.questions), page == .master, "\(page)")
            XCTAssertEqual(got.contains(.bugs), page == .bugs, "\(page)")
        }
    }
}
