import Foundation

/// The scrolling rules every chat thread shares, as plain numbers so they can be tested.
public enum ChatScroll {
    public enum Edge: Equatable, Sendable { case older, newer }

    /// How far from the bottom the reader must be before the jump-to-latest button shows.
    public static let awayDistance: Double = 160
    /// How close to an end a page starts loading.
    public static let loadDistance: Double = 300

    /// True when the reader has scrolled well above the newest message.
    public static func isAway(contentHeight: Double, offsetY: Double, containerHeight: Double) -> Bool {
        contentHeight - (offsetY + containerHeight) > awayDistance
    }

    /// Which page to load, if any. Only a reader who is scrolling loads one: a jump the layout makes on its
    /// own (a row changing height, a page landing) must never start a page.
    public static func edgeToLoad(offsetY: Double, contentHeight: Double, containerHeight: Double,
                                  userScrolling: Bool, hasOlder: Bool, hasNewer: Bool, paging: Bool) -> Edge? {
        guard userScrolling, !paging else { return nil }
        if hasOlder, offsetY < loadDistance { return .older }
        if hasNewer, contentHeight - (offsetY + containerHeight) < loadDistance { return .newer }
        return nil
    }
}
