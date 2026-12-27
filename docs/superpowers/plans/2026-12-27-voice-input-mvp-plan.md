# 桌面端本地语音输入（VoiceInput）MVP 分阶段实施计划

- **日期**：2026-12-27
- **上游设计文档**：`docs/superpowers/specs/2026-12-27-voice-input-mvp-design.md`
- **交互原型参考**：`.superpowers/brainstorm/52269-1798337339/content/interaction-v2.html`、`interaction-v3.html`
- **本机验证环境**：Apple M5 Pro（48 GB 统一内存）、macOS 27.3.1、Xcode 27.3、Swift 6.4.4、`xcodegen` 已就绪
- **总周期预估**：约 **10–12 个有效开发日**（按 6 个主阶段 + 本地 MCP 集成子阶段推进，每阶段均有明确自动化测试或门禁指标）

---

## 0. 工程目录结构与边界规范

从第一天按「薄 macOS 壳层 + 零 UI 依赖的核心组件包 + 可插拔 MLX 推理包」组织仓库，确保原型跑通后 `VoiceInputCore` 可直接封装为 `VoiceInputCore.framework` 并导出 C-ABI 供未来 Rust / 多平台调用：

```text
VoiceInput/
├── .gitignore                          # 忽略 .superpowers/、.build/、DerivedData/、Models/、*.xcodeproj
├── project.yml                         # XcodeGen 工程配置（自动生成 VoiceInput.xcodeproj）
├── docs/superpowers/
│   ├── specs/2026-12-27-voice-input-mvp-design.md
│   └── plans/2026-12-27-voice-input-mvp-plan.md
├── Packages/
│   └── VoiceInputCore/                 # 纯 Swift Package（严禁 import AppKit / SwiftUI / Carbon）
│       ├── Package.swift
│       ├── Sources/
│       │   ├── CRNNoise/               # 内嵌极轻量纯 C 降噪模块（RNNoise，BSD-3，~100 KB）
│       │   ├── VoiceInputCore/
│       │   │   ├── Contract/           # CoreCommand / CoreEvent / CoreStateSnapshot（纯值类型 DTO）
│       │   │   ├── Coordinator/        # SessionCoordinator（纯状态机，10 分钟上限与 30s 预警）
│       │   │   ├── Audio/              # AudioRingBuffer、WAVSpillWriter、AdaptiveDenoiser、VADGuard
│       │   │   ├── Pipeline/           # PostProcessingPipeline、RuleBasedPolisher、PersonalDictionary
│       │   │   ├── Memory/             # MemoryBudgetGuard（RAM 分档、内存压力监听、空闲卸载）
│       │   │   ├── Models/             # ModelRegistry（后台下载、SHA-256 校验、热切换）
│       │   │   ├── Storage/            # SQLiteHistoryStore（WAL + iCloud 就绪 Schema + JSONL 兜底）
│       │   │   ├── Diagnostics/        # CoreLogger（默认脱敏滚动 JSONL + 写盘失败内存环形兜底）
│       │   │   └── Sync/               # SyncAdapter 协议 + NoopSyncAdapter
│       │   └── VoiceInputMLX/          # 独立 Target：仅在协议后封装 mlx-swift ASR 与 LLM
│       │       ├── MLXChineseASREngine.swift
│       │       └── MLXLLMPolisher.swift
│       │   └── VoiceInputMCP/          # 独立 Target：MCP JSON-RPC 2.0 协议模型、Tools/Resources 路由与 UDS IPC 编解码
│       │       ├── MCPProtocol.swift
│       │       ├── MCPToolRouter.swift
│       │       └── LocalSocketTransport.swift
│       └── Tests/
│           └── VoiceInputCoreTests/    # 状态机、容错写盘、VAD 防幻觉、内存与丢帧 Benchmark 测试
├── MCPBridge/
│   └── main.swift                      # 轻量 stdio 可执行文件 voiceinput-mcp（内置于 App Bundle Contents/MacOS/）
├── Resources/
│   ├── Prompts/polish-modes.json       # 三档润色 Prompt 外置配置（便于跨平台复用）
│   └── models-manifest.json            # 分档模型清单与 SHA-256 校验表
├── App/                                # macOS 壳层（SwiftUI + AppKit，零核心业务逻辑）
│   ├── VoiceInputApp.swift
│   ├── System/
│   │   ├── AppleSpeechAnalyzerEngine.swift  # SpeechAnalyzer + SpeechTranscriber + AssetInventory
│   │   ├── AppleFoundationModelPolisher.swift
│   │   ├── HotkeyAdapter.swift              # Carbon RegisterEventHotKey + CopySymbolicHotKeys + 可选单修饰键
│   │   ├── TextInsertionAdapter.swift       # 目标绑定 + 剪贴板快照/延迟恢复 + 27.3 降级 + 安全 ⌘Z
│   │   ├── InterruptionMonitor.swift        # CXCallObserver + CoreAudio 路由/独占 + 2s 静音狗 + 休眠锁屏
│   │   ├── AudioDeviceManager.swift         # CoreAudio 输入设备枚举、DeviceUID 持久化绑定与断连自动回退
│   │   ├── PermissionInspector.swift        # macOS 27.3 权限检测与诊断
│   │   ├── DiagnosticsExporter.swift        # OSLog 桥接 + 一键打包脱敏诊断包 (.zip + .ips 崩溃报告)
│   │   └── LocalMCPHost.swift               # 0600 权限 Unix Domain Socket 宿主与细粒度权限守卫
│   ├── DynamicIsland/                  # 非抢焦 NSPanel、刘海坐标适配、外接屏顶部胶囊、6 态视图
│   ├── Tray/                           # 15fps 极简三道声波托盘动画 + 轻量 Popover
│   ├── Onboarding/                     # 3 步零恐慌首启引导 + 试说沙盒
│   └── Settings/                       # 5 标签偏好设置（含音频与麦克风）+ 热键录制器与 4 层冲突验证
└── Benchmarks/
    ├── Fixtures/                       # 30 条中文/中英混说/含噪/纯噪音测试音频与参考文本
    └── run-benchmarks.sh               # 一键跑内存、丢帧、延迟与 CER 回归报告
```

