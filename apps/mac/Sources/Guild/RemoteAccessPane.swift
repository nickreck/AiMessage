import AgentKit
import SwiftUI

/// Settings > Remote access: lets a paired phone reach this Mac, who may sign in from it, and the
/// phones that are paired. The work is in `RemoteAccessController`.
struct RemoteAccessPane: View {
    @EnvironmentObject var model: AppModel
    /// One for the whole app: its event stream cannot be closed, so it is opened once and kept.
    @ObservedObject private var remote = RemoteAccessPane.controller
    @State private var port = ""
    @State private var newLogin = ""
    @State private var showDetails = false

    @MainActor static let controller = RemoteAccessController(transport: AppModel.shared.client)

    private var status: RemoteStatus? { remote.status }
    private var enabled: Bool { status?.enabled ?? false }
    private var listening: Bool { status?.listening ?? false }

    var body: some View {
        Form {
            accessSection
            loginsSection
            pairingSection
            devicesSection
        }
        .formStyle(.grouped)
        .safeAreaInset(edge: .bottom) {
            ErrorLine(text: remote.error).frame(maxWidth: .infinity, alignment: .leading).padding([.horizontal, .bottom])
        }
        .task {
            // The status is already there when the pane opens again, so no change would fill the field.
            port = remote.portText
            await remote.load()
            port = remote.portText
            remote.startWatching()
        }
        .onChange(of: status?.port) { _, _ in port = remote.portText }
    }

    // MARK: Access

    private var accessSection: some View {
        Section {
            Toggle("Let a paired phone use Guild on this Mac", isOn: Binding(
                get: { enabled },
                set: { on in Task { await remote.setEnabled(on) } }
            ))
            statusLine
            DisclosureGroup("Connection details", isExpanded: $showDetails) {
                HStack {
                    TextField("Port", text: $port, prompt: Text("7787"))
                        .frame(maxWidth: 220)
                        .onSubmit(applyPort)
                    Button("Apply", action: applyPort).disabled(Int(port) == nil || Int(port) == status?.port)
                }
                Text("Change this only if another program already uses the port. Phones find your Mac on it.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        } header: { Text("Remote access") } footer: {
            Text("Off unless you turn it on. A phone you pair can see your work, answer questions and start work. Works on the same Wi-Fi, or anywhere with a private network such as Tailscale. The phone must be paired with this Mac and signed in to an allowed GitHub account.")
        }
    }

    @ViewBuilder private var statusLine: some View {
        if let status, status.enabled {
            if !status.listenError.isEmpty {
                ErrorLine(text: status.listenError)
            } else if status.listening {
                Label("On. Paired phones can connect.", systemImage: "checkmark.circle.fill")
                    .foregroundStyle(.green)
            } else {
                Label("Starting…", systemImage: "hourglass").foregroundStyle(.secondary)
            }
        } else {
            Label("Off", systemImage: "circle").foregroundStyle(.secondary)
        }
    }

    private func applyPort() {
        guard let value = Int(port) else { return }
        Task { await remote.setPort(value) }
    }

    // MARK: Allowed GitHub accounts

    private var loginsSection: some View {
        let logins = status?.allowedLogins ?? []
        return Section {
            ForEach(logins, id: \.self) { login in
                HStack {
                    Text(login)
                    Spacer()
                    // The last account cannot go: with none listed Guild allows the Mac's own account again.
                    Button("Remove") { Task { await remote.removeLogin(login) } }
                        .disabled(logins.count < 2)
                        .help(model.tip("Stop this GitHub account from using a paired phone"))
                }
            }
            if logins.isEmpty {
                Text("Your own GitHub account, once remote access is on.").foregroundStyle(.secondary)
            }
            HStack {
                TextField("GitHub account", text: $newLogin, prompt: Text("Add a GitHub account"))
                    .onSubmit(addLogin)
                Button("Add", action: addLogin).disabled(newLogin.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        } header: { Text("Allowed GitHub accounts") } footer: {
            Text("Only these accounts can sign in on a paired phone. By default it is the GitHub account you are signed in to on this Mac. Add a teammate's account to let them use their own phone.")
        }
    }

    private func addLogin() {
        let login = newLogin
        newLogin = ""
        Task { await remote.addLogin(login) }
    }

    // MARK: Pairing

    private var pairingSection: some View {
        Section {
            if listening {
                if let code = remote.pairing { PairingCard(code: code) }
                Button(remote.pairing == nil ? "Pair a phone" : "Make a new code") { Task { await remote.makePairing() } }
                    .help(model.tip("Show a code a phone can scan to pair"))
            } else {
                Text("Turn on remote access to pair a phone.").foregroundStyle(.secondary)
            }
        } header: { Text("Pair a phone") } footer: {
            Text("In the Guild app on your phone, choose to pair and scan this code. The code works once, for a few minutes.")
        }
    }

    // MARK: Paired phones

    private var devicesSection: some View {
        Section {
            ForEach(remote.devices) { device in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(device.name)
                        Text("GitHub: \(device.githubLogin) · \(Self.lastSeen(device))")
                            .font(AppFont.meta).foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button("Revoke", role: .destructive) { Task { await remote.revoke(device) } }
                        .help(model.tip("Cut this phone off; it has to pair again"))
                }
            }
            if remote.devices.isEmpty { Text("No phones are paired.").foregroundStyle(.secondary) }
        } header: { Text("Paired phones") }
    }

    private static func lastSeen(_ device: RemoteDevice) -> String {
        guard let date = SessionOrder.date(device.lastSeenAt) else { return "never connected" }
        return "last seen " + RequestList.relativeTime(date)
    }
}

/// The pairing code as a QR code, with when it runs out and the link to copy when scanning is not possible.
private struct PairingCard: View {
    let code: RemotePairingCode
    @EnvironmentObject var model: AppModel

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            if let image = QRCode.image(for: code.url) {
                Image(decorative: image, scale: 1)
                    .interpolation(.none)
                    .resizable()
                    .frame(width: 220, height: 220)
                    .accessibilityLabel("QR code for pairing a phone")
            }
            if let expires = SessionOrder.date(code.expiresAt) {
                Text("Valid until \(expires.formatted(date: .omitted, time: .shortened))")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
            HStack {
                Text(code.url).font(AppFont.codeMeta).lineLimit(2).truncationMode(.middle).textSelection(.enabled)
                Button("Copy link") { copyToPasteboard(code.url) }
                    .help(model.tip("Copy the pairing link to paste on your phone"))
            }
        }
    }
}
