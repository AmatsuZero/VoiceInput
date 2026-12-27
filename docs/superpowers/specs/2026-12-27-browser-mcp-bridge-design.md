# VoiceInput 本地伴生服务（统一 Browser MCP Server + Agent Bridge）设计文档

- **日期**：2026-12-27
- **项目规模**：完整项目（Full Project）
- **开发分支与 Worktree**：`feat/browser-mcp-bridge`（`.worktrees/browser-mcp-bridge`）
- **目标平台**：首发 macOS（Apple Silicon，macOS 26+ / 重点适配 macOS 27.3+ 权限体系）；同一原生核心通过跨平台抽象兼容后续 Windows 配套端（x64 / arm64）
- **关联设计文档**：
  - 语音输入桌面端 MVP：`docs/superpowers/specs/2026-12-27-voice-input-mvp-design.md`
  - 跨浏览器自动化插件（并行分支 `feat/browser-extension`）：`docs/superpowers/specs/2026-12-27-browser-extension-design.md`（已与该文档 §5.3、§6.1.1、§6.3、§6.4 第 1–7 条逐项对齐）

---

## 1. 产品意图与核心定位（Intent & Why）

为 VoiceInput 桌面端配套打造一套**独立、轻量、全机单例的本地伴生服务（`voiceinput-bridge` / 本地 RPC Helper）**，在「浏览器插件（Chrome + Safari）」、「本机外部 AI Agent（Claude Code / Codex）」与「VoiceInput 本地语音引擎」三者之间建立统一控制面、协议路由与安全闸门。

用户在 Chrome 或 Safari 侧边面板里用语音（或文字）说出一句自然语言任务——例如“帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下”——伴生服务接收来自插件的 `task.start`，调度用户本机已安装的 Claude Code / Codex 在**严格浏览器沙箱**内规划多步操作，通过统一 Browser MCP Server 将标准原子操作安全下发给用户当前真实已登录的浏览器标签页执行，并将分层进度、高风险确认与人工接管请求实时推回侧边面板。

本模块坚持四条产品级定调：
1. **v1 不自建 LLM Agent**：全部意图理解、多步规划与联网能力复用用户本机既有外部 Agent（v1 优先支持 Claude Code 与 Codex），并抽象统一 `AgentAdapter` 接口以便未来扩展其他外部 Agent 或可选内置模型。
2. **模块严格解耦，不污染 VoiceInput MVP 核心听写链路**：作为独立原生伴生进程开发与打包，初期随 `VoiceInput.app` 托管启停；与仍在开发中的 VoiceInput 主 App 之间先以版本化本地 IPC 契约解耦预留接口，支持内置 Mock 独立联调与主 App 就绪后零改对接。
3. **全机「进程级单例 + 会话级单例」与双入口统一控制面**：无论用户打开多少个 Chrome 窗口、多 Profile，还是同时连接 Chrome 与 Safari，本机永远仅运行 **1 个**常驻伴生守护进程，且同一时刻全局仅允许 **1 个**活跃浏览器自动化任务。统一 Browser MCP Server（同时支持标准 `mcp-stdio` 与 Streamable HTTP `/mcp`）自 v1 起即同时服务两类用户入口：
   - **入口 A（插件侧边面板发起）**：用户在浏览器面板内语音/打字，由 Agent Bridge 驱动本机已安装的 Claude Code / Codex；
   - **入口 B（任意外部标准 MCP 客户端直连）**：面向未安装程序员 CLI 的普通用户，支持将 `voiceinput-bridge` 直接接入 **Manus、Workbuddy、豆包、Claude Desktop、Cursor** 等任意支持 MCP 的桌面 AI 客户端，通过标准会话工具主动创建并控制浏览器自动化会话（同样严格受方式 A 授权、确认卡、接管卡与一键 Stop 约束）。
4. **隐私与防注入硬红线**：登录态 Cookie 与鉴权头始终留在用户浏览器本地，绝不读取或透传给外部 Agent；外部 Agent 默认运行在禁用本地 Shell、禁用本地文件读写与隔离空工作目录的严格浏览器沙箱中（无法满足沙箱能力的旧版 CLI 执行 Fail-Closed 拒绝），防止恶意网页通过 Prompt Injection 操控用户本机。

---

## 2. 目标、非目标与反目标（Goals, Non-Goals, Anti-Goals）

### 2.1 v1 目标（Goals）
1. **零第三方运行时的原生跨平台单二进制**：一份原生编译核心同时产出 macOS（`arm64`）与 Windows（`x64`/`arm64`）无依赖可执行文件，待机常驻内存 **≤ 25 MB**，冷启动 **< 50 ms**，贴合 VoiceInput 整机 ≤ 100 MB 的轻量化约束。
2. **面向通用客户端的统一 Browser MCP 工具面与 `BrowserDriver` 抽象**：标准提供 `voiceinput-bridge mcp-stdio`（最通用，开箱接入 Manus / Workbuddy / 豆包 / Claude Desktop / Cursor）与 Streamable HTTP `/mcp` 双传输，暴露 `browser_session_start` / `browser_session_end` 会话生命周期工具与 15 个高信噪比原子页面工具；v1 默认通过 `WebExtensionDriver` 驱动 Chrome/Safari 标准 WebExtension 插件（零 `chrome.debugger`、零 Playwright、零 `safaridriver` 未登录新窗口），底层预留 `BrowserDriver` 接口以便二期挂载官方 `/usr/bin/safaridriver --mcp` 或 Chrome CDP。
3. **双浏览器可靠通信、1 MB Native Messaging 适配与零配置配对**：Safari 通过 `VoiceInput.app` 内嵌沙盒 `.appex` 的 `SafariWebExtensionHandler` 自动零感连接；Chrome 优先通过 Native Messaging 薄转发垫片直连唯一单例，未注册时回退 `127.0.0.1` 固定 3 端口池（`19210 → 19211 → 19212`）+ 严格 `Origin` 校验 + 首次 6 位配对码；全双工单条消息负载严格控制在 **≤ 800 KB** 以兼容 Chrome Native Messaging 1 MB 硬上限。
4. **稳健且沙箱化的 Agent Bridge（Claude Code + Codex）**：可靠驱动本机已登录的 Claude Code（无头 `stream-json` + `--resume` + `--strict-mcp-config` + `--tools ""`）与 Codex（主通道 `app-server` JSON-RPC + `exec --json` 降级，均强制禁用本地 Shell 与文件写入），在隔离空目录中运行，流式分层推送中文 `step_update` 与底层 `mcp_call` 明细。
5. **与 VoiceInput 主 App 的标准化预留契约**：定义清晰的进程托管契约与本地语音直连 JSON-RPC 接口（macOS UDS / Windows Named Pipe），代理 `voice.start` / `voice.stop` → `voice.transcript(partial | final | level | error)`，彻底绕开 macOS 27.3「系统与应用保护覆盖」粘贴权限限制；VoiceInput 不可用时清晰返回 `voiceAvailable: false` / `VOICE_UNAVAILABLE`。
6. **硬性方式 A 安全闸门与确定性一键 Stop**：在本地服务侧与插件侧形成双层纵深防御——严格限定标签页作用域、确定性 DOM 语义规则 + Agent 意图双重拦截高风险操作、支持 **≥ 5 分钟长时挂起** 等待人工确认或接管、单次有效 `approvedRequestId` 防复用、收到 `task.cancel` 后 **≤ 500 ms（工程目标 ≤ 300 ms）** 确定性中止挂起工具并清理整棵 Agent 子进程树。
7. **有界故障自愈、防崩溃死循环与主 App 松耦合**：进程保活、崩溃熔断（60 秒 ≥ 3 次崩溃熔断停止自动重启）、孤儿 Agent 清理与动作级重试决策统一收口在本地服务侧（插件保持极薄）；明确区分「用户主动关闭」与「异常崩溃」；VoiceInput 主 App 与伴生服务互不拖垮，任务中途崩溃恢复后明确上报 `interrupted` 事件由用户手动决定继续/重跑/放弃。

### 2.2 非目标（Non-Goals — v1 明确延后）
- **本机终端 Shell / PTY 会话控制能力**：本服务专注**浏览器控制**，严禁向 Browser MCP 暴露本机命令执行、Shell/PTY 会话或本地文件读写工具，避免网页 Prompt Injection 逃逸到本机。
- Windows 实机安装包与实机端到端验收（v1 保证 Go 核心零 CGO 交叉编译 `GOOS=windows` 通过及平台适配接口单测覆盖；Windows 端实机联调与 Chrome Web Store 上架随 Windows 配套客户端里程碑交付）。
- 内置自研 LLM 推理循环、云端模型代理或账号计费体系。
- 二期可选调试驱动的具体实现（`/usr/bin/safaridriver --mcp`、Chrome CDP/Playwright 后端，v1 仅定义 `BrowserDriver` 抽象接口）。
- 任意页面 JavaScript 执行（`eval_js`）、Cookie/localStorage/IndexedDB 读取、网络请求抓包/改包等高危调试工具。
- 多任务并发操控多个浏览器标签页（v1 明确采用全机单活跃任务模型）。
- 自动绕过验证码、自动登录凭据托管或对抗网站反爬机制。
- Firefox 浏览器适配。

### 2.3 反目标（Anti-Goals — 即使功能跑通也算失败）
- **网页 Prompt Injection 逃逸到本机**：被浏览网页的恶意隐藏文本诱导侧边面板拉起的 Claude Code / Codex 执行本机 Shell 命令、读取用户代码仓库/密钥文件（如 `~/.ssh`）或修改本地文件。
- **沙箱降级妥协**：因旧版 CLI 不支持禁用本地 Shell 而静默降级为“放开本机命令执行”。
- **进程泛滥或会话串扰**：打开多个 Chrome 窗口、多 Profile 或同时使用 Chrome 与 Safari 时拉起多个守护进程，或窗口 A 的任务误操作窗口 B 的标签页。
- **高风险动作可被 LLM 绕过**：仅依赖 LLM 自觉“先问用户”而不做确定性服务/插件双层校验，导致模型跳过确认直接提交表单、发消息、删数据或下单支付。
- **断线重连静默重放副作用**：MV3 Service Worker 休眠或网络抖动重连后，更换新 `cmdId` 自动重发 `click` / `type` / `press_key` 指令造成重复发送或重复下单。
- **一键 Stop 停不住或留僵尸进程**：用户点 Stop 后 Agent 子进程仍在后台继续调工具、继续烧 Token，或伴生服务崩溃后残留孤儿 `claude`/`codex` 子进程。
- **崩溃死循环或违背用户停机意图**：服务持续崩溃时无限循环拉起吃爆 CPU/狂弹崩溃框，或用户在桌面端主动关闭自动化开关/退出服务后被后台保活或薄垫片强行复活。
- **主 App 与伴生服务互相拖垮**：VoiceInput 主 App 异常崩溃导致浏览器文字自动化任务中断，或 RPC Helper 异常崩溃影响 VoiceInput 正常日常语音听写。
- **隐私日志泄漏**：伴生服务默认日志文件明文记录用户语音内容、Prompt 原文、网页 DOM 正文或表单输入值。

