# VoiceInput 跨浏览器自然语言自动化插件（Chrome + Safari）分阶段实施计划

- **日期**：2026-12-27
- **上游设计文档**：`docs/superpowers/specs/2026-12-27-browser-extension-design.md`（已定稿并提交至 `feat/browser-extension`）
- **交互原型参考**：`.superpowers/brainstorm/82695-1798339685/content/extension-interaction-v1.html`
- **工作分支与目录**：`feat/browser-extension`（`/Users/daubert/VoiceInput/.worktrees/browser-extension`）
- **本机验证环境**：macOS 27.3.1、Node `v24.22.3`、pnpm `12.30.1`、Xcode `27.3 (27C47)`、`xcrun safari-web-extension-converter` 已就绪
- **总周期预估**：约 **8–9 个有效开发日**（按 6 个可独立验证阶段推进；内置本地 `mock-rpc-helper`，不阻塞于并行分支 `feat/browser-mcp-bridge` 的开发进度）

---

## 0. 技术选型与零冲突目录结构

### 0.1 实现阶段技术选型（落实设计文档 §8）
- **构建与打包**：**TypeScript 5.8 + React 19 + Vite 6 + 极薄双目标构建脚本（`chrome-mv3` / `safari-mv3`）**。
  - 理由：相比重型黑盒框架，Vite 多入口构建可以精确控制 Content Script 单文件产物与 CSS `?inline` 注入，确保 Safari Shadow DOM **100% 零样式泄漏**，并且生成的 `dist/safari-mv3` 能直接零手改输入 `xcrun safari-web-extension-converter`。
- **测试体系**：
  - 单元与组件测试：**Vitest + happy-dom + Testing Library**（覆盖策略守门、协议编解码、DOM 快照/动作执行、UI 状态机与 2 秒语音倒计时）。
  - 端到端测试：**Playwright Chromium**（仅 devDependency，用于在测试中加载 `dist/chrome-mv3` 跑自动化 E2E，产品代码零 Playwright 依赖）。
  - **独立联调桩（`tools/mock-rpc-helper`）**：按 v1.0 协议实现轻量本地 WebSocket + Native Messaging 测试桩，模拟 Claude Code / Codex 流式步骤、高风险确认、验证码接管、VoiceInput 实时语音与服务中断恢复，保证插件在真实 RPC Helper 完工前就能完整跑通 100% 交互与验收用例。

### 0.2 零冲突仓库边界（`BrowserExtension/`）
为与 `main`（macOS 客户端 `App/`、`Packages/`）及 `feat/browser-mcp-bridge`（本地伴生服务）彻底隔离、后续零冲突合入，插件所有代码统一收敛在独立顶层目录 `BrowserExtension/`：

