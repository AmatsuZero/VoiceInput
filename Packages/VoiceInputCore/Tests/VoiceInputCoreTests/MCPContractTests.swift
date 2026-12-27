import Darwin
import Foundation
import XCTest
@testable import VoiceInputCore
@testable import VoiceInputMCP

private final class MockMCPBackend: MCPBackendDelegate, @unchecked Sendable {
    let lock = NSLock()
    var lastCaptureHint: String?
    var dictionary: [DictionaryEntry] = [
        DictionaryEntry(term: "Claude", aliases: ["可劳德", "克劳德"], deviceId: "test-mac")
    ]
    var history: [DictationRecord] = [
        DictationRecord(
            deviceId: "test-mac",
            appBundleId: "com.apple.Notes",
            polishMode: .written,
            rawText: "嗯，那个明天开会",
            finalText: "明天开会。",
            durationMs: 1800,
            engineId: "apple-speech-analyzer",
            polisherId: "rule-based-v1"
        )
    ]

    func captureDictation(polishMode: PolishMode?, timeoutSeconds: Double, promptHint: String?) async throws -> DictationResult {
        lock.withLock { lastCaptureHint = promptHint }
        return DictationResult(
            sessionId: UUID(),
            recordId: UUID(),
            rawText: "嗯，我们验证一下 MCP",
            finalText: "我们验证一下 MCP。",
            polishMode: polishMode ?? .written,
            durationMs: 2100,
            voicedDurationMs: 1600,
            engineId: "apple-speech-analyzer",
            polisherId: "rule-based-v1",
            targetAppBundleId: "com.anthropic.claudecode",
            targetAppPID: 1234,
            storageUsedMemoryFallback: false
        )
    }

    func transcribeAudioFile(path: String, polishMode: PolishMode?) async throws -> DictationResult {
        DictationResult(
            sessionId: UUID(),
            recordId: UUID(),
            rawText: "文件转写原文",
            finalText: "文件转写完成。",
            polishMode: polishMode ?? .written,
            durationMs: 3000,
            voicedDurationMs: 2500,
            engineId: "apple-speech-analyzer",
            polisherId: "rule-based-v1",
            targetAppBundleId: "mcp.file_transcribe",
            targetAppPID: 0,
            storageUsedMemoryFallback: false
        )
    }

    func polishText(text: String, mode: PolishMode) async throws -> (finalText: String, polisherId: String) {
        let pipeline = PostProcessingPipeline(primaryPolisher: RuleBasedPolisher())
        let entries = lock.withLock { dictionary }
        let out = await pipeline.process(rawText: text, mode: mode, dictionary: entries, forceFallback: false)
        return (out.finalText, out.polisherId)
    }

    func getRecentHistory(limit: Int, appBundleId: String?, query: String?) async -> [DictationRecord] {
        lock.withLock { Array(history.prefix(limit)) }
    }

    func getDictionary() async -> [DictionaryEntry] {
        lock.withLock { dictionary }
    }

    func upsertDictionaryTerm(term: String, aliases: [String]) async -> Bool {
        lock.withLock {
            dictionary.removeAll { $0.term == term }
            dictionary.append(DictionaryEntry(term: term, aliases: aliases, deviceId: "test-mac"))
        }
        return true
    }

    func deleteDictionaryTerm(term: String) async {
        lock.withLock {
            dictionary.removeAll { $0.term == term }
        }
    }

    func getStatus() async -> MCPStatusSnapshot {
        MCPStatusSnapshot(
            appVersion: VoiceInputCoreInfo.version,
            phase: "idle",
            activeASREngine: "apple-speech-analyzer",
            activePolisher: "rule-based-v1",
            activeMicrophone: "MacBook Pro 麦克风",
            polishMode: "written",
            memoryFootprintMB: 42.5,
            memoryTier: "tier24GBPlus",
            memoryPressure: "normal",
            pendingRecoveryCount: 0
        )
    }

    func exportDiagnostics(outputDir: String?) async throws -> String {
        "/tmp/VoiceInput-Diagnostics-mock.zip"
    }

    func latestDiagnosticsSummaryJSON() async -> String {
        #"{"privacy_notice":"redacted","memory_mb":42.5}"#
    }
}

