import Foundation

/// Splits a server-sent events stream into event payloads. Bytes may arrive in any chunks:
/// a line or a UTF-8 character can be split across them. An event is its data: lines joined
/// by newlines, ended by a blank line; comments (": ping"), other fields and events whose data
/// is empty are dropped.
struct RemoteEventParser {
    private var line = Data()
    private var dataLines: [Data] = []

    /// Feeds the next chunk and returns the events it completed, in order.
    mutating func feed(_ chunk: Data) -> [Data] {
        var events: [Data] = []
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
    private mutating func endLine() -> Data? {
        var bytes = line[...]
        if bytes.last == Self.carriageReturn { bytes = bytes.dropLast() }
        if bytes.isEmpty {
            defer { dataLines.removeAll() }
            let data = Data(dataLines.joined(separator: [Self.newline]))
            return data.isEmpty ? nil : data
        }
        guard bytes.first != Self.colon else { return nil }
        let colon = bytes.firstIndex(of: Self.colon) ?? bytes.endIndex
        guard bytes[..<colon].elementsEqual("data".utf8) else { return nil }
        var value = bytes[colon...].dropFirst()
        if value.first == Self.space { value = value.dropFirst() }
        dataLines.append(Data(value))
        return nil
    }
}

/// The wait before each reconnect of the remote event stream: 1s, doubling up to 30s.
public struct RemoteBackoff {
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
