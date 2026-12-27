# Implementation Tasks: Universal App Control Hub

- **Change ID**: `universal-app-control-hub`
- **工作区硬门禁（启动任何源码编辑前必须执行）**：
  ```bash
  make worktree-new NAME=universal-app-control-hub PREFIX=feat
  cd .worktrees/universal-app-control-hub
  WORKTREE_ROOT="$(git rev-parse --show-toplevel)"
  ./scripts/harness/xcode-worktree-setup.sh
  ```
- **提交规范**：遵循 Conventional Commits（`feat(bridge): ...`、`refactor(extension): ...`、`feat(app): ...`、`chore(harness): ...`），严禁 `--no-verify` 或直接在 `main` 提交。

---

## Phase 0：底座泛化、共享 UI 抽离与主包打包基建（预计 2–2.5 天）

> **阶段目标**：完成 Go Hub `AppDriver` 抽象、抽离 `Packages/VoiceControlUI/`、在 `project.yml` 中补齐 `voiceinput-bridge` 随 `VoiceInput.app` 分发；保证既有浏览器插件与 10/10 真实 P2P 测试 **100% 零回归**。

### Task Group 0.1 — Go Hub `AppDriver` 抽象与 `PolicyEngine` 骨架（`bridge`）
- [ ] **0.1.1** 新增 `BrowserBridge/contracts/app-catalog.v1.json` 与 `app-policies.v1.json`，并通过 `contracts/embed.go` 内嵌至零依赖二进制。
- [ ] **0.1.2** 新增 `BrowserBridge/internal/appdriver/driver.go`（定义 `AppDriver`、`AppCapabilities`、`AppContext`、`PreviewFrame`、`UndoTier`）与 `registry.go`（启用状态管理、懒加载钩子、5 分钟空闲回收调度器）。
- [ ] **0.1.3** 新增 `BrowserBridge/internal/appdriver/browser_adapter.go`，以薄包装适配既有 `internal/driver.BrowserDriver`（零修改 `webextension_driver.go`）。
- [ ] **0.1.4** 新增 `BrowserBridge/internal/policy/engine.go` 与 `script_precheck.go`（Per-App 白名单过滤、40 个静态工具软上限裁剪、`envOverrides` 强制覆盖、独立破坏性脚本预检规则与单测 `policy_test.go`）。
- [ ] **0.1.5** 扩展 `BrowserBridge/internal/protocol/errors.go`、`messages.go` 与 `internal/mcpserver/lease.go`（为 `TaskLease` 增加 `TargetAppID`、`DocumentHint`、`Checkpoint`、`PostTaskStateID`、`StoppingHostOp`，浏览器会话默认 `TargetAppID = "browser"`）。
- [ ] **0.1.6** 扩展 `BrowserBridge/internal/mcpserver/server.go` 与 `tools.go`：
  - 服务名更新为 `"voiceinput-control"`；
  - 完整保留 15+2 个 `browser_*` 工具；
  - 新增 6 个 `app_*` 控制面工具（`app_list`、`app_session_start`、`app_get_context`、`app_call_tool`、`app_session_end`、`app_rollback`）与单应用作用域校验（跨应用返回 `APP_OUT_OF_SCOPE`）；
  - 更新 `cmd/voiceinput-bridge/main.go` 中 `GetMCPConfig()` 默认键名为 `"voiceinput-control"`。

**Task Group 0.1 验证命令（Go）**：
```bash
(cd BrowserBridge && gofmt -l . | (! grep .))
(cd BrowserBridge && go vet ./...)
(cd BrowserBridge && go test -race -v ./internal/appdriver/... ./internal/policy/... ./internal/mcpserver/... ./...)
(cd BrowserBridge && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/voiceinput-bridge-darwin-arm64 ./cmd/voiceinput-bridge)
(cd BrowserBridge && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/voiceinput-bridge-windows-amd64.exe ./cmd/voiceinput-bridge)
(cd BrowserBridge && CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o dist/voiceinput-bridge-windows-arm64.exe ./cmd/voiceinput-bridge)
```

