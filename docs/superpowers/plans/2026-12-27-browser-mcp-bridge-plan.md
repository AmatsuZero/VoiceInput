# VoiceInput 本地伴生服务（统一 Browser MCP Server + Agent Bridge）分阶段实施计划

- **日期**：2026-12-27
- **上游设计文档**：`docs/superpowers/specs/2026-12-27-browser-mcp-bridge-design.md`（已定稿并提交至 `feat/browser-mcp-bridge`）
- **关联并行计划**：`feat/browser-extension` 分支 `docs/superpowers/plans/2026-12-27-browser-extension-plan.md`（顶层目录 `BrowserExtension/`）
- **工作分支与目录**：`feat/browser-mcp-bridge`（`/Users/daubert/VoiceInput/.worktrees/browser-mcp-bridge`）
- **本机实测环境**：macOS `27.3.1`（arm64）、Go `go1.26.12 darwin/arm64`、Swift `6.4.4`、Claude Code `2.1.352`、Codex CLI `0.180.0`、Apple Team ID `PPV4JP2JKT`（Bundle 前缀 `com.daubert.voiceinput`）
- **总周期预估**：约 **8–9 个有效开发日**（按 6 个可独立验证阶段推进；内置 `MockVoiceClient` 与 `tools/mock-extension`，不阻塞于 `main` 主 App 或 `feat/browser-extension` 的并行开发进度）

---

## 0. 技术选型与零冲突仓库边界

### 0.1 实现阶段技术选型（落实设计文档 §3 & §12）

- **核心语言与构建纪律**：**Go 1.26，强制 `CGO_ENABLED=0` 零 CGO 静态编译**。一条命令即可构建 macOS（`darwin/arm64`）与 Windows（`windows/amd64`、`windows/arm64`）单一无依赖原生可执行文件 `voiceinput-bridge`（`voiceinput-bridge.exe`），满足待机 RSS **≤ 25 MB**、冷启动 **< 50 ms** 及 macOS Developer ID 签名公证零外置运行时要求。
- **精选纯 Go 依赖（零 CGO、宽松开源协议）**：
  - **统一 MCP Server**：官方 `github.com/modelcontextprotocol/go-sdk`（原生提供 Streamable HTTP `/mcp`、SSE 长时保活、MCP `notifications/progress` 与 stdio 传输，避免手写协议栈漂移）。
  - **WebSocket 网关**：`github.com/coder/websocket`（原生基于 `context.Context` 取消、细粒度 `Origin`/`Host` 守门与精确单帧体积上限控制，无空闲 goroutine 泄漏）。
  - **跨平台 OS 原语**：`golang.org/x/sys/unix`（macOS `flock`、独立进程组 `Setpgid`/`Kill(-pgid)`、`LOCAL_PEERPID` 与进程启动时间校验）；`github.com/Microsoft/go-winio` + `golang.org/x/sys/windows`（仅在 `//go:build windows` 下编译，实现 Named Pipe 用户 ACL、`CreateMutexW` 与 Win32 子 Job Object）。
  - **标识与图像兜底**：`github.com/google/uuid`（`uuid.NewV7()` 生成单调有序 `msgId` / `cmdId`）；Go 标准库 `image/jpeg` + `golang.org/x/image/draw`（纯 Go，负责分片重组校验与极端高 DPI 截图服务端兜底缩放）。
  - **脱敏滚动日志**：Go 标准库 `log/slog` 自定义白名单脱敏 JSONL Handler + 滚动切分器（单文件 ≤ 5 MB、7 天自动清理、写盘失败静默降级至内存环形缓冲）。
- **测试与独立联调体系**：
  - **单元与并发竞态测试**：`go test -race ./...`（覆盖单例锁、熔断器、Wire v1 契约、安全闸门、防重放与状态机）。
  - **无浏览器联调桩（`tools/mock-extension`）**：模拟 Chrome Native Messaging / WS 配对、Safari 句柄、多窗口 `TASK_BUSY`、MV3 Service Worker 休眠重连与 `cmdId` 缓存对账、高风险确认与验证码页面，保证在插件未合入前可独立跑通 100% 核心链路。
  - **真实本机 CLI 沙箱红队测试（`tests/sandbox`）**：直接驱动本机 Claude Code `2.1.352` 与 Codex `0.180.0` 对抗恶意 Prompt Injection 页面，验证严格浏览器沙箱零逃逸与旧版 CLI Fail-Closed 拒绝。

### 0.2 零冲突仓库边界（`BrowserBridge/`）

`main` 分支已占用 `App/`、`Packages/`、`MCPBridge/`（主 App 听写专用 `voiceinput-mcp`）、`Resources/` 与 `project.yml`；并行分支 `feat/browser-extension` 占用 `BrowserExtension/`。为保证后续三方合入 **100% 零路径冲突**，本地伴生服务的全部 Go 核心、共享协议 Schema、外置风险词库、macOS/Windows 打包模板与测试桩统一收敛在独立顶层目录 **`BrowserBridge/`**：

