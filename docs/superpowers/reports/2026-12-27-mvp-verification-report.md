# VoiceInput MVP 实施完成与自动化验收报告

**日期**：2026-12-27  
**运行环境**：macOS 27.3.1 (arm64, Apple M5 Pro, 48 GB 统一内存) · Xcode 27.3 · Swift 6.4.4  
**签名身份**：`Apple Development: 振华 姜 (PPV4JP2JKT)`（`codesign --verify --deep --strict` 校验通过）

---

## 1. 已交付的核心模块与产品能力

### 1.1 零 UI 跨平台内核（`Packages/VoiceInputCore`）
为未来下沉为独立 `VoiceInputCore.framework` 及由 Rust 通过 C-ABI 调用做好了严格隔离（已通过 `ArchitectureBoundaryTests` 自动化校验：零 `AppKit` / `SwiftUI` / `Carbon` 导入）：

| 模块 | 职责与关键实现 |
| :--- | :--- |
| `CRNNoise` | 纯 C 自适应谱减/维纳环境降噪 + 语音频带 VAD 门限 |
| `VoiceInputCore` | 6 状态 `SessionCoordinator`、`AudioRingBuffer`（10 分钟 / 19.2 MB 硬顶与预录缓冲）、`WAVSpillWriter`（磁盘写失败自动切内存兜底）、`AudioPreprocessor`（系统语音突显自动让路 + 300ms 纯噪音抗幻觉守卫）、`PostProcessingPipeline`（3 档规则润色 + 个人词库 + 长度异常守卫）、`SQLiteHistoryStore`（WAL + iCloud 就绪 Schema + 紧急 JSONL 回放）、`MemoryBudgetGuard`（Mach `task_vm_info` 实时内存监控、压力自动降级与空闲卸载）、`DiagnosticsLogger`（默认全脱敏滚动 JSONL + 内联文本防泄漏 + 内存环兜底） |
| `VoiceInputMLX` | `ModelRegistry`（加载外部化 `Resources/models-manifest.json`、8GB/16GB+ 内存自动分档、CryptoKit 流式 SHA-256 校验）、`MLXChineseASREngine`、`MLXLLMPolisher`、`SwitchableASREngine` / `SwitchablePolisher` 热切换代理 |
| `VoiceInputMCP` | MCP `2025-03-26` JSON-RPC 2.0 协议路由器（7 Tools + 4 Resources）与严格 `0600` 属主权限的纯本地 Unix Domain Socket 传输层 |

### 1.2 原生 macOS 27.3 系统适配层与界面壳（`App/` & `MCPBridge/`）
- **原生零下载语音引擎与离线润色**：`AppleSpeechAnalyzerEngine`（直接调用 macOS 27.3 `SpeechAnalyzer` / `SpeechTranscriber` / `AssetInventory`）与 `AppleFoundationModelPolisher`（调用系统内置 `FoundationModels`，不可用时自动无缝回退到 `RuleBasedPolisher`）。
- **灵动岛悬浮窗（`App/DynamicIsland/`）**：不抢焦点的 `NSPanel`，在刘海屏 MacBook 上自动贴合顶部刘海延展，在外接显示器上优雅切换为顶部居中胶囊；支持实时声波、点击胶囊切换润色档位、4 秒安全撤销/还原口语及 MCP 强制亮岛防暗录标识。
- **动态声波托盘与轻量弹窗（`App/Tray/`）**：样式 A（`icon-wave` 极简三道声波），录音与处理期间 15fps 实时动画；弹窗内置**输入麦克风快切**、润色档位、中断恢复卡片、最近历史复制与**一键导出脱敏诊断包 (`.zip`)**。
- **3 步零恐吓引导页（`App/Onboarding/`）**：本地隐私承诺与原生中文语音资产检查/下载、可选辅助功能说明（未授权亦可剪贴板降级）、内置试炼场。
- **5 标签页偏好设置中心（`App/Settings/`）**：
  1. **快捷键**：热键录制 + 四层冲突检测（基础编辑键拦截、`CopySymbolicHotKeys` 系统保留键检测、`RegisterEventHotKey` 与**「试按一次验证」**探针）+ 混合 350ms 触发与双击 Esc 取消。
  2. **音频与麦克风**：CoreAudio `DeviceUID` 精准绑定（跟随系统 / Mac 内置麦 / AirPods / USB 麦）、蓝牙 A2DP 音质保护建议、设备断开自动回退、**实时麦克风试音电平条**与 RNNoise / 语音突显检测。
  3. **润色与词库**：3 档润色、按应用记忆档位、个人专有名词词库增删与方言/口音路线图说明。
  4. **本地模型与内存**：实时 Mach 内存占用、`ModelRegistry` 本机推荐档位、ASR 与润色引擎免重启热切换。
  5. **权限、诊断与 MCP**：macOS 27.3 权限矩阵、一键导出 `.zip` 脱敏诊断包、默认关闭的本机 MCP 开关与 Claude Code / Codex / Cursor 配置片段一键复制。

