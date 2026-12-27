# VoiceInput 浏览器自动化双端 P2P 联调测试报告

- **测试日期**：2026-12-27
- **测试环境**：macOS (`darwin/arm64`)，Go `go1.26.12`，Node.js `v24.22.3`，Vitest `3.2.7` + Happy-DOM `17.4.4`
- **被测对端 1（主干浏览器插件）**：`main` 分支 HEAD `6c9f332`（`/Users/daubert/VoiceInput/BrowserExtension`，**测试过程零源码修改**）
- **被测对端 2（本地伴生服务）**：`feat/browser-mcp-bridge` 分支（`/Users/daubert/VoiceInput/.worktrees/browser-mcp-bridge/BrowserBridge`，零 CGO 静态二进制 `dist/voiceinput-bridge-darwin-arm64`，9.0 MB）

## 1. 测试结论摘要

本次 P2P 联调以**真实进程、真实回环网络套接字与真实插件 DOM 引擎**为核心原则，将主干已合入的 `BrowserExtension` 生产代码（`ServiceCoordinator`、`LocalWSTransport`、`PolicyEngine` 6 重安全闸门、`CommandRouter`、`ActionExecutor`、`buildPageSnapshot`、`detectCaptchaOrLoginWall`、`SessionStore`）经由真实 `ws://127.0.0.1:<port>/ws` 直连编译后的 `voiceinput-bridge-darwin-arm64` 守护进程，并联动真实 UDS 控制面 RPC、Streamable HTTP `/mcp` 与 `voiceinput-bridge mcp-stdio` 外部客户端垫片完成了全链路验证。

联调过程中共发现 **13 项双端独立并行开发产生的协议与交互差异**：其中 **11 项已在 `BrowserBridge` 侧完成向后兼容修复并通过全量回归**，剩余 **2 项位于主干 `BrowserExtension` 侧**（外部通用 MCP 客户端建会话握手协议、以及高风险动作双端重复弹窗去重），均已通过真实用例复现定位并附带精确到行号的改造方案。

### 三层验证总览

| 测试层 | 测试套件 | 通过 / 总数 | 耗时 | 说明 |
| --- | --- | --- | --- | --- |
| 主干插件基线 | `BrowserExtension` 全量 Vitest（unit + dom + ui + mock-helper E2E） | **32 / 32** | 4.02 s | 验证主干插件零破坏、自身基线健康 |
| 本地伴生服务基线 | `BrowserBridge` 全量 `go test -race -count=1 ./...`（13 个包 + 4 套二进制集成测试） | **13 / 13 包** | ~18 s | 启用 `-race` 竞态检测，零数据竞争、三平台零 CGO 编译通过 |
| 双端真实 P2P 联调 | `BrowserBridge/tests/p2p/p2p.test.ts`（`BrowserExtension` 主干源码 ↔ `voiceinput-bridge` 真二进制） | **7 / 7** | 1.41 s | 覆盖配对安全、语音转写、抖音 7 步 DOM 自动化、高风险确认、验证码接管、越权矩阵、一键 Stop 与 `mcp-stdio` 外部客户端 |

---

## 2. 真实 P2P 联调拓扑

```text
[BrowserExtension (main 分支未修改源码)]
  ServiceCoordinator
    ├── SettingsStore (持久化 pairToken / 黑名单 / 免责声明)
    ├── SessionStore (面板状态机: connection / voice / task / approval / takeover)
    ├── CommandRouter + PolicyEngine (6 重方式 A 安全闸门)
    ├── ActionExecutor + RefStore + buildPageSnapshot + detectCaptchaOrLoginWall (Happy-DOM 真实页面)
    └── LocalWSTransport (ws://127.0.0.1:<port>/ws, Origin: chrome-extension://...)
          │
          │  真实本地回环 WebSocket (Wire Protocol v1.0)
          ▼
[voiceinput-bridge-darwin-arm64 (独立 Go 守护进程)]
  ├── Gateway Server (/ws + /ext/v1, Origin 校验, 6 位配对, ping/pong)
  ├── Control RPC Server (UDS: bridge.health / bridge.get_pairing_code / bridge.shutdown)
  ├── Voice Relay (--mock-voice 流式 level/partial/final)
  ├── Agent Orchestrator (Fail-Closed 探针 + 隔离工作区 + 单次 taskMcpToken)
  │     └── 沙箱 Agent 子进程 ──(真实 Streamable HTTP POST /mcp)──▶ MCP Core (17 个 browser_* 工具)
  └── Safety Gate (方式 A 风险引擎 + 长挂起确认/接管 + <=300ms 进程组终止)
          ▲
          │  真实 UDS + JSON-RPC stdio
[外部通用 MCP 客户端 (voiceinput-bridge mcp-stdio，模拟 Manus / Workbuddy / 豆包)]
```

