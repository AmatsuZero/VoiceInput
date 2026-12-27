import Foundation
import VoiceInputCore

public enum MLXBackendError: Error, LocalizedError {
    case modelNotInstalled(String)
    case driverUnavailable(String)

    public var errorDescription: String? {
        switch self {
        case .modelNotInstalled(let id):
            return "本地 MLX 模型 \(id) 尚未下载安装，已自动回退到系统原生引擎。"
        case .driverUnavailable(let msg):
            return "MLX 推理驱动不可用：\(msg)"
        }
    }
}

/// Pluggable MLX inference driver protocol allowing `mlx-swift-lm` / `mlx-audio-swift`
/// to be linked or hot-plugged without coupling `VoiceInputCore` to Metal/MLX headers.
public protocol MLXASRInferenceDriver: Sendable {
    func loadModel(at directory: URL) async throws
    func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> String
    func unload() async
}

public protocol MLXLLMInferenceDriver: Sendable {
    func loadModel(at directory: URL) async throws
    func generate(systemPrompt: String, userPrompt: String, temperature: Double, maxTokens: Int) async throws -> String
    func unload() async
}

/// Local MLX Qwen3-ASR backend conforming to `ASREngine`.
/// Automatically falls back to the native Apple `SpeechAnalyzer` engine if weights are not installed yet.
public final class MLXChineseASREngine: ASREngine, @unchecked Sendable {
    public let engineId: String
    public let supportsStreamingPartial: Bool = false

    private let registry: ModelRegistry
    private let fallbackEngine: any ASREngine
    private let driver: (any MLXASRInferenceDriver)?
    private let lock = NSLock()
    private var isLoaded = false

    public init(
        modelId: String = "mlx-qwen3-asr-0.6b-4bit",
        registry: ModelRegistry,
        fallbackEngine: any ASREngine,
        driver: (any MLXASRInferenceDriver)? = nil
    ) {
        self.engineId = modelId
        self.registry = registry
        self.fallbackEngine = fallbackEngine
        self.driver = driver
    }

    public var isModelLoaded: Bool {
        lock.withLock { isLoaded }
    }

    public func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> ASRTranscriptionOutput {
        guard case .installed(let dir) = registry.state(for: engineId), let driver else {
            return try await fallbackEngine.transcribe(pcm16kMono: pcm16kMono, sampleRateHz: sampleRateHz)
        }
        if !isModelLoaded {
            try await driver.loadModel(at: dir)
            lock.withLock { isLoaded = true }
        }
        let text = try await driver.transcribe(pcm16kMono: pcm16kMono, sampleRateHz: sampleRateHz)
        return ASRTranscriptionOutput(text: text, engineId: engineId, confidence: nil)
    }

    public func unloadIfPossible() async {
        guard isModelLoaded else { return }
        await driver?.unload()
        lock.withLock { isLoaded = false }
    }
}

/// Local MLX Qwen3 4-bit LLM Polisher conforming to `TextPolisher`.
/// Respects `PolishPromptCatalog` prompts and releases KV-cache/weights immediately on idle or memory pressure.
public final class MLXLLMPolisher: TextPolisher, @unchecked Sendable {
    public let polisherId: String

    private let registry: ModelRegistry
    private let prompts: PolishPromptCatalog
    private let fallbackPolisher: any TextPolisher
    private let driver: (any MLXLLMInferenceDriver)?
    private let lock = NSLock()
    private var isLoaded = false

    public init(
        modelId: String = "mlx-qwen3-1.7b-4bit",
        registry: ModelRegistry,
        prompts: PolishPromptCatalog = PolishPromptCatalog.loadDefault(),
        fallbackPolisher: any TextPolisher = RuleBasedPolisher(),
        driver: (any MLXLLMInferenceDriver)? = nil
    ) {
        self.polisherId = modelId
        self.registry = registry
        self.prompts = prompts
        self.fallbackPolisher = fallbackPolisher
        self.driver = driver
    }

    public var isModelLoaded: Bool {
        lock.withLock { isLoaded }
    }

    public func polish(rawText: String, mode: PolishMode, domainTerms: [String]) async throws -> String {
        guard let spec = prompts.spec(for: mode), spec.useLLM else {
            return try await fallbackPolisher.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)
        }
        guard case .installed(let dir) = registry.state(for: polisherId), let driver else {
            return try await fallbackPolisher.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)
        }
        if !isModelLoaded {
            try await driver.loadModel(at: dir)
            lock.withLock { isLoaded = true }
        }
        var systemPrompt = spec.systemPrompt
        if !domainTerms.isEmpty {
            systemPrompt += "\n专有名词参考（若出现同音词请优先拼写为）：\(domainTerms.prefix(30).joined(separator: "、"))。"
        }
        let maxTokens = max(64, Int(Double(rawText.count) * (spec.maxTokensRatio ?? 1.3)) + 32)
        return try await driver.generate(
            systemPrompt: systemPrompt,
            userPrompt: rawText,
            temperature: spec.temperature ?? 0.15,
            maxTokens: maxTokens
        )
    }

    public func unloadIfPossible() async {
        guard isModelLoaded else { return }
        await driver?.unload()
        lock.withLock { isLoaded = false }
    }
}

/// Thread-safe hot-swappable proxy allowing Settings UI to switch ASR engines live without app restart.
public final class SwitchableASREngine: ASREngine, @unchecked Sendable {
    private let lock = NSLock()
    private var current: any ASREngine

    public init(initial: any ASREngine) {
        self.current = initial
    }

    public var engineId: String {
        lock.withLock { current.engineId }
    }

    public var supportsStreamingPartial: Bool {
        lock.withLock { current.supportsStreamingPartial }
    }

    public func switchTo(_ engine: any ASREngine) {
        lock.withLock { current = engine }
    }

    public func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> ASRTranscriptionOutput {
        let active = lock.withLock { current }
        return try await active.transcribe(pcm16kMono: pcm16kMono, sampleRateHz: sampleRateHz)
    }

    public func unloadIfPossible() async {
        let active = lock.withLock { current }
        await active.unloadIfPossible()
    }
}

/// Thread-safe hot-swappable proxy allowing Settings UI to switch Polisher backends live without app restart.
public final class SwitchablePolisher: TextPolisher, @unchecked Sendable {
    private let lock = NSLock()
    private var current: any TextPolisher

    public init(initial: any TextPolisher) {
        self.current = initial
    }

    public var polisherId: String {
        lock.withLock { current.polisherId }
    }

    public func switchTo(_ polisher: any TextPolisher) {
        lock.withLock { current = polisher }
    }

    public func polish(rawText: String, mode: PolishMode, domainTerms: [String]) async throws -> String {
        let active = lock.withLock { current }
        return try await active.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)
    }

    public func unloadIfPossible() async {
        let active = lock.withLock { current }
        await active.unloadIfPossible()
    }
}
