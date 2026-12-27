# VoiceInput GitHub Actions 流水线实施计划

> **依据设计稿**：`docs/superpowers/specs/2026-12-27-github-actions-ci-design.md`  
> **实施策略**：严格遵守仓库 `team-worktree-lifecycle` 规范，在独立 worktree `.worktrees/github-actions-ci`（分支 `ci/github-actions-ci`）内完成全部变更、本地自验与提交，不触碰主工作目录中其他未提交改动。

---

## 目标产物清单

| 文件路径 | 操作 | 用途 |
| --- | --- | --- |
| `docs/superpowers/specs/2026-12-27-github-actions-ci-design.md` | 纳入分支提交 | 已确认的分层 CI 设计文档 |
| `docs/superpowers/plans/2026-12-27-github-actions-ci-plan.md` | 纳入分支提交 | 本实施计划 |
| `BrowserBridge/Makefile` | 更新 | 新增 `build-linux` 目标，产出 `dist/linux-amd64/voiceinput-bridge` 零 CGO 二进制 |
| `BrowserBridge/tests/p2p/p2p.test.ts` | 最小更新 | `BRIDGE_BIN` 支持优先读取 `process.env.VOICEINPUT_BRIDGE_BIN`，未设置时保留原 macOS 默认路径，兼容本地与 Linux CI |
| `BrowserExtension/scripts/smoke-browser-ext.mjs` | 新增 | 真 Chromium 加载 `dist/chrome-mv3` 烟雾验证脚本（独立于 `package.json` 日常依赖，仅在 `deep-verify.yml` 或手动调试时执行） |
| `.github/workflows/ci.yml` | 新增 | 日常 PR / push 门禁：Linux 并发跑 Go、三端插件、7 组跨栈 P2P 与仓库 harness；`macos-26` 按路径严格按需触发 Swift 与 Safari Xcode |
| `.github/workflows/deep-verify.yml` | 新增 | 每周 / `v*` Tag / 手动触发：真浏览器 MV3 加载烟雾 + Mozilla `addons-linter` 校验 Firefox MV3 + 制品打包上传 + 可选 `macos-26` 性能基准与 Safari Release 验证 |

---

## 分步实施任务

### Task 1：创建隔离 Worktree 并同步设计文档与计划
- **步骤**：
  1. 在仓库根目录执行 `make worktree-new NAME=github-actions-ci PREFIX=ci`（基于最新 `main` 创建 `.worktrees/github-actions-ci` 与分支 `ci/github-actions-ci`）。
  2. 将 `docs/superpowers/specs/2026-12-27-github-actions-ci-design.md` 与 `docs/superpowers/plans/2026-12-27-github-actions-ci-plan.md` 移入 `.worktrees/github-actions-ci/docs/superpowers/`（保持主工作目录干净，不干扰其他任务）。
- **验证**：`git -C .worktrees/github-actions-ci branch --show-current` 返回 `ci/github-actions-ci`。

---

### Task 2：打通 `BrowserBridge` Linux 编译与跨平台 P2P 入口
- **改动文件**：
  - `BrowserBridge/Makefile`：新增 `build-linux` 目标（`CGO_ENABLED=0 GOTELEMETRY=off GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/linux-amd64/$(BIN_NAME) ./cmd/voiceinput-bridge`），不影响原有 `build-darwin`、`build-windows` 与 `verify-all`。
  - `BrowserBridge/tests/p2p/p2p.test.ts`：
    ```ts
    const BRIDGE_BIN = process.env.VOICEINPUT_BRIDGE_BIN
      ? path.resolve(process.env.VOICEINPUT_BRIDGE_BIN)
      : path.resolve(__dirname, '../../dist/voiceinput-bridge-darwin-arm64');
    ```
    并在启动前检查文件存在性，给出清晰的构建指引报错。
- **验证**：
  - 在 worktree 中执行 `make -C BrowserBridge build-darwin build-windows build-linux` 确认 4 平台零 CGO 编译全部成功；
  - 用 `VOICEINPUT_BRIDGE_BIN=BrowserBridge/dist/darwin-arm64/voiceinput-bridge` 实跑 `BrowserBridge/tests/p2p/p2p.test.ts`，确认 **7 / 7 用例通过**（同时验证本地直接跑 `darwin-arm64` 零回归）。

---

