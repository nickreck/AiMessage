import AgentKit
import AppKit
import SwiftUI

/// The box every place that starts a request shares (the Home start box and the New request sheet): the
/// text, files you attach, paste or drop, the project, and the send disc. One view, so they cannot drift.
struct RequestComposer: View {
    @Environment(\.appTheme) private var theme
    @FocusState private var focused: Bool
    @State private var dropTargeted = false
    @State private var extracting = false
    @State private var pasteMonitor = PasteMonitor()

    @Binding var objective: String
    @Binding var project: String
    /// The projects picked after the main one.
    @Binding var extraProjects: [String]
    /// Why more projects cannot be picked now; nil when they can.
    var extraUnavailable: String?
    @Binding var attachments: [DraftAttachment]
    let names: [String]
    /// Display names by project name; a project without one is shown by its name.
    var titles: [String: String] = [:]
    let busy: Bool
    let canStart: Bool
    var minLines = 3
    var maxLines = 10
    var autofocus = false
    var placeholder = StartMode.plan.placeholder
    var sendHelp = StartMode.plan.sendHelp
    /// Extra chips after the project chip (the Home composer's mode and Options).
    var chips = AnyView(EmptyView())
    /// Bumped by the caller to put the cursor back in the box (after adding a project).
    var focusTrigger = 0
    let onStart: () -> Void
    let onAddFolder: () -> Void
    let onAddURL: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if !attachments.isEmpty {
                AttachmentStrip(items: attachments) { a in attachments.removeAll { $0.id == a.id } }
            }
            TextField(placeholder, text: $objective, axis: .vertical)
                .textFieldStyle(.plain)
                .font(AppFont.style(.body))
                .lineLimit(minLines...maxLines)
                .focused($focused)
                .focusEffectDisabled()
                .disabled(busy)
                .accessibilityLabel("What do you want built?")
                // Return starts, as in the chat and the quick fix; Shift-Return adds a line.
                .onKeyPress(.return, phases: .down) { press in
                    if press.modifiers.contains(.shift) {
                        if let editor = NSApp.keyWindow?.firstResponder as? NSTextView {
                            editor.insertNewlineIgnoringFieldEditor(nil)
                        } else {
                            objective += "\n"
                        }
                        return .handled
                    }
                    if canStart && !busy && !extracting { onStart() }
                    return .handled
                }
            HStack(spacing: AppSpacing.sm) {
                Button { add(DraftAttachment.choose()) } label: {
                    Image(systemName: "plus").font(AppFont.system(size: 15, weight: .semibold)).frame(width: 26, height: 26)
                }
                .buttonStyle(IconButtonStyle(tint: theme.muted))
                .help("Attach screenshots, logs or a screen recording, or paste or drop them here")
                .accessibilityLabel("Attach")
                PickerChip(text: project.isEmpty ? "Choose a project" : ProjectNames.title(project, titles: titles), symbol: "folder", help: "Choose the project") {
                    ForEach(names, id: \.self) { name in Button(ProjectNames.title(name, titles: titles)) { project = name; extraProjects.removeAll { $0 == name } } }
                    if !names.isEmpty { Divider() }
                    Button("Add a project…") { onAddFolder() }
                    Button("Copy from a web address…") { onAddURL() }
                }
                ExtraProjectsMenu(picked: $extraProjects, main: project, names: names, titles: titles, unavailable: extraUnavailable)
                chips
                if extracting { ProgressView().controlSize(.small) }
                Spacer()
                SendButton(enabled: canStart && !extracting, busy: busy, help: sendHelp) { onStart() }
                    .keyboardShortcut(.return, modifiers: .command)
            }
            // The plus's glyph lines up with the text above it.
            .padding(.leading, -AppSpacing.md)
        }
        .padding(.leading, AppSpacing.page).padding(.trailing, AppSpacing.md)
        .padding(.top, AppSpacing.xxl).padding(.bottom, AppSpacing.md)
        .inputSurface(focused: focused, highlighted: dropTargeted)
        .onTapGesture { focused = true }
        .onDrop(of: [.fileURL, .image], isTargeted: $dropTargeted) { providers in
            DraftAttachment.load(providers) { add($0) }
            return true
        }
        .onAppear {
            pasteMonitor.start { add($0) }
            if autofocus { focused = true }
        }
        .onDisappear { pasteMonitor.stop() }
        .onChange(of: focusTrigger) { _, _ in focused = true }
    }

    /// Adds files. A screen recording also brings still frames of itself.
    private func add(_ more: [DraftAttachment]) {
        guard !more.isEmpty else { return }
        extracting = true
        Task {
            attachments.append(contentsOf: await VideoStills.expanded(more))
            extracting = false
        }
    }
}
