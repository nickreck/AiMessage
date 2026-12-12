import AgentKit
import AppKit
import SwiftUI

struct DetailView: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                HStack(spacing: 10) {
                    Image(systemName: StatusStyle.glyph(session.status))
                        .foregroundStyle(StatusStyle.color(session.status))
                        .font(.title2)
                    Text(session.name).font(.largeTitle.weight(.semibold)).textSelection(.enabled)
                }
                Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 6) {
                    field("Status", statusText)
                    field("Repository", session.repo.isEmpty ? "No repository" : session.repo)
                    field("Branch", session.branch.isEmpty ? "—" : session.branch + (session.baseBranch.isEmpty ? "" : " (from \(session.baseBranch))"))
                    field("Agent", session.tool.isEmpty ? "—" : session.tool)
                    field("Model", session.model.isEmpty ? "default" : session.model)
                    if !session.workdir.isEmpty { field("Folder", session.workdir) }
                    GridRow {
                        Text("Git").foregroundStyle(.secondary)
                        Text(session.gitSummary.isEmpty ? "—" : session.gitSummary)
                            .foregroundStyle(StatusStyle.tone(session.gitTone))
                    }
                    GridRow {
                        Text("Pull request").foregroundStyle(.secondary)
                        if let url = URL(string: session.prURL), !session.prURL.isEmpty {
                            Link("#\(session.prNumber)\(session.prState.isEmpty ? "" : " · " + session.prState.lowercased())", destination: url)
                        } else {
                            Text("None")
                        }
                    }
                }
                if !session.prompt.isEmpty {
                    Text(session.prompt)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                        .lineLimit(8)
                }
                actions
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
    }

    private var statusText: String {
        var text = session.status.isEmpty ? "unknown" : session.status
        if !session.activity.isEmpty { text += " · " + session.activity }
        if let code = session.exitCode { text += " · exit \(code)" }
        return text
    }

    private func field(_ label: String, _ value: String) -> some View {
        GridRow {
            Text(label).foregroundStyle(.secondary)
            Text(value).textSelection(.enabled)
        }
    }

    private var actions: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Button("Open") { model.openSession(session.id) }
                    .keyboardShortcut(.defaultAction)
                Button("Rename…") { model.present(.rename(session.id)) }
                Button("Change Model…") { model.present(.changeModel(session.id)) }
                Button("Retry") { model.retry(session.id) }
                    .disabled(!(session.can("retry") || session.exited))
            }
            HStack {
                Button("Show Changes") { model.present(.diff(session.id)) }
                Button("Ship…") { model.present(.ship(session.id)) }
                Button("Open Editor") { model.openHelper(kind: "editor", title: "Editor · \(session.name)", session: session) }
                Button("Open Lazygit") { model.openHelper(kind: "lazygit", title: "lazygit · \(session.name)", session: session) }
                Button("Show in Finder") { model.revealInFinder(session) }.disabled(session.workdir.isEmpty)
            }
            HStack {
                Button("Close") { model.close(session.id) }
                Button("Remove", role: .destructive) { model.remove(session.id) }
            }
        }
    }
}
