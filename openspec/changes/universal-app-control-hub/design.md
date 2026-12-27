# Technical Design: Universal App Control Hub

- **Change ID**: `universal-app-control-hub`
- **参考归档架构**: `docs/superpowers/specs/2026-12-27-universal-app-control-hub-design.md`

---

## 1. Cross-Platform & Cross-Module Impact（跨平台与跨栈影响）

| 维度 | macOS（v1 首发主平台） | Windows（Go Hub 交叉编译兼容） |
| :--- | :--- | :--- |
| **Go Hub 核心（`BrowserBridge/`）** | `darwin/arm64`、`CGO_ENABLED=0`；打包至 `VoiceInput.app/Contents/Helpers/voiceinput-bridge`；UDS 路径 `bridge/daemon.sock`、`bridge/plugin.sock`、`voice.sock` | `windows/amd64` + `windows/arm64`、`CGO_ENABLED=0`；继续通过 `transport_windows.go` Named Pipe 与 `process_windows.go` 子 Job Object 编译与单测；`configurator` 与 `external_mcp` 进程回收均提供 `//go:build windows` 对应实现 |
| **共享 UI（`Packages/VoiceControlUI/`）** | React 19 + TS 5.8 + Vite 离线构建，同时服务 `BrowserExtension`、`VoiceInput.app` `WKWebView` 与 Photoshop UXP `<webview>` | 与浏览器扩展/Photoshop UXP 共享同一份静态产物；Windows 原生浮窗壳留待 `Windows/` 里程碑 |
| **宿主桌面应用（`App/`）** | Swift 6.0 / macOS 26+ / Xcode 27.3；新增 `AppControlHUDController`、`AppControlSettingsTab`、`BridgeDaemonManager`、`RuntimeInstaller` | 不涉及 Swift 代码 |
| **既有 `voiceinput-mcp`（`MCPBridge/`）** | 保持位于 `VoiceInput.app/Contents/MacOS/voiceinput-mcp`，方案 1 明确不修改 | 不涉及 |

---

## 2. Go Hub 模块设计与既有文件改造点（`BrowserBridge/`）

### 2.1 新增目录与职责

```text
BrowserBridge/
├── contracts/
│   ├── app-catalog.v1.json              # 内置声明式应用目录（blender/resolve/photoshop/sketch/figma）
│   └── app-policies.v1.json             # 内置 Per-App 白名单、envOverrides、undo/preview 策略
└── internal/
    ├── appdriver/
    │   ├── driver.go                    # AppDriver / AppCapabilities / AppContext / PreviewFrame 接口
    │   ├── registry.go                  # AppRegistry：启用状态管理、懒加载调度、5m 空闲回收协程
    │   ├── browser_adapter.go           # BrowserAppDriver：薄包装既有 driver.BrowserDriver
    │   ├── external_mcp.go              # ExternalMCPProxyDriver：stdio/HTTP MCP 代理 + 进程组回收
    │   ├── plugin_driver.go             # PluginAppDriver：经 /ws/app-plugin 驱动 Layer-2 薄插件
    │   ├── blender_hooks.go             # Blender Tier-2 .blend 快照、原路径防污染与 EEVEE 预览钩子
    │   ├── resolve_hooks.go             # 达芬奇 Studio 21.1 时间轴副本快照与静帧/摘要预览钩子
    │   └── appdriver_test.go
    ├── policy/
    │   ├── engine.go                    # Per-App 白名单、Tool 裁剪（≤40 软上限）与 Fail-Closed 判定
    │   ├── script_precheck.go           # Hub 独立确定性破坏性脚本预检（覆盖保存/清空场景）
    │   └── policy_test.go
    ├── checkpoint/
    │   ├── manager.go                   # CheckpointHandle 生命周期、postTaskStateId 人工改动检测
    │   ├── store.go                     # 0700 临时目录、10 轮 / 500 MB / 24h LRU 自动清理与预算准入
    │   └── checkpoint_test.go
    └── configurator/
        ├── detect.go                    # 自动探测本机创意软件与 AI 客户端安装状态
        ├── writer.go                    # 原子写入 mcpServers.voiceinput-control + .voiceinput.bak 备份/恢复
        ├── runtime_fetcher.go           # 锁定版本清单 + SHA-256 校验拉取私有 uv / blender-mcp
        └── configurator_test.go
```

### 2.2 既有文件最小侵入式改造点

1. **`internal/mcpserver/lease.go`**：
   - 在 `TaskLease` 上新增字段：`TargetAppID string`（浏览器会话默认 `"browser"`）、`DocumentHint string`、`Checkpoint *checkpoint.Handle`、`PostTaskStateID string`、`StoppingHostOp atomic.Bool`、`InFlightHostDone chan struct{}`；
   - 保持 `ToSummary()` 向下兼容，并扩展 `ActiveTaskSummary` 可选字段 `TargetAppID`、`UndoTier`。
