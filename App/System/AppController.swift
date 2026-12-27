import AppKit
import Foundation
import VoiceInputCore
import VoiceInputMLX

/// Top-level macOS shell orchestrator bridging `VoiceInputCore.SessionCoordinator`
/// with native audio capture, Carbon hotkeys, macOS 27.3 insertion, interruption handling,
/// and UI views (Dynamic Island, Animated Tray, Onboarding, Settings).
@MainActor
public final class AppController: ObservableObject {
    @Published public private(set) var snapshot = CoreStateSnapshot()
    @Published public private(set) var recentHistory: [DictationRecord] = []
    @Published public private(set) var pendingRecoveries: [DictationRecord] = []
    @Published public private(set) var dictionaryEntries: [DictionaryEntry] = []
    @Published public private(set) var activeTargetAppName: String = "当前应用"
    @Published public private(set) var activeTargetAppBundleId: String = "unknown"
    @Published public private(set) var activeSessionTriggeredByMCP: Bool = false
    @Published public private(set) var nativeAssetState: NativeSpeechAssetState = .installed
    @Published public private(set) var storageWarningBanner: String?
    @Published public private(set) var lastExportedDiagnosticsURL: URL?
    @Published public var denoiseMode: DenoiseMode = .auto
    @Published public var rememberModePerApp: Bool = true
    @Published public var mcpEnabled: Bool = UserDefaults.standard.bool(forKey: "voiceinput.mcpEnabled") {
        didSet {
            UserDefaults.standard.set(mcpEnabled, forKey: "voiceinput.mcpEnabled")
            onMCPToggleChanged?(mcpEnabled)
        }
    }
    @Published public private(set) var isMicTesting: Bool = false
    @Published public private(set) var micTestLevel: Float = 0.0
    @Published public var selectedASRBackendId: String = "apple-speech-analyzer" {
        didSet { applySelectedBackends() }
    }
    @Published public var selectedPolisherBackendId: String = AppleFoundationModelPolisher.isAvailableOnThisMac ? "apple-foundation-models" : "rule-based-v1" {
        didSet { applySelectedBackends() }
    }

    public var onMCPToggleChanged: ((Bool) -> Void)?
    public var onOpenSettings: ((Int) -> Void)?
    public var onOpenOnboarding: (() -> Void)?

    private let micTestEngine = AudioCaptureEngine()

    public let logger: DiagnosticsLogger
    public let historyStore: SQLiteHistoryStore
    public let memoryGuard: MemoryBudgetGuard
    public let coordinator: SessionCoordinator
    public let nativeASREngine: AppleSpeechAnalyzerEngine
    public let modelRegistry: ModelRegistry
    public let switchableASR: SwitchableASREngine
    public let switchablePolisher: SwitchablePolisher
    public let appleFoundationPolisher: AppleFoundationModelPolisher
    public let mlxASREngine: MLXChineseASREngine
    public let mlxPolisher: MLXLLMPolisher
    public let audioDeviceManager: AudioDeviceManager
    public let captureEngine: AudioCaptureEngine
    public let hotkeyAdapter: HotkeyAdapter
    public let insertionAdapter: TextInsertionAdapter
    public let interruptionMonitor: InterruptionMonitor
    public let permissionInspector: PermissionInspector
    public let diagnosticsExporter: DiagnosticsExporter

    private var eventTask: Task<Void, Never>?
    private var idleCleanupTask: Task<Void, Never>?
    private var activeTargetBinding = TargetAppBinding(bundleId: "unknown", pid: 0, localizedName: "当前应用")

