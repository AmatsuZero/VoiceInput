# VoiceInput GitHub Actions 流水线实施计划（V2 · 对齐 10 组 P2P 与三端运行态）

> **依据设计稿**：`docs/superpowers/specs/2026-12-27-github-actions-ci-design.md`  
> **隔离工作区**：`.worktrees/github-actions-ci`（分支 `chore/github-actions-ci`，已 rebase 至最新 `main` 含 `56e33ef`）

---

## 目标产物清单

| 文件路径 | 操作 | 用途 |
| --- | --- | --- |
| `docs/superpowers/specs/2026-12-27-github-actions-ci-design.md` | 更新 | V2 全端闭环设计文档（含 Firefox 运行态验证边界说明） |
| `docs/superpowers/plans/2026-12-27-github-actions-ci-plan.md` | 更新 | 本实施计划 |
| `BrowserBridge/Makefile` | 已完成 | 新增 `build-linux` 目标，与 `build-darwin` / `build-windows` 对齐四平台产物路径 |
| `BrowserBridge/internal/lifecycle/process_unix.go` + `process_start_{darwin,other}.go` | 已完成 | 拆分 `darwin` 专属 `unix.SysctlKinfoProc`，确保 `linux/amd64` 零 CGO 静态编译与 `go vet` 通过 |
| `BrowserBridge/tests/p2p/p2p.test.ts` | 已完成 | `VOICEINPUT_BRIDGE_BIN` 环境变量兼容与多平台回退解析，覆盖最新 10/10 多浏览器 P2P 用例 |
| `BrowserExtension/scripts/verify-contracts.mjs` | 新增 | 校验 4 份 macOS/Windows Native Messaging 清单、Firefox `gecko.id` ↔ `allowed_extensions` 一致性及三端 MV3 产物完整性 |
| `BrowserExtension/scripts/smoke-browser-ext.mjs` | 升级 | 新增 `VOICEINPUT_BRIDGE_BIN` 真 Bridge 联调闭环（真 `daemon` + 6 位配对 + `bridge.health` + 真 `mcp-stdio` `snapshot`/`click`/`screenshot`/`session_end`） |
| `.github/workflows/ci.yml` | 升级 | 补齐 `go-bridge-windows`（`windows-latest`）、`verify-contracts.mjs`、10 组 `p2p-e2e`、扩展 `safari` 触发路径并预留 `windows_app` 过滤位 |
| `.github/workflows/deep-verify.yml` | 升级 | 补齐真 Chromium ↔ 真 `voiceinput-bridge` 烟雾闭环、`go-bridge-windows`、4 份 Native Messaging 清单归档，以及 `macos-deep` 顺路跑原生 macOS Go `-race` 与 `darwin-arm64` 10 组 P2P |

---

## 增量实施与验证任务

### Task A：跨端契约静态校验脚本（`BrowserExtension/scripts/verify-contracts.mjs`）
- 校验 `BrowserBridge/platform/{macos,windows}/*.json` 全部 4 份文件（`com.daubert.voiceinput.bridge.chrome.json` ×2 与 `com.voiceinput.browser_bridge.firefox.json` ×2）：合法 JSON、`type === 'stdio'`、`name === 'com.voiceinput.browser_bridge'`。
- 校验两份 Firefox 清单 `allowed_extensions` 均包含 `BrowserExtension/dist/firefox-mv3/manifest.json` 的 `browser_specific_settings.gecko.id`。
- 校验 `dist/{chrome,safari,firefox}-mv3` 的 `manifest_version === 3`、必需权限与核心产物文件。
- **验证**：Biome 检查 0 错误，`node BrowserExtension/scripts/verify-contracts.mjs` 实跑通过。

### Task B：升级 `BrowserExtension/scripts/smoke-browser-ext.mjs` 支持真 `voiceinput-bridge` 全闭环
- 保留无 `VOICEINPUT_BRIDGE_BIN` 时的纯扩展基础冒烟模式。
- 当传入 `VOICEINPUT_BRIDGE_BIN` 时：
  1. 在 `19210`–`19212` 中选取空闲端口启动真实 `voiceinput-bridge daemon --mock-voice`；
  2. Chromium 加载 `dist/chrome-mv3`，打开 `sidepanel.html` 完成免责声明勾选同意，通过 UDS RPC `bridge.get_pairing_code` 核对 6 位配对码并点击确认配对，轮询 `bridge.health` 验证真实 `chrome / websocket` 注册成功；
  3. 保持本地测试页为当前活动标签页，启动真实 `voiceinput-bridge mcp-stdio` 发起 `browser_session_start`，在 `sidepanel.html` 触发接受授权按钮，依次执行 `browser_snapshot`、`browser_click`（断言真实 DOM `#click-count === "1"`）、`browser_screenshot`（断言返回有效 `image/jpeg` Base64 数据）与 `browser_session_end`。
- **验证**：`node --check` 与 Biome 0 错误；若本机具备 Chromium/Playwright 则直接本地端到端实跑验证。

### Task C：升级 `.github/workflows/ci.yml` 与 `.github/workflows/deep-verify.yml`
- `ci.yml`：
  - `changes` 补充 `bridge`、`ext_shared`、`BrowserExtension/scripts/build-extension.mjs`，并预留 `windows_app` 扩展位；
  - 新增 `go-bridge-windows`（`windows-latest`，`needs: changes`，`bridge == 'true' || workflow_dispatch`），运行原生 Windows `go test -race -count=1 ./...`、零 CGO 编译与 Windows Native Messaging 清单校验；
  - `browser-extension` 改用 `node scripts/verify-contracts.mjs` 完成全量契约与产物检验；
  - `p2p-e2e` 对齐主干 10/10 多浏览器 P2P 套件；
  - `safari-xcode` 在 `safari` 路径改动或 `push` 到 `main` 且 `ext_shared` 改动时触发。
- `deep-verify.yml`：
  - `browser-real-smoke` 构建 `linux/amd64` `voiceinput-bridge` 并通过 `VOICEINPUT_BRIDGE_BIN` 驱动真实 Chromium ↔ 真 Bridge 全闭环，同时执行 `verify-contracts.mjs` 与 Mozilla `addons-linter`；
  - 新增 `go-bridge-windows`（`windows-latest`）必跑原生 Windows Go `-race` 测试；
  - `artifacts-bundle` 追加归档 4 份 macOS/Windows Native Messaging 清单并统一写入 `SHA256SUMS.txt`；
  - `macos-deep`（`macos-26`）顺路执行原生 macOS `BrowserBridge` `go vet` + `go test -race -count=1 ./...` + `make build-darwin` + 10/10 `p2p.test.ts`（覆盖 `*_darwin.go` 与 Safari `.appex` 路径）。

### Task D：全量本地验证与提交
- 校验两个 YAML 语法与结构合法；
- 验证 `GOOS=linux` 与 `GOOS=windows` 双平台 `go vet ./...`、macOS `go test -race -count=1 ./...` 与 4 平台零 CGO 编译；
- 验证 `BrowserExtension` `tsc` + 35/35 Vitest + `build:all` + `verify-contracts.mjs` + Biome（新增/修改脚本 0 错误）；
- 实跑最新 **10 / 10 `p2p.test.ts`** 与 `test-harness.mjs`、`make preflight`（0 Blockers）；
- 提交并汇报完整验证结果。