```text
BrowserExtension/
├── package.json
├── tsconfig.json
├── vite.config.ts
├── vitest.config.ts
├── scripts/
│   ├── build-manifests.ts              # 按目标生成 chrome-mv3 / safari-mv3 manifest.json
│   └── build-safari.sh                 # 调用 xcrun safari-web-extension-converter 生成/更新 Safari 封装工程
├── src/
│   ├── shared/
│   │   ├── protocol/
│   │   │   ├── schema.ts               # v1.0 双向 JSON 信封、15 原子动作、错误码与 800KB 体积校验
│   │   │   ├── transport.ts            # 统一 Transport 接口（send / onMessage / reconnect）
│   │   │   ├── native-transport.ts     # Safari sendNativeMessage / Chrome connectNative 适配
│   │   │   └── ws-transport.ts         # Chrome 127.0.0.1:19210..19212 探测、自定义端口、6位配对、心跳与3次退避重连
│   │   ├── policy/
│   │   │   ├── disclaimer-gate.ts      # 首次风险免责同意门禁（带策略版本号持久化）
│   │   │   ├── domain-rules.ts         # 黑名单(默认)/严格白名单、通配符匹配、强风控社媒首次轻提示
│   │   │   ├── tab-scope.ts            # 方式 A 会话级 allowedTabIds（多轮沿用、手动添加、新对话重置）
│   │   │   ├── task-ownership.ts       # 仅认插件发起的活跃 taskId、全机单活跃任务状态感知
│   │   │   ├── risk-classifier.ts      # 末梢 DOM/表单/回车提交/密码/支付风险复核 + 单次 approvedRequestId 校验
│   │   │   ├── rate-limiter.ts         # 同页 ≥250ms 节流 + 10s 内 >20 次高频熔断
│   │   │   ├── stop-breaker.ts         # ≤100ms Stop 熔断器与指令队列清空
│   │   │   └── risk-rules.json         # 外置可维护的高风险词表、强风控域名与验证码特征规则
│   │   ├── dom-engine/
│   │   │   ├── snapshot.ts             # 可见交互元素抓取、短整数 ref 分配、同源 iframe 遍历、Token 精简输出
│   │   │   ├── ref-store.ts            # ref -> WeakRef<Element> + 备用选择器映射与 STALE_REF 检测
│   │   │   ├── action-executor.ts      # click/type(受控表单适配)/press_key/scroll/select/hover/wait/extract
│   │   │   ├── captcha-detector.ts     # 登录弹窗、二维码、滑块/图形验证码启发式识别
│   │   │   └── highlighter.ts          # 隔离 Shadow DOM 蓝色运行边框、[ref] 高亮、琥珀色高风险虚线框
│   │   ├── background/
│   │   │   ├── session-store.ts        # storage.session(降级 local) 持久化 + cmdId 幂等结果缓存 + 休眠恢复对账
│   │   │   ├── command-router.ts       # 串行执行 6 项安全校验 → 派发 Tab/Content 动作 → 回传 command.result
│   │   │   └── service-coordinator.ts  # 协调 Transport、多窗口 windowId 路由、跨窗口活跃任务同步、Voice 代理
│   │   └── ui/
│   │       ├── App.tsx                 # 顶层状态路由（免责门禁 / 配对页 / 主交互面板 / 设置页）
│   │       ├── styles/panel.css        # 自包含样式（支持 Chrome 页面与 Safari Shadow DOM ?inline 注入）
│   │       ├── hooks/usePanelBridge.ts # 与 Background 的 windowId 绑定通信与实时状态订阅
│   │       └── components/
│   │           ├── DisclaimerView.tsx  # 首次自动化风控与封号风险免责确认页
│   │           ├── PairingView.tsx     # 6 位配对码核对视图（Chrome WS 兜底首次连接）
│   │           ├── HeaderBar.tsx       # 连接状态胶囊、Agent 切换器、方式 A 作用域下拉、新对话按钮
│   │           ├── StepTimeline.tsx    # 中文步骤时间线 + 可折叠 Browser MCP 工具明细 + 结果总结卡
│   │           ├── ApprovalCard.tsx    # 方式 A 高风险操作暂停确认卡片（确认/跳过/我自己来点）
│   │           ├── TakeoverCard.tsx    # 登录/验证码人工接管卡片（我已完成，继续执行）
│   │           ├── FaultBanner.tsx     # 薄插件断连/异常退出/任务中断/语音不可用提示卡与手动按钮
│   │           ├── VoiceComposer.tsx   # 本地语音按钮、实时音波、2 秒可取消自动发送倒计时、红色 Stop 条
│   │           └── SettingsView.tsx    # 黑白名单管理、一键屏蔽当前域、语音发送偏好、连接诊断与自定义端口
│   └── targets/
│       ├── chrome/
│       │   ├── background.ts           # Chrome MV3 Service Worker（sidePanel 注册 + keepalive + 协调器）
│       │   ├── content.ts              # DOM 引擎 + Highlighter 挂载
│       │   └── sidepanel.tsx           # 原生 chrome.sidePanel 入口
│       └── safari/
│           ├── background.ts           # Safari MV3 Background（Native Messaging 主通道 + 弹窗→抽屉交接）
│           ├── content.ts              # DOM 引擎 + Shadow DOM 右侧悬浮抽屉（348px、拖拽 300–480px、折叠把手）
│           └── popup.tsx               # Safari 起始页/空白页工具栏弹窗兜底入口
├── safari-wrapper/                     # 由 scripts/build-safari.sh 生成的 Xcode Safari Web Extension 封装工程
├── tools/
│   └── mock-rpc-helper/                # 本地协议测试桩（支持模拟 6 态 + 语音流 + 崩溃中断）
└── tests/
    ├── unit/                           # protocol / policy / session-store 单元测试
    ├── dom/                            # snapshot / action-executor / captcha / highlighter DOM 测试
    ├── ui/                             # 面板组件、免责锁、2 秒倒计时、确认与中断状态测试
    └── e2e/                            # Playwright 加载 Chrome 扩展的自动化端到端验收测试
```

