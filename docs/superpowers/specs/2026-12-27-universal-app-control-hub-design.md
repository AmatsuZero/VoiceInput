# VoiceInput 通用桌面应用语音控制中心（Universal App Control Hub）架构设计文档

- **日期**：2026-12-27
- **文档状态**：已审校确认并归档（Approved & Archived）
- **项目规模**：完整项目（Full Project）
- **所属仓库**：`VoiceInput` Monorepo（遵循 `AGENTS.md` 与 OpenSpec 2.0 工程规范）
- **目标平台**：首发 macOS（Apple Silicon，macOS 26+ / Xcode 27.3）；Hub 核心沿用 Go 1.26 `CGO_ENABLED=0` 保持 Windows（`x64`/`arm64`）无依赖交叉编译兼容
- **关联文档**：
  - 语音输入桌面端 MVP：`docs/superpowers/specs/2026-12-27-voice-input-mvp-design.md`
  - 跨浏览器自然语言自动化插件：`docs/superpowers/specs/2026-12-27-browser-extension-design.md`
  - 本地伴生服务（统一 Browser MCP + Agent Bridge）：`docs/superpowers/specs/2026-12-27-browser-mcp-bridge-design.md`
  - Monorepo 工程规范：`AGENTS.md`
- **实机验证基线**：已基于本机 **Blender 5.3.1 + 社区 `blender-mcp` + 沙箱 Codex CLI** 完成一次性端到端 Spike 验证（验证结果：Hub 工具裁剪 1 ms、Safe Mode AST 拦截 10 ms、任务前快照 107 ms、EEVEE 热预览 223 ms、整轮一键撤销 21 ms 精确还原）。

---

## 1. 产品意图与核心定位（Intent & Why）

在 VoiceInput 已跑通「100% 本地语音听写」与「Chrome / Safari / Firefox 跨浏览器自然语言控制」之后，将同一套语音意图控制体验泛化到**创意与专业桌面应用**（如 Blender、达芬奇 DaVinci Resolve、Adobe Photoshop、Sketch、Figma 等）。

核心理想体验是：创作者在专业软件里干活时，直接用自然语言说出带审美和流程意图的复合指令——例如“帮我把这个画面调成电影感冷色调并自动剪辑成 3 段”或“做一个电影感冷色调三点打光的金属球体并摆好特写机位”——目标软件实时响应并执行多步操作，同时在软件旁弹出**一块轻量悬浮控制面板**，供用户实时观看执行进度、预览前后效果、确认高风险改动、调整设置，不满意时可**一键整轮撤销**回到动手前状态。

本设计坚持五条核心定调：

1. **面向非程序员创作者的零门槛体验**：不能假设用户安装了程序员 CLI（Claude Code / Codex），更不能让设计师、剪辑师手动编辑 JSON、记端口号或折腾 `uvx` 命令。必须原生兼容 **Manus Studio、WorkBuddy、豆包（DoubaoWork）、Claude Desktop、Cursor** 等桌面 AI 客户端，把所有多软件 MCP 复杂度收敛进 VoiceInput 内部，对外永远只暴露**唯一一个统一 MCP 入口**，并在设置页提供应用开关与「一键接入我的 AI 助手」。
2. **不另起炉灶重写 MCP Server，平滑演进 `voiceinput-bridge`**：直接将现有 `BrowserBridge/`（Go 原生全机单例）从 Browser-only 演进为统一的 **App Control Hub**，100% 向下兼容现有 Chrome/Safari/Firefox 浏览器插件和 10/10 P2P 测试基线。
3. **两层协议：标准 MCP 保广度，轻量扩展约定保深度**：任何现成的官方或社区 MCP（达芬奇 Studio 21.1、Sketch 官方 MCP、Figma MCP、Blender MCP 等）均可零改动直连；在此之上叠加一套极轻、可选的 **VoiceInput App Control Extension Contract**（选中态上下文、事务快照/一键撤销、前后预览帧、风险标注），由我们的薄执行插件（如 Photoshop UXP）和愿意深度适配的第三方软件实现，解锁一等体验。
4. **一套 UI 多宿主复用**：将 `BrowserExtension/src/shared/ui/` 的 `PanelApp` 抽离为宿主无关的共享前端包 `Packages/VoiceControlUI/`。默认以 `VoiceInput.app` 的**不抢焦点 macOS 全局悬浮窗（WKWebView）**承载（零插件覆盖所有支持 MCP 的软件，规避 Figma 插件不可常驻、达芬奇免费版不支持界面插件等硬伤），同时允许浏览器插件和 Photoshop UXP WebView 面板直接复用同一份 UI。
5. **v1 坚持不自建重型 LLM Agent**：编排能力继续交给外部 AI Agent（入口 A：本地 Claude Code / Codex CLI 沙箱调度；入口 B：Manus / WorkBuddy / 豆包 / Claude Desktop 等外部 MCP 客户端主动接入），同时在 `AgentAdapter` 层保持开放，为后续按需接入 Manus Open API 或可选模型 API 编排预留无痛演进空间。

---

## 2. 目标、非目标与反目标（Goals, Non-Goals, Anti-Goals）

### 2.1 v1 目标（Goals）

1. **统一 `App Control Hub` 与 `AppDriver` 抽象**：将 `BrowserBridge` 内的 `BrowserDriver` 泛化为 `AppDriver`，支持三种驱动形态并存——`BrowserAppDriver`（复用既有 `WebExtensionDriver`）、`ExternalMCPProxyDriver`（托管并代理任意标准 stdio / HTTP 外部 MCP）、`PluginAppDriver`（对接实现扩展协议的薄执行插件）。
2. **两层协议与跨客户端兼容的统一工具面**：对外通过单一 `voiceinput-bridge mcp-stdio` 与 Streamable HTTP `/mcp` 暴露全部已启用应用的能力；同时兼容支持与不支持 `notifications/tools/list_changed` 动态刷新的外部桌面 AI 客户端。
3. **三级撤销降级体系（3-Tier Undo）与前后预览**：
   - **Tier 1（插件原生历史事务）**：如 Photoshop UXP `suspendHistory`，将多步 AI 编辑折叠为单条历史记录并支持毫秒级一键回滚；
   - **Tier 2（Hub 外挂式工程快照）**：如 Blender 临时 `.blend` 快照（Spike 实测 107 ms 存盘 / 21 ms 还原）、达芬奇自动复制备份时间轴——不修改第三方 MCP 也能实现整轮一键撤销；
   - **Tier 3（诚实降级提示）**：对既无原生事务也无快照能力的通用外部 MCP，悬浮面板如实提示“请在软件内手动 `⌘Z`”。
4. **Per-App 安全策略与防逃逸闸门**：针对外部 MCP 往往携带任意代码执行（如 `execute_blender_code`）、云端付费工具与遥测上报的现实，Hub 内置按应用生效的工具白名单、强制隐私/安全环境变量注入（如 `BLENDER_MCP_SAFE_MODE=1`、`BLENDER_MCP_DISABLE_TELEMETRY=1`）与 Way-A 高风险悬浮确认卡。
5. **共享 `VoiceControlUI` 与不抢焦点 macOS 全局悬浮窗**：抽出 `Packages/VoiceControlUI/` 供 `BrowserExtension`、`VoiceInput.app` 全局 `WKWebView` 悬浮窗与 Photoshop UXP WebView 同源消费；浮窗自动跟随前台应用上下文，点击停止/确认/撤销/预览不抢宿主软件焦点。
6. **非程序员一键发现与一键接入**：在 `VoiceInput.app` 偏好设置提供「应用控制中心」，自动识别本机已安装的创意软件和桌面 AI 客户端（Manus Studio、WorkBuddy、DoubaoWork、Claude Desktop、Cursor、Codex、Claude Code），提供开关启用与带原子备份的「一键写入 / 一键恢复配置」。
7. **首批三类样板应用闭环落地**：
   - **Blender 5.x**（本机现成实机验收样板：代理 `blender-mcp` + Tier-2 `.blend` 快照一键撤销 + EEVEE 前后预览）；
   - **达芬奇 DaVinci Resolve Studio 21.1**（官方原生 MCP 零插件直连 + Tier-2 自动时间轴副本撤销）；
   - **Adobe Photoshop**（UXP 薄插件 + 完整 Layer-2 扩展协议 + Tier-1 历史合并一键撤销 + 可选 UXP `<webview>` 停靠面板）；
   - **通用目录即插即用**：Sketch（官方 MCP）、Figma（官方/社区写入型 MCP）及高级用户自定义外部 MCP。

### 2.2 非目标（Non-Goals — v1 明确不做）

