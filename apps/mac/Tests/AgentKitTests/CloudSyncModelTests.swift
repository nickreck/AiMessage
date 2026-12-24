import Combine
import Foundation
import XCTest
@testable import AgentKit

/// Settings > Cloud sync and the Share with repo menus, against a scripted daemon.
@MainActor
final class CloudSyncModelTests: XCTestCase {
    static let status = """
        {"url":"https://d1.cloudfront.net","signed_in":true,"login":"octo","machine_id":"m1","machine_name":"Octo's Mac",
         "repos":[{"name":"app","slug":"octo/app","syncable":true,"on":true,"connected":true},
                  {"name":"site","slug":"octo/site","syncable":true,"on":false,"connected":false},
                  {"name":"notes","syncable":false,"reason":"its origin is not on github.com","on":false,"connected":false}]}
        """
    static let signedOut = #"{"url":"https://d1.cloudfront.net","signed_in":false,"machine_name":"Octo's Mac","repos":[]}"#
    static let pyRubric = """
        {"repo":"app","slug":"octo/app","kind":"rubric","use":"review","file":"lint.py","name":"Lint","content":"print(1)",
         "sha256":"abc123","needs_approval":true,"approved":false,"state":"needs_approval","reason":"approve this version","login":"ana"}
        """
    static let skill = """
        {"repo":"app","slug":"octo/app","kind":"skill","id":"jira","name":"Jira","sha256":"def456","needs_approval":true,
         "approved":true,"state":"needs_secret","reason":"needs your secret: keychain:JIRA_TOKEN","login":"ana",
         "content":"{\\"env\\":{\\"B\\":\\"keychain:JIRA_TOKEN\\",\\"A\\":\\"plain\\"},\\"mcp_servers\\":{\\"j\\":{\\"headers\\":{\\"X\\":\\"keychain:JIRA_USER\\",\\"Y\\":\\"keychain:JIRA_TOKEN\\"}}}}"}
        """

    private var daemon: StubDaemon!
    private var model: CloudSyncModel!

    override func setUp() async throws {
        daemon = StubDaemon()
        model = CloudSyncModel(daemon: daemon, wait: { _ in })
    }

