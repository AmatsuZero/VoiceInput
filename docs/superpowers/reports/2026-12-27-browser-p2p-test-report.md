# VoiceInput 浏览器自动化多浏览器双端 P2P 联调测试报告（Chrome + Safari + Firefox）

- **测试日期**：2026-12-27
- **测试环境**：macOS (`darwin/arm64`)，Go `go1.26.12`，Node.js `v24.22.3`，Vitest `3.2.7` + Happy-DOM `17.4.4`
- **主干集成基线**：`main` 分支（含 `BrowserExtension` 三端源码与 `BrowserBridge` 全量多浏览器修复）
- **双端被测产物**：
  - `BrowserExtension`：TypeScript 严格类型检查零错误，Vitest **6/6 文件・35/35 用例全绿**，三端 MV3 产物全部构建通过（`dist/chrome-mv3`、`dist/safari-mv3`、`dist/firefox-mv3`）
  - `BrowserBridge`：Go `-race -count=1` **12/12 测试包全绿**，三平台零 CGO 静态二进制编译通过（`darwin/arm64`、`windows/amd64`、`windows/arm64`），补齐 macOS / Windows Firefox Native Messaging 清单（`com.voiceinput.browser_bridge.firefox.json`）

## 1. 测试结论摘要

本次 P2P 联调覆盖 **Chrome、Safari、Firefox** 三大目标浏览器的真实协议与传输层通道（本地回环 WebSocket、4 字节小端长度前缀标准 stdio `native-host` 管道、macOS App Group `safari-runtime.json` 预认证令牌、UDS 控制面 RPC、Streamable HTTP `/mcp` 以及 `voiceinput-bridge mcp-stdio`）。

全轮次联调累计定位并闭环修复 **16 项真实缺陷**（首轮双端协议/竞态/外部 MCP 授权与确认去重 **14 项** + 本轮多浏览器实测新捕获的 **2 项 Safari App Group 运行态发现缺陷**），当前自动化验收遗留缺陷数为 `0`：

| 测试层 | 测试套件 | 通过 / 总数 | 耗时 | 说明 |
| --- | --- | --- | --- | --- |
| 浏览器插件三端基线（`main`） | `BrowserExtension` `tsc --noEmit` + 全量 Vitest（unit + dom + ui + loopback E2E）+ `chrome` / `safari` / `firefox` 三端 MV3 构建 | **35 / 35** | ~4.2 s | 含 Chrome Side Panel、Safari Shadow DOM / `.appex`、Firefox Sidebar 构建产物 |
| 本地伴生服务基线（`main`） | `BrowserBridge` 全量 `go test -race -count=1 ./...`（含三浏览器并发注册与定向路由单测 + 4 套二进制集成测试）+ 三平台零 CGO 编译 | **12 / 12 包** | ~24 s | `-race` 零数据竞争，三平台零 CGO 静态编译全部成功 |
| 多浏览器真实 P2P 联调（`main`） | `BrowserBridge/tests/p2p/p2p.test.ts`（`BrowserExtension` 源码 ↔ `voiceinput-bridge` 真二进制 + `native-host` + `mcp-stdio`） | **10 / 10** | 1.98 s | 生产默认安全模式，覆盖 Chrome / Safari / Firefox 三端通道、并发在线定向路由与全机单例互斥锁 |

---

## 2. 多浏览器真实 P2P 联调拓扑

```text
[Chrome Extension (main 源码)] ── LocalWSTransport (Origin: chrome-extension://...) ──┐
                                                                                       │
[Safari Extension (main 源码)] ── NativeMessagingTransport (4-byte LE stdio 帧) ──▶ [voiceinput-bridge native-host] ──(UDS)──┐
                               ── .appex App Group safari-runtime.json (X-VoiceInput-Safari-Token) ─────────────────────────┤
                                                                                                                            ▼
[Firefox Extension (main 源码)] ── LocalWSTransport (Origin: moz-extension://...) ──────────────────────────────────▶ [voiceinput-bridge-darwin-arm64]
                                                                                                                            │  ├── Gateway Server (/ws + /ext/v1, 多浏览器 Registry)
                                                                                                                            │  ├── Control RPC Server (UDS: bridge.health 含 browsers 明细)
                                                                                                                            │  ├── Voice Relay (--mock-voice 流式 level/partial/final)
                                                                                                                            │  ├── Agent Orchestrator (隔离工作区 + 严格先释放锁后发 done)
                                                                                                                            │  └── Safety Gate (方式 A 风险分级 + 长挂起审批/接管 + <=300ms Stop)
                                                                                                                            ▲
                                                                                                                            │  UDS + JSON-RPC stdio (默认安全模式，需对应浏览器插件一键授权)
                                                                                    [通用外部 MCP 客户端 (voiceinput-bridge mcp-stdio，模拟 Manus / Workbuddy / 豆包)]
```