---

## 1. 分阶段实施路线（6 个阶段）

### 阶段 1：工程脚手架、双端 MV3 构建与协议通信层（Day 1）

**目标**：跑通 `chrome-mv3` 与 `safari-mv3` 同源构建，固化与 `feat/browser-mcp-bridge` 对齐的 v1.0 通信契约与本地测试桩。

**核心任务**：
1. **T1.1 初始化工程与双目标构建**
   - 在 `BrowserExtension/` 下配置 `package.json`、`tsconfig.json`、`vite.config.ts`、`vitest.config.ts` 与 `scripts/build-manifests.ts`。
   - 确保 `pnpm build:chrome` 产出 `dist/chrome-mv3/`，`pnpm build:safari` 产出 `dist/safari-mv3/`（Safari 产物严格剔除 `sidePanel` 等不兼容 manifest 键，避免转换告警）。
2. **T1.2 实现 `shared/protocol/schema.ts`（TDD）**
   - 定义完整 v1.0 JSON 信封与全部消息类型：`hello`/`hello.ack`、`pair.challenge`/`pair.confirm`、`ping`/`pong`、`task.start`/`task.cancel`/`task.event`、`command.exec`/`command.result`、`approval.request`/`approval.respond`、`takeover.request`/`takeover.resume`、`voice.start`/`voice.stop`/`voice.transcript`。
   - 固化 15 个原子动作参数类型与全量结构化错误码（`STALE_REF`、`DOMAIN_BLOCKED`、`TAB_OUT_OF_SCOPE`、`APPROVAL_REQUIRED`、`TAKEOVER_REQUIRED`、`RATE_LIMITED`、`STOPPED`、`UNSOLICITED_TASK_REJECTED`、`TASK_BUSY`、`VOICE_UNAVAILABLE`）。
   - 实现出站消息 **≤ 800 KB** 体积保护校验（确保符合 Chrome Native Messaging 1 MB 硬上限）。
3. **T1.3 实现双端传输层（`native-transport.ts` & `ws-transport.ts`）**
   - `NativeMessagingTransport`：统一封装 Safari `browser.runtime.sendNativeMessage` / port 与 Chrome `chrome.runtime.connectNative`（对接本地薄转发垫片）。
   - `LocalWSTransport`：实现 Chrome 兜底通道——自动按序探测 `127.0.0.1:19210 → 19211 → 19212`（支持高级设置覆盖单端口）、首次连接 6 位码配对交互、`15s` 心跳，以及**最多 3 次指数退避重连（`1s → 2s → 4s`）后自动停止并上报断连态**。
4. **T1.4 搭建本地测试桩 `tools/mock-rpc-helper/`**
   - 监听 `127.0.0.1:19210`，完整模拟：配对校验、`Claude Code`/`Codex` 列表、`voice.transcript` 实时流、抖音找 MrBeast 多步步骤与 `command.exec` 下发、飞书高风险 `approval.request` 长时挂起、登录验证码 `takeover.request`、`TASK_BUSY` 以及服务异常 `interrupted` 场景。

**验收门禁**：
- `pnpm typecheck && pnpm build:all` 零错误通过；
- `pnpm test tests/unit/protocol` 全绿（覆盖信封校验、800 KB 截断/拒绝、端口池切换、3 次重连上限停止、配对流转）。

