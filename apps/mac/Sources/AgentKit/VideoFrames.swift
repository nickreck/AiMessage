import Foundation

/// Which still frames to take from a screen recording, so an agent that cannot read video can see it.
public enum VideoFrames {
    /// The most frames taken from one recording.
    public static let maxFrames = 8

    /// File extensions the Quick panel treats as a recording.
    public static let extensions: Set<String> = ["mov", "mp4", "m4v"]

    public static func isVideo(name: String) -> Bool {
        extensions.contains((name as NSString).pathExtension.lowercased())
    }

    /// Times in seconds, evenly spaced: the recording is cut into equal parts (one per second, at most
    /// `maxFrames`) and each frame is the middle of its part, so neither a black first frame nor the very
    /// end is chosen. A recording of no known length gives no times.
    public static func times(duration: Double, maxFrames: Int = VideoFrames.maxFrames) -> [Double] {
        guard duration.isFinite, duration > 0, maxFrames > 0 else { return [] }
        let count = min(maxFrames, max(1, Int(duration.rounded(.up))))
        let step = duration / Double(count)
        return (0..<count).map { (Double($0) + 0.5) * step }
    }

    /// The name of the nth frame (1-based) of a recording called `name`.
    public static func frameName(of name: String, index: Int) -> String {
        let base = (name as NSString).deletingPathExtension
        return "\(base) frame \(index).png"
    }
}
