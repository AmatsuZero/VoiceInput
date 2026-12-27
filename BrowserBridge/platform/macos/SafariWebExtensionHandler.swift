import Foundation
import SafariServices

/// Ultra-thin Safari Web Extension Native Messaging Handler (<130 lines, App Sandbox compatible).
/// Reads `bridge-runtime.json` from the shared App Group container (`group.com.daubert.voiceinput.bridge`)
/// and transparently forwards Wire v1.0 messages (<= 800 KB) to the sole singleton `voiceinput-bridge` daemon
/// over authenticated loopback WebSocket (`ws://127.0.0.1:<port>/ext/v1`).
final class SafariWebExtensionHandler: NSObject, NSExtensionRequestHandling {
    private static let appGroupID = "group.com.daubert.voiceinput.bridge"
    private static let runtimeFileName = "bridge-runtime.json"
    private static let maxMessageBytes = 800 * 1024

    private struct BridgeRuntime: Decodable {
        let port: Int
        let safariToken: String
        let protocolVersion: String
    }

    private static let sharedBridge = SafariLoopbackBridge()

    func beginRequest(with context: NSExtensionContext) {
        guard let item = context.inputItems.first as? NSExtensionItem,
              let message = item.userInfo?[SFExtensionMessageKey] else {
            context.completeRequest(returningItems: nil, completionHandler: nil)
            return
        }

        guard let runtime = loadRuntime() else {
            respond(context: context, payload: [
                "v": "1.0",
                "type": "service.status",
                "payload": [
                    "state": "stopped_by_user",
                    "code": "EXTENSION_DISCONNECTED",
                    "message": "VoiceInput 浏览器伴生服务未运行，请在 VoiceInput 桌面端启动浏览器控制服务。"
                ]
            ])
            return
        }

        guard let jsonData = try? JSONSerialization.data(withJSONObject: message),
              jsonData.count <= Self.maxMessageBytes,
              let text = String(data: jsonData, encoding: .utf8) else {
            respond(context: context, payload: [
                "v": "1.0",
                "type": "task.event",
                "payload": [
                    "kind": "error",
                    "errorCode": "PAYLOAD_TOO_LARGE",
                    "message": "Message exceeds 800 KB Wire v1 ceiling."
                ]
            ])
            return
        }

        Self.sharedBridge.forward(text: text, runtime: runtime) { replyDict in
            self.respond(context: context, payload: replyDict)
        }
    }

    private func loadRuntime() -> BridgeRuntime? {
        guard let containerURL = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: Self.appGroupID) else {
            return nil
        }
        let fileURL = containerURL.appendingPathComponent(Self.runtimeFileName)
        guard let data = try? Data(contentsOf: fileURL) else { return nil }
        return try? JSONDecoder().decode(BridgeRuntime.self, from: data)
    }

    private func respond(context: NSExtensionContext, payload: [String: Any]) {
        let item = NSExtensionItem()
        item.userInfo = [SFExtensionMessageKey: payload]
        context.completeRequest(returningItems: [item], completionHandler: nil)
    }
}

private final class SafariLoopbackBridge {
    private let lock = NSLock()
    private var task: URLSessionWebSocketTask?
    private var currentPort: Int = 0
    private var currentToken: String = ""

    func forward(text: String, runtime: SafariWebExtensionHandler.BridgeRuntime, completion: @escaping ([String: Any]) -> Void) {
        let ws = ensureSocket(runtime: runtime)
        ws.send(.string(text)) { [weak self] sendError in
            if let sendError {
                self?.resetSocket()
                completion([
                    "v": "1.0",
                    "type": "task.event",
                    "payload": [
                        "kind": "error",
                        "errorCode": "EXTENSION_DISCONNECTED",
                        "message": sendError.localizedDescription
                    ]
                ])
                return
            }

            ws.receive { [weak self] result in
                switch result {
                case .success(.string(let replyText)):
                    if let data = replyText.data(using: .utf8),
                       let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
                        completion(obj)
                        return
                    }
                    completion(["ok": true])
                case .success:
                    completion(["ok": true])
                case .failure(let err):
                    self?.resetSocket()
                    completion([
                        "v": "1.0",
                        "type": "task.event",
                        "payload": [
                            "kind": "error",
                            "errorCode": "EXTENSION_DISCONNECTED",
                            "message": err.localizedDescription
                        ]
                    ])
                }
            }
        }
    }

    private func ensureSocket(runtime: SafariWebExtensionHandler.BridgeRuntime) -> URLSessionWebSocketTask {
        lock.lock()
        defer { lock.unlock() }
        if let existing = task, currentPort == runtime.port, currentToken == runtime.safariToken {
            return existing
        }
        task?.cancel(with: .goingAway, reason: nil)
        let url = URL(string: "ws://127.0.0.1:\(runtime.port)/ext/v1")!
        var req = URLRequest(url: url)
        req.setValue(runtime.safariToken, forHTTPHeaderField: "X-VoiceInput-Safari-Token")
        let ws = URLSession(configuration: .ephemeral).webSocketTask(with: req)
        ws.resume()
        task = ws
        currentPort = runtime.port
        currentToken = runtime.safariToken
        return ws
    }

    private func resetSocket() {
        lock.lock()
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        lock.unlock()
    }
}
