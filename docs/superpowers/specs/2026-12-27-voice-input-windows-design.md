# VoiceInput Windows 版（第 2 阶段）架构设计文档

- **日期**：2026-12-27
- **项目规模**：完整项目（Full Project）
- **开发分支 / Worktree**：`feat/windows-mvp`（`.worktrees/windows-mvp`，基于 `main`）
- **目标平台**：官方最低支持基线为 **Windows 10 21H2（Build 19044）+（含 LTSC 2021）及 Windows 11**（主力 `x86_64-pc-windows-msvc`，Rust 代码保持 `aarch64-pc-windows-msvc` 兼容）；Windows 10 1809–20H2（含 LTSC 2019）通过动态 API 探测与 CPU 回退提供尽最大努力兼容（*[设计决策]*）
- **对齐基线**：macOS MVP（`main` `b01e9ee` 及后续主干：4.5 MB Release 包体、69.8 MB 常驻内存、20 项单测与 6 项 Release 性能门禁、0 字节日志泄漏、7 Tools + 4 Resources 本地 MCP）

---

## 1. 产品意图与核心定位（Intent & Why）

将 VoiceInput 已在 macOS 端验证的「**100% 本地离线、零云端隐私泄露、原生级轻量、不打断输入流**」全局语音输入体验与本地 Agent MCP 生态拓展至 Windows 10/11 桌面端。

用户在任意 Windows 应用（微信、飞书、Chrome/Edge、VS Code、Office、记事本、终端等）中按下全局热键即可开口说话，本机完成降噪、语音识别与书面化润色，并将结果安全插入当前活跃输入框；同时本机 Coding Agent（Claude Code / Codex / Cursor）可通过零端口暴露的本地 MCP 协议安全复用同一套本地引擎、词库与听写历史。

本阶段同时承担**跨平台共享内核收敛**的工程使命：把已在 macOS `VoiceInputCore` 验证成熟的状态机、音频缓冲、纯 C 降噪、后处理、SQLite 3 WAL 存储、隐私脱敏日志、内存守护与 MCP 协议路由沉淀为独立的 Rust 核心库 **`voiceinput-core-rs`**（直接通过 `cc` FFI 复用主干纯 C `CRNNoise`，并预留稳定 C-ABI），让 Windows 率先基于共享内核交付，未来亦可低成本承接 Linux 及多端统一演进。

---

## 2. 目标、非目标与反目标（Goals, Non-Goals, Anti-Goals）