### Task 3：编写轻量真浏览器扩展烟雾验证脚本
- **新增文件**：`BrowserExtension/scripts/smoke-browser-ext.mjs`
- **职责**：
  1. 启动本地回环 HTTP 静态页面（含输入框、按钮等标准 DOM 元素，用于验证 `content.js` 注入）。
  2. 通过动态加载 `playwright` 启动真实 Chromium 持久化上下文：
     `--headless=new --disable-extensions-except=<dist/chrome-mv3> --load-extension=<dist/chrome-mv3>`。
  3. 断言 3 项浏览器引擎级事实：
     - MV3 Service Worker 成功注册并解析出真实 `extensionId`，无未捕获异常；
     - 打开 `chrome-extension://<id>/sidepanel.html`，断言真实 React `PanelApp` 成功挂载（检测到 `.vi-panel` / 风险免责声明弹窗或顶栏元素），且零 `pageerror`；
     - 打开本地 HTTP 夹具页，断言 `content.js` 注入无报错且页面状态正常。
  4. 结束后确定性关闭浏览器上下文、临时 profile 目录与本地 HTTP 服务，输出结构化 JSON 摘要并以对应退出码返回。
  5. 若运行环境未安装 `playwright`，清晰提示 `npm i --no-save playwright && npx playwright install chromium`（不给 `BrowserExtension/package.json` 增加重依赖）。
- **验证**：
  - `node --check BrowserExtension/scripts/smoke-browser-ext.mjs` 语法检查通过；
  - 通过 `BrowserExtension` 的 Biome lint 检查（`pnpm --dir BrowserExtension lint`）。

---

### Task 4：编写日常门禁工作流 `.github/workflows/ci.yml`
- **触发与并发**：
  - `push`（`branches: [main]`）、`pull_request`（`branches: [main]`）、`workflow_dispatch`（入参 `force_macos: boolean`，默认 `false`）。
  - `permissions: { contents: read }`。
  - `concurrency: { group: ci-${{ github.workflow }}-${{ github.ref }}, cancel-in-progress: true }`。
- **6 个 Job 编排**：
  1. **`changes`（`ubuntu-latest`，5 min）**：`dorny/paths-filter@v3` 输出：
     - `swift`：`App/**`、`MCPBridge/**`、`Packages/**`、`Resources/**`、`Tests/**`、`project.yml`、`VoiceInput.xcodeproj/**`、`.github/workflows/ci.yml`
     - `safari`：`BrowserExtension/src/targets/safari/**`、`BrowserExtension/scripts/build-safari.sh`
     - `harness`：`scripts/harness/**`、`Makefile`
  2. **`go-bridge`（`ubuntu-latest`，10 min）**：
     - `actions/setup-go@v5`（`go-version-file: BrowserBridge/go.mod`，`cache-dependency-path: BrowserBridge/go.sum`）
     - `go vet ./...` → `go test -race -count=1 ./...` → `make build-darwin build-windows build-linux`
     - 上传 `voiceinput-bridge-linux-amd64` 临时 Artifact（`retention-days: 1`）
  3. **`browser-extension`（`ubuntu-latest`，10 min）**：
     - `pnpm/action-setup@v4` + `actions/setup-node@v4`（Node 24，`cache: pnpm`，`cache-dependency-path: BrowserExtension/pnpm-lock.yaml`）
     - `pnpm install --frozen-lockfile` → `pnpm lint` → `pnpm typecheck` → `pnpm test` → `pnpm build:all`
     - 校验 `dist/chrome-mv3`、`dist/safari-mv3`、`dist/firefox-mv3` 的 `manifest.json`、入口脚本与 UI 页面齐全且合法
  4. **`p2p-e2e`（`ubuntu-latest`，10 min，`needs: [go-bridge]`）**：
     - 下载 `voiceinput-bridge-linux-amd64` 并 `chmod +x`
     - 安装 `BrowserExtension` 依赖（命中缓存）
     - 运行 `VOICEINPUT_BRIDGE_BIN=... pnpm --dir BrowserExtension exec vitest run ../BrowserBridge/tests/p2p/p2p.test.ts`
  5. **`harness-check`（`ubuntu-latest`，5 min，`needs: [changes]`，条件：`needs.changes.outputs.harness == 'true' || github.event_name == 'workflow_dispatch'`）**：
     - 运行 `node scripts/harness/test-harness.mjs`，保障仓库 Git Hooks / Worktree 脚手架不退化
  6. **`macos-swift`（`macos-26`，20 min，`needs: [changes]`，条件：`needs.changes.outputs.swift == 'true' || inputs.force_macos == true`）**：
     - `swift test --package-path Packages/VoiceInputCore`
     - `xcodebuild -project VoiceInput.xcodeproj -scheme VoiceInput -configuration Debug -destination 'platform=macOS,arch=arm64' CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="" build`
  7. **`safari-xcode`（`macos-26`，15 min，`needs: [changes]`，条件：`needs.changes.outputs.safari == 'true' || inputs.force_macos == true`）**：
     - 安装 `BrowserExtension` 依赖 → `pnpm build:safari` → `./scripts/build-safari.sh`
     - 对 `BrowserExtension/safari-xcode/VoiceInputSafariExtension/VoiceInputSafariExtension.xcodeproj` 执行无签名 `xcodebuild build`