---

### 阶段 2：插件侧 6 项独立安全守门人与休眠防重放层（Day 2）

**目标**：在不依赖本地服务守规矩的前提下，把插件侧最终守门人（Defense in Depth）与 MV3 休眠防重放状态机做成 100% 单元测试覆盖的纯模块。

**核心任务**：
1. **T2.1 实现 `shared/policy/` 全部守门模块（严格 TDD）**
   - `DisclaimerGate`：读写 `storage.local` 的政策版本号与用户同意时间戳；未同意时无条件拦截一切 `command.exec`。
   - `TaskOwnershipGuard`：仅放行由本插件通过 `task.start` 创建且活跃的 `taskId`；记录全局 `activeTask`（含 `clientInstanceId` / `windowId`）防止多窗口并发冲突。
   - `DomainRuleEngine`：支持「黑名单屏蔽（默认）」与「严格白名单」互斥切换、精准域名与 `*.domain.com` 通配符匹配、自动封禁浏览器受限协议（`chrome://`、`about:`、`favorites://` 等）；读取 `risk-rules.json` 中内置的高风控社媒列表（`douyin.com`、`zhihu.com`、`xiaohongshu.com`），维护“每站点首次轻提示已确认”标记。
   - `TabScopeManager`：按会话（`sessionId`）维护 `allowedTabIds`：新建对话锁死起始 `activeTabId`，自动追加本会话 `open_tab` 产物；多轮追问沿用集合；提供显式 `addTabToScope(tabId)` 与 `resetScope()`（点击新对话）。
   - `RiskClassifier`：实现双层尽力复核——检查表单 `submit`、密码框、`press_key(Enter)` 位于表单/聊天输入区、外置词表中的高风险按钮语义（发送/提交/支付/下单/删除等），以及单次 `approvedRequestId`（绑定 `cmdId + ref + domain`，用后即销）核验。
   - `RateLimiter` & `StopBreaker`：强制同标签页动作间隔 ≥ 250ms、10 秒超 20 次触发 `RATE_LIMITED`；Stop 触发后 ≤ 100ms 置位并拒绝队列中全部待执行指令。
2. **T2.2 实现 `shared/background/session-store.ts` 与 `command-router.ts`**
   - 将会话状态、`allowedTabIds`、配对凭证与最近 50 条 `cmdId -> command.result` 幂等缓存持久化到 `storage.session`（Safari 兼容检查，不支持时降级 `storage.local` + 会话启动戳）。
   - 实现断线/Service Worker 唤醒对账逻辑：已缓存 `cmdId` 直接返回缓存；结果不明的副作用动作与未决 `requestId` 一律作废并转为「暂停待用户确认」状态，绝不静默重放。

**验收门禁**：
- `pnpm test tests/unit/policy tests/unit/session-store` 全绿（覆盖 §7 第 1 项全部安全与防重放断言）。

---

### 阶段 3：跨浏览器标准 DOM 理解与执行内核（Day 3–4）

**目标**：用 Chrome 与 Safari 共同支持的标准 WebExtension API（零 `chrome.debugger`），实现稳定、低 Token、适配现代 SPA 的页面读写与视觉引导层。

**核心任务**：
1. **T3.1 实现 `InteractiveSnapshot`（`snapshot.ts` & `ref-store.ts`）**
   - 遍历主文档及同源 `iframe`，剔除隐藏/零尺寸/被完全遮挡节点，按视口优先提取可交互元素（button、a、input、textarea、select、`[role="button"]`、`[contenteditable]` 及常见视频/卡片可点击容器）与核心可读文本摘要。
   - 为每个节点分配短整数 `ref`（`[1]..[N]`），输出紧凑文本表，并在 `RefStore` 中存 `WeakRef<Element>` + 备用定位信息；操作前校验元素仍在 DOM 且可见，否则返回 `STALE_REF`。