### 2.1 目标（Goals）
1. **零插件、真离线、原生级体量**：全纯 Rust + 原生 Win32 / Direct2D + DirectWrite 实现，**严禁 Electron、不依赖 Edge WebView2 或 .NET 运行时**；在未预装 WebView2 的 Windows 10 / LTSC / 离线机上解压即跑。核心分发包（`VoiceInput.exe` + `voiceinput-mcp.exe`）Release 体积目标 **≤ 10 MB**；**待机及模型卸载后的原生壳层常驻工作集目标 ≤ 35 MB**（对标 macOS 69.8 MB UI 常驻基线；加载本地 ONNX ASR/LLM 权重推理时的临时峰值增量单独受 §6.1 分档预算 ≤ 1,024 MB / ≤ 2,560 MB 管控，空闲 5 分钟或高压自动卸载回落至 ≤ 35 MB）。
2. **安装包零模型权重 + 按需下载（含 ONNX 运行库按需配套）**：与 macOS / 未来 iOS 保持完全一致的分发哲学——主安装包绝不内嵌任何模型权重，也不强制捆绑 ~25–35 MB 的 `onnxruntime.dll` / `DirectML.dll`（*[设计决策]*：主程序开箱即可零依赖运行全部 Win32 界面、降噪、SQLite、规则润色、MCP 与系统离线语音探测；当用户首次点击下载任一 ONNX 模型包时，由 `ModelRegistry` 一并拉取经 SHA-256 校验的匹配 ONNX Runtime / DirectML DLL 存入 `%LOCALAPPDATA%\VoiceInput\Runtime\` 并动态 `LoadLibraryW` 加载；离线目录导入同样支持连同运行库目录一键导入）。所有模型统一存放在 `%LOCALAPPDATA%\VoiceInput\Models\`，由跨端共享的 `Resources/models-manifest.json` 驱动，支持按 RAM 分档推荐、断点续传、流式 SHA-256 校验与免重启热切换。
3. **100% 交互、数据与协议对齐 macOS 端**：
   - 不抢焦点的顶部悬浮胶囊（`WS_EX_NOACTIVATE | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_LAYERED`）与日/夜间主题自适应；
   - 系统托盘动态三道声波图标（15 fps）+ 轻量弹窗（快切麦克风、润色档位、最近历史、中断恢复与一键导出脱敏诊断包 `.zip`）；
   - 5 板块设置中心 + 3 步零恐慌首启引导；
   - SQLite 3 WAL 表结构与字段语义 100% 与 macOS `SQLiteHistoryStore.swift` 兼容；
   - 本地 MCP Server（Named Pipe 当前用户独占 ACL，零 TCP 端口）100% 对齐 `MCPProtocolRouter.swift` 的 7 Tools + 4 Resources。
4. **Windows 平台级高可靠边界**：WASAPI 精准麦克风 Endpoint ID 绑定（戴蓝牙耳机听歌时不触发 HFP 音质降级）、5 类纯噪音 100% 拦截、内存高压自动卸载 ONNX 权重并无感降级规则润色（50 轮 0 丢包）、UIPI 管理员提权窗口安全识别与绝不误粘贴、隐私日志 0 字节明文泄漏。
5. **无本地 Windows 真机下的云端自动化全量验证**：通过 GitHub Actions `windows-latest` 实现原生 MSVC Release 构建、全量自动化单测（含真实 Windows Named Pipe DACL 安全校验）、Release 性能 Benchmark 实测报告与真实 Win32/Direct2D 界面 PNG 截图归档。

### 2.2 非目标（Non-Goals — 明确延后至后续阶段）
- AI 录音笔超长会议录音与多发言人区分（Speaker Diarization；单文件本地转写工具 `transcribe_audio_file` 在本 MVP 中**完整实现**，支持标准 WAV 文件、设 10 分钟 / 100 MB 内存安全上限并复用同一套预处理与润色管线）。
- Windows 系统输入法（TSF IME）形态（继续保持与现有中文拼音/五笔输入法共存的全局热键模式）。
- 选中已有文本后的语音指令改写、独立翻译快捷键。
- 跨端云同步实际联网同步实现（本阶段沿用 `SyncAdapter` 抽象 + `NoopSyncAdapter`，数据表 100% 预留同步字段）。
- 正式商业 EV 代码签名证书采购与 Microsoft Store MSIX 上架（MVP 阶段在设计稿中明确 SmartScreen/签名风险及无 UAC 用户态分发方案）。
- 重度方言与强个人口音的专项准确率承诺（延后至模型迭代期）。

### 2.3 反目标（Anti-Goals — 技术跑通也算失败）
- **隐私承诺破功**：任何未经用户明确同意的语音/文本上传行为（包括静默调用需要联网的 Windows 在线语音识别服务），直接视为阻断级缺陷。
- **要求用户安装 WebView2 / .NET 插件**：在干净的离线 Windows 10 上无法直接打开设置页或弹窗即视为失败。
- **抢占输入框焦点或破坏剪贴板**：悬浮胶囊弹出/点击按钮抢走目标应用焦点、在用户切窗后或面对管理员提权窗口（UIPI）时盲目粘贴、或在 Electron/浏览器异步读剪贴板前提前覆写导致贴出旧内容。
- **大模型吃爆内存导致掉帧或丢音**：内存压力下音频缓冲丢包或应用崩溃丢失用户口述。
- **日志明文泄漏**：滚动 `.jsonl` 或导出的 `.zip` 诊断包中出现任意 1 字节的转写原文、润色文本或剪贴板内容。
- **MCP 后台静默暗录**：任何外部 Agent 调用 `capture_dictation` 时顶部悬浮胶囊（含 `MCP` 标识）或托盘动态声波未强制可见。

---

## 3. 架构方案对比与选型（Approaches）

在进入设计前评估了三条 Windows 壳层路线（三者均复用同一套 `voiceinput-core-rs` + C `CRNNoise` + ONNX Runtime 底层），并明确排除了 Electron 与常驻 WebView2 的 Tauri 方案：

| 路线 | 实现概述 | 核心权衡 | 结论 |
| :--- | :--- | :--- | :--- |
| **方案 A：全纯 Rust + 原生 Win32 / Direct2D + DirectWrite** | `VoiceInput.exe` 与 `voiceinput-mcp.exe` 全部由纯 Rust 编译；托盘、不抢焦顶部胶囊、轻量弹窗、3 步引导和 5 标签设置中心均基于 Windows 内置 Win32 + Direct2D/DirectWrite + `DwmSetWindowAttribute` 渲染，零第三方 UI 运行时。 | **优点**：真正的零外部插件/零 WebView2 依赖，兼容所有 Windows 10（含 LTSC/离线/精简版）与 Windows 11；全包 ~5–8 MB，待机内存 ~15–25 MB；在 `windows-latest` CI 中可直接通过 Direct2D/WIC 与 `PrintWindow` 稳定产出真实界面截图。<br>**代价**：需在 Rust 内构建一层精简的 Direct2D 布局与基础表单控件（支持 Per-Monitor DPI v2 与日夜间主题），前期 UI 编码量高于 Web 前端。 | **已选定（用户确认）** |
| **方案 B：混合双层（纯 Win32/Direct2D 常驻层 + 按需 WebView2 设置页）** | 常驻托盘与不抢焦胶囊用纯 Win32/Direct2D，点击设置页/引导页时才按需拉起系统 Edge WebView2，关闭即销毁。 | 日常待机轻（~20–30 MB）且设置页迭代快；但部分 Windows 10 机器缺省 Edge WebView2 Runtime，触发联网下载 Bootstrapper，违背零插件离线体验。 | 未选用 |
| **方案 C：Rust C-ABI DLL + C# / WinUI 3（Windows App SDK）** | Rust 输出 `voiceinput_core.dll`，UI 层使用 C# WinUI 3 XAML。 | 兼容 Windows 10 自包含分发需附带 Windows App SDK（体积暴增 60–100+ MB，常驻 90–150 MB），双工具链复杂，且非 MSIX 模式下 Win10 暗色主题与 `WS_EX_NOACTIVATE` 透明浮窗存在兼容坑。 | 未选用 |

> 另排除 **纯 Tauri v2（常驻 WebView2）**：WebView2 Helper 子进程会导致待机内存落入 100–140 MB，突破 70 MB 原生红线，且同样面临 Windows 10 缺省 WebView2 依赖问题。

---

## 4. 工程目录结构与跨平台边界（Workspace & C-ABI）

为兼顾既有 Monorepo 结构（`App/`、`Packages/VoiceInputCore/`、`BrowserExtension/`、`BrowserBridge/`、`Resources/`）与未来多端复用，Windows 端采用独立 Cargo Workspace 落在 `Windows/` 下，零拷贝直接复用仓库根目录的纯 C `CRNNoise` 与 `Resources/` 配置资产：

```text
VoiceInput/
├── Packages/VoiceInputCore/Sources/CRNNoise/   # 【单一真源】纯 C99 降噪模块，Windows build.rs 直接编译引用，零拷贝
│   ├── vi_denoiser.c
│   └── include/vi_denoiser.h
├── Resources/
│   ├── Prompts/polish-modes.json               # 【跨端共享】三档润色 Prompt
│   └── models-manifest.json                    # 【跨端共享】保留 macOS MLX 档位，增量扩展 Windows ONNX 档位
├── .github/workflows/
│   └── windows-ci.yml                          # 云端 Windows Release 构建、单测、Benchmark 与界面截图流水线
└── Windows/
    ├── Cargo.toml                              # Cargo Workspace 根配置
    ├── crates/
    │   ├── voiceinput-core-rs/                 # 【Layer 2：零 UI / 零 Win32 跨平台共享核心】
    │   │   ├── build.rs                        # 通过 cc 编译 ../../../Packages/VoiceInputCore/Sources/CRNNoise/vi_denoiser.c
    │   │   └── src/
    │   │       ├── contract.rs                 # 与 CoreContract.swift 1:1 对齐的纯值类型 DTO / Trait
    │   │       ├── audio/
    │   │       │   ├── denoiser_ffi.rs         # CRNNoise 安全 Rust FFI 封装
    │   │       │   ├── preprocessor.rs         # AudioPreprocessor（20ms 切片、自适应降噪、300ms VAD 守卫）
    │   │       │   ├── ring_buffer.rs          # 有界 10 分钟 / 19.2 MB PCM 环形缓冲与预录 drain
    │   │       │   └── wav_spill.rs            # 串行 WAV 落盘 + 写失败自动切换纯内存兜底
    │   │       ├── coordinator.rs              # SessionCoordinator 6 态纯状态机（10min 硬顶 + 30s 预警 + 中断恢复）
    │   │       ├── pipeline.rs                 # RuleBasedPolisher + PersonalDictionaryApplier + PostProcessingPipeline
    │   │       ├── storage.rs                  # SQLiteHistoryStore（rusqlite bundled WAL + emergency-history.jsonl 回放）
    │   │       ├── memory.rs                   # MemoryBudgetGuard（RAM 分档、压力回调卸载、空闲卸载）
    │   │       ├── diagnostics.rs              # PrivacyRedactor + DiagnosticsLogger（5MB/7d 滚动 JSONL + 500 条内存环）
    │   │       └── sync.rs                     # SyncAdapter Trait + NoopSyncAdapter
    │   ├── voiceinput-core-ffi/                # 【C-ABI 导出门面：供未来多平台/Swift/C# 反向复用】
    │   │   ├── include/voiceinput_core.h       # 稳定 C99 头文件
    │   │   └── src/lib.rs                      # extern "C" 不透明句柄 + UTF-8 JSON DTO + 显式释放接口
    │   ├── voiceinput-onnx/                    # 【Layer 3：可插拔本地推理后端（ONNX Runtime）】
    │   │   └── src/
    │   │       ├── provider.rs                 # DirectML (GPU/NPU) 自动探测 + CPU 平滑回退
    │   │       ├── manifest.rs                 # 加载共享 Resources/models-manifest.json + 按 RAM 自动推荐
    │   │       ├── downloader.rs               # 断点续传 + 流式 SHA-256 校验 + 本地目录离线导入
    │   │       ├── asr.rs                      # OnnxAsrEngine（SenseVoice-Small / Paraformer int8）+ SwitchableAsrEngine
    │   │       └── polisher.rs                 # OnnxPolisher（量化轻量 LLM）+ SwitchablePolisher
    │   ├── voiceinput-mcp/                     # 【MCP 协议层：100% 对齐 MCPProtocolRouter.swift】
    │   │   └── src/
    │   │       ├── types.rs                    # MCPRequest / MCPResponse / MCPStatusSnapshot
    │   │       ├── router.rs                   # 7 Tools + 4 Resources JSON-RPC 2.0 (2025-03-26)
    │   │       └── transport.rs                # Windows Named Pipe (Current-User DACL) + 测试用本地回环/AF_UNIX 抽象
    │   ├── voiceinput-win-shell/               # 【Layer 1：纯 Win32 / Direct2D 原生桌面应用 VoiceInput.exe】
    │   │   └── src/
    │   │       ├── main.rs                     # 单实例互斥体、Per-Monitor DPI v2 初始化、消息循环
    │   │       ├── hotkey.rs                   # RegisterHotKey + 冲突检测/避让 + 350ms 混合触发 + 双击 Esc
    │   │       ├── audio_wasapi.rs             # WASAPI 采集、Endpoint Device ID 绑定、热插拔与 2s 静音看门狗
    │   │       ├── interruption.rs             # 休眠/锁屏/设备断开/独占抢占监听
    │   │       ├── system_speech.rs            # 可选 0 MB Windows 本机离线语音包探测（严格禁止云端回退）
    │   │       ├── insertion.rs                # 目标 HWND/PID 绑定、UIPI 提权探测、UIA/SendInput + 剪贴板保护 + 4s 安全撤回
    │   │       ├── memory_win.rs               # GlobalMemoryStatusEx / GetProcessMemoryInfo / LowMemory 通知桥接
    │   │       ├── diagnostics_zip.rs          # 一键打包脱敏诊断包 .zip（纯 Rust zip crate，零明文）
    │   │       ├── mcp_host.rs                 # 默认关闭的 Named Pipe 宿主 + 3 项细粒度权限 + 强制可见 MCP 胶囊钩子
    │   │       └── ui/
    │   │           ├── theme.rs                # Win10/11 日夜间主题自动检测（AppsUseLightTheme + DwmSetWindowAttribute）
    │   │           ├── d2d.rs                  # 精简 Direct2D / DirectWrite 绘制原语与 WIC PNG 离屏导出
    │   │           ├── capsule.rs              # 顶部不抢焦悬浮胶囊（6 态 + MCP 标识 + 4s 撤回/还原口语）
    │   │           ├── tray.rs                 # 15fps 动态三道声波 HICON + Shell_NotifyIconW + 轻量弹窗
    │   │           ├── onboarding.rs           # 3 步零恐慌首启引导 + 试说沙盒
    │   │           ├── settings.rs             # 5 标签页偏好设置中心
    │   │           └── screenshot_harness.rs   # --render-screenshots 无头/CI 真实渲染截图导出器
    │   ├── voiceinput-mcp-bridge/              # 独立轻量可执行文件 voiceinput-mcp.exe（stdio ↔ Named Pipe）
    │   └── voiceinput-bench/                   # Release 性能基准套件（对标 macOS 6 项门禁输出 JSON）
