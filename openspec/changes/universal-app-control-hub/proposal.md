# Change Proposal: Universal App Control Hub（通用桌面应用语音控制中心）

- **Change ID**: `universal-app-control-hub`
- **日期**: 2026-12-27
- **上游归档架构设计**: `docs/superpowers/specs/2026-12-27-universal-app-control-hub-design.md`（已审校确认并归档，提交 `c2ae18f`）
- **核心路线**: 路线 A + 方案 1（原地演进 `BrowserBridge` / `voiceinput-bridge` 为统一外部软件控制 Hub MCP，`voiceinput-mcp` 保持独立专注 VoiceInput 自身语音/词库能力）

---

## 1. Why（背景与目标）

VoiceInput 已完成「本地语音听写」与「Chrome / Safari / Firefox 跨浏览器自然语言控制」。为了把同一套“说一句复合创意指令 → 软件实时响应 → 悬浮面板实时观看/对比预览/一键撤销”的体验泛化到 Blender、达芬奇 DaVinci Resolve Studio 21.1、Adobe Photoshop、Sketch、Figma 等专业桌面软件，同时确保非程序员创作者（使用 Manus Studio、WorkBuddy、豆包、Claude Desktop、Cursor 等桌面 AI）零门槛开箱即用，本变更将现有 `voiceinput-bridge` 演进为统一 `App Control Hub`，抽离 `BrowserExtension` 面板为共享 `Packages/VoiceControlUI/`，并在 `VoiceInput.app` 中落地不抢焦点的全局 `WKWebView` 悬浮窗与零术语「应用控制」设置页。

---

## 2. Affected Monorepo Module Scopes（受影响模块范围）

| Commit Scope | 路径 | 影响等级 | 变更摘要 |
| :--- | :--- | :--- | :--- |
| `bridge` | `BrowserBridge/` | **主要改造** | 引入 `AppDriver` 抽象、`ExternalMCPProxyDriver`、`PluginAppDriver`、Per-App 安全策略与破坏性脚本预检、三级撤销与预览引擎、统一 `app_*` + `<app_id>__*` MCP 工具面、Codex `0.180+` 沙箱隔离修正、一键 AI 客户端配置器、`/ws/app-plugin` 网关路由 |
| `extension` | `Packages/VoiceControlUI/`、`BrowserExtension/`、`pnpm-workspace.yaml` | **结构抽离 + 零回归回接** | 将 `BrowserExtension/src/shared/ui/` 抽离为宿主无关共享包 `Packages/VoiceControlUI/`，`BrowserExtension` 通过 workspace 回接保持 Chrome/Safari/Firefox 全量单测与 10/10 P2P 套件零回归 |
| `app` | `App/`、`project.yml`、`AppAdapters/photoshop-uxp/` | **新增模块 + 打包集成** | 新增 `AppControlHUDController.swift`（不抢焦点 `WKWebView` 悬浮窗）、`AppControlSettingsTab`（零术语开关 + 私有运行时拉取 + 一键配置 AI 客户端）、`BridgeDaemonManager.swift`；更新 `project.yml` 将 `voiceinput-bridge`、离线 `VoiceControlUI` 与 Photoshop UXP 插件随 `VoiceInput.app` 一起分发 |
| `harness` | `Makefile`、`scripts/harness/` | **轻量扩展** | 将 `Packages/VoiceControlUI/` 纳入 `make lint` / `make test` 与隐私日志预检扫描范围 |
| `spec` | `openspec/changes/universal-app-control-hub/` | **本次新增** | OpenSpec 2.0 提案、设计、行为规范与分阶段可执行任务清单 |
| `core` | `Packages/VoiceInputCore/` | **无改动** | 沿用既有 ASR/润色/活跃前台应用状态，不破坏核心听写引擎 |
| `mcp` | `MCPBridge/` | **无改动（方案 1 明确隔离）** | `VoiceInput.app/Contents/MacOS/voiceinput-mcp` 保持独立专注听写/词库/历史，不与外部应用控制耦合 |
| `win` | `Windows/` | **兼容验证（非 v1 交付）** | 仅要求 `BrowserBridge/` 继续通过 `GOOS=windows CGO_ENABLED=0` 静态交叉编译与跨平台单测；Windows 全局浮窗随 Windows 客户端里程碑交付 |
| `benchmark` | `Tests/VoiceInputPerformanceTests/` | **仅回归守门** | 验证 Hub 待机 RSS ≤ 30 MB、VoiceInput 整机待机内存 ≤ 100 MB 不回归 |

---

## 3. Pre-Approved In-Scope High-Risk Changes vs. Non-Goals（Team Mode 审校边界）

> 供 `team-mr-reviewer` 与 `mr-preflight` 明确区分「已获产品授权的高风险变更」与「越界变更」。

