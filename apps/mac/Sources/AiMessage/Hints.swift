import AppKit
import ApplicationServices
import SwiftUI

/// Key hints: label every control in the front window (buttons, menus, tabs, toggles, text boxes,
/// list rows, links), type a label, and that control is clicked, as if with the mouse. This is how
/// every panel, text bar and menu is reachable without the mouse.
@MainActor
final class Hints: ObservableObject {
    static let shared = Hints()

    struct Target: Identifiable {
        let id: Int
        let label: String
        /// In the window's content coordinates, origin top-left.
        let frame: CGRect
        let title: String
        let role: String
        let found: Found
    }

    @Published private(set) var targets: [Target] = []
    @Published private(set) var typed = ""
    @Published private(set) var active = false
    private weak var window: NSWindow?
    private var panel: NSPanel?

    /// Home-row letters first: they are the quickest to reach.
    private static let alphabet = Array("asdfghjklqwertyuiopzxcvbnm")

    // MARK: Collecting

    private nonisolated static let clickable: Set<String> = [
        "AXButton", "AXCheckBox", "AXRadioButton", "AXPopUpButton", "AXMenuButton", "AXMenuBarItem", "AXLink",
        "AXDisclosureTriangle", "AXTextField", "AXTextArea", "AXComboBox", "AXSearchField", "AXSlider", "AXIncrementor",
        "AXRow", "AXCell", "AXTab", "AXSegmentedControl", "AXSwitch", "AXColorWell", "AXStepper", "AXMenuItem",
    ]

    /// Row-like roles only count when they hold nothing else to click (a list row, not a row with a button in it).
    private nonisolated static let leafOnly: Set<String> = ["AXRow", "AXCell"]

    /// An accessibility element, handed between threads. It is only used for reads and presses.
    struct Found: @unchecked Sendable {
        let element: AXUIElement
        /// Screen rectangle, origin top left of the main display (the accessibility convention).
        let rect: CGRect
        let title: String
        let role: String
        let pressable: Bool
    }

    private nonisolated static func string(_ e: AXUIElement, _ attr: String) -> String {
        var v: CFTypeRef?
        AXUIElementCopyAttributeValue(e, attr as CFString, &v)
        return v as? String ?? ""
    }

    private nonisolated static func rect(_ e: AXUIElement) -> CGRect? {
        var p: CFTypeRef?, s: CFTypeRef?
        AXUIElementCopyAttributeValue(e, kAXPositionAttribute as CFString, &p)
        AXUIElementCopyAttributeValue(e, kAXSizeAttribute as CFString, &s)
        var pt = CGPoint.zero, sz = CGSize.zero
        guard let p, let s, CFGetTypeID(p) == AXValueGetTypeID(), CFGetTypeID(s) == AXValueGetTypeID(),
              AXValueGetValue(p as! AXValue, .cgPoint, &pt), AXValueGetValue(s as! AXValue, .cgSize, &sz) else { return nil }
        return CGRect(origin: pt, size: sz)
    }

    private nonisolated static func children(_ e: AXUIElement) -> [AXUIElement] {
        var v: CFTypeRef?
        AXUIElementCopyAttributeValue(e, kAXChildrenAttribute as CFString, &v)
        return (v as? [AXUIElement]) ?? []
    }

    /// Walks the app's accessibility tree below `root`, inside `scope`. Runs off the main thread:
    /// the accessibility server answers on the main thread, so asking from it would wait forever.
    private nonisolated static func gather(_ root: AXUIElement, scope: CGRect, into out: inout [Found], depth: Int = 0) {
        guard depth < 40, out.count < 500 else { return }
        let role = string(root, kAXRoleAttribute)
        let kids = children(root)
        let before = out.count
        for k in kids {
            if string(k, kAXRoleAttribute) == "AXSheet" && depth > 0 { continue }
            gather(k, scope: scope, into: &out, depth: depth + 1)
        }
        guard clickable.contains(role) else { return }
        if leafOnly.contains(role), out.count > before { return }
        var enabled: CFTypeRef?
        AXUIElementCopyAttributeValue(root, kAXEnabledAttribute as CFString, &enabled)
        if (enabled as? Bool) == false { return }
        guard let r = rect(root), r.width > 4, r.height > 4, scope.intersects(r) else { return }
        var names: CFArray?
        AXUIElementCopyActionNames(root, &names)
        let pressable = ((names as? [String]) ?? []).contains(kAXPressAction)
        var title = string(root, kAXTitleAttribute)
        if title.isEmpty { title = string(root, kAXDescriptionAttribute) }
        out.append(Found(element: root, rect: r, title: title, role: role, pressable: pressable))
    }

    /// The controls of `window` (or of its attached sheet), nearest the top left first.
    nonisolated static func controls(pid: pid_t, scope: CGRect, sheet: Bool) -> [Found] {
        let app = AXUIElementCreateApplication(pid)
        AXUIElementSetMessagingTimeout(app, 1.5)
        var found: [Found] = []
        func near(_ a: CGRect, _ b: CGRect) -> Bool { abs(a.minX - b.minX) < 6 && abs(a.minY - b.minY) < 6 && abs(a.width - b.width) < 8 }
        func visit(_ e: AXUIElement, depth: Int) {
            guard depth < 6 else { return }
            let role = string(e, kAXRoleAttribute)
            if sheet, role == "AXSheet", let r = rect(e), near(r, scope) {
                var tmp: [Found] = []
                gather(e, scope: scope, into: &tmp)
                found = tmp
                return
            }
            if !sheet, role == "AXWindow", let r = rect(e), near(r, scope) {
                var tmp: [Found] = []
                gather(e, scope: scope, into: &tmp)
                found = tmp
                return
            }
            for k in children(e) where found.isEmpty { visit(k, depth: depth + 1) }
        }
        visit(app, depth: 0)
        var seen = Set<String>()
        return found.sorted { ($0.rect.minY / 8).rounded() < ($1.rect.minY / 8).rounded() || (($0.rect.minY / 8).rounded() == ($1.rect.minY / 8).rounded() && $0.rect.minX < $1.rect.minX) }
            .filter { seen.insert("\(Int($0.rect.minX)),\(Int($0.rect.minY)),\(Int($0.rect.width))").inserted }
    }