```

### 4.1 硬性架构边界守卫
- **`voiceinput-core-rs` 严禁依赖任何 Win32 / UI / 推理运行时 crate**：自动化测试 `architecture_boundary` 扫描 `voiceinput-core-rs/Cargo.toml` 与源码，断言零 `windows`、`windows-sys`、`winapi`、`ort`、`d2d` 导入。
- **跨平台纯 Rust 可测试性**：`voiceinput-core-rs`、`voiceinput-core-ffi` 与 `voiceinput-mcp` 协议层可在 macOS、Linux 与 Windows 上直接执行 `cargo test`，实现快速本地迭代与跨平台回归。

### 4.2 C-ABI 边界设计（`voiceinput-core-ffi`）
导出极简稳定的 C99 接口（`include/voiceinput_core.h`），保证所有跨语言数据通过平坦标量或 UTF-8 JSON 交换，避免 ABI 布局脆弱性：
- 生命周期：`vi_core_create(const char* config_json)` → `VICoreHandle*`、`vi_core_destroy(VICoreHandle*)`
- 音频推流：`vi_core_append_pcm_i16(VICoreHandle*, const int16_t* samples, size_t count, VIFrameMetrics* out_metrics)`（热路径零堆分配、无 JSON 序列化开销）
- 指令与状态：`vi_core_dispatch_command_json(VICoreHandle*, const char* cmd_json)`、`vi_core_get_snapshot_json(VICoreHandle*) -> char*`、`vi_core_poll_event_json(VICoreHandle*) -> char*`
- 文本后处理：`vi_core_polish_text_json(VICoreHandle*, const char* req_json) -> char*`
- 内存释放：`vi_core_free_string(char* ptr)`

---

## 5. 与 macOS 主干 100% 对齐的数据、隐私与 MCP 契约

### 5.1 SQLite 3 WAL 存储表结构（逐列对齐 `SQLiteHistoryStore.swift`）
默认数据库路径：`%LOCALAPPDATA%\VoiceInput\Data\history.sqlite3`（使用 `rusqlite` `bundled` 静态链接 SQLite 3，无外部 DLL 依赖），启用 `PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA busy_timeout = 3000;`。

三张表名、列名、类型（时间戳统一为 Unix 秒 `REAL`）、索引与应急回放文件（`emergency-history.jsonl`）与 macOS 端 **100% 一致**：
1. `dictation_records`：`id TEXT PRIMARY KEY`, `created_at REAL NOT NULL`, `updated_at REAL NOT NULL`, `deleted_at REAL`, `device_id TEXT NOT NULL`, `sync_state TEXT NOT NULL`, `app_bundle_id TEXT NOT NULL`, `polish_mode TEXT NOT NULL`, `raw_text TEXT NOT NULL`, `final_text TEXT NOT NULL`, `duration_ms INTEGER NOT NULL`, `engine_id TEXT NOT NULL`, `polisher_id TEXT NOT NULL`, `audio_file_path TEXT`, `needs_recovery INTEGER NOT NULL DEFAULT 0`；索引 `idx_dictation_created ON dictation_records(created_at DESC)`。
   - *说明*：Windows 端 `app_bundle_id` 存标准化小写进程名（如 `weixin.exe`、`chrome.exe`、`code.exe`，若为 UWP/Store 应用则取 AUMID），复用同一列实现按应用记住润色档位与历史筛选。
2. `dictionary_entries`：`id TEXT PRIMARY KEY`, `term TEXT NOT NULL`, `aliases_json TEXT NOT NULL`, `created_at REAL NOT NULL`, `updated_at REAL NOT NULL`, `deleted_at REAL`, `device_id TEXT NOT NULL`, `sync_state TEXT NOT NULL`。
3. `app_polish_preferences`：`app_bundle_id TEXT PRIMARY KEY`, `polish_mode TEXT NOT NULL`, `updated_at REAL NOT NULL`, `device_id TEXT NOT NULL`, `sync_state TEXT NOT NULL`。

写盘故障兜底与 macOS 一致：目录只读/磁盘满时自动切入内存降级并追加 `emergency-history.jsonl`，下次启动自动回放合入 SQLite，绝不阻断文本上屏。

### 5.2 隐私脱敏日志与一键诊断包（0 Bytes 明文泄漏门禁）
- 日志目录：`%LOCALAPPDATA%\VoiceInput\Logs\voiceinput-YYYY-MM-DD.jsonl`（单文件上限 5 MB 滚动、保留 7 天、磁盘故障自动退回 500 条内存环形缓冲）。
- `PrivacyRedactor` 完整沿用 macOS `DiagnosticsLogger.swift` 的敏感键子串黑名单（`rawtext`, `finaltext`, `polishedtext`, `transcript`, `clipboard`, `text`, `content`, `speech`, `prompt`, `term`, `alias`, `body`, `utterance` → `<redacted:len=N>`）及行内 `key=value` 正则替换（`$1=<redacted>`）。默认严格关闭明文，验收门禁 **0 Bytes 明文泄漏**。
- 一键导出 `VoiceInput-Diagnostics-YYYYMMDD-HHMM.zip`：通过 Win32 `IFileSaveDialog` 默认定位到桌面，导出后自动打开资源管理器并选中文件（`SHOpenFolderAndSelectItems`），内含近 48 小时脱敏日志、内存缓冲日志、`diagnostics-summary.json`（Windows 版本、DPI、WASAPI 设备、DirectML 探测、内存水位、MCP 状态）以及最近 3 份本地崩溃摘要（如有）。

### 5.3 本地安全 MCP Server（Named Pipe DACL + 7 Tools + 4 Resources）
- **协议与工具名 100% 对齐 `MCPProtocolRouter.swift`（版本 `2025-03-26`）**：
  - **7 Tools**：`capture_dictation`（参数 `polish_mode?`, `timeout_seconds?` [3–600, 默认 60], `prompt_hint?`）、`transcribe_audio_file`（完整实现：`file_path`, `polish_mode?`；读取标准 WAV 并重采样至 16 kHz 单声道，限 10 分钟 / 100 MB 防止单次占满内存，执行降噪/ASR/润色且与实时听写互斥共享麦克风与内存守护）、`polish_text`（`text`, `polish_mode?`）、`get_recent_history`（`limit?` [1–100, 默认 20], `app_bundle_id?`, `query?`）、`manage_dictionary`（`action`: `list|upsert|delete`, `term?`, `aliases?`）、`get_status`（返回与 `MCPStatusSnapshot` 一致的 camelCase JSON）、`export_diagnostics`（`output_dir?`）。
  - **4 Resources**：`voiceinput://status`、`voiceinput://history/recent`、`voiceinput://dictionary`、`voiceinput://diagnostics/latest`。