2. **T3.2 实现 `ActionExecutor`（`action-executor.ts`）与后台标签动作**
   - Content Script 侧实现：`click`、`type`（兼容 React/Vue 受控输入的原生 `value` setter + `InputEvent`/`Event` 派发 + 可选 `clear`/`submit`）、`press_key`、`scroll`、`select_option`、`hover`、`wait_for`、`extract_text`；所有操作前自动 `scrollIntoView({ block: 'center' })` 并带默认超时保护。
   - Background 侧实现：`open_tab`（自动记入 `allowedTabIds`）、`switch_tab`、`close_tab`、`navigate`、`go_back`、`screenshot`（`tabs.captureVisibleTab` + OffscreenCanvas/Canvas 压缩确保 base64 ≤ 600 KB）。
3. **T3.3 实现 `CaptchaLoginDetector`（`captcha-detector.ts`）**
   - 基于外置 `risk-rules.json` 检测常见登录弹窗、扫码二维码容器、滑块/图形验证码及反爬安全校验遮罩，命中后拒绝自动操作并返回 `TAKEOVER_REQUIRED`。
4. **T3.4 实现 `VisualHighlighter`（`highlighter.ts`）**
   - 在目标网页创建轻量 `pointer-events: none` Shadow DOM 叠加层：执行中显示柔和蓝色呼吸内框与左上角胶囊、操作元素短暂闪现 `[ref]` 标签、高风险暂停时在目标控件绘制琥珀色虚线框 + `[ref] 高风险` 标牌；任务结束或点 Stop 时彻底清理 DOM 节点。

**验收门禁**：
- `pnpm test tests/dom` 全绿（基于真实 SPA 风格 HTML 测试夹具验证 React 受控输入、动态重渲染 `STALE_REF`、抖音式视频卡片抓取、飞书表单高风险复核、二维码弹窗 `TAKEOVER_REQUIRED` 及截屏体积限制）。

---

### 阶段 4：统一侧边栏前端 UI `shared/ui`（Day 5–6）

**目标**：按已确认的 `extension-interaction-v1.html` 还原全部 6 态与设置交互，保证一套 React 组件在 Chrome 原生 Side Panel、Safari 右侧抽屉与 Safari 起始页弹窗中零差异复用。

**核心任务**：
1. **T4.1 面板状态桥接与基础布局（`usePanelBridge.ts` & `panel.css`）**
   - 所有样式通过 CSS 变量适配浅色/深色模式，并支持作为纯字符串内联注入 Shadow DOM（不依赖外部页面样式、不使用会穿透宿主的全局选择器）。
   - 绑定当前 `windowId`，订阅来自 Background 的实时状态推送。
2. **T4.2 首次风险免责页与首次配对页（`DisclaimerView.tsx` & `PairingView.tsx`）**
   - `DisclaimerView`：明示抖音、知乎、小红书、电商及金融类站点自动化风控/封号风险与风险自担声明，必选勾选后解锁主面板。
   - `PairingView`：Chrome WebSocket 兜底首次连接时展示 6 位核对码与「允许连接 / 拒绝」按钮。
3. **T4.3 完整 6 态核心交互组件**
   - `HeaderBar`：连接状态胶囊、动态 `Claude Code / Codex` 切换器、方式 A 标签页作用域下拉（展示允许页与已隔离页数 + 「将当前页加入作用域」+ 「新对话」）、跨窗口运行占用提示条（`TASK_BUSY` 或他窗口运行态）。
   - `StepTimeline`：清晰中文步骤流 + 默认收起的「查看/收起 Browser MCP 工具明细」折叠块 + 完成总结卡。
   - `ApprovalCard` & `TakeoverCard`：琥珀色高风险确认卡（域名、动作、元素摘要、影响说明 + 「确认执行 / 跳过并取消 / 我自己来点」）与登录/验证码人工接管卡（「我已完成，继续执行 / 取消」）。
   - `FaultBanner`：按极薄插件原则呈现全部异常态提示与手动按钮（本地服务断开/未启动引导、任务中断待恢复、VoiceInput 语音服务不可用降级提示）。
   - `VoiceComposer`：内置语音按钮（触发 `voice.start`/`voice.stop`、显示实时音波与「VoiceInput 100% 本地转写」徽章）、**2 秒可取消自动发送倒计时进度条**（点击输入框、任意按键或点取消立即切回手动编辑）、以及运行态常驻红色 **「■ 停止 Stop」** 横条。
