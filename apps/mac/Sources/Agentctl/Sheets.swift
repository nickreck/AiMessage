import AgentKit
import AppKit
import SwiftUI
import UniformTypeIdentifiers

// MARK: Ship

struct ShipSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let sessionID: String
    @State private var message = ""
    @State private var title = ""
    @State private var bodyText = ""
    @State private var base = ""
    @State private var commit = true
    @State private var push = true
    @State private var openPR = true
    @State private var method = "squash"
    @State private var busy = ""
    @State private var error = ""
    @State private var result = ""

    private var session: Session? { model.session(sessionID) }

    private var basePlaceholder: String {
        guard let b = session?.baseBranch, !b.isEmpty else { return "Repository default" }
        return b
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            SheetHeader(title: "Ship", subtitle: session.map { "\($0.name) · \($0.branch)" } ?? "")
            Form {
                TextField("Commit message", text: $message)
                TextField("Pull request title", text: $title)
                TextField("Base branch", text: $base, prompt: Text(basePlaceholder))
                VStack(alignment: .leading, spacing: 4) {
                    Text("Pull request body")
                    TextEditor(text: $bodyText)
                        .frame(minHeight: 100)
                        .overlay(RoundedRectangle(cornerRadius: 5).stroke(.separator))
                }
                HStack {
                    Toggle("Commit", isOn: $commit)
                    Toggle("Push", isOn: $push)
                    Toggle("Open PR", isOn: $openPR)
                }
                if let s = session, s.prNumber > 0 {
                    LabeledContent("Pull request", value: "#\(s.prNumber) \(s.prState.lowercased())")
                    Picker("Merge method", selection: $method) {
                        Text("Squash").tag("squash")
                        Text("Merge commit").tag("merge")
                        Text("Rebase").tag("rebase")
                    }
                }
            }
            .formStyle(.columns)
            ErrorLine(text: error)
            if !result.isEmpty { Text(result).font(.callout).textSelection(.enabled) }
            HStack {
                if !busy.isEmpty { ProgressView().controlSize(.small); Text(busy).foregroundStyle(.secondary) }
                Spacer()
                Button("Draft with AI") { Task { await draft() } }.disabled(!busy.isEmpty)
                if let s = session, s.prNumber > 0 {
                    Button("Merge") { Task { await merge() } }.disabled(!busy.isEmpty)
                }
                Button("Ship") { Task { await ship() } }
                    .keyboardShortcut(.defaultAction)
                    .disabled(!busy.isEmpty || (commit && message.trimmingCharacters(in: .whitespaces).isEmpty))
            }
        }
        .padding(20)
        .frame(width: 560)
    }

    private func draft() async {
        busy = "Drafting…"; error = ""
        defer { busy = "" }
        do {
            let obj = try await model.postJSON("/v1/sessions/\(sessionID)/ship/text")
            title = obj.str("title")
            bodyText = obj.str("body")
            if message.isEmpty { message = title }
        } catch { self.error = errorText(error) }
    }

    private func ship() async {
        busy = "Shipping…"; error = ""; result = ""
        defer { busy = "" }
        do {
            let obj = try await model.postJSON("/v1/sessions/\(sessionID)/ship", [
                "commit": commit, "message": message, "push": push, "open_pr": openPR, "title": title, "body": bodyText,
                "base": base.trimmingCharacters(in: .whitespaces),
            ])
            let pr = obj.obj("pr")
            var parts: [String] = []
            if obj.bool("committed") { parts.append("committed") }
            if obj.bool("pushed") { parts.append("pushed") }
            if let n = pr.int("number"), n > 0 { parts.append("PR #\(n) \(pr.str("url"))") }
            result = parts.isEmpty ? "Nothing to ship." : "Done: " + parts.joined(separator: ", ")
            await model.reloadSessions()
        } catch { self.error = errorText(error) }
    }

    private func merge() async {
        busy = "Merging…"; error = ""; result = ""
        defer { busy = "" }
        do {
            _ = try await model.postJSON("/v1/sessions/\(sessionID)/merge", ["method": method])
            result = "Merged."
            await model.reloadSessions()
        } catch { self.error = errorText(error) }
    }
}

// MARK: Change model