- **Windows 零端口安全传输层（Named Pipe Current-User DACL）**：
  - 默认关闭、按需在设置页开启，提供 3 项细粒度权限开关（允许实时听写 / 允许读取历史 / 允许词典与诊断导出）。
  - 管道名称：`\\.\pipe\voiceinput-mcp`。
  - 创建标志强制使用 `PIPE_ACCESS_DUPLEX | FILE_FLAG_FIRST_PIPE_INSTANCE | FILE_FLAG_OVERLAPPED` 与 `PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS`（彻底阻断管道抢注与局域网 SMB 远程连接，**零 TCP 端口暴露**）。
  - 权限控制（DACL）：运行时通过 `OpenProcessToken` + `GetTokenInformation(TokenUser)` 获取当前用户精确 SID 字符串，以 `ConvertStringSecurityDescriptorToSecurityDescriptorW` 构造 `D:P(A;;GA;;;<CURRENT_USER_SID>)`（受保护的显式 DACL，拒绝继承，仅当前用户 SID 拥有完全访问权，其他本机用户/服务账户/匿名访问一律 `ERROR_ACCESS_DENIED`）。
- **内嵌 `voiceinput-mcp.exe` 桥接**：与 `VoiceInput.exe` 同目录部署，标准 JSON-RPC 2.0 over `stdio` 转发至 `\\.\pipe\voiceinput-mcp`；宿主未启动或未开启 MCP 时返回标准 `-32001` 错误码与友好提示；设置页提供一键复制 Claude Code / Codex / Cursor JSON 配置与 `claude mcp add` 命令。
- **防暗录铁律**：外部 Agent 调用 `capture_dictation` 时，`mcp_host` 必须通过 UI 线程强制唤起顶部悬浮胶囊（显示红色 `MCP` 标识及 `prompt_hint`）并启动托盘三道声波实时动效，支持双击 `Esc` 立即终止，**代码路径中不提供任何静默录音参数**。

