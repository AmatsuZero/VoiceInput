import Foundation

/// Streams Int16 mono PCM into a standard WAV file on disk.
/// If any disk operation fails (read-only directory, disk full, permission denied),
/// switches cleanly into memory-fallback mode without throwing or blocking recording.
public final class WAVSpillWriter: @unchecked Sendable {
    public let fileURL: URL
    public let sampleRateHz: Int32

    private let lock = NSLock()
    private var fileHandle: FileHandle?
    private var dataBytesWritten: UInt32 = 0
    private var _didFallbackToMemory = false
    private var _lastErrorDescription: String?
    private var isClosed = false

    public init(fileURL: URL, sampleRateHz: Int32 = VoiceInputCoreInfo.sampleRateHz) {
        self.fileURL = fileURL
        self.sampleRateHz = sampleRateHz
        openAndWriteHeader()
    }

    deinit {
        _ = finalize()
    }

    public var didFallbackToMemory: Bool {
        lock.lock()
        defer { lock.unlock() }
        return _didFallbackToMemory
    }

    public var lastErrorDescription: String? {
        lock.lock()
        defer { lock.unlock() }
        return _lastErrorDescription
    }

    /// Appends PCM samples. Returns false when operating in memory-fallback mode.
    @discardableResult
    public func append(_ samples: [Int16]) -> Bool {
        lock.lock()
        defer { lock.unlock() }

        guard !_didFallbackToMemory, !isClosed, let handle = fileHandle else {
            return false
        }
        guard !samples.isEmpty else { return true }

        let data = samples.withUnsafeBufferPointer { buffer in
            Data(buffer: buffer)
        }

        do {
            try handle.write(contentsOf: data)
            dataBytesWritten &+= UInt32(data.count)
            return true
        } catch {
            markFallbackLocked(error)
            return false
        }
    }

    /// Patches the RIFF/data size fields in the WAV header and closes the file.
    /// Returns the valid WAV URL if disk writing succeeded, or nil if fallback occurred.
    @discardableResult
    public func finalize() -> URL? {
        lock.lock()
        defer { lock.unlock() }

        guard !isClosed else {
            return _didFallbackToMemory ? nil : fileURL
        }
        isClosed = true

        guard !_didFallbackToMemory, let handle = fileHandle else {
            return nil
        }

        do {
            let header = Self.makeWAVHeader(dataByteCount: dataBytesWritten, sampleRateHz: sampleRateHz)
            try handle.seek(toOffset: 0)
            try handle.write(contentsOf: header)
            try handle.close()
            fileHandle = nil
            return fileURL
        } catch {
            markFallbackLocked(error)
            return nil
        }
    }

    private func openAndWriteHeader() {
        lock.lock()
        defer { lock.unlock() }

        let fm = FileManager.default
        do {
            try fm.createDirectory(at: fileURL.deletingLastPathComponent(), withIntermediateDirectories: true)
            let header = Self.makeWAVHeader(dataByteCount: 0, sampleRateHz: sampleRateHz)
            try header.write(to: fileURL, options: .atomic)
            let handle = try FileHandle(forWritingTo: fileURL)
            try handle.seekToEnd()
            self.fileHandle = handle
        } catch {
            markFallbackLocked(error)
        }
    }

    private func markFallbackLocked(_ error: Error) {
        _didFallbackToMemory = true
        _lastErrorDescription = error.localizedDescription
        if let handle = fileHandle {
            try? handle.close()
            fileHandle = nil
        }
    }

    public static func makeWAVHeader(dataByteCount: UInt32, sampleRateHz: Int32) -> Data {
        var header = Data(capacity: 44)
        let channels: UInt16 = 1
        let bitsPerSample: UInt16 = 16
        let byteRate = UInt32(sampleRateHz) * UInt32(channels) * UInt32(bitsPerSample / 8)
        let blockAlign = channels * (bitsPerSample / 8)
        let riffChunkSize: UInt32 = 36 &+ dataByteCount

        func appendLE<T: FixedWidthInteger>(_ value: T) {
            var le = value.littleEndian
            withUnsafeBytes(of: &le) { header.append(contentsOf: $0) }
        }

        header.append(contentsOf: "RIFF".utf8)
        appendLE(riffChunkSize)
        header.append(contentsOf: "WAVE".utf8)
        header.append(contentsOf: "fmt ".utf8)
        appendLE(UInt32(16)) // PCM fmt chunk size
        appendLE(UInt16(1))  // PCM format
        appendLE(channels)
        appendLE(UInt32(sampleRateHz))
        appendLE(byteRate)
        appendLE(blockAlign)
        appendLE(bitsPerSample)
        header.append(contentsOf: "data".utf8)
        appendLE(dataByteCount)
        return header
    }

    /// Utility to read back Int16 mono PCM from a standard 16-bit WAV file (for recovery & MCP file transcription).
    public static func readPCM16(from url: URL) throws -> [Int16] {
        let data = try Data(contentsOf: url)
        guard data.count >= 44 else { return [] }
        let pcmData = data.subdata(in: 44..<data.count)
        let count = pcmData.count / MemoryLayout<Int16>.size
        return pcmData.withUnsafeBytes { raw in
            let typed = raw.bindMemory(to: Int16.self)
            return Array(typed.prefix(count))
        }
    }
}
