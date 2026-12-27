import Foundation

/// Pure, zero-UI state machine coordinating dictation sessions, audio preprocessing,
/// VAD hallucination guarding, sequential ASR -> Polish orchestration, interruption recovery,
/// and non-blocking history persistence.
public actor SessionCoordinator {
    private var snapshot = CoreStateSnapshot()
    private var activeContext: DictationContext?
    private var activeSpillWriter: WAVSpillWriter?
    private var emittedCapWarning = false

    private var asrEngine: any ASREngine
    private var postProcessing: PostProcessingPipeline
    private let ringBuffer: AudioRingBuffer
    private let preprocessor: AudioPreprocessor
    private let historyStore: SQLiteHistoryStore
    private let memoryGuard: MemoryBudgetGuard
    private let syncAdapter: any SyncAdapter
    private let logger: DiagnosticsLogger
    private let spillDirectory: URL?
    private let maxDurationMs: Int
    private let warningThresholdMs: Int
    private let minInterruptionRecoverySpeechMs: Int

    private var eventContinuation: AsyncStream<CoreEvent>.Continuation?
    public nonisolated let events: AsyncStream<CoreEvent>

    public init(
        asrEngine: any ASREngine,
        postProcessing: PostProcessingPipeline = PostProcessingPipeline(),
        historyStore: SQLiteHistoryStore,
        memoryGuard: MemoryBudgetGuard,
        syncAdapter: any SyncAdapter = NoopSyncAdapter(),
        logger: DiagnosticsLogger = DiagnosticsLogger(),
        spillDirectory: URL? = nil,
        maxDurationSeconds: Int = VoiceInputCoreInfo.maxDictationDurationSeconds,
        warningBeforeCapSeconds: Int = VoiceInputCoreInfo.warningBeforeCapSeconds,
        minimumClearSpeechMs: Int = 300,
        minInterruptionRecoverySpeechMs: Int = 1000
    ) {
        self.asrEngine = asrEngine
        self.postProcessing = postProcessing
        self.ringBuffer = AudioRingBuffer(
            sampleRateHz: VoiceInputCoreInfo.sampleRateHz,
            maxDurationSeconds: maxDurationSeconds
        )
        self.preprocessor = AudioPreprocessor(
            sampleRateHz: VoiceInputCoreInfo.sampleRateHz,
            minimumClearSpeechMs: minimumClearSpeechMs
        )
        self.historyStore = historyStore
        self.memoryGuard = memoryGuard
        self.syncAdapter = syncAdapter
        self.logger = logger
        self.spillDirectory = spillDirectory
        self.maxDurationMs = max(1000, maxDurationSeconds * 1000)
        self.warningThresholdMs = max(0, (maxDurationSeconds - warningBeforeCapSeconds) * 1000)
        self.minInterruptionRecoverySpeechMs = minInterruptionRecoverySpeechMs

        var cont: AsyncStream<CoreEvent>.Continuation?
        self.events = AsyncStream<CoreEvent> { continuation in
            cont = continuation
        }
        self.eventContinuation = cont
    }

    public func currentSnapshot() -> CoreStateSnapshot {
        snapshot
    }

    public func swapEngines(asrEngine: any ASREngine, postProcessing: PostProcessingPipeline? = nil) -> Bool {
        guard snapshot.phase == .idle else {
            return false // Never interrupt active dictation
        }
        self.asrEngine = asrEngine
        if let pp = postProcessing {
            self.postProcessing = pp
        }
        logger.log(
            .info,
            category: .state,
            message: "Swapped active local inference engines",
            metadata: ["asr": asrEngine.engineId]
        )
        return true
    }

    // MARK: - Commands

    public func startDictation(_ context: DictationContext) async {
        guard snapshot.phase == .idle || snapshot.phase == .readyToInsert || snapshot.phase == .fallbackCopied || snapshot.phase == .interruptedSaved || snapshot.phase == .error else {
            return
        }

        memoryGuard.recordActivity()
        ringBuffer.reset()
        preprocessor.reset()
        emittedCapWarning = false

        let resolvedMode = historyStore.polishMode(forApp: context.targetAppBundleId) ?? context.polishMode
        let effectiveContext = DictationContext(
            sessionId: context.sessionId,
            targetAppBundleId: context.targetAppBundleId,
            targetAppPID: context.targetAppPID,
            polishMode: resolvedMode,
            denoiseMode: context.denoiseMode,
            promptHint: context.promptHint,
            triggeredByMCP: context.triggeredByMCP,
            systemVoiceIsolationActive: context.systemVoiceIsolationActive
        )
        activeContext = effectiveContext

        if let dir = spillDirectory {
            let wavURL = dir.appendingPathComponent("session-\(effectiveContext.sessionId.uuidString).wav")
            let writer = WAVSpillWriter(fileURL: wavURL)
            activeSpillWriter = writer
            if writer.didFallbackToMemory {
                emit(.storageFallbackWarning(message: "临时录音落盘失败，已自动切换纯内存暂存"))
                logger.log(
                    .warning,
                    category: .storage,
                    message: "WAV spill failed on open; running in memory-only mode",
                    sessionId: effectiveContext.sessionId,
                    metadata: ["error": writer.lastErrorDescription ?? "unknown"]
                )
            }
        } else {
            activeSpillWriter = nil
        }

        updateSnapshot(CoreStateSnapshot(
            phase: .listening,
            activeSessionId: effectiveContext.sessionId,
            polishMode: effectiveContext.polishMode,
            elapsedMs: 0,
            audioLevel: 0,
            partialText: ""
        ))

        logger.log(
            .info,
            category: .state,
            message: "Dictation started",
            sessionId: effectiveContext.sessionId,
            metadata: [
                "target_app": effectiveContext.targetAppBundleId,
                "polish_mode": effectiveContext.polishMode.rawValue,
                "denoise_mode": effectiveContext.denoiseMode.rawValue,
                "mcp": effectiveContext.triggeredByMCP ? "true" : "false"
            ]
        )
    }

    public func setPolishMode(_ mode: PolishMode, rememberForCurrentApp: Bool = true) {
        if let ctx = activeContext {
            activeContext = DictationContext(
                sessionId: ctx.sessionId,
                targetAppBundleId: ctx.targetAppBundleId,
                targetAppPID: ctx.targetAppPID,
                polishMode: mode,
                denoiseMode: ctx.denoiseMode,
                promptHint: ctx.promptHint,
                triggeredByMCP: ctx.triggeredByMCP,
                systemVoiceIsolationActive: ctx.systemVoiceIsolationActive
            )
            if rememberForCurrentApp && ctx.targetAppBundleId != "unknown" {
                historyStore.setPolishMode(mode, forApp: ctx.targetAppBundleId)
            }
        }
        updateSnapshot(CoreStateSnapshot(
            phase: snapshot.phase,
            activeSessionId: snapshot.activeSessionId,
            polishMode: mode,
            elapsedMs: snapshot.elapsedMs,
            audioLevel: snapshot.audioLevel,
            partialText: snapshot.partialText,
            lastResult: snapshot.lastResult,
            lastInterruptionReason: snapshot.lastInterruptionReason,
            capWarningSecondsRemaining: snapshot.capWarningSecondsRemaining,
            errorMessage: snapshot.errorMessage
        ))
    }

    public func updatePartialTranscript(_ text: String) {
        guard snapshot.phase == .listening, let sid = activeContext?.sessionId else { return }
        updateSnapshot(CoreStateSnapshot(
            phase: .listening,
            activeSessionId: sid,
            polishMode: snapshot.polishMode,
            elapsedMs: snapshot.elapsedMs,
            audioLevel: snapshot.audioLevel,
            partialText: text,
            capWarningSecondsRemaining: snapshot.capWarningSecondsRemaining
        ))
        emit(.partialTranscript(sessionId: sid, text: text))
    }

    /// Feeds incoming 16 kHz mono Int16 PCM frames into denoiser, VAD, RingBuffer & WAV spill.
    /// Automatically finalizes cleanly when the 10-minute hard cap is reached.
    public func appendAudioFrame(_ rawSamples: [Int16]) async {
        guard snapshot.phase == .listening, let ctx = activeContext, !rawSamples.isEmpty else { return }

        var samples = rawSamples
        let metrics = preprocessor.process(
            samples: &samples,
            mode: ctx.denoiseMode,
            systemVoiceIsolationActive: ctx.systemVoiceIsolationActive
        )

        let appendRes = ringBuffer.append(samples)
        if let writer = activeSpillWriter {
            let wasFallback = writer.didFallbackToMemory
            let ok = writer.append(samples)
            if !ok && !wasFallback {
                emit(.storageFallbackWarning(message: "磁盘写入失败，已自动改用内存暂存"))
                logger.log(
                    .warning,
                    category: .storage,
                    message: "WAV spill failed mid-recording; continuing in memory",
                    sessionId: ctx.sessionId,
                    metadata: ["error": writer.lastErrorDescription ?? "unknown"]
                )
            }
        }

        let remainingSec: Int? = appendRes.elapsedMs >= warningThresholdMs
            ? max(0, (maxDurationMs - appendRes.elapsedMs) / 1000)
            : nil

        if let rem = remainingSec, !emittedCapWarning {
            emittedCapWarning = true
            emit(.capCountdownWarning(secondsRemaining: rem))
        }

        updateSnapshot(CoreStateSnapshot(
            phase: .listening,
            activeSessionId: ctx.sessionId,
            polishMode: ctx.polishMode,
            elapsedMs: appendRes.elapsedMs,
            audioLevel: metrics.normalizedLevel,
            partialText: snapshot.partialText,
            capWarningSecondsRemaining: remainingSec
        ))
        emit(.audioMetrics(metrics))

        if appendRes.reachedHardCap || appendRes.elapsedMs >= maxDurationMs {
            logger.log(
                .info,
                category: .audio,
                message: "Reached 10-minute hard dictation cap; auto-finalizing",
                sessionId: ctx.sessionId,
                metadata: ["elapsed_ms": String(appendRes.elapsedMs)]
            )
            _ = await stopDictation()
        }
    }

    /// Stops recording, runs VAD anti-hallucination guard, then executes sequential ASR -> Polish.
    @discardableResult
    public func stopDictation() async -> DictationResult? {
        guard snapshot.phase == .listening, let ctx = activeContext else { return nil }

        let usedMemoryFallback = activeSpillWriter?.didFallbackToMemory ?? false
        let finalizedWavURL = activeSpillWriter?.finalize()
        activeSpillWriter = nil

        let pcm = ringBuffer.snapshotAll()
        let durationMs = ringBuffer.elapsedMs
        let voicedMs = preprocessor.voicedDurationMs

        // VAD anti-hallucination guard: reject pure background noise / < 0.3s speech
        guard preprocessor.hasClearSpeech else {
            if let url = finalizedWavURL {
                try? FileManager.default.removeItem(at: url)
            }
            activeContext = nil
            updateSnapshot(CoreStateSnapshot(phase: .idle, polishMode: ctx.polishMode))
            emit(.noClearSpeechDetected(sessionId: ctx.sessionId, voicedDurationMs: voicedMs))
            logger.log(
                .info,
                category: .audio,
                message: "Rejected recording due to insufficient voiced speech (VAD guard)",
                sessionId: ctx.sessionId,
                metadata: ["duration_ms": String(durationMs), "voiced_ms": String(voicedMs)]
            )
            return nil
        }

        updateSnapshot(CoreStateSnapshot(
            phase: .polishing,
            activeSessionId: ctx.sessionId,
            polishMode: ctx.polishMode,
            elapsedMs: durationMs,
            audioLevel: 0,
            partialText: snapshot.partialText
        ))

        do {
            // Sequential Step 1: ASR
            let asrOutput = try await asrEngine.transcribe(
                pcm16kMono: pcm,
                sampleRateHz: VoiceInputCoreInfo.sampleRateHz
            )
            let rawText = asrOutput.text.trimmingCharacters(in: .whitespacesAndNewlines)

            guard !rawText.isEmpty else {
                activeContext = nil
                updateSnapshot(CoreStateSnapshot(phase: .idle, polishMode: ctx.polishMode))
                emit(.noClearSpeechDetected(sessionId: ctx.sessionId, voicedDurationMs: voicedMs))
                return nil
            }

            // Sequential Step 2: Polish (auto-downgrades to RuleBasedPolisher under memory pressure)
            let dictionary = historyStore.fetchDictionaryEntries()
            let (finalText, polisherId) = await postProcessing.process(
                rawText: rawText,
                mode: ctx.polishMode,
                dictionary: dictionary,
                forceFallback: memoryGuard.shouldDowngradePolisherToRuleBased,
                logger: logger,
                sessionId: ctx.sessionId
            )

            let recordId = UUID()
            let record = DictationRecord(
                id: recordId,
                deviceId: historyStore.deviceId,
                appBundleId: ctx.targetAppBundleId,
                polishMode: ctx.polishMode,
                rawText: rawText,
                finalText: finalText,
                durationMs: durationMs,
                engineId: asrOutput.engineId,
                polisherId: polisherId,
                audioFilePath: finalizedWavURL?.path,
                needsRecovery: false
            )

            // Persist history (non-blocking for dictation delivery; falls back to JSONL/memory on failure)
            let persistedOK = historyStore.save(record: record)
            if !persistedOK {
                emit(.storageFallbackWarning(message: "历史记录写入受限，已改用应急日志暂存"))
            }
            await syncAdapter.enqueueChange(recordId: recordId)

            let result = DictationResult(
                sessionId: ctx.sessionId,
                recordId: recordId,
                rawText: rawText,
                finalText: finalText,
                polishMode: ctx.polishMode,
                durationMs: durationMs,
                voicedDurationMs: voicedMs,
                engineId: asrOutput.engineId,
                polisherId: polisherId,
                targetAppBundleId: ctx.targetAppBundleId,
                targetAppPID: ctx.targetAppPID,
                storageUsedMemoryFallback: usedMemoryFallback || !persistedOK
            )

            activeContext = nil
            memoryGuard.recordActivity()
            updateSnapshot(CoreStateSnapshot(
                phase: .readyToInsert,
                activeSessionId: nil,
                polishMode: ctx.polishMode,
                elapsedMs: durationMs,
                lastResult: result
            ))
            emit(.dictationCompleted(result))

            logger.log(
                .info,
                category: .state,
                message: "Dictation completed",
                sessionId: ctx.sessionId,
                metadata: [
                    "duration_ms": String(durationMs),
                    "voiced_ms": String(voicedMs),
                    "asr": asrOutput.engineId,
                    "polisher": polisherId,
                    "mem_fallback": result.storageUsedMemoryFallback ? "true" : "false"
                ]
            )
            return result
        } catch {
            // Preserve audio in recovery queue so user speech is never lost on ASR failure!
            let recoveryId = UUID()
            let recoveryRecord = DictationRecord(
                id: recoveryId,
                deviceId: historyStore.deviceId,
                appBundleId: ctx.targetAppBundleId,
                polishMode: ctx.polishMode,
                rawText: "",
                finalText: "",
                durationMs: durationMs,
                engineId: asrEngine.engineId,
                polisherId: "pending",
                audioFilePath: finalizedWavURL?.path,
                needsRecovery: true
            )
            _ = historyStore.save(record: recoveryRecord)
            activeContext = nil
            updateSnapshot(CoreStateSnapshot(
                phase: .error,
                polishMode: ctx.polishMode,
                errorMessage: error.localizedDescription
            ))
            emit(.error(code: "asr_failed", message: error.localizedDescription, recoverable: true))
            logger.log(
                .error,
                category: .asr,
                message: "ASR transcription failed; saved to recovery",
                sessionId: ctx.sessionId,
                metadata: ["error": error.localizedDescription, "recovery_id": recoveryId.uuidString]
            )
            return nil
        }
    }

    public func cancelDictation() {
        let wavURL = activeSpillWriter?.finalize()
        activeSpillWriter = nil
        if let url = wavURL {
            try? FileManager.default.removeItem(at: url)
        }
        let sid = activeContext?.sessionId
        let mode = activeContext?.polishMode ?? snapshot.polishMode
        activeContext = nil
        ringBuffer.reset()
        preprocessor.reset()
        updateSnapshot(CoreStateSnapshot(phase: .idle, polishMode: mode))
        logger.log(.info, category: .state, message: "Dictation cancelled by user", sessionId: sid)
    }

    /// Handles incoming calls (CallKit), WeChat/Meeting mic preemption, audio route loss, or sleep/lock.
    /// Immediately stops capture, preserves >= 1.0s speech to recovery, and NEVER auto-pastes.
    public func handleInterruption(_ reason: InterruptionReason) {
        guard snapshot.phase == .listening, let ctx = activeContext else { return }

        let finalizedURL = activeSpillWriter?.finalize()
        activeSpillWriter = nil
        let durationMs = ringBuffer.elapsedMs
        let voicedMs = preprocessor.voicedDurationMs
        activeContext = nil

        if voicedMs >= minInterruptionRecoverySpeechMs {
            let recordId = UUID()
            let recoveryRecord = DictationRecord(
                id: recordId,
                deviceId: historyStore.deviceId,
                appBundleId: ctx.targetAppBundleId,
                polishMode: ctx.polishMode,
                rawText: "",
                finalText: "",
                durationMs: durationMs,
                engineId: asrEngine.engineId,
                polisherId: "pending",
                audioFilePath: finalizedURL?.path,
                needsRecovery: true
            )
            _ = historyStore.save(record: recoveryRecord)
            updateSnapshot(CoreStateSnapshot(
                phase: .interruptedSaved,
                polishMode: ctx.polishMode,
                elapsedMs: durationMs,
                lastInterruptionReason: reason
            ))
            emit(.interruptedAndSaved(recordId: recordId, reason: reason, voicedDurationMs: voicedMs))
            logger.log(
                .warning,
                category: .interruption,
                message: "Dictation interrupted; speech saved to recovery without pasting",
                sessionId: ctx.sessionId,
                metadata: ["reason": reason.rawValue, "voiced_ms": String(voicedMs)]
            )
        } else {
            if let url = finalizedURL {
                try? FileManager.default.removeItem(at: url)
            }
            updateSnapshot(CoreStateSnapshot(
                phase: .idle,
                polishMode: ctx.polishMode,
                lastInterruptionReason: reason
            ))
            logger.log(
                .info,
                category: .interruption,
                message: "Dictation interrupted before 1s speech; discarded safely",
                sessionId: ctx.sessionId,
                metadata: ["reason": reason.rawValue, "voiced_ms": String(voicedMs)]
            )
        }
    }

    /// Re-runs ASR + Polish on a saved interruption/failure recovery record.
    public func retryRecovery(recordId: UUID) async -> DictationResult? {
        guard let pending = historyStore.fetchPendingRecoveries().first(where: { $0.id == recordId }),
              let path = pending.audioFilePath else {
            return nil
        }

        let url = URL(fileURLWithPath: path)
        guard let pcm = try? WAVSpillWriter.readPCM16(from: url), !pcm.isEmpty else {
            return nil
        }

        do {
            let asrOutput = try await asrEngine.transcribe(
                pcm16kMono: pcm,
                sampleRateHz: VoiceInputCoreInfo.sampleRateHz
            )
            let dictionary = historyStore.fetchDictionaryEntries()
            let (finalText, polisherId) = await postProcessing.process(
                rawText: asrOutput.text,
                mode: pending.polishMode,
                dictionary: dictionary,
                forceFallback: memoryGuard.shouldDowngradePolisherToRuleBased,
                logger: logger
            )

            var updated = pending
            updated.rawText = asrOutput.text
            updated.finalText = finalText
            updated.needsRecovery = false
            updated.updatedAt = Date()
            _ = historyStore.save(record: updated)

            let result = DictationResult(
                sessionId: UUID(),
                recordId: updated.id,
                rawText: asrOutput.text,
                finalText: finalText,
                polishMode: updated.polishMode,
                durationMs: updated.durationMs,
                voicedDurationMs: updated.durationMs,
                engineId: asrOutput.engineId,
                polisherId: polisherId,
                targetAppBundleId: updated.appBundleId,
                targetAppPID: 0,
                storageUsedMemoryFallback: historyStore.isDegraded
            )
            emit(.dictationCompleted(result))
            return result
        } catch {
            emit(.error(code: "recovery_failed", message: error.localizedDescription, recoverable: true))
            return nil
        }
    }

    public func markFallbackCopied() {
        updateSnapshot(CoreStateSnapshot(
            phase: .fallbackCopied,
            polishMode: snapshot.polishMode,
            elapsedMs: snapshot.elapsedMs,
            lastResult: snapshot.lastResult
        ))
    }

    public func returnToIdle() {
        updateSnapshot(CoreStateSnapshot(
            phase: .idle,
            polishMode: snapshot.polishMode,
            lastResult: snapshot.lastResult
        ))
    }

    private func updateSnapshot(_ newSnapshot: CoreStateSnapshot) {
        snapshot = newSnapshot
        emit(.stateChanged(newSnapshot))
    }

    private func emit(_ event: CoreEvent) {
        eventContinuation?.yield(event)
    }
}
