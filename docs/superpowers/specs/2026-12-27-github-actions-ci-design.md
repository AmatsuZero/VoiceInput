# VoiceInput GitHub Actions 流水线编排设计（V2 · 全端闭环版）

- **日期**：2026-12-27
- **仓库**：`AmatsuZero/VoiceInput`（公开仓库，严格控制 `macos-26` Runner 额度）
- **主干基线**：对齐 `main`（含 `56e33ef` Chrome + Safari + Firefox 三浏览器支持与 10 组真实 P2P 联调套件）
- **目标范围**：macOS Swift 主程序与核心服务（`VoiceInputCore` / `VoiceInput` / `voiceinput-mcp` / `VoiceInputPerformanceTests`）、Go 本地伴生服务与 MCP（`BrowserBridge` Linux/macOS/Windows 原生运行态）、三端浏览器插件（Chrome/Edge、Safari、Firefox MV3）、跨端 Native Messaging 契约校验，以及真 Chromium 插件 ↔ 真 `voiceinput-bridge` 端到端闭环。

---

## 1. 意图与核心约束

### 为什么需要这套流水线
本地设备算力与多操作系统测试环境有限，需要借助 GitHub Actions 自动验证全仓库三个技术栈（Swift 6 / Go 1.26 / TypeScript + React 19）在 **Linux、Windows、macOS** 三大宿主上的构建、原生运行态测试与跨端联调，同时最大限度节省 `macos-26` Runner 分钟数。

### 目标（Goals）
1. **高频变更零 macOS 消耗**：改动 Go `BrowserBridge`、三端插件源码或文档时，全部核心验证在 `ubuntu-latest`（及改动 `BrowserBridge/**` 时的 `windows-latest`）并发完成。
2. **10 组多浏览器真实 P2P 端到端闭环上云**：将 `BrowserBridge/tests/p2p/p2p.test.ts` 全部 **10 组用例**（覆盖 Chrome WS、Safari `NativeMessagingTransport` 4 字节小端帧 + App Group `.appex` 预认证、Firefox `moz-extension://` 配对与重连、三浏览器并发在线定向路由与 `TASK_BUSY` 全机单例互斥）下沉至 `ubuntu-latest`，每次 PR/push 自动回归。
3. **补齐真实 Windows 原生运行态验证**：新增 `go-bridge-windows`（`windows-latest`），让 Named Pipe（`\\.\pipe\voiceinput-bridge-v1`）、`lock_windows.go` 单例锁、Job Object 进程树强杀与 Windows Native Messaging 清单在真 Windows 宿主上实跑 `-race` 测试，并预留 `feat/windows-mvp` 路径过滤扩展位。
4. **补齐真浏览器 MV3 运行态 ↔ 真 `voiceinput-bridge` 最后一段盲区**：在 `deep-verify.yml`（全跑在免费 `ubuntu-latest`）中用真实 Playwright Chromium 加载 `dist/chrome-mv3`，直连真实 `voiceinput-bridge daemon` 完成免责声明同意、6 位配对、`mcp-stdio` 外部授权、`browser_snapshot` + `browser_click` + `browser_screenshot` + `browser_session_end` 全闭环。
5. **跨端契约静态防漂移**：校验 `BrowserBridge/platform/{macos,windows}/*.json` 全部 4 份 Chrome/Firefox Native Messaging 清单与三端 MV3 `manifest.json` 的名称、扩展 ID（`gecko.id` ↔ `allowed_extensions`）及入口文件一致性，并纳入制品归档与 `SHA256SUMS.txt`。
6. **macOS 精确按路径触发 + 零额外开机成本复用**：`ci.yml` 仅在 Swift 或 Safari 相关文件变更时启动 `macos-26`；`deep-verify.yml` 已启动的 `macos-deep` 顺路跑完 `BrowserBridge` 原生 macOS `-race` 与 `darwin-arm64` 10 组 P2P，覆盖 `*_darwin.go` 而零新增开机开销。

### 非目标与反目标（Non-Goals / Anti-Goals）
- **不做正式发布签名与公证（Notarization / AMO Signing / Chrome Web Store 自动上架）**：v1 流水线聚焦持续验证与未签名制品归档，公开仓库零私钥。
- **反目标**：改文档/Go/Chrome/Firefox 时误触发 `macos-26`；同分支连续 push 导致多个旧任务排队烧配额；引入不稳定的浏览器驱动 hack 导致 CI 偶发红灯。