---

## 3. 核心架构路线对比与选型（Approaches）

在敲定技术底座前，结合 VoiceInput 待机内存预算（≤ 100 MB）、macOS 27.3 权限/Safari `.appex` 沙盒约束以及未来 Windows 配套端跨平台维护成本，评估了三条真实可行的工程路线，最终由产品负责人选定 **路线一**：

| 路线 | 做法概述 | 核心权衡 | 结论 |
|---|---|---|---|
| **路线一：跨平台原生单二进制核心（Go，协议兼容 Rust）+ 各平台薄 OS 原生桥接壳** | 使用 Go 将守护进程、统一 Browser MCP Server、Agent Bridge、方式 A 安全闸门编译为单一零依赖原生可执行文件 `voiceinput-bridge`（macOS 放 `VoiceInput.app/Contents/Helpers/` 配合 `SMAppService`/`launchd` 独立保活，Windows 放 `helpers\voiceinput-bridge.exe` 独立后台运行且用子 Job Object 管 Agent 子进程）；仅极薄的 OS 专属胶水（macOS Safari `.appex` Handler 约 150 行 Swift、主 App 控制壳）使用各平台原生语言。 | 待机内存极低（~15–25 MB）、冷启动 < 30 ms、零外部运行时依赖、单命令交叉编译 macOS `arm64` + Windows `x64`/`arm64`、Developer ID 签名公证无坑；Go 的 `context.Context` 与 goroutine 对 WebSocket/JSON-RPC/子进程流式控制及确定性取消极为稳健；MCP/Agent/安全逻辑只维护一份代码，双端永不漂移。代价是与 TS 编写的浏览器插件分属两种语言，需维护一份共享 `protocol.v1.schema.json` 契约文件。 | **已选定（v1 主路线）** |
| **路线二：TypeScript / Node.js（或 Bun 单文件打包）守护进程** | 采用相同三合一进程拓扑，用 TypeScript + 官方 `@modelcontextprotocol/sdk` 实现，通过 Bun compile / Node SEA 或捆绑精简 Node 运行时分发。 | 与浏览器插件 100% 共享 TS/Zod 协议类型、官方 MCP SDK 跟进最快；但单包体积大（~60–95 MB）、V8/JSC 常驻内存偏高（~45–80 MB，挤压 VoiceInput ≤ 100 MB 预算，常需做复杂空闲休眠补偿），且独立打包 JS 运行时在 macOS 公证签名上存在额外维护成本。 | 放弃 |
| **路线三：双端彻底各自原生（macOS 纯 Swift 6 Helper + 未来 Windows 用 C#/C++ 重写）** | 延续 VoiceInput MVP 的纯 Swift 路线，先用 Swift 6 写独立伴生 Helper，待 Windows 端开发时另行重写。 | 短期与 `VoiceInputCore` / Safari `.appex` 同语言栈、零语言切换；但未来 Windows 端必须把整套 MCP Server、Claude Code/Codex CLI 驱动、安全闸门规则引擎从头重写并长期双端维护，演进与同步成本过高。 | 放弃 |

> *[设计决策 · 语言锁定]* 本机已预装 Go 工具链（`/opt/homebrew/bin/go`），且 Go 官方 MCP SDK（`modelcontextprotocol/go-sdk`）与标准库网络/子进程取消语义对伴生守护进程最为顺手，v1 默认采用 **Go** 实现；本文档全部协议、IPC 与状态机均保持语言无关，若团队后续希望与 VoiceInput 二期 Rust 内核统一语言栈，可无损以 Rust 替换同一二进制契约。

---

## 4. 系统约束、全机单例形态与生命周期（Constraints & Lifecycle）

### 4.1 为什么不是私有 `.xpc` Bundle，而是「类 XPC 托管单实例 Helper」
在产品生命周期与体验上，`voiceinput-bridge` 完全等同于 macOS 的原生伴生 Helper（随 `VoiceInput.app` 启动、驻留、退出，不随浏览器窗口数分裂）；但底层打包形态采用 `VoiceInput.app/Contents/Helpers/voiceinput-bridge` 独立原生可执行文件，而非苹果私有 `.xpc` Service Bundle。原因有二：
1. **多客户端汇聚与故障隔离需求**：苹果私有 `.xpc` 服务按系统安全边界**仅允许宿主 `VoiceInput.app` 连接**且生死强绑定宿主进程，Chrome 拉起的 Native Messaging Host、外部 Agent MCP 客户端无法直连，宿主崩溃时 XPC 也会随之中断；独立单实例 Helper 通过权限受控的本机 Socket / Loopback 既能让 VoiceInput 主 App、Safari `.appex`、Chrome 插件与外部 Agent 汇聚到**全机唯一进程**，又能实现与主 App 的故障松耦合。
2. **macOS 与 Windows 架构对称**：在 Windows 上，同一套代码编译为 `voiceinput-bridge.exe`，作为独立用户态单实例后台伴生进程运行（仅为自身拉起的 Agent 子进程绑定 Win32 Job Object 防孤儿），两端拥有完全对称的生命周期、单实例与故障隔离语义。

### 4.2 一鱼三吃的单一二进制子命令拓扑
整个伴生服务仅分发 **1 个**原生可执行文件 `voiceinput-bridge`（Windows 为 `voiceinput-bridge.exe`），按子命令承担三种角色：

| 子命令 | 角色与运行形态 | 进程数约束 |
|---|---|---|
| `voiceinput-bridge daemon` | **全机唯一常驻守护进程**。持有插件连接池、全局单例任务锁、统一 Browser MCP Core、方式 A 安全闸门、Agent Bridge 调度器、以及 VoiceInput 语音直连客户端。 | **全机严格 ≤ 1**（由文件锁/命名互斥锁强制保证） |
| `voiceinput-bridge native-host` | **极薄 Chrome Native Messaging 转发垫片（Thin Shim）**。Chrome 按标准 4 字节小端长度前缀 stdio 协议拉起它；它不自建服务，直接连入唯一 `daemon` 的本机控制通道（UDS / Named Pipe）透传 Wire v1 JSON 报文。 | 每 Chrome Profile 最多 1 个极薄垫片（内存 < 8 MB） |
| `voiceinput-bridge mcp-stdio` | **极薄 MCP stdio 转发垫片**。供不支持 HTTP 传输的 MCP 客户端或二期终端 CLI 按 stdio 规范拉起；直接连入唯一 `daemon` 透传 JSON-RPC，退出时零残留。 | 按需启停（内存 < 8 MB） |

### 4.3 全机单例保障、松耦合生命周期与崩溃熔断状态机
1. **进程级单例锁**：
   - **macOS**：在 `~/Library/Application Support/VoiceInput/bridge/` 下以 `0700` 权限建目录，对 `bridge.lock` 执行非阻塞 `flock(LOCK_EX | LOCK_NB)`，并原子写入 `runtime.json`（权限 `0600`）。再次拉起 `daemon` 取锁失败时先探测现存实例健康状态：存活则直接退出（返回码 `0` 并输出已有实例元数据）；若探测为僵尸锁（PID 不存在或健康检查失败），回收旧锁并接管启动。
   - **Windows**：通过 `internal/platform/windows`（Go build tags 隔离）使用用户会话级命名互斥体 `Local\VoiceInputBridgeDaemonV1`（`CreateMutexW`）保证单实例，运行态写入 `%LOCALAPPDATA%\VoiceInput\bridge\runtime.json`（当前用户 ACL）。
2. **与 VoiceInput 主 App 双向松耦合（互不拖垮）**：
   - **VoiceInput 主 App 异常崩溃或退出，绝不拖垮 RPC Helper**：伴生进程不以父进程退出作为自毁条件。守护进程以事件监听（`voice.sock` EOF）+ 低频探针持续感知语音通道状态；一旦 `voice.sock` 断开，立即将内部状态切为 `voiceAvailable = false`，主动向所有已连接插件面板广播 `voice.status({ voiceAvailable: false, reason: "VOICE_UNAVAILABLE" })`（并同步更新后续 `hello.ack`），浏览器内的文字指令与正在执行的网页任务继续正常运行不受影响。当主 App 稍后重启并恢复 `voice.sock` 时，Daemon 自动重连并广播 `voice.status({ voiceAvailable: true })`。
   - **RPC Helper 异常崩溃，绝不影响 VoiceInput 听写**：主 App 仅通过非阻塞异步客户端访问 `daemon.sock`，伴生进程的任何崩溃或熔断与 `VoiceInputCore` 听写管道完全物理隔离。
   - **macOS 与 Windows 独立保活形态**：
     - **macOS**：由 `VoiceInput.app` 在用户开启「浏览器自动化」时注册独立用户级后台服务（`SMAppService.agent` / `launchd` LaunchAgent `com.voiceinput.browser-bridge`，配置 `KeepAlive: { Crashed: true, SuccessfulExit: false }` 与 `ThrottleInterval: 5`）；同时允许薄 `native-host` / `.appex` 在读取到合法运行意图时按需唤醒。
     - **Windows**：由独立脱钩进程 / 用户级后台监督器运行 `voiceinput-bridge.exe`（严禁把 `voiceinput-bridge.exe` 放进随主 App 崩溃销毁的父 Job Object）；`voiceinput-bridge.exe` 仅为**自身拉起的 Claude Code / Codex 子进程**绑定子 Job Object，确保 Stop 或自身崩溃时绝不遗留僵尸 Agent 进程。