    public init() {
        let appSupport = FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support/VoiceInput", isDirectory: true)
        let logDir = DiagnosticsExporter.defaultLogDirectory()

        let logger = DiagnosticsLogger(logDirectory: logDir)
        logger.addSink(OSLogDiagnosticsSink())
        self.logger = logger

        let historyStore = SQLiteHistoryStore(databaseURL: appSupport.appendingPathComponent("history.sqlite"))
        self.historyStore = historyStore

        let memoryGuard = MemoryBudgetGuard(idleUnloadSeconds: 300, logger: logger)
        self.memoryGuard = memoryGuard

        let nativeASR = AppleSpeechAnalyzerEngine(logger: logger)
        self.nativeASREngine = nativeASR

        let registry = ModelRegistry()
        self.modelRegistry = registry

        let foundationPolisher = AppleFoundationModelPolisher(logger: logger)
        self.appleFoundationPolisher = foundationPolisher

        let mlxASR = MLXChineseASREngine(modelId: "mlx-qwen3-asr-0.6b-4bit", registry: registry, fallbackEngine: nativeASR)
        self.mlxASREngine = mlxASR

        let mlxPol = MLXLLMPolisher(modelId: "mlx-qwen3-1.7b-4bit", registry: registry, fallbackPolisher: RuleBasedPolisher())
        self.mlxPolisher = mlxPol

        memoryGuard.registerUnloadHandler { await mlxASR.unloadIfPossible() }
        memoryGuard.registerUnloadHandler { await mlxPol.unloadIfPossible() }

        let switchASR = SwitchableASREngine(initial: nativeASR)
        self.switchableASR = switchASR

        let initialPolisher: any TextPolisher = AppleFoundationModelPolisher.isAvailableOnThisMac
            ? foundationPolisher
            : RuleBasedPolisher()
        let switchPol = SwitchablePolisher(initial: initialPolisher)
        self.switchablePolisher = switchPol

        self.coordinator = SessionCoordinator(
            asrEngine: switchASR,
            postProcessing: PostProcessingPipeline(primaryPolisher: switchPol),
            historyStore: historyStore,
            memoryGuard: memoryGuard,
            syncAdapter: NoopSyncAdapter(),
            logger: logger,
            spillDirectory: appSupport.appendingPathComponent("Spill", isDirectory: true)
        )

        self.audioDeviceManager = AudioDeviceManager()
        self.captureEngine = AudioCaptureEngine()
        self.hotkeyAdapter = HotkeyAdapter(logger: logger)
        self.insertionAdapter = TextInsertionAdapter(logger: logger)
        self.interruptionMonitor = InterruptionMonitor(logger: logger)
        self.permissionInspector = PermissionInspector()
        self.diagnosticsExporter = DiagnosticsExporter(logDirectory: logDir)

        wireCallbacks()
        refreshLocalData()
        startEventLoop()
        startIdleMemoryLoop()

        Task {
            self.nativeAssetState = await self.nativeASREngine.checkAssetState()
        }
    }

    deinit {
        eventTask?.cancel()
        idleCleanupTask?.cancel()
    }

    public func refreshLocalData() {
        recentHistory = historyStore.fetchRecent(limit: 20)
        pendingRecoveries = historyStore.fetchPendingRecoveries()
        dictionaryEntries = historyStore.fetchDictionaryEntries()
        permissionInspector.refresh()
        audioDeviceManager.refreshDevices()
    }

    public func startDictation(promptHint: String? = nil, triggeredByMCP: Bool = false) {
        if interruptionMonitor.hasActiveCall {
            logger.log(.warning, category: .interruption, message: "Blocked dictation start while CallKit call is active")
            return
        }

        let target = TextInsertionAdapter.captureCurrentTargetApp()
        activeTargetBinding = target
        activeTargetAppName = target.localizedName
        activeTargetAppBundleId = target.bundleId
        activeSessionTriggeredByMCP = triggeredByMCP

        audioDeviceManager.refreshDevices()
        let resolvedDevice = audioDeviceManager.resolveEffectiveDeviceID()

        let context = DictationContext(
            targetAppBundleId: target.bundleId,
            targetAppPID: target.pid,
            polishMode: snapshot.polishMode,
            denoiseMode: denoiseMode,
            promptHint: promptHint,
            triggeredByMCP: triggeredByMCP,
            systemVoiceIsolationActive: AudioDeviceManager.isSystemVoiceIsolationActive()
        )

        Task {
            await coordinator.startDictation(context)
            do {
                try captureEngine.start(deviceID: resolvedDevice.deviceID) { [weak self] pcm in
                    guard let self else { return }
                    Task { await self.coordinator.appendAudioFrame(pcm) }
                }
                interruptionMonitor.startDeadStreamWatchdog(captureEngine: captureEngine)
            } catch {
                logger.log(.error, category: .audio, message: "Audio capture start failed", metadata: ["error": error.localizedDescription])
                await coordinator.cancelDictation()
                hotkeyAdapter.resetDictationActiveFlag()
            }
        }
    }

    public func stopDictation() {
        captureEngine.stop()
        interruptionMonitor.stopDeadStreamWatchdog()
        hotkeyAdapter.resetDictationActiveFlag()
        Task {
            _ = await coordinator.stopDictation()
        }
    }