### Task Group 0.2 — 抽离共享前端 `Packages/VoiceControlUI/` 并回接 `BrowserExtension`（`extension`、`harness`）
- [ ] **0.2.1** 在仓库根目录新增 `pnpm-workspace.yaml`（纳管 `Packages/VoiceControlUI` 与 `BrowserExtension`）。
- [ ] **0.2.2** 创建 `Packages/VoiceControlUI/`（`@voiceinput/voice-control-ui`），迁移 `BrowserExtension/src/shared/ui/PanelApp.tsx`、`styles.ts` 与 `components/*`，抽象出宿主无关 `ControlPanelBridge` 接口与 `SettingsDrawer` 宿主插槽（`hostSettingsSlot`）。
- [ ] **0.2.3** 新增 `Packages/VoiceControlUI/src/components/PreviewCompareCard.tsx`（Before/After 对比 + 一键撤销）、`CheckpointFallbackCard.tsx`（超预算/建快照失败二选一）与 `ManualEditGuardDialog.tsx`（检测到人工后续编辑二次确认），并新增离线 HUD 入口 `src/hud-entry.tsx`（构建输出至 `Packages/VoiceControlUI/dist/hud/`，强制离线 CSP）。
- [ ] **0.2.4** 在 `BrowserExtension/src/shared/ui/bridge.ts` 保留 `PanelClientBridge` 兼容适配层映射到 `ControlPanelBridge`，更新 `BrowserExtension/package.json` 引用 `"@voiceinput/voice-control-ui": "workspace:*"`。
- [ ] **0.2.5** 更新 `Makefile` 与 `scripts/harness/mr-preflight.sh`，将 `Packages/VoiceControlUI/` 纳入统一 lint、typecheck、单测与隐私日志扫描。

**Task Group 0.2 验证命令（TypeScript + 浏览器 P2P 回归）**：
```bash
pnpm install
pnpm --dir Packages/VoiceControlUI run lint
pnpm --dir Packages/VoiceControlUI run typecheck
pnpm --dir Packages/VoiceControlUI run test
pnpm --dir Packages/VoiceControlUI run build:hud
pnpm --dir BrowserExtension exec biome check
pnpm --dir BrowserExtension run typecheck
pnpm --dir BrowserExtension run test
pnpm --dir BrowserExtension run build:all
(cd BrowserBridge/tests/p2p && npx vitest run)
```

### Task Group 0.3 — `VoiceInput.app` 主包内嵌 `voiceinput-bridge` 与离线 HUD 资源（`app`）
- [ ] **0.3.1** 更新 `project.yml`，在 `VoiceInput` target 中添加构建后复制阶段：将 `BrowserBridge/dist/voiceinput-bridge-darwin-arm64` 打包至 `Contents/Helpers/voiceinput-bridge`（`0755`），将 `Packages/VoiceControlUI/dist/hud/` 打包至 `Contents/Resources/VoiceControlUI/`；确认 `voiceinput-mcp` 仍保留在 `Contents/MacOS/voiceinput-mcp` 零改动。
- [ ] **0.3.2** 新增 `App/AppControl/BridgeDaemonManager.swift`，在 `VoiceInput.app` 启动时检测并托管 `Contents/Helpers/voiceinput-bridge daemon` 单例进程，提供本地 UDS RPC 异步客户端（支持事件推送订阅与断线重连）。

