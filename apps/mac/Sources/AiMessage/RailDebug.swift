import Foundation

/// Preview-only trace of the icon rail's hover events (AIMESSAGE_DEBUG_RAIL=<file>): one line per event with a timestamp.
enum RailDebug {
    static func log(_ text: String) {
        guard let path = ProcessInfo.processInfo.environment["AIMESSAGE_DEBUG_RAIL"], !path.isEmpty,
              Bundle.main.bundleURL.lastPathComponent.contains("Preview") else { return }
        let line = String(format: "%.3f %@\n", ProcessInfo.processInfo.systemUptime, text)
        if let h = FileHandle(forWritingAtPath: path) { h.seekToEndOfFile(); h.write(Data(line.utf8)); try? h.close() }
        else { try? line.write(toFile: path, atomically: true, encoding: .utf8) }
    }
}