2. **`internal/mcpserver/server.go` 与 `tools.go`**：
   - `CoreOptions` 新增可选注入 `AppRegistry`、`PolicyEngine`、`Checkpoints`（为空时退化为纯浏览器模式，保证既有 `mcpserver_test.go` 无需大规模重写）；
   - `NewMCPServerInstance` 服务名更新为 `"voiceinput-control"`；
   - 保持 15+2 个 `browser_*` 工具名与 Schema 100% 不变；
   - 注册 6 个通用控制面工具：`app_list`、`app_session_start`、`app_get_context`、`app_call_tool`、`app_session_end`、`app_rollback`；
   - 动态注册命名空间直出工具 `<app_id>__<tool_name>`（按 40 个工具软上限裁剪，超出部分仍可通过 `app_call_tool` 访问）；
   - `app_session_start` 拒绝任何跨应用列表参数（v1 仅接受单个 `app_id`）；工具执行前统一校验 `toolAppID == activeLease.TargetAppID`，不匹配返回 `APP_OUT_OF_SCOPE`。
3. **`internal/gateway/server.go`**：
   - 在 `NewServer` 中新增 `s.mux.HandleFunc("/ws/app-plugin", s.handleAppPluginWS)`，复用 `PairingManager` 的 6 位配对码 / Bearer Token 鉴权、Origin/Host 回环校验与 `protocol.MaxFrameBytes`（800 KB）护栏。
4. **`internal/agent/codex.go` 与 `orchestrator.go`**：
   - **修复 Codex `0.180+` 真实兼容性缺陷**：移除盲目传 `--ignore-user-config` 的旧逻辑，改为在每次任务的临时 `WorkDir/.codex_home/config.toml` 中安全继承用户 `~/.codex/config.toml` 的 `model`、`model_provider`、`model_providers` 字段（剥离所有非本次任务 `mcp_servers`），必要时在代理环境下将 WS 传输降级为 HTTPS，并为本次任务 Hub 暴露的每个工具显式写入：
     ```toml
     [mcp_servers.voiceinput_control.tools.<tool_name>]
     approval_mode = "approve"
     ```
   - `orchestrator.go` 改为按 `targetAppId` 加载对应系统提示词模板（Browser / Blender / DaVinci Resolve / Photoshop / Generic MCP），不再硬编码 `DefaultBrowserSystemPrompt`。
5. **`cmd/voiceinput-bridge/main.go`**：
   - `GetMCPConfig()` 默认导出键名由 `"voiceinput-browser"` 升级为 `"voiceinput-control"`；
   - 新增控制面 RPC 方法供 `VoiceInput.app` 经 UDS 调用：`AppList`、`AppToggle`、`AppProbe`、`AppRollback`、`AppGetPreviews`、`ConfiguratorScan`、`ConfiguratorApply`、`ConfiguratorRestore`、`RuntimeInstall`。
6. **`internal/protocol/errors.go` & `messages.go`**：
   - 新增错误码：`TOOL_BLOCKED_BY_POLICY`、`APP_OUT_OF_SCOPE`、`APP_OFFLINE`、`DOCUMENT_CHANGED`、`POST_TASK_MANUAL_EDIT`、`CHECKPOINT_FAILED`、`STOPPING_HOST_OP`、`AGENT_NOT_LOGGED_IN`；
   - 新增事件负载：`hud.wake`、`hud.preview_ready`、`hud.checkpoint_failed`、`hud.stopping_host_op`。

---

## 3. 共享前端 `Packages/VoiceControlUI/` 与多宿主集成

### 3.1 Workspace 结构
- 在仓库根目录新增 `pnpm-workspace.yaml`：
  ```yaml
  packages:
    - "Packages/VoiceControlUI"
    - "BrowserExtension"
  ```
- `Packages/VoiceControlUI/`（包名 `@voiceinput/voice-control-ui`）：
  - 迁入 `PanelApp.tsx`、`styles.ts` 及 `components/*`；
  - 定义宿主无关接口 `ControlPanelBridge`（含 `getActiveTarget()`、`rollbackCheckpoint(checkpointId, forceAfterManualEdit?)`、`getPreviews(taskId)`、`selectTargetApp(appId)`、`decideCheckpointFallback(taskId, action)`）；
  - 新增组件：`PreviewCompareCard.tsx`（Before/After 切换与按住对比 + 一键撤销按钮）、`CheckpointFallbackCard.tsx`（超预算/建快照失败二选一提示）、`ManualEditGuardDialog.tsx`（检测到人工后续编辑二次确认）；
  - `SettingsDrawer.tsx` 支持 `hostSettingsSlot`（浏览器宿主注入站点黑白名单，桌面浮窗宿主注入应用风险与快捷键设置）；
  - 新增独立离线入口 `src/hud-entry.tsx`，构建为 `Packages/VoiceControlUI/dist/hud/`（单目录静态 HTML/JS/CSS，零外网依赖，CSP `default-src 'self' data: 'unsafe-inline'`）。
