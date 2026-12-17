import AVFoundation
import AgentKit
import AppKit

/// Turns a screen recording into pictures, because the agent cannot watch video.
enum VideoStills {
    /// The longest side of a frame; larger pictures are scaled down by the model anyway.
    static let maxSide: CGFloat = 1568

    /// Each attachment as it should be sent: a recording stays, followed by up to
    /// `VideoFrames.maxFrames` evenly spaced frames of it as PNG pictures; anything else is unchanged.
    static func expanded(_ items: [DraftAttachment]) async -> [DraftAttachment] {
        var out: [DraftAttachment] = []
        for item in items {
            out.append(item)
            if VideoFrames.isVideo(name: item.name) { out += await frames(of: item) }
        }
        return out
    }

    /// Frames of a recording held in memory. AVFoundation reads from a file, so the bytes go to a
    /// temporary one for the length of the call.
    static func frames(of video: DraftAttachment) async -> [DraftAttachment] {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("aimessage-" + UUID().uuidString, isDirectory: true)
        let url = dir.appendingPathComponent((video.name as NSString).lastPathComponent)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try video.data.write(to: url)
        } catch { return [] }
        defer { try? FileManager.default.removeItem(at: dir) }

        let asset = AVURLAsset(url: url)
        guard let duration = try? await asset.load(.duration).seconds else { return [] }
        let generator = AVAssetImageGenerator(asset: asset)
        generator.appliesPreferredTrackTransform = true
        generator.maximumSize = CGSize(width: maxSide, height: maxSide)
        generator.requestedTimeToleranceBefore = .positiveInfinity
        generator.requestedTimeToleranceAfter = .positiveInfinity
        var out: [DraftAttachment] = []
        for (i, t) in VideoFrames.times(duration: duration).enumerated() {
            guard let (cg, _) = try? await generator.image(at: CMTime(seconds: t, preferredTimescale: 600)) else { continue }
            let picture = NSImage(cgImage: cg, size: .zero)
            if let frame = DraftAttachment.picture(picture, name: VideoFrames.frameName(of: video.name, index: i + 1)) { out.append(frame) }
        }
        return out
    }
}
