import Foundation
import Network

/// Observes the shared daemon over its private control socket. Stopping observation leaves it running.
@MainActor
final class BridgeDaemonManager {
    struct Status: Decodable, Equatable, Sendable {
        let ok: Bool
        let pid: Int32
        let appControlAvailable: Bool
        let connectedBrowsers: Int
        let voiceAvailable: Bool
        let activeTask: Bool
    }

    enum ConnectionState: Equatable, Sendable {
        case disconnected
        case browserOnly(pid: Int32)
        case connected(Status)
    }

    private struct Health: Decodable {
        let ok: Bool
        let pid: Int32
    }

    private struct Lifecycle: Decodable {
        struct Breaker: Decodable {
            let state: String?
        }

        let desiredState: String?
        let circuitBreaker: Breaker?
    }

    private struct Reply<Result: Decodable>: Decodable {
        struct Failure: Decodable {
            let code: Int
        }

        let jsonrpc: String
        let id: Int?
        let result: Result?
        let error: Failure?
        let method: String?
        let params: Result?
    }

    private enum ControlError: Error {
        case invalidReply
        case disconnected
        case frameTooLarge
    }

    private let helperURL: URL
    private let bridgeDirectory: URL
    private let daemonArguments: [String]
    private var observation: Task<Void, Never>?
    private(set) var connectionState: ConnectionState = .disconnected

    init(bundle: Bundle = .main) {
        let home = ProcessInfo.processInfo.environment["HOME"].map {
            URL(fileURLWithPath: $0, isDirectory: true)
        } ?? FileManager.default.homeDirectoryForCurrentUser
        self.helperURL = bundle.bundleURL.appending(path: "Contents/Helpers/voiceinput-bridge")
        self.bridgeDirectory = home.appending(path: "Library/Application Support/VoiceInput/bridge")
        self.daemonArguments = []
    }

    init(helperURL: URL, bridgeDirectory: URL) {
        self.helperURL = helperURL
        self.bridgeDirectory = bridgeDirectory
        self.daemonArguments = ["--bridge-dir", bridgeDirectory.path]
    }

    func start() {
        guard observation == nil else { return }
        let helperURL = helperURL
        let bridgeDirectory = bridgeDirectory
        let daemonArguments = daemonArguments
        observation = Task.detached { [weak self] in
            await Self.observe(helperURL: helperURL, bridgeDirectory: bridgeDirectory, arguments: daemonArguments) { state in
                guard !Task.isCancelled else { return }
                self?.connectionState = state
            }
        }
    }

    func stop() {
        observation?.cancel()
        observation = nil
        connectionState = .disconnected
    }

    private nonisolated static func observe(
        helperURL: URL,
        bridgeDirectory: URL,
        arguments: [String],
        publish: @MainActor @Sendable (ConnectionState) -> Void
    ) async {
        let socket = bridgeDirectory.appending(path: "daemon.sock").path
        let lifecycle = bridgeDirectory.appending(path: "lifecycle.json")
        var spawned: Process?
        while !Task.isCancelled {
            let health = try? await probe(socket)
            guard !Task.isCancelled else { break }

            if let health, health.ok {
                do {
                    if try await subscribe(socket, publish: publish) {
                        // Legacy daemons provide browser service on the same socket.
                        await publish(.browserOnly(pid: health.pid))
                        try await Task.sleep(for: .seconds(2))
                        continue
                    }
                } catch {
                    // EOF, timeout or an invalid reply triggers a fresh health probe.
                }
            } else if spawned?.isRunning != true, canStart(lifecycle),
                      FileManager.default.isExecutableFile(atPath: helperURL.path) {
                let process = Process()
                process.executableURL = helperURL
                process.arguments = ["daemon"] + arguments
                process.standardInput = FileHandle.nullDevice
                process.standardOutput = FileHandle.nullDevice
                process.standardError = FileHandle.nullDevice
                if (try? process.run()) != nil {
                    spawned = process
                }
            }

            await publish(.disconnected)
            // Back off between attempts. The helper's singleton and lifecycle store arbitrate startup.
            try? await Task.sleep(for: .seconds(2))
        }
    }

