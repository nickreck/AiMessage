import XCTest
@testable import AgentKit

final class WorkRefreshTests: XCTestCase {
    private let flags = [false, true]

    func testEveryCombinationFetchesThePlansAndOnlyWhatIsOnShow() {
        for chat in flags { for questions in flags { for bugs in flags { for pr in flags {
            let got = WorkRefresh.resources(chatOpen: chat, questionsOpen: questions, bugsOpen: bugs, hasPullRequest: pr)
            var want: Set<WorkResource> = [.plans]
            if chat { want.insert(.chat) }
            if questions { want.insert(.questions) }
            if bugs { want.insert(.bugs) }
            if pr { want.insert(.pullRequest) }
            XCTAssertEqual(got, want, "chat \(chat), questions \(questions), bugs \(bugs), pull request \(pr)")
        } } } }
    }

    func testClosedSectionsFetchNothingButThePlans() {
        XCTAssertEqual(WorkRefresh.resources(chatOpen: false, questionsOpen: false, bugsOpen: false, hasPullRequest: false), [.plans])
    }

    func testThePullRequestIsFetchedOnceThereIsOneWhateverIsOpen() {
        XCTAssertEqual(WorkRefresh.resources(chatOpen: false, questionsOpen: false, bugsOpen: false, hasPullRequest: true), [.plans, .pullRequest])
    }

    func testQuestionsBugsAndChatEachWaitForTheirOwnFlag() {
        XCTAssertEqual(WorkRefresh.resources(chatOpen: false, questionsOpen: true, bugsOpen: false, hasPullRequest: false), [.plans, .questions])
        XCTAssertEqual(WorkRefresh.resources(chatOpen: false, questionsOpen: false, bugsOpen: true, hasPullRequest: false), [.plans, .bugs])
        XCTAssertEqual(WorkRefresh.resources(chatOpen: true, questionsOpen: false, bugsOpen: false, hasPullRequest: false), [.plans, .chat])
    }
}
