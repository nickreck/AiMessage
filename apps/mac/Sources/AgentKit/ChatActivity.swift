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
    /// What it was given and what came back, for showing it.
    public let input: String
    public let result: String
    /// The id of a background command, which is what the agent stops it by.
    public let shellID: String

    /// What is running now, oldest first. A command or subagent the agent is waiting on can only
    /// be running while it works, so once it is idle they are gone, whatever their calls say.
    /// A background command outlives the turn, and stays until the agent has been told it ended.
    public static func running(in messages: [ChatMessage], working: Bool) -> [ChatActivity] {
        var out: [ChatActivity] = []
        var stopped = Set<String>()
        for m in messages {
            for p in m.parts where p.kind == .tool {
                // Inputs are parsed only for the tools read here: a Read or Write input can be a whole file.
                switch p.tool {
                case "Agent", "Task":
                    if !p.done && working { out.append(make(p, m, .subagent, pick(fields(p.input), ["description", "subagent_type"], p.summary), background: false)) }
                case "Bash":
                    let args = fields(p.input)
                    let bg = (args["run_in_background"] as? Bool) == true
                    let title = pick(args, ["description", "command"], p.summary)
                    if bg && !p.finished { out.append(make(p, m, .process, title, background: true)) }
                    else if !bg && !p.done && working { out.append(make(p, m, .process, title, background: false)) }
                case "KillShell", "TaskStop":
                    let args = fields(p.input)
                    if let s = (args["shell_id"] ?? args["task_id"]) as? String { stopped.insert(s) }
                default: break
                }
            }
        }
        // A background command ends when the agent stops it; its result names the id it was given.
        return out.filter { a in
            guard a.background else { return true }
            return !stopped.contains { a.result.contains($0) }
        }
    }

    /// What is running in a thread: nothing once the agent has exited.
    public static func running(in state: ChatState) -> [ChatActivity] {
        state.exited ? [] : running(in: state.activityMessages, working: state.working)
    }

    /// What to pin in the bar. A quick foreground command comes and goes in a second, and pinning it
    /// makes the bar flash over the thread, so it only counts once its id is in `settled` (it has
    /// been running a while). Subagents and background commands are pinned at once.
    public static func pinned(_ items: [ChatActivity], settled: Set<String>) -> [ChatActivity] {
        items.filter { $0.kind == .subagent || $0.background || settled.contains($0.id) }
    }

    private static func make(_ p: ChatPart, _ m: ChatMessage, _ kind: Kind, _ title: String, background: Bool) -> ChatActivity {
        ChatActivity(id: p.toolID, messageID: m.id, kind: kind, title: title, background: background,
                     input: p.input, result: p.result, shellID: shell(p.result))
    }

    /// The id in "Command running in background with ID: abc123."
    private static func shell(_ result: String) -> String {
        guard let r = result.range(of: "ID: ") else { return "" }
        let word = result[r.upperBound...].split(whereSeparator: { $0.isWhitespace }).first ?? ""
        return String(word).trimmingCharacters(in: CharacterSet(charactersIn: ".,;"))
    }

    private static func fields(_ input: String) -> [String: Any] {
        (try? JSONSerialization.jsonObject(with: Data(input.utf8))) as? [String: Any] ?? [:]
    }

    private static func pick(_ args: [String: Any], _ keys: [String], _ fallback: String) -> String {
        for k in keys { if let v = args[k] as? String, !v.isEmpty { return v } }
        return fallback
    }
}
