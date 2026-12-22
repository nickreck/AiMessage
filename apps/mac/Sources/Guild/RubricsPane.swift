import AgentKit
import SwiftUI
import UniformTypeIdentifiers

/// The owner's rubric files as the daemon has them, and every call to /v1/rubrics.
@MainActor
final class RubricFilesModel: ObservableObject {
    @Published var library = RubricLibrary([:])
    @Published var loaded = false
    @Published var busy = false
    @Published var error = ""
    /// Per use: the files a drop refused, or why copying one in failed.
    @Published var dropProblems: [String: String] = [:]

    func load(_ model: AppModel) async {
        if SnapshotFixture.useFixtures { library = RubricLibrary(SnapshotFixture.rubricFiles); loaded = true; return }
        do {
            try await reload(model)
            error = ""
        } catch {
            self.error = "Could not load your rubrics: \(errorText(error))"
        }
        loaded = true
    }

    private func reload(_ model: AppModel) async throws {
        library = RubricLibrary(try await model.getJSON(RubricFiles.path()))
    }

    /// Reloads the list after a change. A failure is said in `error`, so a list that is out of date is never silent;
    /// `done` says what did work ("Saved").
    private func refresh(_ model: AppModel, after done: String) async {
        do {
            try await reload(model)
            error = ""
        } catch {
            self.error = "\(done), but the list could not be refreshed: \(errorText(error))"
        }
    }

    /// Saves a draft and returns the file as stored; a failure is thrown, in words the sheet shows.
    func save(_ model: AppModel, _ draft: RubricFileDraft) async throws -> RubricFile {
        if SnapshotFixture.useFixtures { throw RubricSaveFailure(errorDescription: "Saving is off in snapshots.") }
        busy = true
        defer { busy = false }
        let call = draft.request
        let reply = try await model.client.json(call.method, call.path, call.body)
        await refresh(model, after: "Saved")
        guard let reply = reply as? JSON, let file = RubricFile(reply) else {
            throw RubricSaveFailure(errorDescription: "The file was saved, but the daemon's reply could not be read. Close and open it again.")
        }
        return file
    }

    func remove(_ model: AppModel, use: String, _ file: RubricFile) async {
        if SnapshotFixture.useFixtures { return }
        busy = true
        defer { busy = false }
        do {
            _ = try await model.client.json("DELETE", RubricFiles.path(use, file: file.file))
        } catch {
            self.error = "Could not remove “\(file.name)”: \(errorText(error))"
            return
        }
        await refresh(model, after: "“\(file.name)” was removed")
    }

    /// Copies dropped files into a use. A taken name becomes "<name> 2"; other files are refused with a line.
    func add(_ model: AppModel, use: String, _ urls: [URL]) async {
        let drop = RubricFiles.read(urls)
        var problems = drop.refused.isEmpty ? [] : [drop.refused]
        if !SnapshotFixture.useFixtures && !drop.uploads.isEmpty {
            busy = true
            defer { busy = false }
            for u in drop.uploads {
                do {
                    _ = try await model.postJSON(RubricFiles.path(use), RubricFiles.createBody(file: u.file, content: u.content))
                } catch {
                    problems.append("“\(u.file)” was not added: \(errorText(error))")
                }
            }
            await refresh(model, after: "The dropped files were sent")
        }
        dropProblems[use] = problems.joined(separator: " ")
    }
}

/// A save that failed on the app's side, worded for the owner.
struct RubricSaveFailure: LocalizedError {
    let errorDescription: String?
}

/// What the editor sheet opens: a draft of a new or existing file.
struct RubricEditorItem: Identifiable {
    let id = UUID()
    let draft: RubricFileDraft
}

