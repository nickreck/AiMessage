import AgentKit
import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// A file waiting in the message box to go with the next message.
struct DraftAttachment: Identifiable {
    let id = UUID()
    let name: String
    let mime: String
    let data: Data
    /// A picture of it, for an image.
    let image: NSImage?

    static let maxBytes = 25 << 20

    var isImage: Bool { image != nil }

    init?(name: String, mime: String, data: Data) {
        guard !data.isEmpty else { return nil }
        self.name = name
        self.mime = mime
        self.data = data
        image = mime.hasPrefix("image/") ? NSImage(data: data) : nil
    }

    /// A file on disk, or nil when it is a folder, unreadable or too big.
    static func file(_ url: URL) -> DraftAttachment? {
        guard url.isFileURL,
              let values = try? url.resourceValues(forKeys: [.isDirectoryKey, .fileSizeKey, .contentTypeKey]),
              values.isDirectory != true, (values.fileSize ?? 0) <= maxBytes,
              let data = try? Data(contentsOf: url) else { return nil }
        let mime = values.contentType?.preferredMIMEType ?? "application/octet-stream"
        return DraftAttachment(name: url.lastPathComponent, mime: mime, data: data)
    }

    /// A picture held as pixels (a screenshot, an image copied from a page), kept as PNG.
    static func picture(_ image: NSImage, name: String = "Pasted image.png") -> DraftAttachment? {
        guard let tiff = image.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff),
              let png = rep.representation(using: .png, properties: [:]) else { return nil }
        return DraftAttachment(name: name, mime: "image/png", data: png)
    }

    /// What is on the pasteboard that can be attached: files copied in Finder, or an image.
    /// Plain text is not, so a paste of words goes to the text field as usual.
    static func fromPasteboard(_ pb: NSPasteboard = .general) -> [DraftAttachment] {
        if let urls = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
            return urls.compactMap(file)
        }
        if pb.string(forType: .string) != nil, pb.data(forType: .png) == nil, pb.data(forType: .tiff) == nil { return [] }
        if let images = pb.readObjects(forClasses: [NSImage.self]) as? [NSImage] {
            return images.compactMap { picture($0) }
        }
        return []
    }

    /// Reads what was dropped on the message box.
    static func load(_ providers: [NSItemProvider], into add: @escaping @MainActor ([DraftAttachment]) -> Void) {
        for provider in providers {
            if provider.canLoadObject(ofClass: URL.self) {
                _ = provider.loadObject(ofClass: URL.self) { url, _ in
                    if let url, url.isFileURL, let a = file(url) { Task { @MainActor in add([a]) } }
                }
            } else if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
                provider.loadDataRepresentation(forTypeIdentifier: UTType.image.identifier) { data, _ in
                    if let data, let image = NSImage(data: data), let a = picture(image, name: "Dropped image.png") {
                        Task { @MainActor in add([a]) }
                    }
                }
            }
        }
    }

    /// Opens the system's file picker.
    @MainActor static func choose() -> [DraftAttachment] {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.message = "Choose files to attach"
        guard panel.runModal() == .OK else { return [] }
        return panel.urls.compactMap(file)
    }
}

/// The attachments waiting in the message box: pictures as thumbnails, other files as small
/// chips, each with a button to take it off again, like Messages.
struct AttachmentStrip: View {
    @Environment(\.appTheme) private var theme
    let items: [DraftAttachment]
    let remove: (DraftAttachment) -> Void

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: AppSpacing.md) {
                ForEach(items) { a in
                    ZStack(alignment: .topTrailing) {
                        if let image = a.image {
                            Image(nsImage: image).resizable().scaledToFill()
                                .frame(width: 64, height: 64)
                                .clipShape(RoundedRectangle(cornerRadius: ChatMetrics.inset, style: .continuous))
                        } else {
                            VStack(spacing: AppSpacing.xs) {
                                Image(systemName: "doc.fill").font(AppFont.style(.title3)).foregroundStyle(theme.muted)
                                Text(a.name).font(AppFont.note).lineLimit(2).multilineTextAlignment(.center)
                            }
                            .padding(AppSpacing.sm)
                            .frame(width: 84, height: 64)
                            .background(theme.text.opacity(0.08), in: RoundedRectangle(cornerRadius: ChatMetrics.inset, style: .continuous))
                        }
                        Button { remove(a) } label: {
                            Image(systemName: "xmark.circle.fill").font(AppFont.system(size: 17))
                                .symbolRenderingMode(.palette).foregroundStyle(.white, Color.black.opacity(0.6))
                        }
                        .buttonStyle(.plain)
                        .offset(x: 6, y: -6)
                        .help("Remove \(a.name)")
                        .accessibilityLabel("Remove \(a.name)")
                    }
                    .padding(.top, AppSpacing.sm).padding(.trailing, AppSpacing.sm)
                    .transition(.scale(scale: 0.6).combined(with: .opacity))
                }
            }
        }
        .appAnimation(AppMotion.expand, value: items.map(\.id))
    }
}

