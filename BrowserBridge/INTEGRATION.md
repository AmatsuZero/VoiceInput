# VoiceInput Browser Bridge (`voiceinput-bridge`) 接入与部署指南

`voiceinput-bridge` 是 VoiceInput 配套的独立全机单例本地伴生服务（Go 零 CGO 单二进制），同时承担两项职责：

1. **标准通用 Browser MCP Server**：供 **Manus Desktop、Workbuddy、豆包、Claude Desktop、Cursor** 等任意标准 MCP 客户端直连控制用户当前已登录的 Chrome / Safari 浏览器（无需安装程序员终端 CLI，内置方式 A 安全边界与高风险人工确认）。
2. **沙箱化 Agent Bridge**：供 Chrome / Safari 侧边面板发起自然语言与本地语音指令，按需驱动本机已安装的 Claude Code 或 Codex 在严格隔离的浏览器沙箱中执行任务。

---

## 一、接入任意通用外部 MCP 客户端（Manus / Workbuddy / 豆包 / Claude Desktop / Cursor）

### 方式 1：标准 MCP `stdio`（推荐，零手动配置 Token）

在任意支持标准 MCP 的客户端设置中添加如下配置（开发期将路径替换为 `BrowserBridge/dist/darwin-arm64/voiceinput-bridge` 或正式打包路径）：

```json
{
  "mcpServers": {
    "voiceinput-browser": {
      "command": "/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge",
      "args": ["mcp-stdio"]
    }
  }
}
```

### 方式 2：Streamable HTTP（供仅支持远程/本地 HTTP MCP 的客户端）

通过控制面 RPC `bridge.get_mcp_config`（或读取 `0600` 文件 `~/Library/Application Support/VoiceInput/bridge/external-mcp.token`）获取本地端点与令牌：

- **Endpoint**：`http://127.0.0.1:19210/mcp`（端口池按 `19210 → 19211 → 19212` 自动探测）
- **Header**：`Authorization: Bearer <external-mcp.token>`

### 外部客户端标准工作流

1. 调用 `browser_session_start(goal, client_name?, browser?, url?)` 向浏览器侧申请授权并锁定全机唯一任务租约。
2. 调用 `browser_snapshot` 获取 `snapshot_id` 与短整数 `[ref]`，随后执行 `browser_navigate` / `browser_click` / `browser_type` / `browser_scroll` / `browser_screenshot` / `browser_extract_text` 等纯浏览器动作。
3. 命中表单提交、发送消息、支付下单、删除数据或登录验证码时，工具自动长时挂起（≥5 分钟）等待用户在浏览器中确认或接管。
4. 任务完成后调用 `browser_session_end(summary?)` 释放租约（客户端异常断开、空闲 3 分钟或用户点击 Stop 也会自动确定性释放）。

---

## 二、VoiceInput 主 App 集成（打包、托管启停与本地语音 IPC）

### 1. 二进制构建与打包

```bash
cd BrowserBridge
make build-darwin    # -> dist/darwin-arm64/voiceinput-bridge
make build-windows   # -> dist/windows-amd64/voiceinput-bridge.exe & dist/windows-arm64/voiceinput-bridge.exe
```

将 `dist/darwin-arm64/voiceinput-bridge` 放入 `VoiceInput.app/Contents/Helpers/voiceinput-bridge`，并使用 `SMAppService` 注册 `platform/macos/com.daubert.voiceinput.bridge.plist`。

### 2. 控制面 JSON-RPC（`daemon.sock` / `\\.\pipe\voiceinput-bridge-v1`）

行分隔 NDJSON JSON-RPC 2.0，支持方法：

| 方法 | 用途 |
| --- | --- |
| `bridge.health` | 查询 PID、WS 端口、RSS 内存、已连接浏览器数、`activeTask`、`availableAgents`、`circuitBreaker` 与脱敏日志路径 |
| `bridge.get_pairing_code` | 获取/刷新 6 位 Chrome 首次配对码（120s 有效，5 次失败锁 60s） |
| `bridge.get_mcp_config` | 一键复制给 Manus / Workbuddy / 豆包 / Claude Desktop / Cursor 的 `mcp-stdio` JSON 与 HTTP Token |
| `bridge.reset_pairings` | 清空已配对浏览器并轮换 Token |
| `bridge.stop_active_task` | 触发 ≤300ms 确定性 Stop |
| `bridge.shutdown` | 传入 `{"reason":"user_stopped"}` 正常停机并落盘禁止复活状态 |

### 3. 预留本地语音 IPC 契约（`voice.sock` + `voice.token`）

VoiceInput 主 App 开发完成后，只需按以下最小协议监听 `~/Library/Application Support/VoiceInput/voice.sock`（Windows：`\\.\pipe\voiceinput-voice-v1`）并在每次启动时原子写入 `0600` 256-bit 随机令牌至 `voice.token`：

1. `voiceinput-bridge` 连入后首帧发送 `{"jsonrpc":"2.0","id":"auth","method":"voice.auth","params":{"token":"..."}}`，主 App 校验通过返回 `{"jsonrpc":"2.0","id":"auth","result":{"ok":true}}`。
2. 收到 `voice.start` / `voice.stop` / `voice.cancel` 后，主 App 复用本地麦克风与转写引擎，通过通知帧 `{"jsonrpc":"2.0","method":"voice.event","params":{...}}` 持续推送 `level` / `partial` / `polishing` / `final` / `error`。
3. 双向松耦合：主 App 未运行或中途退出时，`voiceinput-bridge` 自动向插件广播 `voice.status({ voiceAvailable: false })`，绝不影响浏览器文字任务与外部 MCP 客户端控制。独立联调时可用 `voiceinput-bridge daemon --mock-voice` 启动内置模拟语音流。

---

## 三、Safari Web Extension（`.appex`）与 Chrome 插件对接

- **Safari**：将 `platform/macos/SafariWebExtensionHandler.swift` 纳入 Safari Extension Target，并在主 App 与 `.appex` 的 Entitlements 中共同声明 App Group `group.com.daubert.voiceinput.bridge`（Team ID：`PPV4JP2JKT`）。
- **Chrome**：默认优先直连 `ws://127.0.0.1:19210/ext/v1`（按 `19210→19211→19212` 探测）并通过 6 位配对码换取持久 `deviceToken`；可选安装 `platform/macos/com.daubert.voiceinput.bridge.chrome.json` 启用 Native Messaging 零配对通道。
- **共享契约**：严格遵循 `contracts/protocol.v1.schema.json` 与 `contracts/risk-rules.v1.json`。
