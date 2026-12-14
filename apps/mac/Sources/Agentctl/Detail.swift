import AgentKit
import AppKit
import SwiftUI

struct DetailView: View {
    @EnvironmentObject var model: AppModel
    let session: Session

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                header
                actions
                gitSection
                ActivitySection(session: session)
                if model.isCompare(session.id), let other = model.comparePartner(of: session.id) {
                    compareSection(other)
                }
                if !session.prompt.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("Prompt").font(.caption).foregroundStyle(.secondary)
                        Text(session.prompt)
                            .font(.callout)
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                            .lineLimit(8)
                    }
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(session.name).font(.title2.bold()).textSelection(.enabled)
            HStack(spacing: 6) {
                StatusDot(status: session.status)
                Text(statusText)
            }
            .foregroundStyle(model.theme.tone(StatusGlyph.tone(session.status)))
            Text("\(session.tool.isEmpty ? "unknown agent" : session.tool.capitalized) · \(session.model.isEmpty ? "default model" : session.model)")
                .foregroundStyle(.secondary)
            if !session.workdir.isEmpty {
                Text(session.workdir).font(.caption.monospaced()).foregroundStyle(.tertiary).textSelection(.enabled)
            }
        }
    }

    private var statusText: String {
        var text = StatusGlyph.words(session.status)
        if !session.activity.isEmpty { text += " · " + session.activity }
        if let code = session.exitCode { text += " · exit \(code)" }
        return text
    }

    @ViewBuilder
    private var gitSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            if !session.branch.isEmpty || !session.gitSummary.isEmpty {
                let branch = session.branch + (session.baseBranch.isEmpty ? "" : " (from \(session.baseBranch))")
                let text = [branch, session.gitSummary].filter { !$0.isEmpty }.joined(separator: " · ")
                Label(text, systemImage: "arrow.triangle.branch")
                    .foregroundStyle(StatusStyle.tone(session.gitTone))
                    .textSelection(.enabled)
            }
            if let url = URL(string: session.prURL), !session.prURL.isEmpty {
                Label {
                    Link("#\(session.prNumber)\(session.prState.isEmpty ? "" : " · " + session.prState.lowercased())", destination: url)
                } icon: {
                    Image(systemName: "arrow.triangle.pull")
                }
            }
            if !session.repo.isEmpty {
                Label(session.repo, systemImage: "shippingbox").foregroundStyle(.secondary)
            }
        }
    }

    private var actions: some View {
        HStack(spacing: 10) {
            Button("Open") { model.selectedID = session.id; model.openSession(session.id) }
                .buttonStyle(KeyButtonStyle(key: "↩", prominent: true))
                .keyboardShortcut(.defaultAction)
            Button("Ship") { model.present(.ship(session.id)) }
                .buttonStyle(KeyButtonStyle(key: model.firstKey("ship")))
            if session.can("retry") || session.exited {
                Button("Retry") { model.retry(session.id) }
                    .buttonStyle(KeyButtonStyle(key: "f"))
            }
            Menu("More") { SessionMenu(session: session) }
                .menuStyle(.borderlessButton)
                .fixedSize()
        }
    }

    private func compareSection(_ other: Session) -> some View {
        let pair = [session, other].sorted { ($0.tool == "claude" ? 0 : 1) < ($1.tool == "claude" ? 0 : 1) }
        return VStack(alignment: .leading, spacing: 8) {
            Text("Compare · " + pair.map { $0.tool.capitalized }.joined(separator: " vs ")).font(.headline)
            ForEach(pair) { s in
                HStack(spacing: 8) {
                    StatusDot(status: s.status)
                    Text(s.tool.capitalized).fontWeight(.medium)
                    Text(s.model.isEmpty ? "default model" : s.model).foregroundStyle(.secondary)
                    if !s.gitSummary.isEmpty {
                        Text(s.gitSummary).foregroundStyle(StatusStyle.tone(s.gitTone))
                    }
                }
                .font(.callout)
                .lineLimit(1)
            }
            Button("Open side by side") { model.openSideBySide(session.id) }
                .buttonStyle(KeyButtonStyle(key: "", prominent: true))
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.quaternary, in: RoundedRectangle(cornerRadius: 8))
    }
}