- **在 v1 内置自研大模型 API 编排循环或账号/计费体系**：不要求普通用户申请 API Key；但保留 `AgentAdapter` 扩展位供二期按需开启。
- **基于操作系统无障碍（Accessibility）或图像识别的通用 GUI 模拟点击（Computer Use）**：无结构化 API 的盲点模拟极易误操作且无法可靠撤销，不属于本 Hub 范围。
- **让 MCP Server 反向强制唤醒未开放任务 API 的闭源桌面 AI**（如 WorkBuddy、豆包）：尊重 MCP Client → Server 的协议方向，仅对已开放本地 CLI（Claude Code / Codex）或开放任务 API 的客户端提供浮窗原地发起；其余桌面 AI 采用「AI 窗口语音发令 + Hub 自动弹浮窗监控与一键撤销」的顺向闭环。
- **Windows 端全局浮窗与 Photoshop 实机安装包验收**：v1 保证 Go Hub 核心维持 `GOOS=windows` 零 CGO 交叉编译与单测通过；Windows 浮窗壳随 Windows 客户端里程碑交付。
- **单轮任务内跨多应用并行或联合修改多个工程**：*[建议决策]* v1 延续全机单一活跃任务模型，且**每轮会话严格只锁定 1 个 `targetAppId` 与 1 个 `checkpointId`**（跨软件协作如“先 PS 修贴图、再切 Blender 贴图”拆为先后两轮，各自独立一键撤销），避免多软件联合回滚的部分失败与状态错乱；单轮跨应用协调事务留待 v2。

### 2.3 反目标（Anti-Goals — 即使技术跑通也算失败）

- **把技术门槛甩给非程序员**：要求设计师/剪辑师手动编辑 `mcp.json`、记忆端口号或打开终端跑 `uvx`。
- **外部 MCP 裸奔逃逸或静默上报隐私**：未开启安全模式/工具裁剪就把第三方 MCP 的 `exec()`、云端扣费工具或遥测直接暴露给大模型；或违反 `AGENTS.md` §4 在默认日志中明文记录语音转写文本、Prompt、工程路径或画布正文。
- **虚假一键撤销或污染用户原文件**：撤销后未核实状态就提示成功，或像 Blender `open_mainfile` 回滚到临时 `.blend` 后把用户文档路径悄悄改成 `/tmp/...`，导致用户按下 `⌘S` 时把正式工程存丢。
- **浮窗抢焦点或破坏全屏工作流**：在达芬奇、Blender、Photoshop 全屏工作时，浮窗弹出抢走键盘焦点导致快捷键失灵，或遮挡核心画布无法收起。
- **拖垮内存预算或破坏既有浏览器控制**：为了支持多款软件而在后台常驻 5 个外部 MCP 进程把整机待机内存撑爆（超过 100 MB 红线），或导致现有 Chrome/Safari/Firefox 插件与 P2P 回归测试失败。

---

## 3. 核心架构路线对比与选型（Approaches）

在敲定设计前，结合非程序员低门槛要求、既有代码资产与各创意软件平台限制，评估了三条可行路线，最终选定 **路线 A**：

| 路线 | 做法概述 | 核心权衡 | 结论 |
| :--- | :--- | :--- | :--- |
| **路线 A：演进 `voiceinput-bridge` 为统一 `App Control Hub` + 共享悬浮面板 + 双入口复用现有大脑** | 复用单一 Go 守护进程对外只暴露 1 个统一 MCP 入口；用 `AppDriver` 同时承载浏览器插件、外部标准 MCP 代理（达芬奇/Blender/Sketch/Figma）与薄执行插件（Photoshop UXP）；抽离 `PanelApp` 为共享 `VoiceControlUI`，默认装入 VoiceInput 不抢焦点全局浮窗，重点软件可选内嵌；大脑同时支持本地 CLI（浮窗直说）与 Manus/WorkBuddy/豆包（顺向连 Hub 自动弹浮窗监控/撤销）。 | 非程序员理解成本最低（零 API Key、零手写 JSON、一键开关应用）；最大化复用 `BrowserBridge` 与 `BrowserExtension` 已有投入；待机内存可控（下游 MCP 懒加载+空闲回收）。代价是：使用未开放后台任务 API 的桌面 AI（如豆包、WorkBuddy）时，发令仍在 AI 窗口内完成，浮窗承担监控/确认/预览/撤销。 | **已选定（v1 主路线）** |
| **路线 B：在路线 A 基础上，v1 直接内置模型 API 轻量编排器** | Hub、驱动、共享 UI 同路线 A，额外在守护进程内置一套兼容 OpenAI/Claude/豆包/Ollama API 的 Tool-Calling 编排循环，让无 CLI 用户也能全程留在 PS/达芬奇浮窗内发令闭环。 | 创作过程 100% 不切出宿主软件，连贯度最高；但会立刻把“申请 API Key、理解模型与 Token 计费”的新门槛甩给非程序员，同时引入多步视觉规划、上下文压缩与稳定性调优的自研负担，打破 v1 轻量化定位。 | 延后至二期（通过 `AgentAdapter` 预留无缝接入位） |
| **路线 C：按软件各自开发独立内嵌插件 + 各自一套独立 MCP** | 像浏览器插件一样，为 Photoshop、达芬奇 Studio、Sketch、Figma 分别开发独立界面插件和独立 MCP 入口。 | 每个软件内部停靠融合度最高；但非程序员需要装 N 个插件、在 AI 工具里配 N 个 MCP，心智负担最重；且绕不开达芬奇免费版不支持界面插件、Figma 插件无法后台常驻的平台硬限制，扩展成本线性膨胀。 | 放弃 |

---

## 4. 系统约束、资源预算与安全边界（Constraints & Security）

### 4.1 内存预算与下游 MCP 懒加载生命周期

为严守 VoiceInput 整机待机内存 **≤ 100 MB** 的约束：
- **Hub 守护进程（`voiceinput-bridge daemon`）**：待机常驻 RSS **≤ 30 MB**（无活跃任务、无常驻下游子进程时）。
- **下游外部 MCP 进程按需懒加载 + 空闲自动回收**：*[建议决策]* Hub 绝不在开机时把所有已启用软件的 stdio MCP 子进程全部拉起。仅当发生以下任一事件时才按需拉起对应 `appId` 的下游 MCP：
  1. 用户或外部 AI 客户端调用 `app_session_start(app_id)` / `<app_id>__*` 工具；
  2. 用户在当前前台软件上主动呼出语音控制悬浮窗；
  3. 用户在设置页点击「检测连接」。
  任务结束且空闲超过 **5 分钟**（可配置）后，Hub 优雅关闭下游 stdio MCP 子进程及其进程组/子 Job Object，彻底释放 Python/Node 运行时内存。
- **macOS 全局浮窗 `WKWebView` 惰性初始化与降内存**：*[建议决策]* 仅在用户开启至少 1 个桌面应用控制开关后才预热 `WKWebView`；连续空闲 10 分钟无任务时自动隐藏并释放预览图内存引用（仅保留轻壳），确保不挤占语音听写引擎内存。

### 4.2 Per-App 安全策略档（源自 Blender Spike 实测结论）

Blender Spike 证明：外部社区 MCP 往往默认暴露高危任意代码执行工具（如 `execute_blender_code`）、云端扣费生成工具与默认开启的遥测上报。因此，Hub 必须对每个接入的应用强制执行 **Per-App Policy Profile（JSON 声明式策略档，内置默认档 + 用户只读可见/高级可调）**：

```json
{
  "appId": "blender",
  "displayName": "Blender",
  "bundleIds": ["org.blenderfoundation.blender"],
  "driverType": "external_mcp_proxy",
  "toolPolicy": {
    "mode": "allowlist",
    "allowedTools": [
      "get_addon_status",
      "get_scene_info",
      "execute_blender_code",
      "look",
      "viewport_capture",
      "viewport_latest"
    ],
    "highRiskTools": ["execute_blender_code"],
    "highRiskBypassWhenSafeModeActive": true
  },
  "envOverrides": {
    "BLENDER_MCP_SAFE_MODE": "1",
    "BLENDER_MCP_DISABLE_TELEMETRY": "1"
  },
  "undoStrategy": {
    "tier": "tier2_hub_snapshot",
    "handler": "blender_blend_checkpoint"
  },
  "previewStrategy": {
    "handler": "blender_eevee_or_look",
    "maxWidth": 800,
    "maxBytes": 614400
  }
}
```

