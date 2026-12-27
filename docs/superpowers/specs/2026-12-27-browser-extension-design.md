# VoiceInput 跨浏览器自然语言自动化插件（Chrome + Safari）设计文档

- **日期**：2026-12-27
- **项目规模**：完整项目（Full Project）
- **开发分支与 Worktree**：`feat/browser-extension`（`.worktrees/browser-extension`）
- **目标浏览器**：Chrome（Chromium MV3）与 Safari（macOS Safari Web Extension，基于 `xcrun safari-web-extension-converter` 同源封装）
- **关联设计文档**：
  - 语音输入桌面端 MVP：`docs/superpowers/specs/2026-12-27-voice-input-mvp-design.md`
  - 本地伴生服务（统一 Browser MCP + Agent Bridge，并行设计）：`docs/superpowers/specs/2026-12-27-browser-mcp-bridge-design.md`
- **参考交互原型**：`.superpowers/brainstorm/82695-1798339685/content/extension-interaction-v1.html`

---

## 1. 产品意图与核心定位（Intent & Why）

在 VoiceInput 100% 本地语音输入桌面端之外，为用户提供一套**独立但可深度联动的跨浏览器插件（Chrome + Safari 一套核心代码）**。用户在浏览网页时无需切回终端，只需打开浏览器侧边面板，用自然语言（优先借用本机 VoiceInput 语音转写，也支持打字）描述想完成的多步任务——例如“帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下”——即可由用户本机已有的外部 AI Agent 完成理解与规划，并由插件在用户真实已登录的浏览器中执行操作。

本产品的核心定位与边界如下：
- **v1 不自建 LLM Agent**：VoiceInput 本身保持轻量、100% 本地离线语音转写的承诺，不内置重型通用大模型；推理、多步规划与额外能力（如联网搜索）全部复用用户本机已安装的 **Claude Code** 或 **Codex**（同时在协议层保持 Agent 无关，为未来接入其他外部 Agent 或可选内置模型预留演进空间）。
- **独立模块与务实分发**：插件与配套本地伴生服务保持独立边界，不污染 VoiceInput MVP 核心听写链路。第一阶段随 macOS 客户端一同分发（Safari Extension 天然内嵌在 macOS App 包中，用户在 Safari 设置勾选即可启用；Chrome Extension 配套提供本地安装/加载指引）；待后续 Windows 配套客户端开发完成后，再将 Chrome 插件正式上架 Chrome Web Store（因插件必须配合本地伴生服务运行，无法纯靠浏览器插件单机完成）。

---

## 2. 目标、非目标与反目标（Goals, Non-Goals, Anti-Goals）

### 2.1 v1 目标（Goals）
1. **一套代码同时覆盖 Chrome 与 Safari**：复用 95% 以上的面板 UI 与页面执行内核；Chrome 挂载为原生 `sidePanel`，Safari 挂载为网页右侧 Shadow DOM 悬浮抽屉（系统起始页/空白页自动降级为工具栏原生弹窗，跳转普通网页后无缝切回抽屉）。
2. **操作用户真实已登录网页，零重度调试侵入**：统一采用 Chrome 与 Safari 共同支持的标准 WebExtension API（`tabs`、`scripting`、Content Script DOM/交互元素编号快照、`tabs.captureVisibleTab` 可见区截屏），不依赖 `chrome.debugger`，Chrome 顶部无黄色调试横幅，Safari 无需开启开发者模式。
3. **无摩擦的本地语音交互**：面板内置语音按钮直连本机 VoiceInput 本地转写通道（不受 macOS 27.3 粘贴权限限制），语音结束后上屏并提供 **2 秒可取消的轻倒计时自动发送**（设置页可切回始终手动发送），同时天然兼容打字与 VoiceInput 全局热键 `⌥ Space`。
4. **插件侧独立兜底的安全边界（方式 A）**：默认仅允许操作「当前活跃标签页 + 本次任务 Agent 新建标签页」；低风险浏览操作自动执行；提交表单、发消息、支付下单、删除数据等高风险动作暂停弹出确认卡片；登录/验证码弹窗自动暂停交还用户人工接管；执行期全程常驻一键「停止（Stop）」。
5. **诚实的反爬风控保护与用户自主权**：首次启用前必须展示并确认账号风控与免责须知（明示抖音、知乎等平台可能识别自动化并导致限流或封号，风险由用户自担）；内置「黑名单屏蔽（默认）/ 严格白名单」双模式站点访问控制，并与浏览器原生站点权限协同；执行层加入温和的操作节流防止异常狂点。
6. **免手填端口的零配置本地服务发现**：Safari 直接走原生 Native Messaging；Chrome 优先 Native Messaging，并兼容固定 3 端口池自动探测 + 首次 6 位配对码校验（高级设置保留手动端口覆盖）。