4. **T4.4 设置与站点访问控制页（`SettingsView.tsx`）**
   - 黑名单屏蔽（默认）/ 严格白名单模式切换、通配符域名增删、一键将当前网站加入屏蔽/允许列表、浏览器原生站点权限被禁时的温和提示、语音「始终手动发送」开关、常驻风险告知声明、以及高级折叠区（自定义本地端口覆盖、重置配对、连接诊断）。

**验收门禁**：
- `pnpm test tests/ui` 全绿（覆盖首次免责锁定、2 秒倒计时按键取消、高风险确认单次放行、Stop 即时响应、跨窗口占用提示、断连与中断恢复卡片）。

---

### 阶段 5：Chrome 与 Safari 双端外壳与 Xcode Safari 封装（Day 7）

**目标**：完成 Chrome 原生 Side Panel 与 Safari Shadow DOM 右侧悬浮抽屉 + 起始页弹窗交接，并产出可直接在 macOS 27.3.1 运行的 Safari App Extension 封装工程。

**核心任务**：
1. **T5.1 Chrome 适配壳（`src/targets/chrome/`）**
   - 配置 `manifest.chrome.json`（MV3、`sidePanel`、`tabs`、`scripting`、`storage`、`activeTab`、`nativeMessaging`、默认快捷键 `⌥⇧B`）。
   - 实现工具栏图标开关 `chrome.sidePanel`、多窗口隔离路由、以及连接优先顺序（Native Messaging 优先 → `19210..19212` WebSocket 自动发现兜底）。
2. **T5.2 Safari 适配壳（`src/targets/safari/`）**
   - 配置 `manifest.safari.json`（纯 Safari 兼容 MV3 清单，固定走 Native Messaging 主通道）。
   - **Shadow DOM 右侧悬浮抽屉（Overlay 方案 A）**：在普通 `http(s)` 页面挂载隔离 Shadow Root（`all: initial` + 内联 `panel.css`），默认宽度 348px、支持左边缘平滑拖拽 300–480px、带贴边半透明折叠把手，绝不改动宿主页面 `body` 边距。
   - **起始页/空白页弹窗交接（`popup.tsx`）**：在 Safari 起始页/空白页点工具栏图标弹出原生 `action.default_popup`；用户在弹窗发起任务且 Agent 打开首个 `http(s)` 网页后，Background 自动通知新页面展开右侧抽屉并接管同一 `taskId` 的进度渲染，原弹窗关闭。
3. **T5.3 自动化 Safari 封装脚本（`scripts/build-safari.sh`）**
   - 封装 `xcrun safari-web-extension-converter dist/safari-mv3 --project-location safari-wrapper --app-name VoiceBrowser --bundle-identifier com.voiceinput.browser-extension --macos-only --no-open --force`。
   - 提供 Swift `SafariWebExtensionHandler` 薄转发垫片骨架（预留对接 macOS 唯一 RPC Helper 的 XPC / Unix Domain Socket 接口，开发期可切换直连本地测试桩）。

**验收门禁**：
- `pnpm build:all` 成功产出 `dist/chrome-mv3` 与 `dist/safari-mv3`；
- `bash scripts/build-safari.sh` 成功生成 Xcode 工程且 `xcodebuild -scheme "VoiceBrowser (macOS)" build` 编译通过（零错误）。

---

### 阶段 6：自动化 E2E、双浏览器实机矩阵验收与跨分支联调（Day 8–9）

**目标**：用自动化 E2E + 本机 macOS 27.3.1 Chrome/Safari 实测跑通全部 6 项验收标准（设计文档 §7），并完成与 `feat/browser-mcp-bridge` 的协议最终对账。

