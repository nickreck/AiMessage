import SwiftUI
import UIKit

/// Signing in with GitHub: the device flow when the app has a client id, or a pasted token.
struct SignInView: View {
    @Bindable var model: SignInModel
    @Environment(\.openURL) private var openURL

    var body: some View {
        NavigationStack {
            Form {
                if let notice = model.notice {
                    Section { Label(notice, systemImage: "exclamationmark.circle").foregroundStyle(.orange) }
                }
                Section {
                    Text("Guild on your phone works with Guild on your Mac. First, sign in with the GitHub account your Mac allows.")
                }
                if model.canUseDeviceFlow {
                    Section("Sign in with GitHub") { deviceFlow }
                }
                Section(model.canUseDeviceFlow ? "Use a token instead" : "Sign in with a GitHub token") { paste }
            }
            .navigationTitle("Sign in")
        }
    }

    @ViewBuilder private var deviceFlow: some View {
        switch model.step {
        case .choosing:
            Button("Sign in with GitHub") { model.begin() }
        case .starting:
            ProgressView("Asking GitHub for a code…")
        case .showingCode(let userCode, let verificationURI):
            Text("Enter this code on GitHub:")
            Text(userCode).font(.largeTitle.monospaced()).textSelection(.enabled)
            Button("Copy the code and open GitHub") {
                UIPasteboard.general.string = userCode
                openURL(verificationURI)
            }
            Label("Waiting for you to approve it on GitHub…", systemImage: "hourglass").foregroundStyle(.secondary)
            Button("Cancel", role: .cancel) { model.cancel() }
        case .failed(let reason):
            Text(reason).foregroundStyle(.red)
            Button("Try again") { model.begin() }
        }
    }

    @ViewBuilder private var paste: some View {
        Text("Make a personal access token on GitHub and paste it here. It needs no permissions: your Mac only checks who you are.")
            .font(.footnote).foregroundStyle(.secondary)
        SecureField("GitHub token", text: $model.pastedToken)
            .textContentType(.password)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
        if let error = model.pasteError {
            Text(error).foregroundStyle(.red)
        }
        Button("Sign in with this token") { model.usePastedToken() }
    }
}