struct ChangeModelSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let sessionID: String
    @State private var models: [JSON] = []
    @State private var sel: String?
    @State private var typing = false
    @State private var typed = ""
    @State private var summary = ""
    @State private var needsConfirm = false
    @State private var busy = false
    @State private var error = ""

    private var session: Session? { model.session(sessionID) }

    /// The model asked for: the picked row, or the typed id behind "Other…".
    private var choice: String { sel == ModelChoice.other ? typed.trimmingCharacters(in: .whitespaces) : (sel ?? "") }
    private var chosenTool: String {
        models.first { $0.str("id") == choice }?.str("tool") ?? Compare.modelTool(choice)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "Change model", subtitle: session.map { "\($0.name) · now \($0.tool) \($0.model.isEmpty ? "default" : $0.model)" } ?? "")
            if needsConfirm {
                Text("Switching agents starts a new conversation. This summary carries the work over; edit it if needed.")
                    .font(.callout).foregroundStyle(.secondary)
                TextEditor(text: $summary)
                    .font(.system(.callout, design: .monospaced))
                    .frame(minHeight: 180)
                    .overlay(RoundedRectangle(cornerRadius: 5).stroke(.separator))
            } else if typing {
                Text("Type a model id.").font(.callout).foregroundStyle(.secondary)
                ModelOtherField(text: $typed) { Task { await change(confirm: false) } }
            } else {
                Text("Which model should it use? Press / to search.").font(.callout).foregroundStyle(.secondary)
                ModelPickList(models: ModelChoice.ordered(models), current: session?.model ?? "",
                              configured: model.settings.str("model"), selection: $sel) { id in
                    if id == ModelChoice.other { typing = true } else { Task { await change(confirm: false) } }
                }
                .frame(height: 300)
            }
            ErrorLine(text: error)
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                if needsConfirm {
                    Button("Back") { needsConfirm = false }.disabled(busy).keyboardShortcut(.cancelAction)
                    Button("Confirm") { Task { await change(confirm: true) } }
                        .keyboardShortcut(.defaultAction).disabled(busy)
                } else if typing {
                    Button("Back") { typing = false; error = "" }.keyboardShortcut(.cancelAction)
                    Button("Change") { Task { await change(confirm: false) } }
                        .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                        .keyboardShortcut(.defaultAction).disabled(busy || choice.isEmpty)
                } else {
                    Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                    Button("Change") {
                        if sel == ModelChoice.other { typing = true } else { Task { await change(confirm: false) } }
                    }
                    .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                    .keyboardShortcut(.defaultAction).disabled(busy || sel == nil)
                }
            }
        }
        .padding(20)
        .frame(width: 520)
        .task {
            do { models = try await model.getJSON("/v1/models").list("models") }
            catch { self.error = "Could not load models: \(errorText(error))" }
            sel = ModelChoice.start(ModelChoice.ordered(models), prefer: session?.model ?? "", configured: "")
        }
    }

    private func change(confirm: Bool) async {
        guard !choice.isEmpty, !busy else { return }
        busy = true; error = ""
        defer { busy = false }
        var body: JSON = ["model": choice, "tool": chosenTool]
        if confirm { body["confirm"] = true; body["summary"] = summary }
        do {
            _ = try await model.postJSON("/v1/sessions/\(sessionID)/model", body)
            await model.reloadSessions()
            dismiss()
        } catch let e as DaemonError where e.status == 409 && !confirm {
            summary = e.payload.str("summary")
            needsConfirm = true
        } catch { self.error = errorText(error) }
    }
}

// MARK: Rename

struct RenameSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let sessionID: String
    @State private var name = ""
    @State private var error = ""
    @State private var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Rename session").font(.title3.bold())
            TextField("Name", text: $name)
                .textFieldStyle(.roundedBorder)
                .onSubmit { Task { await save() } }
            ErrorLine(text: error)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Rename") { Task { await save() } }
                    .buttonStyle(KeyButtonStyle(key: "", prominent: true))
                    .keyboardShortcut(.defaultAction)
                    .disabled(busy || name.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
        .padding(20)
        .frame(width: 420)
        .onAppear { name = model.session(sessionID)?.name ?? "" }
    }

    private func save() async {
        busy = true; error = ""
        defer { busy = false }
        do {
            try await model.rename(sessionID, to: name.trimmingCharacters(in: .whitespaces))
            dismiss()
        } catch { self.error = errorText(error) }
    }
}

// MARK: Diff