### 3.1 已授权范围内的受控高风险变更（In-Scope, Pre-Approved）
1. **主包二进制打包与常驻托管（`project.yml` / `App/`）**：将 Go 编译的 `voiceinput-bridge` 嵌入 `VoiceInput.app/Contents/Helpers/voiceinput-bridge`，并由 `VoiceInput.app` 托管生命周期；不修改既有 `ENABLE_APP_SANDBOX: NO` 签名与权限模型。
2. **本地 Wire 协议与 MCP 工具面扩展（`BrowserBridge/internal/mcpserver`、`gateway`、`protocol`）**：
   - 在既有 `127.0.0.1:19210–19212` 网关上新增 `/ws/app-plugin`（复用现有 6 位配对码 + Bearer Token 鉴权与 ≤ 800 KB 单帧限制）；
   - 新增 6 个 `app_*` 元工具与命名空间直出工具 `<app_id>__*`，100% 保持既有 `browser_*` 工具名与 Schema 不变；`GetMCPConfig()` 默认键名由 `voiceinput-browser` 升级为 `voiceinput-control`。
3. **Per-App 安全策略与代码执行审批闸门（`BrowserBridge/internal/policy`、`safety`）**：
   - 对外部社区 MCP 强制实施工具白名单（Deny-by-Default）与 `envOverrides` 强制覆盖（`BLENDER_MCP_SAFE_MODE=1`、`BLENDER_MCP_DISABLE_TELEMETRY=1`）；
   - Hub 独立对 `execute_blender_code` 执行覆盖保存/清空场景确定性预检并触发 Way-A 悬浮确认卡；
   - Codex `0.180+` 隔离配置继承用户 `model`/`model_providers` 且对 Hub 工具显式写入 `approval_mode = "approve"`（将最终审批权收口给 Hub）。
4. **私有第三方运行时按需拉取（`App/` + `BrowserBridge/internal/configurator`）**：
   - 仅当用户在设置页主动点击启用第三方社区 MCP（如 Blender）时，从锁定清单下载带 **SHA-256 校验**的轻量 `uv` 与 pinned `blender-mcp` 至 `~/Library/Application Support/VoiceInput/runtimes/`，全程不改动系统全局 PATH 或 Homebrew。
5. **外部 AI 客户端配置文件原子写入（`BrowserBridge/internal/configurator`）**：
   - 仅在用户点击「一键接入」时修改目标客户端 JSON/TOML 中 `mcpServers.voiceinput-control` 单一项，写入前强制创建不可覆盖初始备份 `<file>.voiceinput.bak`，并支持一键回滚恢复。

### 3.2 明确的非目标（Out-of-Scope — 若实现中触碰须立即 `[HIGH-RISK: PAUSE]`）
- **不得**改动 `MCPBridge/`（`voiceinput-mcp`）协议或把 `voiceinput-mcp` 合并进 `voiceinput-bridge`（方案 1 已确认独立）；
- **不得**在 v1 内置大模型 API 编排循环、API Key 输入或云端账号计费体系；
- **不得**引入操作系统 Accessibility / 图像识别盲点模拟（Computer Use）；
- **不得**在 v1 支持单轮任务跨多应用联合修改或联合回滚（v1 严格单轮单 `targetAppId`）；
- **不得**在任何语言日志中明文输出语音转写文本、Prompt、脚本正文、截图 Base64、图层文字或完整用户磁盘路径（严格遵守 `AGENTS.md` §4）。

---

## 4. Phased Delivery & Exit Criteria（分阶段交付出口）

- **Phase 0（底座泛化 + UI 抽离 + 打包基建）**：`AppDriver` 抽象、`BrowserAppDriver` 包装、`Packages/VoiceControlUI/` 抽离与回接、`project.yml` 内嵌 `voiceinput-bridge`；既有浏览器单测 + 10/10 P2P 套件 100% 零回归，Hub 待机 RSS ≤ 30 MB。
- **Phase 1（Blender 5.x 实机闭环 + 全局悬浮窗 + 一键接入）**：`ExternalMCPProxyDriver`、`CheckpointManager`（Tier-2）、Codex 隔离配置修正、不抢焦点 `WKWebView` 全局悬浮窗、「应用控制」设置页与一键 AI 客户端配置器；本机 Blender 5.3.1 实测建景 → EEVEE 前后预览 → ≤ 500 ms 急停与整轮一键撤销（不污染 `.blend` 路径）全绿。
- **Phase 2（达芬奇 Studio 21.1 + 通用 MCP 目录）**：达芬奇原生 MCP 驱动 + 自动备份时间轴撤销策略 + `catalog.v1.json`（Sketch / Figma / 高级自定义 MCP）。
- **Phase 3（Photoshop UXP 薄插件 + Layer-2 扩展协议示范）**：`PluginAppDriver` + `/ws/app-plugin` + `AppAdapters/photoshop-uxp/`（完整 `vi_*` 扩展协议 + Tier-1 `HistoryState` 整轮回滚 + 可选 `<webview>` 停靠面板）。
