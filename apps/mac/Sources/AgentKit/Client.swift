#if os(macOS)
import Darwin
#endif
import Foundation

public enum DaemonError: Error, CustomStringConvertible, LocalizedError {
    case connect(String)
    case http(Int, String, Data)

    public var description: String {
        switch self {
        case .connect(let m): return m
        case .http(let code, let m, _): return m.isEmpty ? "HTTP \(code)" : m
        }
    }

    public var errorDescription: String? { description }

    public var status: Int {
        if case .http(let code, _, _) = self { return code }
        return 0
    }

    /// The decoded JSON error body, for responses like 409 that carry extra keys.
    public var payload: [String: Any] {
        guard case .http(_, _, let data) = self else { return [:] }
        return (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] ?? [:]
    }
}

/// How AgentKit reaches a daemon: the local Unix socket on the Mac (DaemonClient), or the
/// pinned TLS listener from a paired phone (RemoteDaemonClient). Both speak the same routes
/// and yield the same event payloads.
public protocol DaemonTransport: Sendable {
    /// Sends one request and returns the response body, throwing on a status of 300 or more.
    func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data
    /// The daemon's event stream: one JSON object per event, plus {"type":"_disconnected"}
    /// whenever the stream drops. It reconnects on its own until the caller stops iterating.
    func events() -> AsyncStream<Data>
}

public extension DaemonTransport {
    func get(_ path: String) async throws -> Data { try await call("GET", path, nil) }
    func post(_ path: String, _ body: Any?) async throws -> Data { try await call("POST", path, body) }
    func delete(_ path: String) async throws -> Data { try await call("DELETE", path, nil) }

    func json(_ method: String, _ path: String, _ body: Any? = nil) async throws -> Any {
        let data = try await call(method, path, body)
        if data.isEmpty { return [:] }
        return try JSONSerialization.jsonObject(with: data)
    }
}

/// The event an events() stream yields when its connection drops.
let disconnectedEvent = Data(#"{"type":"_disconnected"}"#.utf8)

#if os(macOS)
public struct DaemonClient: DaemonTransport {
    public let socketPath: String
    public init(socketPath: String) { self.socketPath = socketPath }

    /// A bundle can carry its own data folder (the PR preview app sets `GuildHome` to
    /// ~/.guild-preview). Exporting it as GUILD_HOME points this process and the daemon it
    /// starts at that folder. LSEnvironment cannot do this because it does not expand `~`.
    /// An GUILD_HOME already in the environment wins.
    public static func applyBundleHome(_ bundle: Bundle = .main) {
        guard ProcessInfo.processInfo.environment["GUILD_HOME"]?.isEmpty ?? true,
              let raw = bundle.object(forInfoDictionaryKey: "GuildHome") as? String, !raw.isEmpty
        else { return }
        setenv("GUILD_HOME", (raw as NSString).expandingTildeInPath, 1)
    }

    public static func defaultSocket() -> String {
        applyBundleHome()
        if let home = ProcessInfo.processInfo.environment["GUILD_HOME"], !home.isEmpty {
            return home + "/daemon/daemon.sock"
        }
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        return home + "/.guild/daemon/daemon.sock"
    }

    public func call(_ method: String, _ httpPath: String, _ body: Any?) async throws -> Data {
        let payload = try body.map { try JSONSerialization.data(withJSONObject: $0) } ?? Data()
        let socket = socketPath
        return try await Task.detached {
            try DaemonClient(socketPath: socket).callBlocking(method, httpPath, payload)
        }.value
    }

    public func events() -> AsyncStream<Data> {
        let path = socketPath
        return AsyncStream { continuation in
            let thread = Thread {
                while true {
                    do {
                        try DaemonClient(socketPath: path).readEvents { data in
                            continuation.yield(data)
                        }
                    } catch {}
                    continuation.yield(disconnectedEvent)
                    Thread.sleep(forTimeInterval: 1)
                }
            }
            thread.start()
        }
    }

    func callBlocking(_ method: String, _ path: String, _ payload: Data) throws -> Data {
        let fd = try connect()
        defer { _ = Darwin.close(fd) }
        // HTTP/1.0 keeps Go from chunking the body; it ends at EOF instead.
        var req = "\(method) \(path) HTTP/1.0\r\nHost: guild\r\nConnection: close\r\n"
        if !payload.isEmpty {
            req += "Content-Type: application/json\r\nContent-Length: \(payload.count)\r\n"
        }
        req += "\r\n"
        var bytes = Data(req.utf8)
        bytes.append(payload)
        try writeAll(fd, bytes)
        let raw = try readAll(fd)
        let (code, bodyData) = splitHTTP(raw)
        if code >= 300 || code == 0 {
            let msg = (try? JSONSerialization.jsonObject(with: bodyData) as? [String: Any])?["error"] as? String ?? ""
            throw DaemonError.http(code, msg, Data(bodyData))
        }
        return bodyData
    }

    func readEvents(_ onEvent: (Data) -> Void) throws {
        let fd = try connect()
        defer { _ = Darwin.close(fd) }
        let req = "GET /v1/events HTTP/1.0\r\nHost: guild\r\nAccept: text/event-stream\r\n\r\n"
        try writeAll(fd, Data(req.utf8))
        var buf = Data()
        var tmp = [UInt8](repeating: 0, count: 8192)
        while true {
            let n = Darwin.read(fd, &tmp, tmp.count)
            if n <= 0 { return }
            buf.append(tmp, count: n)
            while let nl = buf.firstIndex(of: 10) {
                let line = String(data: buf[..<nl], encoding: .utf8) ?? ""
                buf.removeSubrange(...nl)
                guard line.hasPrefix("data: "), let data = String(line.dropFirst(6)).data(using: .utf8) else { continue }
                onEvent(data)
            }
        }
    }

    public func connect() throws -> Int32 {
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        if fd < 0 { throw DaemonError.connect("socket") }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let path = socketPath
        let max = MemoryLayout.size(ofValue: addr.sun_path)
        let ok = path.withCString { cstr -> Bool in
            withUnsafeMutablePointer(to: &addr.sun_path) { ptr -> Bool in
                let dst = UnsafeMutableRawPointer(ptr).assumingMemoryBound(to: CChar.self)
                guard strlen(cstr) < max else { return false }
                strncpy(dst, cstr, max)
                return true
            }
        }
        if !ok {
            _ = Darwin.close(fd)
            throw DaemonError.connect("socket path too long")
        }
        let len = socklen_t(MemoryLayout<sockaddr_un>.size)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.connect(fd, $0, len) }
        }
        if rc != 0 {
            _ = Darwin.close(fd)
            throw DaemonError.connect("daemon is not running")
        }
        return fd
    }
}