    public func cancelDictation() {
        captureEngine.stop()
        interruptionMonitor.stopDeadStreamWatchdog()
        hotkeyAdapter.resetDictationActiveFlag()
        Task {
            await coordinator.cancelDictation()
        }
    }

    public func cyclePolishMode() {
        setPolishMode(snapshot.polishMode.next())
    }

    public func setPolishMode(_ mode: PolishMode) {
        Task {
            await coordinator.setPolishMode(mode, rememberForCurrentApp: rememberModePerApp)
        }
    }

    public func triggerSafeUndo() {
        _ = insertionAdapter.safeUndoLastInsertion()
    }

    public func triggerRestoreRaw() {
        guard let last = snapshot.lastResult else { return }
        Task {
            _ = await insertionAdapter.safeRestoreRawText(
                last.rawText,
                targetPID: last.targetAppPID,
                bundleId: last.targetAppBundleId
            )
        }
    }

    public func retryRecovery(recordId: UUID) {
        Task {
            if let recovered = await coordinator.retryRecovery(recordId: recordId) {
                insertionAdapter.copyToClipboard(recovered.finalText)
                refreshLocalData()
            }
        }
    }

    public func addDictionaryEntry(spoken: String, canonical: String) {
        let trimmedCanonical = canonical.trimmingCharacters(in: .whitespacesAndNewlines)
        let aliases = spoken
            .split(whereSeparator: { $0 == "," || $0 == "，" || $0 == ";" || $0 == "；" })
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !trimmedCanonical.isEmpty else { return }
        let entry = DictionaryEntry(term: trimmedCanonical, aliases: aliases, deviceId: historyStore.deviceId)
        historyStore.upsertDictionaryEntry(entry)
        refreshLocalData()
    }

    public func deleteDictionaryEntry(term: String) {
        historyStore.deleteDictionaryTerm(term)
        refreshLocalData()
    }

    public func downloadNativeSpeechAsset() {
        Task {
            nativeAssetState = .downloading
            do {
                nativeAssetState = try await nativeASREngine.ensureAssetInstalled()
            } catch {
                logger.log(.error, category: .asr, message: "Native asset download failed", metadata: ["error": error.localizedDescription])
                nativeAssetState = await nativeASREngine.checkAssetState()
            }
        }
    }

    public func toggleMicTest() {
        if isMicTesting {
            stopMicTest()
        } else {
            startMicTest()
        }
    }

    public func startMicTest() {
        guard snapshot.phase == .idle else { return }
        audioDeviceManager.refreshDevices()
        let resolved = audioDeviceManager.resolveEffectiveDeviceID()
        do {
            try micTestEngine.start(deviceID: resolved.deviceID) { [weak self] samples in
                guard !samples.isEmpty else { return }
                var sumSq: Float = 0
                for s in samples {
                    let f = Float(s) / 32768.0
                    sumSq += f * f
                }
                let rms = sqrt(sumSq / Float(samples.count))
                let normalized = min(1.0, rms * 14.0)
                Task { @MainActor [weak self] in
                    self?.micTestLevel = normalized
                }
            }
            isMicTesting = true
        } catch {
            logger.log(.warning, category: .audio, message: "Mic test start failed", metadata: ["error": error.localizedDescription])
            isMicTesting = false
        }
    }

    public func stopMicTest() {
        micTestEngine.stop()
        isMicTesting = false
        micTestLevel = 0
    }

    public func copyHistoryText(_ text: String) {
        insertionAdapter.copyToClipboard(text)
    }

    /// In-memory-only preview state injection used exclusively by `--capture-screenshots`.
    /// Never mutates SQLite history or UserDefaults.
    public func applyDemoPreviewState(
        snapshot: CoreStateSnapshot,
        targetAppName: String = "备忘录",
        triggeredByMCP: Bool = false,
        demoHistory: [DictationRecord]? = nil,
        demoDictionary: [DictionaryEntry]? = nil,
        micTestLevel: Float = 0.0,
        isMicTesting: Bool = false
    ) {
        self.snapshot = snapshot
        self.activeTargetAppName = targetAppName
        self.activeSessionTriggeredByMCP = triggeredByMCP
        if let demoHistory { self.recentHistory = demoHistory }
        if let demoDictionary { self.dictionaryEntries = demoDictionary }
        self.micTestLevel = micTestLevel
        self.isMicTesting = isMicTesting
    }

