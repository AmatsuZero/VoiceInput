import Foundation
import VoiceInputCore

/// Sendable, Codable representation of arbitrary JSON values for MCP JSON-RPC 2.0.
public enum JSONValue: Codable, Equatable, Sendable {
    case null
    case bool(Bool)
    case int(Int)
    case double(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let b = try? container.decode(Bool.self) {
            self = .bool(b)
        } else if let i = try? container.decode(Int.self) {
            self = .int(i)
        } else if let d = try? container.decode(Double.self) {
            self = .double(d)
        } else if let s = try? container.decode(String.self) {
            self = .string(s)
        } else if let arr = try? container.decode([JSONValue].self) {
            self = .array(arr)
        } else if let obj = try? container.decode([String: JSONValue].self) {
            self = .object(obj)
        } else {
            throw DecodingError.dataCorruptedError(in: container, debugDescription: "Unsupported JSON value")
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .null: try container.encodeNil()
        case .bool(let b): try container.encode(b)
        case .int(let i): try container.encode(i)
        case .double(let d): try container.encode(d)
        case .string(let s): try container.encode(s)
        case .array(let a): try container.encode(a)
        case .object(let o): try container.encode(o)
        }
    }

    public var stringValue: String? {
        if case .string(let s) = self { return s }
        return nil
    }

    public var intValue: Int? {
        if case .int(let i) = self { return i }
        if case .double(let d) = self { return Int(d) }
        return nil
    }

    public var doubleValue: Double? {
        if case .double(let d) = self { return d }
        if case .int(let i) = self { return Double(i) }
        return nil
    }

    public var boolValue: Bool? {
        if case .bool(let b) = self { return b }
        return nil
    }

    public var objectValue: [String: JSONValue]? {
        if case .object(let o) = self { return o }
        return nil
    }

    public var arrayValue: [JSONValue]? {
        if case .array(let a) = self { return a }
        return nil
    }
}

public struct MCPRequest: Codable, Sendable {
    public let jsonrpc: String
    public let id: JSONValue?
    public let method: String
    public let params: JSONValue?
}

public struct MCPErrorObject: Codable, Sendable, Equatable {
    public let code: Int
    public let message: String

    public init(code: Int, message: String) {
        self.code = code
        self.message = message
    }
}

public struct MCPResponse: Codable, Sendable {
    public let jsonrpc: String
    public let id: JSONValue
    public let result: JSONValue?
    public let error: MCPErrorObject?

    public static func success(id: JSONValue, result: JSONValue) -> MCPResponse {
        MCPResponse(jsonrpc: "2.0", id: id, result: result, error: nil)
    }

    public static func failure(id: JSONValue, code: Int, message: String) -> MCPResponse {
        MCPResponse(jsonrpc: "2.0", id: id, result: nil, error: MCPErrorObject(code: code, message: message))
    }
}

public struct MCPStatusSnapshot: Codable, Sendable, Equatable {
    public let appVersion: String
    public let phase: String
    public let activeASREngine: String
    public let activePolisher: String
    public let activeMicrophone: String
    public let polishMode: String
    public let memoryFootprintMB: Double
    public let memoryTier: String
    public let memoryPressure: String
    public let pendingRecoveryCount: Int
    public let privacyGuarantee: String

    public init(
        appVersion: String,
        phase: String,
        activeASREngine: String,
        activePolisher: String,
        activeMicrophone: String,
        polishMode: String,
        memoryFootprintMB: Double,
        memoryTier: String,
        memoryPressure: String,
        pendingRecoveryCount: Int,
        privacyGuarantee: String = "100% local on-device; visible UI mandatory for mic capture"
    ) {
        self.appVersion = appVersion
        self.phase = phase
        self.activeASREngine = activeASREngine
        self.activePolisher = activePolisher
        self.activeMicrophone = activeMicrophone
        self.polishMode = polishMode
        self.memoryFootprintMB = memoryFootprintMB
        self.memoryTier = memoryTier
        self.memoryPressure = memoryPressure
        self.pendingRecoveryCount = pendingRecoveryCount
        self.privacyGuarantee = privacyGuarantee
    }
}

/// Platform-agnostic delegate implemented by the running VoiceInput host (or a test double).
public protocol MCPBackendDelegate: Sendable {
    func captureDictation(polishMode: PolishMode?, timeoutSeconds: Double, promptHint: String?) async throws -> DictationResult
    func transcribeAudioFile(path: String, polishMode: PolishMode?) async throws -> DictationResult
    func polishText(text: String, mode: PolishMode) async throws -> (finalText: String, polisherId: String)
    func getRecentHistory(limit: Int, appBundleId: String?, query: String?) async -> [DictationRecord]
    func getDictionary() async -> [DictionaryEntry]
    func upsertDictionaryTerm(term: String, aliases: [String]) async -> Bool
    func deleteDictionaryTerm(term: String) async
    func getStatus() async -> MCPStatusSnapshot
    func exportDiagnostics(outputDir: String?) async throws -> String
    func latestDiagnosticsSummaryJSON() async -> String
}
