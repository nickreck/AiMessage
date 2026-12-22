import AgentKit
import Foundation
import Observation

/// An open question of a commission: one ledger entry, which may ask several things.
public struct OpenQuestion: Identifiable, Equatable, Sendable {
    /// The ledger entry a work.answer names.
    public let entry: Int64
    public let parts: [CloudQuestion]

    public var id: Int64 { entry }
    public var context: String { parts.first?.context ?? "" }
    /// One question with no options to pick: it takes an answer in the person's own words.
    public var isFreeText: Bool { parts.count == 1 && parts[0].options.isEmpty }
}

extension CloudWork {
    /// Closed and cancelled commissions accept no changes.
    public var isClosed: Bool { status == "closed" || phase == WorkPhase.cancelled.rawValue }

    /// The open questions, one per ledger entry, in the order they were asked.
    public var openQuestions: [OpenQuestion] {
        var order: [Int64] = [], parts: [Int64: [CloudQuestion]] = [:]
        for question in questions {
            if parts[question.entry] == nil { order.append(question.entry) }
            parts[question.entry, default: []].append(question)
        }
        return order.map { OpenQuestion(entry: $0, parts: parts[$0] ?? []) }
    }

    /// The plan waiting for approval; nil when none is.
    public var planWaiting: CloudPlan? { phase == WorkPhase.awaitingApproval.rawValue ? plan : nil }
}

/// A commission's page, as the Mac that runs it last sent it: its status, its plan, its ledger,
/// and what waits on the person, which they answer, approve or send back from here. Every
/// action is a command to that Mac; the page shows whether it has taken it.
@MainActor
@Observable
public final class CommissionModel {
    public let repo: CloudRepo
    public let id: String
    public private(set) var error: String?
    /// True while a command is on its way to the cloud.
    public private(set) var acting = false

    @ObservationIgnored private let home: HomeModel

    public init(repo: CloudRepo, id: String, home: HomeModel) {
        self.repo = repo
        self.id = id
        self.home = home
    }

    public var item: RepoMirror.Item<CloudWork>? { home.mirrors[repo]?.work(id) }
    public var work: CloudWork? { item?.body }
    /// Closed and cancelled commissions accept no changes.
    public var isReadOnly: Bool { work?.isClosed ?? true }

    /// The questions waiting on the person, oldest first.
    public var questions: [OpenQuestion] {
        guard let work, !isReadOnly else { return [] }
        return work.openQuestions
    }

    /// The plan waiting for approval; nil when none is.
    public var planWaiting: CloudPlan? {
        guard let work, !isReadOnly else { return nil }
        return work.planWaiting
    }

    /// The ledger, newest first.
    public var activity: [CloudWorkEntry] { (work?.entries ?? []).reversed() }

    /// The newest command sent from here about this commission.
    public var lastCommand: SentCommand? { home.latest(for: id, in: repo) }

    private var name: String { work?.title.isEmpty == false ? work!.title : "the commission" }

    // MARK: Acting

    /// Answers a question with what was picked or typed for each of its parts, keyed by the
    /// part's text. Every part needs an answer.
    @discardableResult
    public func answer(_ question: OpenQuestion, choices: [String: String]) async -> Bool {
        let answers = choices.mapValues { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.value.isEmpty }
        guard question.parts.allSatisfy({ answers[$0.text] != nil }) else { return false }
        return await act(.workAnswer(entry: question.entry, answers: answers), "Answer a question on \(name)")
    }

    /// Answers a question in the person's own words.
    @discardableResult
    public func answer(_ question: OpenQuestion, text: String) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workAnswer(entry: question.entry, text: words), "Answer a question on \(name)")
    }

    /// Leaves the choice to the master.
    @discardableResult
    public func leaveToMaster(_ question: OpenQuestion) async -> Bool {
        await act(.workAnswer(entry: question.entry, youDecide: true), "Leave a question on \(name) to the master")
    }

    @discardableResult
    public func approve(_ plan: CloudPlan) async -> Bool {
        await act(.workApprove(version: plan.version), "Approve the plan of \(name)")
    }

    /// Sends the plan back with what should change, which the master reads. It needs a reason.
    @discardableResult
    public func reject(_ plan: CloudPlan, reason: String) async -> Bool {
        let words = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workReject(version: plan.version, reason: words), "Send back the plan of \(name)")
    }

    /// Sends the master a message.
    @discardableResult
    public func message(_ text: String) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workMessage(text: words), "Message the master of \(name)")
    }

    private func act(_ action: CloudAction, _ title: String) async -> Bool {
        acting = true
        defer { acting = false }
        do {
            try await home.send(action, to: id, in: repo, about: title)
            error = nil
            return true
        } catch {
            self.error = CloudLink.text(error)
            return false
        }
    }
}