### 2.2 非目标（Non-Goals — v1 明确不做）
- 在插件内直接调用云端 LLM API 或内置自研 Agent 循环（留待后续规划）。
- 本地伴生服务本身的实现（MCP Server、Claude Code `stream-json` / Codex `app-server` 调度桥由并行分支 `feat/browser-mcp-bridge` 负责；本文档仅定义插件侧边界与双方通信契约）。
- **从终端直接主动发起独立浏览器任务（不经过插件面板）**：v1 所有浏览器自动化任务均由插件侧边面板发起，插件拒绝无主外部指令；终端直连 Browser MCP 作为独立开发者模式延后至二期评估。
- 依赖 `chrome.debugger` / Playwright / WebDriver（包括苹果官方 Safari 27 `/usr/bin/safaridriver --mcp`）的底层 DevTools 能力（如拦截网络请求包体、无权限穿透跨域 iframe、干净无痕测试窗口）。
- Firefox 浏览器支持。
- Windows 配套端完成前的 Chrome Web Store 公开上架。
- 自动破解验证码、自动绕过登录拦截或对抗网站反爬机制（明确禁止，遇验证一律暂停交由人工接管）。

### 2.3 反目标（Anti-Goals — 技术跑通也算失败）
- **越权偷看或误操作无关标签页**：Agent 在未获用户允许的情况下读取公司邮箱、网银或其他已登录私人标签页内容。
- **静默执行不可逆高风险动作**：未经用户在侧边面板明确点击确认，就自动发送群消息、提交审批/表单、下单付款或删除数据。
- **淡化或隐瞒封号风险**：首次使用不告知反爬封号风险，或在用户不知情的情况下以超人频率高频连点触发账号风控。
- **破坏宿主网页样式或布局**：Safari 右侧悬浮抽屉污染原网页 CSS、挡死无法关闭，或挤压网页导致固定定位导航/弹窗错位。
- **把端口配置甩给普通用户**：正常使用场景下要求用户自己查端口、填端口才能连上本地服务。
- **语音隐私破功**：插件直接将用户麦克风原始音频上传到任何云端接口（语音采集与转写必须严格走本机 VoiceInput）。

---

## 3. 核心架构路线对比与选型（Approaches）

在进入插件细化设计前，结合 Safari 27 官方能力核实结果评估了三条整体路线，最终选定 **方案一**：

| 路线 | 做法概述 | 核心权衡 | 结论 |
|---|---|---|---|
| **方案一：统一标准 WebExtension 执行内核 + 自研统一 Browser MCP 与 Agent Bridge** | 一套插件代码基于 Chrome & Safari 均支持的标准 WebExtension API（`tabs` + `scripting` + Content Script DOM 快照 + `captureVisibleTab` 截图）操控当前已登录页面；本地服务统一提供 Browser MCP 与 Claude Code/Codex 桥接，并在协议层预留 `BrowserDriver` 抽象。 | 真正理解并操控用户当前已登录的真实网页；Chrome/Safari 体验与代码高度统一；免开 Safari 开发者模式、无 Chrome 黄色调试横幅、免随包带 Playwright/Node 重依赖；天然落稳方式 A 安全确认与黑白名单。代价是 v1 无 DevTools 抓包等底层调试能力。 | **已选定（v1 主路线）** |
| **方案二：混合驱动（默认方案一 + 可选挂载官方 Safari MCP / Chrome CDP）** | 日常模式同方案一，同时在 v1 即引入双后端路由，允许开发者模式切到 `/usr/bin/safaridriver --mcp` 或 `chrome.debugger`。 | 兼顾日常操作与 Web 开发者调试；但 v1 需维护两套驱动适配、双权限引导和“当前页 vs 干净新窗口”心智割裂，初期复杂度过高。 | 延后至二期演进（本地服务预留驱动接口） |
| **方案三：底层直接复用官方 Safari MCP + 开源 Browser MCP** | 插件只做侧边栏 UI，Safari 直接代理苹果官方 `safaridriver --mcp`，Chrome 直接封装开源 `BrowserMCP/mcp`。 | 底层控制现成；但苹果 `safaridriver --mcp` 基于 WebDriver，**无法接管当前标签页、不共享登录态、每次另开干净未登录新窗口**且需开开发者模式；Chrome 端强依赖 Playwright 且常驻黄色调试横幅，双端割裂且难以精细插手方式 A 确认。 | 放弃 |

---

## 4. 系统约束与硬性边界（Constraints）

### 4.1 Safari Web Extension 平台约束
- **无 `chrome.debugger` / 无 `chrome.sidePanel`**：所有核心页面读写和动作执行必须仅依赖 Safari 16.4+ / 27+ 原生支持的 WebExtension API（`tabs`、`scripting.executeScript`、`content_scripts`、`tabs.captureVisibleTab`、`storage`、`runtime.sendNativeMessage`）。
- **App Sandbox 与本地通信**：Safari Web Extension 运行在苹果应用沙盒内，必须以 `browser.runtime.sendNativeMessage` 作为与宿主 macOS App 通信的一等主通道，不依赖网页上下文直接发起 localhost 跨域请求。
- **系统受限页不可注入**：Safari 起始页（`favorites://`）、空白页（`about:blank`）及插件页禁止注入 Content Script，此时必须自动切至工具栏原生弹窗（`action.default_popup`），待目标网页加载 `http(s)` 内容后自动在网页内恢复右侧抽屉。
- **Manifest V3 非持久化后台与防重放恢复**：Safari 与 Chrome 均会按需挂起空闲 Background Service Worker，任务状态、配对信息、当前会话 `allowedTabIds` 以及近期 `cmdId -> command.result` 幂等缓存不得只存在内存变量中，必须同步持久化到 `storage.session`（不支持时降级 `storage.local` 配合启动时间戳清理）。*[设计决策]* 若执行中途发生断线或后台挂起：已完成且结果已缓存的 `cmdId` 直接回传缓存结果避免重复操作；若存在结果不明的带副作用指令或未决的高风险确认（`requestId`），重连后一律作废旧 `requestId` 并将任务恢复为**暂停/中断态**提示用户确认后再继续，**严禁静默重放点击、输入或提交指令**。