**核心任务**：
1. **T6.1 Chrome 扩展自动化 E2E 套件（`tests/e2e/`）**
   - 启动 `mock-rpc-helper` + 本地静态模拟站点（含模拟抖音搜索/播放页、模拟飞书高风险表单、模拟登录二维码页），由 Playwright 加载 `dist/chrome-mv3` 自动回归：
     - 未勾免责前指令被拒 → 勾选后放行；
     - 黑名单命中 / 白名单未命中返回 `DOMAIN_BLOCKED`；
     - 完整 6 态（含语音流 + 2 秒倒计时取消与自动发送、高风险确认放行/拒绝、验证码接管恢复、运行中点击 Stop ≤ 300ms 停住）；
     - 模拟连接断开重连，确认非幂等指令不重放且展示中断恢复卡。
2. **T6.2 macOS 27.3.1 Chrome + Safari 27 真机代表站点实测**
   - 在 **Chrome** 与 **Safari 27** 上实测 4 类代表网站（`douyin.com`、`zhihu.com`、`feishu.cn`、`github.com`）：
     - 验证 Safari Shadow DOM 悬浮抽屉零样式污染、固定顶栏/弹窗不错位、拖拽改宽流畅；
     - 验证 Safari 起始页弹窗发起任务 → 跳往抖音后自动展开右侧抽屉续接；
     - 验证 Chrome 无黄色调试横幅、端口池探测 + 6 位码配对 + 高级设置手动覆盖端口正常；
     - 验证多窗口打开时 `windowId` 隔离与单活跃任务状态条清晰可见。
3. **T6.3 与 `feat/browser-mcp-bridge` 协议对账与联调冒烟**
   - 核对 `src/shared/protocol/schema.ts` 与本地 RPC Helper 实装的每一条消息字段、错误码与 800 KB 截图限制；
   - 切换掉 `mock-rpc-helper`，连上真实 RPC Helper + Claude Code / Codex + VoiceInput，跑通端到端真实语音指令（“帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下”）。

**最终验收门禁**：
- `pnpm typecheck && pnpm test && pnpm test:e2e && pnpm build:all` 全绿；
- Chrome + Safari 27 实机验收表 6 大项全部勾选通过；
- `git status` 干净，所有变更均局限在 `feat/browser-extension` 的 `BrowserExtension/` 与 `docs/superpowers/` 下，随时可与 `main` 和 `feat/browser-mcp-bridge` 无冲突合并。

---

## 2. 关键技术风险与缓解预案

| 风险点 | 具体表现 | 计划内缓解措施 |
|---|---|---|
| **Chrome Native Messaging 1 MB 硬上限** | 高清 Retina 屏幕 `captureVisibleTab` PNG 极易超过 1 MB，导致本地通道直接断开 | 阶段 1 在 `schema.ts` 设 800 KB 门禁；阶段 3 在 `screenshot` 中统一做分辨率缩放 + JPEG 压缩至 ≤ 600 KB |
| **Safari Shadow DOM 样式泄漏或被宿主覆盖** | 抖音/飞书全局样式或 `z-index` 压住/变形悬浮抽屉 | 阶段 4 使用纯内联自包含 CSS + `:host { all: initial; }` + 最高层 `z-index: 2147483647`，阶段 6 在 4 类真实站点逐一验证 |
| **MV3 Service Worker 休眠导致任务丢上下文** | 长时等待高风险确认或 Agent 思考超过 30s 后后台被系统回收 | 阶段 1 引入 15–20s 心跳；阶段 2 全状态持久化到 `storage.session` + `cmdId` 幂等缓存，唤醒自动对账且绝不静默重放 |
| **并行分支协议漂移** | 插件与 `feat/browser-mcp-bridge` 同时开发导致字段名或错误码不一致 | 以设计文档 §6.3/§6.4 与阶段 1 `schema.ts` 为单一真源，阶段 6 切换真实 RPC Helper 前先做一次 JSON Schema 自动化契约对账 |
