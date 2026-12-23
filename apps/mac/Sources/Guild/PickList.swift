import AppKit
import SwiftUI

/// A list you pick one row from, with the terminal's keys: j and k (or the arrows) move,
/// gg and G jump to the ends, Ctrl-d and Ctrl-u move half a page, and / (or i) searches:
/// type to narrow the list, Down or Enter go back to it, Esc clears the search. It draws its own
/// highlight, scrolls to keep the highlighted row in view, and catches the keys itself so they
/// work as soon as it appears. A text field that has the keyboard keeps its typing. A row can have a
/// header drawn above it: it scrolls with the row but is never highlighted, hovered or picked.
struct PickList<ID: Hashable, Row: View, Header: View>: View {
    let ids: [ID]
    @Binding var selection: ID?
    var activate: ((ID) -> Void)?
    /// The text a row is found by. Without it the list has no search.
    var search: ((ID) -> String)?
    /// Extra keys for the sheet that owns the list (x, e, d ...), tried before the list's own and only
    /// when no text field has the keyboard. Gets the key and the highlighted row; true means handled.
    var keys: ((String, ID?) -> Bool)?
    @ViewBuilder var row: (ID) -> Row
    @ViewBuilder var header: (ID) -> Header

    @Environment(\.appTheme) private var theme
    @State private var query = ""
    @State private var hovered: ID?
    @FocusState private var searching: Bool

    private var shown: [ID] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard let search, !q.isEmpty else { return ids }
        return ids.filter { search($0).lowercased().contains(q) }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            if search != nil {
                // Always there, so pressing / has a box to put the cursor in.
                HStack(spacing: AppSpacing.sm) {
                    Image(systemName: "magnifyingglass").foregroundStyle(.secondary).font(AppFont.body)
                    TextField("Search", text: $query).textFieldStyle(.plain).focused($searching)
                    if !query.isEmpty {
                        Button { query = "" } label: { Image(systemName: "xmark.circle.fill") }
                            .buttonStyle(.plain).foregroundStyle(.tertiary)
                            .help("Clear search").accessibilityLabel("Clear search")
                    } else if !searching {
                        KeyChip(text: "/")
                    }
                }
                .padding(.horizontal, 9).padding(.vertical, 5)
                .background(RoundedRectangle(cornerRadius: AppRadius.control).fill(Color.primary.opacity(searching ? 0.09 : 0.06)))
                .overlay(RoundedRectangle(cornerRadius: AppRadius.control).strokeBorder(theme.accent.opacity(searching ? 0.6 : 0), lineWidth: 2))
                .appAnimation(AppMotion.select, value: searching)
                .onChange(of: query) { _, _ in
                    if let first = shown.first, !shown.contains(where: { $0 == selection }) { selection = first }
                }
            }
            list
        }
        .background(ListKeys(onKey: handle))
    }

    private var list: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(spacing: AppSpacing.hairline) {
                    if shown.isEmpty { Text("No results").foregroundStyle(.secondary).padding(AppSpacing.xxl).frame(maxWidth: .infinity) }
                    ForEach(shown, id: \.self) { id in
                        VStack(alignment: .leading, spacing: AppSpacing.sm) {
                            header(id).padding(.horizontal, AppSpacing.lg)
                            row(id)
                                .padding(.horizontal, AppSpacing.lg).padding(.vertical, AppSpacing.sm)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(RoundedRectangle(cornerRadius: AppRadius.control).fill(fill(id)))
                                .appAnimation(AppMotion.hover, value: hovered)
                                .appAnimation(AppMotion.select, value: selection)
                                .contentShape(Rectangle())
                                .onHover { inside in hovered = inside ? id : (hovered == id ? nil : hovered) }
                                .onTapGesture(count: 2) { selection = id; activate?(id) }
                                .onTapGesture { selection = id }
                        }
                        .id(id)
                    }
                }
                .padding(AppSpacing.sm)
            }
            .id(query)  // a new search starts at the top; the old scroll position could be past the end
            .onChange(of: selection) { _, s in if let s { proxy.scrollTo(s) } }
            .onAppear { if let s = selection { proxy.scrollTo(s, anchor: .center) } }
        }
        .background(RoundedRectangle(cornerRadius: AppRadius.card).fill(Color.primary.opacity(0.04)))
        .clipShape(RoundedRectangle(cornerRadius: AppRadius.card))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.card).strokeBorder(Color(nsColor: .separatorColor)))
    }

    /// Selected rows get the accent; the row under the pointer a faint wash.
    private func fill(_ id: ID) -> Color {
        if selection == id { return theme.accent.opacity(0.28) }
        return hovered == id ? Color.primary.opacity(0.06) : Color.clear
    }

    private func move(_ by: Int) {
        let ids = shown
        guard !ids.isEmpty else { return }
        let i = ids.firstIndex { $0 == selection } ?? (by > 0 ? -1 : ids.count)
        selection = ids[min(max(i + by, 0), ids.count - 1)]
    }

    /// `typing` is true while a text field has the keyboard (the search box, or another field in
    /// the window): then only the keys that leave it are ours. `pending` is the first g of gg.
    private func handle(_ key: String, _ typing: Bool, _ pending: inout String, _ window: NSWindow?, _ event: NSEvent) -> Bool {
        if KeyGate.route(event) { return true }
        let map = AppModel.shared.keymap
        func hit(_ action: String) -> Bool { map[action]?.contains(key) == true }
        if typing {
            guard searching else { return false }  // some other field: leave it alone
            switch key {
            case "esc": query = ""; searching = false; window?.makeFirstResponder(nil)
            case "enter", "tab":
                searching = false
                window?.makeFirstResponder(nil)
                if key == "enter", let s = selection { activate?(s) }
            case "down", "ctrl+n": move(1)
            case "up", "ctrl+p": move(-1)
            default: return false
            }
            return true
        }
        let typedBefore = pending
        pending = ""
        if typedBefore.isEmpty, let keys, keys(key, selection) { return true }
        if hit("search") && typedBefore.isEmpty { guard search != nil else { return false }; searching = true; return true }
        if key == "esc" { guard !query.isEmpty else { return false }; query = ""; return true }
        for action in ["top", "bottom", "half_down", "half_up", "down", "up"] {
            let s = Keymap.step(action, key: key, pending: typedBefore, in: map)
            if s.hit {
                switch action {
                case "top": selection = shown.first
                case "bottom": selection = shown.last
                case "half_down": move(6)
                case "half_up": move(-6)
                case "down": move(1)
                default: move(-1)
                }
                return true
            }
            if !s.pending.isEmpty { pending = s.pending; return true }
        }
        if hit("open") || key == " " {
            if let s = selection, let activate { activate(s) } else { return false }
            return true
        }
        return false
    }
}

