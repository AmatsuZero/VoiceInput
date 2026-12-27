import Foundation

// MARK: - Core Enums (C-ABI / Codable Friendly)

public enum PolishMode: String, Codable, Sendable, CaseIterable {
    case raw = "raw"
    case lightCleanup = "light_cleanup"
    case written = "written"

    public var displayName: String {
        switch self {
        case .raw: return "原样转写"
        case .lightCleanup: return "轻度去口癖"
        case .written: return "书面整理"
        }
    }

    public var shortBadge: String {
        switch self {
        case .raw: return "原样"
        case .lightCleanup: return "轻度"
        case .written: return "书面"
        }
    }

    public func next() -> PolishMode {
        switch self {
        case .lightCleanup: return .written
        case .written: return .raw
        case .raw: return .lightCleanup
        }
    }
}

public enum DenoiseMode: String, Codable, Sendable, CaseIterable {
    case off = "off"
    case auto = "auto"
    case strong = "strong"
}

public enum InterruptionReason: String, Codable, Sendable {
    case incomingCall = "incoming_call"
    case audioRouteLost = "audio_route_lost"
    case audioStreamDead = "audio_stream_dead"
    case systemSleep = "system_sleep"
    case screenLocked = "screen_locked"
    case userCancelled = "user_cancelled"
}

public enum SyncState: String, Codable, Sendable {
    case localOnly = "local_only"
    case pendingUpload = "pending_upload"
    case synced = "synced"
}

public enum CorePhase: String, Codable, Sendable {
    case idle
    case listening
    case polishing
    case readyToInsert
    case fallbackCopied
    case interruptedSaved
    case error
}

// MARK: - Context, Commands & Events

public struct DictationContext: Codable, Sendable, Equatable {
    public let sessionId: UUID
    public let targetAppBundleId: String
    public let targetAppPID: Int32
    public let polishMode: PolishMode
    public let denoiseMode: DenoiseMode
    public let promptHint: String?
    public let triggeredByMCP: Bool
    public let systemVoiceIsolationActive: Bool

    public init(
        sessionId: UUID = UUID(),
        targetAppBundleId: String = "unknown",
        targetAppPID: Int32 = 0,
        polishMode: PolishMode = .written,
        denoiseMode: DenoiseMode = .auto,
        promptHint: String? = nil,
        triggeredByMCP: Bool = false,
        systemVoiceIsolationActive: Bool = false
    ) {
        self.sessionId = sessionId
        self.targetAppBundleId = targetAppBundleId
        self.targetAppPID = targetAppPID
        self.polishMode = polishMode
        self.denoiseMode = denoiseMode
        self.promptHint = promptHint
        self.triggeredByMCP = triggeredByMCP
        self.systemVoiceIsolationActive = systemVoiceIsolationActive
    }
}

public enum CoreCommand: Codable, Sendable, Equatable {
    case startDictation(DictationContext)
    case stopDictation
    case cancelDictation
    case setPolishMode(mode: PolishMode, appBundleId: String?)
    case handleInterruption(InterruptionReason)
    case retryRecovery(recordId: UUID)
    case releaseModels
}

public struct AudioLevelMetrics: Codable, Sendable, Equatable {
    public let rmsDb: Float
    public let noiseFloorDb: Float
    public let normalizedLevel: Float // 0.0 ... 1.0 for Dynamic Island & Tray wave bars
    public let isSpeech: Bool
    public let denoiserEngaged: Bool
    public let elapsedMs: Int

    public init(
        rmsDb: Float,
        noiseFloorDb: Float,
        normalizedLevel: Float,
        isSpeech: Bool,
        denoiserEngaged: Bool,
        elapsedMs: Int
    ) {
        self.rmsDb = rmsDb
        self.noiseFloorDb = noiseFloorDb
        self.normalizedLevel = normalizedLevel
        self.isSpeech = isSpeech
        self.denoiserEngaged = denoiserEngaged
        self.elapsedMs = elapsedMs
    }
}

public struct DictationResult: Codable, Sendable, Equatable {
    public let sessionId: UUID
    public let recordId: UUID
    public let rawText: String
    public let finalText: String
    public let polishMode: PolishMode
    public let durationMs: Int
    public let voicedDurationMs: Int
    public let engineId: String
    public let polisherId: String
    public let targetAppBundleId: String
    public let targetAppPID: Int32
    public let storageUsedMemoryFallback: Bool

    public init(
        sessionId: UUID,
        recordId: UUID,
        rawText: String,
        finalText: String,
        polishMode: PolishMode,
        durationMs: Int,
        voicedDurationMs: Int,
        engineId: String,
        polisherId: String,
        targetAppBundleId: String,
        targetAppPID: Int32,
        storageUsedMemoryFallback: Bool
    ) {
        self.sessionId = sessionId
        self.recordId = recordId
        self.rawText = rawText
        self.finalText = finalText
        self.polishMode = polishMode
        self.durationMs = durationMs
        self.voicedDurationMs = voicedDurationMs
        self.engineId = engineId
        self.polisherId = polisherId
        self.targetAppBundleId = targetAppBundleId
        self.targetAppPID = targetAppPID
        self.storageUsedMemoryFallback = storageUsedMemoryFallback
    }
}

