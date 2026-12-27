import Foundation
import VoiceInputCore
import XCTest

final class DiagnosticsLoggerTests: XCTestCase {
    func testPrivacyRedactionPreventsPlaintextLeakageByDefault() throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-log-redaction-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let logger = DiagnosticsLogger(logDirectory: tempDir)
        let secretSpeech = "机密项目代号Phoenix明天上线"
        let secretClipboard = "sk-live-secret-clipboard-token"

        logger.log(
            .info,
            category: .asr,
            message: "Transcription finished",
            metadata: [
                "rawText": secretSpeech,
                "finalText": secretSpeech,
                "clipboard": secretClipboard,
                "duration_ms": "1240",
                "engine": "apple-speech-analyzer"
            ]
        )

        let recent = logger.recentEntries(limit: 10)
        XCTAssertEqual(recent.count, 1)
        XCTAssertEqual(recent[0].metadata["duration_ms"], "1240")
        XCTAssertEqual(recent[0].metadata["engine"], "apple-speech-analyzer")
        XCTAssertTrue(recent[0].metadata["rawText"]?.hasPrefix("<redacted:len=") == true)
        XCTAssertTrue(recent[0].metadata["clipboard"]?.hasPrefix("<redacted:len=") == true)

        let exported = logger.exportRecentJSONL(limit: 10)
        XCTAssertFalse(exported.contains(secretSpeech), "User speech must NEVER leak into default diagnostics")
        XCTAssertFalse(exported.contains(secretClipboard), "Clipboard content must NEVER leak into default diagnostics")

        // Verify on-disk JSONL file also contains zero plaintext
        let files = try FileManager.default.contentsOfDirectory(at: tempDir, includingPropertiesForKeys: nil)
        XCTAssertEqual(files.count, 1)
        let diskContent = try String(contentsOf: files[0], encoding: .utf8)
        XCTAssertFalse(diskContent.contains(secretSpeech))
        XCTAssertFalse(diskContent.contains(secretClipboard))
        XCTAssertFalse(logger.usedMemoryFallback)
    }

    func testReadOnlyLogDirectoryFallsBackToMemoryRingWithoutThrowing() throws {
        // Point logDirectory inside an existing regular file so directory creation always fails cleanly
        let blockerFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-log-blocker-\(UUID().uuidString)")
        try Data("blocker".utf8).write(to: blockerFile)
        defer { try? FileManager.default.removeItem(at: blockerFile) }

        let invalidDir = blockerFile.appendingPathComponent("nested-logs")
        let logger = DiagnosticsLogger(logDirectory: invalidDir, memoryRingLimit: 60)

        for i in 0..<80 {
            logger.log(.warning, category: .storage, message: "Event \(i)", metadata: ["idx": "\(i)"])
        }

        XCTAssertTrue(logger.usedMemoryFallback)
        let recent = logger.recentEntries(limit: 100)
        XCTAssertEqual(recent.count, 60, "In-memory ring buffer should stay bounded")
        XCTAssertEqual(recent.last?.metadata["idx"], "79")
    }
}
