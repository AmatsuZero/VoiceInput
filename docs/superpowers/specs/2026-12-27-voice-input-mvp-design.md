# 桌面端本地语音输入（VoiceInput）MVP 设计文档

- **日期**：2026-12-27
- **项目规模**：完整项目（Full Project）
- **目标平台**：第一版 macOS（Apple Silicon，macOS 26+，重点适配 macOS 27.3+ 权限体系）；架构预留多平台（Windows / Linux / iOS）扩展与未来 Rust 调用边界
- **参考原型**：`.superpowers/brainstorm/52269-1798337339/content/interaction-v2.html`、`interaction-v3.html`

---

## 1. 产品意图与核心定位（Intent & Why）

打造一款面向**普通日常用户**的系统级桌面语音输入产品。用户在微信、飞书、邮件、文档、浏览器或编程工具等任意输入框中，无需切换或卸载原有输入法，按下全局快捷键即可开口说话；产品在本地将口语识别并整理成自然、适合书面表达的文本，直接插入当前活跃光标处。

与市面上依赖云端 API 的 AI 语音助手（如 Chatterfly、Wispr Flow 等）相比，本产品的第一性差异是**完全本地、隐私不泄露**：用户的原始语音与转写文本 100% 在本机处理，默认零联网上传，开发者无法接触用户数据。

在满足 MVP 高频日常听写的基础上，产品愿景将沿同一套端侧音频管道自然演进：
- **二期能力**：AI 录音笔长音频转录、多发言人标记与区分（Speaker Diarization）、类 Chatterfly 的“选中文本语音改写/翻译”、以及基于用户私有 iCloud（或跨平台自选网盘目录）的可选端到端同步。
- **工程演进**：MVP 采用纯 Swift 分层实现快速跑通，但核心业务与音频/文本处理管道从第一天起严格零 UI 依赖，确保原型跑通后能无缝下沉为独立 `VoiceInputCore.framework`，并进一步支持通过 C-ABI / Rust 桥接复用到 Windows 等多平台。

---

## 2. 目标、非目标与反目标（Goals, Non-Goals, Anti-Goals）

### 2.1 MVP 目标（Goals）
1. **10 秒零等待上手**：首次安装授权麦克风后，立即使用 macOS 原生 `SpeechAnalyzer` 跑通语音输入，不被 1–2 GB 模型下载进度条拦在门外。
2. **渐进式高精度中文与书面化体验**：支持后台或一键下载高精度本地中文识别与润色模型，下载完毕自动无缝切换；提供单快捷键 + 三档轻量润色（「原样转写 / 轻度去口癖 / 书面整理」），支持按应用记住档位。
3. **无打扰的原生桌面交互**：MacBook 刘海屏上以「灵动岛」形态从顶部刘海平滑展开（外接无刘海屏自动退化为顶部居中胶囊），全程不抢占目标输入框焦点；右上角常驻「极简三道声波」托盘图标，语音输入时随真实音量动态律动，点击展开轻量面板。
4. **全面适配 macOS 27.3 权限收紧**：将「系统与应用保护覆盖（System & App Protection Override）」设计为可选权限，引导用户仅勾选常用应用；未授权应用不报错、不中断，自动复制到剪贴板并在灵动岛与托盘轻提示按 `⌘V` 粘贴。
5. **高可靠与资源安全**：建立内存占用与音频丢帧基准测试（Benchmark）门禁；本地模型推理绝不抢占/拖垮实时录音；完整处理来电/微信通话/设备切换/锁屏休眠等异常中断，以及本地写盘失败的兜底保护。

### 2.2 MVP 非目标（Non-Goals — 明确延后至二期）
- AI 录音笔长音频录制与文件批量转录（仅在架构上预留分段与文件输入接口）。
- 多发言人区分（Speaker Diarization，远期计划基于 `FluidAudio` CoreML 接入）。
- 选中已有文本后的语音指令改写、独立语音翻译快捷键（类 Chatterfly 进阶交互）。
- iCloud 私有云同步与多端数据漫游的实现（MVP 仅预留兼容同步的本地数据 Schema 与 `SyncAdapter` 接口）。
- Windows / Linux 客户端实现与 Rust 外壳重写（MVP 仅落实 macOS 实现与 C-ABI 友好边界）。
- Mac App Store 沙盒版上架与正式外部发行（MVP 原型阶段优先通过本地签名构建与自动化/手工测试框架验证核心体验；未来正式对外发布优先采用 Developer ID 签名 + 公证直接分发，以保留完整跨应用自动上屏能力）。
- 方言与重口音深度适配（MVP 聚焦标准普通话与常见中英混说，明确记录该局限，后续通过本地模型迭代与开源方言/口音纠错方案持续提升，见 §4.7）。
- Intel Mac 与 macOS 25 及更早系统支持（系统原生 `SpeechAnalyzer` 端侧模型仅支持 Apple Silicon 上的 macOS 26+）。

### 2.3 反目标（Anti-Goals — 技术跑通也算失败的情况）
- **隐私承诺破功**：任何未经用户明确同意的语音/文本上传行为（包括旧版 `SFSpeechRecognizer` 静默回退到苹果云端服务器），直接视为严重缺陷。
- **抢占焦点或破坏剪贴板**：灵动岛弹出或点击上面按钮时把光标从微信/浏览器抢走，或在 Chromium/Electron 应用里因过早恢复剪贴板导致贴出旧内容。
- **大模型吃爆内存导致录音失败或丢字**：本地模型加载/推理引发内存压力导致麦克风掉帧、静音或应用闪退，且用户刚说的话彻底丢失。
- **通话抢麦或来电误粘贴**：电话/FaceTime/微信语音呼入时死占麦克风，或在用户接起通话时把半截识别结果突然贴到屏幕上的其他窗口。
- **权限恐慌**：首次打开就强制要求全局「系统与应用保护覆盖」或输入监控，未授权就拒绝工作。

---

## 3. 核心架构路线对比与选型（Approaches）

在进入设计前评估了三条路线，最终由产品负责人选定 **方案 A**：