- `BrowserExtension/`：
  - `package.json` 添加 `"@voiceinput/voice-control-ui": "workspace:*"`；
  - `src/shared/ui/bridge.ts` 保留导出薄适配层，把既有 `PanelClientBridge` 映射到 `ControlPanelBridge`，确保现有 `tests/ui/*` 和 Chrome/Safari/Firefox 打包脚本零回归。

---

## 4. `VoiceInput.app`（Swift 6）新增模块与打包集成

### 4.1 Swift 模块设计
```text
App/
├── AppControl/
│   ├── BridgeDaemonManager.swift        # 托管 Contents/Helpers/voiceinput-bridge daemon 生命周期与 UDS RPC 客户端
│   ├── AppControlHUDController.swift    # 独立 NonActivatingHUDPanel + 惰性 WKWebView（紧凑态 340×64 / 抽屉态 360×560）
│   ├── HUDWebViewBridge.swift           # WKScriptMessageHandler 双向桥接 ControlPanelBridge <-> UDS RPC
│   └── AppControlSettingsTab.swift      # 偏好设置第 6 标签页「应用控制」（应用开关 + 私有运行时进度 + 一键接入 AI 客户端）
└── Settings/SettingsView.swift          # 新增第 6 标签 (5, "应用控制", "square.grid.2x2")
```

### 4.2 不抢焦点 `NSPanel` 关键实现细节
- 复用 `App/DynamicIsland/DynamicIslandController.swift` 验证过的 `[.borderless, .nonactivatingPanel]`、`level = .floating`、`collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .ignoresCycle]`；
- 子类 `AppControlHUDPanel: NSPanel` 持有 `var allowsKeyFocus: Bool = false`，重写 `override var canBecomeKey: Bool { allowsKeyFocus }`；
- 默认 `allowsKeyFocus = false`（点击停止/确认/撤销/预览绝不抢宿主机位或快捷键焦点）；仅在 JS 通知 `ui.focus_input` 或用户按下 `⌥⇧Space` 时短暂设为 `true` 并 `makeKey()`，提交或按 `Esc` 后立即还原 `false` 并恢复原前台宿主应用焦点；
- `WKWebView` 惰性初始化（仅在开启 ≥ 1 个桌面应用开关时预热），空闲 10 分钟隐藏并释放预览图内存引用。

### 4.3 `project.yml` 随主包分发集成（方案 1）
- 在 `project.yml` 的 `VoiceInput` target 中新增构建脚本/资源复制规则：
  1. 复制 `BrowserBridge/dist/voiceinput-bridge-darwin-arm64` → `VoiceInput.app/Contents/Helpers/voiceinput-bridge`（权限 `0755`）；
  2. 复制 `Packages/VoiceControlUI/dist/hud/` → `VoiceInput.app/Contents/Resources/VoiceControlUI/`；
  3. （Phase 3）复制 `AppAdapters/photoshop-uxp/dist/` → `VoiceInput.app/Contents/Resources/Plugins/photoshop-uxp/`；
- `voiceinput-mcp` 保持 `destination: executables`（`VoiceInput.app/Contents/MacOS/voiceinput-mcp`）完全不变。

---

## 5. Layer-2 扩展协议与 Photoshop UXP 薄插件（Phase 3）

```text
AppAdapters/photoshop-uxp/
├── manifest.json                        # UXP v5 manifest（支持可选 <webview> 停靠面板）
├── package.json
├── src/
│   ├── ws-client.ts                     # 连接 ws://127.0.0.1:<port>/ws/app-plugin（6位配对码 + Token）
│   ├── extension-contract.ts            # vi_get_context / vi_checkpoint_create / vi_checkpoint_rollback / vi_capture_preview
│   ├── tools/                           # 10-12 个高信噪比原子工具（调色图层/图层/文字/滤镜/选区/裁切/安全导出）
│   └── panel-webview.ts                 # 可选停靠面板加载 VoiceControlUI 静态产物
└── tests/
```

- **混合历史事务模型**：`vi_checkpoint_create` 记录 `doc.id` 与 `preTaskHistoryStateId = doc.activeHistoryState.id`；每步工具调用在各自短 `core.executeAsModal` + `hostControl.suspendHistory` 内执行（不跨 LLM 往返长时间占锁）；任务结束记录 `postTaskHistoryStateId`；`vi_checkpoint_rollback` 校验文档未切换、检查是否存在人工后续编辑，然后一步切回 `preTaskHistoryStateId`。

---

## 6. 隐私与日志脱敏契约（强制遵循 `AGENTS.md` §4）

- Go 层统一经 `logging.RedactedLogger` 记录结构化白名单字段（`taskId`、`appId`、`toolName`、`codeChars`、`durationMs`、`errorCode`、`documentPathHash`、`checkpointId`），严禁记录 `prompt`、`code`、`transcript`、`base64Data`、完整路径或 Token；
- Swift 层与 TS 层所有调试日志禁止输出转写原文、预览帧 Base64、配对 Token 或配置原文；所有 intentional redacted log 必须附带 `// harness:allow-redacted` 注释并通过 `./scripts/harness/mr-preflight.sh` 零告警验证。