### 核心第三方依赖（全部通过 SwiftPM 管理）
- **MLX 本地大模型润色**：`https://github.com/ml-explore/mlx-swift-lm`（官方 `MLXLLM` / `MLXLMCommon`）
- **MLX 本地中文 ASR（Qwen3-ASR）**：`https://github.com/Neywa-Labs/mlx-audio-swift`（`MLXAudioSTT` 模块）或 `https://github.com/holovchenko/qwen3-asr-swift`（在 Phase 4 首步以 15 分钟 Spike 验证 Swift 6.4.4 / Xcode 27.3 编译兼容性后锁死版本）
- **端侧降噪**：直接内嵌标准 C 源码 `CRNNoise`（源自 Mozilla/Xiph `rnnoise`，BSD-3-Clause，~100 KB，无第三方供应链风险且天然可跨平台）
- **本地存储**：系统自带 `libsqlite3`（零外部重型 ORM，确保标准 SQLite 3 文件可直接被未来 Rust 内核读写）

---

## 1. 分阶段实施路线（Phases 0 – 5）

### Phase 0：仓库初始化、工程骨架与架构边界守卫（预计 0.5 天）

**目标**：建立可重复构建的工程骨架与自动化架构边界测试，让后续每个阶段都能测试驱动推进。

**任务清单**：
1. 初始化 Git 仓库并配置 `.gitignore`（排除 `.superpowers/`、`.build/`、`DerivedData/`、`*.xcodeproj`、本地下载的模型缓存）。
2. 创建 `Packages/VoiceInputCore/Package.swift`，配置 `CRNNoise`、`VoiceInputCore`、`VoiceInputMLX`、`VoiceInputMCP` 与 `VoiceInputCoreTests` Target（macOS 26+）。
3. 编写 `project.yml`（XcodeGen），生成非沙盒 macOS 菜单栏应用 `VoiceInput`（`LSUIElement = YES`，配置 `NSMicrophoneUsageDescription`、`NSSpeechRecognitionUsageDescription`，配置稳定的 Apple Development 签名，并预留打包辅助 CLI `voiceinput-mcp` 至 `Contents/MacOS/`）。
4. 编写 **架构边界静态守护测试**：在 `VoiceInputCoreTests` 中加入扫描脚本/测试，断言 `Sources/VoiceInputCore/` 下任何文件都不包含 `import AppKit`、`import SwiftUI` 或 `import Carbon`。