---

## 3. 联调发现并已在 `BrowserBridge` 侧修复的 11 项问题

由于 `BrowserExtension` 与 `BrowserBridge` 分别由两个独立开发流并行完成，首次真实对接暴露了如下 11 项 Wire v1.0 细节偏差。以下全部已在 `feat/browser-mcp-bridge` 分支的 `BrowserBridge` 侧完成双格式兼容修复（同时保持既有 `BrowserBridge` 集成测试与 `mock-extension` 100% 兼容）：

| 编号 | 类别 | 主干 `BrowserExtension` 行为 | `BrowserBridge` 原实现 | 已实施修复（涉及文件） |
| --- | --- | --- | --- | --- |
| F-01 | WS 路由 | `ws-transport.ts:85` 连接 `/ws` | 仅监听 `/ext/v1` | 同时挂载 `/ws` 与 `/ext/v1`（`internal/gateway/server.go`） |
| F-02 | 配对流程 | `hello` 传 `pairToken`；`pair.challenge` 展示 `code`；发 `pair.confirm({clientInstanceId, code, accepted: true})` 后直接等待含 `pairToken` 的 `hello.ack` | `hello` 仅读 `deviceToken`；`pair.challenge` 未发 `code`/`helperFingerprint`；`pair.confirm` 仅回 `pair.confirm` 等二次 `hello` | 同时兼容 `pairToken`/`deviceToken`；`pair.challenge` 补齐 `code` 与 `helperFingerprint`；`pair.confirm` 验证通过后立即注册客户端并直发含 `pairToken` 的 `hello.ack`（`internal/gateway/server.go`、`internal/protocol/messages.go`） |
| F-03 | `hello.ack` 字段 | 读取 `helperVersion` 与 `availableAgents[{id, label, ready}]` | 仅输出 `daemonVersion` 与 `{id, status, version}` | 同时输出 `helperVersion`/`daemonVersion` 及 `label`/`ready`/`status`/`version`（`internal/protocol/messages.go`、`internal/agent/probe.go`、`cmd/voiceinput-bridge/main.go`） |
| F-04 | `task.start` 上下文 | 发送嵌套 `activeTabContext: {tabId, url, title}` | 仅读取扁平 `currentUrl`/`currentTitle` | 新增 `ActiveTabContext` 解码与 `EffectiveURL()`/`EffectiveTitle()`，缺失时自动回填 `allowedTabIds`/`windowId`（`internal/protocol/messages.go`、`internal/agent/orchestrator.go`） |
| F-05 | `command.result` 结构 | 返回 `{ok, payload, error: {code, message}}` | 仅解码 `{ok, data, errorCode, errorMessage}` | 新增 `CommandResultPayload.Normalize()` 统一映射 `payload -> data` 与 `error.{code,message} -> errorCode/errorMessage`（`internal/protocol/messages.go`、`cmd/voiceinput-bridge/main.go`） |
| F-06 | DOM 快照格式 | `buildPageSnapshot` 返回数字 `generation` 与 `textExcerpt`（无 `snapshotId`） | 仅读 `snapshotId`，缺失时随机生成 | 当 `snapshotId` 为空且 `generation > 0` 时确定性映射为 `gen_<generation>`，并保留 `textExcerpt` 进紧凑视图（`internal/safety/snapshot_store.go`、`internal/mcpserver/tools.go`） |
| F-07 | 截屏编码 | `command-router.ts:265` 返回 `dataUrl: "data:image/jpeg;base64,..."` | 仅解析 `dataBase64` | 自动剥离 `data:<mime>;base64,` 前缀并输出标准 MCP `ImageContent`（`internal/mcpserver/tools.go`） |
| F-08 | 审批与接管字段 | `approval.request` 渲染 `riskLevel`/`actionSummary`/`ref`/`impactNote`；`takeover.resume` 仅发 `{taskId}` | 未填 `riskLevel`/`actionSummary`/`impactNote`；`HandleTakeoverResume` 强依赖 `requestId` | 补齐 `approval.request` 全字段；`HandleTakeoverResume` 在无 `requestId` 时按 `taskId` 精准匹配（`internal/mcpserver/tools.go`、`internal/safety/gate.go`） |
| F-09 | 语音转写与状态广播 | `voice.start` 不带 `requestId`；`voice.transcript` 读取 `windowId`/`audioLevel`/`errorCode` 且仅接受 `level/partial/final/error`；语音可用性走 `service.status` | 广播 `voice.status`（主干 `VALID_TYPES` 未收录）；发出 `polishing` 类型且缺 `windowId`/`audioLevel` | 补齐 `windowId`/`audioLevel`/`errorCode`，将 `polishing` 映射为 `partial`，语音可用性改由 `service.status` 广播（`cmd/voiceinput-bridge/main.go`） |
| F-10 | `extract_text` 与 `type` 参数 | `action-executor.ts:238` 对任何 `typeof params.selector === 'string'` 直接调用 `document.querySelector(params.selector)`；`type` 读 `pressEnter` | 未传 `selector` 时下发 `"selector": ""`，导致 `DOMException`；`type` 仅传 `submit` | `selector` 为空时省略该键；`browser_type` 同时下发 `submit` 与 `pressEnter`（`internal/mcpserver/tools.go`） |
| F-11 | 快照阶段验证码自动接管与清单对齐 | `ActionExecutor.execute('snapshot')` 检测验证码后直接返回 `TAKEOVER_REQUIRED`；Native Messaging 名为 `com.voiceinput.browser_bridge` | `browser_snapshot` 仅检查成功快照的 `signals.captcha`，未挂起处理 `ErrTakeoverRequired`；清单名为 `com.daubert.voiceinput.bridge` | `browser_snapshot` 捕获 `ErrTakeoverRequired` 后自动进入 `RequestTakeover` 挂起等待并在用户恢复后自动重抓快照；同步对齐 macOS/Windows Native Messaging 清单名（`internal/mcpserver/tools.go`、`platform/`） |