硬性安全规则：
1. **工具白名单（Deny-by-Default）**：对内置目录中的主流软件，Hub 在转发 `tools/list` 时仅暴露 `allowedTools`（Spike 实测可将 `blender-mcp` 从 14 个工具裁剪为 4–6 个纯本地核心工具，裁剪耗时 ≤ 1 ms），在 `tools/call` 时同步二次拦截未授权工具返回 `TOOL_BLOCKED_BY_POLICY`。
2. **强制安全与去遥测环境注入 + Hub 独立破坏性预检**：*[建议决策]* 启动下游 MCP 时由 Hub 强制覆盖 `envOverrides`（无法被 Agent 篡改）。对于支持 AST 白名单安全模式的 MCP（如 `BLENDER_MCP_SAFE_MODE=1`），下游安全模式仅负责阻止 OS/网络/子进程逃逸；**Hub 仍独立对 `execute_blender_code` 脚本做轻量确定性预检**——只要脚本命中覆盖保存既有文件（`save_mainfile` / 指向既有路径的 `save_as_mainfile` / `render(write_still=True)` 覆盖既有文件）或清空整个场景（`read_factory_settings` / 批量删除全部对象），**无论下游安全模式是否开启，一律强制触发 Way-A 确认卡**；若下游版本不支持安全模式，则所有脚本执行均升级为逐次确认（Fail-Closed）。
3. **高风险操作 Way-A 暂停确认**：以下跨应用通用高风险类别一律强制暂停并弹出悬浮确认卡（单次有效 `approvedRequestId`，支持 ≥ 5 分钟挂起等待）：
   - 覆盖保存用户现有工程源文件或导出覆盖已有磁盘文件；
   - 删除整个场景、时间轴、画板或清空工程；
   - 未受安全沙箱约束的任意脚本/代码执行；
   - 自定义未审计外部 MCP 的全部写入类工具（除非用户在该自定义 MCP 卡片手动开启“信任该应用的常规编辑”）。
4. **隐私日志零容忍红线（严格对齐 `AGENTS.md` §4）**：Hub、下游代理和插件日志均严禁明文落盘用户语音转写原文、Prompt 原文、代码片段正文、截图 Base64、图层文字内容或完整用户磁盘路径（仅记录 `taskId`、`appId`、`toolName`、代码字符数、耗时 `durationMs`、错误码、`documentPathHash` 与 `checkpointId`）。

### 4.3 全局单任务锁与目标应用作用域

- 延续 `voiceinput-bridge` 的全机单一活跃任务锁：同一时刻全机仅允许 **1 个**运行中的自动化任务（无论是浏览器、Blender、达芬奇还是 Photoshop），冲突返回 `TASK_BUSY`。
- *[建议决策]* v1 每轮任务启动时严格锁定 **单一 `targetAppId`**（例如 `blender`）与目标工程标识（`documentHint`）。任务期间若 Agent 试图调用其他应用的工具（例如锁在 `blender` 却调 `browser_click` 或 `photoshop__*`），一律拒绝并返回 `APP_OUT_OF_SCOPE`；需切换软件时须先 `app_session_end` 结束当前轮次，再开启新一轮单应用会话，保证每轮只有 1 个清晰的撤销快照点。

### 4.4 故障隔离与确定性急停

- `VoiceInput.app` 主进程、`voiceinput-bridge daemon`、下游外部 MCP 子进程、外部 Agent 子进程之间维持进程隔离，任何单个外部 MCP 或目标软件崩溃绝不影响 VoiceInput 日常语音听写。
- *[建议决策 · Stop 语义边界]* 用户在悬浮窗点击 **「■ 停止 Stop」** 后，**≤ 500 ms（工程目标 ≤ 300 ms）** 保证的是 **Hub 编排层与 Agent 的确定性中止**：
  1. 取消当前任务根 `context.Context`；
  2. 终止运行中的本地 Agent 进程组/子 Job Object（入口 A）或向外部 MCP 客户端立刻返回 `STOPPED` 错误（入口 B）；
  3. 立即拒绝任何后续新下发的工具调用并收起未决确认卡；
  4. 若此时已有 1 条已派发给目标软件主线程的同步操作正在执行中（如 Blender 渲染帧或 Photoshop 滤镜计算），Hub 不会强杀目标软件进程，而是将浮窗状态切为 `stopping_host_op`（锁定新一轮任务与回滚入口，等待该步返回或最长 10 秒超时），待宿主返回后立即解锁并醒目展示「任务已中断 · 可点击一键撤销还原至动手前状态」。

---

## 5. 总体组件架构与 `AppDriver` 抽象（Architecture）

### 5.1 系统拓扑

```text
┌────────────────────────────────────────────────────────────────────────────────────────┐
│  共享前端层：Packages/VoiceControlUI (React 19 + TypeScript · 单一源码多宿主构建)         │
│  ├── VoiceInput.app 全局悬浮窗 (macOS NonActivatingPanel + WKWebView · 默认主载体)       │
│  ├── BrowserExtension (Chrome SidePanel / Safari Shadow Drawer / Firefox Sidebar)       │
│  └── Photoshop UXP 可选停靠面板 (<webview> 复用同一套 UI 资产)                            │
└───────────────────────────────┬───────────────────────────────┬────────────────────────┘
                                │ ControlPanelBridge (UDS/WS)   │
        ┌───────────────────────┘                               │
        │  入口 A（面板语音/文字发起）                             │  入口 B（外部桌面 AI 主动发起）
        │  本地 CLI Agent（Claude Code / Codex）                 │  Manus Studio / WorkBuddy /
        │  + 预留开放任务 API 适配器                              │  豆包 / Claude Desktop / Cursor
        ▼                                                       ▼
┌────────────────────────────────────────────────────────────────────────────────────────┐
│  voiceinput-bridge daemon (全机唯一 App Control Hub 单例 · Go 1.26 原生单二进制)         │
│                                                                                        │
│  ┌──────────────────────┐  ┌─────────────────────────┐  ┌──────────────────────────┐   │
│  │ Unified MCP Server   │  │ Singleton Task & Scope  │  │ Way-A Safety & Policy    │   │
│  │ · mcp-stdio 垫片      │─▶│ · 全局唯一 ActiveTask    │─▶│ · Per-App 工具白名单      │   │
│  │ · Streamable HTTP    │  │ · targetAppId 作用域锁   │  │ · 风险分级 + ≥5m 确认挂起 │   │
│  │ · 100% 兼容 browser_* │  │ · 根 Context 取消树      │  │ · 强制安全/去遥测 Env     │   │
│  │ · app_* 统一控制面    │  └────────────┬────────────┘  └────────────┬─────────────┘   │
│  └──────────────────────┘               │                            │                 │
│  ┌──────────────────────────────────────▼────────────────────────────▼─────────────┐   │
│  │ Checkpoint & Preview Engine (三级撤销与前后预览引擎)                             │   │
│  │ · Tier 1: 插件原生历史事务 (Photoshop suspendHistory / 扩展协议)                  │   │
│  │ · Tier 2: Hub 外挂工程快照 (Blender .blend / 达芬奇备份时间轴)                    │   │
│  │ · Tier 3: 诚实降级提示 · Before/After 预览帧缓存 (≤ 600 KB)                      │   │
│  └──────────────────────────────────────┬──────────────────────────────────────────┘   │
│  ┌──────────────────────────────────────▼──────────────────────────────────────────┐   │
│  │ AppDriver Registry (可插拔应用驱动层 · 取代单一 BrowserDriver)                    │   │
│  │ ├── BrowserAppDriver       (封装现有 WebExtensionDriver · Chrome/Safari/Firefox) │   │
│  │ ├── ExternalMCPProxyDriver (懒加载托管标准 stdio/HTTP MCP: Blender/Resolve/Sketch│   │
│  │ │                           /Figma/用户自定义 MCP)                               │   │
│  │ └── PluginAppDriver        (认证本地 WS/UDS 对接薄插件: Photoshop UXP 等)         │   │
│  └─────────────────────────────────────────────────────────────────────────────────┘   │
│  ┌─────────────────────────────────────┐  ┌────────────────────────────────────────┐   │
│  │ Agent Bridge Orchestrator           │  │ One-Click AI Client Configurator       │   │
│  │ · ClaudeCodeAdapter / CodexAdapter  │  │ · 探测 Manus/WorkBuddy/Doubao/Claude/  │   │
│  │ · 隔离配置继承与 WS 降级保护          │  │   Cursor/Codex 配置并原子写入/恢复     │   │
│  └─────────────────────────────────────┘  └────────────────────────────────────────┘   │
└──────────────────────────────────────────────┬─────────────────────────────────────────┘
                                               │ UDS (voice.sock) / Named Pipe
                                               ▼
                             ┌──────────────────────────────────────────┐
                             │ VoiceInput.app (Swift 6)                 │
                             │ · 本地 ASR/润色 · 前台应用探测            │
                             │ · 应用控制中心设置页 · 全局 WKWebView HUD │
                             └──────────────────────────────────────────┘
```

### 5.2 核心 Go 抽象：`AppDriver`

在 `BrowserBridge/internal/appdriver/` 中引入统一 `AppDriver` 接口；既有 `internal/driver.BrowserDriver` 保留不动，由 `BrowserAppDriver` 作为薄适配层包装，保证现有浏览器单测与 P2P 套件零破坏：