| 路线 | 做法概述 | 核心权衡 | 结论 |
|---|---|---|---|
| **方案 A：纯 Swift 原生分层应用 + 独立 Framework 边界** | 纯 Swift 6 / SwiftUI 写原生壳层，内部严格隔离零 UI 依赖的 `VoiceInputCore`；首启用系统 `SpeechAnalyzer`，升级后主力本地推理采用 **`mlx-swift`（Apple MLX）**，远期可挂接 `FluidAudio`（CoreML）说话人分离；未来 Windows 端在协议层切换 ONNX Runtime 等后端。 | MVP 落地最快、吃满 Apple Silicon 统一内存与 GPU 加速性能最好、对 macOS 27.3 权限适配最顺滑；代价是未来做 Windows 需另写壳层与 ONNX 推理适配（核心状态机、Prompt 与 SQLite 结构复用）。 | **已选定（MVP 主路线）** |
| **方案 B：Swift 原生界面壳 + Rust/C++ 跨平台内核** | 界面与系统桥接用 Swift，状态机、存储及基于 `sherpa-onnx` / `llama.cpp` 的本地推理全部放进 Rust/C++ 内核通过 FFI 调用。 | 性能上开 Metal GPU 与 A 接近（FFI 开销可忽略），未来 Windows 复用率最高；但 MVP 需同时维护原生 `SpeechAnalyzer`（仅 Swift）与 Rust 两套引擎、双构建链与跨语言流式回调，早期验证慢且 ANE 省电调优成本高。 | 延后至二期演进：原型跑通后将 `VoiceInputCore` 下沉为组件 Framework，再按需与 Rust 双向桥接 |
| **方案 C：macOS 系统输入法（`InputMethodKit` IME）** | 以系统输入法形态绕开 macOS 27.3 的「系统与应用保护覆盖」权限，天然可在任意光标上屏且无菜单栏控制指示器。 | 与“不替换现有拼音/英文输入法、随时共存”的核心体验冲突（用户需切输入源，或被迫重做完整打字输入法），且 Windows TSF 输入法框架跨平台成本极高。 | 放弃 |

---

## 4. 系统约束与硬性工程边界（Constraints）

### 4.1 macOS 27.3+ 隐私与权限约束
- **权限拆分现实**：macOS 27.3 将原「辅助功能 / 设备控制与数据访问」拆为「系统与应用保护覆盖（System & App Protection Override）」和专供无障碍软件的「辅助功能」。苹果引导用户只对**特定应用**授权或选择「每次询问（Ask First）」，且跨应用模拟粘贴时系统会在菜单栏显示透明度提示图标。
- **必需 vs 可选权限**：
  - **必需**：麦克风（`NSMicrophoneUsageDescription`）、设备端语音识别（`NSSpeechRecognitionUsageDescription`）。
  - **可选**：系统与应用保护覆盖 / 辅助功能（用于自动模拟 `⌘V` 粘贴及检测目标应用）。**未开启或当前应用未授权时，产品必须完整可用**（降级为写入剪贴板 + 灵动岛/托盘提示 `⌘V`）。
- **规避重权限**：默认全局热键采用常规组合键（`⌥ Space`，通过 Carbon `RegisterEventHotKey` 注册，**不依赖输入监控权限**）。单修饰键（如右 Shift / Fn）仅作为偏好设置里的进阶可选项，勾选时再说明并请求输入监控权限。
- **运行形态与本地开发签名**：MVP 为非沙盒原生应用，优先通过本地构建与测试框架验证（不受 Mac App Store 沙盒对跨应用事件注入的限制）。Ad-hoc 签名每次重新编译会导致 macOS TCC 认为应用身份变化而悄悄失效，开发与本地测试期需使用稳定的 Apple Development 证书签名，并在设置页提供一键「检查/重置权限状态」诊断入口。

### 4.2 100% 本地隐私约束
- 禁止使用会静默回退云端的旧版 `SFSpeechRecognizer`；系统原生引擎**仅允许使用 `SpeechAnalyzer / SpeechTranscriber`**（严格端侧，Apple Silicon 专属）。
- *[设计决策]* 首启使用 `SpeechAnalyzer` 时需通过 `AssetInventory` 检查目标语言的系统端侧语音资产是否已安装：若系统已预装则真正零等待；若缺失，则视为「用户可见的一次性离线模型准备」（与下载本地高清包同理，属于仅有的合法联网例外，零语音上传），在引导第 1 步展示一次性下载进度并在完全离线无资源时给出清晰提示。
- App 运行期除**上述一次性离线语言/模型资源下载**外，不发起任何网络请求，无账号体系、无遥测上报、无第三方统计 SDK。
- 模型下载包必须经过 SHA-256 完整性校验，存放在本地 `~/Library/Application Support/VoiceInput/Models/`。