**阶段验收命令与门禁**：
- `swift test --package-path Packages/VoiceInputCore` 全绿；
- `xcodegen generate && xcodebuild -project VoiceInput.xcodeproj -scheme VoiceInput -destination 'platform=macOS' build` 零报错。

---

### Phase 1：`VoiceInputCore` 核心状态机、音频预处理与容错存储（预计 1.5–2 天）

**目标**：在不依赖任何 macOS UI 和重型 AI 模型的前提下，把核心业务状态机、防丢音缓冲、自适应降噪/VAD、三档规则清洗和容错存储全部跑通并通过高覆盖单元测试。

**任务清单**：
1. **跨边界纯值类型契约（`Contract/`）**：
   - 定义 `CoreCommand`、`CoreEvent`、`CoreStateSnapshot`、`PolishMode`（`raw / lightCleanup / written`）、`InterruptionReason`、`DictationRecord`（全部为 `Sendable` + `Codable` 值类型）。
2. **核心状态机（`SessionCoordinator`）**：
   - 实现 6 态流转（`idle → listening → polishing → readyToInsert / fallbackCopied / interruptedSaved → idle`）。
   - 实现单次听写 **10 分钟硬上限**与 9 分 30 秒倒计时预警事件；实现前置预录（Pre-roll）缓冲与异步引擎就绪后的无缝 flush，杜绝吞首字。
3. **音频采集与写盘容错（`Audio/`）**：
   - 实现固定上限 19.2 MB（10 分钟 16kHz 单声道 Int16 PCM）的无锁/低争用 `AudioRingBuffer`。
   - 实现后台串行 `WAVSpillWriter`：落盘失败（只读/磁盘满）时捕获错误并**无感切换纯内存模式**，发出非阻塞告警事件；内存达 10 分钟上限时自动安全封存并触发转写。
4. **自适应降噪与 VAD 防幻觉（`CRNNoise` + `AudioPreprocessor`）**：
   - 接入 `CRNNoise` C 模块并封装 Swift 安全桥接（48kHz 帧重采样适配）。
   - 实现前 200 ms 环境底噪估算与三档模式（`auto / strong / off`）；当系统「语音突显」已开启时自动旁路。
   - 实现 VAD 有效人声时长统计：有效人声 `< 0.3s` 直接拦截输出 `noClearSpeech` 事件，防止纯噪音触发 ASR 幻觉。
5. **文本后处理与容错存储（`Pipeline/`、`Storage/`、`Sync/`）**：
   - 实现 `RuleBasedPolisher`（标点规范、中英混排空格、常见中文口头禅清洗）、外置 `polish-modes.json` 加载器及 `PersonalDictionary` 替换。
   - 实现 `SQLiteHistoryStore`（WAL 模式、原子写、预埋 `id / createdAt / updatedAt / deletedAt / deviceId / syncState` 字段，文本与音频路径分表）+ SQLite 异常时降级追加 `emergency-history.jsonl` 及下次启动自动回补。
   - 定义 `SyncAdapter` 协议并注入 `NoopSyncAdapter`。
6. **默认脱敏日志模块（`Diagnostics/`）**：
   - 定义跨平台 `CoreLogger` / `DiagnosticsSink` 协议与结构化 `LogEntry`（时间戳、level、category、sessionId、安全元数据字典）。
   - 实现本地滚动 JSONL 写入器（`~/Library/Logs/VoiceInput/voiceinput-YYYY-MM-DD.jsonl`，单文件 5 MB、保留 7 天），内置**强制脱敏守卫**（默认禁止写入语音文本、润色结果与剪贴板内容），磁盘只读/满时自动降级为内存环形日志缓冲。