---

## 6. Windows 核心平台子系统详细设计

### 6.1 推理后端与零权重按需下载（ONNX Runtime：CPU + DirectML / NPU）
- **硬件自动探测与平滑回退**：通过 `ort` 在启动/加载时检测 Windows 10/11 DirectX 12 适配器并尝试注册 `DirectMLExecutionProvider`（自动覆盖独立/核显 GPU 及支持 DirectML 的 Copilot+ NPU）；若目标驱动或老旧 Windows 10 核显初始化失败，自动记录脱敏日志并无缝回退至多核 `CPUExecutionProvider`（线程数限制为物理核数一半，避免挤占实时音频采集线程）。
- **分档模型清单（扩展 `Resources/models-manifest.json` 而不破坏 macOS 既有字段）**：
  - `win-system-offline`（**0 MB 兜底**）：探测本机是否已安装 Windows 离线中文语音识别包（仅限明确离线识别器，**严格禁用云端在线回退**）；存在时可实现真正零下载首启试说，缺失时引导 10 秒拉取轻量 ONNX 起步包。
  - `win-onnx-starter`（**默认极速开箱推荐**，约 100–230 MB）：轻量中文/中英混说量化 ONNX ASR（如 `SenseVoice-Small int8` 或 `Paraformer-zh int8`）+ 零内存 `rule-based-v1` 润色器；普通 Windows 10 CPU 推理 10 秒语音百毫秒级完成。
  - `win-onnx-light-8gb`（8 GB 内存档，峰值增量预算 ≤ 1,024 MB）：轻量 ONNX ASR + 轻量 4-bit 量化本地润色模型（ONNX Runtime GenAI DirectML/CPU）。
  - `win-onnx-high-16gb`（16 GB+ 内存档，峰值增量预算 ≤ 2,560 MB）：高精度 ONNX ASR + 1.5B–1.7B 4-bit 本地润色模型（顺序执行 ASR → 释放中间缓冲 → LLM 润色，禁止峰值叠加）。