### 4.3 内存预算、资源防抢占与 Benchmark 门禁
针对本地大模型容易引发的内存抢占与录音失败问题，设定以下硬性约束：
1. **录音采集与 AI 推理物理隔离**：
- 麦克风采集在独立的实时安全音频回调中运行，优先写入**有界内存环形缓冲（Ring Buffer，默认上限 10 分钟 16kHz 单声道 Int16 PCM ≈ 19.2 MB）**，同时在低优先级串行 I/O 队列流式追加到本地临时 WAV 文件。
- *[设计决策]* MVP 定位为日常语音听写（长会议录制留给二期 AI 录音笔），单次持续听写设定 **10 分钟硬性上限**（剩余 30 秒时在灵动岛温和倒计时提醒）。若发生写盘失败且回退到纯内存缓冲，在达到 10 分钟上限时自动安全封存结束录音并立即触发转写与上屏/复制，同时保证「不丢音」「内存有界」「不闪退」。
- **关键规则**：录音开始前绝不阻塞等待重型本地模型冷加载；哪怕模型加载超时、OOM 失败或推理异常，用户的原始语音已在缓冲/临时文件中安全保全，可通过「转写恢复（Dictation Recovery）」一键重试或降级到系统原生引擎重新识别。
2. **分档内存预算与互斥加载策略**：
   - 启动时读取设备物理内存（`ProcessInfo.processInfo.physicalMemory`），并监听系统内存压力事件（`DispatchSource.makeMemoryPressureSource`）：
     - **待机常驻内存目标**：**≤ 100 MB**（空闲超过设定时长，默认 5 分钟，自动卸载本地 ASR/LLM 模型释放内存；收到 `warning`/`critical` 内存压力信号时立刻释放非活跃模型）。
     - **顺序推理防峰值叠加**：在内存紧张或 8 GB/16 GB 机器上，ASR 识别与 LLM 润色严格顺序执行，不并行叠加推理显存/统一内存；收到内存压力告警时，自动将本次润色降级为「零内存规则清洗」，确保结果及时上屏不卡死。
     - **按机档自动推荐模型组合**（*[设计决策 · 建议默认]*）：
       - **8 GB RAM 设备**：默认推荐轻量中文档（`mlx-swift` 量化轻量 ASR 如 `Qwen3-ASR 0.6B 4-bit` + 极轻量 MLX 润色模型 `Qwen3 0.6B–0.8B 4-bit`，或系统原生 + 规则清洗 / 可用时的 Apple `FoundationModels`），峰值增量控制在 **≤ 1.0 GB**。
       - **16 GB 及以上 RAM 设备**：默认推荐高精度中文档（`mlx-swift` 跑 `Qwen3-ASR 0.6B/1.7B` 量化版 + `Qwen3 1.7B 4-bit` 润色模型），峰值增量控制在 **≤ 2.5 GB**。
3. **强制性能与资源 Benchmark 门禁**（验收必跑）：
   - 构建自动化 Benchmark 套件，实测并记录：待机 RSS、单次短句（10 秒）与长句（60 秒）录音期间的峰值内存、高内存压力背景下的**音频缓冲丢帧数（目标为 0 丢帧）**、冷启动与热态端到端延迟（目标热态 10 秒口语松手到上屏 **p50 ≤ 1.5s**）、以及中文/中英混说 30 句样本集的 CER 回归基线。

### 4.4 音频异常中断处理（来电 / 微信通话 / 设备切换 / 休眠）
macOS 桌面端的通话与音频中断不像 iOS 那样全部走单一的 `AVAudioSession` 通知，必须综合监听四类信号：
1. **CallKit 通话监听（`CXCallObserver`）**：捕获 FaceTime、iPhone 连续互通来电及接入 CallKit 的 VoIP 通话呼入/接通。
2. **音频引擎与 CoreAudio 路由监听**：监听 `AVAudioEngineConfigurationChange`、CoreAudio 默认输入设备变更（`kAudioHardwarePropertyDefaultInputDevice`）及设备独占/抢占状态（`kAudioDevicePropertyHogMode` / 音频流静音看门狗：录音运行中连续 >2 秒全零帧或无回调）。覆盖微信语音/视频通话、腾讯会议/Zoom 抢麦、AirPods 从 A2DP 切到 HFP 等典型场景。
3. **系统电源与会话监听**：监听 `NSWorkspace.willSleepNotification`、`screensDidSleepNotification`、`sessionDidResignActiveNotification`（合盖、锁屏、切换系统用户）。
4. **中断处置策略（绝对不丢音、不抢麦、不误贴）**：
- **来电 / 通话呼入 / 锁屏休眠**：**第一时间停止音频引擎并释放麦克风句柄**，确保通话正常收音；若已录得有效语音（≥ 1.0 秒），静默落盘至「待恢复录音」，在灵动岛短暂轻提示「通话中断，已保存刚才的录音」，**严禁在通话期间自动粘贴文本**；通话结束后用户可从托盘面板一键「继续转写并复制」。
- *[设计决策 · 系统边界说明]* 上述自动中断保障在 macOS 上可稳定覆盖：① 所有接入 CallKit 的通话（FaceTime、iPhone 连续互通来电、支持 CallKit 的 VoIP）；② 触发音频路由变更、蓝牙 HFP 切换、设备独占或音频流静音（>2 秒全零帧）的第三方通话/会议（微信、腾讯会议、Zoom、Teams 等常见场景）；③ 锁屏与休眠。对于极少数在内置麦上静默共享麦克风、既不走 CallKit 又不触发路由变化的第三方通话，系统层无侵入式检测手段（反隐私扫描进程也不合适），此时通过**插入前焦点/状态二次校验**与双击 `Esc` 快速取消兜底。
- **普通外设热插拔（如拔掉耳机切回内置麦，且非通话）**：尝试 500 ms 内无感重建音频输入节点续录；若重建失败，按上述规则安全保存已录片段并轻提示。

### 4.5 写盘失败兜底与二期私有 iCloud 同步预留
1. **本地写入失败兜底（绝不阻断核心上屏链路）**：
   - **音频临时文件写入失败**（如磁盘空间不足、目录只读）：立即自动降级为纯内存环形缓冲模式完成本次识别与润色，在托盘面板顶部展示非阻塞提示（「磁盘空间不足，已改用内存暂存，录音未落盘」）。
   - **历史记录 / 文本写入失败**（SQLite 锁表、损坏或磁盘满）：**文本插入输入框 / 复制到剪贴板始终拥有最高优先级**，历史入库异步执行且采用 SQLite WAL 模式 + 原子写；若主库写失败，降级追加到本地轻量 JSONL 应急日志，下次启动自动回补；均失败时仅做轻提示，不影响用户已上屏的内容。
2. **二期用户私有 iCloud 同步预留（MVP 不实现联网同步）**：
   - iCloud 私有容器（CloudKit Private Database）属于用户个人加密空间，开发者无法访问，与产品隐私定位一致。
   - **MVP 数据模型预埋**：所有持久化记录（转写历史、个人词典、按应用润色档位）从第一版起统一包含 `id (UUID)`、`createdAt`、`updatedAt`、`deletedAt (软删除墓碑)`、`deviceId`、`syncState` 字段。
   - **文本与大音频分离**：元数据与转写文本和原始音频文件分表/分路径存放；未来开启 iCloud 同步时，默认仅同步轻量文本/词典/偏好，长音频文件（如二期 AI 录音笔）做成用户显式勾选的独立选项，避免耗尽用户 5 GB 免费空间。