struct DiffSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let sessionID: String
    @State private var lines: [String] = []
    @State private var loading = true
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "Changes", subtitle: model.session(sessionID)?.name ?? "")
            if loading { ProgressView() }
            ErrorLine(text: error)
            if !loading, error.isEmpty, lines.isEmpty {
                Text("No changes.").foregroundStyle(.secondary)
            }
            ScrollView([.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(lines.indices, id: \.self) { i in
                        Text(lines[i].isEmpty ? " " : lines[i])
                            .font(.system(.callout, design: .monospaced))
                            .foregroundStyle(color(lines[i]))
                            .textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(8)
            }
            .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: 6))
            HStack {
                Button("Copy") { copyToPasteboard(lines.joined(separator: "\n")) }.disabled(lines.isEmpty)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(minWidth: 760, minHeight: 520)
        .task {
            do {
                let obj = try await model.getJSON("/v1/sessions/\(sessionID)/diff")
                let text = obj.str("diff")
                lines = text.isEmpty ? [] : text.components(separatedBy: "\n")
            } catch { self.error = errorText(error) }
            loading = false
        }
    }

    private func color(_ line: String) -> Color {
        if line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("diff ") { return .secondary }
        if line.hasPrefix("+") { return .green }
        if line.hasPrefix("-") { return .red }
        if line.hasPrefix("@@") { return .blue }
        return .primary
    }
}

// MARK: Doctor

struct DoctorSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var report = ""
    @State private var loading = true
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SheetHeader(title: "Doctor")
            if loading { ProgressView() }
            ErrorLine(text: error)
            MonoText(text: report)
            HStack {
                Button("Copy") { copyToPasteboard(report) }.disabled(report.isEmpty)
                Button("Run again") { Task { await run() } }.disabled(loading)
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(minWidth: 640, minHeight: 420)
        .task { await run() }
    }

    private func run() async {
        loading = true; error = ""
        defer { loading = false }
        do { report = try await model.getJSON("/v1/doctor").str("report") }
        catch { self.error = errorText(error) }
    }
}

// MARK: Update

struct UpdateSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let info = model.update ?? [:]
        let latest = info.str("latest")
        let available = info.bool("available") || (!latest.isEmpty && latest != info.str("version"))
        VStack(alignment: .leading, spacing: 12) {
            SheetHeader(title: "Updates")
            Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 6) {
                GridRow { Text("Installed").foregroundStyle(.secondary); Text(info.str("version").isEmpty ? "unknown" : info.str("version")) }
                GridRow { Text("Latest").foregroundStyle(.secondary); Text(latest.isEmpty ? "unknown" : latest) }
                if !info.str("installed").isEmpty {
                    GridRow { Text("Installed via").foregroundStyle(.secondary); Text(info.str("installed")) }
                }
            }
            if !info.str("message").isEmpty { Text(info.str("message")).foregroundStyle(.secondary) }
            Text(available ? "An update is available." : "You are up to date.").font(.headline)
            if !info.str("command").isEmpty {
                Text(info.str("command")).font(.callout.monospaced()).textSelection(.enabled)
            }
            HStack {
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Run update") { model.openHelper(kind: "update", title: "Update") }
                    .keyboardShortcut(.defaultAction)
                    .disabled(!available)
            }
        }
        .padding(20)
        .frame(width: 480)
    }
}

// MARK: Onboarding

struct OnboardingSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @StateObject private var state = ToolsState()

    private var ready: Bool { state.tools.contains { !$0.str("path").isEmpty && $0.bool("authenticated") } }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            SheetHeader(title: "Welcome to agentctl", subtitle: "Agentctl runs Claude Code and Grok. At least one needs to be installed and signed in.")
            if state.loading && state.tools.isEmpty { ProgressView() }
            ForEach(state.tools.indices, id: \.self) { i in
                ToolStatusRow(tool: state.tools[i]) { Task { await state.load(model) } }
            }
            ErrorLine(text: state.error)
            if ready {
                Label("You are ready to go.", systemImage: "checkmark.seal").foregroundStyle(.green)
            }
            Text("The setup assistant offers to install missing agents, installs hooks and the memory server, and checks your sign-ins.")
                .font(.callout).foregroundStyle(.secondary)
            HStack {
                Button("Check again") { Task { await state.load(model) } }.disabled(state.loading)
                if state.loading { ProgressView().controlSize(.small) }
                Spacer()
                Button(ready ? "Done" : "Skip") { UserDefaults.standard.set(true, forKey: AppModel.onboardingSeenKey); dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button("Run setup") {
                    UserDefaults.standard.set(true, forKey: AppModel.onboardingSeenKey)
                    model.openHelper(kind: "setup", title: "Setup")
                }
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(width: 560)
        .task { await state.load(model) }
    }
}

// MARK: Issue