**阶段验收门禁（测试先行）**：
- 状态机全路径单测（正常、取消、10 分钟自动封存、中断保存、恢复重试）；
- 故障注入测试：模拟磁盘只读/满目录写音频与写历史，断言录音与结果输出 100% 不中断；
- 日志脱敏与容错单测：注入模拟转写/剪贴板内容，断言生成的 JSONL 日志中 **0 字节原文泄漏**，且只读目录下日志写入不抛异常、自动落入内存环形缓冲；
- 噪音防幻觉测试：喂入 5 段纯风扇/白噪/键盘敲击 WAV，断言拦截率 **100%**；
- `swift test --package-path Packages/VoiceInputCore` 全部通过。

---

### Phase 2：macOS 原生闭环 MVP — 系统端侧识别、安全上屏与异常中断（预计 2 天）

**目标**：在不做复杂动画前，先让 App 成为一个**真实可用**的零等待本地语音输入工具，能在微信、Chrome、VS Code、备忘录和终端中稳定说话上屏，并完美应对 macOS 27.3 权限与来电中断。

**任务清单**：
1. **Apple `SpeechAnalyzer` 端侧引擎（`AppleSpeechAnalyzerEngine`）**：
   - 使用 `SpeechAnalyzer` + `SpeechTranscriber`（开启 `volatile` 实时预览），**严禁使用旧版 `SFSpeechRecognizer`**。
   - 集成 `AssetInventory` 语言包状态检查与一次性下载进度回调（含完全离线无资源时的友好提示）。
2. **全局热键与首启冲突避让（`HotkeyAdapter`）**：
   - 使用 Carbon `RegisterEventHotKey` 注册默认 `⌥ Space`（零输入监控权限）。
   - 启动时调用 `CopySymbolicHotKeys` 检测系统冲突，冲突时按 `⌥ Space → ⌘⇧D → ⌃⌥Space` 自动避让。
   - 实现 350 ms 混合触发（长按说话 / 短按切换）与双击 `Esc` 取消；实现进阶单修饰键的 `CGEventTap` 监听与权限丢失自动回退机制。
3. **目标绑定、安全插入与 macOS 27.3 降级（`TextInsertionAdapter`）**：
   - 按下热键瞬间锁定 `targetApp`（`bundleIdentifier` + `pid`）。
   - 润色完成后执行焦点与中断二次校验：若已切窗或触发中断，**绝不盲贴**，走剪贴板降级。
   - 授权应用执行「全类型剪贴板快照 → 写入结果 → 模拟 `⌘V` → 延迟 400 ms 恢复原剪贴板」。
   - 实现安全「撤回 / 还原原文」守卫（仅在 4 秒窗内、停留在原应用且无后续按键时启用 `⌘Z`，否则仅保留「复制原文」）。
4. **全维度异常中断监听（`InterruptionMonitor`）**：
   - 集成 CallKit `CXCallObserver`、`AVAudioEngineConfigurationChange`、CoreAudio 默认输入设备/独占监听、2 秒零帧静音看门狗、`NSWorkspace` 锁屏/休眠监听。
   - 触发中断时第一时间释放麦克风，有效语音 ≥ 1.0 秒自动保存至待恢复列表，严禁通话期自动粘贴；普通外设热插拔尝试 500 ms 内无感续录。
   - 实现 `AudioDeviceManager`：枚举当前所有 CoreAudio 输入设备（内置麦 / AirPods / USB 麦），按稳定的 `AudioDeviceUID` 持久化用户首选设备，离线时自动回退至系统默认/内置麦，重连后自动切回。
5. **OSLog 桥接与一键诊断包导出器（`DiagnosticsExporter`）**：
   - 将 `VoiceInputCore` 日志事件同步输出至系统 `os.Logger`（子系统 `com.voiceinput.app`）。
   - 实现一键打包导出 `.zip`（汇集近 48h 脱敏滚动日志 + 内存兜底日志 + 设备/权限/模型环境快照 `diagnostics-summary.json` + 近 3 份 `VoiceInput-*.ips` 崩溃报告），供 Phase 3 界面直接调用。