    /// A window's frame as the accessibility API reports it.
    static func axScope(of window: NSWindow) -> CGRect {
        let h = NSScreen.screens.first?.frame.height ?? 0
        let f = window.frame
        return CGRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    static func labels(_ n: Int) -> [String] {
        let a = alphabet
        if n <= a.count { return a.prefix(n).map { String($0) } }
        var out: [String] = []
        outer: for x in a { for y in a { out.append(String([x, y])); if out.count == n { break outer } } }
        return out
    }

    // MARK: Modes

    func begin(in window: NSWindow?) {
        guard let window else { return }
        let scope = Self.axScope(of: window)
        let pid = ProcessInfo.processInfo.processIdentifier
        let isSheet = window.sheetParent != nil
        let found = Self.controls(pid: pid, scope: scope, sheet: isSheet)
        present(found, in: window, scope: scope)
    }

    private func present(_ found: [Found], in window: NSWindow, scope: CGRect) {
        guard !found.isEmpty else {
            AppModel.shared.toast = "Nothing to click here."
            return
        }
        self.window = window
        let labels = Self.labels(found.count)
        targets = found.enumerated().map { i, f in
            let local = CGRect(x: f.rect.minX - scope.minX, y: f.rect.minY - scope.minY, width: f.rect.width, height: f.rect.height)
            return Target(id: i, label: labels[i], frame: local, title: f.title, role: f.role, found: f)
        }
        typed = ""
        active = true
        showOverlay(on: window)
    }

    func cancel() {
        active = false
        typed = ""
        targets = []
        if let p = panel { window?.removeChildWindow(p); p.orderOut(nil) }
        panel = nil
    }

    /// Returns true when the key was a hint key.
    func handle(_ key: String) -> Bool {
        guard active else { return false }
        if key == "esc" { cancel(); return true }
        if key == "backspace" { if !typed.isEmpty { typed.removeLast() } else { cancel() }; return true }
        guard key.count == 1 else { return true }
        typed += key.lowercased()
        let matches = targets.filter { $0.label.hasPrefix(typed) }
        if matches.isEmpty { typed = ""; return true }
        if matches.count == 1, matches[0].label == typed {
            let t = matches[0]
            let w = window
            cancel()
            click(t, in: w)
        }
        return true
    }

    // MARK: Clicking

    private func click(_ t: Target, in window: NSWindow?) {
        let f = t.found
        if f.pressable {
            _ = AXUIElementPerformAction(f.element, kAXPressAction as CFString)
            return
        }
        guard let window else { return }
        // Text boxes, list rows and the rest: click the middle, as the mouse would.
        let sx = f.rect.midX, sy = f.rect.midY
        let h = NSScreen.screens.first?.frame.height ?? 0
        let point = window.convertFromScreen(NSRect(x: sx, y: h - sy, width: 0, height: 0)).origin
        let number = window.windowNumber
        func event(_ type: NSEvent.EventType) -> NSEvent? {
            NSEvent.mouseEvent(with: type, location: point, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                               windowNumber: number, context: nil, eventNumber: 0, clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0)
        }
        window.makeKey()
        if let down = event(.leftMouseDown) { window.sendEvent(down) }
        DispatchQueue.main.async {
            if let up = event(.leftMouseUp) { window.sendEvent(up) }
        }
    }

    // MARK: Overlay

    private func showOverlay(on window: NSWindow) {
        let frame = window.frame
        let host = NSHostingView(rootView: HintOverlay().environmentObject(self))
        let p = NSPanel(contentRect: frame, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        p.contentView = host
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = false
        p.ignoresMouseEvents = true
        p.level = window.level
        window.addChildWindow(p, ordered: .above)
        panel = p
    }
}

private struct HintOverlay: View {
    @EnvironmentObject var hints: Hints

    var body: some View {
        ZStack(alignment: .topLeading) {
            ForEach(hints.targets.filter { $0.label.hasPrefix(hints.typed) }) { t in
                label(t)
                    .position(x: max(t.frame.minX + 10, 12), y: max(t.frame.minY + 9, 10))
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .allowsHitTesting(false)
    }

    private func label(_ t: Hints.Target) -> some View {
        let rest = String(t.label.dropFirst(hints.typed.count))
        return HStack(spacing: 0) {
            Text(hints.typed.uppercased()).foregroundStyle(.black.opacity(0.4))
            Text(rest.uppercased())
        }
        .font(AppFont.system(size: 11, weight: .bold, design: .monospaced))
        .foregroundStyle(.black)
        .padding(.horizontal, AppSpacing.xs).padding(.vertical, 1)
        .background(Color.yellow, in: RoundedRectangle(cornerRadius: AppRadius.small))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.small).stroke(.black.opacity(0.5), lineWidth: 0.5))
        .shadow(radius: 1, y: 1)
    }
}
