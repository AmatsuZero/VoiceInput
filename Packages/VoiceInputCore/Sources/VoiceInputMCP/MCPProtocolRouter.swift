import Foundation
import VoiceInputCore

/// Stateless MCP JSON-RPC 2.0 router implementing protocol version `2025-03-26`,
/// exposing 7 local Tools and 4 local Resources.
public final class MCPProtocolRouter: Sendable {
    private let delegate: any MCPBackendDelegate
    private let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.dateEncodingStrategy = .iso8601
        e.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        return e
    }()
    private let decoder = JSONDecoder()

    public init(delegate: any MCPBackendDelegate) {
        self.delegate = delegate
    }

    /// Processes a single JSON-RPC line and returns a serialized response line,
    /// or `nil` for JSON-RPC notifications (requests without `id`).
    public func handleLine(_ line: String) async -> String? {
        let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let data = trimmed.data(using: .utf8) else { return nil }

        let request: MCPRequest
        do {
            request = try decoder.decode(MCPRequest.self, from: data)
        } catch {
            let errResp = MCPResponse.failure(id: .null, code: -32700, message: "Parse error: \(error.localizedDescription)")
            return encodeResponse(errResp)
        }

        // JSON-RPC notification (no id): handle silently
        guard let reqId = request.id else {
            return nil
        }

        let response = await dispatch(id: reqId, method: request.method, params: request.params)
        return encodeResponse(response)
    }

    private func encodeResponse(_ response: MCPResponse) -> String? {
        guard let data = try? encoder.encode(response) else { return nil }
        return String(data: data, encoding: .utf8)
    }

    private func dispatch(id: JSONValue, method: String, params: JSONValue?) async -> MCPResponse {
        switch method {
        case "initialize":
            return .success(id: id, result: .object([
                "protocolVersion": .string(VoiceInputMCPModule.protocolVersion),
                "capabilities": .object([
                    "tools": .object(["listChanged": .bool(false)]),
                    "resources": .object(["subscribe": .bool(false), "listChanged": .bool(false)])
                ]),
                "serverInfo": .object([
                    "name": .string(VoiceInputMCPModule.serverName),
                    "version": .string(VoiceInputCoreInfo.version)
                ])
            ]))

        case "ping":
            return .success(id: id, result: .object([:]))

        case "tools/list":
            return .success(id: id, result: .object(["tools": .array(Self.toolDefinitions)]))

        case "tools/call":
            return await handleToolCall(id: id, params: params)

        case "resources/list":
            return .success(id: id, result: .object(["resources": .array(Self.resourceDefinitions)]))

        case "resources/read":
            return await handleResourceRead(id: id, params: params)

        default:
            return .failure(id: id, code: -32601, message: "Method not found: \(method)")
        }
    }

    // MARK: - Tool Dispatch (7 Tools)

    private func handleToolCall(id: JSONValue, params: JSONValue?) async -> MCPResponse {
        guard let obj = params?.objectValue,
              let name = obj["name"]?.stringValue else {
            return .failure(id: id, code: -32602, message: "Missing tool name")
        }
        let args = obj["arguments"]?.objectValue ?? [:]

        do {
            switch name {
            case "capture_dictation":
                let mode = args["polish_mode"]?.stringValue.flatMap(PolishMode.init(rawValue:))
                let timeout = min(600.0, max(3.0, args["timeout_seconds"]?.doubleValue ?? 60.0))
                let hint = args["prompt_hint"]?.stringValue
                let result = try await delegate.captureDictation(
                    polishMode: mode,
                    timeoutSeconds: timeout,
                    promptHint: hint
                )
                return toolTextResult(id: id, encodable: result)

            case "transcribe_audio_file":
                guard let path = args["file_path"]?.stringValue, !path.isEmpty else {
                    return toolErrorResult(id: id, message: "Missing required argument: file_path")
                }
                let mode = args["polish_mode"]?.stringValue.flatMap(PolishMode.init(rawValue:))
                let result = try await delegate.transcribeAudioFile(path: path, polishMode: mode)
                return toolTextResult(id: id, encodable: result)

            case "polish_text":
                guard let text = args["text"]?.stringValue else {
                    return toolErrorResult(id: id, message: "Missing required argument: text")
                }
                let mode = args["polish_mode"]?.stringValue.flatMap(PolishMode.init(rawValue:)) ?? .written
                let output = try await delegate.polishText(text: text, mode: mode)
                let payload: [String: String] = [
                    "raw_text": text,
                    "final_text": output.finalText,
                    "polish_mode": mode.rawValue,
                    "polisher_id": output.polisherId
                ]
                return toolTextResult(id: id, encodable: payload)

            case "get_recent_history":
                let limit = min(100, max(1, args["limit"]?.intValue ?? 20))
                let bundleId = args["app_bundle_id"]?.stringValue
                let query = args["query"]?.stringValue
                let records = await delegate.getRecentHistory(limit: limit, appBundleId: bundleId, query: query)
                return toolTextResult(id: id, encodable: records)

            case "manage_dictionary":
                let action = args["action"]?.stringValue ?? "list"
                switch action {
                case "list":
                    let entries = await delegate.getDictionary()
                    return toolTextResult(id: id, encodable: entries)
                case "upsert":
                    guard let term = args["term"]?.stringValue, !term.isEmpty else {
                        return toolErrorResult(id: id, message: "Missing required argument: term")
                    }
                    let aliases = args["aliases"]?.arrayValue?.compactMap(\.stringValue) ?? []
                    let ok = await delegate.upsertDictionaryTerm(term: term, aliases: aliases)
                    return toolTextResult(id: id, encodable: ["ok": ok ? "true" : "false", "term": term])
                case "delete":
                    guard let term = args["term"]?.stringValue, !term.isEmpty else {
                        return toolErrorResult(id: id, message: "Missing required argument: term")
                    }
                    await delegate.deleteDictionaryTerm(term: term)
                    return toolTextResult(id: id, encodable: ["ok": "true", "deleted_term": term])
                default:
                    return toolErrorResult(id: id, message: "Unsupported action: \(action). Expected list, upsert, or delete.")
                }

            case "get_status":
                let status = await delegate.getStatus()
                return toolTextResult(id: id, encodable: status)

            case "export_diagnostics":
                let dir = args["output_dir"]?.stringValue
                let zipPath = try await delegate.exportDiagnostics(outputDir: dir)
                return toolTextResult(id: id, encodable: [
                    "bundle_path": zipPath,
                    "privacy_notice": "Redacted diagnostics bundle; contains zero audio, transcripts, or clipboard plaintext."
                ])

            default:
                return .failure(id: id, code: -32602, message: "Unknown tool: \(name)")
            }
        } catch {
            return toolErrorResult(id: id, message: error.localizedDescription)
        }
    }

    // MARK: - Resource Read (4 Resources)

    private func handleResourceRead(id: JSONValue, params: JSONValue?) async -> MCPResponse {
        guard let uri = params?.objectValue?["uri"]?.stringValue else {
            return .failure(id: id, code: -32602, message: "Missing resource uri")
        }

        let jsonText: String
        switch uri {
        case "voiceinput://status":
            let status = await delegate.getStatus()
            jsonText = encodeToJSONString(status)
        case "voiceinput://history/recent":
            let records = await delegate.getRecentHistory(limit: 20, appBundleId: nil, query: nil)
            jsonText = encodeToJSONString(records)
        case "voiceinput://dictionary":
            let dict = await delegate.getDictionary()
            jsonText = encodeToJSONString(dict)
        case "voiceinput://diagnostics/latest":
            jsonText = await delegate.latestDiagnosticsSummaryJSON()
        default:
            return .failure(id: id, code: -32002, message: "Resource not found: \(uri)")
        }

        return .success(id: id, result: .object([
            "contents": .array([
                .object([
                    "uri": .string(uri),
                    "mimeType": .string("application/json"),
                    "text": .string(jsonText)
                ])
            ])
        ]))
    }

    private func toolTextResult<T: Encodable>(id: JSONValue, encodable: T) -> MCPResponse {
        let text = encodeToJSONString(encodable)
        return .success(id: id, result: .object([
            "content": .array([
                .object([
                    "type": .string("text"),
                    "text": .string(text)
                ])
            ]),
            "isError": .bool(false)
        ]))
    }

    private func toolErrorResult(id: JSONValue, message: String) -> MCPResponse {
        .success(id: id, result: .object([
            "content": .array([
                .object([
                    "type": .string("text"),
                    "text": .string(message)
                ])
            ]),
            "isError": .bool(true)
        ]))
    }

    private func encodeToJSONString<T: Encodable>(_ value: T) -> String {
        guard let data = try? encoder.encode(value),
              let str = String(data: data, encoding: .utf8) else {
            return "{}"
        }
        return str
    }

    // MARK: - Schemas

    public static let toolDefinitions: [JSONValue] = [
        toolDef(
            name: "capture_dictation",
            description: "Trigger visible on-device voice dictation (Dynamic Island & tray wave animation strictly forced visible) and return the transcribed & polished text.",
            properties: [
                "polish_mode": .object(["type": .string("string"), "enum": .array([.string("raw"), .string("light_cleanup"), .string("written")])]),
                "timeout_seconds": .object(["type": .string("number"), "description": .string("Maximum capture seconds (3-600, default 60)")]),
                "prompt_hint": .object(["type": .string("string"), "description": .string("Optional domain hint displayed to user")])
            ],
            required: []
        ),
        toolDef(
            name: "transcribe_audio_file",
            description: "Transcribe and optionally polish a local audio file (WAV/M4A/CAF) 100% on-device without cloud upload.",
            properties: [
                "file_path": .object(["type": .string("string"), "description": .string("Absolute local path to audio file")]),
                "polish_mode": .object(["type": .string("string"), "enum": .array([.string("raw"), .string("light_cleanup"), .string("written")])])
            ],
            required: ["file_path"]
        ),
        toolDef(
            name: "polish_text",
            description: "Polish raw spoken Chinese/English text into clean written text locally using VoiceInput's post-processing pipeline and personal dictionary.",
            properties: [
                "text": .object(["type": .string("string")]),
                "polish_mode": .object(["type": .string("string"), "enum": .array([.string("raw"), .string("light_cleanup"), .string("written")])])
            ],
            required: ["text"]
        ),
        toolDef(
            name: "get_recent_history",
            description: "Fetch or search recent local voice dictation history stored in SQLite.",
            properties: [
                "limit": .object(["type": .string("integer"), "description": .string("Max records (1-100, default 20)")]),
                "app_bundle_id": .object(["type": .string("string")]),
                "query": .object(["type": .string("string")])
            ],
            required: []
        ),
        toolDef(
            name: "manage_dictionary",
            description: "List, upsert, or delete personal proper-noun dictionary terms used during local post-processing.",
            properties: [
                "action": .object(["type": .string("string"), "enum": .array([.string("list"), .string("upsert"), .string("delete")])]),
                "term": .object(["type": .string("string")]),
                "aliases": .object(["type": .string("array"), "items": .object(["type": .string("string")])])
            ],
            required: ["action"]
        ),
        toolDef(
            name: "get_status",
            description: "Inspect VoiceInput local status: active ASR/Polisher engine, microphone, memory footprint/tier, and pending recovery count.",
            properties: [:],
            required: []
        ),
        toolDef(
            name: "export_diagnostics",
            description: "Export a strictly privacy-redacted local diagnostics .zip bundle (contains zero audio, transcripts, or clipboard text).",
            properties: [
                "output_dir": .object(["type": .string("string"), "description": .string("Optional directory to write the zip bundle")])
            ],
            required: []
        )
    ]

    public static let resourceDefinitions: [JSONValue] = [
        resourceDef(uri: "voiceinput://status", name: "VoiceInput Runtime Status", description: "Live engine, microphone, and memory guard status."),
        resourceDef(uri: "voiceinput://history/recent", name: "Recent Dictation History", description: "Last 20 local dictation records."),
        resourceDef(uri: "voiceinput://dictionary", name: "Personal Dictionary", description: "User's custom canonical terms and aliases."),
        resourceDef(uri: "voiceinput://diagnostics/latest", name: "Latest Diagnostics Summary", description: "Redacted environment and permission diagnostics JSON.")
    ]

    private static func toolDef(name: String, description: String, properties: [String: JSONValue], required: [String]) -> JSONValue {
        .object([
            "name": .string(name),
            "description": .string(description),
            "inputSchema": .object([
                "type": .string("object"),
                "properties": .object(properties),
                "required": .array(required.map { .string($0) })
            ])
        ])
    }

    private static func resourceDef(uri: String, name: String, description: String) -> JSONValue {
        .object([
            "uri": .string(uri),
            "name": .string(name),
            "description": .string(description),
            "mimeType": .string("application/json")
        ])
    }
}
