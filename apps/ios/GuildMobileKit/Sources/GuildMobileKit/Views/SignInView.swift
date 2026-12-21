import SwiftUI
import UIKit

/// Signing in: the Guild cloud's address, then GitHub.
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
                    Text("Guild on your phone shows the work of your repos and lets you answer it. The Mac that runs each item does the work.")
                }
                if model.canSignIn {
                    Section {
                        TextField("https://…", text: $model.cloudAddress)
                            .textContentType(.URL)
                            .keyboardType(.URL)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .disabled(model.step != .choosing && !isFailed)
                        if let error = model.addressError {
                            Text(error).foregroundStyle(.red)
                        }
                    } header: {
                        Text("Guild cloud address")
                    } footer: {
                        Text("Your Mac shows it in Settings, Cloud sync.")
                    }
                    Section("Sign in with GitHub") { deviceFlow }
                } else {
                    Section {
                        Text("This copy of Guild has no GitHub App set up, so it can't sign in.").foregroundStyle(.red)
                    }
                }
            }
            .navigationTitle("Sign in")
        }
    }

    private var isFailed: Bool {
        if case .failed = model.step { return true }
        return false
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
}
