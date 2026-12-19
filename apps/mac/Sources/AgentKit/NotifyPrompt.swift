import Foundation

/// An answer a notice can take in place: the question or approval itself, and the few buttons that answer it. The pure rules live
/// here (what is answerable, what the buttons are, what each one sends); the app only draws them and sends the result.
public struct NotifyPrompt: Equatable, Sendable {
    public enum Kind: String, Sendable { case chatApproval, chatQuestion, workQuestion, planApproval }

    /// One button of the notice. A button that takes text asks for it (a typed reply or a reason).
    public struct Action: Equatable, Identifiable, Sendable {
        public let id: String
        public let label: String
        public let takesText: Bool
        public let placeholder: String
        /// Looks like a refusal (Deny), so the system may draw it as one.
        public let destructive: Bool
        /// Sending it needs words: an empty reply or reason does nothing.
        public let needsText: Bool

        init(_ id: String, _ label: String, takesText: Bool = false, placeholder: String = "", destructive: Bool = false, needsText: Bool = false) {
            self.id = id
            self.label = label
            self.takesText = takesText
            self.placeholder = placeholder
            self.destructive = destructive
            self.needsText = needsText
        }
    }

    /// What to send once a button is chosen.
    public enum Answer: Equatable, Sendable {
        case chatAllow(session: String, permission: String, allow: Bool)
        case chatAnswers(session: String, permission: String, answers: [String: String])
        case workAnswer(work: String, entry: Int64, answers: [String: String], text: String, youDecide: Bool)
        case approve(work: String, version: Int)
        case sendBack(work: String, version: Int, reason: String)
    }

    public let kind: Kind
    /// The job it is about, or empty.
    public let workID: String
    /// The chat session it is about, or empty.
    public let sessionID: String
    /// The permission id (chat) or the entry id (job).
    public let ref: String
    /// The plan version an approval names.
    public let version: Int
    /// The question being answered; the key of the answer.
    public let question: String
    /// The options in full, at most `maxOptions`. Buttons shorten them; the answer uses the full text.
    public let options: [String]
    /// What the notice says: the question, or the tool and what it wants to do.
    public let body: String

    public static let maxOptions = 4
    public static let maxBody = 200
    static let maxLabel = 40

    // MARK: Buttons

    public var actions: [Action] {
        switch kind {
        case .chatApproval:
            return [Action("allow", "Allow"), Action("deny", "Deny", destructive: true)]
        case .chatQuestion:
            return optionActions + [Action("reply", "Reply…", takesText: true, placeholder: "Your answer", needsText: true)]
        case .workQuestion:
            return optionActions + [Action("reply", "Reply…", takesText: true, placeholder: "Your answer", needsText: true),
                                    Action("decide", "You decide")]
        case .planApproval:
            return [Action("approve", "Approve"),
                    Action("sendback", "Send back…", takesText: true, placeholder: "What should change?", needsText: true)]
        }
    }

    private var optionActions: [Action] {
        options.enumerated().map { Action("opt\($0.offset)", NotifyPrompt.shorten($0.element, to: NotifyPrompt.maxLabel)) }
    }

    /// A category id shared by every notice of the same fixed shape, or nil when the buttons depend on the options.
    public var fixedCategory: String? {
        switch kind {
        case .chatApproval: return "aimessage.chat-approval"
        case .planApproval: return "aimessage.plan-approval"
        case .workQuestion: return options.isEmpty ? "aimessage.job-reply" : nil
        case .chatQuestion: return nil
        }
    }

    /// One notice of each fixed shape, for registering their categories when the app starts.
    public static let fixedShapes: [NotifyPrompt] = [
        NotifyPrompt(kind: .chatApproval, workID: "", sessionID: "", ref: "", version: 0, question: "", options: [], body: ""),
        NotifyPrompt(kind: .planApproval, workID: "", sessionID: "", ref: "", version: 0, question: "", options: [], body: ""),
        NotifyPrompt(kind: .workQuestion, workID: "", sessionID: "", ref: "", version: 0, question: "", options: [], body: ""),
    ]

    // MARK: Answers

    /// What a chosen button sends, or nil when it needs words and has none, or the button is not one of this notice's.
    public func answer(action: String, text: String? = nil) -> Answer? {
        guard let chosen = actions.first(where: { $0.id == action }) else { return nil }
        let typed = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if chosen.needsText && typed.isEmpty { return nil }
        switch (kind, action) {
        case (.chatApproval, "allow"): return .chatAllow(session: sessionID, permission: ref, allow: true)
        case (.chatApproval, "deny"): return .chatAllow(session: sessionID, permission: ref, allow: false)
        case (.chatQuestion, "reply"): return .chatAnswers(session: sessionID, permission: ref, answers: [question: typed])
        case (.chatQuestion, _): return option(action).map { .chatAnswers(session: sessionID, permission: ref, answers: [question: $0]) }
        case (.workQuestion, "reply"): return .workAnswer(work: workID, entry: Int64(ref) ?? 0, answers: [question: typed], text: "", youDecide: false)
        case (.workQuestion, "decide"): return .workAnswer(work: workID, entry: Int64(ref) ?? 0, answers: [:], text: "", youDecide: true)
        case (.workQuestion, _):
            return option(action).map { .workAnswer(work: workID, entry: Int64(ref) ?? 0, answers: [question: $0], text: "", youDecide: false) }
        case (.planApproval, "approve"): return .approve(work: workID, version: version)
        case (.planApproval, "sendback"): return .sendBack(work: workID, version: version, reason: typed)
        default: return nil
        }
    }

    private func option(_ action: String) -> String? {
        guard action.hasPrefix("opt"), let i = Int(action.dropFirst(3)), options.indices.contains(i) else { return nil }
        return options[i]
    }

