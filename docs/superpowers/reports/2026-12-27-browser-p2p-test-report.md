# VoiceInput 浏览器自动化双端 P2P 联调测试报告（终版・已合入主干）

- **测试日期**：2026-12-27
- **测试环境**：macOS (`darwin/arm64`)，Go `go1.26.12`，Node.js `v24.22.3`，Vitest `3.2.7` + Happy-DOM `17.4.4`
- **主干集成基线**：`main` 分支（合入提交 `ceb3c02`，包含 `BrowserExtension` 与 `BrowserBridge` 全部源码及双端修复）
- **双端被测产物**：
  - `BrowserExtension`：TypeScript 类型检查零错误，Chrome MV3（`dist/chrome-mv3`）与 Safari MV3（`dist/safari-mv3`）构建通过
  - `BrowserBridge`：三平台零 CGO 静态二进制（`darwin/arm64` 9.0 MB、`windows/amd64` 9.8 MB、`windows/arm64` 9.0 MB）

## 1. 测试结论摘要

本次 P2P 联调在**真实进程、真实本地回环网络套接字（`ws://127.0.0.1:<port>/ws` + UDS 控制面 RPC + Streamable HTTP `/mcp` + `voiceinput-bridge mcp-stdio`）与真实插件 DOM 引擎**下完成。联调中发现的 **14 项双端协议、竞态与交互问题（`BrowserBridge` 侧 12 项、`BrowserExtension` 侧 2 项）已全部完成修复、闭环复测并合入主干 `main`，当前遗留缺陷数为 `0`**。

主干合入后，所有三层自动化验收测试与双端构建均直接基于 `main`（仓库相对路径、生产默认安全模式，无 `--allow-external-mcp` 豁免）一次通过：

| 测试层 | 测试套件 | 通过 / 总数 | 耗时 | 说明 |
| --- | --- | --- | --- | --- |
| 浏览器插件基线（`main`） | `BrowserExtension` `tsc --noEmit` + 全量 Vitest（unit + dom + ui + loopback E2E）+ Chrome/Safari MV3 构建 | **33 / 33** | 4.16 s | 新增外部 MCP 一键授权卡片 UI 单测，Chrome/Safari 双端构建成功 |
| 本地伴生服务基线（`main`） | `BrowserBridge` 全量 `go test -race -count=1 ./...`（12 个含测试包 + 4 套二进制集成测试）+ 三平台零 CGO 编译 | **12 / 12 包** | ~16 s | `-race` 零数据竞争，三平台零 CGO 静态编译全部成功 |
| 双端真实 P2P 联调（`main`） | `BrowserBridge/tests/p2p/p2p.test.ts`（`BrowserExtension` 源码 ↔ `voiceinput-bridge` 真二进制） | **7 / 7** | 1.81 s | 生产默认安全模式，零二次确认弹窗，通用外部 MCP 客户端授权/拒绝与真实 DOM 操控全链路闭环 |

---

## 2. 真实 P2P 联调拓扑