- **同步接口抽象**：在核心层定义 `SyncAdapter` 协议，MVP 注入 `NoopSyncAdapter`（保证 100% 离线）；二期在 macOS/iOS 接入 `ICloudPrivateSyncAdapter`，未来 Windows 端接入用户自选目录同步（如 OneDrive/Syncthing），默认关闭、由用户主动开启。

### 4.6 环境噪音抑制与防噪音幻觉（Audio Preprocessing & VAD）
针对咖啡馆、开放办公室、风扇/空调底噪及键盘敲击等嘈杂环境，在 `VoiceInputCore` 音频管道内建轻量端侧预处理层，并刻意避开 macOS 原生语音处理接口的常见坑点：
1. **不盲目强制启用 macOS VPIO（`setVoiceProcessingEnabled`）**：系统 VPIO 在 macOS 上存在压低其他应用音乐音量（ducking）、触发蓝牙耳机从 A2DP 降级到低音质 HFP 通话模式、以及部分空间音频机型静默异常的问题；同时系统菜单栏的「语音突显（`AVCaptureDevice.MicrophoneMode.voiceIsolation`）」为只读状态，App 无法代码强制开启。
2. **自适应轻量端侧降噪（`RNNoise` 级别，约 100 KB / CPU < 1%）**：
   - 将极轻量的纯 C 端侧降噪模块（如 Mozilla `RNNoise`，BSD 协议，不占统一内存/GPU，与 MLX 零资源竞争，且未来可直接复用到 Rust/Windows）内置在 `AudioPreprocessor` 中。
   - **防过度降噪损伤人声**：现代端侧 ASR 对轻微环境音已有鲁棒性，在安静房间强降噪反而可能削弱辅音与英文尾音。因此默认采用**「自动自适应」**：实时监测环境底噪电平，安静环境直通原声，检测到明显背景噪音时自动介入降噪；若检测到用户已在系统菜单栏开启了 macOS「语音突显」，自动旁路软件降噪以避免双重失真。
3. **VAD 有效人声检测与纯噪音防幻觉**：
   - 结合语音活性检测（VAD）过滤长段纯背景噪音；若整段录音有效人声过短（< 0.3 秒）或全为环境噪声，直接拦截不上屏并在灵动岛温和提示「未检测到清晰人声，请靠近麦克风重试」，避免端侧 ASR 对纯噪音输出幻觉文字误贴进输入框。
- 保留原始音频在内存/临时缓冲中：若用户觉得降噪后漏词，可在设置页一键切换为「关闭降噪（安静环境原声）」或「强降噪（嘈杂环境）」。

### 4.7 已知局限记录：方言与重口音（延后至模型迭代期）
- **MVP 边界**：第一版原型以标准普通话及常见中英混说为主要验收基线，不对重度地方方言或强个人口音做完整准确率承诺。
- **架构预留与二期演进路径**：
  1. **本地多方言模型热替换**：借助可插拔的 `ModelRegistry` 与 `ASREngine` 协议，后续可直接升级/下载覆盖更广方言的本地权重（如 `Qwen3-ASR` 本身已覆盖 22 种中文方言，后续亦可接入开源方言微调模型或社区最新端侧多方言 ASR）。
  2. **上下文同音词纠偏 + 个人口音纠错学习**：在 `PostProcessingPipeline` 中预留本地纠错规则与个人词典接口；二期可参考开源方案（如 `TypeWhisper` 的本地保守纠错学习），在用户高频修正特定口音同音错字（如“方言”误识为“谎言”）后沉淀为纯本地映射表，配合端侧润色模型做上下文纠偏，越用越适配个人发音习惯。
  3. **Benchmark 扩展**：二期验收测试集补入方言与带口音普通话子集，用于衡量模型升级的真实收益。

### 4.8 本地脱敏日志与一键导出诊断包（Privacy-Safe Diagnostics）
面向普通用户（非开发者）的日常排障，不能要求用户手动打开系统隐藏目录找日志；同时必须守住「100% 本地隐私」底线：
1. **默认严格脱敏（零业务内容落日志）**：日志默认**严禁记录**用户的原始语音、转写正文、润色结果、剪贴板原内容与个人词典词条；仅记录结构化运行元数据（时间戳、`sessionId`、状态机流转、音频采样/底噪 dB/VAD 有效时长、引擎与模型 ID、耗时、内存 RSS 与压力等级、目标应用 Bundle ID、macOS 27.3 权限状态、错误码与中断原因）。仅在开发调试需要时提供显式「本次会话临时记录文本」开关，默认关闭且退出 App 自动复位。
2. **双通道 + 写盘容错**：
   - 核心层 `VoiceInputCore` 统一输出结构化事件，本地滚动落盘为 `~/Library/Logs/VoiceInput/voiceinput-YYYY-MM-DD.jsonl`（单文件 ≤ 5 MB、自动保留最近 7 天）；若磁盘满或目录只读，静默降级至内存环形日志缓冲，绝不阻塞录音或上屏。
   - macOS 壳层同步桥接系统统一日志 `OSLog`（子系统 `com.voiceinput.app`，按 `audio / state / asr / polish / memory / hotkey / insert / interruption / storage` 分模块）。
3. **零门槛一键导出诊断包**：用户无需手动找目录，在 **托盘轻量面板** 与 **偏好设置「27.3 权限与诊断」页** 均可一键点击「导出诊断包（已脱敏）」，通过系统保存面板（默认桌面）生成 `VoiceInput-Diagnostics-YYYYMMDD-HHMM.zip` 并在 Finder 中自动定位高亮；包内自动归集最近 48 小时脱敏滚动日志、当前设备与权限环境快照（`diagnostics-summary.json`）以及最近 3 份系统崩溃报告（`~/Library/Logs/DiagnosticReports/VoiceInput-*.ips`，如有），方便用户直接发给开发者或支持人员排查。

---

## 5. 产品交互与视觉规范（UX & Interaction）

以已确认的 `interaction-v2.html` 为准，核心交互如下：

