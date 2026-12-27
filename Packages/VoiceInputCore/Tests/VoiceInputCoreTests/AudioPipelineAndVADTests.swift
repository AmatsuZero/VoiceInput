import Foundation
import VoiceInputCore
import XCTest

final class AudioPipelineAndVADTests: XCTestCase {
    func testRingBufferPreRollDrainAndHardCap() {
        let buffer = AudioRingBuffer(sampleRateHz: 16_000, maxDurationSeconds: 1) // 16,000 samples cap

        let chunk1 = Array(repeating: Int16(1000), count: 6_000)
        let r1 = buffer.append(chunk1)
        XCTAssertEqual(r1.appendedCount, 6_000)
        XCTAssertFalse(r1.reachedHardCap)
        XCTAssertEqual(buffer.drainUnread().count, 6_000)
        XCTAssertEqual(buffer.drainUnread().count, 0)

        let chunk2 = Array(repeating: Int16(2000), count: 12_000)
        let r2 = buffer.append(chunk2)
        XCTAssertEqual(r2.appendedCount, 10_000)
        XCTAssertTrue(r2.reachedHardCap)
        XCTAssertEqual(buffer.droppedSamples, 2_000)
        XCTAssertEqual(buffer.elapsedMs, 1000)
    }

    func testWAVSpillWriterRoundtripAndReadOnlyFallback() throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-wav-test-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let wavURL = tempDir.appendingPathComponent("ok.wav")
        let writer = WAVSpillWriter(fileURL: wavURL)
        let samples: [Int16] = (0..<1600).map { Int16(($0 % 200) * 100) }
        XCTAssertTrue(writer.append(samples))
        let finalized = writer.finalize()
        XCTAssertEqual(finalized, wavURL)
        XCTAssertFalse(writer.didFallbackToMemory)

        let readBack = try WAVSpillWriter.readPCM16(from: wavURL)
        XCTAssertEqual(readBack, samples)

