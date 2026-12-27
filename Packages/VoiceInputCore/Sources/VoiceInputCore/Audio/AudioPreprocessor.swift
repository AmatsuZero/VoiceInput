import CRNNoise
import Foundation

/// Adaptive speech denoiser & VAD hallucination guard built over the pure-C `CRNNoise` target.
public final class AudioPreprocessor: @unchecked Sendable {
    public let sampleRateHz: Int32
    public let minimumClearSpeechMs: Int

    private let lock = NSLock()
    private var handle: OpaquePointer?
    private var _voicedDurationMs: Int = 0
    private var _totalDurationMs: Int = 0
    private var _denoiserEngagedFrames: Int = 0
    private var _lastNoiseFloorDb: Float = -60.0

    public init(
        sampleRateHz: Int32 = VoiceInputCoreInfo.sampleRateHz,
        minimumClearSpeechMs: Int = 300
    ) {
        self.sampleRateHz = sampleRateHz
        self.minimumClearSpeechMs = minimumClearSpeechMs
        self.handle = vi_denoiser_create(sampleRateHz)
    }

    deinit {
        if let h = handle {
            vi_denoiser_destroy(h)
        }
    }

    public func reset() {
        lock.lock()
        if let h = handle {
            vi_denoiser_reset(h)
        }
        _voicedDurationMs = 0
        _totalDurationMs = 0
        _denoiserEngagedFrames = 0
        _lastNoiseFloorDb = -60.0
        lock.unlock()
    }

    public var voicedDurationMs: Int {
        lock.lock()
        defer { lock.unlock() }
        return _voicedDurationMs
    }

    public var totalDurationMs: Int {
        lock.lock()
        defer { lock.unlock() }
        return _totalDurationMs
    }

    public var hasClearSpeech: Bool {
        voicedDurationMs >= minimumClearSpeechMs
    }

    public var lastNoiseFloorDb: Float {
        lock.lock()
        defer { lock.unlock() }
        return _lastNoiseFloorDb
    }

    public var denoiserEngagedFrames: Int {
        lock.lock()
        defer { lock.unlock() }
        return _denoiserEngagedFrames
    }

    /// Processes a chunk of 16 kHz mono Int16 PCM in-place (internally sliced into 20 ms frames).
    /// Automatically bypasses software denoising when macOS Voice Isolation is active.
    public func process(
        samples: inout [Int16],
        mode: DenoiseMode,
        systemVoiceIsolationActive: Bool
    ) -> AudioLevelMetrics {
        lock.lock()
        defer { lock.unlock() }

        guard let h = handle, !samples.isEmpty else {
            return AudioLevelMetrics(
                rmsDb: -120,
                noiseFloorDb: _lastNoiseFloorDb,
                normalizedLevel: 0,
                isSpeech: false,
                denoiserEngaged: false,
                elapsedMs: _totalDurationMs
            )
        }

        let effectiveStrength: VIDenoiseStrength
        if systemVoiceIsolationActive || mode == .off {
            effectiveStrength = VI_DENOISE_OFF
        } else if mode == .strong {
            effectiveStrength = VI_DENOISE_STRONG
        } else {
            effectiveStrength = VI_DENOISE_AUTO
        }

        let frameSamples = max(160, Int(sampleRateHz) / 50) // 20 ms = 320 samples @ 16kHz
        var lastMetrics = VIFrameMetrics(
            rms_db: -120,
            noise_floor_db: _lastNoiseFloorDb,
            snr_db: 0,
            speech_probability: 0,
            is_speech: 0,
            denoiser_engaged: 0
        )
        var anySpeech = false
        var anyEngaged = false

        samples.withUnsafeMutableBufferPointer { buffer in
            guard let base = buffer.baseAddress else { return }
            var offset = 0
            while offset < buffer.count {
                let count = min(frameSamples, buffer.count - offset)
                let m = vi_denoiser_process_i16(h, base.advanced(by: offset), count, effectiveStrength)
                lastMetrics = m
                let frameMs = Int((Int64(count) * 1000) / Int64(max(1, sampleRateHz)))
                _totalDurationMs += frameMs
                if m.is_speech != 0 {
                    _voicedDurationMs += frameMs
                    anySpeech = true
                }
                if m.denoiser_engaged != 0 {
                    _denoiserEngagedFrames += 1
                    anyEngaged = true
                }
                offset += count
            }
        }

        _lastNoiseFloorDb = lastMetrics.noise_floor_db
        let normalized = min(max((lastMetrics.rms_db + 58.0) / 46.0, 0.0), 1.0)
        return AudioLevelMetrics(
            rmsDb: lastMetrics.rms_db,
            noiseFloorDb: lastMetrics.noise_floor_db,
            normalizedLevel: normalized,
            isSpeech: anySpeech,
            denoiserEngaged: anyEngaged,
            elapsedMs: _totalDurationMs
        )
    }
}
