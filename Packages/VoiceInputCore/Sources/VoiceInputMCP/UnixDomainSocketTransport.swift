import Darwin
import Foundation

public enum MCPTransportError: Error, LocalizedError {
    case socketPathTooLong
    case socketCreationFailed(Int32)
    case bindFailed(Int32)
    case listenFailed(Int32)
    case connectFailed(Int32)
    case disconnected

    public var errorDescription: String? {
        switch self {
        case .socketPathTooLong: return "Unix socket path exceeds sun_path capacity"
        case .socketCreationFailed(let e): return "socket() failed (errno \(e))"
        case .bindFailed(let e): return "bind() failed (errno \(e))"
        case .listenFailed(let e): return "listen() failed (errno \(e))"
        case .connectFailed(let e): return "connect() failed (errno \(e))"
        case .disconnected: return "Unix socket disconnected"
        }
    }
}

public enum LocalMCPSocketDefaults {
    public static func defaultSocketURL() -> URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support/VoiceInput/mcp.sock")
    }
}

/// Local-only `0600` Unix Domain Socket server forwarding newline-delimited JSON-RPC 2.0
/// requests into `MCPProtocolRouter`.
public final class LocalMCPUnixServer: @unchecked Sendable {
    public let socketURL: URL
    private let router: MCPProtocolRouter
    private let queue = DispatchQueue(label: "com.daubert.voiceinput.mcp.server", qos: .userInitiated)
    private var serverFD: Int32 = -1
    private var acceptSource: DispatchSourceRead?
    private let lock = NSLock()

    public init(socketURL: URL = LocalMCPSocketDefaults.defaultSocketURL(), router: MCPProtocolRouter) {
        self.socketURL = socketURL
        self.router = router
    }

    deinit {
        stop()
    }

    public func start() throws {
        lock.lock()
        defer { lock.unlock() }
        guard serverFD == -1 else { return }

        let parentDir = socketURL.deletingLastPathComponent()
        try FileManager.default.createDirectory(at: parentDir, withIntermediateDirectories: true)
        unlink(socketURL.path)

        let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw MCPTransportError.socketCreationFailed(errno) }

        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let pathBytes = Array(socketURL.path.utf8)
        let maxLen = MemoryLayout.size(ofValue: addr.sun_path) - 1
        guard pathBytes.count <= maxLen else {
            Darwin.close(fd)
            throw MCPTransportError.socketPathTooLong
        }
        withUnsafeMutablePointer(to: &addr.sun_path) { ptr in
            ptr.withMemoryRebound(to: UInt8.self, capacity: maxLen + 1) { dst in
                for i in 0..<pathBytes.count { dst[i] = pathBytes[i] }
                dst[pathBytes.count] = 0
            }
        }

        let bindRes = withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sockPtr in
                Darwin.bind(fd, sockPtr, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard bindRes == 0 else {
            let err = errno
            Darwin.close(fd)
            throw MCPTransportError.bindFailed(err)
        }

        // Enforce strict owner-only 0600 socket permissions
        _ = Darwin.chmod(socketURL.path, 0o600)

        guard Darwin.listen(fd, 16) == 0 else {
            let err = errno
            Darwin.close(fd)
            unlink(socketURL.path)
            throw MCPTransportError.listenFailed(err)
        }

        self.serverFD = fd

        let source = DispatchSource.makeReadSource(fileDescriptor: fd, queue: queue)
        source.setEventHandler { [weak self] in
            self?.acceptNextClient()
        }
        source.setCancelHandler { [fd, path = socketURL.path] in
            Darwin.close(fd)
            unlink(path)
        }
        self.acceptSource = source
        source.resume()
    }

    public func stop() {
        lock.lock()
        let src = acceptSource
        acceptSource = nil
        serverFD = -1
        lock.unlock()
        src?.cancel()
    }

    private func acceptNextClient() {
        lock.lock()
        let fd = serverFD
        lock.unlock()
        guard fd >= 0 else { return }

        let clientFD = Darwin.accept(fd, nil, nil)
        guard clientFD >= 0 else { return }

        let router = self.router
        Task.detached(priority: .userInitiated) {
            await Self.serveClient(fd: clientFD, router: router)
        }
    }

