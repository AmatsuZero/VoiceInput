import Foundation
import VoiceInputCore
import XCTest

private final class MockASREngine: ASREngine, @unchecked Sendable {
    let engineId = "mock-asr"
    let supportsStreamingPartial = false
    private let lock = NSLock()
    private var _callCount = 0
    private let outputText: String

    init(outputText: String) {
        self.outputText = outputText
    }

    var callCount: Int {
        lock.lock()
        defer { lock.unlock() }
        return _callCount
    }

    func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> ASRTranscriptionOutput {
        lock.withLock { _callCount += 1 }
        return ASRTranscriptionOutput(text: outputText, engineId: engineId)
    }

    func unloadIfPossible() async {}
}

private final class MockLLMPolisher: TextPolisher, @unchecked Sendable {
    let polisherId = "mock-mlx-llm"
    private let lock = NSLock()
    private var _unloaded = false

    var unloaded: Bool {
        lock.lock()
        defer { lock.unlock() }
        return _unloaded
    }

    func polish(rawText: String, mode: PolishMode, domainTerms: [String]) async throws -> String {
        return "[LLM] \(rawText)"
    }

    func unloadIfPossible() async {
        lock.withLock { _unloaded = true }
    }
}

final class SessionCoordinatorAndMemoryTests: XCTestCase {
    func testHappyPathAndMemoryPressureAutomaticDowngrade() async throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-coord-test-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let store = SQLiteHistoryStore(databaseURL: tempDir.appendingPathComponent("h.sqlite"), deviceId: "mac-1")
        let logger = DiagnosticsLogger(logDirectory: tempDir.appendingPathComponent("logs"))
        let guard8GB = MemoryBudgetGuard(
            physicalMemoryBytes: 8 * 1_073_741_824,
            idleUnloadSeconds: 300,
            logger: logger,
            monitorSystemPressure: false
        )
        XCTAssertEqual(guard8GB.recommendedTier, .light8GB)

        let mockASR = MockASREngine(outputText: "嗯，那个明天开会讨论架构")
        let mockLLM = MockLLMPolisher()
        guard8GB.registerUnloadHandler { await mockLLM.unloadIfPossible() }

        let coordinator = SessionCoordinator(
            asrEngine: mockASR,
            postProcessing: PostProcessingPipeline(primaryPolisher: mockLLM),
            historyStore: store,
            memoryGuard: guard8GB,
            logger: logger,
            spillDirectory: tempDir.appendingPathComponent("spill")
        )

        // Normal pressure -> uses primary LLM polisher
        await coordinator.startDictation(DictationContext(targetAppBundleId: "com.apple.Notes", polishMode: .written))
        let speech = AudioPipelineAndVADTests.makeSyntheticSpeechClip(durationSeconds: 1.2)
        await coordinator.appendAudioFrame(speech)
        let res1 = await coordinator.stopDictation()
        XCTAssertEqual(res1?.polisherId, "mock-mlx-llm")
        XCTAssertEqual(res1?.finalText, "[LLM] 嗯，那个明天开会讨论架构")

        // Simulate memory warning -> unloads LLM and downgrades polishing to RuleBasedPolisher without failing dictation
        await guard8GB.handleMemoryPressure(.warning)
        XCTAssertTrue(mockLLM.unloaded)
        XCTAssertTrue(guard8GB.shouldDowngradePolisherToRuleBased)