    private func loaded(items: String = "[\(pyRubric)]") async {
        daemon.answer("GET", "/v1/cloud", Self.status)
        daemon.answer("GET", "/v1/cloud/approvals", #"{"items":\#(items)}"#)
        await model.load()
    }

    // MARK: Quiet refresh

    func testARefreshBurstReadsTheDaemonOnceWithoutGoingBusy() async throws {
        await loaded()
        var busyValues: [Bool] = []
        let watch = model.$busy.sink { busyValues.append($0) }
        defer { watch.cancel() }
        let before = daemon.calls.count
        for _ in 0..<50 { model.refresh() }
        await model.settleRefresh()
        XCTAssertEqual(daemon.calls.dropFirst(before).map(\.path), ["/v1/cloud", "/v1/cloud/approvals"], "one read for the whole burst")
        XCTAssertEqual(busyValues, [false], "the buttons of the pane never flip to disabled")
    }

    func testRefreshBeforeTheFirstLoadReadsNothing() async {
        model.refresh()
        await model.settleRefresh()
        XCTAssertTrue(daemon.calls.isEmpty)
    }

    func testRefreshPublishesOnlyWhatChanged() async throws {
        await loaded()
        var changes = 0
        let watch = model.objectWillChange.sink { changes += 1 }
        defer { watch.cancel() }
        model.refresh()
        await model.settleRefresh()
        XCTAssertEqual(changes, 0, "the same state and items redraw nothing")
        daemon.answer("GET", "/v1/cloud", Self.signedOut)
        model.refresh()
        await model.settleRefresh()
        XCTAssertEqual(model.status?.signedIn, false)
        XCTAssertGreaterThan(changes, 0)
    }

    func testAFailedRefreshIsReportedButAGoodOneKeepsAnActionsError() async {
        await loaded()
        model.error = "an action failed"
        model.refresh()
        await model.settleRefresh()
        XCTAssertEqual(model.error, "an action failed")
        daemon.fail("GET", "/v1/cloud", status: 500, error: "boom")
        model.refresh()
        await model.settleRefresh()
        XCTAssertNotEqual(model.error, "an action failed")
        XCTAssertFalse(model.error.isEmpty)
    }

    // MARK: Loading

    func testLoadReadsTheStateAndTheSharedItems() async throws {
        await loaded()
        let st = try XCTUnwrap(model.status)
        XCTAssertEqual(st.url, "https://d1.cloudfront.net")
        XCTAssertTrue(st.signedIn)
        XCTAssertEqual(st.login, "octo")
        XCTAssertEqual(st.machineName, "Octo's Mac")
        XCTAssertEqual(st.repos.map(\.name), ["app", "site", "notes"])
        XCTAssertEqual(st.synced.map(\.name), ["app"], "only the projects sync is on for")
        XCTAssertEqual(st.localName(of: CloudRepo("Octo/App")!), "app")
        XCTAssertNil(st.localName(of: CloudRepo("octo/site")!))
        XCTAssertNil(st.repos[2].slug)
        XCTAssertEqual(st.repos[0].line, "octo/app · In step")
        XCTAssertEqual(st.repos[1].line, "octo/site")
        XCTAssertEqual(st.repos[2].line, "Can't sync: its origin is not on github.com")
        XCTAssertEqual(model.shared.map(\.state), [.needsApproval])
        XCTAssertEqual(model.shared.first?.kindTitle, "Script")
        XCTAssertEqual(model.error, "")
        XCTAssertEqual(daemon.calls.map(\.path), ["/v1/cloud", "/v1/cloud/approvals"])
    }

    func testALoadThatFailsSaysWhy() async {
        daemon.fail("GET", "/v1/cloud", status: 503, error: "cloud sync is not running")
        await model.load()
        XCTAssertNil(model.status)
        XCTAssertEqual(model.error, "cloud sync is not running")
        XCTAssertFalse(model.busy)
    }

    func testSavingTheAddressPostsTheSettingAndReloads() async {
        daemon.answer("POST", "/v1/settings", "{}")
        daemon.answer("GET", "/v1/cloud", Self.status)
        await model.saveURL("  https://d1.cloudfront.net \n")
        let body = daemon.calls.first?.body as? JSON
        XCTAssertEqual(body?.str("key"), "cloud_url")
        XCTAssertEqual(body?.str("value"), settingText("https://d1.cloudfront.net"), "trimmed, as the settings take text")
        XCTAssertEqual(model.status?.url, "https://d1.cloudfront.net")
    }

    func testStatusSaysWhetherTheAddressIsYourOwn() async {
        daemon.answer("GET", "/v1/cloud", Self.status)
        await model.load()
        XCTAssertFalse(model.status?.custom ?? true, "an older daemon, or the shipped cloud: not custom")
        daemon.answer("GET", "/v1/cloud", Self.status.replacingOccurrences(of: #""url":"https://d1.cloudfront.net","#,
                                                                           with: #""url":"http://localhost:8080","custom":true,"#))
        await model.load()
        XCTAssertEqual(model.status?.url, "http://localhost:8080")
        XCTAssertTrue(model.status?.custom ?? false)
    }

    // MARK: Sign-in

    func testSignInShowsTheCodeAndPollsUntilSignedIn() async throws {
        let shown = Shown(), ref = ModelRef()
        model = CloudSyncModel(daemon: daemon, wait: { d in await shown.add(d, await MainActor.run { ref.model?.signIn?.userCode }) })
        ref.model = model
        daemon.answer("POST", "/v1/cloud/signin", #"{"user_code":"ABCD-1234","verification_uri":"https://github.com/login/device","expires_at":"2026-12-21T10:15:00Z","interval":5}"#)
        daemon.answer("POST", "/v1/cloud/signin/poll", #"{"status":"pending","interval":10}"#)
        daemon.answer("POST", "/v1/cloud/signin/poll", #"{"status":"signed_in","login":"octo"}"#)
        daemon.answer("GET", "/v1/cloud", Self.status)
        await model.startSignIn()
        let seen = await shown.all
        XCTAssertEqual(seen.map(\.code), ["ABCD-1234", "ABCD-1234"], "the code shows while it polls")
        XCTAssertEqual(seen.map(\.wait), [.seconds(5), .seconds(10)], "it waits as long as GitHub asks")
        XCTAssertEqual(daemon.calls.map(\.path), ["/v1/cloud/signin", "/v1/cloud/signin/poll", "/v1/cloud/signin/poll", "/v1/cloud"])
        XCTAssertNil(model.signIn, "the code goes once signed in")
        XCTAssertEqual(model.status?.login, "octo")
        XCTAssertEqual(model.error, "")
    }

    func testAnExpiredOrDeniedSignInEndsWithWhy() async {
        for (outcome, words) in [("expired", "The code expired before it was entered. Sign in again."),
                                 ("denied", "The sign-in was turned down on GitHub.")] {
            daemon = StubDaemon()
            model = CloudSyncModel(daemon: daemon, wait: { _ in })
            daemon.answer("POST", "/v1/cloud/signin", #"{"user_code":"C","verification_uri":"https://github.com/login/device","interval":0}"#)
            daemon.answer("POST", "/v1/cloud/signin/poll", #"{"status":"\#(outcome)"}"#)
            daemon.answer("GET", "/v1/cloud", Self.signedOut)
            await model.startSignIn()
            XCTAssertNil(model.signIn, outcome)
            XCTAssertEqual(model.error, words, outcome)
            XCTAssertEqual(model.status?.signedIn, false, outcome)
        }
    }

    func testAFailedPollEndsTheSignIn() async {
        daemon.answer("POST", "/v1/cloud/signin", #"{"user_code":"C","verification_uri":"https://github.com/login/device","interval":1}"#)
        daemon.fail("POST", "/v1/cloud/signin/poll", status: 502, error: "GitHub could not be reached")
        await model.startSignIn()
        XCTAssertNil(model.signIn)
        XCTAssertEqual(model.error, "GitHub could not be reached")
    }

    func testASignInWithoutAnAddressSaysSoAndDoesNotPoll() async {
        daemon.fail("POST", "/v1/cloud/signin", status: 409, error: "set the cloud address (cloud_url) first")
        await model.startSignIn()
        XCTAssertNil(model.signIn)
        XCTAssertEqual(model.error, "set the cloud address (cloud_url) first")
        XCTAssertEqual(daemon.calls.map(\.path), ["/v1/cloud/signin"])
    }

    func testASignInAlreadyGoingIsPickedUpOnLoad() async {
        daemon.answer("GET", "/v1/cloud", #"{"url":"u","signed_in":false,"repos":[],"sign_in":{"user_code":"WXYZ","verification_uri":"https://github.com/login/device","interval":5}}"#)
        daemon.answer("GET", "/v1/cloud/approvals", #"{"items":[]}"#)
        await model.load()
        XCTAssertEqual(model.signIn?.userCode, "WXYZ")
    }

    func testOnlyAGitHubPageIsOpenedForTheCode() throws {
        func link(_ uri: String) throws -> URL? {
            try JSONDecoder().decode(CloudSignIn.self, from: Data(#"{"user_code":"C","verification_uri":"\#(uri)"}"#.utf8)).gitHubLink
        }
        XCTAssertEqual(try link("https://github.com/login/device")?.absoluteString, "https://github.com/login/device")
        XCTAssertNotNil(try link("https://GITHUB.com/login/device"))
        XCTAssertNotNil(try link("https://enterprise.github.com/login/device"))
        for bad in ["http://github.com/login/device", "https://github.com.evil.example/login/device", "https://evilgithub.com/x",
                    "https://user@github.com/login/device", "https://github.com:8443/login/device", "file:///etc/passwd",
                    "javascript:alert(1)", "github.com/login/device", ""] {
            XCTAssertNil(try link(bad), bad)
        }
    }

    func testCancellingStopsThePolling() async {
        model = CloudSyncModel(daemon: daemon, wait: { _ in throw CancellationError() })
        daemon.answer("POST", "/v1/cloud/signin", #"{"user_code":"C","verification_uri":"https://github.com/login/device","interval":5}"#)
        await model.startSignIn()
        XCTAssertEqual(daemon.calls.map(\.path), ["/v1/cloud/signin"], "no poll after the wait was cancelled")
        XCTAssertEqual(model.signIn?.userCode, "C", "the code stays for the next time the pane polls")
    }

    func testSignOut() async {
        daemon.answer("POST", "/v1/cloud/signout", Self.signedOut)
        await model.signOut()
        XCTAssertEqual(model.status?.signedIn, false)
    }

    // MARK: Projects, approvals, secrets, privacy

    func testTheProjectSwitchPostsTheRepoAndShowsTheNewState() async {
        daemon.answer("POST", "/v1/cloud/repos", Self.status)
        await model.setRepo("site", on: true)
        XCTAssertEqual(daemon.calls.map(\.path), ["/v1/cloud/repos"])
        XCTAssertEqual(daemon.calls.first?.bodyText, #"{"on":true,"repo":"site"}"#)
        XCTAssertEqual(model.status?.repos.count, 3)
    }

    func testARefusedSwitchSaysWhy() async {
        daemon.fail("POST", "/v1/cloud/repos", status: 400, error: "this repo cannot sync: its origin is not on github.com")
        await model.setRepo("notes", on: true)
        XCTAssertEqual(model.error, "this repo cannot sync: its origin is not on github.com")
    }

    func testApprovingPostsTheExactSHA256() async {
        await loaded()
        let approved = Self.pyRubric.replacingOccurrences(of: #""approved":false,"state":"needs_approval""#, with: #""approved":true,"state":"ready""#)
        daemon.answer("POST", "/v1/cloud/approvals", #"{"items":[\#(approved)]}"#)
        await model.approve(model.shared[0], true)
        XCTAssertEqual(daemon.calls.last?.bodyText, #"{"approved":true,"sha256":"abc123"}"#)
        XCTAssertEqual(model.shared.map(\.state), [.ready])
        XCTAssertTrue(model.shared[0].approved)
    }

    func testWithdrawingAnApprovalPostsFalse() async {
        await loaded()
        daemon.answer("POST", "/v1/cloud/approvals", #"{"items":[\#(Self.pyRubric)]}"#)
        await model.approve(model.shared[0], false)
        XCTAssertEqual(daemon.calls.last?.bodyText, #"{"approved":false,"sha256":"abc123"}"#)
    }

    func testASharedSkillNamesItsSecretsAndSetsThemForItsRepo() async throws {
        await loaded(items: "[\(Self.skill)]")
        let item = try XCTUnwrap(model.shared.first)
        XCTAssertEqual(item.state, .needsSecret)
        XCTAssertEqual(item.secretNames, ["JIRA_TOKEN", "JIRA_USER"], "each Keychain reference once, env and servers alike")
        daemon.answer("PUT", "/v1/skills/jira/secrets/JIRA_TOKEN?repo=octo/app", #"{"name":"JIRA_TOKEN","set":true}"#)
        await model.setSecret("JIRA_TOKEN", of: item, to: "s3cret")
        let put = try XCTUnwrap(daemon.calls.first { $0.method == "PUT" })
        XCTAssertEqual(put.path, "/v1/skills/jira/secrets/JIRA_TOKEN?repo=octo/app", "the repo's copy, never the owner's own skill")
        XCTAssertEqual(put.bodyText, #"{"value":"s3cret"}"#)
        XCTAssertEqual(daemon.calls.last?.path, "/v1/cloud/approvals", "the list is read again")
    }

    func testOnlySkillsHaveSecrets() async {
        await loaded()
        XCTAssertEqual(model.shared[0].secretNames, [])
    }

    func testAnUnknownStateIsKeptAsUnknown() async {
        await loaded(items: #"[{"kind":"rubric","state":"later"}]"#)
        XCTAssertEqual(model.shared.first?.state, .unknown)
    }

    func testMarkingASessionPrivate() async {
        daemon.answer("POST", "/v1/sessions/s%201/private", "{}")
        await model.setPrivate(session: "s 1", true)
        XCTAssertEqual(daemon.calls.first?.path, "/v1/sessions/s%201/private")
        XCTAssertEqual(daemon.calls.first?.bodyText, #"{"private":true}"#)
    }

    // MARK: Share with repo

    func testShareTargetsAreTheSyncedReposMarkedWhenShared() async {
        await loaded(items: "[\(Self.pyRubric),\(Self.skill)]")
        XCTAssertEqual(model.targets(for: .rubric(use: "review", file: "lint.py")).map(\.shared), [true])
        XCTAssertEqual(model.targets(for: .rubric(use: "review", file: "style.md")).map(\.shared), [false])
        XCTAssertEqual(model.targets(for: .rubric(use: "plan", file: "lint.py")).map(\.shared), [false])
        XCTAssertEqual(model.targets(for: .skill(id: "jira")).map(\.shared), [true])
        XCTAssertEqual(model.targets(for: .memoryRule).map(\.shared), [false])
        XCTAssertEqual(model.targets(for: .memoryRule).map(\.project), ["app"])
    }

    func testSharingPostsTheItemAndStoppingRemovesIt() async throws {
        await loaded()
        daemon.answer("POST", "/v1/cloud/share", #"{"rubrics":[],"skills":[]}"#)
        daemon.answer("GET", "/v1/cloud/approvals", #"{"items":[]}"#)
        let rubric = try XCTUnwrap(model.targets(for: .rubric(use: "review", file: "lint.py")).first)
        await model.share(.rubric(use: "review", file: "lint.py"), with: rubric)
        XCTAssertEqual(daemon.calls.first { $0.path == "/v1/cloud/share" }?.bodyText,
                       #"{"file":"lint.py","kind":"rubric","remove":true,"repo":"octo/app","use":"review"}"#, "it was shared, so this stops it")
        let skill = try XCTUnwrap(model.targets(for: .skill(id: "jira")).first)
        await model.share(.skill(id: "jira"), with: skill)
        XCTAssertEqual(daemon.calls.last { $0.path == "/v1/cloud/share" }?.bodyText, #"{"id":"jira","kind":"skill","repo":"octo/app"}"#)
        await model.share(.memoryRule, with: try XCTUnwrap(model.targets(for: .memoryRule).first))
        XCTAssertEqual(daemon.calls.last { $0.path == "/v1/cloud/share" }?.bodyText, #"{"kind":"memory_rule","repo":"octo/app"}"#)
    }

    func testShareWithRepoIsOnRubricsSkillsAndMemoryRules() throws {
        let dir = DaemonFixture.repoRoot().appendingPathComponent("apps/mac/Sources/Guild")
        func text(_ file: String) throws -> String { try String(contentsOf: dir.appendingPathComponent(file), encoding: .utf8) }
        XCTAssertTrue(try text("RubricsPane.swift").contains("ShareWithRepoMenu(item: .rubric("))
        XCTAssertTrue(try text("SkillsPane.swift").contains("ShareWithRepoMenu(item: .skill("))
        XCTAssertTrue(try text("ShareWithRepo.swift").contains("ShareWithRepoMenu(item: .memoryRule"))
        XCTAssertTrue(try text("SettingsView.swift").contains("MemoryRulesShareSection()"))
        XCTAssertTrue(try text("SettingsView.swift").contains("CloudSyncPane()"))
        for file in ["CloudSyncPane.swift", "TeammatePages.swift", "ShareWithRepo.swift"] {
            let source = try text(file)
            for key in ["⌘", "⌥", "⇧", "⌃", "keyboardShortcut("] {
                XCTAssertFalse(source.contains(key), "\(file) shows a key (\(key)); key hints go through the shared helpers")
            }
        }
    }

    // MARK: Words

    func testTheCloudsRefusalsInPlainWords() {
        func words(_ code: String) -> String { CloudSyncModel.words(DaemonError.http(403, "raw", Data(#"{"error":"raw","code":"\#(code)"}"#.utf8))) }
        XCTAssertTrue(words("repo").contains("write access"))
        XCTAssertTrue(words("github").contains("Sign in again"))
        XCTAssertTrue(words("github_unreachable").contains("could not be reached"))
        XCTAssertEqual(words("not_owner"), "raw")
    }
}

/// The model a wait reads, set once the model exists.
private final class ModelRef: @unchecked Sendable {
    @MainActor weak var model: CloudSyncModel?
}

/// What the sign-in wait saw: how long it was asked to wait and the code on show.
private actor Shown {
    private(set) var all: [(wait: Duration, code: String?)] = []
    func add(_ wait: Duration, _ code: String?) { all.append((wait, code)) }
}