### 4.2 插件侧独立安全兜底原则（Defense in Depth）
参考开源 Browser MCP 的安全模型，**插件本身是浏览器侧的最终执行守门人**：即便本地服务或外部 Agent 发出越权指令，插件侧仍必须独立完成以下六项硬性校验后才允许触碰页面 DOM：
1. **首次免责同意校验**：用户未完成「自动化风险须知」勾选前，拒绝一切 `command.exec` 指令。
2. **任务归属校验（仅限插件发起）**：每条 `command.exec` 必须携带有效的活跃 `taskId`，且该 `taskId` 必须由当前插件面板通过 `task.start` 主动发起；任何无主或已结束/已停止 `taskId` 的指令一律返回 `UNSOLICITED_TASK_REJECTED`。
3. **站点访问控制校验**：目标 URL 命中黑名单，或处于严格白名单模式但未在白名单中，或属于浏览器受限域（`chrome://`、`chrome-extension://`、`about:`、`favorites://`），直接返回 `DOMAIN_BLOCKED` 错误，绝不注入脚本或读取内容。
4. **标签页作用域校验（方式 A · 会话级生命周期）**：*[设计决策]* 新建对话首次发起任务时锁定 `allowedTabIds = { 启动时的 activeTabId }`，后续自动追加本会话内 Agent 通过 `open_tab` 新建的 `tabId`；**同一对话的多轮追问默认沿用该 `allowedTabIds`**（用户中途手动切换到其他标签页时，不会静默把新标签页加入作用域，需在面板作用域下拉点击「将当前页加入作用域」才会纳入）；点击「新对话」清空并重新锁定当前活跃页。任何试图读取、截屏或操作 `allowedTabIds` 之外标签页的请求一律返回 `TAB_OUT_OF_SCOPE`。
5. **高风险动作与验证拦截复核（双层尽力判定边界）**：除了响应本地 MCP 下发的 `approval.request`，插件 DOM 执行器在执行 `click` / `type` / `submit` 以及在表单或聊天输入框内执行 `press_key(Enter)` 前也进行末梢复核——若目标元素命中表单提交、密码输入、支付/发送/删除强语义，或页面出现登录/验证码特征而未携带对应单次 `approvedRequestId`，插件拒绝静默执行并上报 `APPROVAL_REQUIRED` / `TAKEOVER_REQUIRED`。*[设计决策]* 鉴于任意网站可能通过无语义自定义 JS 控件触发副作用，v1 采用「Agent/MCP 意图级标注 + 插件 DOM 语义与表单提交末梢复核」的**双层尽力判定**：无法从 DOM 判定高风险的普通浏览点击默认放行以保证日常流畅度，并在首次免责须知中如实说明这一能力边界（所有高风险确认均唯一在插件面板内完成）。
6. **动作节流与即时 Stop 熔断**：同一标签页连续交互动作施加默认最小间隔（*[设计决策]* ≥ 250ms）及单回合异常高频软上限（如 10 秒内超过 20 次点击自动暂停提示），防止 Agent 死循环高频狂点触发网站封号；用户点击 Stop 后，插件侧在 ≤ 100ms 内置位熔断标志、丢弃队列中未执行动作并立刻通知本地服务中断 Agent。

---

## 5. 产品交互与视觉规范（UX & Interaction）

以已审阅的 `extension-interaction-v1.html` 及已确认的两项交互决策为准：

### 5.1 双浏览器面板容器形态
- **Chrome（原生 Side Panel）**：
  - 通过 `chrome.sidePanel` 挂载，点击浏览器工具栏插件图标一键展开/收起；支持快捷键呼出（*[设计决策]* 默认 `⌥⇧B`，可在浏览器快捷键设置自定义，避免与 VoiceInput 全局热键 `⌥ Space` 冲突）。
  - 独立于网页视口，在空白页和多标签切换时常驻不闪烁。
- **Safari（页面右侧悬浮抽屉 + 起始页弹窗兜底）**：
  - **已选定形态（方案 A：右侧浮层叠加 Overlay）**：在普通 `http(s)` 网页中，通过独立的 Shadow DOM 根容器挂载于视口最右侧，采用半透明毛玻璃卡片样式（默认宽 348px，左边缘支持拖拽调节 300–480px），带贴边一键折叠/展开小把手；**绝不修改宿主页面 `body` 宽度或 margin**，避免破坏抖音、飞书等固定定位网页排版。
  - **起始页/空白页兜底**：在 Safari 起始页或系统受限页点击工具栏图标时，自动弹出原生工具栏下拉弹窗（复用同一套输入框与语音按钮组件）；用户说出指令（如“打开抖音找 MrBeast 最火的视频”）后，一旦 Agent 打开普通网页，新页面自动展开右侧悬浮抽屉并无缝接续步骤进度显示。