- **下载、完整性校验与离线导入**：流式下载至 `.part` 临时文件并边写边算 SHA-256，校验通过后原子重命名入 `%LOCALAPPDATA%\VoiceInput\Models\<model_id>\`；在设置页支持「从本地文件夹导入模型包」（校验清单与 SHA-256 后直接挂载，满足企业/断网 Windows 10 机器需求）；下载完毕后仅在 `CorePhase::Idle` 态原子热切换，绝不打断正在进行的听写。
- **Windows 内存防抢占与高压降级**：
  - 结合 `CreateMemoryResourceNotification(LowMemoryResourceNotification)` 事件线程与后台轮询 `GlobalMemoryStatusEx` / `GetProcessMemoryInfo`：当系统触发低内存通知或可用物理内存低于阈值（Warning：`< 15%` 或 `< 1.5 GB`；Critical：`< 8%` 或 `< 768 MB`）时，调用 `MemoryBudgetGuard::handle_memory_pressure`，按优先级分步释放资源：
    1. **优先立刻卸载本地 LLM 润色权重**，并将当次及后续润色无感降级为 0 内存 `rule-based-v1`（对齐 macOS `SessionCoordinator.swift`）；
    2. **实时录音采集不受影响**：音频帧继续安全写入 `AudioRingBuffer`（19.2 MB 硬顶）与 `WAVSpillWriter`；
    3. **ASR 权重释放与极端 OOM 兜底**：非活跃 ASR 权重立即卸载；若某次听写结束时恰逢极端内存不足导致 ONNX ASR 无法加载/推理失败且无可用系统离线语音包，状态机**绝不丢弃用户语音**，而是立即把 WAV 落盘并写入 `needs_recovery = 1` 的待恢复记录，在托盘弹窗置顶显示「内存恢复后一键继续转写」，同时空闲超时（默认 5 分钟，可配置）自动卸载全部模型回落至 ≤ 35 MB 待机水位。

### 6.2 WASAPI 音频采集、蓝牙 A2DP 保护与异常中断
- **精准设备 ID 绑定**：使用 WASAPI `IMMDeviceEnumerator` 枚举 `eCapture` + `DEVICE_STATE_ACTIVE` 端点，持久化端点唯一 ID 字符串（`IMMDevice::GetId`，类似 `{0.0.1.00000000}.{GUID}`）或特殊值 `"system_default"`。
- **保护蓝牙听歌音质（规避 HFP 降级）**：仅在用户开始录音或主动点开「试音」时打开用户选定的单一 `IAudioClient` 共享模式（`AUDCLNT_SHAREMODE_SHARED`）流；当用户佩戴蓝牙耳机听歌但绑定了「机身内置麦 / 有线 USB 麦」时，代码绝不打开蓝牙耳机的采集端点，从根本上避免触发 Windows 蓝牙 Hands-Free Profile 导致的立体声音乐变单声道电话音质；设置页显式给出该建议提示。
- **高质量重采样与实时隔离**：在独立高优先级音频线程（MMCSS `AvSetMmThreadCharacteristicsW("Audio")`）读取 WASAPI 回调帧，将设备原生采样率/声道（常见 44.1/48 kHz Float32 立体声）下混并线性/多相重采样至 16 kHz 单声道 `Int16 PCM` 写入 `AudioRingBuffer` 与 `CRNNoise`；绝不在音频线程里执行模型推理或阻塞 I/O。
- **设备热插拔与中断恢复**：
  - 注册 `IMMNotificationClient` 监听端点拔出/状态变化/默认设备切换：非通话场景下的外设热插拔尝试 500 ms 内无缝重建并回退到系统默认麦续录；重建失败或发生音频流连续 > 2 秒全零/回调中断（静音看门狗，覆盖微信语音/Teams/Zoom 独占抢麦）时，立即释放 `IAudioClient` 句柄并调用 `handle_interruption`。
  - 监听隐藏消息窗口的 `WM_POWERBROADCAST`（`PBT_APMSUSPEND` 休眠）与 `WTSRegisterSessionNotification`（`WTS_SESSION_LOCK` 锁屏）：第一时间停止录音，有效人声 ≥ 1.0 秒自动保存 WAV 恢复片段并置顶显示在托盘弹窗，**严禁在中断期自动粘贴**。

### 6.3 全局快捷键与 Windows 冲突防护
- **Windows 默认热键选择**（*[设计决策]*）：由于 `Alt+Space` 在 Windows 上是几乎所有 Win32 应用的系统窗口菜单快捷键（强行注册会与系统原生习惯冲突），Windows 版默认热键定为 **`Ctrl+Alt+Space`**，首启冲突自动避让链为 **`Ctrl+Alt+Space` → `Alt+Shift+Space` → `Ctrl+Shift+D`**（并在首启引导中清晰告知当前生效热键）。
- **四层冲突保护**：
  1. **危险键与系统保留键拦截**：录制界面拦截纯单键与 `Ctrl+C/V/X/Z/A/W/Q`、`Alt+F4`、`Alt+Tab`、`Win+L` 等系统关键组合；
  2. **注册期硬校验**：优先使用 Win32 `RegisterHotKey`（**默认无需安装全局键盘钩子 `WH_KEYBOARD_LL`，最大限度降低杀软误报**），注册失败立即标红提示已被系统或其他应用占用并提供安全预设；
  3. **350 ms 混合触发（长按说话 / 短按切换）与双击 `Esc` 取消**：收到 `WM_HOTKEY` 开始计时，通过轻量轮询 `GetAsyncKeyState` 监测组合键释放时刻——按住 ≥ 350 ms 松手即结束（Push-to-Talk），< 350 ms 松手进入持续录音（Toggle）待下次热键结束；录音/润色期检测双击 `Esc` 立即取消；
  4. **「试按一次验证」探针**：保存自定义热键后给出 3 秒试按验证，揪出可能被 QQ/微信截图/PowerToys/输入法拦截的隐性冲突。

### 6.4 安全文本注入、UIPI 提权窗口隔离与 4 秒撤回
1. **起始目标绑定**：触发热键瞬间记录 `target_hwnd = GetForegroundWindow()`、`target_pid`（`GetWindowThreadProcessId`）、子焦点控件句柄（`GetGUIThreadInfo` 的 `hwndFocus`，可获取时记录）、进程可执行名（`QueryFullProcessImageNameW`）以及目标窗口所属显示器。核心验收矩阵覆盖 **5 类代表应用**：原生 Win32/记事本、微信/飞书、Chrome/Edge 浏览器、VS Code/Electron 应用、Windows Terminal/PowerShell。
2. **插入前二次校验与保守降级原则（绝不误贴）**：润色完成准备插入前，重新核对 `GetForegroundWindow() == target_hwnd`、`target_pid` 未变（且原 `hwndFocus` 非空时校验未飘移到其他控件）且未发生中断。**凡无法确认目标控件安全就绪的场景（中途切窗、焦点丢失、High-IL UIPI、`SendInput` 返回 0），一律采取保守降级**：绝不盲目粘贴，将结果保留在剪贴板并弹出琥珀色降级胶囊（「已整理并复制到剪贴板，按 Ctrl+V 粘贴」）。
3. **UIPI 提权窗口探测**：通过 `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `OpenProcessToken` + `GetTokenInformation(TokenElevation)` 探测目标进程是否以管理员权限（High Integrity Level）运行（若连 `OpenProcess` 返回 `ERROR_ACCESS_DENIED` 也直接按高权限隔离处理）。当本程序运行在标准 Medium IL 而目标为 High IL 时，Windows UIPI 会静默丢弃 `SendInput` 与跨权 UIA 写操作——**因此直接走安全剪贴板降级**，并在胶囊提示「目标窗口为管理员权限，已复制到剪贴板，请按 Ctrl+V 粘贴」。
4. **跨应用双路径安全注入（兼容原生 Win32 / Office / Chrome / Electron / 终端）**：
   - **路径 1（UI Automation 探查）**：对明确支持无破坏光标插入的原生简单文本控件可评估 UIA；但因 Chrome/Electron/微信/VS Code 的 UIA `ValuePattern.SetValue` 会覆写整段内容而非光标处插入，**默认跨应用主力插入路径采用「安全剪贴板快照 + `SendInput(Ctrl+V)` + 400 ms 延迟恢复」**。
   - **剪贴板全格式无损保护**：打开剪贴板前先记录 `seq_before = GetClipboardSequenceNumber()`，通过 `EnumClipboardFormats` 快照常用高价值格式（`CF_UNICODETEXT`、`CF_DIB`、`CF_HDROP`、`HTML Format`、`Rich Text Format` 等，单次快照设安全上限 32 MB 防极端大文件卡顿）→ 写入 `CF_UNICODETEXT` → `SendInput` 发送 `Ctrl+V`（对于 `WindowsTerminal.exe`/`cmd.exe`/`powershell.exe` 按需兼容 `Ctrl+Shift+V` 或 `Ctrl+V`）→ 延迟 400 ms（设置页可调 350–800 ms 适配较慢 Electron 应用）后核对 `GetClipboardSequenceNumber()` 仅递增了我们的那一次写入，再无损恢复原剪贴板；若期间用户手动复制了新内容，绝不覆写用户的新剪贴板。