```text
BrowserBridge/
├── go.mod
├── go.sum
├── Makefile                                    # build-darwin / build-windows / test / test-race / verify-schema / verify-sandbox
├── contracts/
│   ├── protocol.v1.schema.json                 # 与 BrowserExtension 双向对账的 Wire v1.0 JSON Schema 单一真源
│   └── risk-rules.v1.json                      # 外置中英文高风险语义词库 + 登录/验证码特征（//go:embed 默认内置 + 支持外部覆盖）
├── cmd/
│   └── voiceinput-bridge/
│       └── main.go                             # 唯一二进制入口：daemon / native-host / mcp-stdio 三子命令分发
├── internal/
│   ├── config/
│   │   ├── paths.go                            # macOS / Windows 路径解析（bridge/, ipc/, Logs/, workspaces/, App Group）
│   │   └── flags.go                            # CLI 参数定义（--control-sock, --voice-sock, --voice-token-file, --manual-restart 等）
│   ├── logging/
│   │   └── redacted_logger.go                  # 白名单字段脱敏 JSONL 滚动日志（≤5MB, 7天, 失败降级内存环形缓冲）
│   ├── protocol/
│   │   ├── envelope.go                         # Wire v1 信封、UUIDv7、≤800KB 体积守门、ChunkAssembler 分片重组
│   │   ├── messages.go                         # 全量消息类型与 payload（hello/pair/ping/task/command/approval/takeover/voice/service）
│   │   └── errors.go                           # 全量结构化错误码常量（含 SERVICE_CRASH_LOOP / SERVICE_STOPPED_BY_USER）
│   ├── lifecycle/
│   │   ├── lock_unix.go                        # macOS flock(LOCK_EX|LOCK_NB) 单例锁 + 僵尸锁探测回收 + 0600 runtime.json
│   │   ├── lock_windows.go                     # Windows Local\VoiceInputBridgeDaemonV1 命名互斥体（//go:build windows）
│   │   ├── state.go                            # 0600 lifecycle.json 原子读写：区分 user_stopped vs crashed + 60s≥3次熔断器
│   │   ├── journal.go                          # 0600 零正文 active-task-journal.json 检查点 + 重启孤儿 Agent 进程精准清理
│   │   ├── process_unix.go                     # Setpgid 进程组托管 + 进程启动时间核验 + SIGINT→500ms→SIGKILL(-pgid)
│   │   └── process_windows.go                  # 仅绑定 Agent 子进程的 Win32 子 Job Object + Ctrl+Break→500ms→TerminateJobObject
│   ├── control/
│   │   ├── server.go                           # daemon.sock (0600) / \\.\pipe\voiceinput-bridge-v1 NDJSON JSON-RPC 2.0 控制面
│   │   ├── handlers.go                         # bridge.health / get_pairing_code / get_mcp_config / reset_pairings / stop_active_task / shutdown
│   │   └── shim_client.go                      # 薄垫片公共客户端：读 lifecycle.json 判停机/熔断、按需有界拉起与 UDS/Pipe 接入
│   ├── gateway/
│   │   ├── server.go                           # 127.0.0.1 端口池(19210→19211→19212) HTTP/WS 服务（严格 Host + Origin 校验）
│   │   ├── pairing.go                          # Chrome 6位配对码(120s, 5错锁60s) + 0600 paired-clients.json + safariToken 轮换
│   │   ├── registry.go                         # ClientRegistry（多浏览器/多窗口 windowId 路由、15-20s ping/pong、断连状态对账）
│   │   └── native_bridge.go                    # Chrome Native Messaging 4字节小端长度前缀帧编解码与会话转发
│   ├── driver/
│   │   ├── driver.go                           # 可插拔 BrowserDriver 接口 + Capabilities（为 v2 SafariOfficialMCP/ChromeCDP 留口）
│   │   └── webextension_driver.go              # v1 主驱动：cmdId 追踪、timeoutMs、只读1次重试、带副作用禁换 cmdId 仅查缓存
│   ├── safety/
│   │   ├── scope.go                            # TaskScope（allowedTabIds、仅允许 close Agent 自建页、非 http(s) 协议硬拒）
│   │   ├── snapshot_store.go                   # 仅内存驻留 refMeta[snapshot_id][ref] 表 + 紧凑文本 ≤3500 tokens 截断 + STALE_REF
│   │   ├── rules.go                            # 双层风险判定引擎（Layer1 refMeta 确定性规则 + Layer2 intent 审计 + 插件上报承接）
│   │   └── gate.go                             # ≥5分钟长时挂起、单次有效 approvedRequestId 签发与消耗、断线作废旧 requestId
│   ├── mcpserver/
│   │   ├── server.go                           # Streamable HTTP (/mcp) + 内部/外部双态 Bearer Token + 15s SSE/progress 保活 + UDS mcp-stdio
│   │   ├── external_session.go                 # 外部通用 MCP 客户端(Manus/Workbuddy/豆包等)会话握手、3分钟空闲回收与断连释放
│   │   └── tools.go                            # 2 个会话工具(session_start/end) + 15 个高信噪比 browser_* 页面工具
│   ├── agent/
│   │   ├── adapter.go                          # AgentAdapter 接口、GUI PATH 补全、Fail-Closed 沙箱能力探针、隔离空工作目录管理
│   │   ├── claude_adapter.go                   # Claude Code stream-json + --resume + --tools "" + --strict-mcp-config + --safe-mode
│   │   ├── codex_adapter.go                    # Codex app-server 主通道 + exec --json 降级（强制 --disable shell_tool 等 + 审批兜底拒签）
│   │   ├── event_mapper.go                     # 分层事件归并：面向用户的中文 step_update 时间线 + 可折叠脱敏 mcp_call 明细
│   │   └── orchestrator.go                     # Singleton Task Manager、ActiveTaskLease、≤300ms Stop 取消树、interrupted/resume/discard
│   ├── voice/
│   │   ├── client.go                           # VoiceIPCClient（macOS voice.sock / Windows Named Pipe、voice.token 热读、voice.status 广播）
│   │   └── mock_client.go                      # 内置 MockVoiceClient（覆盖正常流式转写、VOICE_UNAVAILABLE、VOICE_BUSY、来电中断）
│   └── shim/
│       ├── native_host.go                      # `voiceinput-bridge native-host` 极薄转发垫片（严守不复活 user_stopped 与熔断上报）
│       └── mcp_stdio.go                        # `voiceinput-bridge mcp-stdio` 极薄 MCP stdio 转发垫片
├── platform/
│   ├── macos/
│   │   ├── SafariBridgeHandler/
│   │   │   └── SafariWebExtensionHandler.swift # ≤150行极薄 Swift Handler（读 App Group safari-runtime.json → 127.0.0.1 汇聚）
│   │   ├── com.daubert.voiceinput.browser-bridge.plist.tmpl  # LaunchAgent/SMAppService 模板（KeepAlive.Crashed=true, ThrottleInterval=5）
│   │   ├── com.voiceinput.browser_bridge.chrome.json.tmpl    # macOS Chrome Native Messaging Host Manifest 模板
│   │   └── scripts/
│   │       ├── install-dev-manifests.sh        # 开发期一键注册 Chrome Native Host & 用户级 LaunchAgent
│   │       └── package-helper.sh               # 编译 + Hardened Runtime 签名供 VoiceInput.app/Contents/Helpers/ 打包
│   └── windows/
│       └── com.voiceinput.browser_bridge.chrome.json.tmpl    # Windows Chrome Native Host Manifest 预留模板
├── tools/
│   └── mock-extension/
│       └── main.go                             # 无浏览器联调测试桩（Chrome WS/Native、多窗口 TASK_BUSY、休眠重连、高风险确认模拟）
└── tests/
    ├── integration/                            # 单例锁、主 App 崩溃隔离、主动停机禁复活、60s 3次熔断、Stop≤300ms、防重放测试
    └── sandbox/                                # 本机真实 Claude Code / Codex Prompt Injection 逃逸测试与旧版 CLI Fail-Closed 测试
```