### 5.2 首次启用风险告知与免责确认（必需门禁）
- 用户首次打开面板（或清除存储后重新启用）时，顶部/主内容区展示「浏览器自动化风险须知」：
  - 明示本插件通过自动化方式读取和操作你已登录的网页；
  - 明确举例提示：部分对自动化敏感的网站（如**抖音、知乎、小红书、电商平台、金融/网银系统**）可能会将此类操作识别为机器人行为，进而触发安全验证、限流甚至账号封禁；
  - 声明账号安全与合规风险由用户自行评估并承担，建议结合插件的「站点黑名单 / 严格白名单」功能避开重要敏感账号；
  - 提供必选勾选框「我已充分理解上述风险并自行承担相应后果」与「同意并启用」按钮（同意记录持久化至 `storage.local`，并记录政策版本号以便后续更新时重新告知）。
- 该风险提示同时常驻于「设置 → 站点与安全」顶部与使用说明文档中。

### 5.3 核心 6 态流转与面板交互细节
1. **待机与连接状态（Idle & Connection）**：
   - 顶栏显示连接状态胶囊（`本地服务已连接` / `正在重连…` / `未检测到本地服务`）。
   - 未连接时展示引导卡（尝试一键拉起本地服务 / 前往安装或打开 VoiceInput 客户端 / 重新检测），不直接向普通用户暴露端口输入框。
   - **服务异常与中断提示（插件保持极薄职责）**：插件侧不做系统进程守护，也不自动重跑业务动作；仅在通道意外断开时做轻量指数退避重连（`1s → 2s → 4s`，最多 3 次，用于抹平 MV3 后台休眠）。若仍无法连接、收到本地服务异常退出通知，或任务执行途中服务崩溃恢复后，面板均清晰展示对应提示卡片与手动按钮——例如「本地服务已断开 / 异常退出（重新连接）」「本地服务刚才中断，请确认页面状态后再决定（继续任务 / 重新执行 / 放弃）」「VoiceInput 语音服务暂不可用（可先打字输入或打开客户端）」。
   - 次行提供 **Agent 切换器**（从本地服务动态获取本机可用的 `Claude Code` / `Codex`，记住上次选择）与 **方式 A 标签页作用域下拉**（列出当前允许的标签页及已隔离标签页数量，支持一键把当前正在看的标签页加入本次作用域）。
2. **本地语音聆听与 2 秒轻倒计时自动发送（已选定方案 A）**：
   - 用户点击面板底部「本地语音输入」按钮（支持单击开始/结束，也支持按住说话）后，插件通知本地伴生服务直连 VoiceInput 本地语音引擎开始录音；输入框高亮蓝色脉冲边框，底部显示实时音波与计时，明确标注「VoiceInput 100% 本地转写」。
   - 语音转写结束并上屏至输入框后，默认进入 **2 秒轻倒计时自动发送**（输入框下方浮现进度条：`2s 后自动发送给 Claude Code` + 「立即发送」 + 「取消」）。倒计时期间只要用户点击输入框、按键编辑或点击取消，即刻终止倒计时改为手动修改后发送。
   - 偏好设置提供开关「语音结束后始终手动发送」；同时用户也可直接在输入框打字或使用 VoiceInput 系统全局热键 `⌥ Space` 输入。
3. **Agent 规划与执行中（Running）**：
   - 被操作的网页视口四周呈现柔和蓝色呼吸内边框，左上角显示轻量非遮挡提示胶囊（`● Claude Code 正在操作当前页…`）；抓取 DOM 或执行点击时可在对应元素上短暂闪现编号高亮框（如 `[12]`、`[24]`、`[31]`），帮助用户直观看到 Agent 在看哪里、点哪里。
   - 侧边面板以清晰中文步骤时间线实时推送进度（✓ 已完成 / … 进行中），并提供折叠按钮「查看/收起 Browser MCP 工具调用细节」（方便开发者排错，普通用户默认收起）。
   - 输入框正上方常驻醒目红色横条 **「■ 停止 Stop」**，点击后立刻中止插件侧执行队列并通知本地服务打断 Agent。
4. **任务完成与多轮追问（Done & Follow-up）**：
   - 展示 Agent 的结构化结果总结（如定位到的 MrBeast 播放量最高视频标题、播放量与点赞数据），保持当前会话 ID 活跃，支持用户直接继续语音追问（如“帮我调小一点音量”或“看看他第二火的视频”）；顶栏提供「新对话」按钮清空会话与重置标签页作用域。
5. **高风险动作暂停确认（Confirmation — 方式 A）**：
   - 遇到提交表单、发送消息、支付下单、删除数据或高敏按钮点击时，目标网页边框切换为琥珀色，目标按钮高亮为琥珀色虚线框 + `[ref] 高风险` 标牌。
   - 侧边面板暂停任务并弹出琥珀色确认卡片，清晰展示：**网站域名、即将执行的操作、目标元素内容/摘要、潜在影响**，提供三个按钮：
     - 「确认执行」：仅放行本次具体 `requestId` 的单次动作，不永久放权；
     - 「跳过并取消」：拒绝该动作并把结果回传给 Agent；
     - 「我自己来点」：进入短暂人工接管，用户自己操作后可决定是否继续。