5. **安全 4 秒「撤回 / 还原口语」边界**：仅在确认焦点仍在 `target_hwnd`、处于 4 秒窗口内、本次非剪贴板降级、且期间未发生额外用户输入（`GetLastInputInfo` 校验）时才启用基于 `Ctrl+Z` 的「撤回」与「还原口语」；其余场景自动隐藏「撤回」，仅保留绝对安全的「复制原文」。

### 6.5 纯 Win32 / Direct2D 交互与日夜间主题自适应
- **主题感知与 Windows 10/11 统一视觉**：读取注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize` 下的 `AppsUseLightTheme`（窗口主题）与 `SystemUsesLightTheme`（任务栏托盘图标反色），监听 `WM_SETTINGCHANGE`（`"ImmersiveColorSet"`）实时切换配色；普通窗口（设置中心/首次引导）调用 `DwmSetWindowAttribute` 同时兼容 Windows 10 1903–2004（属性 `19`）与 Windows 10 20H1+/Windows 11（属性 `20`）标题栏深色模式；全线启用 Per-Monitor DPI Awareness v2。
- **顶部悬浮胶囊（`capsule.rs`）**：
  - 窗口样式：`WS_POPUP` + `WS_EX_NOACTIVATE | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_LAYERED`；处理 `WM_MOUSEACTIVATE` 恒返回 `MA_NOACTIVATE`，确保鼠标点击「切换润色档位」「撤回」「还原口语」时目标输入框光标纹丝不动。
  - 绘制方式：Direct2D `ID2D1DCRenderTarget` 渲染至 32-bit 预乘 Alpha DIB Section，再调用 `UpdateLayeredWindow` 呈现抗锯齿圆角胶囊与柔和阴影（Windows 10 与 Windows 11 视觉 100% 一致，零白边锯齿）。
  - 定位策略：根据当前焦点窗口/鼠标所在的显示器（`MonitorFromWindow` / `MonitorFromPoint`）顶部工作区居中偏下 8 px（逻辑像素 × DPI）展开，支持多屏不同 DPI。
- **系统托盘动态三道声波 + 轻量弹窗（`tray.rs`）**：
  - 通过 `Shell_NotifyIconW` 常驻通知区域；5 种状态（待机 / 15fps 实时麦克风声波 / 润色三点脉冲 / 2s `✓` 或 `Ctrl+V` 闪现 / 模型下载角标）用内存位图动态生成 32×32（按系统 DPI 缩放）透明 `HICON` 更新，低 CPU 占用且自动适配浅/深色任务栏。
  - 左键点击在任务栏附近弹出无边框圆角 Direct2D 轻量弹窗（`WM_ACTIVATE` 失焦自动收起），包含隐私徽章、当前应用润色三档切换与记忆开关、麦克风一键切换、引擎与内存状态、待恢复录音卡片、最近历史、一键导出脱敏诊断包 `.zip` 及「设置」入口；右键提供简洁原生菜单（打开设置 / 导出诊断包 / 退出）。
- **5 板块设置中心与 3 步首次引导（`settings.rs`、`onboarding.rs`）**：
  - 复刻 macOS 5 个核心标签页（`快捷键与触发` / `音频与麦克风` / `润色与词库` / `本地模型与内存` / `权限、诊断与 MCP`），使用一套轻量的 Direct2D/DirectWrite 声明式自绘布局层（卡片、分段切换、开关、下拉选择、实时电平条、列表滚动、快捷键录制框、原生子 `EDIT` 控件承接词库中文输入以确保兼容系统中文 IME！）。

---

## 7. Windows 特有权限、杀软与代码签名风险评估

| 风险项 | 成因与影响 | MVP 阶段工程缓解措施 | 正式对外发布演进 |
| :--- | :--- | :--- | :--- |
| **SmartScreen「未知发布者」拦截** | 未签名的 `.exe` 下载后首次运行会弹出 Windows Defender SmartScreen 蓝屏警告 | 发布说明提供 SHA-256 校验值；采用免管理员权限的绿色便携包 / 用户态安装目录（`%LOCALAPPDATA%\Programs\VoiceInput\`），不触发 UAC | 接入 Azure Trusted Signing 或商业 OV/EV Authenticode 证书签名，建立信誉 |
| **杀软误报（热键/模拟输入行为）** | 常见全局输入工具若挂载 `WH_KEYBOARD_LL` 低级键盘钩子容易被启发式引擎标为 Keylogger | 默认**完全不使用** `WH_KEYBOARD_LL`，仅使用标准 `RegisterHotKey`；仅在用户主动结束听写后的瞬时窗口调用 `SendInput(Ctrl+V)`；静态链接最小化依赖 | 签名后向 Microsoft Security Intelligence 提交白名单误报申诉 |
| **Windows 10/11 麦克风隐私开关关闭** | 用户在系统隐私设置中禁用了「允许桌面应用访问麦克风」，WASAPI 会返回 `E_ACCESSDENIED` | 启动及录音前检测错误码，弹窗温和提示并提供一键跳转 `ms-settings:privacy-microphone` 按钮 | 保持一致 |
| **管理员提权窗口（UIPI）拦截上屏** | 非提权进程无法向任务管理器、管理员 PowerShell 等 High IL 窗口发送 `SendInput` | 启动绝不索要 UAC；插入前探测目标进程 `TokenElevation`，遇高权窗口自动走剪贴板保护 + 琥珀色 `Ctrl+V` 提示 | v2 可选提供签名后的 `Program Files` + `uiAccess="true"` 安装包选项 |

---

## 8. 云端 Windows 验证与收尾验收门禁（无本地 Windows 真机方案）

鉴于当前无本地 Windows 真机，建立**「双层云端验证」**体系，以 GitHub Actions `windows-latest` 作为每阶段必跑的硬门禁：

### 8.1 第一层：GitHub Actions `windows-latest` 全自动闭环（`.github/workflows/windows-ci.yml`）
每次推送至 `feat/windows-mvp` 自动在真实微软 Windows Server Runner（MSVC 工具链、Direct2D、DirectWrite、Named Pipe、SQLite 全原生可用）执行：
1. **原生 Release 构建与包体门禁**：`cargo build --release --workspace`，断言 `VoiceInput.exe` + `voiceinput-mcp.exe` 总体积 ≤ 10 MB。
2. **全量自动化单元与集成测试（7 组必过门禁）**：
   - `architecture_boundary`：`voiceinput-core-rs` 零 Win32/UI 依赖；
   - `audio_pipeline_and_vad`：复用纯 C `CRNNoise` + 300 ms VAD，5 类纯噪音（白噪、60Hz 空调/风扇、底噪、机械键盘脉冲、低频轰鸣）**100% 拦截**，人声正常通过；
   - `memory_pressure_50_rounds`：连续 50 轮听写 + 第 25 轮注入 `Critical` 内存压力 → **50/50 零丢包**、自动卸载本地 ONNX 权重并无感降级 `rule-based-v1`；
   - `privacy_redaction_zero_leak`：写入 1,000 条含敏感哨兵的日志 → 遍历全部 `.jsonl` 断言 **0 Bytes 明文泄漏**，只读目录自动退回内存环；
   - `sqlite_schema_parity`：校验三张表结构与 macOS 100% 一致、WAL 模式、损坏/只读降级至 `emergency-history.jsonl` 及重启回放；
   - `mcp_contract_and_pipe_dacl`：验证 7 Tools + 4 Resources 契约、`capture_dictation` 强制触发可见 UI 回调、`voiceinput-mcp.exe` 离线返回 `-32001`，以及通过真实 Win32 `GetSecurityInfo` 解析 `\\.\pipe\voiceinput-mcp` 的 SDDL，断言 **仅包含当前用户 SID 授权，绝不包含 `WD`(Everyone) / `AU`(Authenticated Users) 且启用了 `PIPE_REJECT_REMOTE_CLIENTS`**；
   - `uipi_and_insertion_guard`：验证目标窗口切换拦截、High-IL UIPI 降级、剪贴板快照保护与 4 秒安全撤回守卫。
3. **Windows Release 性能 Benchmark 实测与量化门禁**：运行 `voiceinput-bench.exe`（Release `-O3`），输出与 macOS 报告口径一致的 6 项核心管线门禁至 `benchmark-results-windows.json` 并生成 Markdown 性能报告：
   - 纯 C `CRNNoise` + VAD（60 秒 16 kHz / 6,000 帧）：`RTF < 0.01` 且 5 类纯噪音 100% 拦截；
   - 中英混排后处理 + 个人词库（200 条）：`P50 < 1.0 ms`、`P95 < 5.0 ms`，词库替换命中率 `100%`；
   - SQLite WAL（500 写 + 100 查）：`P50 < 1.0 ms`；
   - 隐私脱敏日志（1,000 条含敏感哨兵）：`0 Bytes` 明文泄漏；
   - 本地 Named Pipe DACL MCP（100 轮 JSON-RPC 往返）：`P50 < 1.0 ms`，安全描述符仅含当前用户 SID；
   - 50 轮连续听写 + 第 25 轮 `Critical` 压力压测：`0/50` 丢包、自动触发权重卸载与 `rule-based-v1` 降级、累计内存净增 `< 5 MB`。
   - *端到端真实 ONNX 模型质量与延迟基线（Phase 4 实测登记）*：在参考配置（4 核 x64 CPU / 8 GB RAM Windows 10/11）上使用 30 条中文/中英混说/含噪/纯噪测试集实测，热态 10 秒口语松手到结果就绪目标 `P50 ≤ 1.5s`、`P95 ≤ 2.5s`，纯噪音误上屏率 `0%`，并记录各档位 ONNX 模型的中文/混说 CER 回归基线。
4. **Windows 真实界面截图自动采集**：执行 `VoiceInput.exe --render-screenshots <dir>`，在真实 Windows Direct2D/DirectWrite 渲染管线上导出日/夜间模式下的悬浮胶囊 6 态（含 `MCP` 防暗录态）、托盘轻量弹窗、3 步首次引导与 5 板块设置中心 PNG 截图，作为 Workflow Artifact 归档并同步入库供评审。

### 8.2 第二层（按需终验）：按小时云端 Windows 10 22H2 实例
在全部 CI 门禁与截图通过后，如需进一步做真桌面交互终验（如 Windows 10 22H2 真实桌面焦点切换、微信/Chrome/管理员终端 UIPI 实测与虚拟声卡 WASAPI 端到端音频回放），可临时按小时租用一台云端 Windows 10 实例并安装免费 VB-Cable 虚拟声卡完成实机抽检。

---

## 9. 交由实施阶段决定的细节（Left to the Builder）

以下实现细节不影响上述产品边界与架构约束，交由后续分阶段计划与编码阶段按实际依赖版本敲定：
- `windows`、`ort`、`rusqlite`、`zip`、`sha2`、`serde` 等 Rust crate 的具体精确小版本号锁死（在 Phase 0 跑通 `windows-latest` MSVC 构建后写入 `Cargo.lock`）。
- Direct2D 悬浮胶囊动画缓动曲线、阴影模糊半径与 5 板块设置页具体像素间距（视觉色板与排版对齐 macOS 已有 Retina 截图）。
- `models-manifest.json` 中 Windows ONNX 档位模型的最终上游镜像 URL 与实测 SHA-256 摘要（在 Phase 4 实测中文/中英混说 CER 与延迟后固化）。
- 收尾安装包形态选择：单目录绿色便携 `.zip`（默认优先）或免 UAC 用户态 Inno Setup / WiX 安装器。
- 开发机本地环境衔接：由于当前 Mac 本机未安装 `rustc`/`cargo`，跨平台 Rust 核心测试可在安装 `rustup` 或通过 GitHub Actions `windows-latest`（及 Linux CI）自动执行。
