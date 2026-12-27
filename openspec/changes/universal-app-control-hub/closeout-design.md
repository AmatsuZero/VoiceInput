# Preview 与应用控制 Phase 0 收尾设计

先恢复 `main` 的滚动 Preview 发布，再将 `universal-app-control-hub` 做到 Phase 0 可合并。Preview 给现有 macOS、Windows 和浏览器用户提供可下载的原型。Phase 0 给后续桌面应用适配提供经过浏览器回归验证的 Bridge、共享 UI 和 macOS 分发底座。

## 方案与取舍

1. **只恢复 Preview。** 发布路径最短，应用控制留在当前开发分支。
2. **恢复 Preview，再完成 Phase 0。** 先在主线基线修复发布，再在现有功能 worktree 上验收底座。用户选定此方案。两个里程碑各有可验收的产物，Preview 无需等待功能分支。
3. **继续做到 Blender 实机可用。** 能交付首次桌面应用控制体验，也需要实现外部 MCP、快照撤销和原生 HUD。该阶段沿用现有 OpenSpec 的独立验收。

## 里程碑一：滚动 Preview

在基于最新 `origin/main` 的独立修复分支处理 `.github/workflows/build-preview.yml`。失败任务已成功生成 `Build/Products/Release/VoiceInput.app`。`xcode-worktree-setup.sh` 配置了工作区自定义产物目录，归档步骤只在 `DerivedData` 搜索。Safari 包装器由同一个任务继续构建，也有独立的产物查找。[失败任务](https://github.com/AmatsuZero/VoiceInput/actions/runs/52063807101/job/160982694897)

让每次 Release 构建和它的归档步骤使用同一个明确的产物目录及 bundle 名称。保留 Xcode 工作区隔离和现有 ad-hoc 签名策略。归档前验证 bundle 主可执行文件及预期的嵌入项，主 App 检查 `voiceinput-mcp`，Safari 包装器检查 `.appex`。归档和签名错误由对应步骤直接报告。

合并前在独立 worktree 本地复现两条 macOS 构建、签名和归档命令。当前手动触发的远端工作流会进入公开发布步骤，因此远端 Preview 验证从修复进入 `main` 起进行。收尾证据是同一修复提交的 macOS 主包和 Safari 包装器均产生 ZIP，其他打包任务通过，GitHub 上的 `preview` 预发行版有对应资产和 `SHA256SUMS.txt`，发布说明中的来源提交与工作流一致。

## 里程碑二：应用控制 Phase 0

以现有 `feat/universal-app-control-hub` 的两个提交和工作区改动为起点。先审查并保全现有改动，再纳入已验证的主线基线。沿用已有 [Phase 0 任务](tasks.md) 中的三组改动。

- **Go Bridge。** 复用已提交的 `AppDriver`、`PolicyEngine` 和 `app_*` 实现。在 Phase 0 打通浏览器驱动，未接入的桌面应用维持不可用状态。既有 `voiceinput-browser` 客户端配置仍可使用，17 个 `browser_*` 工具的名字和输入 schema 保持兼容。同一会话枚举 6 个 `app_*` 控制工具。保留本地授权与单应用作用域约束，`voiceinput-mcp` 继续作为独立服务。
- **共享 UI。** 使用根 pnpm workspace 和统一锁文件，接齐 `esbuild` 安装策略、GitHub Actions 缓存、frozen install 和仓库预检。以当前 `PanelClientBridge` 为准修正适配，Chrome side panel、Safari Shadow DOM 抽屉和 Firefox sidebar 从各自宿主进入同一共享面板。保留各端的配对与免责声明、站点设置、语音/文字输入、确认与人工接管、时间线和停止操作。浏览器继续按手动撤销能力显示。Swift 宿主所需的 HUD 资源构建为离线包。
- **macOS 集成。** 构建时生成 Go arm64 helper 和离线 HUD，分别归档进 `Contents/Helpers/voiceinput-bridge` 和 `Contents/Resources/VoiceControlUI/`，沿用 `Contents/MacOS/voiceinput-mcp`。App 在正常启动路径异步探测 `bridge.health`。无实例时由 `BridgeDaemonManager` 启动包内 helper，遇到已运行实例时连现有实例并以健康响应判断是否可用。复用单例、用户停止状态和崩溃保护。RPC 在本地 UDS 上提供异步请求、最小状态订阅和断线重连；协议新增能力兼容现有 shim 与旧 daemon。App 退出时取消自身观察，保留共享 Bridge 供浏览器和外部 MCP 会话继续使用。

已运行的旧 daemon 继续提供既有浏览器能力。Hub 就绪需要探测新增能力，`bridge.health` 成功只能说明基础连接可用。旧 daemon 正常停止后，App 在现有生命周期规则允许启动时使用包内 helper；由此保全在途浏览器和外部 MCP 会话。

本阶段交付打包与后台连接能力。Blender 实机操作、全局悬浮窗、设置页、一键安装和外部 AI 客户端配置属于 Phase 1；达芬奇及 Photoshop 沿用 Phase 2、3。

## Phase 0 验收

| 验收项 | 需要的证据 |
| --- | --- |
| Go 与工具兼容 | 全量 `go vet`、`go test -race`；macOS arm64、Windows amd64 和 arm64 零 CGO 构建；旧 MCP 配置的 `initialize` 和 `tools/list` 兼容；单应用作用域及授权测试通过。 |
| 共享面板与三端入口 | 干净 checkout 的 pnpm frozen install；共享库与扩展的 Biome、类型检查、测试和构建；覆盖三个实际挂载入口及原有交互。运行真实 Go 二进制的多浏览器 P2P 10/10 和现有真实 Chromium 扩展 smoke。分别记录自动化用例、真实浏览器进程和实际桌面 UI 的覆盖。 |
| macOS 分发与启动 | Worktree 私有 DerivedData 和 SourcePackages；验证 `.app` 内两个可执行文件和 HUD 入口，校验 HUD 离线资源。用隔离运行目录验证冷启动、附着现有实例、兼容旧 daemon、断线恢复、尊重停止状态、退出后共享 daemon 仍可用，并记录空闲 Bridge RSS ≤ 30 MB。 |
| 合并准备 | 按 OpenSpec 运行 preflight、独立评审、simplify 和受影响测试复跑。只更新 Phase 0 实测完成的勾选项。产出独立可评审的 Phase 0 变更和验收记录，待评审后合并。 |

构建编排、Swift UDS 客户端的具体实现和测试夹具沿用仓库现有做法，由实现者决定。测试使用隔离的运行目录、配置和浏览器资料，日志仅记录脱敏状态。