/// A picture someone sent, drawn as itself in the thread. Click to open it.
struct ImageBubble: View {
    /// The longest side a picture is drawn at in the thread. Bigger pictures are scaled down, smaller ones are not.
    static let maxSide: CGFloat = 240

    let part: ChatPart
    @State private var image: NSImage?
    @State private var missing = false

    /// The picture's own shape, scaled down so its longest side is at most `maxSide`.
    static func fitted(_ size: CGSize) -> CGSize {
        let longest = max(size.width, size.height)
        guard longest > 0 else { return CGSize(width: maxSide, height: maxSide) }
        let scale = min(1, maxSide / longest)
        return CGSize(width: (size.width * scale).rounded(), height: (size.height * scale).rounded())
    }

    var body: some View {
        Group {
            if let image {
                let size = Self.fitted(image.size)
                Image(nsImage: image).resizable()
                    .frame(width: size.width, height: size.height)
                    .clipShape(RoundedRectangle(cornerRadius: ChatMetrics.radius, style: .continuous))
                    .onTapGesture { NSWorkspace.shared.open(URL(fileURLWithPath: part.path)) }
                    .help("\(part.name). Click to open.")
            } else {
                FileBubble(part: part, symbol: missing ? "photo.badge.exclamationmark" : "photo")
            }
        }
        .task(id: part.path) {
            let path = part.path
            let loaded = await Task.detached { NSImage(contentsOfFile: path) }.value
            image = loaded
            missing = loaded == nil
        }
    }
}

/// A file someone sent: its name on a small card; click to open it.
struct FileBubble: View {
    @Environment(\.appTheme) private var theme
    let part: ChatPart
    var symbol = "doc.fill"

    var body: some View {
        Button { NSWorkspace.shared.open(URL(fileURLWithPath: part.path)) } label: {
            HStack(spacing: AppSpacing.md) {
                Image(systemName: symbol).font(AppFont.style(.title3)).foregroundStyle(theme.muted)
                Text(part.name).lineLimit(1).truncationMode(.middle).frame(maxWidth: 220, alignment: .leading)
            }
            .padding(.horizontal, AppSpacing.xl).padding(.vertical, 9)
            .background(theme.text.opacity(0.1), in: RoundedRectangle(cornerRadius: ChatMetrics.radius, style: .continuous))
        }
        .buttonStyle(.plain)
        .help("Open \(part.name)")
    }
}

/// Turns a paste of a picture or a file into an attachment. Cmd-V is the Edit menu's key
/// equivalent, so the text box never sees it as a key press; this watches for it first and
/// leaves a paste of words to the text box.
@MainActor
final class PasteMonitor {
    private var token: Any?

    /// `when` lets a screen that shares the window with another chat (side by side) take a paste only
    /// while its own composer has the focus.
    func start(when: @escaping @MainActor () -> Bool = { true }, add: @escaping @MainActor ([DraftAttachment]) -> Void) {
        stop()
        token = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            MainActor.assumeIsolated { when() && Self.handle(event, add) } ? nil : event
        }
    }

    /// True when the key was a paste of attachments and has been taken.
    private static func handle(_ event: NSEvent, _ add: @MainActor ([DraftAttachment]) -> Void) -> Bool {
        guard event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
              event.charactersIgnoringModifiers?.lowercased() == "v",
              let w = event.window, w.isKeyWindow, w.firstResponder is NSTextView else { return false }
        let pasted = DraftAttachment.fromPasteboard()
        guard !pasted.isEmpty else { return false }
        add(pasted)
        return true
    }

    func stop() {
        if let token { NSEvent.removeMonitor(token) }
        token = nil
    }

}