**阶段验收门禁**：
- 在本机 macOS 27.3.1 上手工通过 **3 种授权态 × 5 类应用**（备忘录、微信、Chrome、VS Code/飞书、终端）插入与剪贴板无损恢复实测；
- 实测切窗不盲贴、FaceTime/微信通话呼入立即释放麦克风并保留待恢复录音。

---

### Phase 3：灵动岛、动态三道声波托盘、首启引导与偏好设置（预计 2 天）

**目标**：1:1 落地已确认的 `interaction-v2.html` 与 `interaction-v3.html` 交互体验，确保普通用户开箱即懂、零焦点干扰。

**任务清单**：
1. **顶部灵动岛悬浮窗（`DynamicIsland/`）**：
   - 基于无边框 `NSPanel`（`.nonactivatingPanel`、`level = .statusBar + 3`、`collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]`）实现。
   - 检测当前活跃光标所在 `NSScreen`：`safeAreaInsets.top > 0` 时精准贴合刘海平滑展开；外接无刘海屏自动降级为顶部居中悬停胶囊。
   - 完整实现 6 态 UI（待机隐藏 / 聆听波形+计时+可点档位+预览 / 润色脉冲 / 4 秒已插入确认条含安全还原与撤回 / 琥珀色 27.3 降级 `⌘V` 提示 / 后台升级进度）。
2. **极简三道声波动态托盘 + 轻量面板（`Tray/`）**：
   - 实现 `AnimatedTrayController`：~15fps 低功耗渲染 5 种图标态（待机静态 / 聆听随真实麦克风电平跳动 / 润色三点脉冲 / 2 秒 `✓` 或 `⌘V` 闪现 / 后台下载蓝点），自动适配浅/深色菜单栏。
   - 实现 `TrayPopoverView`：隐私徽章、按当前应用记住润色档位、后台模型升级与内存释放、当前输入麦克风显示与快捷切换、置顶待恢复录音卡片、最近历史记录（复制/看原文/删除），以及底部 **「导出诊断日志」** 快捷按钮与「偏好设置…」入口。
3. **3 步零恐慌首启引导（`Onboarding/`）**：
   - 第 1 步麦克风 + `AssetInventory` 检查；第 2 步 macOS 27.3「仅勾选常用应用 / 先跳过」图文引导；第 3 步内置试说沙盒 + 默认勾选 Wi‑Fi 后台下载本地高清包。
4. **5 标签偏好设置、音频设备管理与热键冲突验证（`Settings/`）**：
   - 实现 `快捷键与触发 / 音频与麦克风 / 润色与词典 / 本地模型与内存 / 27.3 权限与诊断` 五标签窗口。
   - 落地 **4 层热键冲突保护**：危险键拦截、`CopySymbolicHotKeys` 系统冲突标红、一键安全预设与恢复默认、注册后**「试按一次验证」**（3 秒未收到按键回调即提示可能被 Raycast/微信等第三方抢占）。
   - 在「音频与麦克风」页落地指定输入设备选择（跟随系统 / 内置麦 / AirPods / 外接 USB，附 AirPods HFP 音质提示）、实时收音试音电平条、设备断连自动回退开关、环境降噪三档模式与系统「语音突显」只读状态提示。
   - 在「27.3 权限与诊断」页落地 **「日常日志与异常反馈」** 卡片：明确展示脱敏范围（不含语音/转写正文），提供 **「一键导出诊断包 (.zip)」** 主按钮（弹出保存路径默认桌面，导出后自动在 Finder 中高亮选中），免除普通用户手动找目录的成本。

**阶段验收门禁**：
- 全程交互焦点回归：点击灵动岛切换档位、点击「还原原文」、点击托盘图标均不夺走目标输入框焦点；
- 在内置刘海屏与全屏应用内验证灵动岛展开不切 Space；
- 逐一触发 5 种热键场景（正常 / `⌘Space` 系统冲突 / `⌘C` 危险键 / 第三方抢占试按失败 / 单修饰键权限回退），交互与提示全部符合 v3 原型。