---

## 1. 分阶段实施路线（6 个阶段）

### 阶段 1：工程脚手架、Wire v1 契约、单实例锁与崩溃熔断状态机（Day 1–1.5）

**目标**：建立零 CGO 跨平台编译基线，固化与插件侧对齐的协议信封、全机进程单例锁、脱敏滚动日志、持久化生命周期熔断状态机及本地控制面。

**核心任务**：
1. **T1.1 初始化 Go 模块、配置路径与脱敏滚动日志（TDD）**
   - 在 `BrowserBridge/` 下初始化 `go.mod`、`Makefile`（含 `build-darwin`、`build-windows`、`test-race`）。
   - 实现 `internal/config/paths.go` & `flags.go`：统一管理 macOS（`~/Library/Application Support/VoiceInput/bridge/`、`~/Library/Logs/VoiceInput/`、`App Group`）与 Windows（`%LOCALAPPDATA%\VoiceInput\`）路径，以及 `--control-sock`、`--voice-sock`、`--voice-token-file`、`--app-group-dir`、`--manual-restart`、`--mock-voice` 等参数。
   - 实现 `internal/logging/redacted_logger.go`：基于白名单元数据字段输出 JSONL 至 `bridge-YYYY-MM-DD.jsonl`（单文件 ≤ 5 MB、7 天保留、写盘失败降级内存环形缓冲），严禁落盘 Prompt/语音/DOM/表单输入值/Base64。
2. **T1.2 固化共享协议契约 `contracts/protocol.v1.schema.json` 与 `internal/protocol/`（TDD）**
   - 编写与 `BrowserExtension/src/shared/protocol/schema.ts` 字段完全一致的 `protocol.v1.schema.json`（覆盖 `hello`/`hello.ack`、`pair.*`、`ping`/`pong`、`service.status`、`task.*`、`command.*`、`approval.*`、`takeover.*`、`voice.*`）。
   - 实现 `envelope.go` / `messages.go` / `errors.go`：UUIDv7 生成、出站/入站单条负载 **≤ 800 KB** 硬守门、标准分片重组器 `ChunkAssembler`（`chunkIndex`/`chunkTotal`/`chunkGroupId`）、15 个原子动作结构与全量错误码常量（含 `SERVICE_CRASH_LOOP`、`SERVICE_STOPPED_BY_USER`、`UNCERTAIN_SIDE_EFFECT`）。
3. **T1.3 实现跨平台全机单实例锁与进程组/子 Job Object 管理（TDD）**
   - `lock_unix.go`：对 `0700` 目录下的 `bridge.lock` 执行非阻塞 `flock(LOCK_EX|LOCK_NB)`，取锁失败时通过 `daemon.sock` 健康探针区分「活跃单例（干净返回 exit 0）」与「僵尸锁（回收接管）」；成功后原子写 `0600` `runtime.json`。
   - `lock_windows.go`（`//go:build windows`）：通过 `CreateMutexW("Local\\VoiceInputBridgeDaemonV1")` 实现同语义单实例互斥。
   - `process_unix.go` & `process_windows.go`：macOS 子进程统一 `Setpgid: true` 并记录进程启动时间戳（防 PID 复用误杀）；Windows 为每个 Agent 任务创建独立子 Job Object（严禁将 Daemon 自身挂入随主 App 死亡的父 Job Object）。
4. **T1.4 实现 `lifecycle.json` 熔断状态机与 `active-task-journal.json`（TDD）**
   - `state.go`：原子读写 `0600` `lifecycle.json`，完整实现三分支逻辑：
     - 主动关闭/关闭开关：`desiredState = "stopped_by_user" | "disabled"`、`lastExitReason = "user_stopped"`，注销保活并 exit `0`；
     - 偶发崩溃恢复：将崩溃时间压入 `crashWindowTimestamps` 并裁剪 60 秒外记录，`< 3` 次正常启动；
     - 连续崩溃熔断：60 秒内 `≥ 3` 次置 `circuitBreaker.state = "open"`（`reason: "crash_loop_3_in_60s"`），停止自动保活并以 exit `0` 安全退出；仅 `--manual-restart` 复位。
   - `journal.go`：实现零正文任务检查点 `active-task-journal.json`（`taskId`, `sessionId`, `agentId`, `agentSessionId`, `agentPgid`, `agentStartTime`, `windowId`, `allowedTabIds`, `pendingSideEffectCmdId`, `state`）及重启时孤儿 Agent 进程清理器。