### 5.1 全局快捷键与触发方式
- **默认热键**：`⌥ Space`（Option + 空格，免输入监控权限，支持偏好设置自定义；单修饰键作为可选进阶）。
- **首启冲突自检**：首次启动注册默认热键前，通过 macOS `CopySymbolicHotKeys` 检查系统级快捷键占用并校验 `RegisterEventHotKey` 返回值；若 `⌥ Space` 已被系统占用，按预设顺序自动避让（`⌥ Space` → `⌘⇧D` → `⌃⌥Space`）并在首次引导中明确告知用户当前生效热键。
- **混合单热键交互**：
  - **长按说话（Push-to-Talk）**：按住超过 350 ms 开始说话，松开即结束录音并进入整理上屏。
  - **短按切换（Toggle）**：轻按一下（< 350 ms）进入持续录音（适合长段表达），再次按下热键结束。
  - **取消**：录音或润色过程中双击 `Esc` 立即放弃本次输入（*[设计决策 · 建议默认：双击 Esc 防止在终端/编辑器误触，设置页可改为单击 Esc]*）。

### 5.2 顶部灵动岛悬浮窗（Dynamic Island）
- **形态适配**：
  - **MacBook 带刘海屏**（`safeAreaInsets.top > 0`）：使用无边框非抢焦 `NSPanel`（`.nonactivatingPanel`、`level = .statusBar + 3`、`collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]`），待机时完全隐藏与物理刘海融合，唤醒时从刘海向左右和下方平滑伸展。
  - **外接无刘海显示器 / Mac mini / iMac**（及未来 Windows 端）：在当前活跃光标所在的屏幕顶部居中、菜单栏下方 6 px 处平滑下拉展开为圆角胶囊。
- **核心 6 态流转**：
  1. **待机（Idle）**：完全隐藏，零视觉存在感。
  2. **聆听中（Listening）**：左侧显示实时音波 + 递增计时器（消除长语音录音焦虑），右侧提供可点击的「档位胶囊」（循环切换 `轻度去口癖 / 书面整理 / 原样转写`，点击不抢焦点）；原生引擎模式下展开 1–2 行实时流式转写预览，离线高精度模型模式下显示音频活跃提示与状态说明。
  3. **本地润色中（Polishing）**：显示呼吸脉冲点与「本地润色中（档位）」，展示原句供预期管理（热态目标 < 1s）。
  4. **已插入（Inserted）**：文字自动落入活跃输入框，灵动岛缩为紧凑确认条保持 4 秒自动收起，提供一键「还原原文」与「撤回」按钮（基于本地状态替换，绝不污染剪贴板）。
  5. **macOS 27.3 未授权降级（Fallback）**：灵动岛切换为琥珀色提示条「已整理并复制到剪贴板，按 ⌘V 粘贴」，右侧附「为此应用开启自动粘贴」快捷引导按钮，同时预览前 1 行结果。
  6. **首启原生 + 后台下载（Progressive Upgrade）**：聆听态右上角安静展示「高清中文包 XX%」，不中断输入；下载校验完毕后在空闲时热切换并给出一次性轻提示。

### 5.3 菜单栏常驻托盘图标与轻量面板
- **图标风格**：**A. 极简三道声波**（自动适配浅色/深色菜单栏模板色，18×18pt 清晰锐利）。
- **5 态动态动画**（~15fps 低功耗渲染，纯值类型状态驱动）：
  - **待机**：静态单色三道圆角竖条。
  - **聆听中**：三道声波随真实麦克风电平实时起伏跳动（带录音强调色）。
  - **润色中**：平滑过渡为三点顺序呼吸脉冲。
  - **结果闪现**：插入成功短闪 `✓`、27.3 降级短闪 `⌘V`，2 秒后自动复原。
  - **后台下载模型**：图标右下角附加极简蓝点提示。
- **点击交互**：左键点击托盘图标弹出轻量面板（`NSPopover`），集中呈现：
  - 「100% 本地 · 零联网」隐私状态徽章；
  - 当前活跃应用的润色档位三段切换 + 「为当前应用记住此档位」开关；
  - 本地引擎状态与模型升级进度（含内存占用/释放按钮）；
  - 当前活跃的输入麦克风显示与一键快速切换（如「MacBook 内置 / 跟随系统默认 / AirPods Pro / 外接 USB 麦」）；
  - 最近转写历史列表（含中断待恢复录音置顶卡片，支持一键复制、查看/复制原文、删除）；
  - 底部操作栏：热键展示、「导出诊断日志」快捷入口与「偏好设置…」入口。

### 5.4 首次启动 3 步零恐慌引导
1. **第 1 步（必需）**：申明「100% 本机处理，零上传」，引导授予麦克风与设备端语音识别权限，立即可用系统原生 `SpeechAnalyzer`。
2. **第 2 步（可选 · 27.3 适配）**：图文说明 macOS 27.3「隐私与安全性 → 系统与应用保护覆盖」，明确鼓励**只勾选微信/飞书/邮件等常用应用**，并提供显眼的「先跳过，用 ⌘V 粘贴」按钮。
3. **第 3 步（当场试说 + 静默升级）**：内置试说框让用户当场按 `⌥ Space` 见证口语变书面语；默认勾选「Wi‑Fi 下后台下载本地高精度中文与润色包」（按本机内存自动匹配档位），用户可取消或暂停。

### 5.5 偏好设置与自定义热键（冲突检测与兜底）
点击菜单栏托盘面板底部的「偏好设置…」打开原生独立设置窗口，分为五个精简标签页：**快捷键与触发 / 音频与麦克风 / 润色与词典 / 本地模型与内存 / 27.3 权限与诊断**。

