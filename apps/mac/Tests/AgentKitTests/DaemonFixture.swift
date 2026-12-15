import Foundation
import XCTest
@testable import AgentKit

/// Builds the Go CLI once and runs a real daemon against a short temp AIMESSAGE_HOME.
/// Unix socket paths top out near 104 bytes, so the home lives directly under /tmp.
final class DaemonFixture: @unchecked Sendable {
    static let shared: Result<DaemonFixture, FixtureError> = {
        do { return .success(try DaemonFixture()) } catch let e as FixtureError { return .failure(e) } catch {
            return .failure(.failed("\(error)"))
        }
    }()

    enum FixtureError: Error { case skip(String), failed(String) }

    let home: String
    let work: String
    let client: DaemonClient
    private let process: Process

    static func repoRoot() -> URL {
        // .../apps/mac/Tests/AgentKitTests/DaemonFixture.swift
        URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    }

    static func findGo() -> String? {
        var dirs = (ProcessInfo.processInfo.environment["PATH"] ?? "").split(separator: ":").map(String.init)
        dirs += ["/opt/homebrew/bin", "/usr/local/go/bin", "/usr/local/bin"]
        return dirs.map { $0 + "/go" }.first { FileManager.default.isExecutableFile(atPath: $0) }
    }

    private static func run(_ exe: String, _ args: [String], cwd: URL? = nil, env: [String: String]? = nil) throws -> (Int32, String) {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: exe)
        p.arguments = args
        p.currentDirectoryURL = cwd
        if let env { p.environment = env }
        let pipe = Pipe()
        p.standardOutput = pipe
        p.standardError = pipe
        try p.run()
        let data = pipe.fileHandleForReading.readDataToEndOfFile()
        p.waitUntilExit()
        return (p.terminationStatus, String(data: data, encoding: .utf8) ?? "")
    }

    init() throws {
        let fm = FileManager.default
        var tmp = [CChar](repeating: 0, count: 64)
        let template = "/tmp/ac-XXXXXX"
        _ = template.withCString { strcpy(&tmp, $0) }
        guard mkdtemp(&tmp) != nil else { throw FixtureError.failed("mkdtemp failed") }
        let dir = String(decoding: tmp.prefix { $0 != 0 }.map { UInt8(bitPattern: $0) }, as: UTF8.self)
        home = dir + "/h"
        work = dir + "/w"
        try fm.createDirectory(atPath: home, withIntermediateDirectories: true)
        try fm.createDirectory(atPath: work, withIntermediateDirectories: true)
        let bin = dir + "/bin"
        try fm.createDirectory(atPath: bin, withIntermediateDirectories: true)

        var cli = ProcessInfo.processInfo.environment["AIMESSAGE_TEST_CLI"] ?? ""
        if cli.isEmpty {
            guard let go = Self.findGo() else { throw FixtureError.skip("go is not installed") }
            cli = bin + "/aimessage-cli"
            let (code, out) = try Self.run(go, ["build", "-o", cli, "./cmd/aimessage"], cwd: Self.repoRoot())
            guard code == 0 else { throw FixtureError.failed("go build failed:\n\(out)") }
        }

        // A stand-in claude: identifies itself, reports signed in, and idles when launched.
        let claude = bin + "/claude"
        let script = """
        #!/bin/sh
        case "$1" in
        --version) echo claude 9.9.9;;
        --help) echo "claude --model opus";;
        auth) echo '{"loggedIn":true}';;
        *) echo ready; sleep 60;;
        esac
        """
        try script.write(toFile: claude, atomically: true, encoding: .utf8)
        try fm.setAttributes([.posixPermissions: 0o755], ofItemAtPath: claude)

        var env = ProcessInfo.processInfo.environment
        env["AIMESSAGE_HOME"] = home
        // Keep the daemon away from the real ~/.claude, ~/.claude.json and ~/.grok.
        let fakeHome = dir + "/home"
        try fm.createDirectory(atPath: fakeHome, withIntermediateDirectories: true)
        env["HOME"] = fakeHome
        env["AIMESSAGE_EMBEDDER"] = "hash"
        env["AIMESSAGE_CLAUDE_BIN"] = claude
        env["PATH"] = bin + ":/usr/bin:/bin:/usr/sbin:/sbin"
        let p = Process()
        p.executableURL = URL(fileURLWithPath: cli)
        p.arguments = ["daemon"]
        p.environment = env
        p.currentDirectoryURL = URL(fileURLWithPath: work)
        p.standardOutput = FileHandle.nullDevice
        p.standardError = FileHandle.nullDevice
        try p.run()
        process = p
        client = DaemonClient(socketPath: home + "/daemon/daemon.sock")
        var healthy = false
        for _ in 0..<100 {
            if (try? client.callBlocking("GET", "/v1/health", Data())) != nil { healthy = true; break }
            Thread.sleep(forTimeInterval: 0.1)
        }
        guard healthy else {
            p.terminate()
            throw FixtureError.failed("the daemon did not become healthy (socket \(client.socketPath))")
        }
        atexit { DaemonFixture.cleanup() }
        Self.cleanupPaths = (dir, p)
    }

    nonisolated(unsafe) static var cleanupPaths: (String, Process)?
    static func cleanup() {
        guard let (dir, p) = cleanupPaths else { return }
        if p.isRunning { p.terminate(); p.waitUntilExit() }
        try? FileManager.default.removeItem(atPath: dir)
        cleanupPaths = nil
    }

    /// The fixture, or an XCTSkip when go is missing.
    static func get() throws -> DaemonFixture {
        switch shared {
        case .success(let f): return f
        case .failure(.skip(let why)): throw XCTSkip(why)
        case .failure(.failed(let why)): throw NSError(domain: "DaemonFixture", code: 1, userInfo: [NSLocalizedDescriptionKey: why])
        }
    }

    // MARK: Conveniences

    func json(_ method: String, _ path: String, _ body: Any? = nil) async throws -> JSON {
        try await client.json(method, path, body) as? JSON ?? [:]
    }

    /// Runs `git` in a directory; used to make a throwaway repo.
    func git(_ args: [String], in dir: String) throws {
        let (code, out) = try Self.run("/usr/bin/git", args, cwd: URL(fileURLWithPath: dir), env: [
            "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t",
            "PATH": "/usr/bin:/bin", "HOME": work,
        ])
        if code != 0 { throw FixtureError.failed("git \(args.joined(separator: " ")): \(out)") }
    }
}
