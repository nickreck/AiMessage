import AgentKit
import SwiftUI

/// In-app notices, top right under the toolbar: what needs you, and what finished. A click opens it; they fade on their own.
struct AlertStack: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .trailing, spacing: AppSpacing.md) {
            ForEach(model.alerts) { alert in
                AlertCard(alert: alert)
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing).combined(with: .opacity))
            }
        }
        .padding(.top, AppSpacing.xl).padding(.trailing, AppSpacing.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topTrailing)
        .allowsHitTesting(!model.alerts.isEmpty)
    }
}

private struct AlertCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let alert: AppAlert
    @State private var hover = false
    /// The button that asks for words, while its field is open.
    @State private var typing: NotifyPrompt.Action?
    @State private var typed = ""
    @State private var sending = false
    @FocusState private var fieldFocused: Bool

    private var tint: Color {
        switch alert.kind {
        case .done: return theme.good
        case .needsMe: return theme.wait
        case .update: return theme.accent
        case .closed: return theme.muted
        }
    }
    private var symbol: String { alert.kind.symbol }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            HStack(alignment: .top, spacing: AppSpacing.lg) {
                Image(systemName: symbol).font(AppFont.system(size: 18)).foregroundStyle(tint).frame(width: 24)
                VStack(alignment: .leading, spacing: 2) {
                    Text(alert.title).font(AppFont.system(size: 13, weight: .semibold)).lineLimit(2)
                    Text(alert.body).font(AppFont.system(size: 12)).foregroundStyle(.secondary).lineLimit(alert.prompt == nil ? 2 : 4)
                }
                Spacer(minLength: AppSpacing.md)
                Button { model.dismissAlert(alert.id) } label: {
                    Image(systemName: "xmark").font(AppFont.system(size: 10, weight: .semibold)).padding(AppSpacing.xs)
                }
                .buttonStyle(.plain).foregroundStyle(.secondary).opacity(hover ? 1 : 0.5)
                .help("Dismiss").accessibilityLabel("Dismiss")
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(alert.title), \(alert.body)")
            .accessibilityAddTraits(.isButton)
            .accessibilityHint(alert.kind.opensOnClick ? "Opens it" : "Dismisses it")
            if let prompt = alert.prompt { answers(prompt) }
        }
        .padding(AppSpacing.xl)
        .zoomedFrame(width: 320, alignment: .leading)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).strokeBorder(theme.border, lineWidth: 1))
        .shadow(color: .black.opacity(0.25), radius: 10, y: 3)
        .contentShape(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .onHover { hover = $0 }
        .onTapGesture { model.openAlert(alert) }
    }

    // MARK: Answering in place

    @ViewBuilder
    private func answers(_ prompt: NotifyPrompt) -> some View {
        if let action = typing {
            HStack(spacing: AppSpacing.md) {
                TextField(action.placeholder, text: $typed)
                    .textFieldStyle(.roundedBorder).font(AppFont.system(size: 12))
                    .focused($fieldFocused)
                    .onSubmit { send(prompt, action) }
                    .onExitCommand { cancelTyping() }
                    .accessibilityLabel(action.placeholder)
                Button("Send") { send(prompt, action) }
                    .buttonStyle(.borderedProminent).controlSize(.small)
                    .disabled(sending || typed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("Send your answer")
                Button { cancelTyping() } label: { Image(systemName: "chevron.backward") }
                    .buttonStyle(.bordered).controlSize(.small)
                    .help("Back to the choices").accessibilityLabel("Back to the choices")
            }
            .onAppear { fieldFocused = true }
        } else {
            FlowLayout(spacing: AppSpacing.sm) {
                ForEach(prompt.actions) { action in
                    Button(action.label) { choose(prompt, action) }
                        .buttonStyle(.bordered).controlSize(.small)
                        .tint(action.id == "allow" || action.id == "approve" ? senderBlue : nil)
                        .disabled(sending)
                        .help(action.label)
                        .accessibilityLabel(action.label)
                }
            }
        }
    }

    private func choose(_ prompt: NotifyPrompt, _ action: NotifyPrompt.Action) {
        if action.takesText {
            typed = ""
            withAnimation(AppMotion.play(AppMotion.select, reduce: reduceMotion)) { typing = action }
        } else {
            send(prompt, action)
        }
    }

    private func cancelTyping() {
        withAnimation(AppMotion.play(AppMotion.select, reduce: reduceMotion)) { typing = nil }
        typed = ""
    }

    /// Sends the answer. On success the alert goes; on failure the reason shows as a toast and the alert stays.
    private func send(_ prompt: NotifyPrompt, _ action: NotifyPrompt.Action) {
        guard !sending, let answer = prompt.answer(action: action.id, text: typed) else { return }
        sending = true
        Task {
            let ok = await model.send(answer)
            sending = false
            if ok { model.dismissAlert(alert.id) }
        }
    }
}