在「快捷键与触发」页中，支持用户自由修改全局听写热键，并按四层机制处理热键冲突（兼顾普通用户防误设与 macOS 系统 API 边界）：
1. **危险键与系统保留键拦截**：录制新热键时，拦截纯字母/数字单键以及系统基础编辑键（`⌘C/V/X/Z/A/Q/W/Tab`），防止普通用户误改后打不了字；同时读取 macOS `CopySymbolicHotKeys` 实时识别系统已占用的热键（如 Spotlight 的 `⌘Space`、切换输入法的 `⌃Space`、截屏 `⌘⇧3/4/5` 等），当场标红提示具体冲突的系统功能并阻止保存。
2. **一键推荐备选与恢复默认**：提供常用安全预设标签（`⌥ Space`、`⌘⇧D`、`⌃⌥Space`、`右 Option 单键（进阶）`）及「恢复默认」按钮，用户无需自己凭空凑组合键。
3. **注册校验 +「试按一次验证」揪出第三方应用抢占**：macOS 不向应用开放查询其他第三方软件（如 Raycast、Alfred、微信截图）已注册热键的接口。因此保存时先检查 `RegisterEventHotKey` 是否返回占用错误；注册成功后在设置框内提供轻量**「请按一次新热键验证」**提示——若用户按下后被其他软件抢走导致本应用未收到回调，立刻提示「可能已被 Spotlight / Raycast / 微信等应用占用，建议点选下方推荐组合键」。
4. **进阶单修饰键权限与自动回退**：用户选择单修饰键（如右 Option / 右 Shift / Fn）时，内联说明需要开启 macOS「输入监控（Input Monitoring）」权限并引导授权；若权限未授予或日后被系统重置，自动无感回退到上一次可用的组合键，并在托盘面板顶部温和提示，保证用户永远不会“按不出来”。
5. **其他触发设置**：支持切换触发方式（混合模式 / 仅长按说话 / 仅短按切换）、取消手势（双击 `Esc` / 单击 `Esc` / 关闭），以及可选开机自启（默认关闭）。
6. **音频与麦克风设置（独立标签页）**：
   - **输入设备自由指定（基于 CoreAudio `DeviceUID` 持久化绑定）**：支持选择「跟随 macOS 系统默认」「MacBook 内置麦克风」「AirPods 等蓝牙耳机」或任意外接 USB/声卡麦克风，并在界面显式提示：**若平时戴 AirPods 听音乐，固定选择「MacBook 内置麦克风」可避免录音时触发蓝牙 HFP 导致音乐音质降级**。
   - **设备断连自动回退与重连恢复**：当用户指定的蓝牙耳机或外接 USB 麦离线/拔出时，自动无感回退至内置麦克风（并在灵动岛/托盘轻提示），不会因找不到指定设备而录音失败；设备重新连接后自动恢复首选设备。
   - **实时收音电平测试条 + 降噪配置**：提供一键「测试收音」实时电平条与底噪 dB 展示，支持切换环境降噪模式（`自动（推荐） / 强降噪（嘈杂环境） / 关闭（原声直通）`），并只读展示当前是否已开启系统「语音突显」。
7. **日常日志与一键问题反馈（位于「权限与诊断」页）**：明确标注「默认已自动脱敏，不含任何语音或文字内容」，提供显眼的 **「一键导出诊断包 (.zip)」** 主按钮（导出后自动在 Finder 定位文件）与包含清单说明，免去普通用户手动翻目录找日志的操作成本。
8. **本地 MCP 服务开关与配置（供 Claude Code / Codex / Cursor 等调用）**：默认关闭，开启后提供分项权限开关（允许语音听写 / 允许读取历史 / 允许读写词典与诊断日志）与一键复制 `mcpServers` JSON 或 `claude mcp add` 命令按钮。

---

## 6. 技术架构与组件边界（预留独立 Framework 与 Rust 桥接）

为实现「MVP 纯 Swift 快速跑通 → 下沉为独立 `VoiceInputCore.framework` → 未来供 Rust/多平台调用」的演进目标，工程从第一天严格划分为三层，**严禁跨层反向依赖**：

```
┌────────────────────────────────────────────────────────────────────┐
│  Layer 1: macOS App Shell (SwiftUI + AppKit)                       │
│  DynamicIslandPanel · AnimatedTrayController · OnboardingViews     │
│  HotkeyAdapter · TextInsertionAdapter · InterruptionMonitor        │
│  PermissionInspector (macOS 27.3) · DiagnosticsExporter (OSLog/ZIP)│
│  LocalMCPHost (0600 UDS IPC) ◀─── voiceinput-mcp (stdio CLI)       │
└───────────────────────────────┬────────────────────────────────────┘
                                │  纯值类型 Command / Event 流
                                │  (零 AppKit/SwiftUI 类型泄漏)
┌───────────────────────────────▼────────────────────────────────────┐
│  Layer 2: VoiceInputCore.framework (Pure Swift Package / Framework)│
│  SessionCoordinator (纯状态机)                                      │
│  AudioCapturePipeline (RingBuffer + 自适应降噪/VAD + 写失败兜底)     │
│  PostProcessingPipeline (规则清洗 + 个人词典 + 三档润色编排)         │
│  MemoryBudgetGuard (RAM 分档 + 内存压力监听 + 空闲自动卸载)          │
│  ModelRegistry (下载 + SHA-256 校验 + 热切换)                       │
│  HistoryStore (SQLite WAL + JSONL 降级 + iCloud 就绪 Schema)       │
│  DiagnosticsLogger (默认脱敏滚动 JSONL + 写失败内存环形兜底)        │
│  SyncAdapter Protocol (MVP: NoopSyncAdapter)                       │
│  [Future C-ABI Export Facade: @_cdecl / UniFFI-ready structs]      │
└───────────────────────────────┬────────────────────────────────────┘
                                │  标准化引擎协议
                                │  (ASREngine / TextPolisher / Future: DiarizationEngine)
┌───────────────────────────────▼────────────────────────────────────┐
│  Layer 3: Pluggable Local Inference Backends (100% On-Device)      │
│  ASR: AppleSpeechAnalyzerEngine (0 MB)                             │
│       MLXChineseASREngine (mlx-swift · Qwen3-ASR 0.6B/1.7B)        │
│  Polisher: RuleBasedPolisher (0 ms 兜底)                           │
│            AppleFoundationModelPolisher (可用时零下载增强)          │
│            MLXLLMPolisher (mlx-swift · Qwen3 0.6B–1.7B 4-bit)      │
│  Future v2: FluidAudioDiarizer (CoreML Speaker Diarization)        │
│  Future Win: ONNXASREngine / ONNXPolisher (同协议替换，零改核心)    │
└────────────────────────────────────────────────────────────────────┘
```

