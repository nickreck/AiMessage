// click X Y [right]       posts a mouse click at the screen point X,Y (points, not pixels)
// click X Y scroll LINES  scrolls at X,Y instead; a negative LINES scrolls down
// Build: swiftc -O scripts/record/click.swift -o /tmp/click
import CoreGraphics
import Foundation

let args = CommandLine.arguments
func usage() -> Never {
  FileHandle.standardError.write("usage: click X Y [right] | click X Y scroll LINES\n".data(using: .utf8)!)
  exit(2)
}
enum Action { case click, rightClick, scroll(Int32) }
guard args.count >= 3, let x = Double(args[1]), let y = Double(args[2]) else { usage() }
let action: Action
switch (args.count, args.dropFirst(3).first) {
case (3, nil): action = .click
case (4, "right"): action = .rightClick
case (5, "scroll"):
  guard let lines = Int32(args[4]) else { usage() }
  action = .scroll(lines)
default: usage()
}
let point = CGPoint(x: x, y: y)

func post(_ event: CGEvent?) { event?.post(tap: .cghidEventTap) }

func press(_ down: CGEventType, _ up: CGEventType, _ button: CGMouseButton) {
  post(CGEvent(mouseEventSource: nil, mouseType: down, mouseCursorPosition: point, mouseButton: button))
  usleep(60_000)
  post(CGEvent(mouseEventSource: nil, mouseType: up, mouseCursorPosition: point, mouseButton: button))
}

post(CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: point, mouseButton: .left))
usleep(80_000)
switch action {
case .click: press(.leftMouseDown, .leftMouseUp, .left)
case .rightClick: press(.rightMouseDown, .rightMouseUp, .right)
case .scroll(let lines):
  for _ in 0..<abs(lines) {
    post(CGEvent(scrollWheelEvent2Source: nil, units: .line, wheelCount: 1, wheel1: lines < 0 ? -1 : 1, wheel2: 0, wheel3: 0))
    usleep(15_000)
  }
}