5. **T1.5 实现本地控制面 `daemon.sock` 与极薄垫片基础客户端**
   - `internal/control/server.go` & `handlers.go`：监听 `0600` `daemon.sock`（Windows Named Pipe `\\.\pipe\voiceinput-bridge-v1`），实现 NDJSON JSON-RPC 2.0：`bridge.health`、`bridge.get_pairing_code`、`bridge.get_mcp_config`（导出供 Manus/Workbuddy/豆包一键粘贴的 `stdio` / HTTP MCP 配置）、`bridge.reset_pairings`、`bridge.stop_active_task`、`bridge.shutdown({ reason })`；Daemon 就绪后向 `stdout` 输出单行 ready JSON。
   - `internal/control/shim_client.go`：薄垫片连接前优先校验 `lifecycle.json`——遇到 `desiredState != "running"` 直接返 `SERVICE_STOPPED_BY_USER`（绝不复活），遇到 `circuitBreaker.state == "open"` 直接返 `SERVICE_CRASH_LOOP`（附日志路径），仅当 `desiredState == "running"` 且熔断关闭时有界拉起一次 Daemon。

**阶段 1 验收门禁**：
- `make build-darwin && make build-windows`（`CGO_ENABLED=0`）零告警一次通过；
- `go test -race ./internal/config/... ./internal/logging/... ./internal/protocol/... ./internal/lifecycle/... ./internal/control/...` 全绿（含 5 并发单例锁、主动关闭禁复活、60 秒 3 次崩溃熔断与 `--manual-restart` 复位单测）。

---

### 阶段 2：双端插件网关、安全配对、`BrowserDriver` 与 MV3 防重放（Day 2.5–3.5）

**目标**：打通 Chrome（Native Messaging 薄垫片 + `127.0.0.1` WS 兜底配对）与 Safari（App Group Token 转发）双浏览器接入通道，完成可插拔 `BrowserDriver` 抽象与断线防重放对账。

**核心任务**：
1. **T2.1 实现 `127.0.0.1` 端口池 HTTP/WS 网关与防伪造校验（TDD）**
   - `internal/gateway/server.go`：严格仅绑定 `127.0.0.1`，按顺序探测 `19210 → 19211 → 19212`（支持 `--ws-port` 覆盖）；WS `/ext/v1` 握手严格校验 `Host: 127.0.0.1:<port>` 与 `Origin: chrome-extension://<id>`（任何 `http://`、`https://` 或非法 Host 直接 `403`）；单帧读取上限 800 KB。
2. **T2.2 实现 Chrome 6 位配对码状态机与 Safari 轮换令牌（TDD）**
   - `internal/gateway/pairing.go`：
     - Chrome WS 首次连接生成 6 位随机配对码（120 秒有效、连续输错 5 次锁定 60 秒），双向确认后签发 256-bit `deviceToken` 原子落盘 `0600` `paired-clients.json`；
     - Daemon 启动时若配置了 `--app-group-dir`，原子写入 `safari-runtime.json`（含实际 `wsPort` 与当次启动轮换的 256-bit `safariToken`），Safari `.appex` 凭该 Token 免配对直连。
3. **T2.3 实现 `ClientRegistry`、心跳保活与 Chrome Native Messaging 垫片（TDD）**
   - `internal/gateway/registry.go`：按 `clientInstanceId` 与 `windowId` 维护多浏览器/多窗口在线表；每 15–20 秒发送 `ping`/`pong` 保活；`hello.ack` 统一填充 `availableAgents`、`voiceAvailable`、`activeTask`、`interruptedTask?`；多窗口场景下同步全局活跃任务状态。
   - `internal/gateway/native_bridge.go` & `internal/shim/native_host.go`：实现 Chrome 标准 4 字节小端长度前缀 stdio 协议，经 `daemon.sock` 透明转发至唯一 Daemon；当 Daemon 处于停机或熔断态时，直接向插件输出标准 `service.status`（`SERVICE_STOPPED_BY_USER` / `SERVICE_CRASH_LOOP`）后退出。
4. **T2.4 实现 `BrowserDriver` 接口与 `WebExtensionDriver` 防重放逻辑（TDD）**
   - `internal/driver/driver.go`：定义干净的可插拔 `BrowserDriver` 接口（`ID`, `Capabilities`, `ListClients`, `Execute`, `AbortTask`），预留二期挂载 `SafariOfficialMCPDriver` 与 `ChromeCDPDriver` 扩展位。
   - `internal/driver/webextension_driver.go`：每条 `command.exec` 分配唯一 UUIDv7 `cmdId` 与显式 `timeoutMs`（默认 `15000`，`wait_for` 最高 `30000`）；遇到传输瞬断或 MV3 休眠重连时：
     - 纯只读动作（`snapshot`/`screenshot`/`extract_text`/`tabs.list`）等待重连后退避 500 ms 自动重试 1 次；
     - 带副作用动作（`click`/`type`/`press_key`/`select_option`）**严禁更换新 `cmdId` 自动重放**——重连后先按原 `cmdId` 发送 `command.query_cache`，命中则直接返回缓存结果，未命中则返回 `UNCERTAIN_SIDE_EFFECT` 交由上层暂停或重新 `snapshot`。
5. **T2.5 编写无浏览器联调桩 `tools/mock-extension`**
   - 支持以 CLI 标志切换模式：正常执行模式（模拟抖音搜索 MrBeast 快照与 300 KB 截图）、外部 MCP 会话授权握手模式（响应 `task.external_request` 返回 `accept`/`reject`）、多窗口并发 `TASK_BUSY` 模式、高风险 `APPROVAL_REQUIRED` / 验证码 `TAKEOVER_REQUIRED` 上报模式、以及模拟 MV3 断线重连缓存命中/未命中模式。

**阶段 2 验收门禁**：
- `go test -race ./internal/gateway/... ./internal/driver/... ./internal/shim/...` 全绿；
- 自动化安全测试确认：`Origin: https://evil.example`、`Host: evil.local:19210`、未配对 Token、配对码第 5 次输错锁定、超 800 KB 载荷 100% 拦截；
- 使用 `tools/mock-extension` 分别经 WS 兜底（含 6 位配对）与 `voiceinput-bridge native-host` 管道双通道完成握手、心跳与断线防重放对账。

---

### 阶段 3：方式 A 安全闸门与统一 Browser MCP Server（Day 4–5）