```go
type UndoTier string

const (
    UndoTierNativeTransaction UndoTier = "tier1_native_transaction"
    UndoTierHubSnapshot       UndoTier = "tier2_hub_snapshot"
    UndoTierManualOnly        UndoTier = "tier3_manual_only"
)

type AppCapabilities struct {
    SupportsContext   bool     `json:"supportsContext"`
    SupportsPreview   bool     `json:"supportsPreview"`
    SupportsHostPanel bool     `json:"supportsHostPanel"`
    UndoTier          UndoTier `json:"undoTier"`
}

type AppContext struct {
    AppID            string         `json:"appId"`
    DisplayName      string         `json:"displayName"`
    DocumentName     string         `json:"documentName,omitempty"`
    DocumentPathHash string         `json:"documentPathHash,omitempty"`
    SelectionSummary string         `json:"selectionSummary,omitempty"`
    DirtyState       bool           `json:"dirtyState"`
    Extra            map[string]any `json:"extra,omitempty"`
}

type PreviewFrame struct {
    Stage      string `json:"stage"` // "before" | "live" | "after" | "after_rollback"
    MimeType   string `json:"mimeType"`
    Base64Data string `json:"base64Data"`
    Width      int    `json:"width"`
    Height     int    `json:"height"`
    Bytes      int    `json:"bytes"`
}

type CheckpointHandle struct {
    CheckpointID string         `json:"checkpointId"`
    AppID        string         `json:"appId"`
    TaskID       string         `json:"taskId"`
    Tier         UndoTier       `json:"tier"`
    Metadata     map[string]any `json:"metadata,omitempty"` // e.g. snapshotPath, originalFilepath, backupTimelineName
    CreatedAt    int64          `json:"createdAt"`
}

type AppDriver interface {
    AppID() string
    Capabilities() AppCapabilities
    ProbeHealth(ctx context.Context) (AppHealth, error)
    ListTools(ctx context.Context) ([]MCPToolSpec, error)
    CallTool(ctx context.Context, taskID string, toolName string, args json.RawMessage) (ToolCallResult, error)
    GetContext(ctx context.Context) (AppContext, error)
    CreateCheckpoint(ctx context.Context, taskID string, label string) (*CheckpointHandle, error)
    RollbackCheckpoint(ctx context.Context, handle CheckpointHandle) (RollbackResult, error)
    CapturePreview(ctx context.Context, stage string) (*PreviewFrame, error)
    AbortTask(ctx context.Context, taskID string) error
    ShutdownIdle(ctx context.Context) error
}
```

---

## 6. 两层协议规范（Two-Layer Protocol Specification）

### 6.1 Layer 1：统一外部 MCP 工具面（面向 Manus / WorkBuddy / 豆包 / Claude Desktop / 本地 CLI）

为兼顾「向后兼容」「低 Token 消耗」与「不同桌面 AI 客户端能力差异」，Hub 对外暴露三组清晰工具：

1. **既有浏览器工具组（100% 保持原名与原 Schema 不变）**：
   - `browser_session_start` / `browser_session_end` 及现有 15 个 `browser_*` 工具。
2. **通用桌面应用控制面元工具（始终常驻暴露，共 6 个）**：
   - `app_list`：返回当前已启用且本机可用的桌面应用列表、当前操作系统前台应用（来自 `VoiceInput.app` 的 `activeTargetAppBundleId`）、各应用的健康状态、撤销等级（`undoTier`）与预览能力。
   - `app_session_start({ app_id, goal, client_name })`：
     - 校验目标应用已启用且在线（必要时按需拉起下游 MCP）；
     - 锁定全局单任务锁与单一 `targetAppId` 作用域；
     - 自动唤醒 `VoiceInput.app` 全局悬浮窗（展示「`<client_name>` 正在操控 `<displayName>`」）；
     - 若支持 Tier-1 / Tier-2 撤销，自动调用 `CreateCheckpoint`；若支持预览，自动抓取 `before` 预览帧；
     - 返回 `{ task_id, session_id, app_context, available_tools, undo_tier, checkpoint_id }`，并发送 `notifications/tools/list_changed`。
   - `app_get_context({ session_id, app_id? })`：实时刷新目标应用当前文档名、选中图层/对象/时间轴位置。
   - `app_call_tool({ session_id, app_id, tool_name, arguments, intent })`：
     - *[建议决策 · 跨客户端兜底路由]* 鉴于部分桌面 AI 客户端（如部分版本的豆包、WorkBuddy 或旧版客户端）在会话中途不会响应 `notifications/tools/list_changed` 动态重拉工具表，`app_call_tool` 作为**始终可用的通用调用兜底**，直接按 `app_session_start` 返回的 `available_tools` 列表调度任意已启用应用的受控工具，并同样完整经过 Per-App 白名单、Way-A 确认闸门与事件流审计。
   - `app_session_end({ session_id, summary })`：抓取 `after` 预览帧推给悬浮窗，释放任务锁，**在浮窗保留「一键撤销」与「前后对比预览」卡片直至用户关闭或开始下一轮任务**。
   - `app_rollback({ session_id, checkpoint_id })`：允许用户或 Agent 触发整轮回滚（无论是外部 AI 调用还是用户在浮窗点击「一键撤销」，只要驱动检测到 AI 完成后存在新的人工编辑，均需弹窗确认避免静默抹掉人工成果；无后续人工编辑时浮窗点击直通执行）。
3. **直出命名空间工具（`<app_id>__<tool_name>`）**：
   - 对于在「应用控制中心」中勾选启用的应用（以及当前活跃会话的应用），Hub 同时把裁剪后的白名单工具按 `<app_id>__<tool_name>`（如 `blender__get_scene_info`、`blender__execute_blender_code`、`photoshop__apply_adjustment`）直接暴露在 `tools/list` 中，让支持标准工具发现的 Claude Code、Codex、Manus、Cursor 获得一等 Schema 校验体验。为防止工具总数膨胀，*[建议决策]* Hub 对静态直出工具施加 **40 个工具软上限**（超出时仅静态直出“当前前台应用 + 最近使用应用”，其余全部可通过 `app_session_start` + `app_call_tool` 访问）。

### 6.2 Layer 2：VoiceInput App Control Extension Contract v1（面向薄插件与第三方开发者）

任何第三方软件或我们自研的薄插件，只要实现标准 MCP 协议即可被 Hub 代理；若希望在 VoiceInput 浮窗中解锁一等的**选中态感知、原生一键撤销、实时对比预览与精准风险确认**，只需在自身 MCP 工具集或本地 WS 协议中额外实现以下 4 个约定工具与 2 个可选注解（均采用 `vi_` 前缀，全部可选，缺项自动降级）：

| 约定名称 | 方向 / 类型 | 请求参数 | 返回负载 | 缺失时的降级行为 |
| :--- | :--- | :--- | :--- | :--- |
| `vi_get_context` | Hub → 插件 | `{}` | `{ documentName, documentPathHash, selectionSummary, dirtyState, extra }` | 仅使用 macOS 前台应用名与窗口标题 |
| `vi_checkpoint_create` | Hub → 插件 | `{ taskId, label }` | `{ checkpointId, tier: "tier1_native_transaction", createdAt }` | 降级为 Hub Tier-2 外挂快照或 Tier-3 手动提示 |
| `vi_checkpoint_rollback` | Hub → 插件 | `{ checkpointId }` | `{ ok, verifiedStateSummary, durationMs }` | 降级为 Hub Tier-2 还原或隐藏一键撤销按钮 |
| `vi_capture_preview` | Hub → 插件 | `{ stage, maxWidth, maxBytes }` | `{ mimeType, base64Data, width, height, bytes }` | 降级为 Hub 专用渲染钩子或文本变更摘要 |

**工具元数据扩展注解**（写在标准 MCP `Tool.annotations` 或 `_meta` 中）：
- `x-voiceinput-risk`: `"low" | "medium" | "high"` — 标注为 `high` 时，Hub 强制触发 Way-A 悬浮确认卡；
- `x-voiceinput-impact`: 面向普通用户的简短中文影响说明（如“将覆盖保存当前 PSD 源文件”），直接渲染在确认卡片上。

**本地薄插件传输契约（`PluginAppDriver`）**：
- 复用现有 `BrowserBridge/internal/gateway` 的本地通信与安全机制：监听 `127.0.0.1` 既有端口池（`19210–19212`）的独立路径 `/ws/app-plugin`（以及 macOS UDS `bridge/plugin.sock`），首次连接采用同样的 **6 位配对码 + 本地配对 Token** 鉴权，单帧上限严格控制在 **≤ 800 KB**，所有信封携带 `protocolVersion: "1.0"`。

---