---

## 3. 多浏览器覆盖矩阵与验证边界说明

为避免混淆「协议/传输层自动化验证」与「桌面真机 GUI 渲染验证」，下表明确标注每一层的实测状态：

| 浏览器 | MV3 产物构建 | 真实 `voiceinput-bridge` 进程 P2P 通道验证 | 三浏览器并发定向路由 & `TASK_BUSY` 单例锁 | 桌面真机 GUI 手工加载冒烟 |
| --- | --- | --- | --- | --- |
| **Chrome** | 已通过 (`dist/chrome-mv3`) | 已通过（`P2P-01` ~ `P2P-07`：`LocalWSTransport` + `Origin: chrome-extension://` + 6 位配对 + `pairToken` 重连 + 语音 + 抖音 7 步 DOM + 方式 A 审批/接管/Stop + 外部 MCP） | 已通过（`P2P-10`：零 DOM 动作泄漏） | 待用户在真机 Chrome `chrome://extensions` 加载 `dist/chrome-mv3` 实测原生 Side Panel UI |
| **Safari** | 已通过 (`dist/safari-mv3`) | 已通过（`P2P-08`：真实 `NativeMessagingTransport` ↔ 真实 `voiceinput-bridge native-host` 4 字节小端帧免配对直连 + App Group `safari-runtime.json` 轮换令牌 + `.appex` `X-VoiceInput-Safari-Token` 预认证） | 已通过（`P2P-10`：经真实 `native-host` 4 字节管道完成 DOM `snapshot` + `click`） | 待 Xcode 挂载 `.appex` 容器并启用 Safari 扩展后实测右侧 Shadow DOM 悬浮抽屉 |
| **Firefox** | 已通过 (`dist/firefox-mv3`) + macOS/Windows Native Messaging 清单 | 已通过（`P2P-09`：真实 `moz-extension://` Origin 放行 + 6 位配对 + `pairToken` 持久化免配对重连） | 已通过（`P2P-10`：`browser="firefox"` 精准路由至 Firefox 并触发真实 DOM `click`，持锁期间阻断 Safari 返 `TASK_BUSY`） | 待在 Firefox `about:debugging` 临时加载 `dist/firefox-mv3` 实测 Sidebar 面板 |

---

## 4. 全部 16 项联调问题修复清单（已全部闭环）

### 4.1 首轮 `BrowserBridge` 侧修复（12 项，已随 `ceb3c02` 合入）

