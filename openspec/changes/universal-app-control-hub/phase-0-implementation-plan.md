# 应用控制 Phase 0 实施计划

> 执行时使用 `superpowers:executing-plans` 或 `superpowers:subagent-driven-development`，按任务核对验收证据。

**目标**　把现有功能分支收敛为可合并的浏览器兼容、共享 UI 和 macOS 分发底座。

**架构**　Go Bridge 保留原浏览器工具面和本地生命周期，增加 Phase 0 所需的应用工具及最小状态订阅。三端扩展使用共享组件及宿主适配层。在 macOS 包内分发 helper 和离线 HUD，由 App 管理连接，并和已运行的 Bridge 共用单例。

**工具**　Go 1.26、pnpm 12、Node.js 24、React、TypeScript、Swift 6、Xcode 27.3、OpenSpec。

**设计**　[收尾设计](closeout-design.md)、[原任务](tasks.md)、[Bridge 协议](specs/app-control-hub/spec.md)、[共享 UI](specs/shared-hud-and-configurator/spec.md)。

## 约束

- 在现有 `.worktrees/universal-app-control-hub` 继续。先审查本地改动，按路径保全后纳入已发布 Preview 的主线基线。
- 保持浏览器侧授权语义、单应用作用域、`voiceinput-mcp` 独立、离线 HUD CSP 和用户数据的本地处理边界。Windows 验证 Go 函数和 amd64/arm64 零 CGO 构建。
- 工作区级 Xcode 构建使用 `-derivedDataPath "$WORKTREE_ROOT/DerivedData"` 和 `-clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages"`。

## 评审重点

- 旧浏览器 MCP 客户端仍能初始化和枚举原有 17 个工具及其输入 schema。
- 共享面板：待机、审批、接管和停止映射保留原语义，Safari 宿主保留 Shadow DOM 和抽屉关闭。
- 从干净 checkout 安装，CI 与本地使用同一 lockfile 和 esbuild 策略。
- 遇到旧的健康 daemon、已停止状态或崩溃保护，App 根据能力和生命周期结果降级。
- `app_*` 的新行为有回归覆盖，已运行的浏览器与外部 MCP 会话在 App 退出后继续使用共享 daemon。

### Task 1: 验收与补齐 Bridge 底座

**文件**　`BrowserBridge/internal/{appdriver,policy,mcpserver}/`、`BrowserBridge/cmd/voiceinput-bridge/main.go` 及其测试。以 `b8b4f5d` 的实现为起点。

**接口**　通过与旧版相同的 `mcp-stdio` 命令连接，`initialize` 和 `tools/list` 返回兼容的 17 个历史工具与当前 6 个 `app_*`。`app_session_start`/`app_call_tool` 执行既有租约和授权约束。尚无驱动的应用在目录可见时标为不可用。

- [x] 分别从主线基线和当前分支构建 Bridge。在独立运行目录对比旧浏览器工具名和输入 schema，并在新分支验证完整的 `app_*` 集合。
- [x] 补齐对比发现的 Phase 0 兼容缺口。现有单应用租约、未批准调用和未接入应用测试为回归门禁，浏览器端的回话协议保持兼容。
- [x] 运行 `(cd BrowserBridge && go vet ./... && go test -race -count=1 ./...)` 和 `make -C BrowserBridge build-darwin build-windows`。以三种目标二进制实际生成作为构建证据。

### Task 2: 共享 UI、三端挂载和 workspace

**文件**　根 `pnpm-workspace.yaml`、`pnpm-lock.yaml`，`Packages/VoiceControlUI/`、`BrowserExtension/src/shared/ui/{PanelApp,control-bridge-adapter}.*`、三个 `BrowserExtension/src/targets/` 入口、`Makefile`、`scripts/harness/mr-preflight.mjs`，以及引用浏览器锁文件的 GitHub Actions。

**接口**　保留 `adaptBrowserBridgeToControlPanel(bridge: PanelClientBridge): ControlPanelBridge` 和浏览器侧 `PanelApp` 的入口签名。共享面板从这些宿主消费统一任务、审批和手动撤销状态。原设置、语音互动和宿主布局通过已有宿主组件与插槽接回。

- [x] 以 `PanelClientBridge` 和当前 snapshot 类型为准，覆盖任务状态、时间线、代理可用性、撤销能力和审批结果转换。让新增的测试在原错误映射上复现失败。
- [x] 修适配并让 `PanelApp` 从实际入口渲染共享组件。将已有设置、免责声明、配对、语音/文字输入、审批和接管相应的行为测试挂在共享入口下，保持 Safari 抽屉关闭和样式隔离。
- [x] 合并根锁文件与 esbuild 安装策略，更新 CI 缓存/安装以及 Harness 的 UI 测试映射。在干净 checkout 验证 `pnpm install --frozen-lockfile`，然后执行共享 UI `lint`、`typecheck`、`test`、`build:hud` 和扩展 `lint`、`typecheck`、`test`、`build:all`。扩展 Biome 的既有基线与此次改动问题分别记录。
- [x] 运行 `pnpm --dir BrowserExtension exec vitest run --root ../BrowserBridge/tests/p2p --environment happy-dom p2p.test.ts`，使用合入主线后的 `VOICEINPUT_BRIDGE_BIN` 路径，确认 P2P 10/10。运行既有 Deep Verify Chromium MV3 smoke，分别记录三个浏览器的实际验收范围。

