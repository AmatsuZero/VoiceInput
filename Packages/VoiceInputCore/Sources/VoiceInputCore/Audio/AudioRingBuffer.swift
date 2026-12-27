import Foundation

/// Bounded, thread-safe Int16 PCM buffer designed for real-time audio capture.
/// Default capacity: 10 minutes of 16 kHz mono Int16 PCM = 9,600,000 samples (~19.2 MB).
public final class AudioRingBuffer: @unchecked Sendable {
    public let sampleRateHz: Int32
    public let maxSamples: Int

    private let lock = NSLock()
    private var storage: [Int16] = []
    private var readCursor: Int = 0
    private var _droppedSamples: Int = 0

    public init(
        sampleRateHz: Int32 = VoiceInputCoreInfo.sampleRateHz,
        maxDurationSeconds: Int = VoiceInputCoreInfo.maxDictationDurationSeconds
    ) {
        self.sampleRateHz = sampleRateHz
        self.maxSamples = max(1, Int(sampleRateHz) * max(1, maxDurationSeconds))
        self.storage.reserveCapacity(min(self.maxSamples, Int(sampleRateHz) * 15))
    }

    public struct AppendResult: Sendable, Equatable {
        public let appendedCount: Int
        public let reachedHardCap: Bool
        public let elapsedMs: Int
    }

    @discardableResult
    public func append(_ samples: [Int16]) -> AppendResult {
        lock.lock()
        defer { lock.unlock() }

        let remaining = maxSamples - storage.count
        if remaining <= 0 {
            _droppedSamples += samples.count
            return AppendResult(
                appendedCount: 0,
                reachedHardCap: true,
                elapsedMs: currentElapsedMsLocked()
            )
        }

        let toCopy = min(samples.count, remaining)
        storage.append(contentsOf: samples.prefix(toCopy))
        if toCopy < samples.count {
            _droppedSamples += (samples.count - toCopy)
        }

        return AppendResult(
            appendedCount: toCopy,
            reachedHardCap: storage.count >= maxSamples,
            elapsedMs: currentElapsedMsLocked()
        )
    }

    /// Drains samples written since the previous drain call (for pre-roll flush to streaming ASR).
    public func drainUnread() -> [Int16] {
        lock.lock()
        defer { lock.unlock() }
        guard readCursor < storage.count else { return [] }
        let slice = Array(storage[readCursor..<storage.count])
        readCursor = storage.count
        return slice
    }

    public func snapshotAll() -> [Int16] {
        lock.lock()
        defer { lock.unlock() }
        return storage
    }

    public var sampleCount: Int {
        lock.lock()
        defer { lock.unlock() }
        return storage.count
    }

    public var droppedSamples: Int {
        lock.lock()
        defer { lock.unlock() }
        return _droppedSamples
    }

    public var elapsedMs: Int {
        lock.lock()
        defer { lock.unlock() }
        return currentElapsedMsLocked()
    }

    public func reset() {
        lock.lock()
        storage.removeAll(keepingCapacity: true)
        readCursor = 0
        _droppedSamples = 0
        lock.unlock()
    }

    private func currentElapsedMsLocked() -> Int {
        guard sampleRateHz > 0 else { return 0 }
        return Int((Int64(storage.count) * 1000) / Int64(sampleRateHz))
    }
}
