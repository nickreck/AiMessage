import AgentKit
import AppKit
import UserNotifications

/// The buttons of system notifications. A category says which buttons a notification has, and the system needs it registered before
/// the notification is added. Notices of a fixed shape share a category; one with its own options gets its own, and only the
/// newest few are kept.
@MainActor
final class NotifyCategories {
    static let shared = NotifyCategories()
    private static let keep = 20
    private nonisolated static let ownPrefix = "aimessage.q."
    private var own: [UNNotificationCategory] = []

    private static func category(id: String, _ prompt: NotifyPrompt) -> UNNotificationCategory {
        let actions: [UNNotificationAction] = prompt.actions.map { a in
            if a.takesText {
                return UNTextInputNotificationAction(identifier: a.id, title: a.label, options: [], textInputButtonTitle: "Send",
                                                     textInputPlaceholder: a.placeholder)
            }
            return UNNotificationAction(identifier: a.id, title: a.label, options: a.destructive ? [.destructive] : [])
        }
        return UNNotificationCategory(identifier: id, actions: actions, intentIdentifiers: [], options: [])
    }

    private var fixed: [UNNotificationCategory] {
        NotifyPrompt.fixedShapes.compactMap { p in p.fixedCategory.map { NotifyCategories.category(id: $0, p) } }
    }

    /// Makes sure the notification's buttons exist, and returns the category id to put on it.
    func register(_ prompt: NotifyPrompt, request: String) -> String {
        if let shared = prompt.fixedCategory {
            publish()
            return shared
        }
        let id = NotifyCategories.ownPrefix + request
        own.removeAll { $0.identifier == id }
        own.append(NotifyCategories.category(id: id, prompt))
        if own.count > NotifyCategories.keep { own.removeFirst(own.count - NotifyCategories.keep) }
        publish()
        return id
    }

    /// At launch: the fixed categories again, and the own ones of notifications still in Notification Center, so their buttons
    /// keep working after a relaunch.
    func restore() {
        guard Bundle.main.bundleIdentifier != nil else { return }
        UNUserNotificationCenter.current().getDeliveredNotifications { delivered in
            let found: [(String, NotifyPrompt)] = delivered.compactMap { n in
                let c = n.request.content
                guard c.categoryIdentifier.hasPrefix(NotifyCategories.ownPrefix),
                      let info = c.userInfo["prompt"] as? [String: Any], let p = NotifyPrompt(userInfo: info) else { return nil }
                return (c.categoryIdentifier, p)
            }
            Task { @MainActor in
                for (id, p) in found where !self.own.contains(where: { $0.identifier == id }) {
                    self.own.append(NotifyCategories.category(id: id, p))
                }
                if self.own.count > NotifyCategories.keep { self.own.removeFirst(self.own.count - NotifyCategories.keep) }
                self.publish()
            }
        }
    }

    private func publish() {
        guard Bundle.main.bundleIdentifier != nil else { return }
        UNUserNotificationCenter.current().setNotificationCategories(Set(fixed + own))
    }
}

extension AppModel {
    /// What a waiting item asks, fetched when its notice is about to show. Anything that goes wrong gives nothing, and the notice
    /// stays plain.
    func noticeDetails(id: String, isWork: Bool, status: String, entryKind: String, entryID: String)
        async -> (prompt: NotifyPrompt?, plainBody: String?, entry: WorkEntry?) {
        if isWork {
            guard entryKind == "owner_question" || entryKind == "approval_request" else { return (nil, nil, nil) }
            guard let obj = try? await getJSON("/v1/work/\(id)"), let detail = WorkDetail(obj),
                  let entry = detail.openItems.first(where: { String($0.id) == entryID }) else { return (nil, nil, nil) }
            let prompt = NotifyPrompt.work(workID: id, entry)
            return (prompt, prompt == nil ? NotifyPrompt.plainBody(entry) : nil, entry)
        }
        guard status == "approval" else { return (nil, nil, nil) }
        // Terminal sessions have no chat, so the fetch fails and the notice stays plain.
        guard let snap = try? await getJSON("/v1/sessions/\(id)/chat?limit=1"),
              let first = ChatPermission.pending(in: snap).first else { return (nil, nil, nil) }
        let prompt = NotifyPrompt.chat(sessionID: id, first)
        return (prompt, prompt == nil ? NotifyPrompt.plainBody(first) : nil, nil)
    }

    /// Sends an answer from a notice. False when it did not go (already answered, changed since, daemon not ready).
    @discardableResult
    func send(_ answer: NotifyPrompt.Answer) async -> Bool {
        switch answer {
        case .chatAllow(let session, let permission, let allow):
            return await sendPermission(session, ["id": permission, "allow": allow])
        case .chatAnswers(let session, let permission, let answers):
            return await sendPermission(session, ["id": permission, "answers": answers])
        case .workAnswer(let work, let entry, let answers, let text, let youDecide):
            return await answerWork(work, entry: entry, answers: answers, text: text, youDecide: youDecide)
        case .approve(let work, let version):
            return await approvePlan(work, version: version)
        case .sendBack(let work, let version, let reason):
            return await rejectPlan(work, version: version, reason: reason)
        }
    }

    private func sendPermission(_ session: String, _ body: JSON) async -> Bool {
        do {
            _ = try await postJSON("/v1/sessions/\(session)/chat/permission", body)
            return true
        } catch {
            showError(error)
            return false
        }
    }

    /// Answers from a system notification's button without bringing the window forward. When the answer cannot be sent, a plain
    /// notification says so and opens the item.
    func answerFromNotification(_ prompt: NotifyPrompt, action: String, text: String?, title: String) async {
        if let answer = prompt.answer(action: action, text: text), await send(answer) { return }
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = "Couldn't send your answer. Open it to answer there."
        content.sound = .default
        content.userInfo = prompt.workID.isEmpty ? ["session": prompt.sessionID] : ["work": prompt.workID]
        let request = UNNotificationRequest(identifier: "aimessage-answer-failed-\(UUID().uuidString)", content: content, trigger: nil)
        try? await UNUserNotificationCenter.current().add(request)
    }
}