public func writeAll(_ fd: Int32, _ data: Data) throws {
    try data.withUnsafeBytes { buf in
        var sent = 0
        let base = buf.bindMemory(to: UInt8.self).baseAddress!
        while sent < data.count {
            let n = Darwin.write(fd, base.advanced(by: sent), data.count - sent)
            if n <= 0 { throw DaemonError.connect("write") }
            sent += n
        }
    }
}

func readAll(_ fd: Int32) throws -> Data {
    var out = Data()
    var buf = [UInt8](repeating: 0, count: 8192)
    while true {
        let n = Darwin.read(fd, &buf, buf.count)
        if n == 0 { break }
        if n < 0 { throw DaemonError.connect("read") }
        out.append(buf, count: n)
    }
    return out
}

func splitHTTP(_ raw: Data) -> (Int, Data) {
    guard let range = raw.range(of: Data("\r\n\r\n".utf8)) else { return (0, raw) }
    let head = String(data: raw[..<range.lowerBound], encoding: .utf8) ?? ""
    let code = Int(head.split(separator: " ").dropFirst().first ?? "0") ?? 0
    let body = Data(raw[range.upperBound...])
    if head.lowercased().contains("transfer-encoding: chunked") { return (code, dechunk(body)) }
    return (code, body)
}

func dechunk(_ data: Data) -> Data {
    var out = Data()
    var rest = data[...]
    let crlf = Data("\r\n".utf8)
    while let line = rest.range(of: crlf) {
        let sizeText = String(data: rest[..<line.lowerBound], encoding: .ascii) ?? ""
        guard let size = Int(sizeText.split(separator: ";").first ?? "", radix: 16), size > 0 else { break }
        let start = line.upperBound
        guard rest.distance(from: start, to: rest.endIndex) >= size else { break }
        let end = rest.index(start, offsetBy: size)
        out.append(rest[start..<end])
        rest = rest[min(rest.index(end, offsetBy: 2, limitedBy: rest.endIndex) ?? rest.endIndex, rest.endIndex)...]
    }
    return out
}
#endif