---

### Phase 4：`mlx-swift` 本地高精度中文 ASR、润色模型与内存预算管控（预计 2–3 天）

**目标**：落地方案 2 的核心体验——后台无感升级到本地 `mlx-swift` 高精度中文识别与书面语润色，同时通过严格的 `MemoryBudgetGuard` 杜绝内存抢占和录音失败。

**任务清单**：
1. **依赖兼容快速 Spike（第 1 小时）**：
   - 在 `VoiceInputMLX` Target 中拉取 `ml-explore/mlx-swift-lm` 与 `mlx-audio-swift`（或 `qwen3-asr-swift`），验证在 Xcode 27.3 / Swift 6.4.4 下的编译与 Metal 着色器打包无坑。
2. **MLX 中文 ASR 与本地润色封装（`VoiceInputMLX/`）**：
   - 实现 `MLXChineseASREngine`（封装 `Qwen3-ASR 0.6B / 1.7B` 4-bit，支持从 16kHz PCM RingBuffer/WAV 直接推理）。
   - 实现 `MLXLLMPolisher`（封装 `Qwen3 0.6B / 1.7B` 4-bit，加载外置 `polish-modes.json` 三档 Prompt，严格约束输出长度与禁止扩写原意，并针对单句短语音调优温度/最大 Token，目标单句润色 < 0.8s）。
   - 可选接入 `AppleFoundationModelPolisher`（运行时检测 `SystemLanguageModel.default.availability`，仅在当前设备真正可用时提供零下载选项，国行不可用时静默跳过）。
3. **模型下载与无缝热切换（`ModelRegistry`）**：
   - 按本机 RAM 自动匹配推荐包（8 GB 轻量档 / 16 GB+ 高精度档），支持断点续传、Wi-Fi 后台下载、SHA-256 校验、暂停/删除释放空间。
   - 下载完成后在空闲态原子切换默认引擎，录音进行中绝不打断。
4. **内存预算与防抢占护栏（`MemoryBudgetGuard`）**：
   - 实现 **ASR → 释放中间缓冲 → LLM 润色** 顺序执行编排，禁止峰值并行叠加。
   - 实现 5 分钟空闲自动卸载模型（设置页可调 3 分钟 / 5 分钟 / 常驻 + 手动立即释放按钮）。
   - 监听 `DispatchSource.makeMemoryPressureSource`：收到 `warning/critical` 时立刻卸载非活跃模型，并将当次润色无感降级为 `RuleBasedPolisher`，确保零崩溃、零丢音。

**阶段验收门禁**：
- 首启原生可用 → 后台下载完成 → 自动切 MLX 高精度模式全链路打通；
- 闲置卸载后实测常驻内存回落至 **≤ 100 MB**；
- 人工触发内存压力信号后，当前录音不丢帧、自动降级规则清洗并正常上屏。

---

### Phase 4B：本地 MCP Server 与 Claude Code / Codex 联调（预计 1 天）

**目标**：基于已跑通的 `VoiceInputCore` 与本地 MLX 引擎，交付零端口暴露、默认关闭、强制可见防偷录的本地 MCP 能力，供 Claude Code、Codex、Cursor 等本机工具直接调用。

**任务清单**：
1. **MCP 协议与路由层（`VoiceInputMCP/`）**：
   - 实现标准 MCP JSON-RPC 2.0 生命周期（`initialize`、`tools/list`、`tools/call`、`resources/list`、`resources/read`）。
   - 实现 7 个标准工具（`voice_dictate`、`transcribe_audio_file`、`polish_text`、`list_recent_dictations`、`manage_dictionary`、`get_status`、`export_diagnostics`）与 4 个只读资源（`voiceinput://status`、`history/latest`、`dictionary`、`diagnostics/recent`）。