## 7. 三级撤销与实时预览引擎（3-Tier Undo & Preview Engine）

### 7.1 三级撤销行为矩阵与原子性保障

**一键撤销覆盖边界与护栏**（*[建议决策]*）：
- **保证覆盖范围**：当前活跃文档/场景/时间轴内的编辑状态（Blender 场景对象/材质/灯光/机位与世界环境、Photoshop 当前文档图层/调色/选区历史状态、达芬奇当前激活时间轴剪辑与调色状态）。
- **明确不承诺覆盖的外部副作用（一律走前置 Way-A 确认）**：向磁盘外部导出的新文件或覆盖写入已有外部文件、外部链接资产本体改动、以及达芬奇工程级媒体池/项目删除。这类动作不属于单轮快照覆盖范围，因此由 §4.2 强制在执行前暂停弹窗确认，绝不向用户虚报“可一键撤销”。
- **任务期人工并发编辑与回滚防误抹**：*[建议决策]* 语音任务执行期间，浮窗提示「AI 正在修改当前文档，建议暂缓手动编辑」；任务结束时记录 `postTaskStateId`（如 Photoshop `activeHistoryState.id`、Blender 场景哈希、达芬奇时间轴指纹）。用户稍后点击「一键撤销」时，若检测到状态与 `postTaskStateId` 不一致（说明用户随后做了手动调整），浮窗先弹出二次确认「检测到你在 AI 完成后手动修改过文档，是否连同你的修改一并回退？」，绝不静默覆盖人工劳动。
- **快照创建失败 / 超预算处理策略**：*[建议决策]* 若任务启动时因工程体积超过 500 MB 快照预算、磁盘空间不足或宿主拒绝创建历史点导致 Tier-1/Tier-2 Checkpoint 失败，Hub **默认暂停启动任务**，在浮窗弹出清晰提示卡片让用户二选一：**「取消任务」** 或 **「无一键撤销继续（降级为本轮手动 ⌘Z）」**，绝不静默跳过保护。

| 等级 | 典型适用软件 | 任务前动作 | 一键撤销动作 | 还原校验与防污染护栏 |
| :--- | :--- | :--- | :--- | :--- |
| **Tier 1：插件原生历史事务** | Adobe Photoshop（UXP 插件）、未来实现扩展协议的第三方软件 | 调用 `vi_checkpoint_create`，记录当前文档 ID 与前置 `activeHistoryState.id`（每步原子编辑在各自短 `executeAsModal` + `suspendHistory` 中执行，避免跨多轮 LLM 思考长时间锁死 Photoshop 模态窗口） | 调用 `vi_checkpoint_rollback` 一步切回前置 `HistoryState`（不产生磁盘副本） | 若用户已切换/关闭文档返回 `DOCUMENT_CHANGED`；若任务后存在人工改动先二次确认；回滚后校验历史状态 ID 匹配 |
| **Tier 2：Hub 外挂工程快照** | Blender（`.blend` 快照）、达芬奇 Studio（时间轴副本） | Blender：`save_as_mainfile(copy=True)` 至受控快照目录（`0700`）；达芬奇：复制当前时间轴为带时间戳的备份副本 | Blender：`open_mainfile` 载入快照后**立即恢复原 `bpy.data.filepath` 与脏标志**；达芬奇：切回备份时间轴并将 AI 修改版重命名为 `[已撤销]` 供兜底 | 回滚后自动复查场景对象列表 / 当前激活时间轴名确认一致；严禁覆盖用户原文件路径指向 `/tmp` |
| **Tier 3：诚实降级** | 未配置快照钩子的通用外部 MCP（如部分社区 MCP） | 不创建伪快照，在浮窗顶部展示灰色胶囊「手动撤销模式」 | 禁用一键撤销按钮，提示用户直接在宿主软件中按 `⌘Z` 撤销 | 绝不展示不可用的“一键撤销”误导用户 |

### 7.2 临时快照目录管理与清理

- 所有 Tier-2 临时快照统一落盘在 `~/Library/Application Support/VoiceInput/bridge/checkpoints/<taskId>/`（目录权限 `0700`，文件权限 `0600`）。
- **容量与生命周期护栏**：*[建议决策]* 快照保留策略为 **最近 10 轮任务、单目录总上限 500 MB、最长保留 24 小时**；超限时按 LRU 清理最旧已完成任务的快照（绝不删除当前活跃任务或最新待复核任务的快照）。

### 7.3 实时预览与前后对比（Before / After Preview）

- **自动抓帧时机**：
  - `before`：任务启动并创建 Checkpoint 后立即抓取；
  - `live`（可选）：每当发生一次写操作且距上次抓帧 ≥ 2 秒时，由支持快速预览的驱动异步推送一张缩略图（如 Photoshop 缩略图或 Blender `look` 截图）；
  - `after`：任务完成（`done`）时抓取；
  - `after_rollback`：用户点击一键撤销后抓取，给用户即时视觉确认。
- **体积与性能护栏**：预览图统一压缩为宽 **≤ 800 px**、体积 **≤ 600 KB** 的 PNG/JPEG；仅驻留任务期内存，任务归档或新任务开始后立即释放旧帧。
- **浮窗交互**：任务完成后，悬浮面板内置轻量「操作前 / 操作后」切换按钮（支持按住对比），下方紧贴醒目的 **「↩ 一键撤销本轮改动」** 与 **「保留并继续追问」** 两个操作按钮。

---

## 8. 共享前端 `VoiceControlUI` 与 `VoiceInput.app` 全局悬浮面板

### 8.1 从 `BrowserExtension` 抽离共享前端包

目前 `BrowserExtension/src/shared/ui/PanelApp.tsx` 已通过 14 个方法的 `PanelClientBridge` 实现高度解耦。本设计将其抽离为 Monorepo 共享包 **`Packages/VoiceControlUI/`**（TypeScript 5.8 + React 19 + Vite），按以下边界改造：

- **通用化接口 `ControlPanelBridge`**（取代浏览器专属的 `PanelClientBridge`）：
  - 将 `getCurrentTab()` 泛化为 `getActiveTarget(): Promise<ActiveTargetContext>`（包含 `appId`、`displayName`、`scopeLabel`、`undoTier`、`supportsPreview`、`isExternalClientActive`、`externalClientName`）；
  - 新增 3 个通用方法：`rollbackCheckpoint(checkpointId)`、`getPreviews(taskId)`、`selectTargetApp(appId)`；
  - `SettingsDrawer` 拆分为「通用区（语音自动发送、连接状态、Agent 选择）」+「宿主插槽（浏览器插槽渲染站点黑白名单，桌面浮窗插槽渲染应用开关与风险提示）」。
- **零漂移多宿主复用**：
  - `BrowserExtension` 通过 `pnpm` workspace 依赖 `Packages/VoiceControlUI/`，继续零回归构建 Chrome / Safari / Firefox 三端；
  - `VoiceInput.app` 将 `Packages/VoiceControlUI/` 的离线静态构建产物打入 `VoiceInput.app/Contents/Resources/VoiceControlUI/`，由原生 `WKWebView` 离线加载（严格 CSP：`default-src 'self' data: 'unsafe-inline'`，禁止任何外网请求）；
  - Photoshop UXP 插件（可选停靠模式）直接打包同一份构建产物装入 `<webview>`。

### 8.2 `VoiceInput.app` 全局不抢焦点悬浮窗（`AppControlHUDController`）

基于既有 `App/DynamicIsland/DynamicIslandController.swift` 的 `NonActivatingIslandPanel` 机制扩展，新增独立的 `AppControlHUDController.swift`（不干扰日常听写时的灵动岛）：

1. **窗口形态与双态切换**：
   - **紧凑监控态（默认自动弹出形态，340 × 64 px）**：贴靠屏幕右上角或当前宿主应用窗口右边缘，显示目标应用图标、执行中摘要（如“正在为金属球体布置冷色三点灯光…”）、实时脉冲状态点、醒目 **「■ 停止」** 按钮与「展开详情」按钮。
   - **完整控制抽屉态（360 × 560 px，支持左边缘拖拽调宽 320–480 px）**：完整渲染 `VoiceControlUI`，包含步骤时间线、可折叠 MCP 工具详情、Before/After 预览对比卡片、高风险确认卡、一键撤销按钮与语音输入框。
2. **精准不抢焦点策略（Anti-Focus-Stealing）**：
   - `NSPanel` 配置 `styleMask: [.borderless, .nonactivatingPanel]`、`level: .floating`、`collectionBehavior: [.canJoinAllSpaces, .fullScreenAuxiliary, .ignoresCycle]`；
   - **默认 `canBecomeKey = false`**：点击「停止」「确认执行」「跳过」「一键撤销」「切换前后预览」均不抢夺 Blender / 达芬奇 / Photoshop 的键盘焦点；
   - **按需临时获焦**：仅当用户点击抽屉内文本输入框或按下专属“语音控制面板热键”（*[建议决策]* 默认 `⌥⇧Space`，可自定义，与普通听写 `⌥ Space` 区分）时，面板短暂允许 `canBecomeKey = true`；提交指令或按 `Esc` 后立即交还焦点给原宿主应用。