**Task Group 0.3 验证命令（Swift / Xcode 27 隔离构建）**：
```bash
xcodegen generate
swiftformat --lint App Packages/VoiceInputCore
swiftlint lint --strict
xcodebuild \
  -project "$WORKTREE_ROOT/VoiceInput.xcodeproj" \
  -scheme VoiceInput \
  -configuration Debug \
  -derivedDataPath "$WORKTREE_ROOT/DerivedData" \
  -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages" \
  build
test -x "$WORKTREE_ROOT/DerivedData/Build/Products/Debug/VoiceInput.app/Contents/Helpers/voiceinput-bridge"
test -x "$WORKTREE_ROOT/DerivedData/Build/Products/Debug/VoiceInput.app/Contents/MacOS/voiceinput-mcp"
test -f "$WORKTREE_ROOT/DerivedData/Build/Products/Debug/VoiceInput.app/Contents/Resources/VoiceControlUI/index.html"
```

---

## Phase 1：Blender 5.x 实机闭环、全球不抢焦点浮窗与零门槛一键接入（预计 3–3.5 天）

> **阶段目标**：在本机 Blender 5.3.1 上打通「语音发令（入口 A + 入口 B）→ 工具裁剪与安全门控 → 浮窗实时监控与 EEVEE 前后预览 → ≤ 500 ms 急停 / 整轮一键撤销不污染路径 → 非程序员一键接入桌面 AI 客户端」完整闭环。

### Task Group 1.1 — 外部 MCP 代理、Tier-2 快照引擎与 Blender 驱动（`bridge`）
- [ ] **1.1.1** 新增 `BrowserBridge/internal/appdriver/external_mcp.go`：基于 `github.com/modelcontextprotocol/go-sdk` client 能力实现下游 stdio / Streamable HTTP MCP 懒加载、强制 `envOverrides` 覆盖、5 分钟空闲回收进程组（Unix `Kill(-pgid)` / Windows Job Object）与下游崩溃自隔离。
- [ ] **1.1.2** 新增 `BrowserBridge/internal/checkpoint/store.go` 与 `manager.go`：实现 `0700` 临时快照目录、「最近 10 轮 / 500 MB / 24h」LRU 清理、预算准入失败返回 `CHECKPOINT_FAILED` 触发用户二选一确认、以及 `postTaskStateId` 人工后续编辑检测（返回 `POST_TASK_MANUAL_EDIT`）。
- [ ] **1.1.3** 新增 `BrowserBridge/internal/appdriver/blender_hooks.go`：
  - 任务前记录原 `bpy.data.filepath` 与 `is_dirty`，执行 `save_as_mainfile(copy=True)` 快照；
  - 任务前/后执行 800×450 EEVEE（16 samples）或 `look` 抓帧并压缩至 ≤ 600 KB；
  - 回滚时载入快照并**立即恢复原文档路径关联（绝不让 `filepath` 残留指向 `checkpoints/`）**，回滚后核对对象列表一致性。
- [ ] **1.1.4** 实现确定性急停与在途宿主等待态：Stop 在 ≤ 500 ms 内取消根 Context、终止本地 Agent 进程组并阻断新工具调用；若存在在途宿主调用，切入 `stopping_host_op`（最长等待 10 s）待宿主返回后再解锁一键撤销。
- [ ] **1.1.5** 修正 `BrowserBridge/internal/agent/codex.go` 与 `orchestrator.go`：
  - 移除 `--ignore-user-config` 导致的自定义 `model_providers` 丢失；改为在临时 `CODEX_HOME/config.toml` 安全继承 `model`/`model_provider`/`model_providers`，剥离无关 `mcp_servers`，代理超时支持 HTTPS 降级，并为每个 Hub 工具显式写入 `approval_mode = "approve"`；
  - 为 `orchestrator.go` 增加按 `targetAppId` 动态选择系统提示词模板；
  - 增强 `claude_code.go` 登录探针，未登录时返回结构化 `AGENT_NOT_LOGGED_IN`。

**Task Group 1.1 验证命令（Go 单测 + Blender 5.3.1 实机集成验证）**：
```bash
(cd BrowserBridge && go vet ./... && go test -race -v ./internal/appdriver/... ./internal/checkpoint/... ./internal/agent/... ./internal/policy/...)
(cd BrowserBridge && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/voiceinput-bridge)
# 本机 Blender 5.3.1 实机 E2E 验收测试（需本机安装 Blender）：
(cd BrowserBridge && VOICEINPUT_E2E_BLENDER=1 go test -v -timeout 180s ./tests/integration -run TestBlenderVoiceControlE2E)
```