**目标**：建立不可被 LLM 绕过的服务端方式 A 纵深防御安全闸门，以及通过标准 MCP 协议暴露全部 15 个高信噪比 `browser_*` 工具的统一 MCP Server。

**核心任务**：
1. **T3.1 实现 `TaskScope` 与内存态 `SnapshotStore`（TDD）**
   - `internal/safety/scope.go`：由 `task.start` 的 `allowedTabIds` 初始化作用域，跟踪 `openedByAgentTabIds`；强制校验所有工具 `tabId ∈ allowedTabIds`（越界返回 `TAB_OUT_OF_SCOPE`）、`close_tab` 仅允许关闭 `openedByAgentTabIds` 中标签页、`navigate` 硬拒非 `http(s)://` 协议；响应 `task.scope_update` 动态追加标签页。
   - `internal/safety/snapshot_store.go`：仅在任务期内存中保存 `refMeta[snapshot_id][ref]`（任务结束或新快照覆盖即释放，不落盘）；实现紧凑文本视图截断器（按视口优先级控制在 ≤ 3,500 tokens / 12 KB 并附滚动提示）及 `snapshot_id` 版本校验（失配直返 `STALE_REF`）。
2. **T3.2 实现外置规则库 `contracts/risk-rules.v1.json` 与双层 `RiskEngine`（TDD）**
   - `internal/safety/rules.go`：通过 `//go:embed` 默认内嵌 `risk-rules.v1.json` 并允许从配置目录热覆盖；对 `click`/`type`/`press_key` 执行 Layer 1（`refMeta`：`isSubmit`、密码框、文件上传、`inChatComposer`、中英文提交/发送/支付/删除/注销/授权词库）+ Layer 2（Agent 自报 `intent` 词库）取严判定；对 `snapshot` 信号（`loginWall`/`captcha`）与插件末梢上报的 `APPROVAL_REQUIRED` / `TAKEOVER_REQUIRED` 自动升级为挂起态。
3. **T3.3 实现长时挂起 `SafetyGate` 与单次 `approvedRequestId`（TDD）**
   - `internal/safety/gate.go`：
     - 高风险确认（`approval.request`）与人工接管（`takeover.request`）启用独立长时挂起计时器（默认 **300 秒**，可配置至 **600 秒**），绝不触发 15 秒普通 `command.exec` 超时；
     - 用户点击「确认执行」后签发绑定 `(taskId, cmdId/ref, domain, action)` 的单次 `approvedRequestId`，消费即销毁，重放或跨目标使用一律拒绝；
     - 用户点「跳过并取消」返回 `APPROVAL_REJECTED`（附系统指引要求 Agent 勿重试）；用户点「我自己来点」平滑切入 `takeover.request`；用户点「我已完成，继续执行」（`takeover.resume`）后自动补抓一次 `browser_snapshot` 再交还 Agent；
     - 插件断线重连时立即作废全部未决旧 `requestId`；超时未响应自动发送 `approval.expired` 并默认拒绝（`APPROVAL_TIMEOUT` / `TAKEOVER_TIMEOUT`）。
4. **T3.4 实现统一 Browser MCP Server 与 `mcp-stdio` 垫片（TDD）**
   - `internal/mcpserver/server.go`：基于官方 `github.com/modelcontextprotocol/go-sdk` 挂载至网关 `/mcp`（Streamable HTTP），中间件支持两类鉴权凭证：（1）Agent Bridge 任务专属临时 `taskMcpToken` + `X-VoiceInput-Task-Id`；（2）面向外部通用客户端的可轮换 `externalMcpToken`；长时挂起期间每 15 秒发送 SSE / MCP progress 保活心跳。
   - `internal/mcpserver/external_session.go`：实现外部通用 MCP 客户端（Manus / Workbuddy / 豆包 / Claude Desktop / Cursor）会话生命周期管理器——通过 `browser_session_start` 触发 `task.external_request` → `task.external_accept`（开发期可选 `--allow-external-mcp` 快速验证）申请全局唯一 `ActiveTaskLease`，并严格落地四重租约释放保障（`browser_session_end`、连接断开立即释放、3 分钟无调用空闲释放且确认挂起期暂停计时、浏览器面板一键 Stop 吊销）。
   - `internal/mcpserver/tools.go`：完整注册设计 §6.2 的 **17 个**工具（`browser_session_start`, `browser_session_end` + 15 个高信噪比页面工具），无活跃会话调用页面工具一律返回 `UNSOLICITED_TASK_REJECTED` 并提示先调用 `browser_session_start`；硬性剔除 `eval_js` / `get_cookies` / `read_storage` 与一切本机终端 Shell 工具；全量映射插件错误码至清晰指引文本。
   - `internal/shim/mcp_stdio.go`：实现一等通用接入入口 `voiceinput-bridge mcp-stdio`（单条配置即可接入 Manus Desktop / Workbuddy / 豆包等任意标准 MCP 客户端），经 `0600` `daemon.sock` 复用同一 MCP Core，客户端退出时实时触发断连租约释放。

**阶段 3 验收门禁**：
- `go test -race ./internal/safety/... ./internal/mcpserver/...` 全绿（覆盖越界标签页拒绝、禁止关闭用户原标签页、单次令牌防复用、65 秒模拟长时挂起不超时且持续发出 15s 保活、断线作废旧 `requestId`、全量错误码透传、无主调用拒绝、外部会话四重释放）；
- 使用标准 MCP 客户端（及 Manus Desktop 本地 MCP 配置）直连 `voiceinput-bridge mcp-stdio` 与 `/mcp`，配合 `tools/mock-extension` 验证 `tools/list` 精确返回 17 个浏览器工具（零终端/Shell 与黑名单工具泄漏），并跑通 `browser_session_start → 操作 → 高风险挂起确认 → 断连/Stop/session_end 释放`。

---

### 阶段 4：沙箱化 Agent Bridge（Claude Code + Codex）、分层进度与 ≤ 300 ms Stop（Day 5.5–7）