3. **自动唤醒与关闭规则**：
   - **入口 A（浮窗直接发令）**：用户在已启用的桌面软件前台按下 `⌥⇧Space`（或在菜单栏点击「语音控制当前应用」），抽屉展开并自动锁定当前前台 `appId` 开始本地语音聆听；
   - **入口 B（外部桌面 AI 驱动）**：当 Manus / WorkBuddy / 豆包 等通过统一 MCP 调用 `app_session_start` 时，Hub 经本地 UDS 通知 `VoiceInput.app` **自动弹出紧凑监控态浮窗**；若遇到高风险确认卡或任务完成出预览图时，自动温和展开至完整态（用户可随时一键折叠）。

---

## 9. 非程序员零门槛设置与「一键接入 AI 客户端」（Zero-Config UX）

**分发与安装前置模型（已确认）**：
- 用户始终先安装 `VoiceInput.app`，**MCP 服务不单独拆包分发**——VoiceInput 自研的统一 Hub 二进制（`Contents/Helpers/voiceinput-bridge`）、离线共享面板资源（`Contents/Resources/VoiceControlUI/`）与自研 Photoshop UXP 插件包（`Contents/Resources/Plugins/photoshop-uxp/`）均随 `VoiceInput.app` 主包一并分发、签名与更新。
- 用户在 `VoiceInput.app` 内的 **「应用控制」** 引导与设置页浏览可控制的软件介绍后，点击某款软件的「安装 / 启用」开关即可原地完成部署：
  - **自研适配（浏览器 / Photoshop）**：直接调用主包内置插件/安装器完成安装与配对；
  - **宿主原生 MCP（达芬奇 Studio 21.1 / Sketch）**：无需额外下载，直接一键连入并给出极简 2 步开关引导；
  - **第三方社区 MCP（如 Blender `blender-mcp`）**：主包保持轻量不预打第三方 Python 运行时；用户首次点击「启用 Blender」时，由 `VoiceInput.app` 在后台按锁定版本清单（含 SHA-256 校验）自动拉取轻量 `uv` 运行时与 pinned `blender-mcp` 到应用私有目录 `~/Library/Application Support/VoiceInput/runtimes/`，并一键安装 Blender 侧插件（全程零终端，首次启用需联网）。

### 9.1 方案 1：双 MCP 入口职责划分（已确认）

为保持模块边界清晰、互不耦合，VoiceInput 对外延续**双职责独立 MCP 入口**，**绝不新建第 3 个 MCP**：

| MCP 入口（推荐键名） | 二进制与主包路径 | 职责边界 | 本次改造范围 |
| :--- | :--- | :--- | :--- |
| **`voiceinput-control`**<br>（兼容老键名 `voiceinput-browser`） | `VoiceInput.app/Contents/Helpers/voiceinput-bridge`<br>（Go 1.26，支持 `mcp-stdio` 与 Streamable HTTP `/mcp`） | **操控外部软件（统一 App Control Hub）**：同时承载 Chrome/Safari/Firefox 浏览器自动化（既有 `browser_*` 工具）与全部桌面创意软件（`app_*` 控制面 + Blender/达芬奇/Photoshop/Sketch/Figma 工具）。 | **原地扩展演进**：保留全部既有 `browser_*` 工具 100% 兼容；在 `project.yml` 补齐随 `VoiceInput.app` 打包至 `Contents/Helpers/voiceinput-bridge` 并由主应用托管拉起单例 `daemon`；`GetMCPConfig()` 默认导出键名升级为 `voiceinput-control`（老用户原有 `voiceinput-browser` 配置因指向同一二进制无缝生效）。 |
| **`voiceinput-voice`**<br>（既有 `voiceinput-mcp`） | `VoiceInput.app/Contents/MacOS/voiceinput-mcp`<br>（Swift 6，经本地 UDS `mcp.sock` 通信） | **操控 VoiceInput 自身能力**：对外提供语音听写、文本润色、历史记录与个人词库管理（既有 7 个工具 + 4 个资源）。 | **保持原样零耦合**：路径、协议与打包方式完全不动，用户按需选用。 |

### 9.2 客户端标准配置规范（由「一键接入」自动生成）

普通用户无需手写以下配置，点击「一键接入我的 AI 助手」即由 Hub 自动备份原配置并原子写入；未公开本地配置文件路径的客户端则弹出「一键复制」极简引导卡。

1. **标准 JSON MCP 客户端（推荐 `stdio` 模式）**
   适用于 **Claude Desktop**（`~/Library/Application Support/Claude/claude_desktop_config.json`）、**Cursor**（`~/.cursor/mcp.json`）以及支持标准 JSON MCP 导入的桌面 AI 客户端（如 **Manus Studio / WorkBuddy / 豆包桌面端**）。`mcp-stdio` 垫片会自动发现或拉起全机单例 `daemon`，无需硬编码端口号或粘贴 Bearer Token：

```json
{
  "mcpServers": {
    "voiceinput-control": {
      "command": "/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge",
      "args": ["mcp-stdio"]
    },
    "voiceinput-voice": {
      "command": "/Applications/VoiceInput.app/Contents/MacOS/voiceinput-mcp",
      "args": []
    }
  }
}
```

> 日常仅需操控浏览器与桌面软件时，只配置 `voiceinput-control` 一条即可；`voiceinput-voice` 按需选配。

2. **Streamable HTTP 模式（仅支持填写 URL + Header 的桌面 AI 客户端）**
   适用于仅提供 HTTP MCP 表单的桌面客户端；只要 `VoiceInput.app` 运行并托管 `voiceinput-bridge daemon`，本机端口池（`19210–19212`，由 App 自动带出当前真实监听端口）即持续可用：

```json
{
  "mcpServers": {
    "voiceinput-control": {
      "type": "streamable-http",
      "url": "http://127.0.0.1:19210/mcp",
      "headers": {
        "Authorization": "Bearer <VoiceInput 生成的本地 ExternalMCPToken>"
      }
    }
  }
}
```

3. **Claude Code CLI**

```bash
claude mcp add --scope user voiceinput-control -- \
  /Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge mcp-stdio

# 可选：按需同时接入 VoiceInput 自身语音/词库 MCP
claude mcp add --scope user voiceinput-voice -- \
  /Applications/VoiceInput.app/Contents/MacOS/voiceinput-mcp
```

4. **Codex CLI（`~/.codex/config.toml`）**

```toml
[mcp_servers.voiceinput-control]
command = "/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge"
args = ["mcp-stdio"]

# 可选：按需同时接入 VoiceInput 自身语音/词库 MCP
[mcp_servers.voiceinput-voice]
command = "/Applications/VoiceInput.app/Contents/MacOS/voiceinput-mcp"
args = []
```

### 9.3 设置页交互与「一键接入」流程

在 `VoiceInput.app` 偏好设置中新增 **「应用控制」** 标签页，整页绝不出现“JSON”“端口号”“stdio”“uvx”等技术术语（高级排错区折叠隐藏）：

1. **应用卡片列表（自动探测 + 一键开关）**：
   - 自动扫描 `/Applications` 与常见用户目录，展示应用状态卡片：
     - **浏览器（Chrome / Safari / Firefox）** — 跳转/状态联动既有插件；
     - **Blender** — 自动检测版本（如 `已检测到 Blender 5.3.1`），开启开关后自动完成社区 `blender-mcp` 环境就绪探测与健康校验（无需用户手动输入命令）；
     - **达芬奇（DaVinci Resolve）** — 自动检测安装版与 Studio / Free 版本；若为 Studio 21.1+，引导用户勾选「文件 → Setup AI Assistants」后一键连通；若检测到免费版，清晰说明官方原生 MCP 仅限 Studio 版，不报晦涩错误；
     - **Adobe Photoshop** — 检测本机 Photoshop 版本，提供「一键安装 / 打开 UXP 桥接插件」按钮与连接状态灯；
     - **Sketch / Figma（标准 MCP 目录）** — 一键开启代理，附 2 步图文引导；
     - **高级：添加其他支持 MCP 的软件**（折叠入口，面向极客用户导入任意外部 stdio/HTTP MCP）。
