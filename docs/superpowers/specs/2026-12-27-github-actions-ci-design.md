# VoiceInput GitHub Actions 流水线编排设计

- **日期**：2026-12-27
- **仓库**：`AmatsuZero/VoiceInput`（公开仓库，严格控制 `macos-26` Runner 额度）
- **目标范围**：macOS Swift 主程序与核心服务（`VoiceInputCore` / `VoiceInput` / `voiceinput-mcp` / `VoiceInputPerformanceTests`）、Go 本地伴生服务与 MCP（`BrowserBridge`）、三端浏览器插件（Chrome/Edge、Safari、Firefox MV3）以及双端真实 P2P 端到端测试。

---

## 1. 意图与核心约束

### 为什么需要这套流水线
本地设备算力与多平台测试环境有限，需要借助 GitHub Actions 自动验证全仓库三个技术栈（Swift 6 / Go 1.26 / TypeScript + React 19）的构建、测试与跨端联调，同时最大限度节省 `macos-26` Runner 分钟数。

### 目标（Goals）
1. **高频变更零 macOS 消耗**：改动 Go `BrowserBridge`、三端插件源码或文档时，全部验证在 `ubuntu-latest` 上并发完成，耗时控制在 1–2 分钟内。
2. **跨栈真实 P2P 端到端闭环上云**：将 `BrowserBridge/tests/p2p/p2p.test.ts` 的 7 组真实回环套接字 P2P 用例下沉到 `ubuntu-latest`，每次 PR/push 自动回归。
3. **macOS 精确按路径触发**：仅在 Swift 代码或 Safari 专属文件发生变更（或手动触发）时才启动 `macos-26` Runner，并且无条件覆盖本地签名参数，避免无证书导致的构建失败。
4. **深度验证与日常门禁解耦**：真实浏览器加载三端产物校验、耗时的 Release 性能基准（`VoiceInputPerformanceTests`）以及制品归档放到独立按需/定时工作流，不拖慢日常 PR。

### 非目标与反目标（Non-Goals / Anti-Goals）
- **不做正式发布签名与公证（Notarization / AMO Signing / Chrome Web Store 自动上架）**：v1 流水线聚焦持续验证与未签名制品归档，不在公开仓库引入 Apple 开发者私钥。
- **反目标**：任何只改文档、Go 代码或 Chrome/Firefox 代码的提交触发 `macos-26`；同一分支快速连续 push 导致多个旧 macOS 任务并发排队烧额度。

---

## 2. 方案对比与选型（Approaches）

| 方案 | 编排方式 | 权衡 | 结论 |
| --- | --- | --- | --- |
| **方案一：双工作流分层门禁（`ci.yml` + `deep-verify.yml`）** | 高频 `ci.yml` 全部 Linux 必跑（含 Linux 化后的 7 组 P2P）+ `macos-26` 严格路径过滤；深度 `deep-verify.yml` 按需/定时跑真浏览器加载烟雾、性能基准与制品打包 | 日常改 Go/插件 0 macOS 消耗；改 Swift 时 PR 即刻有云端编译兜底；深度验收不拖慢 PR。仅需维护 1 个轻量浏览器烟雾脚本 | **已选定** |
| **方案二：极简单文件 `ci.yml`** | 仅保留高频 5 Job，不做真浏览器拉起，性能测试靠手动开关 | 维护最轻，但缺少真实浏览器内核加载 MV3 产物与 AMO 规范校验 | 备选 |
| **方案三：PR 阶段零 macOS** | PR 全部跑 `ubuntu-latest`，所有 `macos-26` 延后至合并 `main` / Tag / 手动 | macOS 额度最省，但改 Swift 代码在 PR 合并前缺少云端编译反馈 | 放弃 |

*(每次 PR 无条件跑全量 macOS 的重型方案因直接违背严格省额度约束已提前排除。)*

---

## 3. 详细编排设计

### 3.1 拓扑总览