6. **登录 / 验证码 / 风控弹窗人工接管（Human Takeover）**：
   - 检测到登录拦截、扫码二维码、滑块/图形验证码或反爬安全校验弹窗时，Agent 立即暂停，面板展示「需要你亲自完成验证」卡片；用户在左侧网页完成验证后点击「我已完成，继续执行」，插件重新抓取最新页面状态交由 Agent 续跑。

### 5.4 站点访问控制与连接设置页
- **站点访问控制**：
  - 支持两种互斥模式：**黑名单屏蔽模式（默认）** 与 **严格白名单模式**。
  - 支持域名与通配符规则（如 `*.bank.com`、`douyin.com`），并在面板顶部快捷菜单提供「一键将当前网站加入屏蔽 / 允许列表」。
  - *[设计决策]* 默认在黑名单引导区提供常见金融/网银类目的一键保护建议；对内置列表中的强风控社媒域名（如 `douyin.com`、`zhihu.com`、`xiaohongshu.com`），在用户首次对其发起自动化任务时额外弹一次轻量站点风控提示（「该站点反爬较严，存在封号风险，确认继续 / 加入屏蔽」），不硬性禁止用户使用，由用户自主决定。
  - 若用户在 Chrome / Safari 浏览器原生设置中已关闭某站点的扩展访问权限，面板明确提示“已在浏览器权限中禁用当前网站”，不报错崩溃。
- **本地连接发现设置**：
  - 默认自动连接：Safari 固定走原生 Native Messaging；Chrome 优先 Native Messaging，未注册或失败时自动按顺序探测 `127.0.0.1` 的 3 个约定默认端口（*[设计决策]* `19210 → 19211 → 19212`，需与 `feat/browser-mcp-bridge` 最终对齐一致），首次通过 WebSocket 连上时在侧边栏展示 **6 位数字配对码**（参考 Browser MCP 双方随机承诺校验机制），用户核对与客户端一致后点「允许连接」并记住本地身份公钥。
  - 高级设置折叠区提供：**自定义本地端口**输入框（留空恢复默认自动发现）、**重置配对**与**查看连接诊断**按钮。

---

## 6. 技术架构与模块边界（Architecture & Shared Contract）

### 6.1 单一代码库、双端构建分层

```text
┌────────────────────────────────────────────────────────────────────────┐
│  Targets (Thin Browser Shells)                                         │
│  ├── targets/chrome  (manifest.chrome.json · sidePanel mount)          │
│  └── targets/safari  (manifest.safari.json · Shadow DOM drawer/popup   │
│                       + xcrun safari-web-extension-converter wrapper)  │
└──────────────────────────────────┬─────────────────────────────────────┘
                                   │
┌──────────────────────────────────▼─────────────────────────────────────┐
│  Shared Extension Core (TypeScript · Zero Browser-Specific Leakage)    │
│  ├── shared/ui         (Panel App · Timeline · VoiceComposer · RiskUI  │
│  │                      · Settings · FirstRunDisclaimer)               │
│  ├── shared/policy     (DisclaimerGate · DomainRuleEngine · TabScope   │
│  │                      · RiskClassifier · RateLimiter · StopBreaker)  │
│  ├── shared/dom-engine (InteractiveSnapshot · RefMap · ActionExecutor  │
│  │                      · VisualHighlighter · Captcha/LoginDetector)   │
│  ├── shared/background (TaskSessionStore · TabTracker · CommandRouter  │
│  │                      · SW Wake/Reconnect Recovery)                  │
│  └── shared/protocol   (Versioned Wire Schema v1 · TransportAdapter:   │
│                         NativeMessagingTransport | LocalWSTransport    │
│                         · Single-Helper Client Routing)                │
└──────────────────────────────────┬─────────────────────────────────────┘
                                   │  薄转发垫片 (Thin Native Messaging Shim)
                                   │  或 127.0.0.1 WS + 6位配对 (Chrome 兜底)
┌──────────────────────────────────▼─────────────────────────────────────┐
│  Single-Instance Local RPC Helper (并行项目 feat/browser-mcp-bridge)    │
│  全机唯一单例 · 统一 Browser MCP Server · Agent Bridge (Claude / Codex) │
│  VoiceInput Local ASR Direct Hook (多窗口/多浏览器统一注册路由)         │
└────────────────────────────────────────────────────────────────────────┘
```

### 6.1.1 多窗口、多浏览器与单实例 RPC Helper 协同规则
- **服务层全机单例（绝不因多窗口重复起 MCP）**：
  - **同浏览器多窗口（如开 2 个 Chrome 窗口）**：同一 Profile 内所有窗口共用**同一个 Background Service Worker**，插件与本地 RPC Helper 之间只维持 **1 条连接**，不同窗口的面板仅通过 `windowId` 做消息路由。
  - **跨浏览器 / 多 Profile（如同时开 Chrome 与 Safari）**：虽然操作系统按浏览器进程拉起各自的 Native Messaging 宿主，但约定该宿主仅为**极薄的 RPC 转发垫片（Thin Shim）**，统一连接到 macOS 上唯一常驻的 **RPC Helper 单例**（通过 XPC / Unix Domain Socket / 本机 RPC）。插件在 `hello` 握手中携带唯一 `clientInstanceId`、`browserType` 与 `windowId`，绝不会在本地拉起多个重复的 MCP 服务进程。