```text
[BrowserExtension (main 分支源码)]
  ServiceCoordinator
    ├── SettingsStore (持久化 pairToken / 黑名单 / 免责声明)
    ├── SessionStore (面板状态机: connection / voice / task / externalRequest / approval / takeover)
    ├── CommandRouter + PolicyEngine (6 重方式 A 安全闸门 + 远端审批 cmdId 去重同步)
    ├── ActionExecutor + RefStore + buildPageSnapshot + detectCaptchaOrLoginWall (Happy-DOM 真实页面)
    └── LocalWSTransport (ws://127.0.0.1:<port>/ws, Origin: chrome-extension://...)
          │
          │  真实本地回环 WebSocket (Wire Protocol v1.0)
          ▼
[voiceinput-bridge-darwin-arm64 (独立零 CGO Go 守护进程)]
  ├── Gateway Server (/ws + /ext/v1, Origin 校验, 6 位配对, ping/pong)
  ├── Control RPC Server (UDS: bridge.health / bridge.get_pairing_code / bridge.shutdown)
  ├── Voice Relay (--mock-voice 流式 level/partial/final)
  ├── Agent Orchestrator (Fail-Closed 探针 + 隔离工作区 + 单次 taskMcpToken + 严格先释放租约后发 done)
  │     └── 沙箱 Agent 子进程 ──(真实 Streamable HTTP POST /mcp)──▶ MCP Core (17 个纯 browser_* 工具)
  └── Safety Gate (方式 A 风险引擎 + 长挂起确认/接管 + <=300ms 进程组终止)
          ▲
          │  真实 UDS + JSON-RPC stdio (默认安全模式，需插件一键授权)
[通用外部 MCP 客户端 (voiceinput-bridge mcp-stdio，模拟 Manus / Workbuddy / 豆包 / Claude Desktop)]
```

---

## 3. 全部 14 项联调问题修复清单（已全部闭环）

### 3.1 `BrowserBridge` 侧修复（12 项）

| 编号 | 类别 | 原差异 / 缺陷现象 | 已实施修复与涉及文件 | 状态 |
| --- | --- | --- | --- | --- |
| F-01 | WS 路由 | 插件连 `/ws`，Bridge 原仅挂 `/ext/v1` | 同时挂载 `/ws` 与 `/ext/v1`（`BrowserBridge/internal/gateway/server.go`） | 已验证 |
| F-02 | 配对流程 | `hello` 传 `pairToken`，`pair.challenge` 需带 `code`，`pair.confirm` 后直接等待含 `pairToken` 的 `hello.ack` | 兼容 `pairToken`/`deviceToken`；补齐 `code`/`helperFingerprint`；`pair.confirm` 校验通过后立即注册客户端并直发含 `pairToken` 的 `hello.ack`（`internal/gateway/server.go`、`internal/protocol/messages.go`） | 已验证 |
| F-03 | `hello.ack` 字段 | 插件读 `helperVersion` 与 `availableAgents[{id, label, ready}]` | 同时输出 `helperVersion`/`daemonVersion` 与 `label`/`ready`/`status`/`version`（`internal/protocol/messages.go`、`internal/agent/probe.go`、`cmd/voiceinput-bridge/main.go`） | 已验证 |
| F-04 | `task.start` 上下文 | 插件发送嵌套 `activeTabContext: {tabId, url, title}` | 新增 `ActiveTabContext` 解码与 `EffectiveURL()`/`EffectiveTitle()`，自动回填 `allowedTabIds`/`windowId`（`internal/protocol/messages.go`、`internal/agent/orchestrator.go`） | 已验证 |
| F-05 | `command.result` 结构 | 插件返回 `{ok, payload, error: {code, message}}` | 新增 `CommandResultPayload.Normalize()` 统一兼容 `payload`/`data` 及嵌套 `error`（`internal/protocol/messages.go`、`cmd/voiceinput-bridge/main.go`） | 已验证 |
| F-06 | DOM 快照格式 | 插件返回数字 `generation` 与 `textExcerpt`（无 `snapshotId`） | 确定性映射 `generation -> gen_<N>` 并保留 `textExcerpt`（`internal/safety/snapshot_store.go`、`internal/mcpserver/tools.go`） | 已验证 |
| F-07 | 截屏编码 | 插件返回 `dataUrl: "data:image/jpeg;base64,..."` | 自动剥离 `data:<mime>;base64,` 前缀并输出标准 MCP `ImageContent`（`internal/mcpserver/tools.go`） | 已验证 |
| F-08 | 审批与接管字段 | 插件渲染 `riskLevel`/`actionSummary`/`ref`/`impactNote`，且 `takeover.resume` 仅传 `{taskId}` | 补齐 `approval.request` 全字段；`HandleTakeoverResume` 无 `requestId` 时按 `taskId` 精准匹配（`internal/mcpserver/tools.go`、`internal/safety/gate.go`） | 已验证 |
| F-09 | 语音转写与状态广播 | 插件读取 `windowId`/`audioLevel`/`errorCode`，不支持 `polishing` 与 `voice.status` | 补齐 `windowId`/`audioLevel`/`errorCode`，`polishing -> partial`，语音状态改走 `service.status`（`cmd/voiceinput-bridge/main.go`） | 已验证 |
| F-10 | `extract_text` 与 `type` 参数 | 空字符串 `selector: ""` 触发 `document.querySelector("")` 异常；`type` 读 `pressEnter` | `selector` 为空时省略该键；`browser_type` 同时下发 `submit` 与 `pressEnter`（`internal/mcpserver/tools.go`） | 已验证 |
| F-11 | 验证码自动接管与清单名 | 插件快照遇验证码直接返 `TAKEOVER_REQUIRED`；Native Host 名为 `com.voiceinput.browser_bridge` | `browser_snapshot` 捕获 `ErrTakeoverRequired` 后自动挂起人工接管并在恢复后重抓快照；对齐 macOS/Windows 清单 `"name"`（`internal/mcpserver/tools.go`、`platform/`） | 已验证 |
| F-12 | 背靠背任务 `TASK_BUSY` 竞态 | 原 `EventDone` 回调先发 `task.event(done)`，待子进程退出后才 `ReleaseTask`，连续提交任务时偶发 `TASK_BUSY` | 在 `Orchestrator` 中改为缓存 `doneMessage`，待 `handle.Wait()`、清理临时配置、清日志并完成 `leases.ReleaseTask` 后再发送 `task.event(done)`，建立严格 happens-before（`internal/agent/orchestrator.go`） | 已验证 |