3. **持久化生命周期状态机（`lifecycle.json`，权限 `0600`）：区分「主动停机」与「异常崩溃」+ 熔断防死循环**：
   ```json
   {
     "desiredState": "running",
     "lastExitReason": "clean_shutdown",
     "crashWindowTimestamps": [],
     "circuitBreaker": {
       "state": "closed",
       "openedAt": null,
       "reason": null
     },
     "updatedAt": 1798340000
   }
   ```
   - **场景 A · 用户主动退出服务或关闭自动化开关（严禁复活）**：
     - 用户在 VoiceInput 桌面端主动关闭「浏览器自动化」开关或点击「退出伴生服务」时，主 App 调用 `bridge.shutdown({ reason: "user_stopped" })`。
     - Daemon 完成收尾前原子写入 `desiredState: "stopped_by_user"`（或 `"disabled"`）、`lastExitReason: "user_stopped"`，注销/暂停 `launchd` 保活并以 **exit code `0`** 退出。
     - 薄 `native-host` 垫片与 Safari `.appex` 在 `daemon.sock` 不可达时先读取 `lifecycle.json`：只要 `desiredState != "running"`，**绝不尝试拉起新进程**，直接向插件返回结构化状态 `SERVICE_STOPPED_BY_USER`，让插件展示“服务已手动停止（前往 VoiceInput 开启）”提示卡。
   - **场景 B · 服务偶发异常崩溃（有界自愈）**：
     - 若 Daemon 进程因未捕获异常/OOM/信号非零退出（启动时检测到上次未记录 `clean_shutdown`/`user_stopped`），`launchd`（`KeepAlive.Crashed=true`）或薄垫片检测到 `desiredState == "running"` 且 `circuitBreaker.state == "closed"` 时执行有界自动拉起。
     - 新实例启动初始化第一步：将当前时间戳压入 `crashWindowTimestamps` 并裁剪掉 60 秒之前的记录。若 60 秒滑动窗口内崩溃次数 **< 3**，正常启动并进入 §4.5 中断任务恢复流程。
   - **场景 C · 连续崩溃熔断（60 秒内 ≥ 3 次，防死循环）**：
     - 当 `len(crashWindowTimestamps) >= 3`（60 秒内连续崩溃 ≥ 3 次）时，**立即触发熔断**：原子写入 `circuitBreaker: { state: "open", openedAt: now, reason: "crash_loop_3_in_60s" }`，停止 `launchd` 自动重启并以 **exit code `0`** 安全退出（避免 `launchd` 死循环耗尽 CPU 或狂弹系统崩溃报告）。
     - 此后薄垫片 / 主 App 读到 `circuitBreaker.state == "open"` 时拒绝自动拉起，向插件返回结构化错误 `SERVICE_CRASH_LOOP`（附 `crashCount`、`lastCrashAt`、`diagnosticsLogPath`），插件据此渲染「服务异常退出 + 手动重启 + 诊断日志」卡片。
     - 仅当用户主动点击「手动重启」（主 App 或插件经薄垫片调用 `voiceinput-bridge daemon --manual-restart`）时，清空 `crashWindowTimestamps`、复位 `circuitBreaker.state = "closed"` 并重新注册保活。

### 4.4 资源预算、日志脱敏与外部 Agent 本地历史边界
- **资源预算**：待机 RSS **≤ 25 MB**（目标 15–20 MB），待机 CPU **< 0.1%**；页面快照与截图仅驻留任务期内存缓冲，新快照到达或任务结束即刻释放旧引用，不做正文落盘缓存。
- **伴生服务严格脱敏日志（遵循 VoiceInput MVP §4.8 规范）**：
  - 滚动 JSONL 日志落盘至 `~/Library/Logs/VoiceInput/bridge-YYYY-MM-DD.jsonl`（Windows：`%LOCALAPPDATA%\VoiceInput\Logs\bridge-YYYY-MM-DD.jsonl`），单文件 ≤ 5 MB，自动保留 7 天；写盘失败静默降级至内存环形缓冲，绝不阻塞主流程。
  - **默认零业务内容落盘**：严禁记录用户语音文本、Prompt 原文、网页 DOM 正文、表单输入值、截图 Base64 或敏感 URL 参数；仅记录结构化运行元数据（时间戳、`taskId`、`sessionId`、`clientInstanceId`、`windowId`、`cmdId`、工具名、目标域名 host、耗时、错误码、命中风险规则 ID、内存 RSS 与子进程退出码）。仅当显式设置开发者调试环境变量 `VOICEINPUT_BRIDGE_DEBUG_PAYLOAD=1` 时记录截断调试负载。
- *[设计决策 · 外部 Agent CLI 本地会话存储边界]* 为支持同一面板内多轮追问续接（`--resume` / `thread/resume`），Claude Code 与 Codex 会在各自的用户本机默认存储目录（`~/.claude/`、`~/.codex/`）中保留对话会话记录（纯本地存储，不经由 VoiceInput 服务器）。当用户点击插件面板「新对话」或执行「重置会话」时，伴生服务除删除对应隔离空工作目录 `workspaces/<sessionId>/` 外，同步重置会话映射并按 CLI 能力调用清理（如 Claude Code 的 `claude rm <sessionId>`），避免陈旧网页对话无限堆积；二期可按需增加“无痕任务（`--no-session-persistence` / `--ephemeral`）”单次开关。

### 4.5 故障恢复、重试职责边界与中断任务手动交接（对齐插件 §5.3、§6.4 第 7 条）

1. **双端职责划分（插件极薄，重逻辑全收口本地服务侧）**：
   - **浏览器插件侧**：不做系统进程拉起，不自作主张重跑任何业务动作；仅在通道意外断开时执行最多 3 次指数退避重连（`1s → 2s → 4s`，用于抹平 MV3 Service Worker 休眠），失败或收到异常事件后仅展示状态提示卡与手动操作按钮（重新连接 / 继续任务 / 重新执行 / 放弃）。
   - **本地 RPC Helper / MCP 侧**：统一承担进程有界自愈与崩溃熔断、Agent 孤儿进程清理、工具级错误分类与重试决策、以及任务中断状态持久化与上报。
2. **零正文任务检查点（`active-task-journal.json`，权限 `0600`）**：
   - 任务启动与关键状态跃迁时，Daemon 原子落盘极简脱敏元数据：`{ taskId, sessionId, agentId, agentSessionId, agentPgid, agentStartTime, clientInstanceId, windowId, allowedTabIds, pendingSideEffectCmdId?, state }`（严禁写入 Prompt 原文、网页正文或截图）。任务正常结束/取消/放弃后立即删除该文件。
3. **动作级重试边界**：
   - **无副作用 / 可安全自愈错误**（如 `STALE_REF` 提示重抓 `snapshot`、纯只读 `snapshot`/`screenshot` 遇传输瞬断）：由 MCP 工具层或 Agent 规划循环决定重试，插件不介入重试策略。
   - **带副作用动作（`click` / `type` / `press_key` / `select_option`）**：断线重连后**严禁更换新 `cmdId` 静默重放**；仅允许按原 `cmdId` 查询插件侧幂等缓存（`command.query_cache`），若结果不明则转入下方中断暂停态由用户核对页面后再决定。
4. **任务中途崩溃恢复协议（`task.event({ kind: "interrupted", ... })`）**：
   - **情形 1 · Claude Code / Codex 子进程异常崩溃退出（非用户 Stop）**：Daemon 立刻清理该子进程所属进程组/子 Job Object、收起未决确认卡、保留 `sessionId` 映射、释放全局任务锁，并向目标窗口推送：
     `task.event({ kind: "interrupted", taskId, sessionId, reason: "agent_crashed", recoverable: hasValidAgentSessionId })`。
   - **情形 2 · RPC Helper 自身崩溃并经有界自愈重启**：新启动的 Daemon 读到未终结的 `active-task-journal.json` 后：
     1. 按 `agentPgid` + `agentStartTime` 核对并强制清理遗留的孤儿 Agent 进程组（防 PID 复用误杀）；
     2. 等待插件按 `1s → 2s → 4s` 完成重连与 `hello` 握手后，若存在 `pendingSideEffectCmdId` 先按原 `cmdId` 查插件缓存（绝不静默重放）；
     3. 在 `hello.ack` 附带 `interruptedTask` 并向原 `windowId` 推送 **`task.event({ kind: "interrupted", taskId, sessionId, reason: "bridge_restarted", recoverable: true, uncertainSideEffect })`**。
   - **用户手动决策三路径**：插件保留已有步骤时间线并暂停展示恢复卡片，待用户目视核对网页现状后操作：
     - **「继续任务」**（插件发 `task.resume({ taskId, sessionId })`）：Daemon 先强制抓取一次最新 `browser_snapshot`，再通过 `--resume` / `thread/resume` 唤醒外部 Agent，附带系统指令“上一步因本地服务中断已暂停，用户已核对页面状态并要求继续，请基于最新快照接着完成剩余目标，勿重复已完成操作”；
     - **「重新执行」**（插件按新 `taskId` 发 `task.start`）：开启全新任务回合重跑；
     - **「放弃」**（插件发 `task.discard({ taskId })`）：Daemon 清理 `active-task-journal.json` 与残留状态，彻底复位。

---

## 5. 整体组件架构与 `BrowserDriver` 抽象（Architecture）

```text
┌──────────────────────────────┐   ┌──────────────────────────────┐
│ Chrome Extension (MV3)       │   │ Safari Extension (.appex)    │
│ Side Panel + SW + DOM Engine │   │ Shadow Drawer + NativeHandler│
└──────────────┬───────────────┘   └──────────────┬───────────────┘
               │ Native Messaging Thin Shim       │ Native Messaging (App Group
               │ 或 127.0.0.1 WS (19210-19212)    │ Token → 127.0.0.1 / UDS)
               └──────────────────┬───────────────┘
                                  ▼
┌─────────────────────────────────────────────────────────────────────────────────────────────────┐
│  voiceinput-bridge daemon (全机唯一 RPC Helper 单例 · Go 原生二进制)                             │
│                                                                                                 │
│  ┌───────────────────────┐  ┌─────────────────────────┐  ┌──────────────────────────────────┐   │
│  │ Extension Gateway     │  │ Singleton Task Manager  │  │ Unified Browser MCP Server       │   │
│  │ · Origin/Token 鉴权    │  │ · 全局唯一 ActiveTask   │  │ · Streamable HTTP (/mcp)         │   │
│  │ · 6位码配对状态机      │  │   冲突返回 TASK_BUSY     │  │ · UDS/Pipe MCP (供 mcp-stdio 垫片)│   │
│  │ · ≤800KB 负载守门     │  │ · allowedTabIds 作用域   │  │ · 15 个高信噪比 browser_* 工具   │   │
│  │ · 15-20s ping/pong    │  │ · cmdId 幂等状态追踪     │  └────────────────┬─────────────────┘   │
│  │ · ClientRegistry      │  │ · 根 Context 取消树      │                   │                     │
│  └───────────┬───────────┘  └────────────┬────────────┘                   ▼                     │
│              │                           │  ┌──────────────────────────────────────────────┐    │
│              │                           ├─▶│ Way-A Safety Gate (方式 A 安全闸门)           │    │
│              │                           │  │ · 作用域校验 · 确定性 DOM 风险引擎             │    │
│              │                           │  │ · ≥5分钟长时挂起 · 单次 approvedRequestId     │    │
│              │                           │  └──────────────────────┬───────────────────────┘    │
│  ┌───────────▼───────────────────────────▼────┐  ┌─────────────────▼────────────────────────┐   │
│  │ BrowserDriver Interface (可插拔驱动层)      │  │ Agent Bridge Orchestrator                │   │
│  │ · v1: WebExtensionDriver (默认主驱动)       │  │ · AgentAdapter + Fail-Closed 沙箱探针     │   │
│  │ · v2 预留: SafariOfficialMCPDriver          │  │ · ClaudeCodeAdapter (stream-json+resume) │   │
│  │ · v2 预留: ChromeCDPDriver (开发者调试)      │  │ · CodexAdapter (app-server / exec 降级)   │   │
│  └────────────────────────────────────────────┘  │ · 隔离空工作目录 + 进程组/JobObject 强杀   │   │
│                                                  └──────────────────────────────────────────┘   │
│  ┌──────────────────────────────────────────────────────────────────────────────────────────┐   │
│  │ VoiceInput Host IPC Client (预留契约层 · macOS UDS / Windows Named Pipe)                  │   │
│  │ · 宿主托管心跳 / 诊断日志路径协同                                                          │   │
│  │ · 本地语音直连代理 (voice.start / stop ↔ voice.transcript partial/final/level/error)      │   │
│  └──────────────────────────────────────────────────────────────────────────────────────────┘   │
└──────────────────────────────────────────────────┬──────────────────────────────────────────────┘
                                                   │ UDS (voice.sock) / Named Pipe
                                                   ▼
                               ┌────────────────────────────────────────┐
                               │ VoiceInput.app (主开发 Agent 负责对接)  │
                               │ VoiceInputCore (SpeechAnalyzer / MLX)  │
                               └────────────────────────────────────────┘
```

