import AgentKit
import AppKit
import SwiftTerm
import SwiftUI

/// Owns one attach: the SwiftTerm view, the socket, and reconnects.
@MainActor
final class TerminalController: ObservableObject, TerminalViewDelegate {
    enum Phase: Equatable {
        case connecting
        case live
        case reconnecting(attempt: Int)
        case exited(Int32)
        case failed(String)
    }

    static let maxAttempts = 5

    @Published private(set) var phase: Phase = .connecting
    let view: TerminalView
    let target: OpenTarget
    private let socketPath: String
    private var session: TerminalSession?
    private var attempts = 0
    private var closed = false

    init(target: OpenTarget, socketPath: String) {
        self.target = target
        self.socketPath = socketPath
        view = TerminalView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        view.optionAsMetaKey = true
        view.terminalDelegate = self
        connect()
    }

    func connect() {
        guard !closed else { return }
        let path = target.attachPath
        let socketPath = socketPath
        Task {
            do {
                let s = try await TerminalSession.open(socketPath: socketPath, path: path)
                guard !closed else { s.close(); return }
                attached(s)
            } catch {
                dropped(error: error)
            }
        }
    }

    private func attached(_ s: TerminalSession) {
        session?.close()
        session = s
        let feeder = view.feedSender
        s.start(onFrame: { frame in
            switch frame {
            case .snapshot(let data):
                feeder.feed(text: "\u{1b}c")
                feeder.feed(byteArray: ArraySlice(data))
            case .output(let data):
                feeder.feed(byteArray: ArraySlice(data))
            default:
                break
            }
        }, onEnd: { [weak self] code in
            Task { @MainActor in self?.ended(s, code: code) }
        })
        let size = view.terminalDimensions
        s.resize(cols: size.cols, rows: size.rows)
        attempts = 0
        phase = .live
    }

    private func ended(_ s: TerminalSession, code: Int32?) {
        guard s === session, !closed else { return }
        s.close()
        session = nil
        if let code {
            phase = .exited(code)
        } else {
            dropped(error: DaemonError.connect("The terminal connection dropped."))
        }
    }

    private func dropped(error: Error) {
        guard !closed else { return }
        if case .exited = phase { return }
        let status = (error as? DaemonError)?.status ?? 0
        if attempts >= Self.maxAttempts || status == 404 {
            phase = .failed((error as? DaemonError)?.description ?? error.localizedDescription)
            return
        }
        attempts += 1
        phase = .reconnecting(attempt: attempts)
        let delay = 0.5 * pow(2, Double(attempts - 1))
        Task {
            try? await Task.sleep(for: .seconds(delay))
            connect()
        }
    }

    func retryNow() {
        attempts = 0
        phase = .connecting
        connect()
    }

    func close() {
        closed = true
        session?.close()
        session = nil
    }

    func focus() {
        view.window?.makeFirstResponder(view)
    }

    func apply(scheme: JSON?) {
        let bg = scheme.flatMap { NSColor(hex: $0.str("background")) } ?? .textBackgroundColor
        let fg = scheme.flatMap { NSColor(hex: $0.str("foreground")) } ?? .textColor
        if view.nativeBackgroundColor != bg { view.nativeBackgroundColor = bg }
        if view.nativeForegroundColor != fg { view.nativeForegroundColor = fg }
    }

    // MARK: TerminalViewDelegate

    func send(source: TerminalView, data: ArraySlice<UInt8>) {
        guard phase == .live else { return }
        session?.sendInput(Data(data))
    }

