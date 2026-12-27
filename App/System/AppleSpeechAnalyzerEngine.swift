import AVFoundation
import Foundation
import Speech
import VoiceInputCore

public enum NativeSpeechAssetState: String, Sendable {
    case installed
    case downloadable
    case downloading
    case unsupported
}

/// Strictly on-device Apple `SpeechAnalyzer` + `SpeechTranscriber` ASR backend (macOS 26+, Apple Silicon).
/// Never falls back to legacy cloud-capable `SFSpeechRecognizer`.
public final class AppleSpeechAnalyzerEngine: ASREngine, @unchecked Sendable {
    public let engineId = "apple-speech-analyzer"
    public let supportsStreamingPartial = true

    private let preferredLocale: Locale
    private let logger: DiagnosticsLogger?

    public init(
        locale: Locale = Locale(identifier: "zh-CN"),
        logger: DiagnosticsLogger? = nil
    ) {
        self.preferredLocale = locale
        self.logger = logger
    }

    public func resolvedLocale() async -> Locale {
        if let exact = await SpeechTranscriber.supportedLocale(equivalentTo: preferredLocale) {
            return exact
        }
        if let zh = await SpeechTranscriber.supportedLocale(equivalentTo: Locale(identifier: "zh_Hans_CN")) {
            return zh
        }
        if let en = await SpeechTranscriber.supportedLocale(equivalentTo: Locale(identifier: "en_US")) {
            return en
        }
        return preferredLocale
    }

    public func checkAssetState() async -> NativeSpeechAssetState {
        guard SpeechTranscriber.isAvailable else { return .unsupported }
        let locale = await resolvedLocale()
        let transcriber = SpeechTranscriber(locale: locale, preset: .transcription)
        let status = await AssetInventory.status(forModules: [transcriber])
        switch status {
        case .installed: return .installed
        case .downloading: return .downloading
        case .supported: return .downloadable
        case .unsupported: return .unsupported
        @unknown default: return .unsupported
        }
    }

    /// Triggers the one-time system offline speech asset installation if not already preinstalled.
    public func ensureAssetInstalled(
        onProgress: (@Sendable (Double) -> Void)? = nil
    ) async throws -> NativeSpeechAssetState {
        guard SpeechTranscriber.isAvailable else { return .unsupported }
        let locale = await resolvedLocale()
        let transcriber = SpeechTranscriber(locale: locale, preset: .transcription)
        let status = await AssetInventory.status(forModules: [transcriber])
        if status == .installed {
            onProgress?(1.0)
            return .installed
        }
        if let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
            let progress = request.progress
            let observer = Task {
                while !Task.isCancelled && !progress.isFinished {
                    onProgress?(progress.fractionCompleted)
                    try? await Task.sleep(for: .milliseconds(200))
                }
            }
            defer { observer.cancel() }
            try await request.downloadAndInstall()
            onProgress?(1.0)
            return .installed
        }
        return await checkAssetState()
    }

    public func transcribe(pcm16kMono: [Int16], sampleRateHz: Int32) async throws -> ASRTranscriptionOutput {
        guard SpeechTranscriber.isAvailable else {
            throw NSError(
                domain: "VoiceInput.SpeechAnalyzer",
                code: 1001,
                userInfo: [NSLocalizedDescriptionKey: "当前设备不支持 Apple 端侧 SpeechAnalyzer"]
            )
        }
        guard !pcm16kMono.isEmpty else {
            return ASRTranscriptionOutput(text: "", engineId: engineId)
        }

        let locale = await resolvedLocale()
        let transcriber = SpeechTranscriber(locale: locale, preset: .transcription)
        let assetStatus = await AssetInventory.status(forModules: [transcriber])
        if assetStatus != .installed {
            logger?.log(
                .warning,
                category: .asr,
                message: "Native SpeechAnalyzer asset not yet installed",
                metadata: ["locale": locale.identifier, "status": "\(assetStatus)"]
            )
            if assetStatus == .supported {
                _ = try await ensureAssetInstalled()
            } else {
                throw NSError(
                    domain: "VoiceInput.SpeechAnalyzer",
                    code: 1002,
                    userInfo: [NSLocalizedDescriptionKey: "系统端侧语音包尚未就绪，请先在引导页或设置中准备离线语言包"]
                )
            }
        }

        guard let sourceFormat = AVAudioFormat(
            commonFormat: .pcmFormatInt16,
            sampleRate: Double(sampleRateHz),
            channels: 1,
            interleaved: true
        ) else {
            throw NSError(domain: "VoiceInput.SpeechAnalyzer", code: 1003, userInfo: nil)
        }

        guard let sourceBuffer = AVAudioPCMBuffer(
            pcmFormat: sourceFormat,
            frameCapacity: AVAudioFrameCount(pcm16kMono.count)
        ) else {
            throw NSError(domain: "VoiceInput.SpeechAnalyzer", code: 1004, userInfo: nil)
        }
        sourceBuffer.frameLength = AVAudioFrameCount(pcm16kMono.count)
        if let channelData = sourceBuffer.int16ChannelData {
            pcm16kMono.withUnsafeBufferPointer { src in
                if let base = src.baseAddress {
                    channelData[0].update(from: base, count: pcm16kMono.count)
                }
            }
        }

        let targetFormat = await SpeechAnalyzer.bestAvailableAudioFormat(
            compatibleWith: [transcriber],
            considering: sourceFormat
        ) ?? sourceFormat

        let analyzerBuffer = try convertBuffer(sourceBuffer, to: targetFormat)
        let analyzer = SpeechAnalyzer(modules: [transcriber])
        try await analyzer.prepareToAnalyze(in: targetFormat)

        let collector = Task<String, Error> {
            var segments: [String] = []
            for try await result in transcriber.results {
                let piece = String(result.text.characters).trimmingCharacters(in: .whitespacesAndNewlines)
                if !piece.isEmpty {
                    segments.append(piece)
                }
            }
            return segments.joined()
        }

        let inputStream = AsyncStream<AnalyzerInput> { continuation in
            continuation.yield(AnalyzerInput(buffer: analyzerBuffer))
            continuation.finish()
        }

        _ = try await analyzer.analyzeSequence(inputStream)
        try await analyzer.finalizeAndFinishThroughEndOfInput()
        let text = try await collector.value

        return ASRTranscriptionOutput(text: text, engineId: engineId)
    }

    public func unloadIfPossible() async {
        // SpeechAnalyzer runs in system-managed XPC/ANE lifecycle; nothing resident to hold.
    }

    private func convertBuffer(_ input: AVAudioPCMBuffer, to targetFormat: AVAudioFormat) throws -> AVAudioPCMBuffer {
        if input.format == targetFormat {
            return input
        }
        guard let converter = AVAudioConverter(from: input.format, to: targetFormat) else {
            return input
        }
        let ratio = targetFormat.sampleRate / input.format.sampleRate
        let outFrames = AVAudioFrameCount(ceil(Double(input.frameLength) * ratio)) + 64
        guard let outBuffer = AVAudioPCMBuffer(pcmFormat: targetFormat, frameCapacity: outFrames) else {
            return input
        }

        final class FeedState: @unchecked Sendable { var fed = false }
        let state = FeedState()
        var convError: NSError?
        converter.convert(to: outBuffer, error: &convError) { _, outStatus in
            if state.fed {
                outStatus.pointee = .endOfStream
                return nil
            }
            state.fed = true
            outStatus.pointee = .haveData
            return input
        }
        if let err = convError {
            throw err
        }
        return outBuffer
    }
}