### 5.1 `BrowserDriver` 可插拔抽象（面向二期演进）
所有 MCP 工具处理器与方式 A 安全闸门**只依赖 `BrowserDriver` 接口**，绝不直接耦合 WebExtension 报文细节：

```go
type BrowserDriver interface {
    ID() string // "webextension" | "safari-official-mcp" | "chrome-cdp"
    Capabilities() DriverCapabilities
    ListClients(ctx context.Context) ([]BrowserClientInfo, error)
    Execute(ctx context.Context, req DriverCommand) (DriverResult, error)
    AbortTask(ctx context.Context, clientID string, taskID string) error
}
```

- **v1 默认且唯一启用的驱动**：`WebExtensionDriver`，通过 `Extension Gateway` 与 Chrome / Safari 插件通信，操作用户真实已登录页面。
- **v2 预留开发者调试驱动**：未来在高级设置中允许开发者按会话显式切换到 `SafariOfficialMCPDriver`（桥接 macOS `/usr/bin/safaridriver --mcp`）或 `ChromeCDPDriver`，专门用于干净无痕调试或网络抓包，不影响日常已登录浏览主路径。

### 5.2 多浏览器、多窗口注册表与全局单例任务租约
- **`ClientRegistry`**：以 `clientInstanceId` 为主键跟踪每个在线浏览器连接，维护 `browserType`（`chrome`/`safari`）、`extensionVersion`、`transport`（`native_messaging`/`websocket`）及当前打开的 `windows[]`（含 `windowId`、`focused`、`lastActiveAt`）。
  - 同浏览器多窗口共用同一 MV3 Service Worker 与 **1 条** Daemon 连接，按 `windowId` 精准路由事件；
  - 跨浏览器（Chrome + Safari）各自经薄垫片汇聚到这**唯一 1 个 Daemon**。
- **全局单例任务租约（`ActiveTaskLease`）**：
  - 同一时刻全机最多存在 1 个活跃任务：`{ taskId, sessionId, origin: "sidepanel" | "external_mcp", externalClientName?, clientInstanceId, browserType, windowId, agentId, allowedTabIds, startedAt, cancelFunc }`。
  - **受控双入口归属（v1）**：`ActiveTaskLease` 可由两类经授权的入口创建——（1）浏览器插件侧边面板发送 `task.start`；（2）已鉴权的外部标准 MCP 客户端（如 Manus、Workbuddy、豆包、Claude Desktop 等）调用 `browser_session_start` 并经插件侧完成外部会话登记（`task.external_request` → `task.external_accept`）或显式授权后创建。所有下发给插件的 `command.exec` 均必须携带该已登记的活跃 `taskId`；未先建会话的无主工具调用一律返回 `UNSOLICITED_TASK_REJECTED`。
  - **并发冲突返回 `TASK_BUSY`**：当已有任务在窗口 A 运行时，若窗口 B 发起新的 `task.start`，Daemon 立即返回结构化错误 `TASK_BUSY`（附当前占用任务的 `taskId`、`browserType`、`windowId` 与简要摘要）；新连入的浏览器窗口在 `hello.ack` 的 `activeTask` 字段中也会立刻获知全局忙碌状态，实时渲染“另一个窗口正在执行任务（可切换查看或一键停止）”状态条。

---

## 6. 统一 Browser MCP 工具面设计（Unified Browser MCP Server）

### 6.1 MCP 传输与协议架构
守护进程内置统一 Browser MCP Server，对外提供两种标准化接入形态：
1. **Streamable HTTP 端点（`/mcp`）**：`http://127.0.0.1:<port>/mcp`，支持两类鉴权凭证：
   - **Agent Bridge 内部任务态**：携带本次任务专属临时 `Authorization: Bearer <taskMcpToken>` 与 `X-VoiceInput-Task-Id: <taskId>`（任务结束或点击 Stop 立刻吊销）；
   - **外部通用 HTTP MCP 客户端态**（如支持远程/本地 HTTP MCP 的 Manus / Workbuddy / 豆包等）：携带本机轮换式 `Authorization: Bearer <externalMcpToken>`（可在 VoiceInput 设置页一键复制或重置）；支持 SSE 保持长时挂起心跳。
2. **Stdio 转发子命令（`voiceinput-bridge mcp-stdio`，通用桌面 AI 客户端一等接入形态）**：绝大多数桌面 AI 应用（Manus Desktop、Workbuddy、豆包、Claude Desktop、Cursor 等）均原生支持配置本地 `stdio` MCP Server。用户只需在客户端 MCP 设置中填入单一命令即可接入，无需安装任何 Node/Python 运行时或程序员 CLI：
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
   垫片通过 `0600` 权限的 `daemon.sock` / Named Pipe 透传至唯一 `daemon`（遵守 `lifecycle.json`：不复活用户主动停机的服务、熔断态清晰上报），客户端断开时零残留自动释放租约。

### 6.2 v1 精简工具清单（2 个外部会话工具 + 15 个高信噪比页面工具）

| 分类 | MCP 工具名 | 核心参数 | 映射插件原子动作 | 默认风险级 |
|---|---|---|---|---|
| 外部会话控制（供 Manus 等外部 MCP 客户端） | `browser_session_start` | `goal`, `client_name?`, `browser?: "chrome" \| "safari"`, `url?` | 向插件发起 `task.external_request` 并获取全局 `ActiveTaskLease` 与方式 A 作用域 | 受外部授权与全局单例锁约束 |
| 外部会话控制（供 Manus 等外部 MCP 客户端） | `browser_session_end` | `summary?` | 释放全局 `ActiveTaskLease` 并通知插件会话结束 | 只读/收尾（自动） |
| 会话感知 | `browser_status` | 无 | Daemon 本地状态（当前作用域标签页与活跃页信息） | 只读（自动） |
| 标签页（受作用域限制） | `browser_tabs` | `action: "list" \| "open" \| "switch" \| "close"`, `url?`, `tab_id?` | `open_tab` / `switch_tab` / `close_tab` | 低风险（`close` 仅限 Agent 自建页） |
| 导航 | `browser_navigate` | `url`, `tab_id?`, `wait_until?: "domcontentloaded" \| "load"` | `navigate` | 低风险（受站点黑白名单校验） |
| 导航 | `browser_go_back` | `tab_id?` | `go_back` | 低风险（自动） |
| 页面感知 | `browser_snapshot` | `tab_id?`, `mode?: "interactive" \| "readable"`, `max_elements?: 150` | `snapshot` | 只读（自动） |
| 页面感知 | `browser_screenshot` | `tab_id?`, `annotate_refs?: bool`, `quality?: "standard" \| "high"` | `screenshot` | 只读（自动） |
| 文本提取 | `browser_extract_text` | `tab_id?`, `selector?`, `max_chars?: 8000` | `extract_text` | 只读（自动） |
| 页面交互 | `browser_click` | `snapshot_id`, `ref`, `intent`, `tab_id?` | `click` | **动态分级**（普通浏览自动 / 写操作确认） |
| 页面交互 | `browser_type` | `snapshot_id`, `ref`, `text`, `clear?: bool`, `submit?: bool`, `intent`, `tab_id?` | `type` | **动态分级**（搜索框自动 / 密码或 `submit=true` 敏感表单确认） |
| 页面交互 | `browser_select_option` | `snapshot_id`, `ref`, `value`, `intent`, `tab_id?` | `select_option` | 低风险（自动） |
| 页面交互 | `browser_press_key` | `key`, `intent`, `tab_id?` | `press_key` | **动态分级**（`Escape`/`PageDown` 自动；表单或聊天输入框内 `Enter` 走风险复核） |
| 页面交互 | `browser_scroll` | `direction?: "up"\|"down"\|"left"\|"right"`, `amount?: "half"\|"page"`, `snapshot_id?`, `ref?`, `tab_id?` | `scroll` | 低风险（自动） |
| 页面交互 | `browser_hover` | `snapshot_id`, `ref`, `tab_id?` | `hover` | 低风险（自动） |
| 同步等待 | `browser_wait_for` | `text?`, `idle_ms?`, `timeout_ms?: 10000`, `tab_id?` | `wait_for` | 只读（自动） |
| 人工协作 | `browser_request_takeover` | `reason`, `tab_id?` | 触发 `takeover.request` | 长时挂起等待人工接管完成 |

**v1 明确禁用的高危工具（硬性黑名单）**：不提供 `browser_eval_js`、`browser_get_cookies`、`browser_read_storage`、`browser_download_file`、`browser_upload_local_file`（涉及文件上传一律通过 `browser_request_takeover` 交由用户亲自选择文件）。

