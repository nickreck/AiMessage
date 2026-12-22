import AgentKit
import SwiftUI

/// The Related work section of a commission or an errand: the items it builds on, the items built on it and the items
/// related to it, with Keep and Not related for the suggestions and Link to… for a link of your own.
struct RelatedWorkSection: View {
    @EnvironmentObject var model: AppModel
    let itemID: String
    let repo: String

    @State private var links: [ItemLink] = []
    @State private var error = ""
    @State private var linking = false

    /// An errand can be linked; a commission's own manager, worker and reviewer cannot.
    static func isLinkable(_ session: Session) -> Bool {
        session.workID.isEmpty && !["manager", "worker", "reviewer"].contains(session.role)
    }

    private var groups: [RelatedGroup] { RelatedWork.groups(links: links, selfID: itemID) }

    var body: some View {
        WorkSection(title: "Related work", trailing: { actions }) {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                if groups.isEmpty {
                    Text("No related work yet.").font(AppFont.meta).foregroundStyle(.secondary)
                }
                ForEach(groups) { group in
                    VStack(alignment: .leading, spacing: AppSpacing.md) {
                        Text(group.title).font(AppFont.label)
                        ForEach(group.rows) { row in rowView(row) }
                    }
                }
                if !error.isEmpty {
                    Text(error).font(AppFont.meta).foregroundStyle(.red).textSelection(.enabled)
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .task(id: "\(itemID)-\(model.linksRevision)") { await load() }
        .sheet(isPresented: $linking) {
            LinkToSheet(itemID: itemID, repo: repo) { Task { await load() } }
        }
    }

    private var actions: some View {
        Button("Link to…") { linking = true }
            .buttonStyle(.borderless)
            .help(model.tip("Link this to another commission or errand"))
    }

    private func rowView(_ row: RelatedRow) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                Button { open(row.item) } label: {
                    HStack(spacing: AppSpacing.sm) {
                        Text(row.item.title.isEmpty ? row.item.kindText : row.item.title).font(AppFont.label)
                        TonePill(text: row.item.kindText, tone: .quiet)
                        if row.suggested { TonePill(text: "Suggested", tone: .wait) }
                    }
                }
                .buttonStyle(.plain)
                if !row.reason.isEmpty {
                    Text(row.reason).font(AppFont.meta).foregroundStyle(.secondary).textSelection(.enabled)
                }
            }
            Spacer(minLength: 0)
            if row.suggested {
                Button("Keep") { act { _ = try await model.postJSON(LinkRequests.confirm(row.id)) } }
                Button("Not related") { remove(row) }
            } else {
                Button("Remove link") { remove(row) }
                    .buttonStyle(.borderless)
                    .help(model.tip("Remove this link; the two items stay"))
            }
        }
        .contextMenu {
            if !row.suggested { Button("Remove link") { remove(row) } }
        }
    }

    private func open(_ item: LinkItem) {
        if item.isCommission { model.openWork(item.id) } else { model.openSession(item.id) }
    }

    private func remove(_ row: RelatedRow) {
        act { _ = try await model.client.delete(LinkRequests.remove(row.id)) }
    }

    private func act(_ work: @escaping () async throws -> Void) {
        Task {
            do { try await work(); error = "" } catch { self.error = (error as? DaemonError)?.description ?? error.localizedDescription }
            await load()
        }
    }

    private func load() async {
        do {
            links = LinkList.decode(try await model.getJSON(LinkRequests.list(item: itemID)))
            error = ""
        } catch {
            self.error = (error as? DaemonError)?.description ?? error.localizedDescription
        }
    }
}

/// Picks another commission or errand of the project and how it is linked.
private struct LinkToSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let itemID: String
    let repo: String
    let linked: () -> Void

    @State private var other = ""
    @State private var buildsOn = true
    @State private var error = ""

    private struct Choice: Identifiable {
        let id: String
        let title: String
    }

    /// The project's commissions and errands, not this item and not a commission's own agents.
    private var choices: [Choice] {
        let commissions = model.works.filter { $0.repo == repo && $0.id != itemID }
            .map { Choice(id: $0.id, title: "Commission: \($0.title)") }
        let errands = model.sessions.filter { $0.repo == repo && $0.id != itemID && RelatedWorkSection.isLinkable($0) }
            .map { Choice(id: $0.id, title: "Errand: \($0.name)") }
        return commissions + errands
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Link to…").font(AppFont.section)
            Picker("Work", selection: $other) {
                Text("Choose…").tag("")
                ForEach(choices) { Text($0.title).tag($0.id) }
            }
            Picker("How", selection: $buildsOn) {
                Text("This builds on it").tag(true)
                Text("Related to").tag(false)
            }
            .pickerStyle(.segmented)
            if !error.isEmpty { Text(error).font(AppFont.meta).foregroundStyle(.red).textSelection(.enabled) }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Link") { create() }.keyboardShortcut(.defaultAction).disabled(other.isEmpty)
            }
        }
        .padding(AppSpacing.section)
        .frame(width: 440)
    }

    private func create() {
        Task {
            do {
                _ = try await model.postJSON(LinkRequests.create, LinkRequests.body(from: itemID, to: other, buildsOn: buildsOn))
                linked()
                dismiss()
            } catch {
                self.error = (error as? DaemonError)?.description ?? error.localizedDescription
            }
        }
    }
}
