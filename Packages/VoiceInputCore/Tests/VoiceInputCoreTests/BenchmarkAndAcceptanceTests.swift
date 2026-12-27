import Foundation
import XCTest
@testable import VoiceInputCore
@testable import VoiceInputMLX

private final class BenchmarkMockASR: ASREngine, @unchecked Sendable {
    let engineId = "benchmark-mock-asr"
    let supportsStreamingPartial = false
    private let lock = NSLock()
    var invocationCount = 0

    func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> ASRTranscriptionOutput {
        lock.withLock { invocationCount += 1 }
        return ASRTranscriptionOutput(
            text: "嗯，那个明天下午三点我们开个产品评审会吧，用梅努斯和可劳德演示",
            engineId: engineId,
            confidence: 0.98
        )
    }

    func unloadIfPossible() async {}
}

private final class CountingMLXLLMDriver: MLXLLMInferenceDriver, @unchecked Sendable {
    private let lock = NSLock()
    var loadCount = 0
    var unloadCount = 0
    var generateCount = 0

    func loadModel(at directory: URL) async throws {
        lock.withLock { loadCount += 1 }
    }

    func generate(systemPrompt: String, userPrompt: String, temperature: Double, maxTokens: Int) async throws -> String {
        lock.withLock { generateCount += 1 }
        return "明天下午三点召开产品评审会，使用 Manus 和 Claude 进行演示。"
    }

    func unload() async {
        lock.withLock { unloadCount += 1 }
    }

    func snapshot() -> (loads: Int, unloads: Int, generates: Int) {
        lock.withLock { (loadCount, unloadCount, generateCount) }
    }
}

final class BenchmarkAndAcceptanceTests: XCTestCase {

