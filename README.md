# VoiceInput

VoiceInput 是一款桌面语音输入与浏览器操作助手。在 Mac 上按快捷键说话，应用会在设备上转写，再把文字填入当前的编辑器、聊天窗口或文档。配套浏览器扩展可把语音或文字指令交给通过本机 MCP 连接的 Agent，例如搜索页面、读取内容或点击按钮。

![VoiceInput 在 macOS 上的录音、处理与完成状态](docs/superpowers/reports/assets/01-dynamic-island-states.png)

## 下载 Preview

从 [GitHub Preview](https://github.com/AmatsuZero/VoiceInput/releases/tag/preview) 下载对应的 ZIP。桌面包用于预览，未做正式发布签名。发布页提供 `SHA256SUMS.txt`，可用于核对下载文件。

| 想体验什么 | 下载文件 | 适用范围 |
| --- | --- | --- |
| macOS 语音输入 | `VoiceInput-macOS-arm64-unsigned.zip` | Apple Silicon，macOS 26 或更高版本 |
| Windows 桌面原型 | `VoiceInput-Windows-x64-unsigned.zip` | Windows 10/11 x64。可体验托盘、录音流程和本地 MCP 框架，真实语音识别仍待接入 |
| Chrome 或 Edge 扩展 | `VoiceInput-Chrome-Edge-Extension.zip` | 解压后在扩展管理页打开开发者模式，加载解压目录 |
| Firefox 扩展 | `VoiceInput-Firefox-Extension.zip` | 在 `about:debugging` 临时加载解压目录中的 `manifest.json` |
| Safari 扩展 | `VoiceInput-Safari-Extension-macOS-unsigned.zip` | macOS Safari Web Extension 包装应用。`VoiceInput-Safari-Extension-MV3.zip` 提供开发用的扩展资源 |
| Windows 浏览器桥接 | `VoiceInput-BrowserBridge-Windows.zip` | amd64 和 arm64 的 Bridge，以及 Native Messaging 清单 |

在 macOS 上解压并启动 `VoiceInput.app`，跟随首次运行引导授予麦克风和所需的语音识别权限，再在任意文本框试用默认快捷键 `⌥ Space`。需要直接填入文字时可授予辅助功能权限，也可使用剪贴板粘贴。系统若提示缺少语音资产，可在引导中下载。

浏览器扩展需要本机 BrowserBridge 配对，并通过 MCP 连接 Agent。如果手上的预览包没有附带 BrowserBridge，可按下方步骤单独构建。页面操作受标签页范围和站点规则约束，提交表单等高风险操作会暂停等待确认。加载和连接方式见[扩展文档](BrowserExtension/README.md)及 [Bridge 接入文档](BrowserBridge/INTEGRATION.md)。

## 从源码构建

以下命令从仓库根目录运行。用 `make doctor` 查看模块所需工具链和本机版本。

### macOS App

使用 Apple Silicon、Xcode 27.3 和 XcodeGen。包含应用控制面板的版本还需要 Go 1.26、Node.js 24 和 pnpm 12。构建路径保持在当前 checkout 内，便于多个 worktree 并行使用。

```bash
if [ -f pnpm-workspace.yaml ]; then
  pnpm install --frozen-lockfile
fi
xcodegen generate --spec project.yml
xcodebuild -project VoiceInput.xcodeproj -scheme VoiceInput \
  -configuration Debug -destination 'platform=macOS,arch=arm64' \
  -derivedDataPath "$PWD/DerivedData" \
  -clonedSourcePackagesDirPath "$PWD/DerivedData/SourcePackages" \
  CONFIGURATION_BUILD_DIR="$PWD/build/local-products" \
  CODE_SIGNING_ALLOWED=NO build
swift test --package-path Packages/VoiceInputCore
```

构建产物位于 `build/local-products/VoiceInput.app`。

### 浏览器扩展与 Bridge

扩展使用 Node.js 24 和 pnpm 12。Bridge 使用 Go 1.26。

```bash
pnpm --dir BrowserExtension install --frozen-lockfile
pnpm --dir BrowserExtension typecheck
pnpm --dir BrowserExtension test
pnpm --dir BrowserExtension build:all
make -C BrowserBridge test-race
make -C BrowserBridge build-darwin build-windows build-linux
```

扩展产物位于 `BrowserExtension/dist/`，Bridge 二进制位于 `BrowserBridge/dist/`。

### Windows 原型

在 Windows x64 上使用 Rust stable 和 MSVC 工具链。

```powershell
cd Windows
cargo build --locked --release --workspace --target x86_64-pc-windows-msvc
cargo test --locked --workspace --target x86_64-pc-windows-msvc
```

产物位于 `Windows/target/x86_64-pc-windows-msvc/release/`。

#### Windows 开发与验收状态

- **从源码构建**后，可通过本地 MCP 的 `transcribe_audio_file` 在 Windows x64 上用 SenseVoice Small int8 和 ONNX Runtime 1.20.1 CPU 转写 WAV。推理在本机运行。公开 Preview 按其发布提交提供功能，以发布说明为准。
- **待实体 Windows 设备验收**包括物理麦克风采集、蓝牙耳机切换、不同应用和权限级别下的文字输入，以及从快捷键录音到文字上屏。实时听写转写仍待接入。
- **WAV 验证**使用固定版本的公开中英文人声样本，在 Windows CI 上校验转写结果、缺失或损坏资产的处理，以及原生发布包体积。

1. 将 [SenseVoice 固定版本](https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/tree/2365baeacb507f821a0c8120fcee3d484dba7a07) 的 `model.int8.onnx`、`tokens.txt` 放入 `%LOCALAPPDATA%\VoiceInput\Models\onnx-sensevoice-small-int8\`。
2. 从 [ONNX Runtime 1.20.1 Windows x64 CPU 包](https://github.com/microsoft/onnxruntime/releases/tag/v1.20.1) 中将 `lib\onnxruntime.dll` 放入 `%LOCALAPPDATA%\VoiceInput\Runtime\`。系统需要 Microsoft Visual C++ x64 运行库。
3. 在 `%LOCALAPPDATA%\VoiceInput\config.json` 中设置 `"localMcpEnabled": true`。首次配置可直接写入 `{"localMcpEnabled":true}`。此开关默认关闭。
4. 启动 `VoiceInput.exe`，将 `voiceinput-mcp.exe` 配置为 MCP 客户端的本地 stdio 服务。调用 `transcribe_audio_file` 时，在 `file_path` 中传入 WAV 的本地路径。每个文件最多 10 分钟且不超过 100 MB。

已完成的 Windows 验证和待验收范围见 [Windows MVP 验证报告](docs/windows-mvp-verification-report.md)。

## 仓库结构

| 路径 | 职责 |
| --- | --- |
| [`App/`](App/) | macOS App、快捷键、录音界面和系统权限 |
| [`Packages/VoiceInputCore/`](Packages/VoiceInputCore/) | 音频处理、转写会话、文本润色和本地 MCP 协议 |
| [`MCPBridge/`](MCPBridge/) | 桌面听写的 MCP 命令行入口 |
| [`BrowserExtension/`](BrowserExtension/) | Chrome/Edge、Firefox 和 Safari 共用的扩展代码 |
| [`BrowserBridge/`](BrowserBridge/) | 浏览器配对、操作授权和本地 MCP 桥接 |
| [`Windows/`](Windows/) | Windows 原生客户端与 Rust 核心 |
| [`openspec/`](openspec/) | 功能规格和进行中的设计变更 |

贡献前请阅读 [AGENTS.md](AGENTS.md)，并运行 `make preflight` 检查当前变更。