| 编号 | 类别 | 原差异 / 缺陷现象 | 已实施修复与涉及文件 | 状态 |
| --- | --- | --- | --- | --- |
| F-01 | WS 路由 | 插件连 `/ws`，Bridge 原仅挂 `/ext/v1` | 同时挂载 `/ws` 与 `/ext/v1`（`internal/gateway/server.go`） | 已验证 |
| F-02 | 配对流程 | `hello` 传 `pairToken`，`pair.challenge` 需带 `code`，`pair.confirm` 后直发含 `pairToken` 的 `hello.ack` | 兼容 `pairToken`/`deviceToken`；补齐 `code`/`helperFingerprint`；配对通过后直发 `hello.ack`（`internal/gateway/server.go`、`internal/protocol/messages.go`） | 已验证 |
| F-03 | `hello.ack` 字段 | 插件读 `helperVersion` 与 `availableAgents[{id, label, ready}]` | 同时输出 `helperVersion`/`daemonVersion` 与 `label`/`ready`/`status`/`version`（`internal/protocol/messages.go`、`internal/agent/probe.go`、`cmd/voiceinput-bridge/main.go`） | 已验证 |
| F-04 | `task.start` 上下文 | 插件发送嵌套 `activeTabContext: {tabId, url, title}` | 新增 `ActiveTabContext` 解码与 `EffectiveURL()`/`EffectiveTitle()`，自动回填 `allowedTabIds`/`windowId`（`internal/protocol/messages.go`、`internal/agent/orchestrator.go`） | 已验证 |
| F-05 | `command.result` 结构 | 插件返回 `{ok, payload, error: {code, message}}` | 新增 `CommandResultPayload.Normalize()` 统一兼容 `payload`/`data` 及嵌套 `error`（`internal/protocol/messages.go`、`cmd/voiceinput-bridge/main.go`） | 已验证 |
| F-06 | DOM 快照格式 | 插件返回数字 `generation` 与 `textExcerpt` | 确定性映射 `generation -> gen_<N>` 并保留 `textExcerpt`（`internal/safety/snapshot_store.go`、`internal/mcpserver/tools.go`） | 已验证 |
| F-07 | 截屏编码 | 插件返回 `dataUrl: "data:image/jpeg;base64,..."` | 自动剥离 `data:<mime>;base64,` 前缀并输出标准 MCP `ImageContent`（`internal/mcpserver/tools.go`） | 已验证 |
| F-08 | 审批与接管字段 | 插件渲染 `riskLevel`/`actionSummary`/`ref`/`impactNote`，`takeover.resume` 仅传 `{taskId}` | 补齐 `approval.request` 全字段；`HandleTakeoverResume` 无 `requestId` 时按 `taskId` 精准匹配（`internal/mcpserver/tools.go`、`internal/safety/gate.go`） | 已验证 |
| F-09 | 语音转写与状态广播 | 插件读取 `windowId`/`audioLevel`/`errorCode`，不支持 `polishing` 与 `voice.status` | 补齐字段映射，`polishing -> partial`，语音状态改走 `service.status`（`cmd/voiceinput-bridge/main.go`） | 已验证 |
| F-10 | `extract_text` 与 `type` 参数 | 空字符串 `selector: ""` 触发异常；`type` 读 `pressEnter` | `selector` 为空时省略；`browser_type` 同时下发 `submit` 与 `pressEnter`（`internal/mcpserver/tools.go`） | 已验证 |
| F-11 | 验证码自动接管与清单名 | 快照遇验证码直接返 `TAKEOVER_REQUIRED`；Native Host 名为 `com.voiceinput.browser_bridge` | `browser_snapshot` 捕获 `ErrTakeoverRequired` 自动挂起人工接管并恢复重抓；对齐清单 `"name"`（`internal/mcpserver/tools.go`、`platform/`） | 已验证 |
| F-12 | 背靠背任务 `TASK_BUSY` 竞态 | 原先发 `task.event(done)` 再 `ReleaseTask`，连发任务偶发 `TASK_BUSY` | 在 `Orchestrator` 缓存 `doneMessage`，严格待 `handle.Wait()`、清理临时配置与 `leases.ReleaseTask` 后再发 `done`（`internal/agent/orchestrator.go`） | 已验证 |

### 4.2 首轮 `BrowserExtension` 侧修复（2 项，已随 `ceb3c02` 合入）

| 编号 | 类别 | 原缺陷现象 | 已实施修复与涉及文件 | 状态 |
| --- | --- | --- | --- | --- |
| F-13 | 通用外部 MCP 授权握手（原 P0） | Manus / Workbuddy / 豆包等外部客户端通过 `mcp-stdio` 下发命令触发 Gate 1 `UNSOLICITED_TASK_REJECTED` | 补齐 Wire v1.0 `task.external_request` / `task.external_accept` / `task.external_reject` 协议、`StatusBanners` 授权卡片 UI 与单测 | 已验证 |
| F-14 | 高风险双端确认去重（原 P1） | 高风险点击在 Bridge 审批通过后仍触发插件本地 Gate 5 二次弹窗 | `ServiceCoordinator.respondApproval` 远端审批通过时同步 `sessionStore.approveCommand(cmdId)`，保留本地末梢防线并彻底消除二次弹窗 | 已验证 |

### 4.3 本轮多浏览器实测新发现并修复（2 项 + 多浏览器能力补齐）

| 编号 | 类别 | 原缺陷 / 缺口现象 | 已实施修复与涉及文件 | 状态 |
| --- | --- | --- | --- | --- |
| F-15 | Safari App Group 运行态发现漏调（**真实集成缺陷**） | `pairingMgr.PublishSafariRuntime(boundPort)` 已实现但 `daemon` 启动流程未调用，导致真实 macOS 沙箱 Safari `.appex` 读取 `safari-runtime.json` 时找不到当次轮换 `safariToken` 与 `wsPort` | 在 `cmd/voiceinput-bridge/main.go` 绑定 WS 端口并落盘 `runtime.json` 后立即调用 `pairingMgr.PublishSafariRuntime(boundPort)`，并经 `P2P-08` 端到端实测验证 | 已验证 |
| F-16 | `--bridge-dir` 隔离泄露 + Firefox/健康状态多浏览器补齐 | 1) 指定 `--bridge-dir` 覆盖时未隔离 `AppGroupDir`，测试/开发进程会尝试覆盖宿主真实 Group Containers；2) Gateway 原未放行 `moz-extension://` Origin 且缺少 Firefox Native Messaging 清单；3) `bridge.health` 仅返回连接数未暴露各浏览器明细 | 1) `internal/config/flags.go` 在 `--bridge-dir` 覆盖且未显式传 `--app-group-dir` 时隔离 `AppGroupDir`；2) `internal/gateway/server.go` 放行 `moz-extension://` 并归一化空 `transport`；3) 新增 macOS/Windows Firefox 清单；4) `internal/control/rpc.go` 与 `main.go` 向后兼容新增 `browsers` 数组明细 | 已验证 |