---

### Task 5：编写深度验证与制品归档工作流 `.github/workflows/deep-verify.yml`
- **触发与并发**：
  - `workflow_dispatch`（入参 `run_macos_deep: boolean`，默认 `true`）
  - `schedule`：`cron: '0 2 * * 0'`（每周日 UTC 02:00）
  - `push`：`tags: ['v*']`
  - `permissions: { contents: read }`
  - `concurrency: { group: deep-verify-${{ github.ref }}, cancel-in-progress: true }`
- **3 个 Job 编排**：
  1. **`browser-real-smoke`（`ubuntu-latest`，15 min）**：
     - 构建三端扩展（`pnpm build:all`）
     - 临时目录安装 `playwright` + `chromium` 与 `addons-linter`（不写入仓库 `package.json` / `pnpm-lock.yaml`）
     - 执行 `node BrowserExtension/scripts/smoke-browser-ext.mjs` 验证真实 Chromium 加载 `dist/chrome-mv3` + `sidepanel.html` + `content.js`
     - 执行 `npx addons-linter BrowserExtension/dist/firefox-mv3 --output json` 验证 Firefox MV3 产物通过 Mozilla 官方 AMO 规范检查（0 errors）
  2. **`artifacts-bundle`（`ubuntu-latest`，15 min）**：
     - 构建三端扩展并打包 `voiceinput-ext-chrome-edge-mv3.zip`、`voiceinput-ext-firefox-mv3.zip`、`voiceinput-ext-safari-mv3.zip`
     - 构建多平台零 CGO `voiceinput-bridge`（`darwin/arm64`、`windows/amd64`、`windows/arm64`、`linux/amd64`）并附带 `SHA256SUMS.txt`
     - 通过 `actions/upload-artifact@v4` 归档（`retention-days: 14`）
  3. **`macos-deep`（`macos-26`，25 min，条件：`github.event_name != 'workflow_dispatch' || inputs.run_macos_deep == true`）**：
     - 运行 `VoiceInputPerformanceTests`（Release 配置、无签名覆写）并上传测试日志 Artifact
     - 执行 `build-safari.sh` + Safari Xcode Release 无签名编译验证

---

### Task 6：全量本地校验、静态预检与提交
- **验证清单**：
  1. 用 Python `yaml.safe_load` / Ruby `YAML.safe_load` 校验 `.github/workflows/ci.yml` 与 `.github/workflows/deep-verify.yml` 语法合法、无重复 key 与非法表达式。
  2. 在 worktree 中完整跑一遍本地能复现的 CI 门禁命令：
     - `BrowserBridge`：`go vet ./...`、`go test -race -count=1 ./...`、`make build-darwin build-windows build-linux`
     - `BrowserExtension`：`pnpm lint`、`pnpm typecheck`、`pnpm test`、`pnpm build:all`
     - 跨栈 P2P：`VOICEINPUT_BRIDGE_BIN=... vitest run ../BrowserBridge/tests/p2p/p2p.test.ts`（验证 7 / 7 PASS）
     - `node scripts/harness/test-harness.mjs`
  3. 执行 `make preflight` 确认无静态检查阻塞项。
  4. 按规范在 `ci/github-actions-ci` 分支提交清晰的结构化 commit，并汇总验证结果与合并指引给你。
