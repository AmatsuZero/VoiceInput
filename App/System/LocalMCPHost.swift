import AVFoundation
import Foundation
import VoiceInputCore
import VoiceInputMCP

public enum LocalMCPHostError: Error, LocalizedError {
    case dictationBusy
    case dictationTimedOutOrCancelled
    case audioFileDecodeFailed(String)
    case diagnosticsExportFailed

    public var errorDescription: String? {
        switch self {
        case .dictationBusy: return "VoiceInput 当前正在听写中，请稍后再试"
        case .dictationTimedOutOrCancelled: return "语音采集已取消或未检测到有效人声"
        case .audioFileDecodeFailed(let reason): return "音频文件解码失败：\(reason)"
        case .diagnosticsExportFailed: return "诊断日志包导出失败"
        }
    }
}

/// Hosts the local `0600` Unix Domain Socket MCP Server inside `VoiceInput.app`.
/// Opt-in only (default OFF). Forces Dynamic Island + animated tray visibility on any capture.
public final class LocalMCPHost: MCPBackendDelegate, @unchecked Sendable {
    private let controller: AppController
    private var server: LocalMCPUnixServer?
    private let lock = NSLock()

    public init(controller: AppController) {
        self.controller = controller
    }

    public func setEnabled(_ enabled: Bool) {
        lock.lock()
        defer { lock.unlock() }

        if enabled {
            guard server == nil else { return }
            let router = MCPProtocolRouter(delegate: self)
            let srv = LocalMCPUnixServer(router: router)
            do {
                try srv.start()
                self.server = srv
                Task { @MainActor in
                    self.controller.logger.log(.info, category: .mcp, message: "Local MCP Unix socket started", metadata: ["socket": srv.socketURL.lastPathComponent])
                }
            } catch {
                Task { @MainActor in
                    self.controller.logger.log(.error, category: .mcp, message: "Failed to start local MCP socket", metadata: ["error": error.localizedDescription])
                }
            }
        } else {
            server?.stop()
            server = nil
            Task { @MainActor in
                self.controller.logger.log(.info, category: .mcp, message: "Local MCP Unix socket stopped")
            }
        }
    }

    // MARK: - MCPBackendDelegate

    public func captureDictation(polishMode: PolishMode?, timeoutSeconds: Double, promptHint: String?) async throws -> DictationResult {
        let initialRecordId = await MainActor.run { controller.snapshot.lastResult?.recordId }
        let busy = await MainActor.run { controller.snapshot.phase != .idle }
        guard !busy else { throw LocalMCPHostError.dictationBusy }

        await MainActor.run {
            if let mode = polishMode {
                controller.setPolishMode(mode)
            }
            // Anti-covert-recording guarantee: triggeredByMCP = true ALWAYS shows Dynamic Island + Tray wave
            controller.startDictation(promptHint: promptHint, triggeredByMCP: true)
        }

        let deadline = Date().addingTimeInterval(timeoutSeconds)
        while Date() < deadline {
            try await Task.sleep(for: .milliseconds(250))
            let state = await MainActor.run { (controller.snapshot.phase, controller.snapshot.lastResult) }
            if let res = state.1, res.recordId != initialRecordId,
               state.0 == .readyToInsert || state.0 == .fallbackCopied || state.0 == .idle {
                return res
            }
            if state.0 == .interruptedSaved || state.0 == .error {
                throw LocalMCPHostError.dictationTimedOutOrCancelled
            }
        }

        // Timeout reached: auto-stop and wait up to 8s for finalization
        await MainActor.run { controller.stopDictation() }
        let finalizeDeadline = Date().addingTimeInterval(8.0)
        while Date() < finalizeDeadline {
            try await Task.sleep(for: .milliseconds(200))
            if let res = await MainActor.run(body: { controller.snapshot.lastResult }), res.recordId != initialRecordId {
                return res
            }
        }
        throw LocalMCPHostError.dictationTimedOutOrCancelled
    }

    public func transcribeAudioFile(path: String, polishMode: PolishMode?) async throws -> DictationResult {
        let url = URL(fileURLWithPath: path)
        let pcm16k = try Self.loadAudioFileAs16kMonoInt16(url: url)
        let mode = await MainActor.run { polishMode ?? controller.snapshot.polishMode }

        let asrOutput = try await controller.nativeASREngine.transcribe(pcm16kMono: pcm16k, sampleRateHz: 16_000)
        let dict = await MainActor.run { controller.historyStore.fetchDictionaryEntries() }
        let pipeline = PostProcessingPipeline(primaryPolisher: RuleBasedPolisher())
        let processed = await pipeline.process(rawText: asrOutput.text, mode: mode, dictionary: dict, forceFallback: false)

        let durationMs = Int((Double(pcm16k.count) / 16.0).rounded())
        let record = DictationRecord(
            deviceId: controller.historyStore.deviceId,
            appBundleId: "mcp.file_transcribe",
            polishMode: mode,
            rawText: asrOutput.text,
            finalText: processed.finalText,
            durationMs: durationMs,
            engineId: controller.nativeASREngine.engineId,
            polisherId: processed.polisherId
        )
        let saved = controller.historyStore.save(record: record)
        await MainActor.run { controller.refreshLocalData() }

        return DictationResult(
            sessionId: UUID(),
            recordId: record.id,
            rawText: asrOutput.text,
            finalText: processed.finalText,
            polishMode: mode,
            durationMs: durationMs,
            voicedDurationMs: durationMs,
            engineId: controller.nativeASREngine.engineId,
            polisherId: processed.polisherId,
            targetAppBundleId: "mcp.file_transcribe",
            targetAppPID: 0,
            storageUsedMemoryFallback: !saved
        )
    }

