import Foundation

// What builders and reviewers asked the planner, and what became of each question (docs/work.md, "Questions").
// GET /v1/work/{id}/questions and GET /v1/work/questions. Pure logic only.

public struct QuestionItem: Identifiable, Equatable, Sendable {
    public let id: Int64
    public let workID: String
    public let workTitle: String
    public let piece: String
    public let askerRole: String
    public let askerModel: String
    public let question: String
    public let context: String
    public let askedAt: String
    public let answer: String
    public let waitSeconds: Int64
    public let disposition: String
    public let wentToOwner: Bool
    public let ownerAnswer: String
    public let status: String

    public init?(_ j: JSON) {
        guard let id = j.int("id"), id > 0 else { return nil }
        self.id = id
        workID = j.str("work_id")
        workTitle = j.str("work_title")
        piece = j.str("piece")
        askerRole = j.str("asker_role")
        askerModel = j.str("asker_model")
        question = j.str("question")
        context = j.str("context")
        askedAt = j.str("asked_at")
        answer = j.str("answer")
        waitSeconds = j.int("wait_seconds") ?? 0
        disposition = j.str("disposition")
        wentToOwner = j.bool("went_to_owner")
        ownerAnswer = j.str("owner_answer")
        status = j.str("status")
    }

    /// Who asked, in plain words.
    public var askerText: String {
        switch askerRole {
        case "reviewer": return "Inspector"
        case "builder", "worker", "": return "Journeyman"
        default: return RubricText.sentence(askerRole)
        }
    }

    /// "Builder (Sonnet 4.5)", or just "Builder" without a model.
    public var askerLine: String { askerModel.isEmpty ? askerText : "\(askerText) (\(ModelNames.friendly(askerModel)))" }

    /// What the planner did with it.
    public var outcome: String {
        if wentToOwner || status == "with_owner" { return "Asked you" }
        if status != "answered" { return "Waiting" }
        return disposition == "inform" ? "Answered and told you" : "Answered"
    }

    /// Amber while something is still open, quiet once it is settled.
    public var tone: Tone {
        switch outcome {
        case "Waiting": return .wait
        case "Asked you": return ownerAnswer.isEmpty ? .wait : .quiet
        default: return .quiet
        }
    }

    public var hasAnswer: Bool { !answer.isEmpty || !ownerAnswer.isEmpty }
}

public struct QuestionsSummaryInfo: Equatable, Sendable {
    public let asked: Int
    public let answeredAlone: Int
    public let answeredAndTold: Int
    public let sentToOwner: Int
    public let waiting: Int
    public let medianWaitSeconds: Double

    public init(_ j: JSON) {
        asked = Int(j.int("asked") ?? 0)
        answeredAlone = Int(j.int("answered_alone") ?? 0)
        answeredAndTold = Int(j.int("answered_and_told") ?? 0)
        sentToOwner = Int(j.int("sent_to_owner") ?? 0)
        waiting = Int(j.int("waiting") ?? 0)
        medianWaitSeconds = j.double("median_wait_seconds") ?? 0
    }

    /// "Under a minute", "3 minutes", "1 h 5 min": the typical wait.
    public var typicalWait: String { QuestionText.duration(medianWaitSeconds) }
}

public struct QuestionList: Equatable, Sendable {
    public let items: [QuestionItem]
    public let summary: QuestionsSummaryInfo

    public init(_ j: JSON) {
        items = j.list("questions").compactMap(QuestionItem.init)
        summary = QuestionsSummaryInfo(j.obj("summary"))
    }

    public init() { self.init([:]) }
}

public enum QuestionText {
    public static func duration(_ seconds: Double) -> String {
        let s = Int(seconds.rounded())
        if s < 60 { return "Under a minute" }
        let m = s / 60
        if m < 60 { return m == 1 ? "1 minute" : "\(m) minutes" }
        let h = m / 60, rest = m % 60
        return rest == 0 ? "\(h) h" : "\(h) h \(rest) min"
    }
}