---

## 4. 7 组真实 P2P 用例执行明细与性能数据

| 用例编号 | 测试场景 | 核心断言与验证内容 | 实测耗时 | 结果 |
| --- | --- | --- | --- | --- |
| **P2P-01** | 安全握手、6 位配对与令牌重连 | 1) 伪造网页 `Origin: https://evil-phishing.example.com` 连 `/ws` 被 HTTP `403` 拒绝；2) 真实插件收到 6 位 `pair.challenge` 并与 UDS RPC `bridge.get_pairing_code` 100% 一致；3) `confirmPair` 后收到 `hello.ack` + `pairToken` 并持久化至 `SettingsStore`；4) 断开重连携带 `pairToken` 零弹窗秒连 | 首次配对 **54 ms**；重连 **1 ms** | PASS |
| **P2P-02** | 本地语音实时流式转写 | 调用 `coordinator.startVoice(1)` 经由 `--mock-voice` 实时推送 `level` / `partial` / `final` 帧，`SessionStore.voice.finalText` 完整收到中文转写结果且自动结束录音态 | **105 ms** | PASS |
| **P2P-03** | 抖音 MrBeast 真实端到端 7 步浏览闭环 | 免责声明未勾选时被 `DISCLAIMER_REQUIRED` 拦截；同意后发起 `task.start` → 沙箱 Agent 经真实 Streamable HTTP `/mcp` 依次调用 `browser_status` → `browser_snapshot` (`gen_1`) → `browser_type("MrBeast")` → `browser_click("100人挑战荒岛生存 播放 2.3亿")` → `browser_screenshot` (`image/jpeg`) → `browser_extract_text` → `browser_tabs(open)` → `browser_tabs(close)`；校验真实 DOM `<input>.value === "MrBeast"`、链接点击事件触发、插件面板记录 7 条 `mcp_call` 审计日志 | **131 ms** | PASS |
| **P2P-04** | 方式 A 高风险支付确认闭环 | DOM 放置 `<form><button type="submit">确认支付下单 ¥999</button></form>`：1) 用户点击「拒绝」→ MCP 返回 `APPROVAL_REJECTED`，DOM 点击次数为 `0`；2) 用户点击「同意」→ 一次性 `approvedRequestId` 核销放行，DOM 点击次数 `+1`；同时实证捕获了主干插件二次确认弹窗现象（见 §5 协作项 2） | **311 ms** | PASS |
| **P2P-05** | 方式 A 验证码人工接管与自动重抓 | DOM 注入真实抖音安全验证浮层（`请完成安全验证：向右滑动完成验证`）→ 插件 `detectCaptchaOrLoginWall` 返回 `TAKEOVER_REQUIRED` → Bridge 挂起并推送 `takeover.request` → 模拟用户完成验证移除浮层后调用 `coordinator.resumeTakeover()`（仅传 `{taskId}`）→ Bridge 精准唤醒并自动重抓清爽快照返回给 Agent | 接管恢复重抓 **26 ms** | PASS |
| **P2P-06** | 方式 A 越权拦截矩阵与一键 Stop | 1) 插件黑名单域名 `bank.example.com` 拦截返回 `DOMAIN_BLOCKED`；2) `file:///etc/passwd` 与 `chrome://settings` 返回 `DOMAIN_BLOCKED`；3) 跨标签页 `tab_id=999` 与关闭用户原标签页 `101` 返回 `TAB_OUT_OF_SCOPE`；4) 长耗时任务中触发 `coordinator.cancelTask()`，租约释放与子进程组终止立即完成 | 一键 Stop **< 5 ms**（实测采样 `0–1 ms`，目标 ≤ 300 ms） | PASS |
| **P2P-07** | 通用外部 MCP 客户端直连边界验证 | 启动真实 `voiceinput-bridge mcp-stdio`（模拟 Manus / Workbuddy / 豆包）：`initialize` + `tools/list` 正确返回全部 **17 个纯 `browser_*` 工具**（零终端工具）；`browser_session_start` 成功建立外部会话并获取单例租约；向未修改的主干 `BrowserExtension` 下发 `browser_snapshot` 时复现 Gate 1 返回 `[UNSOLICITED_TASK_REJECTED]`；`browser_session_end` 正确释放全局锁 | **262 ms** | PASS |