---

## 2. 方案对比与选型（Approaches）

| 方案 | 编排方式 | 权衡 | 结论 |
| --- | --- | --- | --- |
| **方案一：双工作流分层门禁（`ci.yml` + `deep-verify.yml`）** | 高频 `ci.yml` 跑 Linux 全量 + 路径过滤的 `windows-latest` / `macos-26`；深度 `deep-verify.yml` 按需/每周/Tag 跑真 Chromium↔真 Bridge 闭环、Windows 原生验证、制品归档与 `macos-deep` 全量 | 日常改插件/文档 0 macOS 消耗；改 Go 自动补跑真实 Windows；改 Swift/Safari PR 即刻兜底；深度验活零拖慢 PR | **已选定** |
| **方案二：极简单文件 `ci.yml`** | 不拆分深度验证，不做真浏览器联调 | 维护最轻，但缺失真浏览器 MV3 ↔ 真 Bridge 闭环与制品打包 | 备选 |
| **方案三：PR 阶段零 macOS** | PR 全跑 Linux，macOS 延后至合并后 | macOS 最省，但改 Swift 在 PR 阶段缺少云端编译保护 | 放弃 |

---

## 3. 详细编排设计

### 3.1 拓扑总览

```text
Push / PR ──▶ .github/workflows/ci.yml (concurrency: cancel-in-progress)
                 ├── changes (ubuntu-latest, dorny/paths-filter; 预留 windows_app 扩展位)
                 ├── go-bridge (ubuntu-latest)              ── Go vet + -race + 4 平台零 CGO 编译
                 ├── go-bridge-windows (windows-latest, 仅 BrowserBridge/**) ── 真 Windows Named Pipe / Job Object / -race + Windows 构建与清单校验
                 ├── browser-extension (ubuntu-latest)      ── Biome(advisory) + tsc + 35 Vitest + 3 端 MV3 打包 + verify-contracts.mjs
                 ├── p2p-e2e (ubuntu-latest, needs: go-bridge) ── 10 组真实多浏览器 Go↔插件 P2P 闭环
                 ├── harness-check (ubuntu-latest, 仅 harness 改动) ── 29 项团队脚手架自检
                 ├── macos-swift (macos-26, 仅 Swift 改动)  ── swift test + xcodegen + 无签名 xcodebuild
                 └── safari-xcode (macos-26, 仅 Safari/构建脚本或 push main 共享源码改动) ── build-safari.sh + 无签名 xcodebuild

Manual / Weekly / v* Tag ──▶ .github/workflows/deep-verify.yml (concurrency: cancel-in-progress)
                 ├── browser-real-smoke (ubuntu-latest)     ── 真 Chromium(chrome-mv3) ↔ 真 voiceinput-bridge(daemon + mcp-stdio) 全链路 + verify-contracts.mjs + Mozilla addons-linter
                 ├── go-bridge-windows (windows-latest)     ── 真 Windows 原生 Go -race 全量回归
                 ├── artifacts-bundle (ubuntu-latest)       ── 3 端扩展 zip + 4 平台二进制 + 4 份 Native Messaging 清单 + SHA256SUMS.txt
                 └── macos-deep (macos-26, 可勾选开关)      ── macOS 原生 Go -race + darwin-arm64 10 组 P2P + Release VoiceInputPerformanceTests + Safari Xcode Release 构建
```

### 3.2 关键路径过滤规则（`changes` Job）
- `bridge`：`BrowserBridge/**`
- `swift`：`App/**`、`MCPBridge/**`、`Packages/**`、`Resources/**`、`Tests/**`、`project.yml`
- `safari`：`BrowserExtension/src/targets/safari/**`、`BrowserExtension/scripts/build-safari.sh`、`BrowserExtension/scripts/build-extension.mjs`
- `ext_shared`：`BrowserExtension/src/shared/**`（仅在 `push` 到 `main` 时联动触发 `safari-xcode`，PR 阶段不误烧 macOS，且由 `deep-verify.yml` 兜底）
- `harness`：`scripts/harness/**`、`Makefile`
- `windows_app`（预留位，待 `feat/windows-mvp` 合入后接入实际目录匹配）