struct IssueSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var kind = "bug"
    @State private var title = ""
    @State private var bodyText = ""
    @State private var includeEnv = true
    @State private var images: [URL] = []
    @State private var busy = false
    @State private var error = ""
    @State private var created = ""
    @State private var dropTargeted = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            SheetHeader(title: "Report an issue")
            Picker("Kind", selection: $kind) {
                Text("Bug").tag("bug")
                Text("Feature").tag("feature")
            }
            .pickerStyle(.segmented)
            TextField("Title", text: $title)
            VStack(alignment: .leading, spacing: 4) {
                Text("Details")
                TextEditor(text: $bodyText)
                    .frame(minHeight: 120)
                    .overlay(RoundedRectangle(cornerRadius: 5).stroke(.separator))
            }
            Toggle("Include version and environment info", isOn: $includeEnv)
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text("Screenshots")
                    Spacer()
                    Button("Paste image") { pasteImage() }
                    Button("Add…") { chooseImages() }
                }
                if images.isEmpty {
                    Text("Drop images here or paste one.")
                        .font(.callout).foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, minHeight: 40)
                } else {
                    ForEach(images, id: \.self) { url in
                        HStack {
                            Image(systemName: "photo")
                            Text(url.lastPathComponent).lineLimit(1)
                            Spacer()
                            Button { images.removeAll { $0 == url } } label: { Image(systemName: "xmark") }
                                .buttonStyle(.plain)
                        }
                    }
                }
            }
            .padding(8)
            .background(dropTargeted ? Color.accentColor.opacity(0.15) : Color.clear, in: RoundedRectangle(cornerRadius: 6))
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(.separator, style: StrokeStyle(lineWidth: 1, dash: [4])))
            .onDrop(of: [.fileURL], isTargeted: $dropTargeted) { providers in
                for p in providers {
                    _ = p.loadObject(ofClass: URL.self) { url, _ in
                        guard let url, ["png", "jpg", "jpeg", "gif", "heic", "webp"].contains(url.pathExtension.lowercased()) else { return }
                        Task { @MainActor in if !images.contains(url) { images.append(url) } }
                    }
                }
                return true
            }
            .onPasteCommand(of: [.png, .tiff]) { _ in pasteImage() }

            ErrorLine(text: error)
            if !created.isEmpty {
                HStack {
                    Text("Created:")
                    if let url = URL(string: created) { Link(created, destination: url) } else { Text(created) }
                }
            }
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button(created.isEmpty ? "Cancel" : "Close") { dismiss() }.keyboardShortcut(.cancelAction)
                if created.isEmpty {
                    Button("Create issue") { Task { await submit() } }
                        .keyboardShortcut(.defaultAction)
                        .disabled(busy || title.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
        }
        .padding(20)
        .frame(width: 540)
    }

    private func pasteImage() {
        let pb = NSPasteboard.general
        if let urls = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL] {
            let found = urls.filter { ["png", "jpg", "jpeg", "gif", "heic", "webp"].contains($0.pathExtension.lowercased()) }
            if !found.isEmpty { images.append(contentsOf: found.filter { !images.contains($0) }); return }
        }
        guard let image = NSImage(pasteboard: pb), let tiff = image.tiffRepresentation,
              let rep = NSBitmapImageRep(data: tiff), let png = rep.representation(using: .png, properties: [:]) else {
            error = "There is no image on the clipboard."
            return
        }
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("agentctl-issue", isDirectory: true)
        let file = dir.appendingPathComponent("pasted-\(Int(Date().timeIntervalSince1970)).png")
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try png.write(to: file)
            images.append(file)
            error = ""
        } catch { self.error = "Could not save the pasted image: \(error.localizedDescription)" }
    }

    private func chooseImages() {
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.image]
        panel.allowsMultipleSelection = true
        if panel.runModal() == .OK { images.append(contentsOf: panel.urls.filter { !images.contains($0) }) }
    }

    private func submit() async {
        busy = true; error = ""
        defer { busy = false }
        do {
            var request: JSON = [
                "kind": kind, "title": title.trimmingCharacters(in: .whitespaces), "body": bodyText,
                "images": images.map(\.path), "include_env": includeEnv,
            ]
            // The daemon refuses an empty body unless it is told which template to start from.
            if bodyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { request["template"] = kind }
            let obj = try await model.postJSON("/v1/issues", request)
            created = obj.str("url")
            if created.isEmpty { created = "(no URL returned)" }
            if !obj.str("warning").isEmpty { error = obj.str("warning") }
        } catch { self.error = errorText(error) }
    }
}