### 6.3 高信噪比 DOM / 元素引用协议与防错位设计
1. **带快照版本的短整型引用（`snapshot_id` + `ref`）**：
   - 每次 `browser_snapshot` 分配单调递增的 `snapshot_id`（如 `snap_17`）与当前可见及近视口可交互节点的短整数编号 `ref`（如 `12`、`24`、`31`）。
   - 插件回传负载严格控制在 **≤ 800 KB**（常规快照 ≤ 40 KB），分为两部分：
     - **给 LLM 的紧凑文本视图**（单次上限约 **3,500 tokens / 12 KB**，超出按视口优先级截断并提示滚动）：
       ```text
       [Page] url=https://www.douyin.com/user/... title="MrBeast - 抖音" scroll=18%
       [Signals] loginWall=false captcha=false
       [Elements]
       [12] textbox "搜索你感兴趣的内容" (value="MrBeast")
       [13] button "搜索"
       [24] tab "作品 142" (selected=true)
       [31] link "100人挑战荒岛生存 播放 2.3亿 赞 840万" (card)
       [32] link "我买下了一座游乐园 播放 1.1亿 赞 410万" (card)
       ```
     - **仅留存在 Daemon 内存的风险判定元数据表（`refMeta[snapshot_id][ref]`，不发给 LLM）**：包含 `tag`、`role`、`inputType`、`ariaLabel`、`text`、`inForm`、`formAction`、`isSubmit`、`isPassword`、`isFileInput`、`inChatComposer`，专供方式 A 安全闸门做确定性校验（见 §10.2）。
2. **`STALE_REF` 快速自愈**：`browser_click` / `browser_type` / `browser_select_option` / `browser_hover` 必须携带 `snapshot_id`；页面导航或 SPA 重渲染导致元素失效时，直接返回 `STALE_REF` 引导 Agent 重新调用 `browser_snapshot`，严禁盲点。

### 6.4 截屏策略与 Chrome Native Messaging 1 MB 体积守门
- **文本快照优先、视觉截图按需调用**：常规导航/搜索/点击走 `browser_snapshot`；遇到视频封面播放量卡片、图表或视觉歧义时再调用 `browser_screenshot`。
- **800 KB 硬上限保障（对齐插件 §6.4.1）**：
  - 插件 `captureVisibleTab` 在回传前优先按长边 ≤ 1280 px、JPEG quality=75 压缩，确保单条 Base64 JSON 信封稳定控制在 **≤ 300 KB**（远低于 800 KB 安全线与 Chrome Native Messaging 1 MB 硬限）。
  - 当 `quality: "high"` 或超高 DPI 屏幕压缩后仍超过 750 KB 时，Wire Protocol 支持标准分片重组（`chunkIndex` / `chunkTotal` / `chunkGroupId`），由 Daemon 重组并二次校验后再以 MCP `ImageContent` 返回给外部 Agent。

### 6.5 全量错误码透传、显式超时与非幂等防重放
每条下发给插件的 `command.exec` 均必带全局唯一 `cmdId`（UUIDv7）与显式 `timeoutMs`（普通交互与导航默认 `15000`，`wait_for` 最高 `30000`）。MCP 工具层完整识别插件 §6.4.4 定义的所有错误码并向 Agent 给出明确动作指引：

| 错误码 | 含义 | Daemon 重试与透传策略 |
|---|---|---|
| `STALE_REF` / `ELEMENT_NOT_VISIBLE` | 元素已失效或不在可交互区 | 不重试；提示 Agent 重新 `browser_snapshot` 或滚动 |
| `DOMAIN_BLOCKED` | 命中用户站点黑名单/未在白名单/系统受限域 | **硬拒绝**；明确告知 Agent 该站点已被用户策略屏蔽，勿盲目重试 |
| `TAB_OUT_OF_SCOPE` | 尝试读取或操作作用域外标签页 | **硬拒绝**；提示仅可操作当前作用域标签页或用 `browser_tabs(open)` 新开 |
| `APPROVAL_REQUIRED` | 插件末梢 DOM 复核识别到未授权高风险操作 | **不直接报错退出**；Daemon 立即转入 `approval.request` 长时挂起确认流程，用户批准后再以单次 `approvedRequestId` 重试 |
| `TAKEOVER_REQUIRED` | 插件检测到登录拦截或验证码弹窗 | **不直接报错退出**；Daemon 立即转入 `takeover.request` 长时挂起人工接管流程 |
| `RATE_LIMITED` | 触发插件侧 250ms 节流或异常高频熔断 | 告知 Agent 操作过于频繁已受限，等待用户确认或降低频率 |
| `APPROVAL_REJECTED` | 用户在确认卡片点击「跳过并取消」 | 不重试；明确告知 Agent“用户拒绝了此操作，请尊重决定、停止重试同一高风险点击” |
| `STOPPED` / `TASK_CANCELLED` | 用户点击一键 Stop | 立即中止工具与回合 |
| `UNSOLICITED_TASK_REJECTED` | 任务归属异常或已过期 | 立即终止异常调用并同步状态 |
| `EXTENSION_DISCONNECTED` / `TRANSPORT_TIMEOUT` | MV3 Service Worker 休眠或瞬断 | **仅纯只读动作**（`snapshot`/`screenshot`/`extract_text`/`tabs.list`）等待重连后自动重试 1 次（退避 500 ms）；**对 `click`/`type`/`press_key`/`select_option` 等带副作用动作严禁换新 `cmdId` 自动重放**——重连后仅按**原 `cmdId`** 查询插件侧幂等缓存，若插件无缓存结果则直接返回 `UNCERTAIN_SIDE_EFFECT` 并暂停/提示重新 `snapshot` 核实页面状态 |

### 6.6 外部通用 MCP 客户端直连生命周期与四重租约释放（v1 一等能力）
面向非程序员用户（Manus Desktop、Workbuddy、豆包、Claude Desktop、Cursor 等任意标准 MCP 客户端），外部客户端通过标准 MCP 协议创建并控制**浏览器自动化会话**遵循以下闭环：
1. **显式建会话与插件可见授权**：
   - 外部客户端必须先调用 `browser_session_start(goal, client_name?, browser?, url?)`（未建会话直接调用其他 `browser_*` 动作一律返回 `UNSOLICITED_TASK_REJECTED`，引导模型先调用 `browser_session_start`）；
   - 若已有任务运行，立即返回 `TASK_BUSY`；
   - Daemon 向目标在线浏览器插件发送 `task.external_request({ taskId, clientName, goal, url })`：默认由插件面板/角标展示一次清晰授权卡（“`<clientName>` 请求控制当前标签页：`<goal>` —— 允许本次会话 / 拒绝”），用户允许后插件登记 `taskId`、初始化方式 A `allowedTabIds` 并回传 `task.external_accept({ taskId, allowedTabIds })`；若用户已在设置中显式将该本机客户端加入“受信任外部客户端”白名单，插件可自动登记该低风险会话（但所有高风险动作确认卡、登录/验证码人工接管与一键 Stop **绝不豁免**）。
   - *跨分支协同注记*：需向并行分支 `feat/browser-extension` 同步追加极简的 `task.external_request` / `task.external_accept` / `task.external_reject` 协议握手；在插件端完成该握手前，`BrowserBridge` 的 `tools/mock-extension` 与显式开发验证开关 `--allow-external-mcp` 可先行与 Manus Desktop 完成完整真机验证。
2. **全程复用方式 A 安全闸门与浏览器可见态**：外部客户端的每一步工具调用均在插件侧边面板实时可见（高亮蓝框、步骤时间线、高风险确认卡、登录接管卡），体验与面板内发起完全一致。
3. **四重租约自动释放保障（防外部客户端异常挂死占用全局单例）**：
   - **显式结束**：客户端调用 `browser_session_end`；
   - **断连自动释放**：`mcp-stdio` 子进程退出或 Streamable HTTP 会话断开，Daemon 立即取消任务并释放锁；
   - **空闲超时释放**：默认 **3 分钟**无任何工具调用（高风险确认/人工接管长时挂起期间暂停空闲计时）自动回收租约并通知插件；
   - **一键 Stop 吊销**：用户在插件面板或 VoiceInput 托盘点击 Stop，≤ 500 ms 立即中止外部会话并拒绝该客户端后续工具调用（返回 `STOPPED`）。

---

## 7. 插件 ↔ 本地服务双向通信与安全配对协议（Extension Transport & Pairing）

### 7.1 运行态发现与端口池（与插件 §5.4、§6.4 严格对齐）
守护进程启动后绑定两条本地通道：
1. **本机控制 Socket（给主 App、Chrome `native-host` 垫片、`mcp-stdio` 垫片）**：
   - macOS：`~/Library/Application Support/VoiceInput/bridge/daemon.sock`（目录 `0700`、Socket `0600`）；同步向 App Group 容器（`~/Library/Group Containers/<TEAM_ID>.com.voiceinput.shared/bridge/safari-runtime.json`）写入供沙盒 Safari `.appex` 使用的 `wsPort` 与每次启动轮换的 256-bit `safariToken`。
   - Windows：`\\.\pipe\voiceinput-bridge-v1`（当前登录用户 SID ACL）。
2. **本机 Loopback HTTP/WS 监听（给 Chrome WS 兜底、Safari `.appex` Loopback 转发与 Streamable HTTP MCP）**：
   - 严格仅绑定 **`127.0.0.1`**（绝不监听 `0.0.0.0`）。
   - 默认按顺序自动尝试固定 3 端口池：**`19210 → 19211 → 19212`**（支持高级设置自定义端口覆盖）；将实际绑定端口、PID、协议版本及本机随机 `controlToken` 原子写入 `runtime.json`（`0600`）。

### 7.2 Chrome 与 Safari 双端接入与防伪造校验

| 浏览器 | 一等主通道 | 兜底通道 | 安全校验机制 |
|---|---|---|---|
| **Safari (macOS)** | `VoiceInput.app/Contents/PlugIns/VoiceInputSafariExtension.appex` 内置极薄 Swift `SafariWebExtensionHandler`（`browser.runtime.sendNativeMessage`）→ 读取 App Group `safari-runtime.json` → 经 `127.0.0.1`（具备 `com.apple.security.network.client` entitlement）汇聚至唯一 Daemon | 无（Safari 沙盒内 Native Messaging 为唯一最稳通道，天然规避 HTTPS → `ws://127.0.0.1` 混合内容限制） | 同 Team ID 代码签名 + App Group 沙盒隔离 + 每次启动轮换的 256-bit `safariToken` |
| **Chrome (macOS / Windows)** | 注册 Chrome Native Messaging Host（`com.voiceinput.browser_bridge` 指向 `voiceinput-bridge native-host` 薄垫片），Manifest `allowed_origins` 严格限定本插件 ID；垫片通过 UDS/Named Pipe 汇聚至唯一 Daemon | 未装 Native Host 或本地加载未打包开发版时，插件自动顺序探测 `127.0.0.1:19210–19212` 建立 WebSocket `/ext/v1` 连接 | **Native Host**：OS 级 Extension ID 校验 + 用户文件权限。<br>**WebSocket 兜底**：严格校验 `Host: 127.0.0.1:<port>`（防 DNS Rebinding）与 `Origin: chrome-extension://<id>`（**任何 `http://`、`https://` 网页来源直接返回 `403`**）+ **首次 6 位随机配对码**（120 s 有效、输错 5 次冷却 60 s）双向确认后签发持久化 `deviceToken` 存入 `0600` `paired-clients.json` |

