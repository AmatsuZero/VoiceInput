# VoiceInput 浏览器语音自动化插件（Chrome / Edge + Safari + Firefox 共享代码库）

本目录实现了与 macOS **VoiceInput** 配套的跨浏览器自然语言自动化扩展，采用一套 TypeScript + React 代码同时输出 **Chrome / Edge MV3（原生 Side Panel）**、**Safari MV3（Shadow DOM 右侧悬浮抽屉 + 起始页 Popup 兜底）** 与 **Firefox MV3（原生 Sidebar 侧边栏 + Event Page 后台）**。

## 界面预览与宣传截图（Retina 2x）

以下 4 张高分辨率截图（`2560 × 1640`，可直接用于产品官网、发布文章与宣传物料）均基于真实 `PanelApp` 组件渲染，原图存放在 `assets/screenshots/` 目录：

### 1. Chrome 原生侧边栏 · 抖音多步语音任务与底层 MCP 透明日志
![Chrome 原生侧边栏多步语音任务](./assets/screenshots/01-chrome-sidepanel-douyin.png)

### 2. Safari Shadow DOM 右侧悬浮抽屉 · 零挤压网页 + 2 秒可取消语音自动发送
![Safari 右侧悬浮抽屉与 2 秒语音倒计时](./assets/screenshots/02-safari-overlay-drawer.png)

### 3. Mode A 安全门禁 · 高风险单次确认与人机验证自动人工接管
![高风险单次确认与人机验证自动接管](./assets/screenshots/03-safety-approval-takeover.png)

### 4. 防风控与透明声明 · 首次风险免责确认与站点黑白名单设置
![首次风险免责声明与站点黑白名单设置](./assets/screenshots/04-settings-and-disclaimer.png)

## 核心能力

- **外部本地 Agent 协同**：插件本身不内置大模型，通过本地单实例 RPC Helper / Browser MCP 将用户语音/文字指令和当前页面交互快照交给用户本地的 **Claude Code** 或 **Codex** 执行规划。
- **统一标准 WebExtension DOM 内核**：不依赖 `chrome.debugger` 或 `safaridriver --mcp`，可在用户真实登录的标签页中执行 15 项原子浏览器动作（含 React/Vue 受控输入、`STALE_REF` 检测、人机验证码/扫码登录弹窗识别、操作高亮提示）。
- **6 道硬安全门禁（PolicyEngine）**：
  1. 首次使用强制风险提示与免责声明确认（含抖音/知乎等网站反机器人风控与封号责任说明）
  2. 仅接受本插件主动发起的活动 `taskId` 指令（v1 拒绝终端无上下文主动注入）
  3. 站点访问控制（黑名单默认模式 + 严格白名单模式 + 浏览器受保护协议屏蔽）
  4. Mode A 标签页隔离（仅当前标签页及本任务新建标签页）
  5. 高风险操作显式确认（提交表单、发消息、支付下单、删除、密码字段、关闭用户原有标签页）
  6. 步数上限与突发频率限制（防死循环及降低风控触发）
- **本地零配置发现与单实例拓扑**：Native Messaging 主通道 + Chrome `127.0.0.1:19210–19212` 默认端口池自动探测（支持设置页手动覆盖端口与 6 位首次配对验证）；多窗口共用单个本地 Helper 实例，不重复拉起多个 MCP 会话。
- **语音输入 2 秒可取消自动发送**：本地 VoiceInput 识别完成后自动填入输入框并启动 2 秒可取消倒计时，亦可在设置中切换为始终手动发送。

## 快速开发与构建

```bash
# 安装依赖
pnpm install

# 类型检查与完整测试（单元测试 + DOM 引擎测试 + React UI 测试 + 本地 WS 集成测试）
pnpm typecheck
pnpm test

# 同时构建 Chrome/Edge、Safari 与 Firefox MV3 产物
pnpm build:all
```

构建产物位置：
- **Chrome / Microsoft Edge**：`dist/chrome-mv3`（在 `chrome://extensions` 或 `edge://extensions` 开启开发者模式 → 加载已解压的扩展程序，Edge 与 Chrome 共用同一套原生 Side Panel + MV3 产物）
- **Firefox（140+）**：`dist/firefox-mv3`（在 `about:debugging#/runtime/this-firefox` 点击「临时载入附加组件」并选择 `dist/firefox-mv3/manifest.json`，点击工具栏图标或使用侧边栏快捷键即可呼出原生 Sidebar；如需启用 Native Messaging，macOS 清单需置于 `~/Library/Application Support/Mozilla/NativeMessagingHosts/com.voiceinput.browser_bridge.json` 并配置 `"allowed_extensions": ["browser-extension@voiceinput.app"]`）
- **Safari Web Extension**：`dist/safari-mv3`

## 生成并编译 macOS Safari Web Extension Xcode 工程

```bash
./scripts/build-safari.sh
```

脚本会调用 Apple 官方 `xcrun safari-web-extension-converter` 在 `safari-xcode/VoiceInputSafariExtension` 生成 Swift + macOS Safari Web Extension 工程，可直接集成进 VoiceInput macOS App 或在 Xcode 中运行调试。

## 独立联调（使用本地 Mock RPC Helper）

在真实 macOS RPC Helper / MCP 尚未合入前，可启动内置的协议 v1.0 Mock 服务进行完整端到端联调：

```bash
pnpm mock-helper
```

Mock 服务监听 `ws://127.0.0.1:19210/ws`，支持普通多步任务（如抖音搜索）、高风险审批（指令含「发送/提交/支付/删除」）、人工接管（指令含「登录/验证」）、本地语音流模拟及服务中断恢复场景。