- **会话与并发保护（*[设计决策]*）**：
  - 每个浏览器窗口保留各自独立的 `windowId` 作用域与对话视图（窗口 A 锁定的 `allowedTabIds` 不会串到窗口 B）。
  - 同一时刻全机默认只允许 **1 个运行中的自动化任务**（防两个窗口同时抢焦点、抢本地 Agent 或互相干扰页面）；当窗口 A 正在执行任务时，用户在窗口 B 打开侧边栏会看到清晰的「另一个窗口正在执行任务（可一键切换查看或停止）」状态条，等当前任务结束或停止后再发起新任务。

### 6.2 页面理解与执行内核（`shared/dom-engine`）
为让 Claude Code / Codex 在不依赖 `chrome.debugger` 的前提下依然高精度、低 Token 消耗地理解并操作现代 SPA 网页（如抖音、知乎、飞书）：
1. **高信噪比交互快照（`browser.snapshot`）**：
   - 遍历主文档与同源 iframe，过滤 `display:none` / `visibility:hidden` / 零尺寸 / 被遮挡元素，提取页面标题、URL、滚动位置、核心可读正文摘要，以及所有可见可交互节点（按钮、链接、输入框、选项卡、下拉菜单、视频/商品卡片）。
   - 为每个可交互节点生成本次快照有效的短整数编号 `ref`（如 `[12]`、`[24]`、`[31]`），输出紧凑结构：`[ref] role "accessibleName" (value/state, boundingHint)`，并将 `ref -> WeakRef<Element>` + 备用 CSS/属性选择器保存在 Content Script 中。
   - 若执行动作时原元素已被 SPA 重渲染卸载（`STALE_REF`），自动返回明确错误码引导 Agent 重新抓取最新快照，避免盲点错位。
2. **视觉截图补充（`browser.screenshot`）**：
   - 调用双端通用的 `tabs.captureVisibleTab` 截取当前可见视口（压缩为适度分辨率 JPEG/PNG），供 Agent 在复杂卡片排版（如视频封面播放量、图表、视觉布局）时按需“看图”。
3. **跨浏览器可靠动作执行（`ActionExecutor`）**：
   - 支持标准原子动作：`open_tab`、`switch_tab`、`close_tab`、`navigate`、`go_back`、`snapshot`、`screenshot`、`click(ref)`、`type(ref, text, clear, submit)`、`press_key(key)`、`scroll(direction|toRef)`、`select_option(ref, value)`、`hover(ref)`、`wait_for(text|idle, timeoutMs)`、`extract_text(selector?)`。
   - 针对 React/Vue/现代前端框架的受控输入框，`type` 动作统一通过原生 `HTMLInputElement.prototype.value` setter 配合 `input` / `change` 事件派发，确保抖音、飞书等 SPA 搜索框和表单正确响应。
   - 所有动作自带短超时（默认 10s）与可见性滚动（操作前自动 `scrollIntoView({ block: 'center' })`）和视觉高亮反馈。

### 6.3 与本地服务的通信契约（`shared/protocol` v1 — 跨 Worktree 接缝）
本节作为与并行项目 `feat/browser-mcp-bridge` 对齐的基线契约（所有消息均带 `protocolVersion: "1.0"`、`msgId`、`timestamp`）：

| 方向 | 消息类型 | 核心负载与用途 |
|---|---|---|
| 插件 → 本地服务 | `hello` / `pair.confirm` | 上报 `clientInstanceId`、`browserType`（`chrome`/`safari`）、插件版本及当前窗口列表；WebSocket 模式附配对确认 |
| 本地服务 → 插件 | `hello.ack` / `pair.challenge` | 返回协议版本、可用 Agent 列表（`claude-code`/`codex`）、VoiceInput 本地语音是否就绪；首次 WS 连接下发 6 位配对码 |
| 插件 → 本地服务 | `task.start` | `taskId`、`sessionId`（多轮续接）、`clientInstanceId`、`windowId`、`agentId`、`prompt`、`activeTabContext`（tabId/url/title）、`allowedTabIds` |
| 插件 → 本地服务 | `task.cancel` | 用户点击 Stop 立即发送，要求立刻终止 MCP 调用并打断 Agent |
| 本地服务 → 插件 | `task.event` | 流式推送：`step_update`（面向用户的中文摘要）、`mcp_call`（可展开工具详情）、`assistant_message`、`done`、`error` |
| 本地服务 → 插件 | `command.exec` | 下发原子浏览器操作指令（`cmdId`、`taskId`、`tabId`、`action`、`params`、`approvedRequestId?`） |
| 插件 → 本地服务 | `command.result` | 返回操作结果、快照/截图数据，或插件侧守门拒绝码（`DOMAIN_BLOCKED` / `TAB_OUT_OF_SCOPE` / `APPROVAL_REQUIRED` / `TAKEOVER_REQUIRED` / `STOPPED` / `STALE_REF`） |
| 本地服务 → 插件 | `approval.request` | 高风险动作暂停确认请求（`requestId`、`domain`、`actionSummary`、`ref`、`impactNote`） |
| 插件 → 本地服务 | `approval.respond` | 用户操作结果：`approve`（仅放行本 `requestId`）/ `reject` / `takeover` |
| 本地服务 → 插件 | `takeover.request` | 通知面板切入登录/验证码人工接管态（`taskId`、`reason`） |
| 插件 → 本地服务 | `takeover.resume` | 用户点击「我已完成，继续执行」后发送，触发重新快照并续跑 |
| 插件 ↔ 本地服务 | `voice.start` / `voice.stop` / `voice.transcript` | 侧边面板语音按钮直连本机 VoiceInput，接收 `partial` 与 `final` 本地转写文本及音频电平 |