---

## 5. 主干 10 组多浏览器真实 P2P 用例终验结果

以下数据直接采自最新全量复跑输出（总计 `1.98 s`，**10 / 10 PASS**）：

| 用例编号 | 覆盖浏览器 | 核心验证内容 | 主干实测指标 | 结果 |
| --- | --- | --- | --- | --- |
| **P2P-01** | Chrome | 伪造网页 `Origin` HTTP `403` 拒绝 + 6 位配对码闭环 + `pairToken` 持久化秒连 | 配对 **54 ms**；令牌重连 **1 ms**；`spoofedOriginStatus = 403` | PASS |
| **P2P-02** | Chrome | 本地语音实时流式转写闭环（`voice.start` → `level` / `partial` / `final` → `voice.finalText`） | **104 ms** | PASS |
| **P2P-03** | Chrome | 抖音 MrBeast 真实 7 步 DOM 闭环（免责声明拦截 → `status`/`snapshot`/`type`/`click`/`screenshot`/`extract_text`/`tabs`） | **156 ms**（`mcpLogs = 7`） | PASS |
| **P2P-04** | Chrome | 方式 A 高风险支付确认闭环（拒绝 0 次提交 + 同意一次零二次弹窗放行） | **314 ms**；二次弹窗：`false` | PASS |
| **P2P-05** | Chrome | 方式 A 验证码人工接管与恢复自动重抓快照 | 恢复重抓 **25 ms** | PASS |
| **P2P-06** | Chrome | 方式 A 越权拦截矩阵（黑名单域名/`file://`/`chrome://`/跨标签/关闭原标签）+ ≤300ms 一键 Stop | 一键 Stop **1 ms**（目标 ≤ 300 ms） | PASS |
| **P2P-07** | Chrome | 通用外部 MCP 客户端（`mcp-stdio` 默认安全模式）17 个工具枚举 + 拒绝授权 + 一键授权真实 DOM 操控 | 外部全闭环 **29 ms**（`tools = 17`） | PASS |
| **P2P-08** | **Safari** | 真实 `NativeMessagingTransport` ↔ 真实 `voiceinput-bridge native-host`（4 字节小端 stdio 帧、OS 认证免配对）+ App Group `safari-runtime.json` 读取与 `.appex` `X-VoiceInput-Safari-Token` 预认证握手 | Native Host 建连 **27 ms**；`.appex` 预认证：`true` | PASS |
| **P2P-09** | **Firefox** | 真实 `moz-extension://` Origin 放行握手 + 6 位配对码闭环 + `pairToken` 持久化免配对重连 | Firefox 配对 **53 ms** | PASS |
| **P2P-10** | **Chrome + Safari + Firefox 并发** | 三浏览器同时在线（`bridge.health.browsers` 含 `chrome/websocket`、`safari/native_messaging`、`firefox/websocket`）：1) `browser="firefox"` 仅路由至 Firefox 执行真实 DOM `click`；2) 持锁期间 `browser="safari"` 返回 `TASK_BUSY`；3) 释放后 `browser="safari"` 经真实 4 字节 `native-host` 执行 DOM `snapshot` + `click`；4) Chrome `executedActions` 零泄漏 | 并发在线 `["chrome","firefox","safari"]`；定向路由与互斥锁：`true`（**170 ms**） | PASS |

---

## 6. 主干一键复现命令

```bash
# 1. BrowserBridge 全量 Go -race 回归测试与三平台零 CGO 编译
cd /Users/daubert/VoiceInput/BrowserBridge
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/voiceinput-bridge-darwin-arm64 ./cmd/voiceinput-bridge
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/voiceinput-bridge-windows-amd64.exe ./cmd/voiceinput-bridge
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o dist/voiceinput-bridge-windows-arm64.exe ./cmd/voiceinput-bridge

# 2. BrowserExtension 类型检查、Vitest（35/35）与 Chrome / Safari / Firefox 三端 MV3 构建
cd /Users/daubert/VoiceInput/BrowserExtension
pnpm typecheck && pnpm test && pnpm build:all

# 3. 多浏览器真实 P2P 联调测试（10/10，100% 仓库相对路径）
cd /Users/daubert/VoiceInput/BrowserExtension
./node_modules/.bin/vitest run --root ../BrowserBridge/tests/p2p p2p.test.ts
```