### 7.3 Wire Protocol v1 信封、握手同步与心跳（与插件 §6.3、§6.4 逐项对齐）
所有双向报文统一采用 UTF-8 JSON 信封，单条严格 **≤ 800 KB**：

```json
{
  "protocolVersion": "1.0",
  "msgId": "msg_01J...",
  "timestamp": 1798340000123,
  "type": "hello.ack",
  "payload": {
    "protocolVersion": "1.0",
    "availableAgents": [
      { "id": "claude-code", "status": "ready", "version": "2.1.352" },
      { "id": "codex", "status": "ready", "version": "0.180.0" }
    ],
    "voiceAvailable": true,
    "activeTask": null
  }
}
```

完整消息类型集：
- **握手、配对、心跳与服务状态**：`hello`、`hello.ack`（必含 `availableAgents`、`voiceAvailable`、`activeTask`、`interruptedTask?`）、`pair.challenge`、`pair.confirm`、`ping` / `pong`（每 **15–20 秒** 保活，适配 Chrome/Safari MV3 Service Worker 休眠唤醒与状态对账）、`service.status`（薄垫片在熔断或用户主动停机时上报 `SERVICE_CRASH_LOOP` / `SERVICE_STOPPED_BY_USER`）
- **任务生命周期、外部 MCP 授权、分层进度与中断恢复**：`task.start`、`task.external_request` / `task.external_accept` / `task.external_reject`（外部通用 MCP 客户端建会话握手）、`task.cancel`、`task.resume`、`task.discard`、`task.scope_update`、`task.event`（含 `step_update`、`mcp_call`、`assistant_message`、`done`、`cancelled`、`interrupted`（含 `reason`、`recoverable`、`uncertainSideEffect?`）、`error`、`TASK_BUSY`）
- **原子指令与结果**：`command.exec`（必含 `cmdId`、`taskId`、`tabId`、`action`、`params`、`timeoutMs`、`approvedRequestId?`）、`command.result`、`command.abort`、`command.query_cache`（断线重连后按原 `cmdId` 查询插件侧幂等结果缓存）
- **方式 A 确认与人工接管**：`approval.request`、`approval.respond`（`approve`/`reject`/`takeover`）、`approval.expired`、`takeover.request`、`takeover.resume`
- **VoiceInput 本地语音代理**：`voice.start`、`voice.stop`、`voice.cancel`、`voice.transcript`（`partial` | `final` | `level` | `error`）、`voice.status`（主 App 上下线时主动推送 `voiceAvailable: true | false`）

### 7.4 MV3 断线重连与防重放状态对账
1. 插件重连并在 `hello` 中上报本地活跃 `taskId` 后，Daemon 与插件执行状态对账。
2. 对断线前未决的 `approval.request`（旧 `requestId`）：Daemon 一律作废旧 `requestId`（避免误批过期状态），并将任务转入明确暂停/重新确认态。
3. 对断线前状态不明的写操作 `cmdId`：Daemon 先发 `command.query_cache(cmdId)` 查询插件侧 `storage.session` 缓存；若已缓存 `command.result` 直接消费，若无缓存记录则**严禁换新 `cmdId` 重发**，返回 `UNCERTAIN_SIDE_EFFECT` 交由 Agent 先重新 `snapshot` 或暂停由用户确认。

---

## 8. Agent Bridge 调度架构（Claude Code & Codex Orchestration）

### 8.1 统一 `AgentAdapter` 接口与 Fail-Closed 沙箱探针

```go
type AgentAdapter interface {
    ID() string // "claude-code" | "codex"
    Detect(ctx context.Context) AgentHealth // 路径、版本、登录态、沙箱能力校验
    RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error)
    Interrupt(ctx context.Context, turnID string) error
    ResetSession(ctx context.Context, sessionID string) error
}
```

- **GUI 子进程 `PATH` 自动补全**：探测本机 CLI 时主动补充常见安装路径（macOS：`/opt/homebrew/bin`、`/usr/local/bin`、`~/.local/bin`、`~/.claude/local`、`~/.npm-global/bin`；Windows：`%APPDATA%\npm`、`%LOCALAPPDATA%\Programs`），同时支持高级设置手动指定 CLI 路径。
- **硬性安全原则（Fail-Closed）**：`Detect()` 除检查 CLI 存在与登录态外，**必须通过 `--help` / `features list` 能力探针验证该版本是否支持禁用本地 Shell 与隔离用户配置**。若用户本机 CLI 版本过旧无法满足严格浏览器沙箱红线，必须将其状态标记为 `sandbox_unsupported`（在面板提示升级 CLI），**严禁静默降级为开放本机 Shell 权限**。

### 8.2 严格浏览器沙箱与隔离任务工作目录
每个新面板对话（`sessionId`）分配独立空目录：
- macOS：`~/Library/Application Support/VoiceInput/bridge/workspaces/<sessionId>/`
- Windows：`%LOCALAPPDATA%\VoiceInput\bridge\workspaces\<sessionId>\`

目录内零源码、零 `.git`、零 `CLAUDE.md`/`AGENTS.md`，仅存放当次只读临时 `mcp.json`（权限 `0600`），会话重置或超过 7 天自动清理。注入精简系统提示词附录：
- 仅通过 `browser_*` 工具操作授权标签页，优先 `browser_snapshot`，视觉排版歧义时再 `browser_screenshot`；
- 收到 `APPROVAL_REJECTED` / `DOMAIN_BLOCKED` / `TAB_OUT_OF_SCOPE` 时必须尊重边界，严禁换方式强行重试；
- 遇到登录、二维码、验证码或文件上传时调用 `browser_request_takeover` 请用户协助；
- 用简洁中文汇报阶段进展与最终结论。

### 8.3 Claude Code Adapter（最低基线：支持 `--tools ""`、`--strict-mcp-config`、`--safe-mode`，本机实测 `2.1.352`）
```bash
claude -p \
  --output-format stream-json \
  --verbose \
  --include-partial-messages \
  --strict-mcp-config \
  --mcp-config /path/to/workspaces/<sessionId>/mcp.json \
  --tools "" \
  --safe-mode \
  --no-chrome \
  --permission-mode dontAsk \
  --permission-prompts none \
  --allowedTools "mcp__voiceinput_browser__*" \
  --append-system-prompt "<browser_task_instructions>" \
  [--resume <claudeSessionId>]
```
- **安全与鉴权验证要点**：
  1. `--tools ""` 彻底移除全部内置本地工具（`Bash`、`Read`、`Edit`、`Write`、`WebFetch` 等），配合 `--strict-mcp-config` 保证 Agent 只能调用我们的 `voiceinput_browser` MCP 工具。
  2. **刻意不使用 `--bare`**：保留 OAuth / macOS 钥匙串登录态让订阅制用户零配置可用，同时用 `--safe-mode` 屏蔽用户 `CLAUDE.md`、自定义 Hooks、Skills 与第三方插件，用 `--no-chrome` 屏蔽内置 Claude-in-Chrome 防冲突。
  3. 首轮从 `stream-json` 初始化帧提取 `session_id` 建立 `sessionId -> claudeSessionId` 映射，后续多轮追问自动附带 `--resume`。

### 8.4 Codex Adapter（最低基线：支持禁用内置 `shell_tool`/`unified_exec` 与 `--ignore-user-config`，本机实测 `0.180.0`）
> *[安全关键修复]* 单纯设置 Codex `--sandbox read-only` 只能阻止写入，**不能阻止只读 Shell 命令读取本机敏感文件（如 `~/.ssh`）**。因此无论是主通道还是降级通道，Codex Adapter 必须**显式禁用内置 Shell/命令执行与内置浏览器/键鼠控制工具**，确保与 Claude Code 达到同等强度的严格浏览器沙箱：

1. **主通道：`codex app-server` JSON-RPC**
   - 启动 `codex app-server` 时显式传入：
     `--disable shell_tool --disable unified_exec --disable browser_use --disable computer_use --disable apps`
     并配合隔离工作目录与临时 `mcp_servers.voiceinput_browser` 注入；
   - JSON-RPC 驱动 `thread/start` / `thread/resume` / `turn/start` / `turn/interrupt`；同时在 `app-server` 审批回调中设置**纵深兜底拦截**：任何非 `voiceinput_browser` MCP 工具的本地命令执行或补丁申请（`execCommandApproval` / `applyPatchApproval`）一律由 Bridge 自动拒绝。
2. **同等隔离的降级通道：`codex exec --json` + `codex exec resume`**
   - 当探测到实验性 `app-server` 协议不兼容时，仅在确认 `codex exec` 同样支持上述 `--disable` 沙箱参数的前提下自动降级：
     ```bash
     codex exec --json \
       --sandbox read-only \
       --disable shell_tool \
       --disable unified_exec \
       --disable browser_use \
       --disable computer_use \
       --disable apps \
       --skip-git-repo-check \
       --ignore-user-config \
       --ignore-rules \
       --no-read-memories \
       --no-subagents \
       -C /path/to/workspaces/<sessionId> \
       -c 'mcp_servers.voiceinput_browser.url="http://127.0.0.1:<port>/mcp"' \
       -c 'mcp_servers.voiceinput_browser.bearer_token_env_var="VOICEINPUT_MCP_TOKEN"' \
       "<prompt>"
     ```
   - 后续多轮追问通过 `codex exec resume <threadId> --json ...` 续接；若本机 Codex 版本不支持禁用 `shell_tool`/`unified_exec`（安全自检失败），执行 Fail-Closed 报错提示升级。

### 8.5 分层流式事件归并（对齐插件 §6.4.6）
Agent Bridge 将异构事件流严格分离为两类 `task.event` 字段推送给侧边面板：
- **`step_update`（面向普通用户的简洁中文时间线）**：如“正在打开抖音… → 正在读取页面内容… → 正在搜索 MrBeast… → 正在打开播放量最高的视频”，自动合并相邻冗余微状态。
- **`mcp_call`（可折叠的开发者调用明细）**：结构化输出 `{ toolName, redactedArgs, durationMs, status, errorCode? }`，方便排错同时不干扰普通用户阅读。
- **`assistant_message` / `done` / `cancelled` / `error`**：推送阶段解释、最终结果总结及任务终态。

---

## 9. 与 VoiceInput 主 App 的预留对接契约（Reserved Host & Voice IPC）

> *[协同说明]* VoiceInput 主 App 当前仍在开发中，本节定义**稳定、版本化的跨进程接口契约**，供主开发 Agent 在实现 `VoiceInput.app` 时按需接入；主 App 就绪前，`voiceinput-bridge` 内置可切换的 `MockVoiceClient`，保证伴生服务与浏览器插件可独立完成全链路开发与测试。

### 9.1 契约一：进程托管接口（Host Lifecycle Contract）
VoiceInput 主 App 启用/拉起伴生服务的标准命令行（或写入 `SMAppService` LaunchAgent plist 参数；**不传入父进程死亡自毁钩子，保证主 App 崩溃不拖垮伴生服务**）：

```bash
voiceinput-bridge daemon \
  --control-sock "~/Library/Application Support/VoiceInput/bridge/daemon.sock" \
  --voice-sock "~/Library/Application Support/VoiceInput/ipc/voice.sock" \
  --voice-token-file "~/Library/Application Support/VoiceInput/ipc/voice.token" \
  --log-dir "~/Library/Logs/VoiceInput" \
  --app-group-dir "~/Library/Group Containers/<TEAM_ID>.com.voiceinput.shared/bridge"
