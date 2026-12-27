import Foundation

public enum LogLevel: String, Codable, Sendable {
    case debug
    case info
    case warning
    case error
}

public enum LogCategory: String, Codable, Sendable {
    case audio
    case state
    case asr
    case polish
    case memory
    case hotkey
    case insert
    case interruption
    case storage
    case mcp
    case permissions
}

public struct LogEntry: Codable, Sendable, Equatable {
    public let timestamp: String
    public let level: LogLevel
    public let category: LogCategory
    public let sessionId: String?
    public let message: String
    public let metadata: [String: String]

    public init(
        timestamp: String,
        level: LogLevel,
        category: LogCategory,
        sessionId: String?,
        message: String,
        metadata: [String: String]
    ) {
        self.timestamp = timestamp
        self.level = level
        self.category = category
        self.sessionId = sessionId
        self.message = message
        self.metadata = metadata
    }
}

public protocol DiagnosticsSink: Sendable {
    func write(entry: LogEntry)
}

/// Strictly redacts any sensitive user speech/text/clipboard metadata by default.
public enum PrivacyRedactor {
    private static let sensitiveKeySubstrings: [String] = [
        "rawtext", "finaltext", "polishedtext", "transcript", "clipboard",
        "text", "content", "speech", "prompt", "term", "alias", "body", "utterance"
    ]

    public static func sanitize(
        metadata: [String: String],
        allowDevPlaintext: Bool
    ) -> [String: String] {
        guard !allowDevPlaintext else { return metadata }
        var out: [String: String] = [:]
        out.reserveCapacity(metadata.count)
        for (key, value) in metadata {
            let lower = key.lowercased()
            if sensitiveKeySubstrings.contains(where: { lower.contains($0) }) {
                out[key] = "<redacted:len=\(value.count)>"
            } else {
                out[key] = value
            }
        }
        return out
    }

    /// Redacts accidental inline sensitive `key=value` fragments inside log messages.
    public static func sanitizeMessage(_ message: String, allowDevPlaintext: Bool) -> String {
        guard !allowDevPlaintext else { return message }
        let pattern = "(?i)\\b(raw_?text|final_?text|polished_?text|transcript|clipboard|text|prompt|utterance)\\s*[:=]\\s*[^,;\\n]+"
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return message }
        let range = NSRange(message.startIndex..., in: message)
        return regex.stringByReplacingMatches(in: message, range: range, withTemplate: "$1=<redacted>")
    }
}

/// Thread-safe privacy-first logger with rolling daily JSONL files (5 MB cap, 7-day retention)
/// and automatic in-memory ring-buffer fallback on disk write failures.
public final class DiagnosticsLogger: @unchecked Sendable {
    private let lock = NSLock()
    private let logDirectory: URL?
    private let maxFileBytes: UInt64
    private let retentionDays: Int
    private let memoryRingLimit: Int
    private var memoryRing: [LogEntry] = []
    private var extraSinks: [any DiagnosticsSink] = []
    private var _usedMemoryFallback = false
    private var _allowDevPlaintextForCurrentSession = false

    private let isoFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private let dayFormatter: DateFormatter = {
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        return f
    }()

    public init(
        logDirectory: URL? = nil,
        maxFileBytes: UInt64 = 5 * 1024 * 1024,
        retentionDays: Int = 7,
        memoryRingLimit: Int = 500
    ) {
        self.logDirectory = logDirectory
        self.maxFileBytes = maxFileBytes
        self.retentionDays = retentionDays
        self.memoryRingLimit = max(50, memoryRingLimit)
        if let dir = logDirectory {
            pruneOldLogs(in: dir)
        }
    }

    public var usedMemoryFallback: Bool {
        lock.lock()
        defer { lock.unlock() }
        return _usedMemoryFallback
    }

    public var allowDevPlaintextForCurrentSession: Bool {
        get {
            lock.lock()
            defer { lock.unlock() }
            return _allowDevPlaintextForCurrentSession
        }
        set {
            lock.lock()
            _allowDevPlaintextForCurrentSession = newValue
            lock.unlock()
        }
    }

