import Foundation
import VoiceInputMCP

/// `voiceinput-mcp`: Stdio MCP bridge embedded inside `VoiceInput.app/Contents/MacOS/voiceinput-mcp`.
/// Forwards newline-delimited JSON-RPC 2.0 requests from Claude Code / Codex / Cursor
/// over the owner-only `0600` local Unix Domain Socket (`~/Library/Application Support/VoiceInput/mcp.sock`).
final class StdioMCPBridge {
    private let socketURL: URL
    private var client: LocalMCPUnixClient?

    init() {
        if let custom = ProcessInfo.processInfo.environment["VOICEINPUT_MCP_SOCKET"], !custom.isEmpty {
            self.socketURL = URL(fileURLWithPath: custom)
        } else {
            self.socketURL = LocalMCPSocketDefaults.defaultSocketURL()
        }
    }

    func run() {
        while let line = readLine(strippingNewline: true) {
            let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { continue }

            let isNotification: Bool = {
                guard let d = trimmed.data(using: .utf8),
                      let req = try? JSONDecoder().decode(MCPRequest.self, from: d) else { return false }
                return req.id == nil
            }()

            guard let active = ensureConnected() else {
                if !isNotification, let errLine = makeHostUnavailableResponse(for: trimmed) {
                    writeStdoutLine(errLine)
                }
                continue
            }

            do {
                if isNotification {
                    try active.sendNotificationLine(trimmed)
                } else {
                    let reply = try active.sendLineAndReceive(trimmed)
                    writeStdoutLine(reply)
                }
            } catch {
                client?.close()
                client = nil
                if !isNotification, let errLine = makeHostUnavailableResponse(for: trimmed) {
                    writeStdoutLine(errLine)
                }
            }
        }
    }

    private func ensureConnected() -> LocalMCPUnixClient? {
        if let existing = client { return existing }
        let fresh = LocalMCPUnixClient()
        do {
            try fresh.connect(socketURL: socketURL)
            client = fresh
            return fresh
        } catch {
            return nil
        }
    }

    private func writeStdoutLine(_ line: String) {
        var data = Data(line.utf8)
        data.append(0x0A)
        FileHandle.standardOutput.write(data)
    }

    private func makeHostUnavailableResponse(for line: String) -> String? {
        guard let data = line.data(using: .utf8),
              let req = try? JSONDecoder().decode(MCPRequest.self, from: data),
              let reqId = req.id else {
            return nil
        }
        let resp = MCPResponse.failure(
            id: reqId,
            code: -32001,
            message: "VoiceInput 本地 MCP 服务未开启或应用未运行，请在 VoiceInput 偏好设置 → 权限、诊断与 MCP 中开启。"
        )
        guard let out = try? JSONEncoder().encode(resp) else { return nil }
        return String(data: out, encoding: .utf8)
    }
}

StdioMCPBridge().run()