    public func applySelectedBackends() {
        if selectedASRBackendId == "mlx-qwen3-asr-0.6b-4bit" {
            switchableASR.switchTo(mlxASREngine)
        } else {
            switchableASR.switchTo(nativeASREngine)
        }

        switch selectedPolisherBackendId {
        case "apple-foundation-models":
            switchablePolisher.switchTo(appleFoundationPolisher)
        case "mlx-qwen3-1.7b-4bit":
            switchablePolisher.switchTo(mlxPolisher)
        default:
            switchablePolisher.switchTo(RuleBasedPolisher())
        }
        logger.log(.info, category: .state, message: "Switched local backends", metadata: [
            "asr": switchableASR.engineId,
            "polisher": switchablePolisher.polisherId
        ])
    }

    public func exportDiagnosticsZip() {
        let summary = buildDiagnosticsSummary()
        if let url = diagnosticsExporter.exportInteractiveZip(logger: logger, summary: summary) {
            lastExportedDiagnosticsURL = url
        }
    }

    public func buildDiagnosticsSummary() -> DiagnosticsEnvironmentSummary {
        let iso = ISO8601DateFormatter().string(from: Date())
        let osVer = ProcessInfo.processInfo.operatingSystemVersionString
        let ramGB = Double(memoryGuard.physicalMemoryBytes) / 1_073_741_824.0
        return DiagnosticsEnvironmentSummary(
            exportedAt: iso,
            appVersion: VoiceInputCoreInfo.version,
            macOSVersion: osVer,
            physicalMemoryGB: (ramGB * 10).rounded() / 10,
            currentFootprintMB: (MemoryBudgetGuard.currentProcessFootprintMB() * 10).rounded() / 10,
            memoryTier: memoryGuard.recommendedTier.rawValue,
            memoryPressure: memoryGuard.pressureLevel.rawValue,
            activeEngine: switchableASR.engineId,
            activePolisher: switchablePolisher.polisherId,
            activeMicrophone: audioDeviceManager.activeDeviceName,
            hotkey: hotkeyAdapter.currentCombo.displayLabel,
            permissions: permissionInspector.snapshot,
            logUsedMemoryFallback: logger.usedMemoryFallback,
            privacyNotice: "已严格脱敏：本诊断包不包含任何语音录音、转写文本、润色结果或剪贴板内容。"
        )
    }

    // MARK: - Private Wiring

    private func wireCallbacks() {
        hotkeyAdapter.onStartRequested = { [weak self] in
            self?.startDictation()
        }
        hotkeyAdapter.onStopRequested = { [weak self] in
            self?.stopDictation()
        }
        hotkeyAdapter.onCancelRequested = { [weak self] in
            self?.cancelDictation()
        }
        interruptionMonitor.onAudioDevicesChanged = { [weak self] in
            self?.audioDeviceManager.refreshDevices()
        }
        interruptionMonitor.onInterruption = { [weak self] reason in
            guard let self else { return }
            self.captureEngine.stop()
            self.interruptionMonitor.stopDeadStreamWatchdog()
            self.hotkeyAdapter.resetDictationActiveFlag()
            Task {
                await self.coordinator.handleInterruption(reason)
                await MainActor.run { self.refreshLocalData() }
            }
        }
    }

    private func startEventLoop() {
        eventTask = Task { @MainActor [weak self] in
            guard let self else { return }
            for await event in self.coordinator.events {
                switch event {
                case .stateChanged(let snap):
                    self.snapshot = snap
                case .dictationCompleted(let result):
                    self.refreshLocalData()
                    let outcome = await self.insertionAdapter.insert(
                        text: result.finalText,
                        expectedTargetPID: result.targetAppPID,
                        expectedBundleId: result.targetAppBundleId
                    )
                    if outcome != .insertedAutomatically {
                        await self.coordinator.markFallbackCopied()
                    }
                    // Auto-hide confirmation strip after 4 seconds
                    Task { @MainActor [weak self] in
                        try? await Task.sleep(for: .seconds(4))
                        guard let self,
                              self.snapshot.phase == .readyToInsert || self.snapshot.phase == .fallbackCopied else { return }
                        await self.coordinator.returnToIdle()
                    }
                case .interruptedAndSaved:
                    self.refreshLocalData()
                case .storageFallbackWarning(let msg):
                    self.storageWarningBanner = msg
                default:
                    break
                }
            }
        }
    }

    private func startIdleMemoryLoop() {
        idleCleanupTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard let self else { return }
                _ = await self.memoryGuard.unloadIfIdle()
            }
        }
    }
}
