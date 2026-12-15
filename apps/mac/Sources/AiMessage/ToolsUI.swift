import AgentKit
import AppKit
import SwiftUI

/// Loads GET /v1/tools off the main actor and holds the rows for the Tools pane and onboarding.
@MainActor
final class ToolsState: ObservableObject {
    @Published var tools: [JSON] = []
    @Published var loading = false
    @Published var error = ""

    func load(_ model: AppModel) async {
        loading = true; error = ""
        defer { loading = false }
        do { tools = try await model.getJSON("/v1/tools").list("tools") }
        catch { self.error = errorText(error) }
    }
}

/// One agent CLI: where it is, which version, whether it is signed in, and how to fix it.
/// Older daemons only send name/path/authenticated/error; every extra field is optional here.
struct ToolStatusRow: View {
    @EnvironmentObject var model: AppModel
    let tool: JSON
    var refresh: () -> Void = {}

    private var name: String { tool.str("name") }
    private var title: String { name == "cursor" ? "Cursor Agent (Grok models)" : name.capitalized }
    private var path: String { tool.str("path") }
    private var found: Bool { tool["found"] != nil ? tool.bool("found") : !path.isEmpty }
    private var signedIn: Bool { tool.bool("authenticated") }
    private var installCommand: String { tool.str("install_command") }

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: signedIn ? "checkmark.circle.fill" : (found ? "exclamationmark.circle" : "xmark.circle"))
                .foregroundStyle(signedIn ? .green : .orange)
                .font(.title3)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title).font(.headline)
                    if !tool.str("version").isEmpty {
                        Text(tool.str("version")).font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                }
                if found {
                    Text(path).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                    Text(signedIn ? "Signed in" : "Installed, but not signed in").font(.callout)
                } else {
                    Text("Not installed").font(.callout)
                    let hint = tool.str("install_hint")
                    if !hint.isEmpty { Text(hint).font(.caption).foregroundStyle(.secondary).textSelection(.enabled) }
                }
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 6) {
                if !found && !installCommand.isEmpty {
                    Button("Install") { Task { await model.installTool(name); refresh() } }
                        .help("Runs: \(installCommand)")
                }
                if found && !signedIn {
                    Button("Sign in") { model.signIn(tool: name, path: path) }
                }
            }
        }
        .padding(.vertical, 2)
    }
}