2. **单例 UDS 宿主与 `voiceinput-mcp` 桥接二进制**：
   - 在 `VoiceInput.app` 内实现 `LocalMCPHost`：仅当用户在设置中开启 MCP 时创建 `~/Library/Application Support/VoiceInput/run/voiceinput.sock`（`chmod 0600`），共享 `MemoryBudgetGuard` 与麦克风仲裁，严格校验三项细粒度权限开关。
   - 构建 `MCPBridge/voiceinput-mcp`（stdio → UDS 转发，随 `VoiceInput.app` 打包），确保 `voice_dictate` 调用时**强制点亮灵动岛与托盘三道声波红点**并展示 `prompt_hint`，支持双击 `Esc` 立即取消。
3. **一键配置复制与契约测试**：
   - 接通偏好设置中的「复制 Claude Code 命令 / 复制 MCP JSON 配置」按钮（自动填充当前 App Bundle 内 `voiceinput-mcp` 绝对路径）。
   - 编写自动化 JSON-RPC 契约测试（验证权限关闭时拒绝访问、工具 Schema 校验、`export_diagnostics` 脱敏保证）及在本机使用 Claude Code / Codex CLI 实测联调。

**阶段验收门禁**：
- 自动化 MCP 协议测试全绿（含未授权拒绝、强制非静默录音状态回调、脱敏断言）；
- `lsof` / 网络检查确认零 TCP 监听端口，UDS 文件权限严格为 `0600`；
- 本机 Claude Code / Codex 成功通过 `stdio` 调用 `get_status`、`manage_dictionary`、`polish_text` 与 `voice_dictate`。

---

### Phase 5：自动化 Benchmark 门禁、全量验收与 Framework 下沉审计（预计 1.5 天）

**目标**：用可复现的实测数据验收全部硬性指标，并完成 `VoiceInputCore` 下沉为独立 Framework / 未来 Rust FFI 调用的边界体检。

**任务清单**：
1. **构建 30 条真实测试样本集（`Benchmarks/Fixtures/`）**：
   - 覆盖纯中文日常口语（10 条，含自我改口与口头禅）、中英混说（8 条）、嘈杂环境 SNR 5–10 dB（咖啡馆/风扇/键盘敲击，7 条）、纯背景噪音空白样本（5 条）。
2. **编写并执行 `Benchmarks/run-benchmarks.sh`**：
   - **内存与音频丢帧 Benchmark**：记录待机 RSS、10s/60s 录音峰值内存、卸载回落内存，以及在后台施加模拟内存压力时连续 20 次录音的音频回调丢帧数。
   - **识别与润色质量 Benchmark**：横向输出 `Apple SpeechAnalyzer` vs `MLX Qwen3-ASR`（0.6B vs 1.7B）在干净/含噪子集上的 CER、三档润色语义保真抽检，以及纯噪音误上屏率。
   - **端到端延迟 Benchmark**：记录热态/冷态 10 秒语音松手到上屏的 p50 / p95。
3. **异常与权限总回归**：
   - 执行来电/微信语音中断、蓝牙热插拔、锁屏、只读磁盘兜底、macOS 27.3.1 三态权限 × 5 类应用回归清单，记录测试报告至 `docs/superpowers/reports/`。
4. **二期 Framework / Rust 边界体检**：
   - 审查 `VoiceInputCore` 所有 `public` API，确认零 UI 依赖、全值类型 DTO、无苹果专属存储耦合，输出二期导出 `VoiceInputCore.xcframework` 与 Rust FFI / Windows ONNX 适配的简明接入说明。

**最终 MVP 验收硬指标（全部达标才算收官）**：
| 指标项 | 目标门禁 |
|---|---|
| 待机常驻内存（模型卸载后） | **≤ 100 MB** |
| 高内存压力下 20 次录音音频回调丢帧 | **0 丢帧** |
| 热态 10 秒语音端到端延迟（松手→上屏） | **p50 ≤ 1.5s，p95 ≤ 2.5s** |
| 纯环境噪音误上屏（幻觉率） | **0%** |
| macOS 27.3 未授权应用降级可用率 | **100%（零报错弹窗、自动复制 + ⌘V 提示）** |
| 写盘失败 / 通话中断原始语音丢失率 | **0%（内存兜底或待恢复列表完整保留）** |
| 导出诊断包隐私脱敏审计 | **0 条语音/转写/剪贴板正文泄漏（一键导出可用）** |
| 本地 MCP 安全与联调审计 | **默认关闭、零 TCP 端口、UDS 0600、实时录音 100% 点亮灵动岛** |
| 网络抓包审计（不含用户主动下载模型包） | **0 字节外发（100% 本地隐私承诺）** |