### Task Group 1.2 — 私有运行时按需拉取与一键 AI 客户端配置器（`bridge`）
- [ ] **1.2.1** 新增 `BrowserBridge/internal/configurator/detect.go`：自动探测 `/Applications` 中的创意软件（Blender 版本、达芬奇版本及 Studio/Free 识别、Photoshop、Sketch、Figma）与本机桌面 AI 客户端（Claude Desktop、Cursor、Manus Studio、WorkBuddy、DoubaoWork、Codex、Claude Code）。
- [ ] **1.2.2** 新增 `BrowserBridge/internal/configurator/writer.go`：实现带不可覆盖初始备份（`<file>.voiceinput.bak`）的原子 JSON/TOML 写入器，仅增改/移除 `mcpServers.voiceinput-control`，写入后自动运行本地 `initialize` + `tools/list` 冒烟校验。
- [ ] **1.2.3** 新增 `BrowserBridge/internal/configurator/runtime_fetcher.go`：按锁定版本清单拉取轻量 `uv` 与 pinned `blender-mcp` 至 `~/Library/Application Support/VoiceInput/runtimes/`，强制 **SHA-256 校验**（不匹配立即删临时文件并中止），并提供一键安装 Blender 插件脚本与健康探活。
- [ ] **1.2.4** 在 `cmd/voiceinput-bridge/main.go` 注册对应 UDS 控制面 RPC 方法并补充完整单测 `configurator_test.go`（覆盖多 MCP 共存无损写入、备份不覆盖、校验失败安全回滚）。

**Task Group 1.2 验证命令（Go）**：
```bash
(cd BrowserBridge && go test -race -v ./internal/configurator/... ./internal/control/...)
```

### Task Group 1.3 — `VoiceInput.app` 全局不抢焦点 `WKWebView` 悬浮窗与「应用控制」设置页（`app`）
- [ ] **1.3.1** 新增 `App/AppControl/AppControlHUDController.swift` 与 `HUDWebViewBridge.swift`：
  - 基于 `NonActivatingHUDPanel` 实现紧凑监控态（340×64）与完整抽屉态（360×560，支持左边缘拖拽 320–480 px）；
  - 默认 `allowsKeyFocus = false`，仅在点击输入框或按下 `⌥⇧Space`（可自定义）时临时获焦，提交或 `Esc` 后交还焦点给原前台软件；
  - 惰性初始化 `WKWebView`，空闲 10 分钟隐藏并释放预览帧内存引用；
  - 监听 `hud.wake` / `hud.preview_ready` / `hud.checkpoint_failed` / `hud.stopping_host_op` 事件自动弹出与展开。
- [ ] **1.3.2** 新增 `App/AppControl/AppControlSettingsTab.swift` 并在 `App/Settings/SettingsView.swift` 注册第 6 个标签 `(5, "应用控制", "square.grid.2x2")`：
  - 零术语应用开关卡片（浏览器、Blender、达芬奇、Photoshop、Sketch/Figma、折叠高级自定义 MCP）；
  - 首次开启 Blender 时展示可视化下载/安装进度条（调用 `RuntimeInstall` RPC）；
  - 「一键连接我的 AI 助手」区域（一键接入 / 断开恢复原配置 / 未公开路径客户端弹出一键复制引导卡）。

**Task Group 1.3 验证命令（Swift + 内存与隐私门禁）**：
```bash
xcodegen generate
swiftformat --lint App Packages/VoiceInputCore
swiftlint lint --strict
xcodebuild \
  -project "$WORKTREE_ROOT/VoiceInput.xcodeproj" \
  -scheme VoiceInput \
  -configuration Debug \
  -derivedDataPath "$WORKTREE_ROOT/DerivedData" \
  -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages" \
  build
swift test --package-path Packages/VoiceInputCore
make preflight
```