    private nonisolated static func canStart(_ file: URL) -> Bool {
        do {
            let data = try Data(contentsOf: file)
            let state = try JSONDecoder().decode(Lifecycle.self, from: data)
            return (state.desiredState ?? "running") == "running" && state.circuitBreaker?.state != "open"
        } catch let error as CocoaError where error.code == .fileReadNoSuchFile {
            return true
        } catch {
            return false
        }
    }

    private nonisolated static func probe(_ path: String) async throws -> Health? {
        let socket = ControlSocket(path: path)
        defer { socket.connection.cancel() }
        let reply: Reply<Health> = try await socket.request("bridge.health")
        return reply.result
    }

    /// Returns true for the legacy unknown-method response. A supported stream stays open until EOF.
    private nonisolated static func subscribe(
        _ path: String,
        publish: @MainActor @Sendable (ConnectionState) -> Void
    ) async throws -> Bool {
        let socket = ControlSocket(path: path)
        defer { socket.connection.cancel() }
        let first: Reply<Status> = try await socket.request("bridge.subscribe_status")
        if first.error?.code == -32601 { return true }
        guard let status = first.result, status.ok else { throw ControlError.invalidReply }
        await publish(.connected(status))
        while !Task.isCancelled {
            let update: Reply<Status> = try await socket.readFrame()
            guard update.jsonrpc == "2.0", update.id == nil,
                  update.method == "bridge.status_changed", let status = update.params, status.ok
            else { throw ControlError.invalidReply }
            await publish(.connected(status))
        }
        return false
    }

    /// One reader owns this connection and its partial NDJSON frame buffer.
    private final class ControlSocket {
        let connection: NWConnection
        private var buffer = Data()

        init(path: String) {
            let connection = NWConnection(to: .unix(path: path), using: .tcp)
            self.connection = connection
            connection.start(queue: .global(qos: .utility))
        }

        func request<Result: Decodable>(_ method: String) async throws -> Reply<Result> {
            let connection = connection
            let timeout = Task {
                try await Task.sleep(for: .seconds(2))
                connection.cancel()
            }
            defer { timeout.cancel() }
            return try await withTaskCancellationHandler {
                let request = Data("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"\(method)\"}\n".utf8)
                try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, any Error>) in
                    connection.send(content: request, completion: .contentProcessed { error in
                        if let error {
                            continuation.resume(throwing: error)
                        } else {
                            continuation.resume()
                        }
                    })
                }
                let reply: Reply<Result> = try await readFrame()
                guard reply.jsonrpc == "2.0", reply.id == 1 else { throw ControlError.invalidReply }
                return reply
            } onCancel: {
                connection.cancel()
            }
        }

        func readFrame<Result: Decodable>() async throws -> Reply<Result> {
            while true {
                if let newline = buffer.firstIndex(of: 0x0A) {
                    let line = buffer.prefix(upTo: newline)
                    buffer.removeSubrange(...newline)
                    return try JSONDecoder().decode(Reply<Result>.self, from: line)
                }
                guard buffer.count < 64 * 1024 else { throw ControlError.frameTooLarge }
                let connection = connection
                let chunk: Data = try await withTaskCancellationHandler {
                    try await withCheckedThrowingContinuation { continuation in
                        connection.receive(minimumIncompleteLength: 1, maximumLength: 4096) { data, _, _, error in
                            if let data, !data.isEmpty {
                                continuation.resume(returning: data)
                            } else {
                                continuation.resume(throwing: error ?? ControlError.disconnected)
                            }
                        }
                    }
                } onCancel: {
                    connection.cancel()
                }
                buffer.append(chunk)
            }
        }
    }
}