    public func polishText(text: String, mode: PolishMode) async throws -> (finalText: String, polisherId: String) {
        let dict = await MainActor.run { controller.historyStore.fetchDictionaryEntries() }
        let pipeline = PostProcessingPipeline(primaryPolisher: RuleBasedPolisher())
        let output = await pipeline.process(rawText: text, mode: mode, dictionary: dict, forceFallback: false)
        return (output.finalText, output.polisherId)
    }

    public func getRecentHistory(limit: Int, appBundleId: String?, query: String?) async -> [DictationRecord] {
        controller.historyStore.fetchRecent(limit: limit, appBundleId: appBundleId, query: query)
    }

    public func getDictionary() async -> [DictionaryEntry] {
        controller.historyStore.fetchDictionaryEntries()
    }

    public func upsertDictionaryTerm(term: String, aliases: [String]) async -> Bool {
        let entry = DictionaryEntry(term: term, aliases: aliases, deviceId: controller.historyStore.deviceId)
        let ok = controller.historyStore.upsertDictionaryEntry(entry)
        await MainActor.run { controller.refreshLocalData() }
        return ok
    }

    public func deleteDictionaryTerm(term: String) async {
        controller.historyStore.deleteDictionaryTerm(term)
        await MainActor.run { controller.refreshLocalData() }
    }

    public func getStatus() async -> MCPStatusSnapshot {
        await MainActor.run {
            MCPStatusSnapshot(
                appVersion: VoiceInputCoreInfo.version,
                phase: controller.snapshot.phase.rawValue,
                activeASREngine: controller.nativeASREngine.engineId,
                activePolisher: controller.selectedPolisherBackendId,
                activeMicrophone: controller.audioDeviceManager.activeDeviceName,
                polishMode: controller.snapshot.polishMode.rawValue,
                memoryFootprintMB: (MemoryBudgetGuard.currentProcessFootprintMB() * 10).rounded() / 10,
                memoryTier: controller.memoryGuard.recommendedTier.rawValue,
                memoryPressure: controller.memoryGuard.pressureLevel.rawValue,
                pendingRecoveryCount: controller.pendingRecoveries.count
            )
        }
    }

    public func exportDiagnostics(outputDir: String?) async throws -> String {
        let summary = await MainActor.run { controller.buildDiagnosticsSummary() }
        let dirURL: URL
        if let dir = outputDir, !dir.isEmpty {
            dirURL = URL(fileURLWithPath: dir, isDirectory: true)
        } else {
            dirURL = FileManager.default.temporaryDirectory
        }
        try FileManager.default.createDirectory(at: dirURL, withIntermediateDirectories: true)
        let timestamp = ISO8601DateFormatter().string(from: Date()).replacingOccurrences(of: ":", with: "-")
        let dest = dirURL.appendingPathComponent("VoiceInput-Diagnostics-\(timestamp).zip")
        try controller.diagnosticsExporter.createZip(at: dest, logger: controller.logger, summary: summary)
        return dest.path
    }

    public func latestDiagnosticsSummaryJSON() async -> String {
        let summary = await MainActor.run { controller.buildDiagnosticsSummary() }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        guard let data = try? encoder.encode(summary), let str = String(data: data, encoding: .utf8) else {
            return "{}"
        }
        return str
    }

    // MARK: - Audio File Decoding Helper

    private static func loadAudioFileAs16kMonoInt16(url: URL) throws -> [Int16] {
        guard FileManager.default.fileExists(atPath: url.path) else {
            throw LocalMCPHostError.audioFileDecodeFailed("文件不存在: \(url.path)")
        }
        let file = try AVAudioFile(forReading: url)
        let srcFormat = file.processingFormat
        guard let dstFormat = AVAudioFormat(
            commonFormat: .pcmFormatInt16,
            sampleRate: 16_000,
            channels: 1,
            interleaved: true
        ), let converter = AVAudioConverter(from: srcFormat, to: dstFormat) else {
            throw LocalMCPHostError.audioFileDecodeFailed("无法创建 16kHz 单声道转换器")
        }

        let frameCap = AVAudioFrameCount(max(1, file.length))
        guard let srcBuf = AVAudioPCMBuffer(pcmFormat: srcFormat, frameCapacity: frameCap) else {
            throw LocalMCPHostError.audioFileDecodeFailed("无法分配音频缓冲")
        }
        try file.read(into: srcBuf)

        let ratio = 16_000.0 / srcFormat.sampleRate
        let outCap = AVAudioFrameCount(Double(srcBuf.frameLength) * ratio) + 1024
        guard let outBuf = AVAudioPCMBuffer(pcmFormat: dstFormat, frameCapacity: outCap) else {
            throw LocalMCPHostError.audioFileDecodeFailed("无法分配输出缓冲")
        }

        var fed = false
        var convError: NSError?
        converter.convert(to: outBuf, error: &convError) { _, outStatus in
            if fed {
                outStatus.pointee = .endOfStream
                return nil
            }
            fed = true
            outStatus.pointee = .haveData
            return srcBuf
        }
        if let err = convError {
            throw LocalMCPHostError.audioFileDecodeFailed(err.localizedDescription)
        }
        guard let ptr = outBuf.int16ChannelData?[0] else {
            return []
        }
        return Array(UnsafeBufferPointer(start: ptr, count: Int(outBuf.frameLength)))
    }
}