        await coordinator.startDictation(DictationContext(targetAppBundleId: "com.apple.Notes", polishMode: .written))
        await coordinator.appendAudioFrame(speech)
        let res2 = await coordinator.stopDictation()
        XCTAssertEqual(res2?.polisherId, "rule-based-v1")
        XCTAssertEqual(res2?.finalText, "明天开会讨论架构。")
    }

    func testPureNoiseRecordingNeverInvokesASREngine() async {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-coord-vad-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let store = SQLiteHistoryStore(databaseURL: tempDir.appendingPathComponent("h.sqlite"), deviceId: "mac-1")
        let memGuard = MemoryBudgetGuard(monitorSystemPressure: false)
        let mockASR = MockASREngine(outputText: "幻觉文字")
        let coordinator = SessionCoordinator(
            asrEngine: mockASR,
            historyStore: store,
            memoryGuard: memGuard
        )

        await coordinator.startDictation(DictationContext())
        let quietNoise = Array(repeating: Int16(10), count: 16_000)
        await coordinator.appendAudioFrame(quietNoise)
        let result = await coordinator.stopDictation()

        XCTAssertNil(result)
        XCTAssertEqual(mockASR.callCount, 0, "ASR engine must never be invoked on pure noise")
        let snap = await coordinator.currentSnapshot()
        XCTAssertEqual(snap.phase, .idle)
    }

    func testIncomingCallInterruptionSavesRecoveryAndNeverAutoPastes() async throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-coord-call-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let store = SQLiteHistoryStore(databaseURL: tempDir.appendingPathComponent("h.sqlite"), deviceId: "mac-1")
        let memGuard = MemoryBudgetGuard(monitorSystemPressure: false)
        let mockASR = MockASREngine(outputText: "嗯，帮我记一下下周一提交方案")
        let coordinator = SessionCoordinator(
            asrEngine: mockASR,
            historyStore: store,
            memoryGuard: memGuard,
            spillDirectory: tempDir.appendingPathComponent("spill"),
            minInterruptionRecoverySpeechMs: 800
        )

        await coordinator.startDictation(DictationContext(targetAppBundleId: "com.tencent.xinWeChat", polishMode: .written))
        let speech = AudioPipelineAndVADTests.makeSyntheticSpeechClip(durationSeconds: 1.6)
        await coordinator.appendAudioFrame(speech)
        await coordinator.handleInterruption(.incomingCall)

        let snap = await coordinator.currentSnapshot()
        XCTAssertEqual(snap.phase, .interruptedSaved)
        XCTAssertEqual(snap.lastInterruptionReason, .incomingCall)
        XCTAssertEqual(mockASR.callCount, 0, "Must not transcribe or auto-paste during active call")

        let pending = store.fetchPendingRecoveries()
        XCTAssertEqual(pending.count, 1)
        XCTAssertNotNil(pending[0].audioFilePath)

        // After call ends, user triggers one-click recovery
        let recovered = await coordinator.retryRecovery(recordId: pending[0].id)
        XCTAssertEqual(recovered?.finalText, "帮我记一下下周一提交方案。")
        XCTAssertTrue(store.fetchPendingRecoveries().isEmpty)
    }

    func testDiskWriteFailureAndHardCapAutoFinalizeNeverFailDictation() async throws {
        let blockerFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-disk-blocker-\(UUID().uuidString)")
        try Data("readonly-blocker".utf8).write(to: blockerFile)
        defer { try? FileManager.default.removeItem(at: blockerFile) }

        let brokenSpillDir = blockerFile.appendingPathComponent("spill")
        let brokenDBURL = blockerFile.appendingPathComponent("db/history.sqlite")
        let store = SQLiteHistoryStore(databaseURL: brokenDBURL, deviceId: "mac-1")
        XCTAssertTrue(store.isDegraded)

        let memGuard = MemoryBudgetGuard(monitorSystemPressure: false)
        let mockASR = MockASREngine(outputText: "磁盘写满也要正常完成听写")
        let coordinator = SessionCoordinator(
            asrEngine: mockASR,
            historyStore: store,
            memoryGuard: memGuard,
            spillDirectory: brokenSpillDir,
            maxDurationSeconds: 2, // Simulate 10-min hard cap at 2s for fast test
            warningBeforeCapSeconds: 1
        )

        await coordinator.startDictation(DictationContext(polishMode: .written))
        // Feed 2.1s of clear speech -> should hit hard cap and auto-finalize seamlessly from memory!
        let speech = AudioPipelineAndVADTests.makeSyntheticSpeechClip(durationSeconds: 2.1)
        await coordinator.appendAudioFrame(speech)

        let snap = await coordinator.currentSnapshot()
        XCTAssertEqual(snap.phase, .readyToInsert)
        XCTAssertEqual(snap.lastResult?.finalText, "磁盘写满也要正常完成听写。")
        XCTAssertEqual(snap.lastResult?.storageUsedMemoryFallback, true)
    }
}