    private static func serveClient(fd: Int32, router: MCPProtocolRouter) async {
        defer { Darwin.close(fd) }
        var buffer = Data()
        var chunk = [UInt8](repeating: 0, count: 4096)

        while true {
            let n = Darwin.read(fd, &chunk, chunk.count)
            if n <= 0 { break }
            buffer.append(contentsOf: chunk[0..<n])

            while let newlineRange = buffer.firstRange(of: Data([0x0A])) {
                let lineData = buffer.subdata(in: 0..<newlineRange.lowerBound)
                buffer.removeSubrange(0..<newlineRange.upperBound)
                guard let line = String(data: lineData, encoding: .utf8) else { continue }
                if let responseLine = await router.handleLine(line) {
                    var out = Data(responseLine.utf8)
                    out.append(0x0A)
                    _ = writeAll(fd: fd, data: out)
                }
            }
        }
    }

    private static func writeAll(fd: Int32, data: Data) -> Bool {
        data.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return true }
            var offset = 0
            while offset < data.count {
                let written = Darwin.write(fd, base.advanced(by: offset), data.count - offset)
                if written <= 0 { return false }
                offset += written
            }
            return true
        }
    }
}

/// Lightweight synchronous Unix Domain Socket client used by `voiceinput-mcp` stdio bridge and contract tests.
public final class LocalMCPUnixClient {
    private var fd: Int32 = -1
    private var readBuffer = Data()

    public init() {}

    deinit {
        close()
    }

    public func connect(socketURL: URL = LocalMCPSocketDefaults.defaultSocketURL()) throws {
        let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw MCPTransportError.socketCreationFailed(errno) }

        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let pathBytes = Array(socketURL.path.utf8)
        let maxLen = MemoryLayout.size(ofValue: addr.sun_path) - 1
        guard pathBytes.count <= maxLen else {
            Darwin.close(fd)
            throw MCPTransportError.socketPathTooLong
        }
        withUnsafeMutablePointer(to: &addr.sun_path) { ptr in
            ptr.withMemoryRebound(to: UInt8.self, capacity: maxLen + 1) { dst in
                for i in 0..<pathBytes.count { dst[i] = pathBytes[i] }
                dst[pathBytes.count] = 0
            }
        }

        let res = withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sockPtr in
                Darwin.connect(fd, sockPtr, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard res == 0 else {
            let err = errno
            Darwin.close(fd)
            throw MCPTransportError.connectFailed(err)
        }
        self.fd = fd
    }

    public func sendLineAndReceive(_ line: String) throws -> String {
        guard fd >= 0 else { throw MCPTransportError.disconnected }
        var out = Data(line.utf8)
        out.append(0x0A)
        let ok = out.withUnsafeBytes { raw -> Bool in
            guard let base = raw.baseAddress else { return true }
            var offset = 0
            while offset < out.count {
                let w = Darwin.write(fd, base.advanced(by: offset), out.count - offset)
                if w <= 0 { return false }
                offset += w
            }
            return true
        }
        guard ok else { throw MCPTransportError.disconnected }

        var chunk = [UInt8](repeating: 0, count: 4096)
        while true {
            if let nl = readBuffer.firstRange(of: Data([0x0A])) {
                let lineData = readBuffer.subdata(in: 0..<nl.lowerBound)
                readBuffer.removeSubrange(0..<nl.upperBound)
                return String(data: lineData, encoding: .utf8) ?? ""
            }
            let n = Darwin.read(fd, &chunk, chunk.count)
            if n <= 0 { throw MCPTransportError.disconnected }
            readBuffer.append(contentsOf: chunk[0..<n])
        }
    }

    public func sendNotificationLine(_ line: String) throws {
        guard fd >= 0 else { throw MCPTransportError.disconnected }
        var out = Data(line.utf8)
        out.append(0x0A)
        out.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return }
            _ = Darwin.write(fd, base, out.count)
        }
    }

    public func close() {
        if fd >= 0 {
            Darwin.close(fd)
            fd = -1
        }
    }
}