    func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
        session?.resize(cols: newCols, rows: newRows)
    }

    func setTerminalTitle(source: TerminalView, title: String) {}
    func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
    func scrolled(source: TerminalView, position: Double) {}
    func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
    func bell(source: TerminalView) { NSSound.beep() }

    func requestOpenLink(source: TerminalView, link: String, params: [String: String]) {
        if let url = URL(string: link), ["http", "https"].contains(url.scheme?.lowercased() ?? "") {
            NSWorkspace.shared.open(url)
        }
    }

    func clipboardCopy(source: TerminalView, content: Data) {
        guard let text = String(data: content, encoding: .utf8) else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

struct TerminalHost: NSViewRepresentable {
    let controller: TerminalController
    let scheme: JSON?

    func makeNSView(context: Context) -> TerminalView {
        controller.apply(scheme: scheme)
        DispatchQueue.main.async { [controller] in controller.focus() }
        return controller.view
    }

    func updateNSView(_ nsView: TerminalView, context: Context) {
        controller.apply(scheme: scheme)
    }

    func makeCoordinator() -> TerminalController { controller }

    static func dismantleNSView(_ nsView: TerminalView, coordinator: TerminalController) {
        coordinator.close()
    }
}

/// The terminal plus its title strip and connection/exit overlays.
struct TerminalScreen: View {
    @EnvironmentObject var model: AppModel
    let target: OpenTarget
    @StateObject private var controller: TerminalController

    init(target: OpenTarget) {
        self.target = target
        _controller = StateObject(wrappedValue: TerminalController(target: target, socketPath: AppModel.shared.client.socketPath))
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            ZStack {
                TerminalHost(controller: controller, scheme: model.activeScheme)
                overlay
            }
        }
        .onDisappear { controller.close() }
    }

    private var title: String {
        switch target {
        case .session(let id): return model.session(id)?.name ?? "Session"
        case .helper(_, let title): return title
        }
    }

    private var header: some View {
        HStack(spacing: 8) {
            Button { model.back() } label: { Image(systemName: "chevron.left") }
                .buttonStyle(.borderless)
                .help("Back (\(model.keys("back")))")
            if let id = target.sessionID, let s = model.session(id) {
                Image(systemName: StatusStyle.glyph(s.status)).foregroundStyle(StatusStyle.color(s.status))
                Text(s.name).fontWeight(.semibold)
                Text(s.subtitle).foregroundStyle(.secondary).lineLimit(1)
                if !s.gitSummary.isEmpty {
                    Text(s.gitSummary).foregroundStyle(StatusStyle.tone(s.gitTone)).lineLimit(1)
                }
            } else {
                Text(title).fontWeight(.semibold)
            }
            Spacer()
            phaseLabel
            if let id = target.sessionID, model.comparePair.count == 2, model.comparePair.contains(id),
               model.comparePair.allSatisfy({ model.session($0) != nil }) {
                Toggle(isOn: $model.splitCompare) {
                    Label("Side by side", systemImage: "rectangle.split.2x1")
                }
                .toggleStyle(.button)
                .buttonStyle(.borderless)
                .help("Show both compare sessions side by side")
            }
        }
        .font(.callout)
        .padding(.horizontal, 10)
        .padding(.vertical, 5)
        .background(.bar)
    }

    @ViewBuilder
    private var phaseLabel: some View {
        switch controller.phase {
        case .connecting: Text("Connecting…").foregroundStyle(.secondary)
        case .reconnecting(let n): Text("Reconnecting (\(n)/\(TerminalController.maxAttempts))…").foregroundStyle(.orange)
        default: EmptyView()
        }
    }

    @ViewBuilder
    private var overlay: some View {
        switch controller.phase {
        case .exited(let code):
            panel(title: "Process exited (code \(code))", systemImage: code == 0 ? "checkmark.circle" : "xmark.octagon") {
                Button("Back") { model.back() }
                if let id = target.sessionID {
                    Button("Reopen") { reconnect(after: { try await model.reopen(id) }) }
                    Button("Retry") { reconnect(after: { _ = try await model.client.post("/v1/sessions/\(id)/retry", [:]) }) }
                }
            }
        case .failed(let message):
            panel(title: "Could not attach", systemImage: "bolt.horizontal.circle", message: message) {
                Button("Back") { model.back() }
                Button("Retry") { controller.retryNow() }
            }
        default:
            EmptyView()
        }
    }

    private func reconnect(after work: @escaping () async throws -> Void) {
        Task {
            do {
                try await work()
                await model.reloadSessions()
                controller.retryNow()
            } catch {
                model.showError(error)
            }
        }
    }

    private func panel<A: View>(title: String, systemImage: String, message: String = "", @ViewBuilder actions: () -> A) -> some View {
        VStack(spacing: 12) {
            Image(systemName: systemImage).font(.largeTitle)
            Text(title).font(.headline)
            if !message.isEmpty { Text(message).foregroundStyle(.secondary).multilineTextAlignment(.center) }
            HStack { actions() }
        }
        .padding(24)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
    }
}