/// Settings > Rubrics, and the setup step: one section per use, each a list of markdown and Python files edited as
/// text in the app or dropped in from Finder. The files are the source of truth (~/.guild/rubrics/<use>).
struct RubricsPane: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var files = RubricFilesModel()
    /// For Share with repo.
    @StateObject private var cloud = CloudSyncModel(daemon: AppModel.shared.client)
    @State private var editing: RubricEditorItem?
    /// The use a drag is over, so its drop box lights up.
    @State private var dropTarget: String?

    var body: some View {
        Form {
            if !files.library.migrationError.isEmpty || !files.error.isEmpty {
                Section {
                    WarningLine(text: files.library.migrationError)
                    ErrorLine(text: files.error)
                }
            }
            Section { ShareErrorLine(cloud: cloud) }
            ForEach(files.library.uses) { use in section(use) }
            Section {
                Text("Every file applies to every project. Changes apply to new commissions; commissions already running keep the files they started with. Scripts run on this Mac with your permissions, so keep them to reading and checking.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
        .overlay { if !files.loaded { ProgressView() } }
        .task { await files.load(model) }
        .task { await cloud.loadForSharing() }
        .sheet(item: $editing) { e in
            RubricEditorSheet(files: files, draft: e.draft) { editing = nil }
                .environmentObject(model)
        }
    }

    private func section(_ use: RubricUse) -> some View {
        Section {
            Text(use.summary).font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            ForEach(use.files) { file in row(use, file) }
            dropBox(use)
            WarningLine(text: files.dropProblems[use.id] ?? "")
        } header: {
            HStack {
                Text(use.title)
                Spacer()
                if files.busy { ProgressView().controlSize(.small) }
                Button("New rubric") { editing = RubricEditorItem(draft: RubricFileDraft(use: use.id, kind: .markdown)) }
                Button("New script") { editing = RubricEditorItem(draft: RubricFileDraft(use: use.id, kind: .python, content: use.scriptTemplate)) }
            }
        }
        .onDrop(of: [.fileURL], isTargeted: Binding(get: { dropTarget == use.id }, set: { if $0 { dropTarget = use.id } else if dropTarget == use.id { dropTarget = nil } })) { providers in
            Task { await files.add(model, use: use.id, await fileURLs(providers)) }
            return true
        }
    }

    private func row(_ use: RubricUse, _ file: RubricFile) -> some View {
        HStack(spacing: AppSpacing.xl) {
            Image(systemName: file.kind == .python ? "terminal" : "doc.text")
                .foregroundStyle(.secondary).frame(width: 20)
                .accessibilityLabel(file.kind == .python ? "Script" : "Rubric")
            Text(file.name).font(AppFont.label).lineLimit(1)
            Spacer(minLength: AppSpacing.md)
            ShareWithRepoMenu(item: .rubric(use: use.id, file: file.file), cloud: cloud)
            Button { editing = RubricEditorItem(draft: RubricFileDraft(use: use.id, file: file)) } label: { Image(systemName: "pencil") }
                .buttonStyle(.borderless).help("Edit").accessibilityLabel("Edit \(file.name)")
            Button { remove(use, file) } label: { Image(systemName: "trash") }
                .buttonStyle(.borderless).help("Remove").accessibilityLabel("Remove \(file.name)")
        }
        .contentShape(Rectangle())
        .onTapGesture(count: 2) { editing = RubricEditorItem(draft: RubricFileDraft(use: use.id, file: file)) }
    }

    private func dropBox(_ use: RubricUse) -> some View {
        Label(use.files.isEmpty ? "No files yet. Drop Markdown or Python files here to copy them in." : "Drop Markdown or Python files here to copy them in.",
              systemImage: "square.and.arrow.down")
            .font(AppFont.meta).foregroundStyle(.secondary)
            .frame(maxWidth: .infinity, minHeight: 36)
            .background(dropTarget == use.id ? Color.accentColor.opacity(0.15) : Color.clear, in: RoundedRectangle(cornerRadius: AppRadius.control))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.control).strokeBorder(.separator, style: StrokeStyle(lineWidth: 1, dash: [4])))
    }

    private func remove(_ use: RubricUse, _ file: RubricFile) {
        guard confirmAction("Remove “\(file.name)”?", "The file is deleted from \(use.title.lowercased()). Commissions already running keep their copy. This cannot be undone.", "Remove") else { return }
        Task { await files.remove(model, use: use.id, file) }
    }
}

/// The file URLs a drop carries.
@MainActor
private func fileURLs(_ providers: [NSItemProvider]) async -> [URL] {
    var out: [URL] = []
    for p in providers {
        let url: URL? = await withCheckedContinuation { done in
            _ = p.loadObject(ofClass: URL.self) { url, _ in done.resume(returning: url) }
        }
        if let url { out.append(url) }
    }
    return out
}