        // Fault injection: uncreatable parent (regular file blocking directory)
        let blocker = tempDir.appendingPathComponent("blocker")
        try Data("x".utf8).write(to: blocker)
        let brokenWriter = WAVSpillWriter(fileURL: blocker.appendingPathComponent("sub/fail.wav"))
        XCTAssertTrue(brokenWriter.didFallbackToMemory)
        XCTAssertFalse(brokenWriter.append(samples))
        XCTAssertNil(brokenWriter.finalize())
    }

    func testFivePureNoiseProfilesAre100PercentRejectedByVADGuard() {
        let sampleRate = 16_000
        let totalSamples = sampleRate * 2 // 2 seconds each

        // 1. Broadband white noise (moderate level)
        var rng: UInt64 = 0x1234_5678_9ABC_DEF0
        func nextUniform() -> Float {
            rng = rng &* 6364136223846793005 &+ 1442695040888963407
            let u = Double((rng >> 33) & 0x7FFF_FFFF) / Double(0x7FFF_FFFF)
            return Float(u * 2.0 - 1.0)
        }
        let whiteNoise: [Int16] = (0..<totalSamples).map { _ in Int16(nextUniform() * 1800) }

        // 2. 60 Hz AC / fan hum
        let fanHum: [Int16] = (0..<totalSamples).map { i in
            let t = Float(i) / Float(sampleRate)
            return Int16(sinf(2.0 * .pi * 60.0 * t) * 2600)
        }

        // 3. Quiet room hiss (-60 dBFS)
        let quietHiss: [Int16] = (0..<totalSamples).map { _ in Int16(nextUniform() * 35) }

        // 4. Short impulsive keyboard clicks (< 20 ms bursts every 400 ms)
        let keyClicks: [Int16] = (0..<totalSamples).map { i in
            let pos = i % 6400
            if pos < 160 {
                return Int16(nextUniform() * 7000 * (1.0 - Float(pos) / 160.0))
            }
            return Int16(nextUniform() * 40)
        }

        // 5. Low-frequency desk/vent rumble (45 Hz + 70 Hz)
        let lowRumble: [Int16] = (0..<totalSamples).map { i in
            let t = Float(i) / Float(sampleRate)
            let v = 0.6 * sinf(2.0 * .pi * 45.0 * t) + 0.4 * sinf(2.0 * .pi * 70.0 * t)
            return Int16(v * 3000)
        }

        let profiles: [(String, [Int16])] = [
            ("white_noise", whiteNoise),
            ("fan_hum_60hz", fanHum),
            ("quiet_hiss", quietHiss),
            ("keyboard_clicks", keyClicks),
            ("low_rumble", lowRumble)
        ]

        for (name, clip) in profiles {
            let preprocessor = AudioPreprocessor(sampleRateHz: 16_000, minimumClearSpeechMs: 300)
            var mutable = clip
            _ = preprocessor.process(samples: &mutable, mode: .auto, systemVoiceIsolationActive: false)
            XCTAssertFalse(
                preprocessor.hasClearSpeech,
                "Pure noise profile '\(name)' must be rejected (voicedMs=\(preprocessor.voicedDurationMs))"
            )
        }
    }

    func testSpeechOverNoisePassesVADAndRespectsSystemVoiceIsolationBypass() {
        let sampleRate = 16_000
        let speechClip = Self.makeSyntheticSpeechClip(sampleRate: sampleRate, durationSeconds: 1.5, noiseAmplitude: 500)

        let autoProc = AudioPreprocessor(sampleRateHz: 16_000, minimumClearSpeechMs: 300)
        var autoSamples = speechClip
        _ = autoProc.process(samples: &autoSamples, mode: .auto, systemVoiceIsolationActive: false)
        XCTAssertTrue(autoProc.hasClearSpeech, "Clear vocal-band speech must pass VAD (voicedMs=\(autoProc.voicedDurationMs))")
        XCTAssertGreaterThan(autoProc.denoiserEngagedFrames, 0, "Auto denoiser should engage on elevated noise floor")

        // When macOS Voice Isolation is active, software denoiser must bypass
        let bypassProc = AudioPreprocessor(sampleRateHz: 16_000, minimumClearSpeechMs: 300)
        var bypassSamples = speechClip
        _ = bypassProc.process(samples: &bypassSamples, mode: .strong, systemVoiceIsolationActive: true)
        XCTAssertEqual(bypassProc.denoiserEngagedFrames, 0, "Software denoiser must bypass when macOS Voice Isolation is enabled")
        XCTAssertTrue(bypassProc.hasClearSpeech)
    }

    static func makeSyntheticSpeechClip(sampleRate: Int = 16_000, durationSeconds: Double = 1.5, noiseAmplitude: Float = 200) -> [Int16] {
        let total = Int(Double(sampleRate) * durationSeconds)
        var rng: UInt64 = 0xCAFE_BABE_1234_5678
        func nextNoise() -> Float {
            rng = rng &* 6364136223846793005 &+ 1442695040888963407
            return Float(Double((rng >> 33) & 0x7FFF_FFFF) / Double(0x7FFF_FFFF) * 2.0 - 1.0)
        }
        return (0..<total).map { i in
            let t = Float(i) / Float(sampleRate)
            // First 220 ms is ambient noise calibration, followed by voiced human-band formants
            let noise = nextNoise() * noiseAmplitude
            if t < 0.22 {
                return Int16(max(-32768, min(32767, noise)))
            }
            let envelope: Float = 0.55 + 0.45 * sinf(2.0 * .pi * 3.5 * t)
            let voice = (
                0.45 * sinf(2.0 * .pi * 420.0 * t) +
                0.35 * sinf(2.0 * .pi * 880.0 * t) +
                0.20 * sinf(2.0 * .pi * 1350.0 * t)
            ) * 9000.0 * envelope
            return Int16(max(-32768, min(32767, voice + noise)))
        }
    }
}