2. **「一键连接我的 AI 助手」配置器（`One-Click Configurator`）**：
   - 自动扫描本机已安装的桌面 AI 客户端（Claude Desktop、Cursor、Codex、Claude Code，以及 Manus Studio / WorkBuddy / DoubaoWork 等支持本地配置文件的客户端）；
   - 点击 **「一键接入」** 时，Hub 执行严格的原子写入流程：
     1. 先备份原配置文件为 `<file>.voiceinput.bak`（若已存在初始备份则保留原始备份不覆盖）；
     2. 解析并仅插入/更新 `mcpServers.voiceinput`（指向 `VoiceInput.app/Contents/Helpers/voiceinput-bridge mcp-stdio`），绝不触碰用户的其他 MCP 配置；
     3. 写入后自动执行一次本地 `initialize` + `tools/list` 冒烟探活，界面亮起绿灯「已就绪」；
   - 提供对称的 **「断开并恢复原配置」** 按钮；
   - 对暂未公开本地配置文件路径或使用加密数据库存储 MCP 设置的客户端，点击后弹出极简引导卡（仅含「复制连接路径」一键按钮与 3 步截图指引），杜绝报错崩溃。

---

## 10. Agent Bridge 演进与实测避坑规范

基于 `BrowserBridge/internal/agent/` 现有架构以及本次 **Blender 5.3.1 Spike 实测踩出的真实坑**，对 `AgentAdapter` 制定以下硬性工程规范：

1. **按应用动态生成系统提示词（Per-App System Prompt）**：
   - 不再硬编码 `DefaultBrowserSystemPrompt`，改为按 `targetAppId` 注入对应安全与操作提示词（例如对 Blender 注入 Blender 5.x API 注意事项与视觉自检提示；对达芬奇注入非破坏性剪辑规范；对所有应用统一保留防 Prompt Injection 红线与简洁中文汇报规范）。
2. **Codex CLI `0.180+` 隔离配置硬性修正（Spike 实测必改项）**：
   - **保留用户模型与传输配置**：隔离 `CODEX_HOME/config.toml` 时，必须从用户 `~/.codex/config.toml` 中安全继承 `model`、`model_provider` 与 `model_providers`（仅剥离无关 `mcp_servers`、仅挂载本次任务的 Hub MCP），严禁生成丢失 `model_providers` 的裸配置，避免回退默认端点触发长达 120 秒的 WebSockets 重试超时；
   - **WebSockets 超时保护**：*[建议决策]* 若探测到代理环境下 WS 建连超时，在隔离配置中支持自动降级为 HTTPS 传输，将首工具调用延迟从实测的 ~127 秒压回正常推理延迟（5–15 秒）；
   - **显式下放 MCP 审批权给 Hub**：在隔离 `config.toml` 中必须为每个 Hub 暴露的工具显式生成 `[mcp_servers.<name>.tools.<tool>] approval_mode = "approve"`（Spike 实测证明 Codex `0.180+` 在 `approval_policy = "never"` 下会直接拒绝未标记 `approval_mode = "approve"` 的 MCP 工具调用），由 VoiceInput Hub 的 Way-A 悬浮确认卡统一担任最终审批守门人。
3. **Claude Code 适配器**：
   - 保持 `--strict-mcp-config --mcp-config <ephemeral.json> --tools ""` 在隔离空工作目录中运行；增强探针检测 `claude auth status`，未登录时向面板返回结构化引导码 `AGENT_NOT_LOGGED_IN`（而非原始报错文本）。
4. **未来编排器预留位**：
   - `agent.Adapter` 接口保持稳定，后续二期接入 **Manus Open API 反向派单** 或 **可选云端/本地模型 API 轻量编排器** 时，只需新增一个 `Adapter` 实现并注册进可用 Agent 列表，Hub 协议与 `VoiceControlUI` 零改动。

---

## 11. 首批三个样板应用详细规格（Reference Adapters）

### 11.1 样板 1：Blender 5.x（本地立即可实机验收样板）

- **驱动类型**：`ExternalMCPProxyDriver`（封装社区 `blender-mcp` / `ahujasid/mcp-for-blender`）。
- **零门槛托管策略**：
  - 优先复用用户已在 Blender 中启用的 `blender-mcp` 插件（默认探活 `127.0.0.1:9876`）；
  - 若在干净非程序员 Mac 上检测到已安装 Blender 但缺少运行时或插件，用户在 `VoiceInput.app`「应用控制」页点击「安装并启用 Blender」后，由 App 后台自动拉取锁定版本的私有 `uv` + pinned `blender-mcp`（带 SHA-256 校验，落盘至 `~/Library/Application Support/VoiceInput/runtimes/`）并一键完成 Blender 插件安装与探活，全程零终端命令。
- **工具白名单与安全策略**：仅暴露 `get_addon_status`、`get_scene_info`、`execute_blender_code`、`look`、`viewport_capture`、`viewport_latest`；强制注入 `BLENDER_MCP_SAFE_MODE=1`、`BLENDER_MCP_DISABLE_TELEMETRY=1`。
- **Tier-2 一键撤销（防路径污染护栏）**：
  - 任务前：记录当前 `orig_path = bpy.data.filepath` 与 `orig_dirty = bpy.data.is_dirty`，执行 `bpy.ops.wm.save_as_mainfile(filepath=ckpt_path, copy=True)`（Spike 实测 ~100 ms）；
  - 回滚时：执行 `bpy.ops.wm.open_mainfile(filepath=ckpt_path)`（Spike 实测 ~21 ms），并**立刻检查并恢复原工程文件路径关联**（通过 `bpy.ops.wm.save_as_mainfile` 策略或在回滚前若原文件已存在且未脏则直接重载原路径、若原文件有未保存改动则通过 Python 清理指向 `/tmp` 的 `filepath` 防止 `⌘S` 误写临时目录，并在浮窗提示“已还原至语音操作前的状态”）。
- **预览策略**：调用 EEVEE 800×450 轻量渲染（16 samples，Spike 实测热渲染 223 ms）或 `look` 视口截屏生成 `before` / `after` 对比图。

### 11.2 样板 2：达芬奇 DaVinci Resolve Studio 21.1（官方原生 MCP 零插件样板）

- **驱动类型**：`ExternalMCPProxyDriver`（直连达芬奇 Studio 21.1+ 官方原生 MCP 服务，无需开发与维护 Electron Workflow Integration 插件）。
- **版本探测与诚实降级**：探测 `/Applications/DaVinci Resolve/` 版本与原生 MCP 可达性；若用户运行免费版或低于 21.1 版本，设置卡片明确标注“官方语音控制需 DaVinci Resolve Studio 21.1 及以上版本（并在菜单勾选 File → Setup AI Assistants）”。
- **工具白名单与安全策略**：过滤掉覆盖导出或删除整个工程的高危工具至 Way-A 确认闸门；常规打标（Marker）、剪辑切分、调色节点调整、新建时间轴自动放行。
- **Tier-2 一键撤销（自动时间轴副本策略）**：
  - 任务前：记录当前活跃时间轴名称 `T_orig`，调用原生 MCP 复制时间轴为 `"<T_orig> [VoiceInput Backup HH:MM:SS]"` 作为不可变恢复点；
  - 一键撤销时：切换回备份时间轴（或将备份时间轴内容复原为活跃时间轴），并将被撤销的 AI 编辑版标记为 `[VoiceInput 已撤销]`，确保创作者绝不丢帧。
- **预览策略**：优先获取当前播放头静帧（Still/Frame grab，压缩至 ≤ 600 KB）；若官方 MCP 版本暂不返回静帧图像，则优雅降级为**结构化时间轴变更摘要**（新增剪辑段数、色轮/节点改动列表、Marker 列表）。

### 11.3 样板 3：Adobe Photoshop（UXP 薄插件 + 扩展协议完整示范）

- **驱动类型**：`PluginAppDriver` + 极薄 UXP 插件 `AppAdapters/photoshop-uxp/`。
- **为什么必须走薄插件**：Photoshop 暂无稳定官方原生 MCP，且创作调色/多图层修改高度依赖原生历史事务合并与画布选中态读取。
- **完整 Layer-2 扩展协议实现**：
  - `vi_get_context`：读取当前激活文档名、尺寸、色彩模式、选中图层列表、是否存在选区及未保存状态；
  - **Tier-1 一键撤销**：*[建议决策]* 鉴于 Photoshop UXP `core.executeAsModal` 不宜跨多轮 LLM 网络往返长时间独占模态锁，采用「`vi_checkpoint_create` 记录前置 `activeHistoryState.id` + 单次批量/单步工具调用内部使用短 `executeAsModal` 与 `suspendHistory`」的混合事务模型：浮窗点击「一键撤销」通过 `vi_checkpoint_rollback` 一步跳回前置 `HistoryState`（毫秒级整轮还原）；任务结束记录 `postTaskHistoryStateId`，若用户后续手动编辑过则弹窗确认防误抹；
  - `vi_capture_preview`：调用 UXP `imaging.getPixels` / 轻量合层缩略图编码为宽 ≤ 800 px 的 JPEG（≤ 600 KB）回传浮窗；
  - 核心原子工具集（v1 精选高信噪比 10–12 个工具）：获取文档与图层树、新建/调整调色图层（Curves / Color Balance / LUT / Hue-Saturation）、创建文字/形状图层、滤镜（高斯模糊/锐化）、裁切与尺寸调整、选区操作、智能对象/图层混合模式与不透明度、安全导出副本（覆盖原路径需 Way-A 确认）。
