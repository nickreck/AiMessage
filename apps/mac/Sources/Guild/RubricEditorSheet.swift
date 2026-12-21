import AgentKit
import AppKit
import SwiftUI

/// Writes a new rubric file or edits one: its name and its text, with a preview for markdown. It saves only when
/// asked (the Save button or its key) and stays open, so the text can be saved as often as it changes.
struct RubricEditorSheet: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var files: RubricFilesModel
    @State private var draft: RubricFileDraft
    let close: () -> Void
    /// The markdown preview is showing instead of the editor.
    @State private var preview = false
    /// What the daemon said about the last save; empty when it worked.
    @State private var failure = ""
    /// A save is on its way.
    @State private var saving = false

    init(files: RubricFilesModel, draft: RubricFileDraft, close: @escaping () -> Void) {
        self.files = files
        _draft = State(initialValue: draft)
        self.close = close
    }

    private var title: String {
        draft.isNew ? (draft.kind == .python ? "New script" : "New rubric") : draft.original?.name ?? ""
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.lg) {
                TextField("Name", text: $draft.name, prompt: Text(draft.kind == .python ? "Checks the tests pass" : "House style"))
                    .textFieldStyle(.roundedBorder)
                if draft.kind == .markdown {
                    Picker("Show", selection: $preview) {
                        Text("Edit").tag(false)
                        Text("Preview").tag(true)
                    }
                    .pickerStyle(.segmented).labelsHidden().fixedSize()
                }
            }
            if preview && draft.kind == .markdown {
                ScrollView {
                    FencedMarkdownText(text: draft.content).padding(AppSpacing.md)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: AppRadius.control))
                .overlay(RoundedRectangle(cornerRadius: AppRadius.control).stroke(.separator))
            } else {
                CodeEditor(text: $draft.content)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            HStack {
                if saving { ProgressView().controlSize(.small) }
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    ErrorLine(text: failure)
                    if failure.isEmpty, let first = draft.problems.first {
                        Text(first).font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
                Spacer()
                Button(draft.isNew || draft.isDirty ? "Cancel" : "Done", role: .cancel) { cancel() }
                    .keyboardShortcut(.cancelAction)
                Button("Save") { Task { await save() } }
                    .keyboardShortcut("s", modifiers: .command)
                    .help(KeyHints.tip("Save", keys: ["cmd+s"], for: model.audience))
                    .buttonStyle(.borderedProminent)
                    .disabled(saving || !draft.canSave)
            }
        }
        .padding(AppSpacing.section)
        .frame(width: 720, height: 600)
        .navigationTitle(title)
    }

    /// Closes, asking first when there are changes that were not saved.
    private func cancel() {
        if draft.isDirty {
            guard confirmAction("Discard your changes?", "What you changed in “\(draft.trimmedName.isEmpty ? title : draft.trimmedName)” since it was last saved is lost.", "Discard") else { return }
        }
        close()
    }

    private func save() async {
        guard draft.canSave, !saving else { return }
        failure = ""
        saving = true
        defer { saving = false }
        let sentName = draft.trimmedName
        do {
            draft.markSaved(try await files.save(model, draft), sentName: sentName)
        } catch {
            failure = errorText(error)
        }
    }
}

/// A plain text editor for markdown and Python: monospaced, no smart quotes, dashes or spelling fixes, and Tab
/// indents by four spaces instead of moving to the next field (unlike NoteEditor, which is for form notes).
private struct CodeEditor: NSViewRepresentable {
    @Binding var text: String
    @Environment(\.appZoom) private var zoom

    private var font: NSFont { .monospacedSystemFont(ofSize: (NSFont.systemFontSize * CGFloat(zoom)).rounded(), weight: .regular) }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSTextView.scrollableTextView()
        scroll.borderType = .lineBorder
        guard let view = scroll.documentView as? NSTextView else { return scroll }
        view.isRichText = false
        view.allowsUndo = true
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isAutomaticDashSubstitutionEnabled = false
        view.isAutomaticTextReplacementEnabled = false
        view.isContinuousSpellCheckingEnabled = false
        view.font = font
        view.textContainerInset = NSSize(width: 6, height: 8)
        view.delegate = context.coordinator
        view.string = text
        DispatchQueue.main.async { view.window?.makeFirstResponder(view) }
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let view = scroll.documentView as? NSTextView else { return }
        context.coordinator.parent = self
        if view.font != font { view.font = font }
        if view.string != text { view.string = text }
    }

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    final class Coordinator: NSObject, NSTextViewDelegate {
        var parent: CodeEditor
        init(_ parent: CodeEditor) { self.parent = parent }

        func textDidChange(_ notification: Notification) {
            guard let view = notification.object as? NSTextView else { return }
            parent.text = view.string
        }

        func textView(_ view: NSTextView, doCommandBy selector: Selector) -> Bool {
            guard selector == #selector(NSResponder.insertTab(_:)) else { return false }
            view.insertText("    ", replacementRange: view.selectedRange())
            return true
        }
    }
}