### Task 3: 包内分发、健康订阅与生命周期

**文件**　`project.yml`、`App/VoiceInputApp.swift`、新增 `App/AppControl/BridgeDaemonManager.swift`，以及 `BrowserBridge/internal/control/{rpc,server}.go` 和相应测试；构建入口沿用仓库脚本。

**接口**　包内固定路径 `Contents/Helpers/voiceinput-bridge`、`Contents/Resources/VoiceControlUI/index.html` 和 `Contents/MacOS/voiceinput-mcp`。在现有私有 UDS NDJSON RPC 上提供可选 `bridge.subscribe_status` 流，首帧报告能力与连接状态，后续推送状态变化。旧 daemon 返回未知方法时，App 保持可用的浏览器连接并标记新增能力未就绪。原 `bridge.health`、shim 和 MCP 会话继续使用原接口。

- [x] 在现有 Go 控制面测试覆盖订阅首帧、状态变化、取消和断线；验证原 RPC 与两个 shim 请求同时可用。状态通知仅传必要运行元数据。
- [x] 将 helper 和 HUD 放进指定 bundle 路径，使产物缺失时构建报错。用隔离 Xcode Release build 验证可执行权限、离线资源和原 `voiceinput-mcp`。用 Preview 的签名与归档步骤验收合成包。
- [x] 从 macOS 正常启动路径启动 `BridgeDaemonManager`，把健康检查、状态订阅和重连放在异步生命周期里。复用已运行的单例；在实例退出后按现有启动规则尝试启动包内 helper。App 退出时释放自己的观察，daemon 留给已有浏览器和外部 MCP 会话。
- [x] 用实际包内 helper 和独立编译的 Swift observer 在隔离目录验证冷启动、已存在实例、健康旧 daemon、正常断线重连、显式停止、崩溃保护和 App 退出后的客户端连接。通过进程 RSS 核对无任务时 ≤ 30 MB。记录各场景使用的实际二进制与结果。

### Task 4: 交付验收记录

- [x] `make preflight BASE=origin/main`，按仓库流程独立审查隐私、协议、并发和生命周期，运行 scoped simplify，重跑受影响的构建和测试。
- [x] 在 `tasks.md` 仅勾选证据已齐的 Phase 0 项。将 TypeScript、Go、P2P、Chromium、macOS 安装包和启动证据关联到验收提交。
- [x] 准备独立可评审的 Phase 0 变更。将已实施范围和 Phase 1–3 后续任务保留在当前 OpenSpec change 中，等待合并评审。

## 验收记录

| 范围 | 结果 |
| --- | --- |
| 主线 Preview | `edea1a1` 的 GitHub Actions run `52075235276` 成功。下载全部 7 个公开 ZIP，`SHA256SUMS.txt` 7/7 通过。两份 macOS ZIP 解包通过，应用和 Safari 包装器的严格深层 ad-hoc 签名验证通过。 |
| Go 与 MCP | `go vet ./...`、`go test -race -count=1 ./...`；macOS arm64 与 Windows amd64/arm64 零 CGO 构建。真实 stdio MCP 验证 17 个旧工具和精确输入 schema 不变，新增 6 个 `app_*`。桌面与浏览器各自只能结束本宿主的会话。控制面订阅覆盖首帧、去重推送、取消、关闭、旧版 `-32601`、健康检查和两个 shim。 |
| 共享 UI | 无 `node_modules` 的导出 checkout 通过 pnpm 12 `--offline --frozen-lockfile`，离线 HUD 和三个扩展构建通过。共享 UI Biome、两套 TypeScript、共享 UI 6/6、扩展 37/37、契约验证和 P2P 10/10 通过。真实 Chromium 加载 MV3，和真实 Bridge 完成配对、MCP snapshot/click/screenshot。Safari/Firefox 通过构建、契约和 P2P；桌面宿主交互尚未实测。扩展全目录 Biome 在基线已有 54 错误、17 警告，本次改动路径通过 Biome。 |
| macOS App | `0233985` 的隔离 Xcode Release 候选包通过 ad-hoc 签名、ZIP 完整性及解包后的 `codesign --verify --deep --strict`。解包后的 `VoiceInput`、`voiceinput-mcp` 和 Go helper 均可执行，`WKWebView.loadFileURL` 成功挂载包内离线 HUD。隔离 Swift observer 使用包内 helper 和真实旧 helper，验证冷启动、单例复用、正常断线重连、观察进程退出后 MCP 可用、旧版降级与自然退出后接替、显式停止和崩溃保护。空闲 RSS 约 13.5 MiB。App 启动入口已编译，观察场景在独立 Swift 进程运行。 |
| 仓库门禁 | `make preflight BASE=origin/main` 0 blocker；Harness 29/29；SwiftPM 20/20。独立审查确认宿主租约隔离与 HUD 文件加载修复，结论为 APPROVE。 |

Phase 1 接入真实桌面驱动前，需要验证 checkpoint 回滚的会话所有权与本地确认，以及宿主操作并发停止语义。