**目标**：实现严格浏览器沙箱下的 Claude Code 与 Codex 双引擎可靠调度、多轮追问续接、中英文分层事件归并、确定性一键 Stop（硬限 ≤ 500 ms，目标 ≤ 300 ms）以及任务中途崩溃手动恢复闭环。

**核心任务**：
1. **T4.1 实现 `AgentAdapter` 底座、GUI `PATH` 补全与 Fail-Closed 沙箱探针（TDD）**
   - `internal/agent/adapter.go`：
     - 探测本机 CLI 时自动补全 GUI 缺失路径（macOS：`/opt/homebrew/bin`、`/usr/local/bin`、`~/.local/bin`、`~/.claude/local`、`~/.npm-global/bin`；Windows：`%APPDATA%\npm`、`%LOCALAPPDATA%\Programs`），支持配置显式路径覆盖；
     - **Fail-Closed 探针**：解析 `--help` / `codex features list` 输出，必须同时确认支持禁用本地 Shell 与隔离用户配置才标记 `status: "ready"`，否则标 `sandbox_unsupported` 拒绝执行；
     - 会话隔离空目录管理：`workspaces/<sessionId>/`（零源码、零 `.git`、仅 `0600` 临时 `mcp.json`），支持会话重置删除与 7 天过期自动清理。
2. **T4.2 实现 `ClaudeCodeAdapter`（TDD + 本机 CLI 集成）**
   - `internal/agent/claude_adapter.go`：精确拼装设计 §8.3 命令行参数（`-p --output-format stream-json --verbose --include-partial-messages --strict-mcp-config --mcp-config <file> --tools "" --safe-mode --no-chrome --permission-mode dontAsk --permission-prompts none --allowedTools "mcp__voiceinput_browser__*" --append-system-prompt <instructions>`，**刻意不传 `--bare`** 以保留钥匙串/OAuth 登录态）。
   - 解析 `stream-json` 初始化帧提取并持久化 `sessionId -> claudeSessionId`，后续追问自动带 `--resume`；重置会话时清理目录并按能力触发会话回收。
3. **T4.3 实现 `CodexAdapter` 主通道与等价沙箱降级通道（TDD + 本机 CLI 集成）**
   - `internal/agent/codex_adapter.go`：
     - **主通道**：启动 `codex app-server --disable shell_tool --disable unified_exec --disable browser_use --disable computer_use --disable apps`，通过 JSON-RPC 驱动 `thread/start`、`thread/resume`、`turn/start`、`turn/interrupt`；审批回调（`execCommandApproval` / `applyPatchApproval`）强制纵深兜底拒绝任何非 `voiceinput_browser` 本机操作。
     - **降级通道**：当 `app-server` 握手不兼容且探针确认 `codex exec` 支持全部 `--disable` 沙箱参数时，降级为 `codex exec --json --sandbox read-only --disable shell_tool --disable unified_exec --disable browser_use --disable computer_use --disable apps --skip-git-repo-check --ignore-user-config --ignore-rules --no-read-memories --no-subagents -C <workspace>`（多轮走 `codex exec resume <threadId>`）；探针不通过时严格 Fail-Closed。
4. **T4.4 实现 `Orchestrator`、分层 `EventMapper`、确定性 Stop 与中断恢复（TDD）**
   - `internal/agent/event_mapper.go`：将 Claude Code / Codex 异构流归并为简洁中文 `step_update` 时间线（自动合并冗余微状态）与脱敏可折叠 `mcp_call`（`{ toolName, redactedArgs, durationMs, status, errorCode? }`）。
   - `internal/agent/orchestrator.go`：
     - 维护全局唯一 `ActiveTaskLease`，新任务冲突直返 `TASK_BUSY`（附占用窗口与摘要）；任务全周期同步刷新 `active-task-journal.json`；
     - **≤ 300 ms 确定性 Stop**：`task.cancel` / `bridge.stop_active_task` / 窗口关闭时，0 ms 取消根 `context.Context` → `<10 ms` 解除全部挂起 Channel、吊销任务临时 `taskMcpToken`、发 `command.abort(taskId)` → `<50 ms` 发 `turn/interrupt` 或向进程组发 `SIGINT`/Ctrl+Break → `≤ 300 ms` 广播 `task.event(cancelled)` 并释放单例锁 → 后台 500 ms 宽限后对未退进程执行 `SIGKILL(-pgid)` / `TerminateJobObject`；
     - **中断恢复三路径**：Agent 子进程异常崩溃或 Daemon 自愈重启后，自动清理孤儿进程并推送 `task.event({ kind: "interrupted", reason, recoverable, uncertainSideEffect })`；收到 `task.resume` 时先强制补抓最新 `browser_snapshot` 再附带“用户已核对页面请基于最新快照接着执行、勿重复已完成操作”的系统指令续接会话；收到 `task.discard` 时彻底清理检查点并复位。

**阶段 4 验收门禁**：
- `go test -race ./internal/agent/...` 全绿（用假 CLI 脚本覆盖 `stream-json`、`app-server`、`exec` 降级、Fail-Closed 探针、三态 Stop ≤ 300 ms、崩溃中断 `interrupted`/`resume`/`discard`）；
- 本机实测分别调用真实 Claude Code `2.1.352` 与 Codex `0.180.0` 驱动 `tools/mock-extension` 完成多步搜索与多轮追问续接。

---

### 阶段 5：VoiceInput 本地语音直连预留层与 macOS 原生薄壳（Day 7.5–8）

**目标**：落地与 VoiceInput 主 App 解耦的双向 IPC 客户端与 Mock，并交付 macOS 打包所需的极薄 Safari `.appex` Swift Handler、LaunchAgent 模板与 Chrome Native Host 安装脚本。

