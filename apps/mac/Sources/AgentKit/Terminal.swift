#if os(macOS)
import Darwin
import Foundation

/// A framed terminal attach on the daemon socket.
public final class TerminalSession: @unchecked Sendable {
    private let fd: Int32
    private let pending: Data
    private let lock = NSLock()
    private let writer = DispatchQueue(label: "guild.terminal.write", qos: .userInitiated)
    private var closed = false

    /// Connects and completes the upgrade handshake off the calling thread.
    public static func open(socketPath: String, path: String) async throws -> TerminalSession {
        try await Task.detached {
            try TerminalSession(socketPath: socketPath, path: path)
        }.value
    }

    private init(socketPath: String, path: String) throws {
        let fd = try DaemonClient(socketPath: socketPath).connect()
        do {
            let req = "GET \(path) HTTP/1.1\r\nHost: guild\r\nUpgrade: guild-terminal\r\nConnection: Upgrade\r\n\r\n"
            try writeAll(fd, Data(req.utf8))
            let separator = Data("\r\n\r\n".utf8)
            var buf = Data()
            var tmp = [UInt8](repeating: 0, count: 4096)
            while buf.range(of: separator) == nil {
                let n = Darwin.read(fd, &tmp, tmp.count)
                if n <= 0 { throw DaemonError.connect("the daemon closed the terminal connection") }
                buf.append(tmp, count: n)
            }
            let range = buf.range(of: separator)!
            let head = String(data: buf[..<range.lowerBound], encoding: .utf8) ?? ""
            let status = head.split(separator: "\r\n").first.map(String.init) ?? ""
            if !status.hasPrefix("HTTP/1.1 101") {
                var body = Data(buf[range.upperBound...])
                while let more = Self.readSome(fd, &tmp) { body.append(more) }
                let (code, _) = splitHTTP(buf)
                let msg = (try? JSONSerialization.jsonObject(with: body) as? [String: Any])?["error"] as? String
                throw DaemonError.http(code, msg ?? status, body)
            }
            self.fd = fd
            self.pending = Data(buf[range.upperBound...])
        } catch {
            _ = Darwin.close(fd)
            throw error
        }
    }

    private static func readSome(_ fd: Int32, _ tmp: inout [UInt8]) -> Data? {
        let n = Darwin.read(fd, &tmp, tmp.count)
        return n > 0 ? Data(tmp[0..<n]) : nil
    }

    /// Starts reading frames on a background thread. onFrame sees snapshots and output;
    /// onEnd runs once with the exit code when the server sent X, or nil when the stream dropped.
    public func start(onFrame: @escaping @Sendable (Frame) -> Void, onEnd: @escaping @Sendable (Int32?) -> Void) {
        let initial = pending
        Thread.detachNewThread { [self] in
            var buf = initial
            var tmp = [UInt8](repeating: 0, count: 16384)
            while true {
                while let frame = readFrame(&buf) {
                    if case .exit(let code) = frame {
                        onEnd(code)
                        return
                    }
                    onFrame(frame)
                }
                let n = Darwin.read(fd, &tmp, tmp.count)
                if n <= 0 {
                    onEnd(nil)
                    return
                }
                buf.append(tmp, count: n)
            }
        }
    }

    public func sendInput(_ data: Data) { write(UInt8(ascii: "I"), data) }

    public func resize(cols: Int, rows: Int) {
        guard cols > 0, rows > 0 else { return }
        let c = UInt16(clamping: cols), r = UInt16(clamping: rows)
        write(UInt8(ascii: "R"), Data([UInt8(c >> 8), UInt8(c & 0xff), UInt8(r >> 8), UInt8(r & 0xff)]))
    }

    private func write(_ type: UInt8, _ payload: Data) {
        let frame = encodeFrame(type, payload)
        let fd = self.fd
        writer.async { [self] in
            lock.lock()
            defer { lock.unlock() }
            if !closed { _ = try? writeAll(fd, frame) }
        }
    }

    public func close() {
        lock.lock()
        defer { lock.unlock() }
        if closed { return }
        closed = true
        _ = Darwin.shutdown(fd, SHUT_RDWR)
        _ = Darwin.close(fd)
    }

    deinit { close() }
}

public enum Frame {
    case snapshot(Data)
    case output(Data)
    case exit(Int32)
    case other(UInt8, Data)
}

public func readFrame(_ data: inout Data) -> Frame? {
    guard data.count >= 5 else { return nil }
    let n = data.withUnsafeBytes { raw -> Int in
        let b = raw.bindMemory(to: UInt8.self)
        return Int(UInt32(b[1]) << 24 | UInt32(b[2]) << 16 | UInt32(b[3]) << 8 | UInt32(b[4]))
    }
    if data.count < 5 + n { return nil }
    let typ = data[data.startIndex]
    let payload = data.subdata(in: data.startIndex + 5 ..< data.startIndex + 5 + n)
    data.removeSubrange(data.startIndex ..< data.startIndex + 5 + n)
    switch typ {
    case UInt8(ascii: "S"): return .snapshot(payload)
    case UInt8(ascii: "O"): return .output(payload)
    case UInt8(ascii: "X"):
        let code: Int32 = payload.count == 4 ? payload.withUnsafeBytes { $0.load(as: Int32.self).bigEndian } : 0
        return .exit(code)
    default: return .other(typ, payload)
    }
}

public func encodeFrame(_ type: UInt8, _ payload: Data) -> Data {
    var out = Data([type])
    var n = UInt32(payload.count).bigEndian
    out.append(Data(bytes: &n, count: 4))
    out.append(payload)
    return out
}
#endif