```text
Push / PR ──▶ .github/workflows/ci.yml (concurrency: cancel-in-progress)
                 ├── changes (ubuntu-latest, dorny/paths-filter)
                 ├── go-bridge (ubuntu-latest) ── Go race 测试 + 4 平台零 CGO 编译
                 ├── browser-extension (ubuntu-latest) ── tsc + 35 Vitest + 3 端 MV3 打包
                 ├── p2p-e2e (ubuntu-latest, needs: go-bridge) ── 7 组真实 Go↔插件 P2P 闭环
                 ├── macos-swift (macos-26, 仅 Swift 路径改动) ── swift test + 无签名 xcodebuild
                 └── safari-xcode (macos-26, 仅 Safari 路径改动) ── build-safari.sh + 无签名 xcodebuild

Manual / Weekly / Tag ──▶ .github/workflows/deep-verify.yml (concurrency: cancel-in-progress)
                 ├── browser-real-smoke (ubuntu-latest) ── 真 Chromium 加载 chrome-mv3 + Mozilla addons-linter 校验 firefox-mv3
                 ├── release-artifacts-linux (ubuntu-latest) ── 打包上传 3 端扩展 zip + 多平台 voiceinput-bridge
                 └── macos-deep (macos-26, 可勾选跳过) ── VoiceInputPerformanceTests (Release) + Safari Xcode 打包验证
```

### 3.2 工作流 1：`.github/workflows/ci.yml`（日常门禁）

- **触发条件**：
  - `push` 到 `main`
  - `pull_request` 到 `main`
  - `workflow_dispatch`（支持手动勾选 `force_macos: boolean` 强制全量跑 macOS）
- **防堆积机制**：
  - `concurrency: { group: ci-${{ github.workflow }}-${{ github.ref }}, cancel-in-progress: true }`
  - 每个 Job 设置合理 `timeout-minutes`（Linux 10 min，macOS 20 min），防止异常挂死消耗配额。
- **权限最小化**：`permissions: { contents: read }`。
- **Job 明细**：
  1. **`changes`（`ubuntu-latest`）**：使用 `dorny/paths-filter@v3` 输出 `swift` 与 `safari` 两个布尔标记：
     - `swift`：`App/**`、`MCPBridge/**`、`Packages/**`、`Resources/**`、`Tests/**`、`project.yml`、`VoiceInput.xcodeproj/**`、`.github/workflows/ci.yml`
     - `safari`：`BrowserExtension/src/targets/safari/**`、`BrowserExtension/scripts/build-safari.sh`
  2. **`go-bridge`（`ubuntu-latest`）**：
     - `actions/setup-go@v5` 读取 `BrowserBridge/go.mod`（自动对齐 Go 1.26.x + 开启缓存）。
     - 运行 `go test -race -count=1 ./...`（覆盖全部 12 个测试包 + 4 套集成测试）。
     - 运行 `make build-darwin build-windows` 并额外交叉编译 `linux/amd64` 二进制（`dist/voiceinput-bridge-linux-amd64`），以短期 Artifact（`retention-days: 1`）供 `p2p-e2e` 直接复用。
  3. **`browser-extension`（`ubuntu-latest`）**：
     - `pnpm/action-setup@v4` + `actions/setup-node@v4`（Node 24 + `cache: pnpm`，锁定 `BrowserExtension/pnpm-lock.yaml`）。
     - `pnpm install --frozen-lockfile` → `pnpm typecheck` → `pnpm test`（全部 35 项测试）→ `pnpm build:all`（同时构建 `dist/chrome-mv3`、`dist/safari-mv3`、`dist/firefox-mv3`）。
     - 快速校验三端产物关键文件存在且 `manifest.json` 合法 JSON。
  4. **`p2p-e2e`（`ubuntu-latest`，`needs: [go-bridge]`）**：
     - 下载 `go-bridge` 产出的 `voiceinput-bridge-linux-amd64` 并 `chmod +x`。
     - 安装 `BrowserExtension` 依赖（命中 pnpm 缓存），设置 `VOICEINPUT_BRIDGE_BIN` 指向该 Linux 二进制，通过 `pnpm --dir BrowserExtension exec vitest run ../BrowserBridge/tests/p2p/p2p.test.ts` 跑完全部 7 组真实跨栈 P2P 端到端测试。
  5. **`macos-swift`（`macos-26`，条件：`needs.changes.outputs.swift == 'true' || inputs.force_macos == true`）**：
     - 先跑 `swift test --package-path Packages/VoiceInputCore`（覆盖 7 个核心测试文件，含 `MCPContractTests`、`AudioPipelineAndVADTests` 等）。
     - 再跑无签名主应用与 CLI 构建：
       `xcodebuild -project VoiceInput.xcodeproj -scheme VoiceInput -configuration Debug -destination 'platform=macOS,arch=arm64' CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="" build`
  6. **`safari-xcode`（`macos-26`，条件：`needs.changes.outputs.safari == 'true' || inputs.force_macos == true`）**：
     - 构建 `dist/safari-mv3` → 执行 `./scripts/build-safari.sh` → 对生成的 `safari-xcode/VoiceInputSafariExtension/VoiceInputSafariExtension.xcodeproj` 执行无签名 `xcodebuild build`。

