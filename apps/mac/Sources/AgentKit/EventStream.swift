import Foundation

/// One event of a server-sent events stream.
struct ServerSentEvent: Equatable, Sendable {
    /// The event's name from its `event:` line; "message" when it has none.
    var name: String
    /// The stream's last event id as of this event: the latest `id:` line, which carries over to
    /// the events after it until another one replaces it. Empty before any.
    var lastEventID: String
    /// The `data:` lines, joined by newlines.
    var data: Data
}

/// Splits a server-sent events stream into events. Bytes may arrive in any chunks: a line or a
/// UTF-8 character can be split across them. An event ends at a blank line; comments (": ping"),
/// unknown fields and events with no data are dropped.
struct ServerSentEventParser {
    private var line = Data()
    private var name = ""
    private var lastEventID = ""
    private var dataLines: [Data] = []

    /// Feeds the next chunk and returns the events it completed, in order.
    mutating func feed(_ chunk: Data) -> [ServerSentEvent] {
        var events: [ServerSentEvent] = []
        for byte in chunk {
            guard byte == Self.newline else {
                line.append(byte)
                continue
            }
            if let event = endLine() { events.append(event) }
            line.removeAll(keepingCapacity: true)
        }
        return events
    }

    private static let newline = UInt8(ascii: "\n")
    private static let carriageReturn = UInt8(ascii: "\r")
    private static let colon = UInt8(ascii: ":")
    private static let space = UInt8(ascii: " ")

    /// Handles the line just ended and returns the event a blank line completes.
    private mutating func endLine() -> ServerSentEvent? {
        var bytes = line[...]
        if bytes.last == Self.carriageReturn { bytes = bytes.dropLast() }
        if bytes.isEmpty { return dispatch() }
        guard bytes.first != Self.colon else { return nil }
        let colon = bytes.firstIndex(of: Self.colon) ?? bytes.endIndex
        var value = bytes[colon...].dropFirst()
        if value.first == Self.space { value = value.dropFirst() }
        switch String(decoding: bytes[..<colon], as: UTF8.self) {
        case "data":
            dataLines.append(Data(value))
        case "event":
            name = String(decoding: value, as: UTF8.self)
        case "id" where !value.contains(0):
            lastEventID = String(decoding: value, as: UTF8.self)
        default:
            break
        }
        return nil
    }

    /// The event the lines so far make, if it has data; either way the next event starts afresh,
    /// keeping only the last event id.
    private mutating func dispatch() -> ServerSentEvent? {
        defer {
            name = ""
            dataLines.removeAll()
        }
        let data = Data(dataLines.joined(separator: [Self.newline]))
        guard !data.isEmpty else { return nil }
        return ServerSentEvent(name: name.isEmpty ? "message" : name, lastEventID: lastEventID, data: data)
    }
}

/// The wait before each reconnect of an event stream: 1s, doubling up to 30s.
public struct RemoteBackoff: Sendable {
    private var attempt = 0

    public static let ceiling: Duration = .seconds(30)

    public init() {}

    public mutating func next() -> Duration {
        let wait = min(Duration.seconds(1 << min(attempt, 5)), Self.ceiling)
        attempt += 1
        return wait
    }

    /// Starts over after a connection that worked.
    public mutating func reset() { attempt = 0 }
}