---

## Phase 2：达芬奇 Studio 21.1 原生 MCP 与通用 MCP 目录（预计 1.5–2 天）

> **阶段目标**：零插件直连达芬奇 Studio 21.1+ 官方原生 MCP 并提供自动备份时间轴一键撤销；完善声明式 `app-catalog.v1.json` 覆盖 Sketch、Figma 与高级用户自定义 MCP。

### Task Group 2.1 — 达芬奇 Studio 21.1 驱动与时间轴副本撤销（`bridge`、`app`）
- [ ] **2.1.1** 新增 `BrowserBridge/internal/appdriver/resolve_hooks.go`：
  - 探测达芬奇安装路径、版本号与 Studio/Free 形态；免费版或 `< 21.1` 返回友好版本引导状态，不崩溃；
  - Tier-2 撤销：任务前复制当前活跃时间轴为 `"<T_orig> [VoiceInput Backup HH:MM:SS]"`；一键撤销时切回备份时间轴并将 AI 编辑版重命名为 `[VoiceInput 已撤销]`；
  - 预览策略：优先抓播放头静帧（≤ 600 KB），不支持静帧时降级返回结构化时间轴变更摘要（新增剪辑段数、节点与 Marker 列表）；
  - 策略档：覆盖导出或删除整个工程工具强制走 Way-A 确认。
- [ ] **2.1.2** 完善 `BrowserBridge/contracts/app-catalog.v1.json` 与 `app-policies.v1.json`，加入 Sketch 官方 MCP、Figma MCP 与用户自定义 stdio/HTTP MCP 配置持久化（未审计自定义 MCP 写入类工具默认强制 Way-A 确认）。
- [ ] **2.1.3** 新增仿真 MCP Server 集成测试 `BrowserBridge/tests/integration/resolve_and_catalog_test.go`（验证自动时间轴备份与回滚、免费版降级提示、静态客户端 `app_call_tool` 兜底路由、自定义 MCP Way-A 拦截）。

**Task Group 2.1 验证命令（Go）**：
```bash
(cd BrowserBridge && go vet ./... && go test -race -v ./internal/appdriver/... ./tests/integration -run "TestResolve|TestCatalog|TestStaticClientFallback")
(cd BrowserBridge && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/voiceinput-bridge)
```

---

## Phase 3：Adobe Photoshop UXP 薄插件与 Layer-2 扩展协议完整示范（预计 2.5–3 天）

> **阶段目标**：交付可随 `VoiceInput.app` 一同分发的 Photoshop UXP 薄插件，完整落地 `vi_*` Layer-2 扩展协议、Tier-1 混合历史事务一键撤销、≤ 600 KB 画布前后预览与可选 UXP `<webview>` 复用 `VoiceControlUI`。

### Task Group 3.1 — Hub `/ws/app-plugin` 网关与 `PluginAppDriver`（`bridge`）
- [ ] **3.1.1** 扩展 `BrowserBridge/internal/gateway/server.go`，挂载 `/ws/app-plugin`（复用 6 位配对码 + Bearer Token 鉴权、回环 Host 校验、`≤ 800 KB` 单帧限制与 `protocolVersion: "1.0"` 校验）。
- [ ] **3.1.2** 新增 `BrowserBridge/internal/appdriver/plugin_driver.go`：实现完整 Layer-2 协议客户端（`vi_get_context`、`vi_checkpoint_create`、`vi_checkpoint_rollback`、`vi_capture_preview`），解析 `x-voiceinput-risk` 与 `x-voiceinput-impact` 注解直通 Way-A 悬浮确认卡，并处理 `DOCUMENT_CHANGED` 与 `POST_TASK_MANUAL_EDIT` 错误码。
- [ ] **3.1.3** 补充 `BrowserBridge/internal/appdriver/plugin_driver_test.go` 与 `gateway_test.go`（含未配对拒绝、超 800 KB 帧拒绝、高风险注解触发 Way-A 确认）。

