// winid PID: prints "id x y width height" (screen points) for each on-screen window of the
// process PID, largest first. Build: swiftc -O scripts/record/winid.swift -o /tmp/winid
import CoreGraphics
import Foundation

guard CommandLine.arguments.count == 2, let pid = Int32(CommandLine.arguments[1]) else {
  FileHandle.standardError.write("usage: winid PID\n".data(using: .utf8)!)
  exit(2)
}
let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as? [[String: Any]] ?? []
var found: [(id: Int, bounds: CGRect)] = []
for window in windows where window[kCGWindowOwnerPID as String] as? Int32 == pid {
  guard let id = window[kCGWindowNumber as String] as? Int,
    let dict = window[kCGWindowBounds as String] as? NSDictionary,
    let bounds = CGRect(dictionaryRepresentation: dict)
  else { continue }
  found.append((id, bounds))
}
for w in found.sorted(by: { $0.bounds.width * $0.bounds.height > $1.bounds.width * $1.bounds.height }) {
  print(w.id, Int(w.bounds.minX), Int(w.bounds.minY), Int(w.bounds.width), Int(w.bounds.height))
}