    public func addSink(_ sink: any DiagnosticsSink) {
        lock.lock()
        extraSinks.append(sink)
        lock.unlock()
    }

    public func log(
        _ level: LogLevel,
        category: LogCategory,
        message: String,
        sessionId: UUID? = nil,
        metadata: [String: String] = [:]
    ) {
        let now = Date()
        lock.lock()
        let allowPlain = _allowDevPlaintextForCurrentSession
        let ts = isoFormatter.string(from: now)
        let dayString = dayFormatter.string(from: now)
        let sanitizedMeta = PrivacyRedactor.sanitize(metadata: metadata, allowDevPlaintext: allowPlain)
        let sanitizedMsg = PrivacyRedactor.sanitizeMessage(message, allowDevPlaintext: allowPlain)
        let entry = LogEntry(
            timestamp: ts,
            level: level,
            category: category,
            sessionId: sessionId?.uuidString,
            message: sanitizedMsg,
            metadata: sanitizedMeta
        )

        if memoryRing.count >= memoryRingLimit {
            memoryRing.removeFirst(memoryRing.count - memoryRingLimit + 1)
        }
        memoryRing.append(entry)

        let sinksSnapshot = extraSinks
        if let dir = logDirectory {
            let ok = appendToRollingJSONL(entry: entry, directory: dir, dayString: dayString)
            if !ok {
                _usedMemoryFallback = true
            }
        }
        lock.unlock()

        for sink in sinksSnapshot {
            sink.write(entry: entry)
        }
    }

    public func recentEntries(limit: Int = 100) -> [LogEntry] {
        lock.lock()
        defer { lock.unlock() }
        guard limit > 0 else { return [] }
        return Array(memoryRing.suffix(limit))
    }

    public func exportRecentJSONL(limit: Int = 200) -> String {
        let entries = recentEntries(limit: limit)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        return entries.compactMap { entry -> String? in
            guard let data = try? encoder.encode(entry) else { return nil }
            return String(data: data, encoding: .utf8)
        }.joined(separator: "\n")
    }

    private func appendToRollingJSONL(entry: LogEntry, directory: URL, dayString: String) -> Bool {
        let fm = FileManager.default
        do {
            try fm.createDirectory(at: directory, withIntermediateDirectories: true)
            let fileURL = directory.appendingPathComponent("voiceinput-\(dayString).jsonl")

            if fm.fileExists(atPath: fileURL.path),
               let attrs = try? fm.attributesOfItem(atPath: fileURL.path),
               let size = attrs[.size] as? UInt64,
               size >= maxFileBytes {
                let rotated = directory.appendingPathComponent("voiceinput-\(dayString).1.jsonl")
                try? fm.removeItem(at: rotated)
                try fm.moveItem(at: fileURL, to: rotated)
            }

            let encoder = JSONEncoder()
            encoder.outputFormatting = [.sortedKeys]
            var lineData = try encoder.encode(entry)
            lineData.append(0x0A) // '\n'

            if !fm.fileExists(atPath: fileURL.path) {
                try lineData.write(to: fileURL, options: .atomic)
            } else {
                let handle = try FileHandle(forWritingTo: fileURL)
                defer { try? handle.close() }
                try handle.seekToEnd()
                try handle.write(contentsOf: lineData)
            }
            return true
        } catch {
            return false
        }
    }

    private func pruneOldLogs(in directory: URL) {
        let fm = FileManager.default
        guard let urls = try? fm.contentsOfDirectory(
            at: directory,
            includingPropertiesForKeys: [.contentModificationDateKey]
        ) else { return }

        let cutoff = Date().addingTimeInterval(TimeInterval(-retentionDays * 86_400))
        for url in urls where url.lastPathComponent.hasPrefix("voiceinput-") && url.pathExtension == "jsonl" {
            if let values = try? url.resourceValues(forKeys: [.contentModificationDateKey]),
               let modified = values.contentModificationDate,
               modified < cutoff {
                try? fm.removeItem(at: url)
            }
        }
    }
}
