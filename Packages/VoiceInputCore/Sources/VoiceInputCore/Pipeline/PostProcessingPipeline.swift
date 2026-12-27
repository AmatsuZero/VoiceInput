import Foundation

public struct PolishPromptSpec: Codable, Sendable, Equatable {
    public let displayName: String
    public let description: String
    public let useLLM: Bool
    public let temperature: Double?
    public let maxTokensRatio: Double?
    public let systemPrompt: String
}

public struct PolishPromptCatalog: Codable, Sendable, Equatable {
    public let version: String
    public let modes: [String: PolishPromptSpec]

    public static func load(from url: URL) throws -> PolishPromptCatalog {
        let data = try Data(contentsOf: url)
        return try JSONDecoder().decode(PolishPromptCatalog.self, from: data)
    }

    public func spec(for mode: PolishMode) -> PolishPromptSpec? {
        modes[mode.rawValue]
    }

    public static func loadDefault() -> PolishPromptCatalog {
        if let bundleURL = Bundle.main.url(forResource: "polish-modes", withExtension: "json", subdirectory: "Prompts")
            ?? Bundle.main.url(forResource: "polish-modes", withExtension: "json"),
           let loaded = try? load(from: bundleURL) {
            return loaded
        }
        return builtinDefault
    }

    public static let builtinDefault = PolishPromptCatalog(
        version: "1.0.0",
        modes: [
            PolishMode.raw.rawValue: PolishPromptSpec(
                displayName: "原样转写",
                description: "保留原始口语表达，仅做基本标点与中英混排规范",
                useLLM: false,
                temperature: nil,
                maxTokensRatio: nil,
                systemPrompt: ""
            ),
            PolishMode.lightCleanup.rawValue: PolishPromptSpec(
                displayName: "轻度去口癖",
                description: "去除嗯、啊、那个等口头禅和明显卡顿重复，保留原本说话语气与全部事实",
                useLLM: true,
                temperature: 0.1,
                maxTokensRatio: 1.25,
                systemPrompt: "你是一个本地语音输入整理助手。请将用户的口语转写文本做轻度清洗：1) 去除“嗯、啊、呃、那个、就是说、然后呢”等无意义口头禅和卡顿重复；2) 若说话者中途改口，仅保留最终确认的意思；3) 保留原有人称、语气和全部事实细节，严禁擅自扩写、解释或回答问题；4) 只输出整理后的纯文本，不要任何前缀、引号或说明。"
            ),
            PolishMode.written.rawValue: PolishPromptSpec(
                displayName: "书面整理",
                description: "整理成通顺、简洁、适合微信/邮件/文档直接发送的书面表达",
                useLLM: true,
                temperature: 0.15,
                maxTokensRatio: 1.3,
                systemPrompt: "你是一个本地语音输入书面化整理助手。请将用户的口语转写整理为自然、清晰、适合直接发送的书面中文（保留中英混排专有名词）：1) 去除口头禅、重复和冗余连接词；2) 理顺语序与标点，若说话者自我更正则只保留最终决定；3) 严格忠于原意，严禁杜撰信息、严禁把陈述句当成提问去回答；4) 只输出整理后的最终文本，不要输出任何解释或标题。"
            )
        ]
    )
}

/// Applies canonical personal-dictionary term normalization (e.g. aliases -> "VoiceInput", "CoreML").
public struct PersonalDictionaryApplier: Sendable {
    public init() {}

    public func apply(to text: String, entries: [DictionaryEntry]) -> String {
        guard !text.isEmpty, !entries.isEmpty else { return text }
        var result = text
        for entry in entries where entry.deletedAt == nil {
            let canonical = entry.term.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !canonical.isEmpty else { continue }
            for rawAlias in entry.aliases {
                let alias = rawAlias.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !alias.isEmpty, alias != canonical else { continue }
                let isASCII = alias.unicodeScalars.allSatisfy { $0.isASCII }
                if isASCII {
                    let pattern = "(?i)\\b" + NSRegularExpression.escapedPattern(for: alias) + "\\b"
                    if let regex = try? NSRegularExpression(pattern: pattern) {
                        let range = NSRange(result.startIndex..., in: result)
                        result = regex.stringByReplacingMatches(
                            in: result,
                            range: range,
                            withTemplate: NSRegularExpression.escapedTemplate(for: canonical)
                        )
                    }
                } else {
                    result = result.replacingOccurrences(of: alias, with: canonical)
                }
            }
        }
        return result
    }
}

/// Zero-memory, sub-millisecond deterministic fallback polisher.
public struct RuleBasedPolisher: TextPolisher {
    public let polisherId = "rule-based-v1"

    public init() {}

    public func polish(rawText: String, mode: PolishMode, domainTerms: [String]) async throws -> String {
        let trimmed = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }

        var text = normalizeWhitespaceAndMixedSpacing(trimmed)