**Task Group 3.1 验证命令（Go）**：
```bash
(cd BrowserBridge && go test -race -v ./internal/gateway/... ./internal/appdriver/...)
```

### Task Group 3.2 — `AppAdapters/photoshop-uxp/` 薄插件开发与主包集成（`app`、`extension`）
- [ ] **3.2.1** 创建 `AppAdapters/photoshop-uxp/`（TypeScript + UXP v5 `manifest.json`）：
  - 实现 `ws-client.ts`（连接 `127.0.0.1:<port>/ws/app-plugin`，断线自动指数退避重连与 6 位配对流程）；
  - 实现 `extension-contract.ts`：
    - `vi_get_context`：读取文档名、尺寸、色彩模式、选中图层与选区状态；
    - `vi_checkpoint_create` / `vi_checkpoint_rollback`：记录 `doc.id` 与前置 `activeHistoryState.id`，单步编辑在短 `core.executeAsModal` + `hostControl.suspendHistory` 中执行（绝不跨 LLM 往返长占模态锁），回滚校验文档 ID 与人工后续编辑；
    - `vi_capture_preview`：经 UXP `imaging.getPixels` 生成宽 ≤ 800 px、体积 ≤ 600 KB JPEG 缩略图。
  - 实现首批 10–12 个高信噪比原子工具（文档/图层树、Curves/Color Balance/LUT/Hue-Saturation 调色图层、文字/形状图层、高斯模糊/锐化滤镜、裁切/尺寸、选区、混合模式与不透明度、安全导出副本；覆盖原 PSD 路径标注 `x-voiceinput-risk: "high"`）。
  - 实现可选 `<webview>` 停靠面板加载 `Packages/VoiceControlUI/dist/hud/` 同一份构建产物。
- [ ] **3.2.2** 更新 `project.yml` 复制 `AppAdapters/photoshop-uxp/dist/` 至 `VoiceInput.app/Contents/Resources/Plugins/photoshop-uxp/`，并在 `AppControlSettingsTab` 打通「一键安装/打开 Photoshop 插件」按钮。

**Task Group 3.2 验证命令（TypeScript + Swift + 全仓预检）**：
```bash
pnpm --dir AppAdapters/photoshop-uxp run lint
pnpm --dir AppAdapters/photoshop-uxp run typecheck
pnpm --dir AppAdapters/photoshop-uxp run test
pnpm --dir AppAdapters/photoshop-uxp run build
xcodegen generate
xcodebuild \
  -project "$WORKTREE_ROOT/VoiceInput.xcodeproj" \
  -scheme VoiceInput \
  -configuration Debug \
  -derivedDataPath "$WORKTREE_ROOT/DerivedData" \
  -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages" \
  build
```

---

## 全量收口验收与 Team Mode 自动审校环（Final Gate）

在申请合并进 `main` 前，必须在 worktree 内依次执行并全部通过：

```bash
# 1. 全语言统一格式、静态检查与单元测试
make lint
make test

# 2. 跨平台零 CGO 构建确认（macOS + Windows）
(cd BrowserBridge && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/voiceinput-bridge)
(cd BrowserBridge && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/voiceinput-bridge)
(cd BrowserBridge && CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build ./cmd/voiceinput-bridge)

# 3. 既有浏览器真实 P2P 套件 10/10 零回归
(cd BrowserBridge/tests/p2p && npx vitest run)

# 4. 确定性隐私、高风险路径与规范门禁（必须 0 blockers）
make preflight
```

随后按 `openspec/config.yaml` 触发 Team Mode Auto-Loop（`mr-preflight` → 独立 `team-mr-reviewer` → 低风险自动修复与 `team-simplify` → 重跑受影响测试，最多 2 轮），确认全绿后再合并并清理 worktree。