final class MCPContractTests: XCTestCase {
    func testMCPInitializeListsAllSevenToolsAndFourResources() async throws {
        let router = MCPProtocolRouter(delegate: MockMCPBackend())

        let rawInit = await router.handleLine(#"{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}"#)
        let initLine = try XCTUnwrap(rawInit)
        XCTAssertTrue(initLine.contains(#""protocolVersion":"2025-03-26""#))
        XCTAssertTrue(initLine.contains(#""name":"voiceinput""#))

        let rawTools = await router.handleLine(#"{"jsonrpc":"2.0","id":2,"method":"tools/list"}"#)
        let toolsLine = try XCTUnwrap(rawTools)
        for expectedTool in [
            "capture_dictation",
            "transcribe_audio_file",
            "polish_text",
            "get_recent_history",
            "manage_dictionary",
            "get_status",
            "export_diagnostics"
        ] {
            XCTAssertTrue(toolsLine.contains("\"\(expectedTool)\""), "Missing MCP tool \(expectedTool)")
        }

        let rawRes = await router.handleLine(#"{"jsonrpc":"2.0","id":3,"method":"resources/list"}"#)
        let resLine = try XCTUnwrap(rawRes)
        for expectedURI in [
            "voiceinput://status",
            "voiceinput://history/recent",
            "voiceinput://dictionary",
            "voiceinput://diagnostics/latest"
        ] {
            XCTAssertTrue(resLine.contains(expectedURI), "Missing MCP resource \(expectedURI)")
        }
    }

    func testMCPPolishTextAndDictionaryMutationEndToEnd() async throws {
        let router = MCPProtocolRouter(delegate: MockMCPBackend())

        // Upsert new term
        let rawUpsert = await router.handleLine(
            #"{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"manage_dictionary","arguments":{"action":"upsert","term":"Manus","aliases":["梅努斯"]}}}"#
        )
        let upsertResp = try XCTUnwrap(rawUpsert)
        XCTAssertTrue(upsertResp.contains(#""isError":false"#))

        // Polish spoken text using personal dictionary
        let rawPolish = await router.handleLine(
            #"{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"polish_text","arguments":{"text":"嗯，那个梅努斯和可劳德都挺好用的","polish_mode":"written"}}}"#
        )
        let polishResp = try XCTUnwrap(rawPolish)
        // Parse outer MCP response and verify final_text replaced aliases while keeping raw_text intact
        let outer = try JSONDecoder().decode(MCPResponse.self, from: Data(polishResp.utf8))
        let innerText = try XCTUnwrap(outer.result?.objectValue?["content"]?.arrayValue?.first?.objectValue?["text"]?.stringValue)
        let payload = try JSONDecoder().decode([String: String].self, from: Data(innerText.utf8))
        let finalText = try XCTUnwrap(payload["final_text"])
        XCTAssertTrue(finalText.contains("Manus"))
        XCTAssertTrue(finalText.contains("Claude"))
        XCTAssertFalse(finalText.contains("梅努斯"))
    }

    func testLocalUnixSocketEnforces0600PermissionsAndRoundTrip() throws {
        let sockPath = URL(fileURLWithPath: "/tmp/vi-mcp-test-\(UUID().uuidString.prefix(8)).sock")
        let router = MCPProtocolRouter(delegate: MockMCPBackend())
        let server = LocalMCPUnixServer(socketURL: sockPath, router: router)
        try server.start()
        defer { server.stop() }

        // Verify strict 0600 owner-only socket mode
        var st = stat()
        XCTAssertEqual(stat(sockPath.path, &st), 0)
        let mode = st.st_mode & 0o777
        XCTAssertEqual(mode, 0o600, "Unix domain socket MUST enforce 0600 owner-only permissions")

        // Connect client & perform live round-trip
        let client = LocalMCPUnixClient()
        try client.connect(socketURL: sockPath)
        defer { client.close() }

        let statusReply = try client.sendLineAndReceive(
            #"{"jsonrpc":"2.0","id":99,"method":"resources/read","params":{"uri":"voiceinput://status"}}"#
        )
        XCTAssertTrue(statusReply.contains("apple-speech-analyzer"))
        XCTAssertTrue(statusReply.contains("MacBook Pro 麦克风"))
    }
}
