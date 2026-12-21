@preconcurrency import AVFoundation
import SwiftUI
import UIKit

/// Pairing with the Mac: scan its QR code, or paste the link under it.
struct PairView: View {
    @Bindable var model: PairModel
    @State private var scanning = false

    /// Shown while a link waits to be confirmed; dismissing it cancels the link.
    private var confirming: Binding<Bool> {
        Binding(get: { model.pending != nil }, set: { if !$0 { model.cancelPending() } })
    }

    var body: some View {
        NavigationStack {
            Form {
                if let notice = model.notice {
                    Section { Label(notice, systemImage: "exclamationmark.circle").foregroundStyle(.orange) }
                }
                Section {
                    Text("On your Mac, open Guild's Settings, choose Remote access, then Pair a phone. It shows a QR code.")
                    Button("Scan the QR code") { scanning = true }
                }
                Section("Or paste the link") {
                    TextField("guild://pair?…", text: $model.linkText, axis: .vertical)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button("Pair") { model.reviewPastedLink() }
                        .disabled(model.pairing || model.linkText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                if model.pairing {
                    Section { ProgressView("Pairing with your Mac…") }
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("Pair with your Mac")
            .sheet(isPresented: $scanning) {
                QRScannerSheet { link in
                    scanning = false
                    model.review(link)
                }
            }
            .confirmationDialog("Pair with this Mac?", isPresented: confirming, titleVisibility: .visible) {
                Button("Connect") { Task { await model.confirm() } }
                Button("Cancel", role: .cancel) { model.cancelPending() }
            } message: {
                Text(model.confirmation ?? "")
            }
        }
    }
}

/// The camera, looking for the pairing QR code.
struct QRScannerSheet: View {
    let onCode: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var problem: String?

    var body: some View {
        NavigationStack {
            Group {
                if let problem {
                    ContentUnavailableView("Can't scan", systemImage: "camera", description: Text(problem))
                } else {
                    QRScanner(onCode: onCode) { problem = $0 }.ignoresSafeArea()
                }
            }
            .navigationTitle("Scan the QR code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        }
    }
}

private struct QRScanner: UIViewControllerRepresentable {
    let onCode: (String) -> Void
    let onProblem: (String) -> Void

    func makeUIViewController(context: Context) -> ScannerController {
        ScannerController(onCode: onCode, onProblem: onProblem)
    }

    func updateUIViewController(_ controller: ScannerController, context: Context) {}
}

/// Runs the capture session and reports the first QR code it reads.
private final class ScannerController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    private let session = AVCaptureSession()
    private let preview: AVCaptureVideoPreviewLayer
    private let onCode: (String) -> Void
    private let onProblem: (String) -> Void
    private var found = false

    init(onCode: @escaping (String) -> Void, onProblem: @escaping (String) -> Void) {
        self.onCode = onCode
        self.onProblem = onProblem
        preview = AVCaptureVideoPreviewLayer(session: session)
        super.init(nibName: nil, bundle: nil)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("not from a storyboard") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        preview.videoGravity = .resizeAspectFill
        view.layer.addSublayer(preview)
        Task { await start() }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview.frame = view.bounds
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        let session = session
        DispatchQueue.global(qos: .userInitiated).async { session.stopRunning() }
    }

    private func start() async {
        guard await AVCaptureDevice.requestAccess(for: .video) else {
            return onProblem("Guild may not use the camera. Allow it in Settings, or paste the link instead.")
        }
        let output = AVCaptureMetadataOutput()
        guard let camera = AVCaptureDevice.default(for: .video), let input = try? AVCaptureDeviceInput(device: camera),
              session.canAddInput(input), session.canAddOutput(output) else {
            return onProblem("This phone's camera isn't available. Paste the link instead.")
        }
        session.addInput(input)
        session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main)
        output.metadataObjectTypes = [.qr]
        let session = session
        DispatchQueue.global(qos: .userInitiated).async { session.startRunning() }
    }

    nonisolated func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject],
                                    from connection: AVCaptureConnection) {
        guard let code = objects.compactMap({ ($0 as? AVMetadataMachineReadableCodeObject)?.stringValue }).first else { return }
        // The delegate queue is the main queue.
        MainActor.assumeIsolated {
            guard !found else { return }
            found = true
            onCode(code)
        }
    }
}