    /// Gate 1: Memory footprint & 0-drop dictation reliability under simulated LLM contention & pressure.
    func testMemoryBudgetZeroDropAndAutomaticUnloadUnderPressure() async throws {
        let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("vi-bench-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let logger = DiagnosticsLogger(logDirectory: tmpDir.appendingPathComponent("logs"))
        let store = SQLiteHistoryStore(databaseURL: tmpDir.appendingPathComponent("history.sqlite"))
        let memGuard = MemoryBudgetGuard(idleUnloadSeconds: 1, logger: logger)

        // Prepare fake installed MLX model directory
        let modelsRoot = tmpDir.appendingPathComponent("Models", isDirectory: true)
        let modelDir = modelsRoot.appendingPathComponent("mlx-qwen3-1.7b-4bit", isDirectory: true)
        try FileManager.default.createDirectory(at: modelDir, withIntermediateDirectories: true)
        try Data("{}".utf8).write(to: modelDir.appendingPathComponent("config.json"))

        let registry = ModelRegistry(modelsRootDirectory: modelsRoot)
        let llmDriver = CountingMLXLLMDriver()
        let mlxPolisher = MLXLLMPolisher(
            modelId: "mlx-qwen3-1.7b-4bit",
            registry: registry,
            fallbackPolisher: RuleBasedPolisher(),
            driver: llmDriver
        )
        memGuard.registerUnloadHandler { await mlxPolisher.unloadIfPossible() }

        let asr = BenchmarkMockASR()
        let coordinator = SessionCoordinator(
            asrEngine: asr,
            postProcessing: PostProcessingPipeline(primaryPolisher: mlxPolisher),
            historyStore: store,
            memoryGuard: memGuard,
            syncAdapter: NoopSyncAdapter(),
            logger: logger,
            spillDirectory: tmpDir.appendingPathComponent("Spill")
        )

        let baselineMB = MemoryBudgetGuard.currentProcessFootprintMB()
        let voicedFrame = AudioPipelineAndVADTests.makeSyntheticSpeechClip(durationSeconds: 1.2)

        // Run 10 normal sessions -> MLX polisher loads and handles them
        for _ in 0..<10 {
            await coordinator.startDictation(DictationContext(polishMode: .written))
            await coordinator.appendAudioFrame(voicedFrame)
            let res = await coordinator.stopDictation()
            XCTAssertNotNil(res, "Dictation must NEVER drop or fail during consecutive sessions")
            XCTAssertEqual(res?.polisherId, "mlx-qwen3-1.7b-4bit")
        }

        // Simulate severe memory contention (e.g., Ollama / Xcode / Docker competing for RAM)
        await memGuard.handleMemoryPressure(.critical)
        let afterPressureStats = llmDriver.snapshot()
        XCTAssertGreaterThanOrEqual(afterPressureStats.unloads, 1, "MLX weights MUST unload immediately on critical memory pressure")
        XCTAssertFalse(mlxPolisher.isModelLoaded)

        // Run 10 more sessions under critical memory pressure -> MUST achieve 0 drops by degrading to RuleBasedPolisher!
        for _ in 0..<10 {
            await coordinator.startDictation(DictationContext(polishMode: .written))
            await coordinator.appendAudioFrame(voicedFrame)
            let res = await coordinator.stopDictation()
            XCTAssertNotNil(res, "Dictation must STILL achieve 0% drop under critical memory pressure")
            XCTAssertEqual(res?.polisherId, "rule-based-v1", "Critical pressure must downgrade polisher to rule-based-v1")
        }

        let peakMB = MemoryBudgetGuard.currentProcessFootprintMB()
        let deltaMB = peakMB - baselineMB
        print(String(format: "[BENCHMARK] Memory Gate: baseline=%.1fMB peak=%.1fMB delta=%.1fMB sessions=20/20(0 drops) unloads=%d", baselineMB, peakMB, deltaMB, afterPressureStats.unloads))
        XCTAssertLessThan(deltaMB, 150.0, "20 dictation cycles must not leak significant memory")
    }

    /// Gate 2: Local post-processing P50/P95 latency & personal dictionary accuracy across 50 Chinese/mixed utterances.
    func testPostProcessingLatencyP95AndDictionaryAccuracy() async {
        let pipeline = PostProcessingPipeline(primaryPolisher: RuleBasedPolisher())
        let dictionary = [
            DictionaryEntry(term: "Claude", aliases: ["可劳德", "克劳德"], deviceId: "bench"),
            DictionaryEntry(term: "Manus", aliases: ["梅努斯"], deviceId: "bench"),
            DictionaryEntry(term: "SpeechAnalyzer", aliases: ["语音分析器"], deviceId: "bench")
        ]

        let samples = [
            "嗯，那个明天下午三点我们开个产品评审会吧",
            "呃就是说，梅努斯和可劳德在本地 MCP 上对接得很顺利",
            "然后呢，这个语音分析器在 macOS 27 上延迟非常低",
            "嗯，把接口改一下，哦不对，先把测试用例跑通再说",
            "那个我觉得第一版 MVP 先保证完全本地隐私不泄露"
        ]

        var latenciesMs: [Double] = []
        for idx in 0..<50 {
            let text = samples[idx % samples.count]
            let mode: PolishMode = [.raw, .lightCleanup, .written][idx % 3]
            let t0 = Date()
            let out = await pipeline.process(rawText: text, mode: mode, dictionary: dictionary, forceFallback: false)
            let dt = Date().timeIntervalSince(t0) * 1000.0
            latenciesMs.append(dt)

            XCTAssertFalse(out.finalText.isEmpty)
            if text.contains("梅努斯") {
                XCTAssertTrue(out.finalText.contains("Manus"))
                XCTAssertTrue(out.finalText.contains("Claude"))
            }
        }

        latenciesMs.sort()
        let p50 = latenciesMs[latenciesMs.count / 2]
        let p95 = latenciesMs[Int(Double(latenciesMs.count) * 0.95)]
        print(String(format: "[BENCHMARK] PostProcessing Latency (50 runs): P50=%.3fms P95=%.3fms", p50, p95))
        XCTAssertLessThan(p95, 15.0, "Rule-based post-processing P95 must stay well under 15ms")
    }

    /// Gate 3: ModelRegistry SHA-256 verification, RAM tiering, and live backend hot-swap.
    func testModelRegistrySHA256AndHotSwap() throws {
        let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("vi-reg-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let registry = ModelRegistry(modelsRootDirectory: tmpDir)
        XCTAssertEqual(registry.recommendedTier(physicalRAMGB: 8).id, "mlx-light-8gb")
        XCTAssertEqual(registry.recommendedTier(physicalRAMGB: 16).id, "mlx-high-16gb")
        XCTAssertEqual(registry.recommendedTier(physicalRAMGB: 48).id, "mlx-high-16gb")

        let weightFile = tmpDir.appendingPathComponent("weights.bin")
        try Data("voiceinput-deterministic-weight-bytes".utf8).write(to: weightFile)
        let digest = try ModelRegistry.sha256Hex(of: weightFile)
        XCTAssertEqual(digest.count, 64)
        XCTAssertTrue(try ModelRegistry.verifyFileDigest(at: weightFile, expectedSHA256: digest))
        XCTAssertFalse(try ModelRegistry.verifyFileDigest(at: weightFile, expectedSHA256: String(repeating: "0", count: 64)))

        // Hot-swap polisher cleanly
        let switcher = SwitchablePolisher(initial: RuleBasedPolisher())
        XCTAssertEqual(switcher.polisherId, "rule-based-v1")
        let mlx = MLXLLMPolisher(modelId: "mlx-qwen3-1.7b-4bit", registry: registry)
        switcher.switchTo(mlx)
        XCTAssertEqual(switcher.polisherId, "mlx-qwen3-1.7b-4bit")
    }

    /// Gate 4: Zero-byte plaintext leakage audit across rolling diagnostics JSONL files.
    func testDiagnosticsZeroBytePlaintextLeakageAudit() throws {
        let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("vi-audit-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let logger = DiagnosticsLogger(logDirectory: tmpDir)
        let sentinels = ["SECRET_TRANSCRIPT_9981", "SECRET_CLIPBOARD_7721", "PRIVATE_USER_SENTENCE_4410"]
        logger.log(.info, category: .asr, message: "Completed dictation", metadata: [
            "raw_text": sentinels[0],
            "clipboard": sentinels[1],
            "final_text": sentinels[2],
            "duration_ms": "1820"
        ])
        logger.log(.warning, category: .polish, message: "Polished text=\(sentinels[0])")

        let files = try FileManager.default.contentsOfDirectory(at: tmpDir, includingPropertiesForKeys: nil)
        XCTAssertFalse(files.isEmpty)
        for file in files where file.pathExtension == "jsonl" {
            let content = try String(contentsOf: file, encoding: .utf8)
            for secret in sentinels {
                XCTAssertFalse(content.contains(secret), "PRIVACY VIOLATION: sentinel \(secret) leaked into \(file.lastPathComponent)")
            }
            XCTAssertTrue(content.contains("1820"), "Non-sensitive numeric telemetry must remain intact")
        }
        print("[BENCHMARK] Privacy Audit: 0 bytes of plaintext leaked across \(files.count) log file(s)")
    }
}