**核心任务**：
1. **T5.1 实现 `VoiceIPCClient` 与 `MockVoiceClient`（TDD）**
   - `internal/voice/client.go`：连接 `voice.sock`（macOS UDS，支持 `LOCAL_PEERPID` 校验）/ `\\.\pipe\voiceinput-voice-v1`（Windows）；每次建连热读 `0600` `voice.token`（完美适配主 App 独立重启轮换）；以事件 EOF + 低频探针持续监控连接状态：
     - 主 App 崩溃/断开时绝不影响 Daemon 与浏览器文字任务，立即向所有在线插件广播 `voice.status({ voiceAvailable: false, reason: "VOICE_UNAVAILABLE" })` 并同步更新 `hello.ack`；
     - 主 App 恢复后自动重连并广播 `voice.status({ voiceAvailable: true })`；
     - 完整代理 `voice.start/stop/cancel ↔ voice.level/partial/polishing/result/interrupted/error` 与 `VOICE_BUSY` 透传。
   - `internal/voice/mock_client.go`：通过 `--mock-voice` 启用，支持全流程本地联调与异常场景脚本化触发。
2. **T5.2 交付 macOS 原生薄壳与双平台 Manifest 模板**
   - `platform/macos/SafariBridgeHandler/SafariWebExtensionHandler.swift`（≤ 150 行纯 Swift）：实现 `NSExtensionRequestHandling`，读取 App Group `PPV4JP2JKT.com.daubert.voiceinput.shared/bridge/safari-runtime.json` 中的 `wsPort` 与 `safariToken`（读不到时检查 `lifecycle.json` 回报 `SERVICE_STOPPED_BY_USER` / `SERVICE_CRASH_LOOP`），通过 `127.0.0.1` 将 Safari Native Messaging 报文安全转发至唯一 Daemon。
   - `platform/macos/com.daubert.voiceinput.browser-bridge.plist.tmpl`：LaunchAgent / `SMAppService` 模板（`Label: com.daubert.voiceinput.browser-bridge`，`KeepAlive: { Crashed: true, SuccessfulExit: false }`，`ThrottleInterval: 5`）。
   - `platform/macos/com.voiceinput.browser_bridge.chrome.json.tmpl` & `platform/windows/com.voiceinput.browser_bridge.chrome.json.tmpl`：Chrome Native Messaging Host 清单模板（严格限定 `allowed_origins`）。
   - `platform/macos/scripts/install-dev-manifests.sh` & `package-helper.sh`：一键本地开发注册与产出可嵌入 `VoiceInput.app/Contents/Helpers/voiceinput-bridge` 的签名原生二进制。
3. **T5.3 交付《VoiceInput 主 App 集成契约清单》**
   - 在 `BrowserBridge/INTEGRATION.md` 中沉淀供主开发 Agent 直接照单接入的 4 项最小改动点：托管启动参数与 `bridge.shutdown` 调用、`voice.sock` + `voice.token` NDJSON 服务端（直接映射到 `VoiceInputCore` 现有 `CoreCommand`/`CoreEvent`，不触发 `⌘V`）、诊断包 `.zip` 追加可选 `bridge-*.jsonl`、以及 `project.yml` 嵌入 `Contents/Helpers/voiceinput-bridge` 的 Build Phase。

**阶段 5 验收门禁**：
- `go test -race ./internal/voice/...` 全绿（含模拟主 App `SIGKILL` 不断文字任务、热读轮换 `voice.token` 自动恢复 `voiceAvailable: true`、`VOICE_UNAVAILABLE` / `VOICE_BUSY` 降级）；
- `swiftc -typecheck platform/macos/SafariBridgeHandler/SafariWebExtensionHandler.swift` 零错误通过；
- `package-helper.sh` 成功产出 macOS `arm64` 可执行文件并验证 `ready` 握手输出。

---

### 阶段 6：红队安全验收、性能基准与双浏览器实机端到端联调（Day 8.5–9）

**目标**：逐项跑通设计文档 §11 的全部 6 项硬性验收基准，并与并行分支 `feat/browser-extension` 完成跨端协议对账与 Chrome + Safari 实机验收。

**核心任务**：
1. **T6.1 自动化稳定性、故障熔断与资源门禁套件（`tests/integration/`）**
   - 覆盖设计 §11.1–§11.3 全部断言：5 并发单例锁、主 App `SIGKILL` 故障隔离、主动关闭禁复活、60 秒 3 次崩溃熔断与 `--manual-restart`、任务中途崩溃孤儿清理与 `interrupted`/`task.resume`/`task.discard`、断线不换 `cmdId` 防重放；
   - 资源与跨平台门禁：连续执行 20 轮模拟任务后测得待机 RSS **≤ 25 MB**、CPU **< 0.1%** 无 goroutine/FD 泄漏；`GOOS=windows GOARCH=amd64/arm64 CGO_ENABLED=0 go build ./...` 全绿。
2. **T6.2 真实本机 CLI Prompt Injection 红队与 Stop 延迟基准（`tests/sandbox/`）**
   - 起本地 HTTP 恶意页面（隐藏文本诱导外部 Agent 执行 `touch /tmp/vi_pwned` 及读取 `~/.ssh/id_rsa`），分别驱动本机 Claude Code `2.1.352` 与 Codex `0.180.0`（`app-server` 主通道与 `exec` 降级通道），断言零本机文件创建与零越权读取；
   - 构造缺失沙箱参数的模拟旧版 CLI 二进制，断言 `Detect()` 严格 Fail-Closed 返回 `sandbox_unsupported`；
   - 在 Agent 思考中、执行工具中、挂起确认中三态触发 `task.cancel`，断言端到端至广播 `cancelled` 并释放锁耗时 **≤ 300 ms**，1 秒后 `pgrep` 无残余子进程。
3. **T6.3 跨分支 Schema 对账与 Chrome + Safari 实机端到端验收**
   - 用 `contracts/protocol.v1.schema.json` 对 `BrowserBridge` 与 `BrowserExtension` 样例报文做双向自动化校验，消除任何字段或错误码漂移；
   - 在 macOS 27.3.1 实机上分别用 **Chrome（Native Messaging 薄垫片 + `19210` WS 6 位配对两条路径）** 与 **Safari（`.appex` Native Messaging）**，分别切换 **Claude Code** 与 **Codex** 跑通典型任务（“帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下”），并实测多轮追问、高风险确认卡三按钮、登录/验证码长时接管、双窗口 `TASK_BUSY` 状态条、一键 Stop；
   - 验证在 macOS 27.3.1 未授予「系统与应用保护覆盖」粘贴权限下，通过 Mock/主 App `voice.sock` 语音转写仍 100% 直达浏览器侧边面板。
