import AgentKit
import SwiftUI

// Teammates' commissions and errands: listed with your own (Navigation.swift adds them to the list), and opened as a
// read-only page. Only the Mac running an item changes it, so every action here is a command sent through the cloud to
// that Mac; the page shows whether it is still on its way, done, or refused because someone answered first.

extension AppModel {
    /// A teammate's item by its list id.
    func teammate(_ id: String) -> CloudTeammateItem? { teammates.first { $0.id == id } }

    /// A `cloud` event, or a reconnect (nil). Who is looking is read again for a presence change; the mirror (a record or a
    /// command's answer) is read again for everything else, and an open teammate page and the pane take it.
    func cloudChanged(_ event: CloudEvent?) {
        let reload = CloudReload(event)
        if reload.viewers { reloadViewers() }
        guard reload.mirror else { return }
        lastCloudEvent = event
        cloudRevision += 1
        teammatesReload?.cancel()
        teammatesReload = Task {
            try? await Task.sleep(for: .milliseconds(300))
            if Task.isCancelled { return }
            let fresh = await CloudTeammates.refresh(teammates, daemon: client)
            if fresh != teammates { teammates = fresh }
        }
    }
}

/// The sheet a teammate's item opens in.
struct TeammateSheet: View {
    @EnvironmentObject var model: AppModel
    let id: String

    var body: some View {
        if let item = model.teammate(id) {
            TeammatePage(item: item)
        } else {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                SheetHeader(title: "No longer shared")
                Text("It finished, or its owner stopped syncing it.").font(AppFont.body).foregroundStyle(.secondary)
            }
            .padding(AppSpacing.section)
            .frame(minWidth: 420)
        }
    }
}

/// A teammate's commission or errand, as their Mac last synced it.
private struct TeammatePage: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var page: CloudTeammatePage

    init(item: CloudTeammateItem) {
        _page = StateObject(wrappedValue: CloudTeammatePage(item: item, daemon: AppModel.shared.client))
    }

    private var item: CloudTeammateItem { page.item }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: item.title,
                        subtitle: "\(item.owner)'s \(item.kind == .commission ? "commission" : "errand") · \(model.projectTitle(item.project)) · \(item.status)")
            HStack(alignment: .center) {
                Label("This runs on \(item.owner)'s Mac. What you do here is sent there, and the first answer wins.", systemImage: "icloud")
                    .font(AppFont.meta).foregroundStyle(.secondary)
                Spacer(minLength: AppSpacing.md)
                PresenceFaces(viewers: model.viewers.viewers(of: item))
            }
            ErrorLine(text: page.error)
            if page.gone {
                WarningLine(text: "This is no longer shared: it finished, or \(item.owner) stopped syncing it.")
            }
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.section) {
                    if let work = page.work {
                        TeammateWork(work: work, page: page)
                    } else if let session = page.session {
                        TeammateErrand(session: session, page: page)
                    } else if !page.loaded {
                        ProgressView().frame(maxWidth: .infinity)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(AppSpacing.section)
        .frame(minWidth: 620, idealWidth: 720, minHeight: 480, idealHeight: 640)
        .task { await page.load() }
        .onChange(of: model.cloudRevision) { page.receive(model.lastCloudEvent) }
        .onDisappear { page.close() }
    }
}

/// What a command answers, and where it stands, under the control that sent it.
private struct CommandOutcome: View {
    @ObservedObject var page: CloudTeammatePage
    let action: CloudAction

    var body: some View {
        if let sent = page.outcome(of: action) {
            let words = sent.words(owner: page.item.owner)
            switch sent.status {
            case .pending: Label(words, systemImage: "clock").font(AppFont.meta).foregroundStyle(.secondary)
            case .done: Label(words, systemImage: "checkmark").font(AppFont.meta).foregroundStyle(.green)
            case .rejected, .failed: WarningLine(text: words)
            }
        }
    }
}

/// A box to type a message in, with a Send button. What was typed stays until the command is taken, so a refusal or a
/// lost connection never loses it.
private struct SendBox: View {
    let placeholder: String
    let busy: (String) -> Bool
    /// Sends the text; true once the command was taken.
    let send: (String) async -> Bool
    @State private var text = ""

    var body: some View {
        HStack(alignment: .bottom) {
            TextField(placeholder, text: $text, axis: .vertical).lineLimit(1...5).textFieldStyle(.roundedBorder)
            Button("Send") {
                let typed = text
                Task {
                    let taken = await send(typed.trimmingCharacters(in: .whitespacesAndNewlines))
                    if taken && text == typed { text = "" }
                }
            }
            .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || busy(text))
        }
    }
}

// MARK: Commission