---

## 2. 风险清单与前置缓解策略

| 风险 | 触发场景 | 缓解策略 |
|---|---|---|
| `mlx-audio-swift` / `qwen3-asr-swift` 在 Xcode 27.3 / Swift 6.4.4 下存在编译或 API 变动 | Phase 4 引入依赖时 | Phase 4 第一小时先做独立编译 Spike；若某社区封装不兼容，可无缝切换另一社区包或自建精简 `MLXAudio` 推理调用，完全不影响 Phase 0–3。 |
| macOS 27.3 权限在本地重编译后悄悄失效 | 开发与手工测试期间 | `project.yml` 强制配置固定 Bundle ID 与本地 Apple Development 证书（禁用 ad-hoc 签名），并在设置页提供权限诊断入口。 |
| MLX 模型首轮 Metal 着色器编译造成首次推理卡顿 | 用户刚下完模型第一次开口 | 下载校验完成后在后台静默执行一次极短静音帧 Warm-up 预热（且避开内存压力窗口），把首次编译成本移出用户说话等待时间。 |
| Chrome / Electron 异步读剪贴板导致贴出旧内容 | 跨应用粘贴测试 | `TextInsertionAdapter` 默认 400 ms 延迟恢复原剪贴板，并为特殊应用预留可配置延迟参数。 |

---

## 3. 参考资料与外部调研来源留档

- **macOS 27.3 隐私权限变更**：
  - Apple Developer News (2026-11-16): https://developer.apple.com/news/?id=oqng0zjk
  - Chirpy macOS 27.3 Privacy Changes Guide: https://chirpy.pro/macos-27-3-privacy-changes
- **Apple 原生语音与端侧模型 API**：
  - SpeechAnalyzer / SpeechTranscriber: https://developer.apple.com/documentation/speech/speechanalyzer
  - AssetInventory: https://developer.apple.com/documentation/speech/assetinventory
  - Apple Foundation Models Availability: https://developer.apple.com/documentation/foundationmodels/detecting-available-apple-foundation-models
- **端侧 ASR Benchmark 与开源参考项目**：
  - Dictato 4-Engine Mac Benchmark (2026-04): https://dicta.to/blog/speech-to-text-engine-comparison-mac-2026/
  - Voconly 2026 Local ASR Comparison (Qwen3-ASR / SenseVoice / Whisper / Parakeet): https://www.voconly.com/en/blog/local-ai-asr/local-asr-model-comparison-2026/
  - Audio Note Mac/Windows ASR Benchmark (2026-10): https://audionote.app/en/blog/asr-model-accuracy-comparison-2026/
  - FrigadeHQ/yap (MIT, Apple SpeechAnalyzer native Mac dictation): https://github.com/FrigadeHQ/yap
  - TypeWhisper/typewhisper-mac (plugin pipeline & optional Accessibility fallback): https://github.com/TypeWhisper/typewhisper-mac
  - FluidInference/FluidAudio (Apache 2.0 CoreML ASR & v2 Speaker Diarization): https://github.com/FluidInference/FluidAudio
  - MLX Swift LM: https://github.com/ml-explore/mlx-swift-lm
  - MLX Audio Swift (Qwen3-ASR): https://github.com/Neywa-Labs/mlx-audio-swift
- **竞品交互参考**：
  - 腾讯 Chatterfly 桌面端交互分析 (36氪, 2026-12): https://m.36kr.com/p/4092456360837892
   - 在「27.3 权限与诊断」页同步预留 **「本地 MCP 服务（Claude Code / Codex）」** 设置卡片（默认关闭、三项细粒度权限开关、一键复制标准 `mcpServers` JSON / `claude mcp add` 命令）。
