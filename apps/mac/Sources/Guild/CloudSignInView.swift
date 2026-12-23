import AgentKit
import AppKit
import SwiftUI

/// Signing in to the Guild cloud with GitHub, while signed out: the button, then the code to enter on GitHub while the
/// sign-in waits for it. Shared by the setup wizard's Cloud step and Settings > Cloud sync. It is the one place that
/// polls a sign-in: the one its button starts, or, when a code shows that this view did not start (one started before it
/// appeared, or before the wizard step was left and opened again), that one.
struct CloudSignInView: View {
    @ObservedObject var cloud: CloudSyncModel
    /// The sign-in this view's button started, which polls until it ends.
    @State private var signInTask: Task<Void, Never>?

    /// The GitHub account a signed-in status names, in words.
    static func account(_ status: CloudSyncStatus?) -> String {
        guard let login = status?.login, !login.isEmpty else { return "your GitHub account" }
        return login
    }

    var body: some View {
        // One container, so its onDisappear is the view's and not the button's as the code replaces it.
        VStack(alignment: .leading) {
            if let code = cloud.signIn {
                signInCode(code)
            } else {
                Button("Sign in with GitHub") {
                    signInTask?.cancel()
                    signInTask = Task { await cloud.startSignIn() }
                }
                .disabled(cloud.status?.url.isEmpty != false || cloud.busy)
            }
        }
        .task(id: cloud.signIn != nil) {
            guard cloud.signIn != nil, signInTask == nil else { return }
            await cloud.pollSignIn()
        }
        .onDisappear { signInTask?.cancel() }
    }

    private func signInCode(_ code: CloudSignIn) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Enter this code on GitHub:").font(AppFont.body)
            Text(code.userCode).font(AppFont.system(size: 24, weight: .semibold, design: .monospaced)).textSelection(.enabled)
                .accessibilityLabel("Code \(code.userCode)")
            HStack {
                Button("Copy code") { copyToPasteboard(code.userCode) }
                if let link = code.gitHubLink {
                    Button("Open GitHub") { NSWorkspace.shared.open(link) }
                } else {
                    Text("Open github.com/login/device in your browser.").font(AppFont.body)
                }
                Spacer()
                ProgressView().controlSize(.small)
                Text("Waiting for you to enter it").font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }
}