### 6.1 面向未来 Framework / Rust 桥接的边界纪律
1. **零 UI 框架污染**：`VoiceInputCore` 仅依赖 `Foundation`、`AVFoundation`（音频采集抽象可进一步剥离为 `AudioInputSource` 协议）及标准 SQLite，**绝对禁止 `import AppKit` / `import SwiftUI` / `import Carbon`**。
2. **纯值类型与单向数据流**：
   - 输入指令（`CoreCommand`）：`startDictation(context)`、`stopDictation`、`cancelDictation`、`setPolishMode(mode, appBundleId)`、`retryRecovery(recordId)`、`handleInterruption(reason)`。
   - 输出状态（`CoreStateSnapshot` / `CoreEvent`）：`idle`、`listening(elapsedMs, audioLevel, partialText)`、`polishing(rawText, mode)`、`readyToInsert(finalText, rawText, mode)`、`interruptedSaved(recordId, reason)`、`error(code, recoverable)`。
   - 所有跨边界 DTO 均为可 `Codable` / 平坦结构体（基础标量 + UTF-8 字符串 + 枚举整数码），方便二期直接包一层 C-ABI（`@_cdecl` + JSON/FlatBuffers 或 UniFFI）供 Rust 双向调用。
3. **跨平台通用存储与模型格式**：
   - 历史记录与配置全部落地为标准 **SQLite 3**（而非苹果专属 SwiftData/CoreData），确保未来 Windows/Rust 内核可直接读写同一套数据库结构。
   - 润色 Prompt 模板、规则清洗词表、模型清单（`models-manifest.json`）均以纯文本/JSON 资源外置，不硬编码在 Swift 代码中。

### 6.2 关键系统适配细节（macOS 27.3 & 跨应用文本插入）
- **目标应用绑定与安全插入（参考 `FrigadeHQ/yap` 与 `TypeWhisper`）**：
  1. **起始绑定**：按下全局热键开始录音时，记录当前活跃目标应用的 `bundleIdentifier` 与 `pid`（`targetApp`）。
  2. **插入前焦点与中断二次校验**：润色完成准备上屏前，核对当前活跃应用是否仍为 `targetApp` 且未发生通话/锁屏中断。**若用户中途已切换到其他应用或窗口，绝不盲目粘贴**，直接走下述剪贴板降级提示。
  3. **剪贴板快照与延迟恢复**：确认仍停留在原应用且具备插入权限时，先快照 `NSPasteboard.general` 的全部数据类型（文本、图片、富文本等），写入润色文本并模拟 `⌘V`，**延迟 350–500 ms** 后恢复原剪贴板内容（适配 Chrome/Electron/VS Code 等异步读取剪贴板的应用）。
  4. **macOS 27.3 未授权或切窗降级**：若未授权、发送事件被拦截、处于「Ask First」被拒绝，或焦点已离开原应用，则保留润色文本在剪贴板中不覆盖恢复，并在灵动岛弹出琥珀色「已复制，按 `⌘V` 粘贴」轻提示。
- **安全「还原原文 / 撤回」边界**：
  - 仅在确认焦点仍停留在 `targetApp`、处于 4 秒确认窗口内、且未检测到用户后续切窗或额外编辑动作时，才允许触发基于 `⌘Z` 的一键「撤回」与「还原原文」（`⌘Z` 后重新插入未润色原文）。
  - 一旦焦点已离开原应用、或本次为剪贴板降级模式、或无法保证 `⌘Z` 作用域安全，自动隐藏「撤回」按钮，仅保留安全的「复制原文」操作，绝不误删用户自己的后续编辑。
- **防首字吞音（Pre-roll Buffering）**：
  - 收到热键信号即刻启动 `AVAudioEngine` 采集并将初始音频帧缓存在 Ring Buffer，待 `SpeechAnalyzer` 或本地 ASR 管道准备就绪后一次性冲刷（flush），确保用户按下热键立刻开口的第一个字不被切掉。

### 6.3 本地 MCP 服务接口设计（供 Claude Code / Codex / Cursor 等本地 Agent 调用）

为让本机 AI 编程与桌面助手（如 Claude Code、Codex、Cursor 等）原生复用 `VoiceInput` 的本地听写、润色、词典与转写历史能力，同时避免重复加载大模型导致内存翻倍或静默偷录，采用 **「轻量 `stdio` 桥接 CLI + 本地私有 Unix Domain Socket」** 架构：

1. **进程与通信拓扑（零网络端口暴露、共享单例内存预算）**：
   - App 包内附带无 UI 可执行文件 `VoiceInput.app/Contents/MacOS/voiceinput-mcp`，以标准 MCP **JSON-RPC 2.0 over `stdio`** 被 Claude Code / Codex 直接拉起。
   - `voiceinput-mcp` 通过仅限当前用户可读写的本地 Unix Domain Socket（`~/Library/Application Support/VoiceInput/run/voiceinput.sock`，权限 `0600`）与正在运行的 `VoiceInput.app` 通信，**共享同一份 `MemoryBudgetGuard`、已加载的 MLX 模型与麦克风仲裁**，杜绝双进程内存翻倍和抢麦；不监听任何 TCP/HTTP 端口，彻底杜绝局域网暴露面。
   - 当 `VoiceInput.app` 未启动且调用只读/文件类能力（如读历史或转录本地音频）时，可返回清晰提示引导启动或按设置允许直接调用 `VoiceInputCore` 无头执行。
2. **隐私与防偷录安全护栏**：
   - **默认关闭（显式 Opt-in）**：普通用户安装后 MCP 服务默认关闭；在偏好设置中手动开启后才创建 UDS 监听，并提供三项细粒度权限开关：`允许触发实时听写`、`允许读取最近转写历史`、`允许管理词典与读取脱敏诊断`。
   - **禁止静默偷录**：任何通过 MCP 发起的实时录音（`voice_dictate`）**强制唤起顶部灵动岛和托盘三道声波动态红点**，并在灵动岛显示调用方提示文案（`prompt_hint`），用户随时可双击 `Esc` 立即终止。
   - **审计可追溯**：所有 MCP 工具调用均记录至 `DiagnosticsLogger`（仅记录工具名、耗时与结果码，默认脱敏业务正文）。