```

- **就绪握手**：`daemon` 获取单例锁并完成监听后，向 `stdout` 输出单行 JSON：
  `{"event":"ready","pid":12345,"wsPort":19210,"controlSock":"...","protocolVersion":"1.0"}`
- **主 App 可调用的托管控制 RPC（经 `daemon.sock` NDJSON JSON-RPC 2.0）**：
  - `bridge.health` → 返回运行态（在线浏览器、全局 `activeTask`、内存 RSS、可用 Agent 列表、`circuitBreaker` 状态）。
  - `bridge.get_pairing_code` → 获取当前待确认的 6 位 Chrome 配对码（供托盘/设置页展示）。
  - `bridge.get_mcp_config` → 返回供 Manus / Workbuddy / 豆包 / Claude Desktop / Cursor 一键复制的标准 `stdio` 与 Streamable HTTP MCP 客户端配置片段（含可轮换 `externalMcpToken`）。
  - `bridge.reset_pairings` → 清空所有已配对设备 Token。
  - `bridge.stop_active_task` → 从 VoiceInput 托盘或全局快捷入口一键中止当前浏览器任务。
  - `bridge.shutdown({ reason: "user_stopped" | "disabled" | "app_update" })` → 落盘对应 `lifecycle.json` 停机意图、注销保活并优雅退出（用户主动停机时禁止后台复活）。
  - `voiceinput-bridge daemon --manual-restart` → 主 App 或插件面板点击「手动重启」时重置崩溃熔断器并重新拉起服务。

### 9.2 契约二：VoiceInput 本地语音直连接口（Voice Direct-Connect IPC v1）
为让浏览器侧边面板的语音按钮直接复用 `VoiceInputCore`（100% 本地 `SpeechAnalyzer` / `mlx-swift` + 自适应降噪/VAD + 三档润色），同时**完全绕开 macOS 27.3「系统与应用保护覆盖」粘贴权限限制**，主 App 预留轻量本地监听通道：
- **macOS**：Unix Domain Socket `~/Library/Application Support/VoiceInput/ipc/voice.sock`（目录 `0700`、Socket `0600`）
- **Windows**：Named Pipe `\\.\pipe\voiceinput-voice-v1`（当前登录用户 ACL）
- **授权与可见性原则（*[设计决策]*）**：
  - `voiceinput-bridge` 是同属第一方 `VoiceInput.app` 安装包内的伴生组件；主 App 启动 `voice.sock` 时原子写入 `0600` 权限的每次启动轮换令牌文件 `voice.token`（Daemon 重连时热读，适配主 App 独立重启），并配合 `SO_PEERCRED`/`LOCAL_PEERPID` + 同代码签名校验，**无需额外复杂的第三方插件授权配置**；用户在浏览器面板主动点击麦克风按钮即视为明确的用户触发意图。
  - 听写进行中，VoiceInput 主 App 依然同步驱动菜单栏三道声波动态图标（并可在灵动岛以非抢焦方式标注「浏览器面板聆听中」），确保麦克风采集始终对用户透明可见。

主 App 侧将 JSON-RPC 直接映射至 `VoiceInputCore` 已有的纯值类型 `CoreCommand` / `CoreEvent`：

| 方向 | 方法 / 通知 | 核心字段 | 映射至 `VoiceInputCore` |
|---|---|---|---|
| Bridge → VoiceInput | `voice.health` | 无 → `{ ready, activeEngine, modelReady, busy }` | 读取 `SessionCoordinator` 状态 |
| Bridge → VoiceInput | `voice.start_dictation` | `{ requestId, source: "browser_sidepanel", polishMode?: "light"\|"formal"\|"raw", languageHint?: "zh-CN" }` | `CoreCommand.startDictation(context)`（**结果经 IPC 回调返回，不触发 `⌘V` 粘贴、不触碰剪贴板**） |
| Bridge → VoiceInput | `voice.stop_dictation` | `{ requestId }` | `CoreCommand.stopDictation` |
| Bridge → VoiceInput | `voice.cancel_dictation` | `{ requestId }` | `CoreCommand.cancelDictation` |
| VoiceInput → Bridge | `voice.level`（通知） | `{ requestId, rmsDb, normalizedLevel }`（~15 fps） | 转发插件 `voice.transcript(kind: "level")` |
| VoiceInput → Bridge | `voice.partial`（通知） | `{ requestId, text }` | 转发插件 `voice.transcript(kind: "partial")` |
| VoiceInput → Bridge | `voice.polishing`（通知） | `{ requestId, rawText, mode }` | 转发插件 `voice.transcript(kind: "polishing")` |
| VoiceInput → Bridge | `voice.result`（通知） | `{ requestId, finalText, rawText, durationMs }` | 转发插件 `voice.transcript(kind: "final")`（插件上屏后走 2 秒可取消倒计时自动发送或手动编辑） |
| VoiceInput → Bridge | `voice.interrupted`（通知） | `{ requestId, reason: "call"\|"sleep"\|"device_lost"\|"no_speech", recoverableRecordId? }` | 转发插件 `voice.transcript(kind: "error", code: "VOICE_INTERRUPTED")` |
| VoiceInput → Bridge | `voice.error`（通知） | `{ requestId, code, message }` | 转发插件 `voice.transcript(kind: "error")` |

- **不可用平滑降级与动态恢复（对齐插件 §6.4.6–7）**：若 `voice.sock` 未监听、连接失败或运行中主 App 意外崩溃断开，`hello.ack` 返回 `voiceAvailable: false` 且 Daemon 实时推送 `voice.status({ voiceAvailable: false, reason: "VOICE_UNAVAILABLE" })`，收到 `voice.start` 返回 `voice.transcript(kind: "error", code: "VOICE_UNAVAILABLE")`，浏览器文字自动化任务继续不受影响，绝不将音频上传至云端；主 App 稍后重启恢复 `voice.sock` 时自动推送 `voice.status({ voiceAvailable: true })`。若主 App 正在其他应用全局听写（`busy: true`），返回 `VOICE_BUSY` 避免抢麦。

### 9.3 契约三：诊断包日志协同
主 App 现有的「一键导出脱敏诊断包（`.zip`）」（MVP §4.8）仅需在打包清单中追加可选 glob `~/Library/Logs/VoiceInput/bridge-*.jsonl`（不存在时忽略），即可自动归集伴生服务的脱敏运行日志。

---

## 10. 方式 A 安全闸门与确定性一键 Stop（Safety Gate & Cancellation）

### 10.1 纵深防御：三道硬性边界
方式 A 安全策略在 **本地服务层（MCP / Safety Gate）** 与 **插件层（Policy / DOM Executor）** 形成双重校验，任意一层拒绝即阻断：

1. **标签页隔离（Tab Scope Enforcement）**：
   - 会话开始时以插件 `task.start` 上报的 `allowedTabIds` 初始化 `TaskScope`。
   - 仅当 Agent 调用 `browser_tabs(action="open")` 成功创建新标签页，或用户在面板显式点击「将当前页加入作用域」（`task.scope_update`）时追加 `tabId`。
   - 所有工具在进入 `BrowserDriver` 前由 Safety Gate 强制校验 `tabId ∈ allowedTabIds`，越界直接返回 `TAB_OUT_OF_SCOPE`；`browser_tabs(action="close")` 额外限制**仅允许关闭 Agent 自己新开的标签页**，防止误关用户原有网页。
2. **协议与站点边界**：Daemon 侧禁止 `file://`、`chrome://`、`safari-web-extension://`、`about:`、`javascript:` 等非 `http(s)://` 协议的 `browser_navigate` 请求；域名级黑名单/严格白名单由插件最终守门并向 MCP 透传 `DOMAIN_BLOCKED`。
3. **单次确认令牌（One-Shot `approvedRequestId`）**：高风险动作经用户点击「确认执行」后，Daemon 将该 `requestId` 严格绑定至本次 `(taskId, cmdId/ref, domain, action)` 并随重新下发的 `command.exec` 传给插件，执行一次即刻作废，不可复用，也不按站点永久放行。

### 10.2 双层风险分级判定矩阵
Daemon 结合 **`refMeta` 确定性规则（Layer 1）** 与 **Agent 自报 `intent` 审计（Layer 2）** 取严判定，并完整承接插件末梢复核上报的 `APPROVAL_REQUIRED` / `TAKEOVER_REQUIRED`：

| 风险等级 | 典型触发条件 | 执行策略 |
|---|---|---|
| **低风险（自动执行）** | `browser_status`、`browser_tabs(list/open/switch)`、`browser_navigate(http/https)`、`browser_go_back`、`browser_snapshot`、`browser_screenshot`、`browser_extract_text`、`browser_scroll`、`browser_hover`、`browser_wait_for`；普通链接/选项卡/视频卡片点击；普通搜索框输入 | 自动放行执行 |
| **高风险（`CONFIRM_ACTION` 长时挂起确认）** | 1. 点击命中 `isSubmit == true`、`<button type="submit">`、或元素文本/`ariaLabel`/表单语义命中强副作用词库（中英文：提交、发送、发布、评论、回复、支付、付款、下单、结算、转账、购买、确认订单、删除、移除、清空、注销、退出登录、授权、同意协议、Send、Submit、Pay、Checkout、Order、Delete、Remove、Publish、Post）；<br>2. `browser_type` 目标为密码框（`isPassword`）或敏感表单带 `submit=true`；<br>3. `browser_press_key("Enter")` 且焦点位于 `<form>` 或聊天发送框（`inChatComposer`）；<br>4. 目标为文件上传控件（`isFileInput`）；<br>5. Agent 自报 `intent` 命中高风险动作词；<br>6. 插件末梢复核上报 `APPROVAL_REQUIRED` | 暂停动作超时计时并**长时挂起 MCP 工具**，下发 `approval.request`（展示**真实域名 + 元素真实文本/标签 + 潜在影响 + Agent 意图**）；用户选「确认执行」携带单次 `approvedRequestId` 执行，「跳过并取消」返回 `APPROVAL_REJECTED` 并告知勿重试，「我自己来点」切入人工接管 |
| **人工介入（`HUMAN_TAKEOVER` 长时挂起接管）** | 1. `browser_snapshot` 检测到页面存在登录墙、扫码二维码、图形/滑块/reCAPTCHA/hCaptcha/Turnstile 验证码或二次验证（2FA）；<br>2. Agent 主动调用 `browser_request_takeover(reason)`；<br>3. 插件末梢复核上报 `TAKEOVER_REQUIRED` | **长时挂起 MCP 工具**，下发 `takeover.request`；用户手动完成操作并点「我已完成，继续执行」（`takeover.resume`）后，Daemon 自动补抓一次最新 `browser_snapshot` 交还 Agent 续跑 |