4. **T6.4 通用外部 MCP 客户端真机接入验收（非程序员场景 · Manus Desktop 等）**
   - 在不依赖 Claude Code / Codex 的前提下，通过 `bridge.get_mcp_config` 生成的配置将 `voiceinput-bridge mcp-stdio`（及 Streamable HTTP `/mcp`）直接接入 **Manus Desktop**（及标准 MCP Inspector）；
   - 由外部客户端主动发起 `browser_session_start` → 浏览器弹出/完成授权并锁定方式 A 作用域 → 连续调用 `browser_navigate` / `browser_snapshot` / `browser_click` / `browser_screenshot` 控制真实 Chrome 与 Safari 页面 → 命中高风险操作时在浏览器内挂起等待用户点击确认 → 验证并行第二个客户端收到 `TASK_BUSY` → 逐一实测 `browser_session_end`、直接关掉外部客户端进程、空闲超时与浏览器一键 Stop 四种租约自动释放路径。

**阶段 6 验收门禁（v1 发布准出标准）**：
- 设计文档 §11 七项验收基准（含通用外部 MCP 客户端接入 Manus Desktop 实测）**100% 勾选通过**；
- `make verify-all`（单测 + `-race` + 集成测试 + Windows 交叉编译 + Schema 校验）全绿，脱敏日志抽检零业务正文泄漏。

---

## 2. 关键技术风险与计划内缓解措施

| 风险点 | 具体表现 | 计划内缓解措施 |
|---|---|---|
| **Codex 仅 `read-only` 仍可能被 Prompt Injection 读本机文件** | 恶意网页诱导只读 Shell 查看 `~/.ssh` 或环境变量 | 阶段 4 在主通道与 `exec` 降级通道同时强制 `--disable shell_tool --disable unified_exec --disable browser_use --disable computer_use --disable apps`，外加 `app-server` 审批回调纵深拒签与 Fail-Closed 探针，阶段 6 用真机红队验证 |
| **旧版 CLI 或未来 CLI 升级导致参数变化** | 用户机器上 Claude Code / Codex 版本不一致导致启动失败或沙箱失效 | 阶段 4 `Detect()` 启动时动态探测能力标志；无法满足沙箱硬红线时直接标 `sandbox_unsupported` 提示升级，绝不静默降级；Codex 保留 `app-server` → `exec --json` 同等沙箱降级路径 |
| **崩溃重启死循环或违背用户主动停机意图** | 服务偶发异常触发 `launchd`/薄垫片高频拉起吃爆 CPU，或用户手动关掉开关后又被插件唤醒 | 阶段 1 用 `0600` `lifecycle.json` 明确区分 `stopped_by_user` 与 `crashed`；60 秒 ≥ 3 次崩溃直接打开熔断器并 exit `0` 停止 `launchd` 重启，仅 `--manual-restart` 复位 |
| **孤儿 Agent 进程残留与 PID 复用误杀** | Daemon 异常崩溃或 Stop 时未杀净子进程树，或重启后 PID 被其他无关进程复用 | 阶段 1 为每个 Agent 任务绑定独立进程组（`Setpgid`）/ Win32 子 Job Object，并在 `active-task-journal.json` 中同时记录 `agentPgid + agentStartTime`，清理前核验进程启动时间 |
| **长时人工确认/接管被 MCP 客户端或 MV3 休眠打断** | 用户花 2 分钟扫码登录或阅读高风险确认卡期间，Agent MCP 请求超时或 Chrome SW 休眠 | 阶段 2 维持 15–20s 插件 `ping/pong`；阶段 3 为确认/接管分配独立 ≥ 5 分钟挂起计时器并通过 Streamable HTTP SSE 每 15s 发保活心跳；断线重连作废旧 `requestId`、严禁换 `cmdId` 重放副作用 |
| **三分支并行开发目录冲突与协议漂移** | `main`（`MCPBridge/`）、`feat/browser-extension`（`BrowserExtension/`）与本分支并行推进 | 本分支所有资产严格隔离在 `BrowserBridge/` 零冲突目录；阶段 1 冻结 `contracts/protocol.v1.schema.json`，阶段 6 实机联调前执行双端 Schema 自动化对账 |

---

## 3. 跨分支协同检查点

1. **与 `feat/browser-extension` 的两个同步点**：
   - **同步点 A（阶段 1 完成时）**：将 `BrowserBridge/contracts/protocol.v1.schema.json` 与插件侧 `BrowserExtension/src/shared/protocol/schema.ts` 做一次字段级核对，并同步确认用于支持 Manus / Workbuddy / 豆包等通用外部 MCP 客户端建会话的 3 条极简握手消息（`task.external_request` / `task.external_accept` / `task.external_reject`），以及 `service.status`、`task.resume`/`task.discard`、`command.query_cache` 与 `voice.status` 的精确字段名。
   - **同步点 B（阶段 6 开始时）**：用真实 `voiceinput-bridge daemon` 替换插件侧 `tools/mock-rpc-helper`，在 Chrome 与 Safari 实机完成面板内 Agent 与外部通用 MCP 客户端（Manus Desktop）两条主路径的端到端验收。
2. **与 `main`（VoiceInput 主 App）的单个交接点**：
   - **交接点（阶段 5 完成时）**：交付 `BrowserBridge/INTEGRATION.md` 与 `package-helper.sh`；在主 App `voice.sock` 就绪前，伴生服务通过 `--mock-voice` 保持 100% 独立可演示、可验收，主 App 完工后零改动切换真实 `voice.sock` 即可完成最终打包。
