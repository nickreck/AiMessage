import Foundation

/// Something the agent has going besides the reply itself: a subagent it started, or a
/// command it is running. Worked out from the tool calls in the thread, so it needs nothing
/// from the daemon and survives a reload.
public struct ChatActivity: Identifiable, Equatable, Sendable {
    public enum Kind: Sendable { case subagent, process }
    /// The tool call's id.
    public let id: String
    /// The message holding the call, so a click can scroll to it.
    public let messageID: String
    public let kind: Kind
    public let title: String
    /// Set for a command started in the background, which outlives its tool call.
    public let background: Bool

    /// What is running now, oldest first.
    public static func running(in messages: [ChatMessage]) -> [ChatActivity] {
        var out: [ChatActivity] = []
        var stopped = Set<String>()
        for m in messages {
            for p in m.parts where p.kind == .tool {
                let args = fields(p.input)
                switch p.tool {
                case "Agent", "Task":
                    if !p.done { out.append(.init(id: p.toolID, messageID: m.id, kind: .subagent, title: pick(args, ["description", "subagent_type"], p.summary), background: false)) }
                case "Bash":
                    let bg = (args["run_in_background"] as? Bool) == true
                    if bg || !p.done { out.append(.init(id: p.toolID, messageID: m.id, kind: .process, title: pick(args, ["description", "command"], p.summary), background: bg)) }
                case "KillShell", "TaskStop":
                    if let s = (args["shell_id"] ?? args["task_id"]) as? String { stopped.insert(s) }
                default: break
                }
            }
        }
        // A background command ends when the agent stops it; its result names the id it was given.
        return out.filter { a in
            guard a.background, let p = part(a.id, in: messages) else { return true }
            return !stopped.contains { p.result.contains($0) }
        }
    }

    private static func part(_ id: String, in messages: [ChatMessage]) -> ChatPart? {
        for m in messages { if let p = m.parts.first(where: { $0.toolID == id }) { return p } }
        return nil
    }

    private static func fields(_ input: String) -> [String: Any] {
        (try? JSONSerialization.jsonObject(with: Data(input.utf8))) as? [String: Any] ?? [:]
    }

    private static func pick(_ args: [String: Any], _ keys: [String], _ fallback: String) -> String {
        for k in keys { if let v = args[k] as? String, !v.isEmpty { return v } }
        return fallback
    }
}
