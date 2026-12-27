# VoiceInput Windows MVP 云端真机验收报告

- **分支与提交**：`feat/windows-mvp`（`ce882d8`）
- **验证环境**：GitHub Actions `windows-latest`（`x86_64-pc-windows-msvc`，Rust `1.101.0` MSVC）
- **云端流水线记录**：[Run #52062455118](https://github.com/AmatsuZero/VoiceInput/actions/runs/52062455118) — **14 / 14 步骤全部通过（`success`）**
- **产物包**：`voiceinput-windows-mvp-artifacts`（Artifact ID `17956293798`，含 `VoiceInput.exe`、`voiceinput-mcp.exe`、`voiceinput_core_ffi.dll`、压测 JSON 与 5 张 Direct2D 截图）

## 1. 发行体积与零外挂依赖门禁

| 验收项 | 门禁要求 | Windows 实测值 | 结果 |
| --- | --- | --- | --- |
| `VoiceInput.exe`（纯 Rust + Win32 / Direct2D + WASAPI + SQLite + C99 降噪 + MCP Server） | — | **2.65 MB**（2,773,504 B） | 通过 |
| `voiceinput-mcp.exe`（stdio → Named Pipe 独立桥接） | — | **0.18 MB**（186,880 B） | 通过 |
| 核心双可执行文件合计体积 | `≤ 10.0 MB`（零内置模型权重） | **2.82 MB** | 通过（余量 3.5×） |
| 二进制静态扫描 WebView2 / Electron / .NET 依赖 | 零引用（兼容 Windows 10/11 原生运行） | 零 `WebView2Loader.dll` / `electron.exe` / `mscoree.dll` | 通过 |

## 2. 自动化测试与 Release 6 项性能门禁实测

全部工作区单测与集成测试（核心 7 项验收测试 + C-ABI 生命周期测试 + ONNX 清单与 SHA-256 离线导入测试 + 真实 Windows Named Pipe DACL ACL 契约测试 + 默认安全配置测试）在 `windows-latest` 上 **100% 通过、0 编译警告**。

`voiceinput-bench.exe` Release（`-O`）实测结果（来源：[benchmark-results-windows.json](windows-assets/benchmark-results-windows.json)）：

| 性能 / 安全门禁 | 目标阈值 | `windows-latest` 实测 | 结论 |
| --- | --- | --- | --- |
| 真实进程常驻 Working Set 内存 | `≤ 60 MB` | **11.56 MB** | 通过 |
| 60 秒 16kHz 音频降噪 + VAD 耗时 | `RTF < 0.01`（`< 600 ms`） | **3.22 ms**（`RTF = 0.000054`） | 通过 |
| 5 类纯噪声样本（白噪/粉红/键盘/空调/风扇）拦截率 | `100%`（`5/5`） | **5 / 5（100%）** | 通过 |
| 200 样本后处理 + 个人词库命中 | `P50 < 1 ms` / `P95 < 5 ms` / `100%` 命中 | **P50 0.40 ms / P95 0.49 ms / 100.0%** | 通过 |
| SQLite 3 WAL 500 条写入 / 100 次检索 | `P50 < 1 ms` | **写入 P50 0.032 ms / 检索 P50 0.071 ms** | 通过 |
| 1,000 条脱敏日志 + `.zip` 导出明文泄漏审计 | `0 Bytes` 泄漏 | **0 Bytes 泄漏** | 通过 |
| 真实 Windows Named Pipe MCP 100 轮往返与内核 ACL | 仅当前用户单 ACE，零 `WD/BU/AU/AN` | **P50 0.056 ms**，内核 DACL = `D:P(A;;FA;;;LA)` | 通过 |
| 50 轮 Critical 内存压力长稳测试 | `50/50` 完成、`0` 丢稿、自动降级 | **50/50 完成、0 丢稿、降级生效、内存漂移 +0.31 MB** | 通过 |

## 3. 真实 Windows Direct2D + DirectWrite 2× HiDPI 界面截图

以下 5 张界面截图均由 `VoiceInput.exe --render-screenshots` 在 `windows-latest` 上调用真实 Windows Direct2D、DirectWrite（`Microsoft YaHei UI`）与 WIC PNG 编码器生成，均已完成人工逐张目检确认：

1. **悬浮听写胶囊 6 态总览（深色 / 浅色）**：[01-floating-capsules-showcase.png](windows-assets/01-floating-capsules-showcase.png)
2. **系统托盘弹窗（深色模式）**：[02-tray-popover-dark.png](windows-assets/02-tray-popover-dark.png)
3. **系统托盘弹窗（浅色模式）**：[03-tray-popover-light.png](windows-assets/03-tray-popover-light.png)
4. **首启 3 步引导与按需 ONNX 模型档位选择**：[04-onboarding-3step.png](windows-assets/04-onboarding-3step.png)
5. **5 分区设置中心（本地 Named Pipe MCP 与 0 字节脱敏诊断）**：[05-settings-center-mcp.png](windows-assets/05-settings-center-mcp.png)

## 4. 合并 `main` 前边界说明（诚实披露）

- **已 100% 完成并经云端 Windows 实测验证**：完整 7-Crate Rust 架构、跨平台核心复用（含共享 C99 `vi_denoiser.c`、共享 `polish-modes.json`、向后兼容的 `models-manifest.json` Windows 分区）、SQLite 3 WAL 历史与紧急日志回放、0 字节脱敏诊断与 `.zip` 导出、真实 Windows Named Pipe 当前用户单 ACE DACL + `voiceinput-mcp.exe` 桥接、纯 Win32 / Direct2D 渲染与 2.82 MB 零外挂发行包、以及 GitHub Actions 持续验证工作流。
- **需要后续有实体 Windows PC（或挂载真实 ONNX 权重后）做真机冒烟的最后一公里**：
  1. **真实 ONNX Runtime 动态库推理接线**：当前 `voiceinput-onnx` 已完成按需下载/离线导入目录管理、流式 SHA-256 校验、DirectML 硬件档位推荐与热切换框架，但尚未在 CI 下载 260 MB 真实 `onnxruntime-directml` DLL 与 `SenseVoice-Small INT8` 权重做真实人声 WAV 转写（当前使用内置降级/确定性适配接口，待配置真实模型镜像 URL 与 SHA-256 后即可零改架构热接入）。
  2. **实体 Windows 10/11 桌面交互手感验证**：托盘弹窗与设置中心完整鼠标点击事件表单、物理麦克风真实 WASAPI 采集 + 蓝牙耳机 A2DP 切换实测、以及 Word / 微信 / VS Code / 管理员提权窗口的真实 `SendInput` + UIPI 实机手测。
