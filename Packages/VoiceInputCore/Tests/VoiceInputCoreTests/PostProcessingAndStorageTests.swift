import Foundation
import VoiceInputCore
import XCTest

final class PostProcessingAndStorageTests: XCTestCase {
    func testRuleBasedPolisherModesAndPersonalDictionary() async throws {
        let polisher = RuleBasedPolisher()
        let raw = "嗯，那个明天下午三点，哦不对改四点吧，我们我们用mlx框架做评审"

        let rawOut = try await polisher.polish(rawText: raw, mode: .raw, domainTerms: [])
        XCTAssertTrue(rawOut.contains("mlx 框架"), "Mixed CJK-Latin spacing should be normalized")

        let lightOut = try await polisher.polish(rawText: raw, mode: .lightCleanup, domainTerms: [])
        XCTAssertFalse(lightOut.hasPrefix("嗯"))
        XCTAssertFalse(lightOut.contains("我们我们"))

        let writtenOut = try await polisher.polish(rawText: raw, mode: .written, domainTerms: [])
        XCTAssertFalse(writtenOut.contains("三点"))
        XCTAssertTrue(writtenOut.contains("四点"))
        XCTAssertTrue(writtenOut.hasSuffix("。"))

        let entries = [
            DictionaryEntry(term: "MLX", aliases: ["mlx"], deviceId: "test-mac"),
            DictionaryEntry(term: "VoiceInput", aliases: ["voice input"], deviceId: "test-mac")
        ]
        let pipeline = PostProcessingPipeline(primaryPolisher: polisher)
        let (finalText, polisherId) = await pipeline.process(
            rawText: "嗯，请测试一下voice input和mlx性能",
            mode: .written,
            dictionary: entries,
            forceFallback: false
        )
        XCTAssertEqual(polisherId, polisher.polisherId)
        XCTAssertTrue(finalText.contains("VoiceInput"))
        XCTAssertTrue(finalText.contains("MLX"))
    }

    func testSQLiteStorePersistenceAndEmergencyJSONLReplay() throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("vi-sqlite-test-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tempDir) }
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)

        let dbURL = tempDir.appendingPathComponent("history.sqlite")
        let journalURL = tempDir.appendingPathComponent("emergency-history.jsonl")

        // Seed an emergency JSONL entry as if a previous run degraded on SQLite failure
        let orphanedRecord = DictationRecord(
            deviceId: "test-mac",
            appBundleId: "com.tencent.xinWeChat",
            polishMode: .written,
            rawText: "测试应急回补",
            finalText: "测试应急回补。",
            durationMs: 1800,
            engineId: "apple-speech-analyzer",
            polisherId: "rule-based-v1"
        )
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        var line = try encoder.encode(orphanedRecord)
        line.append(0x0A)
        try line.write(to: journalURL)

        // Opening healthy store should automatically replay and clean up the emergency JSONL
        let store = SQLiteHistoryStore(databaseURL: dbURL, emergencyJournalURL: journalURL, deviceId: "test-mac")
        XCTAssertFalse(store.isDegraded)
        XCTAssertFalse(FileManager.default.fileExists(atPath: journalURL.path), "Emergency journal should be cleared after replay")

        let fetched = store.fetchRecent(limit: 10)
        XCTAssertEqual(fetched.count, 1)
        XCTAssertEqual(fetched[0].id, orphanedRecord.id)
        XCTAssertEqual(fetched[0].syncState, .localOnly)

        // Per-app polish mode preference
        store.setPolishMode(.lightCleanup, forApp: "com.tencent.xinWeChat")
        XCTAssertEqual(store.polishMode(forApp: "com.tencent.xinWeChat"), .lightCleanup)

        // Soft delete (tombstone for future iCloud sync)
        store.softDelete(recordId: orphanedRecord.id)
        XCTAssertTrue(store.fetchRecent(limit: 10).isEmpty)

        // Dictionary CRUD
        let term = DictionaryEntry(term: "Qwen3-ASR", aliases: ["千问asr"], deviceId: "test-mac")
        XCTAssertTrue(store.upsertDictionaryEntry(term))
        XCTAssertEqual(store.fetchDictionaryEntries().map(\.term), ["Qwen3-ASR"])
        store.deleteDictionaryTerm("Qwen3-ASR")
        XCTAssertTrue(store.fetchDictionaryEntries().isEmpty)
    }
}