        switch mode {
        case .raw:
            return text
        case .lightCleanup:
            text = stripLeadingAndPauseFillers(text)
            text = collapseImmediateChineseStutters(text)
            text = tidyChinesePunctuation(text)
            return text
        case .written:
            text = stripLeadingAndPauseFillers(text)
            text = resolveSimpleSelfCorrections(text)
            text = collapseImmediateChineseStutters(text)
            text = tidyChinesePunctuation(text)
            text = ensureTerminalPunctuationIfSentence(text)
            return text
        }
    }

    public func unloadIfPossible() async {}

    private func normalizeWhitespaceAndMixedSpacing(_ input: String) -> String {
        var s = input.replacingOccurrences(of: "\\s+", with: " ", options: .regularExpression)
        // Insert a clean space between CJK ideographs and ASCII letters/numbers
        s = s.replacingOccurrences(
            of: "([\\p{Han}])([A-Za-z0-9])",
            with: "$1 $2",
            options: .regularExpression
        )
        s = s.replacingOccurrences(
            of: "([A-Za-z0-9])([\\p{Han}])",
            with: "$1 $2",
            options: .regularExpression
        )
        return s.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func stripLeadingAndPauseFillers(_ input: String) -> String {
        var s = input
        // Remove leading spoken fillers ("嗯那个", "呃，就是说", "啊，")
        let leadingPattern = "^(?:(?:嗯+|呃+|啊+|那个|就是说|然后呢|其实吧)[，,、。\\s]*)+"
        s = s.replacingOccurrences(of: leadingPattern, with: "", options: .regularExpression)
        // Remove mid-sentence pure hesitation interjections bounded by punctuation
        let midPattern = "([，,。！？])(?:嗯+|呃+|啊+|那个|就是说)[，,、\\s]*"
        s = s.replacingOccurrences(of: midPattern, with: "$1", options: .regularExpression)
        return s.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func resolveSimpleSelfCorrections(_ input: String) -> String {
        // Handles classic spoken self-repair like "三点，哦不对改四点" or "周二不对是周三"
        let pattern = "[^，,。！？；]{1,8}[，,\\s]*(?:哦|啊)?(?:不对|不是|说错了)[，,\\s]*(?:改|是|换成)?"
        return input.replacingOccurrences(of: pattern, with: "", options: .regularExpression)
    }

    private func collapseImmediateChineseStutters(_ input: String) -> String {
        // Collapse repeated 2-char phrases like "我们我们" or "这个这个"
        let pattern = "([\\p{Han}]{2})\\1+"
        return input.replacingOccurrences(of: pattern, with: "$1", options: .regularExpression)
    }

    private func tidyChinesePunctuation(_ input: String) -> String {
        var s = input
        s = s.replacingOccurrences(of: "([\\p{Han}]),", with: "$1，", options: .regularExpression)
        s = s.replacingOccurrences(of: "[，,]{2,}", with: "，", options: .regularExpression)
        s = s.replacingOccurrences(of: "^[，,、；;\\s]+", with: "", options: .regularExpression)
        return s.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func ensureTerminalPunctuationIfSentence(_ input: String) -> String {
        guard input.count >= 8 else { return input }
        let terminalSet = CharacterSet(charactersIn: "。！？.!?")
        if let last = input.unicodeScalars.last, terminalSet.contains(last) {
            return input
        }
        let hasHan = input.range(of: "\\p{Han}", options: .regularExpression) != nil
        return hasHan ? input + "。" : input
    }
}

/// Orchestrates polishing with automatic pressure/error fallback to `RuleBasedPolisher`
/// plus personal dictionary enforcement.
public struct PostProcessingPipeline: Sendable {
    public let primaryPolisher: any TextPolisher
    public let fallbackPolisher: RuleBasedPolisher
    public let dictionaryApplier: PersonalDictionaryApplier

    public init(
        primaryPolisher: any TextPolisher = RuleBasedPolisher(),
        fallbackPolisher: RuleBasedPolisher = RuleBasedPolisher(),
        dictionaryApplier: PersonalDictionaryApplier = PersonalDictionaryApplier()
    ) {
        self.primaryPolisher = primaryPolisher
        self.fallbackPolisher = fallbackPolisher
        self.dictionaryApplier = dictionaryApplier
    }

    public func process(
        rawText: String,
        mode: PolishMode,
        dictionary: [DictionaryEntry],
        forceFallback: Bool,
        logger: DiagnosticsLogger? = nil,
        sessionId: UUID? = nil
    ) async -> (finalText: String, polisherId: String) {
        let domainTerms = dictionary.filter { $0.deletedAt == nil }.map(\.term)
        let activePolisher: any TextPolisher = (forceFallback || mode == .raw) ? fallbackPolisher : primaryPolisher

        var polished: String
        var usedPolisherId: String

        do {
            let candidate = try await activePolisher.polish(
                rawText: rawText,
                mode: mode,
                domainTerms: domainTerms
            ).trimmingCharacters(in: .whitespacesAndNewlines)

            // Guard against empty output or runaway LLM expansion (> 2.2x original length + 20 chars)
            if candidate.isEmpty || candidate.count > max(40, Int(Double(rawText.count) * 2.2) + 20) {
                logger?.log(
                    .warning,
                    category: .polish,
                    message: "Primary polisher output failed sanity guard; downgrading to rule-based",
                    sessionId: sessionId,
                    metadata: ["polisher": activePolisher.polisherId]
                )
                polished = (try? await fallbackPolisher.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)) ?? rawText
                usedPolisherId = fallbackPolisher.polisherId
            } else {
                polished = candidate
                usedPolisherId = activePolisher.polisherId
            }
        } catch {
            logger?.log(
                .warning,
                category: .polish,
                message: "Primary polisher failed; downgraded to rule-based",
                sessionId: sessionId,
                metadata: ["polisher": activePolisher.polisherId, "error": error.localizedDescription]
            )
            polished = (try? await fallbackPolisher.polish(rawText: rawText, mode: mode, domainTerms: domainTerms)) ?? rawText
            usedPolisherId = fallbackPolisher.polisherId
        }

        let normalized = dictionaryApplier.apply(to: polished, entries: dictionary)
        return (normalized, usedPolisherId)
    }
}
