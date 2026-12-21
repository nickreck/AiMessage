import Foundation
import Synchronization
import XCTest

/// A fake server for URLSession, with no network. Each test registers its own host name, so
/// tests running at the same time never see each other's requests; unregister() in a teardown
/// block removes it.
final class HTTPStub: Sendable {
    /// What the fake server answers a request with.
    enum Reply: Sendable {
        /// A status and a body, sent in the given chunks.
        case http(Int, [Data])
        /// A network failure before any answer, like a host that is not there.
        case failure(URLError.Code)
        /// No answer at all, until the request is cancelled.
        case hang
        /// A 302 to another address.
        case redirect(URL)
        /// A status and the given chunks, then a failure that is not a URLError.
        case httpThenFail(Int, [Data], NSError)

        static func json(_ status: Int, _ text: String) -> Reply { .http(status, [Data(text.utf8)]) }
    }

    let host: String
    private let replies: Mutex<[String: [Reply]]>
    private let seen = Mutex<[URLRequest]>([])

    /// replies maps "METHOD /path" to the answers to give, in turn; the last one repeats.
    init(_ replies: [String: [Reply]], host: String = "stub-\(UUID().uuidString.lowercased()).test") {
        self.host = host
        self.replies = Mutex(replies)
        Self.registry.withLock { $0[host] = self }
    }

    /// Registers the stub and removes it when the test ends.
    static func make(_ test: XCTestCase, _ replies: [String: [Reply]], host: String? = nil) -> HTTPStub {
        let stub = host.map { HTTPStub(replies, host: $0) } ?? HTTPStub(replies)
        test.addTeardownBlock { stub.unregister() }
        return stub
    }

    func unregister() { _ = Self.registry.withLock { $0.removeValue(forKey: host) } }

    /// The requests the stub received, in order.
    var requests: [URLRequest] { seen.withLock { $0 } }

    /// Waits, polling, until the stub has received count requests; fails the test after 15s.
    func waitForRequests(_ count: Int, file: StaticString = #filePath, line: UInt = #line) async throws {
        let deadline = ContinuousClock.now + .seconds(15)
        while requests.count < count {
            guard ContinuousClock.now < deadline else {
                return XCTFail("the stub got \(requests.count) of \(count) requests", file: file, line: line)
            }
            try await Task.sleep(for: .milliseconds(5))
        }
    }

    /// A configuration whose sessions reach only registered stubs.
    static func configuration() -> URLSessionConfiguration {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [HTTPStubProtocol.self]
        return config
    }

    fileprivate static let registry = Mutex<[String: HTTPStub]>([:])

    fileprivate func reply(to request: URLRequest) -> Reply {
        seen.withLock { $0.append(request) }
        let key = "\(request.httpMethod ?? "GET") \(request.url?.path ?? "")"
        return replies.withLock { all in
            guard var queue = all[key], !queue.isEmpty else { return .json(404, #"{"error":"no stub"}"#) }
            let next = queue.count > 1 ? queue.removeFirst() : queue[0]
            all[key] = queue
            return next
        }
    }
}

/// The waits a client under test asked for (between reconnects or polls); none really waits.
final class RecordedWaits: Sendable {
    private let list = Mutex<[Duration]>([])
    var all: [Duration] { list.withLock { $0 } }
    func record(_ wait: Duration) { list.withLock { $0.append(wait) } }
}

/// The body URLSession sent, which a URLProtocol sees only as a stream.
func requestBody(_ request: URLRequest) -> Data {
    if let data = request.httpBody { return data }
    guard let stream = request.httpBodyStream else { return Data() }
    stream.open()
    defer { stream.close() }
    var out = Data()
    var buf = [UInt8](repeating: 0, count: 4096)
    while case let n = stream.read(&buf, maxLength: buf.count), n > 0 { out.append(buf, count: n) }
    return out
}

final class HTTPStubProtocol: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool {
        guard let host = request.url?.host else { return false }
        return HTTPStub.registry.withLock { $0[host] != nil }
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url, let stub = HTTPStub.registry.withLock({ $0[url.host ?? ""] }) else {
            client?.urlProtocol(self, didFailWithError: URLError(.cannotFindHost))
            return
        }
        switch stub.reply(to: request) {
        case .failure(let code):
            client?.urlProtocol(self, didFailWithError: URLError(code))
        case .hang:
            break
        case .httpThenFail(let status, let chunks, let error):
            let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: nil)!
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            for chunk in chunks { client?.urlProtocol(self, didLoad: chunk) }
            client?.urlProtocol(self, didFailWithError: error)
        case .redirect(let target):
            let response = HTTPURLResponse(url: url, statusCode: 302, httpVersion: "HTTP/1.1",
                                           headerFields: ["Location": target.absoluteString])!
            var next = request
            next.url = target
            client?.urlProtocol(self, wasRedirectedTo: next, redirectResponse: response)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocolDidFinishLoading(self)
        case .http(let status, let chunks):
            let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1",
                                           headerFields: ["Content-Type": "application/json"])!
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            for chunk in chunks { client?.urlProtocol(self, didLoad: chunk) }
            client?.urlProtocolDidFinishLoading(self)
        }
    }

    override func stopLoading() {}
}
