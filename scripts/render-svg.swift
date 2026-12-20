// Renders an SVG to a PNG with a transparent background.
// Usage: swift scripts/render-svg.swift in.svg out.png [width] [height]
// Used to rebuild assets/AppIcon.png from assets/AppIcon.svg (macOS has no other SVG tool on a clean machine).
import AppKit

let args = CommandLine.arguments
guard args.count >= 3, let image = NSImage(contentsOfFile: args[1]) else {
    FileHandle.standardError.write(Data("usage: render-svg.swift in.svg out.png [width] [height]\n".utf8))
    exit(2)
}
let width = args.count > 3 ? Int(args[3]) ?? 1024 : 1024
let height = args.count > 4 ? Int(args[4]) ?? width : width
guard let rep = NSBitmapImageRep(
    bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: height, bitsPerSample: 8, samplesPerPixel: 4,
    hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
), let context = NSGraphicsContext(bitmapImageRep: rep) else { exit(1) }
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = context
NSColor.clear.set()
NSRect(x: 0, y: 0, width: width, height: height).fill()
image.draw(in: NSRect(x: 0, y: 0, width: width, height: height), from: .zero, operation: .sourceOver, fraction: 1)
NSGraphicsContext.restoreGraphicsState()
guard let png = rep.representation(using: .png, properties: [:]) else { exit(1) }
try png.write(to: URL(fileURLWithPath: args[2]))