---

## 5. 主干 `BrowserExtension` 侧遗留的 2 项待协作改进项

本次测试严格保持主干 `BrowserExtension` 零修改，因而清晰定位了主干插件侧在正式支持**外部通用 MCP 客户端（Manus / Workbuddy / 豆包 / Claude Desktop）**与**消除高风险双次弹窗**前需要补齐的 2 处小范围改动：

### 协作项 1（P0 — 外部通用 MCP 客户端直连真实插件的授权握手）

- **实测现象（P2P-07）**：当外部 MCP 客户端通过 `voiceinput-bridge mcp-stdio` 或 `/mcp` 调用 `browser_session_start` 后，再调用 `browser_snapshot` 控制主干 `BrowserExtension` 时，插件侧 `PolicyEngine` Gate 1（`BrowserExtension/src/shared/policy/policy-engine.ts:231`）拒绝执行并返回：
  `[UNSOLICITED_TASK_REJECTED] v1 仅接受由插件面板主动发起的任务指令，已拒绝未绑定活动 taskId 的命令。`
- **根因**：`BrowserExtension` 合入主干时仅实现了侧边面板主动发起的 `task.start`，其 `schema.ts:302` 的 `VALID_TYPES` 尚未注册 `task.external_request` / `task.external_accept` / `task.external_reject`，因此无法为外部 MCP 客户端绑定活动 `taskId` 与 `allowedTabIds`。
- **最小改造建议（约 45 行代码）**：
  1. `BrowserExtension/src/shared/protocol/schema.ts`：在 `VALID_TYPES` 与 `MessagePayloads` 中新增 `task.external_request`（`{taskId, clientName, goal, requestedUrl?}`）、`task.external_accept`（`{taskId, windowId, allowedTabIds}`）、`task.external_reject`（`{taskId, reason}`）。
  2. `BrowserExtension/src/shared/background/service-coordinator.ts`：在 `handleInbound` 处理 `task.external_request`，向侧边面板展示「外部 AI 客户端（如 Manus / Workbuddy / 豆包）请求接管当前标签页」一键授权卡片；用户点击「允许」后调用 `this.sessionStore.startTask(...)` 绑定当前活跃标签页与 `taskId`，并回传 `task.external_accept`。
  3. `BrowserExtension/src/shared/ui/components/StatusBanners.tsx`：补充外部会话授权提示卡与「允许一次 / 拒绝」按钮。