    // MARK: Building

    /// A tool approval or a single question in a chat session. Several questions, or a pick-many question, stay plain.
    public static func chat(sessionID: String, _ p: ChatPermission) -> NotifyPrompt? {
        if p.questions.isEmpty {
            let line = p.summary.isEmpty ? p.tool : (p.tool.isEmpty ? p.summary : "\(p.tool): \(p.summary)")
            guard !line.isEmpty else { return nil }
            return NotifyPrompt(kind: .chatApproval, workID: "", sessionID: sessionID, ref: p.id, version: 0, question: "", options: [],
                                body: shorten(line, to: maxBody))
        }
        guard p.questions.count == 1, let q = p.questions.first, !q.multiSelect, !q.options.isEmpty, !q.question.isEmpty else { return nil }
        return NotifyPrompt(kind: .chatQuestion, workID: "", sessionID: sessionID, ref: p.id, version: 0, question: q.question,
                            options: capped(q.options.map(\.label)), body: shorten(q.question, to: maxBody))
    }

    /// An open question or plan approval of a job. Anything else (budget, a closed session, the loop guard) stays plain.
    public static func work(workID: String, _ e: WorkEntry) -> NotifyPrompt? {
        guard e.isOpen else { return nil }
        switch e.kind {
        case "owner_question":
            guard ["", "consult"].contains(e.data.str("kind")), e.questions.count == 1, let q = e.questions.first, !q.question.isEmpty else { return nil }
            let text = q.header.isEmpty ? q.question : "\(q.header): \(q.question)"
            return NotifyPrompt(kind: .workQuestion, workID: workID, sessionID: "", ref: String(e.id), version: 0, question: q.question,
                                options: capped(q.options.map(\.label)), body: shorten(text, to: maxBody))
        case "approval_request":
            guard e.approvalKind == "handoff" || e.approvalKind == "plan_revision", e.version > 0 else { return nil }
            var lines: [String] = []
            let main = e.approvalKind == "plan_revision" && !e.body.isEmpty ? e.body : e.title
            if !main.isEmpty { lines.append(main) }
            if let cost = estimate(e.data) { lines.append(cost) }
            let body = lines.isEmpty ? "Plan ready for your approval" : lines.joined(separator: " · ")
            return NotifyPrompt(kind: .planApproval, workID: workID, sessionID: "", ref: String(e.id), version: e.version, question: "",
                                options: [], body: shorten(body, to: maxBody))
        default:
            return nil
        }
    }

    /// For a question that cannot be answered in place (several questions, or pick-many), the first question's text, so the plain
    /// notice still says what is being asked. Nil when there is nothing better than the usual words.
    public static func plainBody(_ p: ChatPermission) -> String? {
        guard let q = p.questions.first, !q.question.isEmpty else { return nil }
        return shorten(q.question, to: maxBody)
    }

    public static func plainBody(_ e: WorkEntry) -> String? {
        guard e.isOpen, e.kind == "owner_question", ["", "consult"].contains(e.data.str("kind")),
              let q = e.questions.first, !q.question.isEmpty else { return nil }
        return shorten(q.question, to: maxBody)
    }

    private static func capped(_ labels: [String]) -> [String] {
        Array(labels.filter { !$0.isEmpty }.prefix(maxOptions))
    }

    private static func estimate(_ data: JSON) -> String? {
        guard let low = data.double("estimate_low_usd"), let high = data.double("estimate_high_usd"), high > 0 else { return nil }
        func usd(_ v: Double) -> String { String(format: "$%.2f", v) }
        return abs(high - low) < 0.005 ? "Estimated cost \(usd(high))" : "Estimated cost \(usd(low))–\(usd(high))"
    }

    /// One line, cut at a word-ish length with an ellipsis.
    public static func shorten(_ s: String, to limit: Int) -> String {
        let flat = s.split(whereSeparator: \.isNewline).joined(separator: " ").trimmingCharacters(in: .whitespaces)
        guard flat.count > limit else { return flat }
        return String(flat.prefix(limit - 1)).trimmingCharacters(in: .whitespaces) + "…"
    }

    // MARK: Keeping it with the notification

    /// Everything needed to answer later, as a property list, so a notification answered after a relaunch still works.
    public var userInfo: [String: Any] {
        ["kind": kind.rawValue, "work": workID, "session": sessionID, "ref": ref, "version": version,
         "question": question, "options": options, "body": body]
    }

    public init?(userInfo: [AnyHashable: Any]) {
        guard let kind = (userInfo["kind"] as? String).flatMap(Kind.init(rawValue:)) else { return nil }
        self.init(kind: kind, workID: userInfo["work"] as? String ?? "", sessionID: userInfo["session"] as? String ?? "",
                  ref: userInfo["ref"] as? String ?? "", version: (userInfo["version"] as? NSNumber)?.intValue ?? 0,
                  question: userInfo["question"] as? String ?? "", options: userInfo["options"] as? [String] ?? [],
                  body: userInfo["body"] as? String ?? "")
    }

    init(kind: Kind, workID: String, sessionID: String, ref: String, version: Int, question: String, options: [String], body: String) {
        self.kind = kind
        self.workID = workID
        self.sessionID = sessionID
        self.ref = ref
        self.version = version
        self.question = question
        self.options = options
        self.body = body
    }
}

extension ChatPermission {
    /// The pending permissions of a chat snapshot (GET /v1/sessions/{id}/chat), oldest first.
    public static func pending(in snapshot: JSON) -> [ChatPermission] {
        snapshot.list("permissions").compactMap(ChatPermission.init)
    }
}