### 3.3 真 Chromium ↔ 真 `voiceinput-bridge` 烟雾闭环（`BrowserExtension/scripts/smoke-browser-ext.mjs`）
- **基础模式**（未传 `VOICEINPUT_BRIDGE_BIN`）：启动本地 HTTP 测试页，验证 MV3 Service Worker 拉起、`sidepanel.html` React 渲染与 `content.js` 注入零报错。
- **全链路 Bridge 联调模式**（传入 `VOICEINPUT_BRIDGE_BIN` 时启用，在 `deep-verify.yml` 默认开启）：
  1. 启动真实 `voiceinput-bridge daemon --mock-voice --bridge-dir <tmp> --control-sock <sock> --ws-port <port>`（自动探测 `19210–19212` 空闲端口，使未修改的 `dist/chrome-mv3` 零配置自动连入）。
  2. 在真实 `chrome-extension://<id>/sidepanel.html` 中勾选并确认首次风险免责声明（`disclaimer-checkbox` → `disclaimer-accept-btn`）。
  3. 通过 UDS Control RPC `bridge.get_pairing_code` 获取真实 6 位配对码，核对面板 `[data-testid="pairing-card"]` 渲染一致并点击 `pair-confirm-btn`，轮询 `bridge.health` 断言 `browsers` 数组中出现真实 `chrome / websocket` 在线记录。
  4. 保持本地 HTTP 测试页处于当前活动标签页，启动真实 `voiceinput-bridge mcp-stdio` 发送 `initialize` → `browser_session_start`，在 `sidepanel.html` 触发接受授权按钮（不抢占活动标签焦点），依次执行真实 `browser_snapshot` → `browser_click`（断言真实 DOM 点击计数 `#click-count` 变为 `1`）→ `browser_screenshot`（断言返回有效 `image/jpeg` 数据）→ `browser_session_end`。

### 3.4 跨端契约静态校验（`BrowserExtension/scripts/verify-contracts.mjs`）
- 校验 `BrowserBridge/platform/macos/*.json` 与 `BrowserBridge/platform/windows/*.json` 共 **4 份** Chrome + Firefox Native Messaging 清单均为合法 JSON，`"type" === "stdio"` 且 `"name" === "com.voiceinput.browser_bridge"`。
- 校验两份 Firefox 清单的 `allowed_extensions` 均包含 `BrowserExtension/dist/firefox-mv3/manifest.json` 声明的 `browser_specific_settings.gecko.id`（`browser-extension@voiceinput.app`）。
- 校验 `dist/chrome-mv3`、`dist/safari-mv3`、`dist/firefox-mv3` 三个产物的 `manifest_version === 3`、必需权限（`tabs` / `scripting` / `storage` / `nativeMessaging`）与入口文件（`background.js`、`content.js`、目标 UI 页面）齐全。

---

## 4. 验证边界说明（Firefox 运行态冒烟评估）

- **已覆盖的 Firefox 验证层**：
  1. 单元与契约层：`tests/unit/protocol.test.ts` 验证 Firefox `BrowserType` 协议往返与 MV3 Manifest 结构；`verify-contracts.mjs` 强制校验 Firefox Native Messaging `allowed_extensions` 与 `gecko.id` 一致性。
  2. 静态与 AMO 合规层：`deep-verify.yml` 使用 Mozilla 官方 `addons-linter` 对 `dist/firefox-mv3` 执行严格 MV3 / CSP / `data_collection_permissions` / JS 语法检查（0 errors）。
  3. 协议与多浏览器运行层：`p2p.test.ts` 的 `P2P-09`（`moz-extension://` Origin 校验、6 位配对、重连）与 `P2P-10`（Chrome/Safari/Firefox 三浏览器并发在线路由与 `TASK_BUSY` 全机互斥）在真实 `voiceinput-bridge` 进程下回归。
- **当前明确不引入的项**：Playwright Firefox 不支持像 Chromium `--load-extension` 那样通过稳定公开 API 直接加载未签名 MV3 临时扩展（依赖非标准 RDP/Marionette 私有协议，极易随 Firefox 版本更新产生 CI 抖动）。因此遵循「零 flaky 测试」原则，Firefox 暂以 `addons-linter` + `verify-contracts.mjs` + `P2P-09/10` 构成确定性防线，待上游浏览器自动化提供稳定 MV3 临时加载通道后再评估补齐。