---

## 2. 自动化测试与 Phase 5 验收基准实测结果

全量测试共 **20 项用例全部通过（`Executed 20 tests, with 0 failures in 0.073 seconds`）**：

| 验收门禁 | 实测结果 | 判定 |
| :--- | :--- | :--- |
| 架构零 UI 边界校验（`ArchitectureBoundaryTests`） | `VoiceInputCore` / `VoiceInputMLX` / `VoiceInputMCP` 零 `AppKit`/`SwiftUI`/`Carbon` 导入 | 通过 |
| 内存压测与 0 丢包门禁（`BenchmarkAndAcceptanceTests`） | 基线 `24.7 MB` → 峰值 `25.2 MB`（增量 `+0.5 MB`）；连续 20 轮听写（含 `critical` 内存压力切换）**20/20 零丢包**；MLX 权重在高压下自动触发卸载并无缝降级 `rule-based-v1` | 通过 |
| 环境噪音抑制与抗幻觉回归（`AudioPipelineAndVADTests`） | 白噪、咖啡馆低频、空调嗡鸣、键盘敲击、远场车流 5 类纯噪 **100% 拦截**，不触发 ASR 幻觉；系统语音突显开启时自动让路避免双重降噪 | 通过 |
| 离线后处理延迟基准（50 轮中英混排） | **P50 = `0.025 ms`，P95 = `0.044 ms`**（远低于 15 ms 门限）；个人词库专有名词替换 100% 命中 | 通过 |
| 异常中断与磁盘故障兜底 | 模拟来电/设备断开自动保存 WAV 恢复片段且绝不误粘贴；只读目录/磁盘满时音频、历史与日志均无缝切换内存兜底 | 通过 |
| 隐私零明文泄漏审计 | 构造敏感哨兵字符串写入 metadata 与内联 message，遍历全部 `.jsonl` 诊断日志确认 **0 字节明文泄漏** | 通过 |
| 本地 MCP 契约与 `0600` Socket 安全测试 | 7 个 Tools + 4 个 Resources 契约全部通过；Unix Socket 权限实测严格为 `0600`；`voiceinput-mcp` stdio 桥接离线返回标准 `-32001` JSON-RPC 错误 | 通过 |
| 应用构建与代码签名 | `xcodebuild` `** BUILD SUCCEEDED **`；`codesign --verify --deep --strict` 返回 `CODESIGN_STRICT_OK` | 通过 |

---

## 3. 本地启动与 MCP 接入指南

### 启动 VoiceInput.app
在终端运行：
```bash
open /Users/daubert/VoiceInput/DerivedData/Build/Products/Debug/VoiceInput.app
```
首次启动将弹出 3 步引导页；此后应用常驻顶部菜单栏（极简三道声波图标），按下 `⌥ Space` 即可在任意输入框开始语音输入。

### 接入 Claude Code / Codex / Cursor 本地 MCP
1. 点击菜单栏声波图标 → **设置** → **权限、诊断与 MCP** → 打开 **「启用本机 MCP 服务」**。
2. 在 Claude Code / Cursor / Codex 的 MCP 配置中添加：
```json
{
  "mcpServers": {
    "voiceinput": {
      "command": "/Users/daubert/VoiceInput/DerivedData/Build/Products/Debug/VoiceInput.app/Contents/MacOS/voiceinput-mcp"
    }
  }
}
```
> 当本地 Agent 调用 `capture_dictation` 时，顶部灵动岛和菜单栏动态声波会强制亮起并显示 `MCP` 标签，杜绝任何后台暗录风险。