extension PickList where Header == EmptyView {
    init(ids: [ID], selection: Binding<ID?>, activate: ((ID) -> Void)? = nil, search: ((ID) -> String)? = nil,
         keys: ((String, ID?) -> Bool)? = nil, @ViewBuilder row: @escaping (ID) -> Row) {
        self.init(ids: ids, selection: selection, activate: activate, search: search, keys: keys, row: row, header: { _ in EmptyView() })
    }
}

/// Installs a key monitor for as long as it is on screen, in its own window only. The global list
/// monitor stands down while a sheet is up, so the two never both see a key.
struct ListKeys: NSViewRepresentable {
    let onKey: (String, Bool, inout String, NSWindow?, NSEvent) -> Bool

    func makeCoordinator() -> Coordinator { Coordinator() }
    func makeNSView(context: Context) -> NSView {
        let v = NSView()
        context.coordinator.view = v
        context.coordinator.onKey = onKey
        context.coordinator.install()
        DispatchQueue.main.async { [weak v] in
            context.coordinator.window = v?.window
            KeyGate.listAppeared(v?.window)
        }
        context.coordinator.releaseSearchFocus()
        return v
    }
    func updateNSView(_ v: NSView, context: Context) { context.coordinator.onKey = onKey }
    static func dismantleNSView(_ v: NSView, coordinator: Coordinator) {
        coordinator.remove()
        KeyGate.listGone(coordinator.window)
    }

    /// Key names in keymap notation, plus the navigation keys a list uses.
    static func name(_ event: NSEvent) -> String? {
        switch event.keyCode {
        case 48: return event.modifierFlags.intersection([.command, .option, .control]).isEmpty ? "tab" : nil
        case 115: return "home"
        case 119: return "end"
        case 116: return "pgup"
        case 121: return "pgdown"
        default: return ListKeyMonitor.name(event)
        }
    }

    @MainActor
    final class Coordinator {
        weak var view: NSView?
        weak var window: NSWindow?
        var onKey: ((String, Bool, inout String, NSWindow?, NSEvent) -> Bool)?
        private var token: Any?
        private var pending = ""
        private var typedYet = false

        func install() {
            token = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
                let consumed: Bool = MainActor.assumeIsolated {
                    guard let self, let w = self.view?.window, event.window === w, w.isKeyWindow,
                          let key = ListKeys.name(event) else { return false }
                    let typing = w.firstResponder.map { $0 is NSText || $0 is NSTextField } ?? false
                    if typing { self.typedYet = true }
                    return self.onKey?(key, typing, &self.pending, w, event) ?? false
                }
                return consumed ? nil : event
            }
        }

        /// SwiftUI gives the first text box the keyboard when a sheet opens. A list should open
        /// with its own keys live (j and k move), and take / to search, as in the terminal.
        func releaseSearchFocus() {
            for delay in [0.0, 0.15, 0.4] {
                DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                    guard let self, let w = self.view?.window, let text = w.firstResponder as? NSText,
                          !self.typedYet, text.string.isEmpty else { return }
                    w.makeFirstResponder(nil)
                }
            }
        }

        func remove() { if let t = token { NSEvent.removeMonitor(t); token = nil } }
    }
}
