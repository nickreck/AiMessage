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
    private var connecting = false

    init(target: OpenTarget, socketPath: String) {
        self.target = target
        self.socketPath = socketPath
        view = TerminalView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        view.optionAsMetaKey = true
        view.terminalDelegate = self
        baseFontSize = view.font.pointSize
        connect()
    }

    private var baseFontSize: CGFloat = 12
    private var appliedZoom = 1.0

    /// Draws the terminal's text at the app's zoom.
    func apply(zoom: Double) {
        guard zoom != appliedZoom else { return }
        appliedZoom = zoom
        view.font = NSFont(descriptor: view.font.fontDescriptor, size: (baseFontSize * CGFloat(zoom)).rounded()) ?? view.font
    }

    func connect() {
        guard !closed, !connecting else { return }
        connecting = true
        let socketPath = socketPath
        Task {
            do {
                // Attach at the size the view really has, so the daemon draws the
                // snapshot at that size and nothing is reflowed afterwards.
                let path = await attachPathWithSize()
                let s = try await TerminalSession.open(socketPath: socketPath, path: path)
                connecting = false
                guard !closed else { s.close(); return }
                attached(s)
            } catch {
                connecting = false
                dropped(error: error)
            }
        }
    }

    /// Brings the terminal back after close(). SwiftUI can hide a view and show
    /// it again with the same controller (sheets, switching panes); a closed
    /// controller would otherwise stay dead and leave a frozen pane.
    func resume() {
        guard closed else { return }
        closed = false
        attempts = 0
        if case .exited = phase { return }
        phase = .connecting
        connect()
    }

    /// The attach path with ?cols=&rows=, once the view is in a window and laid out
    /// (or without them if that takes more than about a second).
    private func attachPathWithSize() async -> String {
        for _ in 0..<20 {
            view.layoutSubtreeIfNeeded()
            let size = view.terminalDimensions
            if view.window != nil, view.bounds.width >= 50, size.cols > 0, size.rows > 0 {
                return "\(target.attachPath)?cols=\(size.cols)&rows=\(size.rows)"
            }
            try? await Task.sleep(for: .milliseconds(50))
        }
        return target.attachPath
    }

    private func attached(_ s: TerminalSession) {
        session?.close()
        session = s
        let feeder = view.feedSender
        nonisolated(unsafe) let termView = view
        s.start(onFrame: { frame in
            switch frame {
            case .other(let type, let data) where type == UInt8(ascii: "Z") && data.count == 4:
                // The size the snapshot was drawn at: replay it at that size.
                let cols = Int(data[data.startIndex]) << 8 | Int(data[data.startIndex + 1])
                let rows = Int(data[data.startIndex + 2]) << 8 | Int(data[data.startIndex + 3])
                DispatchQueue.main.sync { termView.resize(cols: cols, rows: rows) }
            case .snapshot(let data):
                feeder.feed(text: "\u{1b}c")
                feeder.feed(byteArray: ArraySlice(data))
            case .output(let data):
                DispatchQueue.main.async { [weak self] in self?.relaunchRetried = false }
                feeder.feed(byteArray: ArraySlice(data))
            default:
                break
            }
        }, onEnd: { [weak self] code in
            Task { @MainActor in self?.ended(s, code: code) }
        })
        // Report the size only once the view has been laid out: the daemon makes the
        // app repaint on the first size it hears, and a pre-layout size would be wrong.
        reportSize(to: s, tries: 0)
        attempts = 0
        phase = .live
    }

    private func reportSize(to s: TerminalSession, tries: Int) {
        DispatchQueue.main.async { [weak self, weak s] in
            guard let self, let s, !self.closed, s === self.session else { return }
            self.view.layoutSubtreeIfNeeded()
            let size = self.view.terminalDimensions
            // Not in a window yet (or not laid out): try again shortly, then report anyway.
            if (self.view.window == nil || self.view.bounds.width < 50) && tries < 20 {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { self.reportSize(to: s, tries: tries + 1) }
                return
            }
            // The replay ran at the PTY's size; now fit the emulator to the view.
            if size.cols > 0, size.rows > 0 { self.view.resize(cols: size.cols, rows: size.rows) }
            s.resize(cols: size.cols, rows: size.rows)
        }
    }

    private var relaunchRetried = false

    private func ended(_ s: TerminalSession, code: Int32?) {
        guard s === session, !closed else { return }
        s.close()
        session = nil
        // SIGTERM (143) or SIGKILL (137) is how the daemon ends an agent it is replacing
        // (model change). Look once for the new one before calling it an exit.
        if let code, (code == 143 || code == 137), !relaunchRetried {
            relaunchRetried = true
            phase = .reconnecting(attempt: 1)
            Task {
                try? await Task.sleep(for: .milliseconds(700))
                connect()
            }
        } else if let code {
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
        if let accent = scheme.flatMap({ NSColor(hex: $0.str("accent")) }) {
            view.caretColor = accent
        } else {
            view.caretColor = .selectedControlColor
        }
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
    @Environment(\.appZoom) private var zoom

    func makeNSView(context: Context) -> TerminalView {
        controller.resume()
        controller.apply(scheme: scheme)
        controller.apply(zoom: zoom)
        // Again after the wizard sheet has closed, which would otherwise take focus back.
        for delay in [0.0, 0.3, 0.8] {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [controller] in controller.focus() }
        }
        return controller.view
    }

    func updateNSView(_ nsView: TerminalView, context: Context) {
        controller.apply(scheme: scheme)
        controller.apply(zoom: zoom)
    }

    func makeCoordinator() -> TerminalController { controller }

    static func dismantleNSView(_ nsView: TerminalView, coordinator: TerminalController) {
        coordinator.close()
    }
}

