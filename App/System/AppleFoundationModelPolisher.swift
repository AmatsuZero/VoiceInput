import Foundation
import VoiceInputCore
#if canImport(FoundationModels)
import FoundationModels
#endif

/// Zero-download, 100% on-device polisher powered by macOS 26/27 Apple `FoundationModels`
/// (`SystemLanguageModel.default`). Automatically checks availability and gracefully falls back
/// to `RuleBasedPolisher` if Apple Intelligence is disabled or unsupported in the current region.
public final class AppleFoundationModelPolisher: TextPolisher, @unchecked Sendable {
    public let polisherId = "apple-foundation-models"

    private let prompts: PolishPromptCatalog
    private let fallback: RuleBasedPolisher
    private let logger: DiagnosticsLogger?

    public init(
        prompts: PolishPromptCatalog = PolishPromptCatalog.loadDefault(),
        fallback: RuleBasedPolisher = RuleBasedPolisher(),
        logger: DiagnosticsLogger? = nil
    ) {
        self.prompts = prompts
        self.fallback = fallback
        self.logger = logger
    }

    public static var isAvailableOnThisMac: Bool {
        #if canImport(FoundationModels)
        if case .available = SystemLanguageModel.default.availability {
            return true
        }
        #endif
        return false
    }

    public func polish(rawText: String, mode: PolishMode, domainTerms: [String]) async throws -> String {
        guard let spec = prompts.spec(for: mode), spec.useLLM else {
            return try await fallback.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)
        }

        #if canImport(FoundationModels)
        if case .available = SystemLanguageModel.default.availability {
            var instructions = spec.systemPrompt
            if !domainTerms.isEmpty {
                instructions += "\n专有名词参考（若出现同音词请优先拼写为）：\(domainTerms.prefix(30).joined(separator: "、"))。"
            }
            let session = LanguageModelSession(instructions: instructions)
            let options = GenerationOptions(temperature: spec.temperature ?? 0.15)
            do {
                let response = try await session.respond(to: rawText, options: options)
                let cleaned = response.content.trimmingCharacters(in: .whitespacesAndNewlines)
                if !cleaned.isEmpty {
                    return cleaned
                }
            } catch {
                logger?.log(.warning, category: .polish, message: "Apple FoundationModels failed; falling back to rules", metadata: ["error": error.localizedDescription])
            }
        }
        #endif

        return try await fallback.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)
    }

    public func unloadIfPossible() async {
        // Managed automatically by macOS system daemon
    }
}