### 协作项 2（P1 — 高风险动作双端重复确认弹窗去重）

- **实测现象（P2P-04）**：当高风险按钮（如「确认支付下单 ¥999」）同时命中 `BrowserBridge` 风险引擎与 `BrowserExtension` Gate 5 时，`BrowserBridge` 先下发 `approval.request`，用户点击「同意」后，`BrowserBridge` 下发携带一次性 `approvedRequestId` 的 `command.exec`，但主干 `BrowserExtension` 仍会再次弹出本地 Gate 5 确认卡片（`doubleApprovalPromptObservedOnMainExtension: true`），造成用户需要点两次同意。
- **根因**：`ServiceCoordinator.respondApproval`（`BrowserExtension/src/shared/background/service-coordinator.ts:301`）在将远程审批结果回传 Bridge 时，未把对应的 `cmdId` 写入 `this.sessionStore.approveCommand(cmdId)`；且 `CommandRouter.handleCommand`（`command-router.ts:134`）仅检查本地 `approvedCmdIds`。
- **最小改造建议（3 行代码）**：
  - 在 `ServiceCoordinator.respondApproval`（`service-coordinator.ts:301`）的 `if (!handledLocally)` 分支中，先读取当前 `active.pendingApproval`，若 `decision === 'approve' && active.pendingApproval?.cmdId`，调用 `this.sessionStore.approveCommand(active.pendingApproval.cmdId)`；同时保留在未收到 `approval.request` 时由插件 Gate 5 独立兜底的末梢防线。

---

## 6. 复现命令与交付建议

### 一键复现本次 P2P 测试

```bash
# 1. 运行 BrowserBridge 全量 Go -race 回归测试
cd /Users/daubert/VoiceInput/.worktrees/browser-mcp-bridge/BrowserBridge
go test -race -count=1 ./...

# 2. 运行主干 BrowserExtension 基线测试（32/32）
cd /Users/daubert/VoiceInput/BrowserExtension
./node_modules/.bin/vitest run

# 3. 运行真实双端 P2P 联调测试（7/7）
cd /Users/daubert/VoiceInput/BrowserExtension
./node_modules/.bin/vitest run \
  --root /Users/daubert/VoiceInput/.worktrees/browser-mcp-bridge/BrowserBridge/tests/p2p \
  --environment happy-dom \
  --reporter=verbose \
  p2p.test.ts
```

### 下一步合入与真机验收建议

1. 将 `feat/browser-mcp-bridge` 分支合入 `main`（包含本次 11 项 P2P 协议兼容修复、三平台零 CGO 构建产物与可重复执行的 `tests/p2p/` 自动化套件）。
2. 在主干 `BrowserExtension` 上合入 §5 中的两处小改动（`task.external_request`/`accept` 握手 + 远程审批 `approveCommand` 去重），随后即可将 `P2P-04` 与 `P2P-07` 的断言升级为「零二次弹窗」与「Manus/Workbuddy/豆包直连主干插件完成真实 DOM 快照与点击」。
3. 真机浏览器冒烟验证：在 Chrome `chrome://extensions` 加载 `BrowserExtension/dist/chrome-mv3/` 并运行 `./dist/voiceinput-bridge-darwin-arm64 daemon --mock-voice`，在真实抖音与飞书网页完成一次可视化配对、语音发指令与高风险拦截人工验收。