private struct TeammateWork: View {
    let work: CloudWork
    @ObservedObject var page: CloudTeammatePage
    @State private var rejectReason = ""
    @State private var lastMessage = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.section) {
            if !work.objective.isEmpty {
                section("What it is for") { Text(work.objective).font(AppFont.body).textSelection(.enabled) }
            }
            ForEach(work.questions, id: \.entry) { q in question(q) }
            if let plan = work.plan { planSection(plan) }
            section("Message the master") {
                SendBox(placeholder: "Write to \(page.item.owner)'s master", busy: { page.isSending(.workMessage(text: $0)) }) { text in
                    lastMessage = text
                    return await page.send(.workMessage(text: text))
                }
                if !lastMessage.isEmpty { CommandOutcome(page: page, action: .workMessage(text: lastMessage)) }
            }
            if !work.entries.isEmpty {
                section("Latest") {
                    ForEach(work.entries.suffix(12).reversed(), id: \.id) { e in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(e.title.isEmpty ? e.kind : e.title).font(AppFont.label)
                            if !e.body.isEmpty { Text(e.body).font(AppFont.body).foregroundStyle(.secondary).lineLimit(3) }
                        }
                    }
                }
            }
        }
    }

    private func question(_ q: CloudQuestion) -> some View {
        section("A question for you") {
            Text(q.text).font(AppFont.label).textSelection(.enabled)
            if !q.context.isEmpty { Text(q.context).font(AppFont.body).foregroundStyle(.secondary) }
            let busy = page.isSending(.workAnswer(entry: q.entry))
            if !q.options.isEmpty {
                HStack {
                    ForEach(q.options, id: \.self) { option in
                        Button(option) { Task { await page.send(.workAnswer(entry: q.entry, text: option)) } }.disabled(busy)
                    }
                }
            }
            SendBox(placeholder: "Your answer", busy: { _ in busy }) { text in await page.send(.workAnswer(entry: q.entry, text: text)) }
            Button("Let the master decide") { Task { await page.send(.workAnswer(entry: q.entry, youDecide: true)) } }
                .buttonStyle(.link).disabled(busy)
            CommandOutcome(page: page, action: .workAnswer(entry: q.entry))
        }
    }

    private func planSection(_ plan: CloudPlan) -> some View {
        section("The plan") {
            MarkdownText(text: plan.body)
            if work.phase == WorkPhase.awaitingApproval.rawValue {
                let busy = page.isSending(.workApprove(version: plan.version))
                HStack {
                    Button("Approve") { Task { await page.send(.workApprove(version: plan.version)) } }
                        .buttonStyle(.borderedProminent).disabled(busy)
                    TextField("Why not, to send it back", text: $rejectReason).textFieldStyle(.roundedBorder)
                    Button("Send back") { Task { await page.send(.workReject(version: plan.version, reason: rejectReason)) } }
                        .disabled(busy || rejectReason.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                CommandOutcome(page: page, action: .workApprove(version: plan.version))
            }
        }
    }

    private func section<Content: View>(_ title: String, @ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text(title).font(AppFont.section)
            content()
        }
    }
}

// MARK: Errand

private struct TeammateErrand: View {
    let session: CloudSession
    @ObservedObject var page: CloudTeammatePage
    @State private var lastMessage = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.section) {
            ForEach(page.messages, id: \.index) { m in message(m) }
            if page.messages.isEmpty && page.loaded {
                Text("No messages yet.").font(AppFont.body).foregroundStyle(.secondary)
            }
            ForEach(session.pendingPermissions) { p in permission(p) }
            SendBox(placeholder: "Write to \(page.item.owner)'s errand", busy: { page.isSending(.chatSend(text: $0)) }) { text in
                lastMessage = text
                return await page.send(.chatSend(text: text))
            }
            if !lastMessage.isEmpty { CommandOutcome(page: page, action: .chatSend(text: lastMessage)) }
        }
    }

    private func message(_ m: CloudChatMessage) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Text(m.role == "user" ? page.item.owner : "Agent").font(AppFont.meta).foregroundStyle(.secondary)
            ForEach(Array(m.parts.enumerated()), id: \.offset) { _, part in
                switch part {
                case .text(let text): MarkdownText(text: text)
                case .attachment(let name): Label(name, systemImage: "paperclip").font(AppFont.meta)
                case .other: EmptyView()
                }
            }
        }
    }

    /// A tool call the errand waits on, with Allow and Deny.
    private func permission(_ p: CloudPermission) -> some View {
        let busy = page.isSending(.chatPermission(id: p.id, allow: true))
        return VStack(alignment: .leading, spacing: AppSpacing.md) {
            Label("The agent asks to use \(p.tool.isEmpty ? "a tool" : p.tool)", systemImage: "hand.raised").font(AppFont.label)
            if !p.summary.isEmpty { Text(p.summary).font(AppFont.code).textSelection(.enabled) }
            HStack {
                Button("Allow") { Task { await page.send(.chatPermission(id: p.id, allow: true)) } }
                    .buttonStyle(.borderedProminent).disabled(busy)
                Button("Deny") { Task { await page.send(.chatPermission(id: p.id, allow: false)) } }.disabled(busy)
                Text("It runs on \(page.item.owner)'s Mac.").font(AppFont.meta).foregroundStyle(.secondary)
            }
            CommandOutcome(page: page, action: .chatPermission(id: p.id, allow: true))
        }
        .padding(AppSpacing.lg)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: AppRadius.control))
    }
}