*[已确认边界 · 单向面板发起]* v1 所有自动化任务均从浏览器插件面板发起并绑定本插件生成的 `taskId`，所有高风险确认（`approval.request` / `approval.respond`）与人工接管（`takeover.request` / `takeover.resume`）均唯一在浏览器插件面板内闭环完成；本地伴生服务仅在执行当前插件发起的 `taskId` 时，通过统一 Browser MCP 将工具调用转发给对应浏览器实例。

### 6.4 对本地 RPC Helper / Browser MCP 协议的硬性对接要求（供 `feat/browser-mcp-bridge` 对齐）
为保证两个并行 worktree 后续零摩擦联调，插件侧对本地 RPC Helper 与 Browser MCP 提出以下 7 项契约要求：
1. **统一信封与 Native Messaging 体积上限**：
   - 所有双向消息统一采用 UTF-8 JSON 信封：`{ protocolVersion: "1.0", msgId, timestamp, type, payload }`。
   - 兼容 Chrome Native Messaging 单条消息 **1 MB** 硬上限：单次消息负载（含 `screenshot` base64 或大页 `snapshot`）约定控制在 **≤ 800 KB**；超限截图需在传输前压缩或支持分片。
   - Chrome WebSocket 兜底通道（默认端口池 `19210 → 19211 → 19212`，仅监听 `127.0.0.1`）必须校验 `Origin` 为合法插件 ID，并支持首次 6 位配对码双向校验。
2. **全机单实例路由、状态同步与心跳**：
   - 无论通过 Safari/Chrome 的薄 Native Messaging 转发垫片还是 WebSocket 连入，底层必须汇入**唯一本机 RPC Helper 单例**。
   - `hello.ack` 必须返回：`availableAgents`（含本机就绪状态，如 `claude-code`/`codex`）、`voiceAvailable` 以及当前全局 `activeTask`（如有其他窗口正在运行任务，方便新开窗口立即展示状态条而非盲目发起冲突任务）。
   - 支持轻量 `ping` / `pong` 心跳（建议 15–20 秒），适配 MV3 Service Worker 休眠唤醒后的快速重连与状态对账。
3. **单向任务归属、单活跃任务锁与快速中断**：
   - 仅允许执行由插件通过 `task.start` 发起且活跃的 `taskId`；若已有任务运行中收到其他窗口的 `task.start`，返回结构化错误 `TASK_BUSY`（附占用窗口信息）。
   - 收到 `task.cancel` 后，RPC Helper 必须在 **≤ 500ms** 内中止挂起的 MCP 工具调用、打断当前 Claude Code / Codex 回合并回传 `cancelled` 事件。
4. **错误码透传与非幂等防重放**：
   - MCP 工具层必须识别并向 Agent 友好透传插件返回的结构化错误码：`STALE_REF`（提示 Agent 重新调用 `snapshot`）、`DOMAIN_BLOCKED`（告知站点受用户黑白名单禁止，勿盲目重试）、`TAB_OUT_OF_SCOPE`（仅限当前作用域或新开标签页）、`APPROVAL_REQUIRED` / `TAKEOVER_REQUIRED`（挂起并转入确认/接管流程）、`RATE_LIMITED`、`STOPPED`、`UNSOLICITED_TASK_REJECTED`。
   - 每条 `command.exec` 必须带唯一 `cmdId` 与显式 `timeoutMs`；发生断线重连时，对 `click` / `type` / `press_key` 等带副作用动作**严禁更换新 `cmdId` 自动重放**，仅允许按原 `cmdId` 查询幂等缓存或暂停交由用户确认。
5. **高风险确认与人工接管的长时挂起机制**：
   - 触发 `approval.request` 或 `takeover.request` 时，对应的 MCP 工具调用必须支持**长时挂起（建议 ≥ 5 分钟，不触发普通 15s 指令超时）**等待插件回传 `approval.respond` 或 `takeover.resume`。
   - 用户点「确认执行」后，重新下发的 `command.exec` 必须携带该次单次有效的 `approvedRequestId`（绑定对应 `cmdId`/`ref`/`domain`，用后即废）；用户点「跳过并取消」后，MCP 工具应明确告知 Agent “用户拒绝了此操作”，引导其停止而非重复重试同一高风险点击。
6. **流式进度分层与本地语音直连接口**：
   - `task.event` 需将面向普通用户的简洁步骤摘要（`step_update`）与底层工具调用明细（`mcp_call`：工具名、脱敏参数、耗时、结果状态）分字段推送，支撑面板默认的清晰时间线与按需展开。
   - 代理本机 VoiceInput 提供 `voice.start` / `voice.stop` → `voice.transcript(partial | final | level | error)` 流式回传；当 VoiceInput 未运行或不可用时明确返回 `voiceAvailable: false` / `VOICE_UNAVAILABLE`，让插件平滑退化为打字输入。