3. **标准 MCP Tools（7 个核心工具）**：

| 工具名 | 用途与典型场景 | 关键入参 | 关键出参 |
|---|---|---|---|
| `voice_dictate` | 唤起灵动岛进行一次实时语音听写，供 Agent 采集用户口述需求或 Code Review 意见 | `polish_mode?`, `max_duration_sec?` (默认 60 / 上限 600), `prompt_hint?`, `auto_stop_silence_sec?` | `session_id`, `final_text`, `raw_text`, `polish_mode`, `duration_ms`, `engine`, `cancelled`, `interrupted_reason?` |
| `transcribe_audio_file` | 本地离线转写指定路径音频文件并可选润色（为二期 AI 录音笔复用同一契约） | `file_path`, `polish_mode?`, `language?` (`auto`/`zh`/`en`), `denoise?` (`auto`/`strong`/`off`) | `final_text`, `raw_text`, `duration_ms`, `vad_speech_ms`, `engine`, `model_id` |
| `polish_text` | 复用本地已加载 MLX 润色模型/规则引擎将口语文本整理为书面语 | `text`, `polish_mode` (`light_cleanup`/`written`), `domain_terms?` | `polished_text`, `polisher`, `duration_ms` |
| `list_recent_dictations` | 读取用户最近听写记录（如“把我刚说的话整理成 Issue”） | `limit?` (默认 10 / 上限 50), `app_bundle_id?`, `since_iso?`, `query?` | `items: [{ id, created_at, app_bundle_id, polish_mode, final_text, raw_text, duration_ms }]` |
| `manage_dictionary` | 读写本地个人专有词典（让 Coding Agent 自动同步当前仓库的项目名/类名/人名，显著提升术语识别率） | `action` (`list`/`upsert`/`delete`), `terms?: [{ term, aliases? }]` | `count`, `terms` |
| `get_status` | 查询应用运行状态、当前加载引擎、内存 RSS/压力、27.3 权限与待恢复录音数 | `{}` | `app_running`, `state`, `active_asr_engine`, `active_polisher`, `memory_rss_mb`, `memory_pressure`, `permissions`, `hotkey`, `pending_recoveries_count` |
| `export_diagnostics` | 获取脱敏环境快照与最近日志，或触发导出诊断 `.zip`（便于 Agent 辅助排障） | `export_zip?`, `tail_lines?` (默认 100) | `summary`, `recent_redacted_logs`, `zip_path?` |

4. **标准 MCP Resources（4 个只读上下文资源）**：
   - `voiceinput://status`：当前引擎、内存占用与权限状态 JSON；
   - `voiceinput://history/latest`：最近一条转写记录（受「允许读取历史」开关保护）；
   - `voiceinput://dictionary`：本地个人专有词典 JSON；
   - `voiceinput://diagnostics/recent`：最近 100 条已脱敏结构化日志。

---

## 7. 验证与验收基准（Verification & Benchmarks）

MVP 完成前必须通过以下五项硬性验证：

1. **内存与音频丢帧 Benchmark（必需门禁）**：
   - 测量指标：待机 RSS（目标 ≤ 100 MB）、模型卸载后内存回落情况、10 秒/60 秒录音峰值内存、以及在后台施加模拟内存压力时连续 20 次录音的**音频回调丢帧数（目标 = 0）**。
   - 验证在主动触发内存警告后，系统能自动降级到规则清洗且不丢音、不崩溃。
2. **中英文识别与书面化质量回归**：
   - 准备至少 30 条贴近普通用户日常的真实录音样本（含纯中文口语、中英混说、自我改口如“三点哦不对改四点”、常见口头禅），并专门包含 **嘈杂环境子集**（咖啡馆人声底噪、风扇/空调声、键盘敲击声，SNR 约 5–10 dB）及 **纯噪音空白样本**，分别测试「原生引擎」与「本地高精度引擎 + 三档润色」的 CER、去口癖准确度、语义保真度，以及**纯噪音误上屏率（目标 = 0%）**。
3. **端到端延迟测试**：
   - 测量从松开/再按热键到文字出现在输入框的 p50 / p95 延迟（热态 10 秒语音目标 p50 ≤ 1.5s，p95 ≤ 2.5s）。
4. **异常中断与写盘故障测试**：
   - 模拟录音中 FaceTime/微信语音呼入、拔插蓝牙耳机、合盖锁屏：确认麦克风立即释放、无误粘贴、录音片段完好保存在待恢复列表。
   - 模拟只读目录/磁盘满：确认自动回退内存缓冲，听写与上屏不中断。
5. **macOS 27.3 权限矩阵与跨应用兼容性测试**：
   - 在本机 macOS 27.3.1 上覆盖三种授权状态（未授权 / 仅授权指定应用 / 全量授权）× 五类代表应用（原生备忘录、微信、Chrome 网页表单、Electron 应用如飞书/VS Code、终端），验证自动插入、剪贴板原内容无损恢复、以及未授权降级提示全部符合预期。

---

## 8. 交由实现阶段决定的细节（Left to the Builder）

以下工程实现细节不影响产品形态与边界，留给后续计划与开发阶段按实际依赖生态择优敲定：
- 已明确由用户敲定：**macOS 第一版原型本地高精度推理统一采用 `mlx-swift`（Apple MLX）**以追求 Apple Silicon 最优性能与纯 Swift 原生集成；未来扩展 Windows 时再在 `ASREngine` / `TextPolisher` 协议后接入 ONNX Runtime 等跨平台推理框架。具体量化权重档位（如 0.6B vs 1.7B 4-bit）在实现期按实机内存与中文 CER Benchmark 确定默认值。
- 个人词典 UI 与具体规则清洗正则细节。
- Xcode 项目组织工具（SwiftPM + XcodeGen 或标准 `.xcodeproj`）及 Sparkle 自动更新集成时机。
- 灵动岛弹簧动画的具体阻尼参数与托盘图标逐帧渲染细节。