### 3.2 `BrowserExtension` 侧修复（2 项）

| 编号 | 类别 | 原缺陷现象 | 已实施修复与涉及文件 | 状态 |
| --- | --- | --- | --- | --- |
| F-13 | 通用外部 MCP 授权握手（原 P0） | Manus / Workbuddy / 豆包等外部客户端通过 `mcp-stdio` 建立会话后下发命令触发 Gate 1 `UNSOLICITED_TASK_REJECTED` | 新增 Wire v1.0 `task.external_request` / `task.external_accept` / `task.external_reject`；在 `SessionStore`、`ServiceCoordinator.respondExternalRequest`（含免责声明/单例锁/域名黑白名单校验）、`browser-runtime.ts`、`bridge.ts`、`StatusBanners.tsx`、`PanelApp.tsx` 完成一键授权卡片闭环并补齐 UI 单测 | 已验证 |
| F-14 | 高风险双端确认去重（原 P1） | 高风险点击在 Bridge 审批通过后仍会触发插件本地 Gate 5 二次弹窗 | 在 `ServiceCoordinator.respondApproval` 远端分支中同步 `this.sessionStore.approveCommand(active.pendingApproval.cmdId)`；既消除重复弹窗，又完整保留未审批高风险命令的本地 Gate 5 末梢兜底防线 | 已验证 |

---

## 4. 主干合入后 7 组真实 P2P 用例终验结果

以下数据直接采自合入 `main` 后的复跑输出（总计 `1.81 s`，**7 / 7 PASS**）：

