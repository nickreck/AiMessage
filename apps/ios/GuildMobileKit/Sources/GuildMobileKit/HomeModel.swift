import AgentKit
import Foundation
import Observation

/// One row of GET /v1/sessions, with what the phone shows of it.
public struct MobileSession: Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let repo: String
    public let status: String
    /// "chat" for a conversation the phone can show; anything else runs in a terminal on the Mac.
    public let mode: String
    /// The commission this session works for; empty for an errand.
    public let workID: String
    public let exited: Bool
    public let pinned: Bool
    public let lastPromptAt: Date?

    public init?(_ row: JSON) {
        id = row.str("id")
        guard !id.isEmpty else { return nil }
        name = row.str("name").isEmpty ? "Errand" : row.str("name")
        repo = row.str("repo")
        status = row.str("status")
        mode = row.str("mode")
        workID = row.str("work_id")
        exited = row.bool("exited")
        pinned = row.bool("pinned")
        lastPromptAt = SessionOrder.date(row.str("last_prompt_at"))
    }

    public var isErrand: Bool { workID.isEmpty }
    public var isChat: Bool { mode == "chat" }
    public var statusText: String { exited ? "Finished" : StatusGlyph.words(status) }
    /// An errand waiting for the person to allow a step or answer a question.
    public var needsYou: Bool { !exited && status == "approval" }
}

/// Home's three lists: what waits on the person first, then the other commissions and errands.
public struct HomeSections: Equatable, Sendable {
    public enum Row: Identifiable, Equatable, Sendable {
        case commission(WorkItem)
        case errand(MobileSession)

        public var id: String {
            switch self {
            case .commission(let work): return "w:" + work.id
            case .errand(let session): return "s:" + session.id
            }
        }
    }

    public var needsYou: [Row] = []
    public var commissions: [WorkItem] = []
    public var errands: [MobileSession] = []

    public init() {}

    /// works are the open commissions, newest first; sessions are every open session. Sessions
    /// that work for a commission show on its page, not here.
    public init(works: [WorkItem], sessions: [MobileSession]) {
        let waiting = works.filter { !$0.isReadOnly && $0.needsYou > 0 }
        let errands = SessionOrder.sorted(sessions.filter(\.isErrand), pinned: \.pinned, status: \.status,
                                          prompted: \.lastPromptAt)
        needsYou = waiting.map(Row.commission) + errands.filter(\.needsYou).map(Row.errand)
        commissions = works.filter { work in !waiting.contains { $0.id == work.id } }
        self.errands = errands.filter { !$0.needsYou }
    }

    public var isEmpty: Bool { needsYou.isEmpty && commissions.isEmpty && errands.isEmpty }
}

/// Home: the commissions and errands on the Mac, kept current by its events.
@MainActor
@Observable
public final class HomeModel: MacEventReceiver {
    public private(set) var sections = HomeSections()
    public private(set) var loaded = false
    public private(set) var error: String?

    public let connection: MacConnection
    /// The reload under way, if any; tests wait on it.
    @ObservationIgnored private(set) var refreshing: Task<Void, Never>?
    @ObservationIgnored private var refreshAgain = false

    public init(connection: MacConnection) {
        self.connection = connection
        connection.register(self)
    }

    public func reload() async {
        do {
            let workList = try await connection.json("GET", "/v1/work")
            let sessionList = try await connection.json("GET", "/v1/sessions")
            sections = HomeSections(works: workList.list("work").compactMap(WorkItem.init),
                                    sessions: sessionList.list("sessions").compactMap(MobileSession.init))
            error = nil
        } catch {
            self.error = connection.explain(error)
        }
        loaded = true
    }

    func receive(_ event: MacEvent) {
        switch event.type {
        case "hello", "work", "session", "git", "notify":
            scheduleReload()
        default:
            break
        }
    }

    /// Reloads once, and once more if events came in meanwhile, so a burst of events costs at
    /// most two reloads.
    private func scheduleReload() {
        if refreshing != nil {
            refreshAgain = true
            return
        }
        refreshing = Task {
            repeat {
                refreshAgain = false
                await reload()
            } while refreshAgain
            refreshing = nil
        }
    }
}