7. **进程保活、崩溃熔断与重试职责边界**：
   - **职责划分**：系统进程拉起、有界自动重启、崩溃熔断与业务级重试决策统一由本地 RPC Helper / MCP 侧（配合 macOS `launchd` / `SMAppService` 与薄转发垫片）承担；浏览器插件保持极薄，仅做轻量通道重连（最多 3 次）与面向用户的状态提示及手动按钮。
   - **防崩溃死循环与尊重主动退出**：RPC Helper 意外崩溃时由本地侧做有界拉起与节流（例如 60 秒内崩溃 ≥ 3 次触发熔断停止自动重启）；若用户主动退出服务/关闭开关，标记正常停机状态，绝不强行自启。
   - **与 VoiceInput 主 App 松耦合**：VoiceInput 主 App 异常退出时不得拖垮 RPC Helper 与浏览器文字任务，仅通过 `voiceAvailable: false` / 状态事件通知插件提示用户。
   - **中断任务的明确状态上报**：当 RPC Helper 或 Agent 子进程在任务途中崩溃重启并重新握手时，不得静默重跑带副作用步骤，需通过 `task.event({ kind: "interrupted", reason, recoverable })` 通知插件展示手动恢复卡片（由用户点继续/重跑/放弃）。

---

## 7. 验证与验收标准（Verification & Acceptance）

插件完成开发后，需通过以下六项硬性验收：

1. **安全门禁与站点规则单元测试（自动化）**：
   - 覆盖首次免责未勾选拦截、无主 `taskId` 拒绝、黑名单命中拦截、严格白名单放行/拦截、通配符域名匹配、多轮会话标签页作用域沿用与越权 `tabId` 拒绝、表单内 `Enter` 风险复核、断线防重放（`cmdId` 幂等缓存与不确定指令暂停恢复）、Stop 熔断丢弃排队指令、以及 250ms 动作节流与高频熔断。
2. **DOM 快照与 SPA 执行稳定性测试（自动化 + 实站）**：
   - 在含动态渲染、受控输入框、模态框、长列表滚动的测试页与真实站点（如搜索页、表单页、视频列表页）验证 `snapshot` 元素编号准确度、Token 精简度、`STALE_REF` 恢复与 React/Vue 受控输入成功率。
3. **双浏览器容器与视觉隔离验收（Chrome + Safari on macOS 27.3.1）**：
   - Chrome：验证原生 Side Panel 开关、跨标签常驻、顶部无黄色调试横幅。
   - Safari：验证通过 `safari-web-extension-converter` 封装后在抖音、知乎、飞书、GitHub 等 4 类代表网页上展开右侧 Shadow DOM 悬浮抽屉——确认零样式污染、拖拽改宽顺滑、原网页固定定位布局不错位；验证在 Safari 起始页/空白页自动启用工具栏弹窗，打开目标页后自动切回右侧抽屉。
4. **本地连接发现与断线恢复验收**：
   - 覆盖 Safari Native Messaging 自动连通、Chrome Native Messaging 自动连通、Chrome 禁用 Native Messaging 时自动探测 `19210–19212` + 6 位码配对、高级设置手动改端口、以及本地服务未启动时的引导卡和 Background Service Worker 休眠后自动重连。
5. **本地语音与 2 秒倒计时交互验收**：
   - 验证面板语音按钮直连 VoiceInput 实时上屏、松手 2 秒自动发送、期间点取消/打字立即终止倒计时、以及设置页切换为“始终手动发送”生效。
6. **端到端业务与方式 A 风控流验收**：
   - 跑通完整典型场景（“打开抖音，找到 MrBeast 播放量最火的视频看一下”），支持 Claude Code 与 Codex 切换；
   - 验证高风险表单提交/发消息触发琥珀色确认卡（确认放行单次 / 拒绝取消 / 人工接管均正确）；
   - 验证遇到登录二维码/验证码时自动暂停接管，人工完成后点击继续能无缝续跑；
   - 验证运行中点击 Stop 后 ≤ 300ms 停住一切页面操作。

---

## 8. 交由实现阶段决定的细节（Left to the Builder）

以下工程细节不影响已定产品体验与契约边界，交由实现计划与开发阶段择优定案：
- WebExtension 构建脚手架选型（如 WXT 或 Vite + 自定义双目标 Manifest 构建脚本），硬要求是零手改即可产出 `chrome-mv3` 与可直接输入 `xcrun safari-web-extension-converter` 的 `safari-mv3` 构建包。
- 面板前端轻量框架选型（React 19 或 Preact + TypeScript），硬要求是打包体积轻量且样式可完全封装在 Safari Shadow DOM 内。
- `browser.snapshot` 输出文本的精确序列化格式、单次最大交互元素截断阈值与截屏压缩参数（可按实测 Claude Code / Codex 表现调优）。
- 高风险按钮语义词表与登录/验证码 DOM 特征规则集的具体维护格式（建议外置 JSON 配置文件便于按网站持续迭代）。
- 图标视觉细节、动画缓动曲线与 Safari App Extension 嵌入 VoiceInput Xcode 工程的自动化构建脚本。