public struct CoreStateSnapshot: Codable, Sendable, Equatable {
    public let phase: CorePhase
    public let activeSessionId: UUID?
    public let polishMode: PolishMode
    public let elapsedMs: Int
    public let audioLevel: Float
    public let partialText: String
    public let lastResult: DictationResult?
    public let lastInterruptionReason: InterruptionReason?
    public let capWarningSecondsRemaining: Int?
    public let errorMessage: String?

    public init(
        phase: CorePhase = .idle,
        activeSessionId: UUID? = nil,
        polishMode: PolishMode = .written,
        elapsedMs: Int = 0,
        audioLevel: Float = 0,
        partialText: String = "",
        lastResult: DictationResult? = nil,
        lastInterruptionReason: InterruptionReason? = nil,
        capWarningSecondsRemaining: Int? = nil,
        errorMessage: String? = nil
    ) {
        self.phase = phase
        self.activeSessionId = activeSessionId
        self.polishMode = polishMode
        self.elapsedMs = elapsedMs
        self.audioLevel = audioLevel
        self.partialText = partialText
        self.lastResult = lastResult
        self.lastInterruptionReason = lastInterruptionReason
        self.capWarningSecondsRemaining = capWarningSecondsRemaining
        self.errorMessage = errorMessage
    }
}

public enum CoreEvent: Codable, Sendable, Equatable {
    case stateChanged(CoreStateSnapshot)
    case audioMetrics(AudioLevelMetrics)
    case partialTranscript(sessionId: UUID, text: String)
    case dictationCompleted(DictationResult)
    case interruptedAndSaved(recordId: UUID, reason: InterruptionReason, voicedDurationMs: Int)
    case noClearSpeechDetected(sessionId: UUID, voicedDurationMs: Int)
    case storageFallbackWarning(message: String)
    case capCountdownWarning(secondsRemaining: Int)
    case error(code: String, message: String, recoverable: Bool)
}

// MARK: - Persistence Records (iCloud Private Sync Ready Schema)

public struct DictationRecord: Codable, Sendable, Equatable, Identifiable {
    public let id: UUID
    public let createdAt: Date
    public var updatedAt: Date
    public var deletedAt: Date?
    public let deviceId: String
    public var syncState: SyncState
    public let appBundleId: String
    public let polishMode: PolishMode
    public var rawText: String
    public var finalText: String
    public let durationMs: Int
    public let engineId: String
    public let polisherId: String
    public var audioFilePath: String?
    public var needsRecovery: Bool

    public init(
        id: UUID = UUID(),
        createdAt: Date = Date(),
        updatedAt: Date = Date(),
        deletedAt: Date? = nil,
        deviceId: String,
        syncState: SyncState = .localOnly,
        appBundleId: String,
        polishMode: PolishMode,
        rawText: String,
        finalText: String,
        durationMs: Int,
        engineId: String,
        polisherId: String,
        audioFilePath: String? = nil,
        needsRecovery: Bool = false
    ) {
        self.id = id
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.deletedAt = deletedAt
        self.deviceId = deviceId
        self.syncState = syncState
        self.appBundleId = appBundleId
        self.polishMode = polishMode
        self.rawText = rawText
        self.finalText = finalText
        self.durationMs = durationMs
        self.engineId = engineId
        self.polisherId = polisherId
        self.audioFilePath = audioFilePath
        self.needsRecovery = needsRecovery
    }
}

public struct DictionaryEntry: Codable, Sendable, Equatable, Identifiable {
    public let id: UUID
    public var term: String
    public var aliases: [String]
    public let createdAt: Date
    public var updatedAt: Date
    public var deletedAt: Date?
    public let deviceId: String
    public var syncState: SyncState

    public init(
        id: UUID = UUID(),
        term: String,
        aliases: [String] = [],
        createdAt: Date = Date(),
        updatedAt: Date = Date(),
        deletedAt: Date? = nil,
        deviceId: String,
        syncState: SyncState = .localOnly
    ) {
        self.id = id
        self.term = term
        self.aliases = aliases
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.deletedAt = deletedAt
        self.deviceId = deviceId
        self.syncState = syncState
    }
}

// MARK: - Pluggable Engine & Sync Protocols

public struct ASRTranscriptionOutput: Sendable, Equatable {
    public let text: String
    public let engineId: String
    public let confidence: Float?

    public init(text: String, engineId: String, confidence: Float? = nil) {
        self.text = text
        self.engineId = engineId
        self.confidence = confidence
    }
}

public protocol ASREngine: Sendable {
    var engineId: String { get }
    var supportsStreamingPartial: Bool { get }
    func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> ASRTranscriptionOutput
    func unloadIfPossible() async
}

public protocol TextPolisher: Sendable {
    var polisherId: String { get }
    func polish(rawText: String, mode: PolishMode, domainTerms: [String]) async throws -> String
    func unloadIfPossible() async
}

public protocol SyncAdapter: Sendable {
    var adapterId: String { get }
    func enqueueChange(recordId: UUID) async
    func syncNow() async throws
}

public struct NoopSyncAdapter: SyncAdapter {
    public let adapterId = "noop-offline"
    public init() {}
    public func enqueueChange(recordId: UUID) async {}
    public func syncNow() async throws {}
}
