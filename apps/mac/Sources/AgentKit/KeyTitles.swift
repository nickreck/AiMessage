/// The name of each key action as people read it, in the menus, the palette and Settings, Keys. Kept here
/// so the wording is covered by tests; the action ids are the shared keymap's and never change.
public enum KeyTitles {
    public static let byAction: [String: String] = [
        "new": "New errand", "new_job": "New commission", "new_background": "New errand in background",
        "quick": "Quick errand", "compare": "Compare Claude and Grok",
        "open": "Open", "ship": "Ship", "model": "Change model", "rename": "Rename", "close": "Close",
        "history": "History", "retry": "Retry", "budget": "Budget", "usage": "Usage", "analytics": "Analytics",
        "settings": "Settings", "refresh": "Refresh", "help": "Help", "quit": "Quit", "feedback": "Report issue",
        "memory": "Memory", "todos": "To-dos", "doctor": "Doctor", "palette": "Command palette",
        "sidebar": "Back to the list", "back": "Errand overview", "next": "Next item", "prev": "Previous item",
        "search": "Search", "search_next": "Next match", "search_prev": "Previous match", "insert": "Start typing",
        "down": "Move down", "up": "Move up", "top": "Jump to top", "bottom": "Jump to bottom",
        "half_down": "Half page down", "half_up": "Half page up", "hints": "Show key hints",
        "work_page_next": "Next section of a commission", "work_page_prev": "Previous section of a commission",
        "command": "Command palette (Vim style)", "text_normal": "Leave typing mode",
    ]
}