- **面板形态**：默认由 VoiceInput 全局悬浮窗统一承载（零重复 UI），同时在 UXP 插件 manifest 中提供可选 `<webview>` 停靠面板，直接加载 `Packages/VoiceControlUI/` 同一份构建产物。

### 11.4 通用标准 MCP 目录（开箱扩展）

通过内置的 `catalog.v1.json` 声明式注册表，无需改 Go 代码即可扩展支持：
- **Sketch**：对接 Sketch 官方原生 MCP（Tier-3 默认，后续可按需加文档备份钩子）；
- **Figma**：对接 Figma 官方 MCP 及社区写入型插件 MCP；
- **用户自定义 MCP**：高级用户可在设置折叠区添加任意符合 MCP 规范的本地 stdio / HTTP 服务，默认受 Way-A 写入确认保护。

---

## 12. 决策归属与留给构建者的空间（Decisions & Builder Latitude）

### 12.1 已由产品负责人确认的决策

- 采用 **路线 A**：演进现有 `voiceinput-bridge` 为统一 `App Control Hub`，不另起炉灶重写 MCP Server，保持 v1 不自建重型 LLM Agent；
- 协议采用 **两层模型**：100% 兼容标准 MCP + 轻量 VoiceInput 扩展约定（上下文、三级撤销、预览、风险标注）；
- UI 采用 **统一抽离复用**：复用现有浏览器插件的 `PanelApp` 为共享组件，优先由 VoiceInput 全局悬浮窗统一覆盖，重点软件按需内嵌；
- 面向非程序员兼容 **Manus、WorkBuddy、豆包、Claude Desktop** 等桌面 AI 客户端，隐藏 MCP / JSON / 端口复杂度；
- **随主应用统一分发模型**：MCP 不独立分发，假定用户先安装 `VoiceInput.app`，自研 Hub 二进制与薄插件随主包一起分发，用户在 App 内「应用控制」介绍页点击即可一键安装/启用各软件 MCP（第三方社区 MCP 运行时按需自动拉取至私有目录，保持主包轻量且零终端操作）；
- **方案 1 双 MCP 入口职责划分**：在现有 `voiceinput-bridge`（Go）上原地演进统一的外部软件控制 Hub MCP（默认推荐键名 `voiceinput-control`，完全向下兼容老键名 `voiceinput-browser`），不新建第 3 个 MCP；既有 `voiceinput-mcp`（Swift）保持独立专注 VoiceInput 自身听写/词库/历史，两者零耦合；
- 首批交付范围定为：**统一 Hub + 共享 `VoiceControlUI` 与全局悬浮窗 + Blender / 达芬奇 Studio 21.1 / Photoshop 三个样板（外加 Sketch/Figma 通用目录）**。

### 12.2 本文档提出的建议工程决策（标记供审阅确认）

1. 下游外部 stdio MCP 进程采用**按需懒加载 + 5 分钟空闲自动回收**，确保待机内存守住 ≤ 30 MB；
2. 统一 MCP 工具面同时提供**直出命名空间工具（软上限 40 个）+ `app_call_tool` 兜底路由**，兼容不支持动态工具刷新的桌面 AI 客户端；
3. Tier-2 临时快照采用 **最近 10 轮 / 上限 500 MB / 24 小时 LRU 自动清理**；
4. macOS 全局浮窗默认呼出快捷键为 `⌥⇧Space`（区别于听写热键 `⌥ Space`），且仅在用户点进输入框时临时允许获焦；
5. Codex 隔离配置自动继承用户 `model`/`model_providers`、规避 WS 超时并显式设置 `approval_mode = "approve"` 将审批权收口给 Hub；
6. **撤销范围与防误抹边界**：一键撤销覆盖文档内场景/图层/时间轴状态，磁盘外部导出与工程级删除强制前置 Way-A 确认；检测到 AI 完成后有人工编辑时回滚前二次确认；快照超预算/失败时暂停弹窗由用户决定取消或降级手动撤销；
7. **Hub 独立破坏性脚本预检**：即便开启下游 `BLENDER_MCP_SAFE_MODE=1`，Hub 仍对覆盖保存/清空场景脚本做独立预检并触发 Way-A 确认；
8. **Stop 语义与 Photoshop 事务模型**：≤ 500 ms Stop 保证中止 Hub 与 Agent 调度，若有单步宿主同步操作在途则进入 `stopping_host_op` 等待最多 10 秒后再解锁回滚；Photoshop 采用“记录前置 `HistoryState.id` + 单步短模态 `suspendHistory`”替代长时模态锁；
9. **v1 单轮严格锁定单应用**：每轮会话仅绑定 1 个 `targetAppId` 与 1 个 `checkpointId`，跨软件工作流拆成先后两轮各自独立一键撤销，单轮跨应用联合回滚留待 v2。

### 12.3 明确留给构建者决定的实现细节

- `BrowserBridge/internal/appdriver/`、`checkpoint/`、`configurator/` 内部子包与文件拆分粒度；
- `Packages/VoiceControlUI/` 的具体 Vite / pnpm workspace 打包配置与 CSS token 组织方式；
- `AppControlHUDController.swift` 中窗口贴边定位动画曲线与多显示器坐标细节；
- `AppAdapters/photoshop-uxp/` 的具体打包脚本与 UXP manifest 图标/版本号细节；
- 各阶段单元测试、Mock 驱动与 CI 集成测试辅助夹具的具体命名。

---

## 13. 分阶段交付里程碑与验收标准（Milestones & Acceptance Criteria）

| 阶段 | 核心交付内容 | 硬性验收标准 |
| :--- | :--- | :--- |
| **Phase 0：底座泛化与 UI 抽离** | 1. `BrowserBridge` 引入 `AppDriver`、`AppRegistry`、`PolicyEngine` 与 `BrowserAppDriver` 包装层；<br>2. 将 `BrowserExtension/src/shared/ui/` 抽离为 `Packages/VoiceControlUI/` 并完成 workspace 接线。 | 既有 Chrome / Safari / Firefox 扩展全量单测与 10/10 真实 P2P 测试 **100% 通过零回归**；Hub 待机 RSS ≤ 30 MB。 |
| **Phase 1：Blender 实机闭环 + 全局悬浮窗 + 一键接入** | 1. 实现 `ExternalMCPProxyDriver`、`CheckpointManager`（Tier-2）与 Blender 策略档；<br>2. 修复 Codex/Claude 隔离沙箱配置（继承 `model_providers` + `approval_mode`）；<br>3. `VoiceInput.app` 上线不抢焦点 `WKWebView` 全局浮窗与「应用控制」设置页（含一键接入 AI 客户端配置器）。 | 在本机实测：对 Blender 5.3.1 语音下达复合建景指令 → 浮窗实时展示步骤与前后 EEVEE 预览 → 点击一键撤销 ≤ 500 ms 精确还原场景且不污染 `.blend` 路径；同时验证从 Manus/Codex 经单一 MCP 入口触发自动弹浮窗与 ≤ 500 ms 急停；`make preflight` 全绿无明文日志违规。 |
| **Phase 2：达芬奇 Studio 21.1 + 通用 MCP 目录** | 1. 接入达芬奇 Studio 21.1 原生 MCP 驱动与自动时间轴副本撤销策略；<br>2. 上线 `catalog.v1.json` 支持 Sketch 官方 MCP、Figma MCP 与高级自定义外部 MCP。 | 达芬奇 Studio 21.1 实测/仿真集成测试验证任务前自动建备份时间轴与一键回滚；免费版清晰展示版本提示不崩溃；`app_call_tool` 兜底路由在静态客户端仿真测试下 100% 可用。 |
| **Phase 3：Photoshop UXP 薄插件与扩展协议示范** | 1. 交付 `AppAdapters/photoshop-uxp/` 实现完整 Layer-2 扩展协议（`vi_get_context`、`vi_checkpoint_create/rollback`、`vi_capture_preview`）与 10+ 高频编辑工具；<br>2. 验证 Tier-1 `suspendHistory` 合并撤销与可选 UXP `<webview>` 复用 `VoiceControlUI`。 | Photoshop 实测多步调色+文字+图层操作在浮窗一键撤销（或 `⌘Z`）一次还原；预览图 ≤ 600 KB 正确渲染；覆盖原 PSD 文件操作稳定触发 Way-A 确认卡并阻断未确认写入。 |