### 3.3 工作流 2：`.github/workflows/deep-verify.yml`（深度端到端与制品归档）

- **触发条件**：
  - `workflow_dispatch`（提供 `run_macos_deep: boolean`，默认 `true`）
  - `schedule`：每周日 UTC 02:00 定时巡检（低频，几乎不占月度额度）
  - `push` 标签 `v*`（发版前全量体检并产出可下载制品）
- **Job 明细**：
  1. **`browser-real-smoke`（`ubuntu-latest`）**：
     - 构建三端扩展产物。
     - **Chrome / Edge MV3 真浏览器烟雾**：执行 `BrowserExtension/scripts/smoke-browser-ext.mjs`，用 Playwright Chromium（`--headless=new --disable-extensions-except=dist/chrome-mv3 --load-extension=dist/chrome-mv3`）验证：
       1. MV3 Service Worker 正常拉起且无未捕获异常；
       2. 打开 `chrome-extension://<id>/sidepanel.html` 确认真实 React `PanelApp` 成功渲染（首次免责声明弹窗 / 标题栏可见）；
       3. 访问本地 HTTP 测试页确认 `content.js` 正常注入无报错。
     - **Firefox MV3 AMO 合规校验**：通过 `addons-linter`（Mozilla 官方校验引擎）对 `dist/firefox-mv3` 执行静态与 Manifest V3 合规检查，确保无错误项。
  2. **`artifacts-bundle`（`ubuntu-latest`）**：
     - 产出并上传可下载的扩展 zip（`chrome-edge-mv3.zip`、`firefox-mv3.zip`、`safari-mv3.zip`）与多平台 `voiceinput-bridge` 二进制（`retention-days: 14`）。
  3. **`macos-deep`（`macos-26`，受 `run_macos_deep` 开关控制）**：
     - 执行 `xcodebuild test` 运行 `VoiceInputPerformanceTests`（Release 配置、无签名覆写）并上传测试日志/报告；
     - 完整跑一遍 `build-safari.sh` + Safari Xcode Release 无签名构建。

---

## 4. 配套最小代码改动

1. **`BrowserBridge/tests/p2p/p2p.test.ts`（1 行兼容扩展）**：
   - 将 `BRIDGE_BIN` 改为优先读取 `process.env.VOICEINPUT_BRIDGE_BIN`，未设置时仍回退到原路径 `../../dist/voiceinput-bridge-darwin-arm64`，100% 保持本地 macOS 用法兼容。
2. **`BrowserExtension/scripts/smoke-browser-ext.mjs`（新增轻量脚本）**：
   - 仅在 `deep-verify.yml` 或手动联调时按需运行，不给 `BrowserExtension/package.json` 强绑 Playwright 重依赖（CI 中独立安装或 `npx` 执行，保证日常 `pnpm install` 轻量高速）。

---

## 5. 我已替你做出的默认工程决策（如有异议可随时调整）

- **公开仓库零私钥原则**：CI 全部采用命令行覆写无签名构建，不要求配置 Apple Developer 证书 Secrets。
- **Go / pnpm 缓存**：全部启用官方缓存并绑定锁文件（`go.sum`、`pnpm-lock.yaml`），避免每次重复下载。
- **真浏览器测试不污染日常依赖**：Playwright 与 `addons-linter` 只在 `deep-verify.yml` 中安装运行，不拖慢 `BrowserExtension` 日常开发与 `ci.yml`。
- **定时巡检频率设为每周一次**：既能定期兜底上游镜像/Xcode 更新，又几乎不消耗 macOS Runner 配额。