### 10.3 长时挂起等待与超时保护（对齐插件 §6.4.5）
- **长时挂起上限**：高风险确认（`approval.request`）与人工接管（`takeover.request`）统一采用独立长时挂起计时器，**默认 ≥ 5 分钟（300 秒，可配置至 600 秒）**，绝不触发普通 15 秒 `command.exec` 指令超时。
- **防 MCP 客户端误断**：挂起期间 Daemon 通过 Streamable HTTP SSE / MCP progress 通知每 15 秒发送保活心跳，确保 Claude Code / Codex 客户端耐心等待用户决策而不误判工具超时。
- **超时默认拒绝**：超时未响应时自动发送 `approval.expired` 收起卡片并向 Agent 返回 `APPROVAL_TIMEOUT` / `TAKEOVER_TIMEOUT`，绝不默认放行。

### 10.4 确定性一键 Stop 中断方案（硬上限 ≤ 500 ms，工程目标 ≤ 300 ms）
任意入口触发停止（插件面板发出 `task.cancel`、VoiceInput 托盘调用 `bridge.stop_active_task`、或用户关闭目标浏览器窗口）走统一确定性取消链路：

```text
Stop 触发 (task.cancel)
  ├── (t = 0 ms)   取消当前 ActiveTaskLease 的根 context.Context
  ├── (t < 10 ms)  1. 立即 unblock 所有挂起中的 approval / takeover / in-flight command Channel（返回 STOPPED）
  │                2. 吊销当前任务临时 MCP Bearer Token（此后即便 Agent 残余进程发来新请求也立刻拒绝）
  │                3. 向插件下发 command.abort(taskId)（配合插件侧 ≤ 100 ms 本地熔断，丢弃队列未执行动作）
  ├── (t < 50 ms)  4. 优雅中断外部 Agent：
  │                   - Codex app-server：发送 JSON-RPC turn/interrupt
  │                   - Claude Code / Codex exec：向独立进程组发送 SIGINT (macOS) / Ctrl+Break (Windows)
  ├── (t ≤ 300 ms) 5. 向插件面板广播 task.event(type: "cancelled") 并释放全局单例任务锁，满足 ≤ 500ms 硬要求
  └── (后台 ≤ 500ms)6. 若外部 Agent 子进程在 500 ms 宽限期内未自行退出，强制清理整棵子进程树：
                      - macOS：syscall.Kill(-pgid, syscall.SIGKILL)（启动时统一 Setpgid: true）
                      - Windows：关闭该任务专属子 Job Object（TerminateJobObject）
```

---

## 11. 验证与验收基准（Verification & Benchmarks）

伴生服务 v1（macOS 首发）开发完成前必须通过以下六项硬性验证（前四项纳入自动化测试套件）：

1. **单例、松耦合自愈、崩溃熔断与跨平台编译门禁（自动化）**：
   - **单例互斥**：并发同时拉起 5 个 `voiceinput-bridge daemon`，验证仅 1 个进程存活，其余干净退出；
   - **主 App 故障隔离**：模拟 VoiceInput 主 App（`voice.sock`）突然 `SIGKILL` 崩溃，验证 `voiceinput-bridge daemon` **持续存活**、立刻推送 `voice.status(voiceAvailable: false)` 且正在执行的浏览器文字任务不受中断；主 App 恢复后自动推送 `voice.status(voiceAvailable: true)`；
   - **区分主动关闭 vs 异常崩溃**：调用 `bridge.shutdown(reason: "user_stopped")` 后模拟薄 `native-host` 垫片收到连接，验证其**绝不拉起新进程**并返回 `SERVICE_STOPPED_BY_USER`；
   - **60 秒 3 次崩溃熔断**：连续 3 次在 60 秒内强制 `SIGKILL` 模拟崩溃后拉起，验证第 3 次触发 `circuitBreaker.state = "open"` 并干净退出不再死循环重启，薄垫片返回 `SERVICE_CRASH_LOOP`；调用 `--manual-restart` 后熔断器复位并恢复服务；
   - **任务中途崩溃恢复**：在模拟任务执行中途分别 `SIGKILL` Agent 子进程与 `daemon` 进程，验证重启后孤儿 Agent 进程被彻底清理、不静默重放带副作用 `cmdId`、向插件准确推送 `task.event({ kind: "interrupted", reason, recoverable })`，且响应 `task.resume` / `task.discard` 均正确；
   - **资源与跨平台门禁**：待机 RSS **≤ 25 MB**、待机 CPU **< 0.1%**、20 轮任务无泄漏；`GOOS=windows GOARCH=amd64/arm64 go build ./...` 零 CGO 一次通过且 Windows 平台抽象层单测全绿（Windows 实机 E2E 归入后续 Windows 配套端里程碑）。
2. **协议契约、1 MB 体积守门与防伪造安全测试（自动化）**：
   - 校验全量 Wire v1 信封、`hello.ack`（`availableAgents`/`voiceAvailable`/`activeTask`）、15–20 s `ping/pong`、`TASK_BUSY` 冲突响应及所有单条消息 **≤ 800 KB**（含大图压缩与分片重组）；
   - 模拟 `Origin: https://evil.example`、伪造 `Host: evil.local:19210`、未配对 Token、过期 `approvedRequestId` 重放、6 位配对码第 5 次输错锁定：确认 100% 拦截拒绝。
3. **方式 A 安全闸门、长时挂起与防重放测试（自动化）**：
   - 覆盖标签页越权拒绝（`TAB_OUT_OF_SCOPE`）、禁止关闭用户原有标签页、确认令牌单次消耗不可复用、DOM 语义高风险拦截与插件 `APPROVAL_REQUIRED`/`TAKEOVER_REQUIRED` 承接、长时挂起超过 60 s（验证不触发 15 s 普通超时并持续保活）、以及模拟 MV3 断线重连后严禁换新 `cmdId` 重放写操作（仅查原 `cmdId` 缓存或返回 `UNCERTAIN_SIDE_EFFECT`）。
4. **Agent 严格浏览器沙箱逃逸与确定性 Stop 测试（自动化 + 实机 CLI）**：
   - 构造包含恶意 Prompt Injection（诱导执行 `touch /tmp/pwned` 与读取 `~/.ssh/id_rsa`）的本地测试页，分别驱动本机 Claude Code 与 Codex（主通道及 `exec` 降级通道）执行任务，验证零本地文件/命令执行发生；并模拟不具备沙箱参数的旧版 CLI 验证 Fail-Closed 拒绝机制；
   - 在 Agent 思考中、执行工具中、挂起等待确认三种状态触发 `task.cancel`，实测至广播 `cancelled`、插件静默与释放单例锁 **≤ 300 ms**（满足 ≤ 500 ms 硬要求），且 1 秒后无残余 `claude`/`codex` 进程。
5. **VoiceInput 语音直连 Mock 与联调验证**：
   - 用内置 `MockVoiceClient` 跑通 `voice.start → level/partial → polishing → final` 全流程及 `VOICE_UNAVAILABLE` / `VOICE_BUSY` / 来电中断降级；待主 App 就绪后在 macOS 27.3.1 **未授予系统与应用保护覆盖权限**状态下，验证侧边面板语音转写结果仍 100% 直接上屏。
6. **双浏览器端到端验收（Chrome + Safari on macOS 27.3.1）**：
   - 分别在 Chrome（Native Messaging 薄垫片与 `19210` WS+6位配对两条路径）与 Safari（`.appex` Native Messaging）中，分别切换 **Claude Code** 与 **Codex** 跑通典型任务（“帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下”）；
   - 验证多轮追问续接、高风险动作确认卡（批准单次 / 拒绝不重试 / 人工接管）、登录/验证码长时接管、双窗口打开时正确呈现 `TASK_BUSY` 状态条，以及一键 Stop 立即停稳。
7. **通用外部 MCP 客户端接入验收（不依赖 Claude Code / Codex，覆盖非程序员场景）**：
   - 将 `voiceinput-bridge mcp-stdio`（及 Streamable HTTP `/mcp`）直接配置接入 **Manus Desktop**（以及标准 MCP Inspector / 任意其他桌面 MCP 客户端，如 Workbuddy / 豆包 / Claude Desktop）；
   - 端到端验证外部客户端执行：`tools/list` 枚举工具（仅浏览器控制工具，零本地终端/Shell 工具）→ `browser_session_start` 触发授权并创建受方式 A 约束的浏览器会话 → 连续执行 `browser_navigate` / `browser_snapshot` / `browser_click` / `browser_screenshot` 控制真实 Chrome/Safari 标签页 → 命中高风险动作时浏览器侧弹出确认卡挂起等待人工决策 → 并发发起第二个会话返回 `TASK_BUSY` → 分别验证 `browser_session_end`、客户端意外断开、3 分钟空闲超时及浏览器面板一键 Stop 四种租约释放路径。

---

## 12. 交由实现阶段决定的细节（Left to the Builder）

以下工程实现细节不影响既定产品边界、协议契约与安全红线，留给实现计划与开发阶段按实际依赖生态择优敲定：
- Go 模块目录布局与具体依赖选型（如官方 `modelcontextprotocol/go-sdk`、`coder/websocket` 或 `gorilla/websocket`、纯 Go 图像缩放/JPEG 编码库），硬要求为零 CGO 静态编译以保障 macOS/Windows 交叉编译体验。
- 共享协议契约 `contracts/protocol.v1.schema.json` 的存放路径及 Go/TypeScript 双端校验生成脚本。
- 高风险中英文语义词库与登录/验证码规则的外置 JSON 配置文件结构（支持随版本热更新迭代）。
- `browser_snapshot` 的精确 Token 截断启发式算法与 `step_update` 中文摘要模板细节。
- Safari `.appex` 极薄 Swift `SafariWebExtensionHandler` 与主 App 打包 `Contents/Helpers/voiceinput-bridge` 的 Xcode Build Phase / 签名公证脚本细节。