/// The terminal plus connection/exit overlays. In a compare lane it also shows a thin title strip.
struct TerminalScreen: View {
    @EnvironmentObject var model: AppModel
    let target: OpenTarget
    var lane: Bool
    @StateObject private var controller: TerminalController

    init(target: OpenTarget, lane: Bool = false) {
        self.target = target
        self.lane = lane
        _controller = StateObject(wrappedValue: TerminalController(target: target, socketPath: AppModel.shared.client.socketPath))
    }

    var body: some View {
        VStack(spacing: 0) {
            if lane { laneStrip }
            ZStack(alignment: .topTrailing) {
                TerminalHost(controller: controller, scheme: model.activeScheme)
                overlay
                if !lane, isConnecting {
                    phaseLabel
                        .font(AppFont.meta)
                        .padding(.horizontal, AppSpacing.lg)
                        .padding(.vertical, AppSpacing.xs)
                        .background(.regularMaterial, in: Capsule())
                        .padding(AppSpacing.md)
                }
            }
        }
        .onAppear { controller.resume() }
        .onDisappear { controller.close() }
    }

    private var title: String {
        switch target {
        case .session(let id): return model.session(id)?.name ?? "Session"
        case .helper(_, let title): return title
        case .work: return "Work"
        }
    }

    private var laneStrip: some View {
        HStack(spacing: AppSpacing.md) {
            if let id = target.sessionID, let s = model.session(id) {
                StatusDot(status: s.status)
                Text(s.tool.capitalized).fontWeight(.bold)
                if !s.model.isEmpty { Text(s.model).foregroundStyle(.secondary).lineLimit(1) }
                if !s.gitSummary.isEmpty {
                    Text(s.gitSummary).foregroundStyle(StatusStyle.tone(s.gitTone)).lineLimit(1)
                }
            } else {
                Text(title).fontWeight(.semibold)
            }
            Spacer()
            phaseLabel
        }
        .font(AppFont.meta)
        .padding(.horizontal, AppSpacing.lg)
        .frame(height: 26)
        .background(.bar)
        .overlay(alignment: .bottom) { Divider() }
        .contentShape(Rectangle())
        .onTapGesture { if let id = target.sessionID { model.selectedID = id } }
    }

    private var isConnecting: Bool {
        switch controller.phase {
        case .connecting, .reconnecting: return true
        default: return false
        }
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
        VStack(spacing: AppSpacing.xl) {
            Image(systemName: systemImage).font(AppFont.style(.largeTitle))
            Text(title).font(AppFont.section)
            if !message.isEmpty { Text(message).foregroundStyle(.secondary).multilineTextAlignment(.center) }
            HStack { actions() }
        }
        .padding(AppSpacing.wide)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: AppRadius.card))
    }
}
