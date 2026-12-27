import Darwin
import Foundation

public enum MemoryTier: String, Codable, Sendable {
    case light8GB = "mlx-light-8gb"
    case high16GBPlus = "mlx-high-16gb"

    public var maxIncrementalBudgetMB: Int {
        switch self {
        case .light8GB: return 1024
        case .high16GBPlus: return 2560
        }
    }
}

public enum MemoryPressureLevel: String, Codable, Sendable {
    case normal
    case warning
    case critical
}

public final class MemoryBudgetGuard: @unchecked Sendable {
    public let physicalMemoryBytes: UInt64
    public let recommendedTier: MemoryTier

    private let lock = NSLock()
    private var _pressureLevel: MemoryPressureLevel = .normal
    private var _idleUnloadSeconds: TimeInterval
    private var _lastActivityAt: Date = Date()
    private var pressureSource: DispatchSourceMemoryPressure?
    private var unloadHandlers: [@Sendable () async -> Void] = []
    private let logger: DiagnosticsLogger?

    public init(
        physicalMemoryBytes: UInt64 = ProcessInfo.processInfo.physicalMemory,
        idleUnloadSeconds: TimeInterval = 300,
        logger: DiagnosticsLogger? = nil,
        monitorSystemPressure: Bool = true
    ) {
        self.physicalMemoryBytes = physicalMemoryBytes
        let gb = Double(physicalMemoryBytes) / 1_073_741_824.0
        self.recommendedTier = gb >= 14.0 ? .high16GBPlus : .light8GB
        self._idleUnloadSeconds = idleUnloadSeconds
        self.logger = logger
        if monitorSystemPressure {
            startSystemPressureMonitor()
        }
    }

    deinit {
        pressureSource?.cancel()
    }

    public var pressureLevel: MemoryPressureLevel {
        lock.lock()
        defer { lock.unlock() }
        return _pressureLevel
    }

    public var shouldDowngradePolisherToRuleBased: Bool {
        pressureLevel != .normal
    }

    public func registerUnloadHandler(_ handler: @escaping @Sendable () async -> Void) {
        lock.lock()
        unloadHandlers.append(handler)
        lock.unlock()
    }

    public func recordActivity() {
        lock.lock()
        _lastActivityAt = Date()
        lock.unlock()
    }

    public func setIdleUnloadSeconds(_ seconds: TimeInterval) {
        lock.lock()
        _idleUnloadSeconds = max(0, seconds)
        lock.unlock()
    }

    /// Invoked by system memory pressure dispatch source or deterministic unit tests.
    public func handleMemoryPressure(_ level: MemoryPressureLevel) async {
        let handlers = lock.withLock {
            _pressureLevel = level
            return unloadHandlers
        }

        logger?.log(
            level == .normal ? .info : .warning,
            category: .memory,
            message: "Memory pressure level changed",
            metadata: [
                "level": level.rawValue,
                "rss_mb": String(format: "%.1f", Self.currentProcessFootprintMB())
            ]
        )

        if level != .normal {
            for handler in handlers {
                await handler()
            }
        }
    }

    /// Checks whether idle timeout has elapsed and unloads models if needed.
    public func unloadIfIdle(now: Date = Date()) async -> Bool {
        let (timeout, elapsed, handlers) = lock.withLock {
            (_idleUnloadSeconds, now.timeIntervalSince(_lastActivityAt), unloadHandlers)
        }

        guard timeout > 0, elapsed >= timeout else { return false }
        logger?.log(
            .info,
            category: .memory,
            message: "Idle timeout reached; unloading local models",
            metadata: [
                "idle_sec": String(Int(elapsed)),
                "rss_mb_before": String(format: "%.1f", Self.currentProcessFootprintMB())
            ]
        )
        for handler in handlers {
            await handler()
        }
        return true
    }

    public func forceUnloadAll() async {
        let handlers = lock.withLock { unloadHandlers }
        for handler in handlers {
            await handler()
        }
    }

    /// Returns current process physical memory footprint in MB via Mach `task_vm_info`.
    public static func currentProcessFootprintMB() -> Double {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size) / 4
        let result = withUnsafeMutablePointer(to: &info) { ptr in
            ptr.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { intPtr in
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), intPtr, &count)
            }
        }
        guard result == KERN_SUCCESS else { return 0 }
        return Double(info.phys_footprint) / 1_048_576.0
    }

    private func startSystemPressureMonitor() {
        let source = DispatchSource.makeMemoryPressureSource(
            eventMask: [.normal, .warning, .critical],
            queue: DispatchQueue.global(qos: .utility)
        )
        source.setEventHandler { [weak self] in
            guard let self else { return }
            let event = source.data
            let level: MemoryPressureLevel
            if event.contains(.critical) {
                level = .critical
            } else if event.contains(.warning) {
                level = .warning
            } else {
                level = .normal
            }
            Task { await self.handleMemoryPressure(level) }
        }
        source.resume()
        self.pressureSource = source
    }
}
