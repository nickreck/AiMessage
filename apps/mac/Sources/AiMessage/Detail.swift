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
                SessionAnalyticsSection(session: session)
                if model.isCompare(session.id), let other = model.comparePartner(of: session.id) {
                    compareSection(other)
                }
                if !session.prompt.isEmpty {
                    VStack(alignment: .leading, spacing: AppSpacing.xs) {
                        Text("Prompt").font(AppFont.meta).foregroundStyle(.secondary)
                        Text(session.prompt)
                            .font(AppFont.body)
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                            .lineLimit(8)
                    }
                }
            }
            .padding(AppSpacing.wide)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text(session.name).font(.title2.bold()).textSelection(.enabled)
                .lineLimit(2)
                .truncationMode(.middle)
                .help(session.name)
            HStack(spacing: AppSpacing.sm) {
                StatusDot(status: session.status)
                Text(statusText)
            }
            .foregroundStyle(model.theme.tone(StatusGlyph.tone(session.status)))
            Text("\(session.tool.isEmpty ? "unknown agent" : session.tool.capitalized) · \(session.model.isEmpty ? "default model" : session.model)")
                .foregroundStyle(.secondary)
        }
    }

    private var statusText: String {
        var text = StatusGlyph.words(session.status)
        if !session.activity.isEmpty { text += " · " + session.activity }
        if let code = session.exitCode { text += " · exit \(code)" }
        return text
    }

    private var gitSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Git").font(AppFont.section)
            if !session.gitSummary.isEmpty {
                Label(session.gitSummary, systemImage: "checkmark.seal")
                    .foregroundStyle(StatusStyle.tone(session.gitTone))
            }
            if !session.branch.isEmpty {
                fact("Branch", session.branch + (session.baseBranch.isEmpty ? "" : "  ←  " + session.baseBranch), "arrow.triangle.branch")
            }
            if !session.repo.isEmpty { fact("Repo", session.repo, "shippingbox") }
            if !session.worktree.isEmpty {
                HStack(spacing: AppSpacing.md) {
                    fact("Worktree", session.worktree, "folder", mono: true)
                    Button("Show in Finder") { model.revealInFinder(session) }.buttonStyle(.link).font(AppFont.meta)
                }
            }
            if !session.startedAt.isEmpty { fact("Started", session.startedAt, "clock") }
            if let url = URL(string: session.prURL), !session.prURL.isEmpty {
                Label {
                    Link("#\(session.prNumber)\(session.prState.isEmpty ? "" : " · " + session.prState.lowercased())", destination: url)
                } icon: {
                    Image(systemName: "arrow.triangle.pull")
                }
            }
        }
        .font(AppFont.body)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func fact(_ title: String, _ value: String, _ symbol: String, mono: Bool = false) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Image(systemName: symbol).foregroundStyle(.secondary).frame(width: 16)
            Text(title).foregroundStyle(.secondary).frame(width: 70, alignment: .leading)
            Text(value).font(mono ? .callout.monospaced() : .callout).textSelection(.enabled).lineLimit(2)
        }
    }

    private var actions: some View {
        HStack(spacing: AppSpacing.lg) {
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
        return VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Compare · " + pair.map { $0.tool.capitalized }.joined(separator: " vs ")).font(AppFont.section)
            ForEach(pair) { s in
                HStack(spacing: AppSpacing.md) {
                    StatusDot(status: s.status)
                    Text(s.tool.capitalized).fontWeight(.medium)
                    Text(s.model.isEmpty ? "default model" : s.model).foregroundStyle(.secondary)
                    if !s.gitSummary.isEmpty {
                        Text(s.gitSummary).foregroundStyle(StatusStyle.tone(s.gitTone))
                    }
                }
                .font(AppFont.body)
                .lineLimit(1)
            }
            Button("Open side by side") { model.openSideBySide(session.id) }
                .buttonStyle(KeyButtonStyle(key: "", prominent: true))
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.quaternary, in: RoundedRectangle(cornerRadius: AppRadius.field))
    }
}