| 用例编号 | 测试场景 | 核心验证内容 | 主干实测指标 | 结果 |
| --- | --- | --- | --- | --- |
| **P2P-01** | 安全握手、6 位配对与令牌重连 | 1) 伪造网页 `Origin` 被 HTTP `403` 拒绝；2) 6 位 `pair.challenge` 与 UDS RPC `bridge.get_pairing_code` 一致；3) `confirmPair` 获取并持久化 `pairToken`；4) 携带 `pairToken` 零弹窗秒连 | 首次配对 **53 ms**；令牌重连 **1 ms**；`spoofedOriginStatus = 403` | PASS |
| **P2P-02** | 本地语音实时流式转写 | `coordinator.startVoice(1)` 经由 `--mock-voice` 实时接收 `level` / `partial` / `final` 帧，写入 `voice.finalText` 并自动结束录音态 | **104 ms** | PASS |
| **P2P-03** | 抖音 MrBeast 真实 7 步 DOM 闭环 | 免责声明拦截 `DISCLAIMER_REQUIRED` → 同意后经真实 Streamable HTTP `/mcp` 连续执行 `status` / `snapshot(gen_1)` / `type("MrBeast")` / `click` / `screenshot(image/jpeg)` / `extract_text` / `tabs(open+close)`；验证真实 DOM `<input>.value === "MrBeast"`、点击回调触发及面板记录 7 条 `mcp_call` 日志 | **155 ms**（`mcpLogs = 7`） | PASS |
| **P2P-04** | 方式 A 高风险支付确认闭环（零二次弹窗） | `<button type="submit">确认支付下单 ¥999</button>`：1) 用户拒绝 → 返回 `APPROVAL_REJECTED`，DOM 点击 `0` 次；2) 用户同意一次 → 立即放行且 DOM 点击 `1` 次，强断言 `doubleApprovalPromptObservedOnMainExtension === false` | **314 ms**；二次弹窗：`false` | PASS |
| **P2P-05** | 方式 A 验证码人工接管与自动重抓 | 注入真实抖音安全验证浮层 → 插件返回 `TAKEOVER_REQUIRED` → Bridge 挂起并推送 `takeover.request` → 用户完成验证调用 `resumeTakeover()`（仅传 `{taskId}`）→ Bridge 精准唤醒并自动重抓清爽快照 | 恢复重抓 **25 ms** | PASS |
| **P2P-06** | 方式 A 越权拦截矩阵与一键 Stop | 黑名单 `bank.example.com`、`file:///etc/passwd`、`chrome://settings` 均返回 `DOMAIN_BLOCKED`；跨标签页 `999` 与关闭用户原标签页 `101` 返回 `TAB_OUT_OF_SCOPE`；长耗时任务一键 Stop 立即释放锁并终止进程组 | 一键 Stop **< 5 ms**（本次采样 `0 ms`，目标 ≤ 300 ms） | PASS |
| **P2P-07** | 通用外部 MCP 客户端授权/拒绝与真实 DOM 操控（默认安全模式） | 启动真实 `voiceinput-bridge mcp-stdio`（守护进程未开 `--allow-external-mcp`）：1) 枚举全部 **17 个纯 `browser_*` 工具**；2) 模拟「豆包」请求会话，用户在插件点拒绝 → 返回 `APPROVAL_REJECTED`；3) 模拟「Manus」请求会话，用户在插件点允许 → `task.external_accept` 绑定 `[101]` → 连续调用真实 `browser_snapshot`、`browser_click`（触发真实 DOM 点击）、`browser_extract_text`、`browser_session_end` → 插件任务状态平滑转为 `done` | 全闭环 **28 ms**（用例总计 62 ms） | PASS |

---

## 5. 主干一键复现命令

```bash
# 1. BrowserBridge 全量 Go -race 回归测试与三平台零 CGO 编译
cd /Users/daubert/VoiceInput/BrowserBridge
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/voiceinput-bridge-darwin-arm64 ./cmd/voiceinput-bridge

# 2. BrowserExtension 类型检查、Vitest（33/33）与 Chrome/Safari MV3 构建
cd /Users/daubert/VoiceInput/BrowserExtension
pnpm typecheck && pnpm test && pnpm build:all

# 3. 双端真实 P2P 联调测试（7/7，100% 仓库相对路径）
cd /Users/daubert/VoiceInput/BrowserExtension
pnpm exec vitest run --root ../BrowserBridge/tests/p2p p2p.test.ts
```
