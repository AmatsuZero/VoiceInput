# VoiceInput macOS 性能基准实测报告（Release `-O`）

**采集时间**：2026-12-27  
**实测硬件**：Apple M5 Pro · 48 GB 统一内存 · macOS 27.3.1（`arm64`）  
**工具链与构建配置**：Xcode 27.3 · Swift 6.4.4 · `Release (-O)`  
**原始数据文件**：`/Users/daubert/VoiceInput/docs/superpowers/reports/benchmark-results.json`

---

## 1. 可直接复用的核心对外宣传亮点

在向外部用户、技术社区或投资人展示 VoiceInput 的「原生、轻量、隐私、极速」定位时，可直接引用以下经本地 Xcode `XCTest`（Release 模式）实测验证的数据（均标注了精确测试条件）：

1. **4.5 MB 极轻原生安装包，后台常驻不到 70 MB**：纯 Swift + AppKit 原生构建，`VoiceInput.app` Release 全量应用包仅 **4.5 MB**（主程序 `3.4 MB` + 内置 `voiceinput-mcp` 桥接程序 `1.1 MB`），原生 UI 进程实测常驻 **69.8 MB**，相比常见 Electron / Chromium 封装桌面客户端（通常 `250–400 MB`）减少约 **78%** 内存占用。
2. **18,193× 实时纯 C 环境降噪与抗幻觉**：处理 **60 秒 16 kHz 连续音频（6,000 帧）** 的纯 C 降噪与 VAD 门限仅需 **3.30 ms**（平均每 10 ms 音频帧 `0.55 µs`，`RTF = 0.000055`），同时 100% 拦截白噪、空调/风扇、机械键盘、低频轰鸣与底噪 5 类纯噪音。
3. **亚毫秒级本地文本后处理与 Agent MCP 通信**：200 轮中英混排口语书面化润色与个人词库替换实测 **`P50 = 0.026 ms`、`P95 = 0.060 ms`**（吞吐 `32,798 条/秒`，词库命中率 `100%`）；本地 `0600` Unix Domain Socket MCP JSON-RPC 2.0 往返 **`P50 = 0.066 ms`、`P95 = 0.123 ms`**（吞吐 `15,775 req/s`）。
4. **高压零丢包、零内存泄漏、零隐私泄漏**：连续 50 轮听写压测并在第 25 轮注入 `.critical` 系统内存高压，自动触发 MLX 权重卸载并无感降级规则润色，达成 **50/50 零丢包**、50 轮累计内存增量仅 **+0.33 MB**；1,000 条滚动诊断日志写入实测 **0 Bytes 明文泄漏**。

---

## 2. 核心实测图表（2× Retina）

![VoiceInput 核心管线微秒级延迟与吞吐实测](/Users/daubert/VoiceInput/docs/superpowers/reports/assets/08-benchmark-latency-throughput.png)

![50 轮连续听写与内存高压稳定性及 Electron 内存对比](/Users/daubert/VoiceInput/docs/superpowers/reports/assets/09-benchmark-memory-stability.png)

![Xcode XCTest 性能基准验收总览（Clock / CPU / Memory）](/Users/daubert/VoiceInput/docs/superpowers/reports/assets/10-benchmark-xcode-xctest-summary.png)

---

## 3. Xcode `XCTest` 官方性能指标明细（5 次迭代均值）

通过 `VoiceInputPerformanceTests` 使用官方 `measure(metrics: [XCTClockMetric(), XCTCPUMetric(), XCTMemoryMetric()])` 在 Release 模式下实跑采集：

| XCTest 用例 | 测试负载 | Clock 均值（RSD） | CPU 时间均值 | 退休指令数（kI） | 物理内存净增量 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `testPerf_01_RNNoiseAndVAD_60sContinuousAudio` | 60 秒 16kHz 连续音频（6,000 帧） | `3.23 ms`（`2.19%`） | `3.48 ms` | `53,288.8 kI` | `6.55 kB` |
| `testPerf_02_PostProcessingAndDictionary_200Utterances` | 200 条中英混排润色与词库替换 | `6.89 ms`（`18.76%`） | `6.96 ms` | `130,283.6 kI` | `29.49 kB` |
| `testPerf_03_SQLiteWAL_500WritesAnd100Queries` | 500 次 SQLite WAL 写入 + 100 次检索 | `18.69 ms`（`1.34%`） | `15.96 ms` | `270,751.2 kI` | `13.11 kB` |
| `testPerf_04_PrivacyRedactorAndDiagnostics_1000LogEvents` | 1,000 条含敏感哨兵的 JSONL 脱敏日志 | `85.56 ms`（`2.01%`） | `84.8 ms` | — | `22.94 kB` |
| `testPerf_05_MCPUnixSocket_100JSONRPCRoundTrips` | 100 次真实 `0600` Unix Socket 往返 | `5.41 ms`（`1.44%`） | `5.65 ms` | `107,529.5 kI` | `85.20 kB` |

---

## 4. 关键分位数延迟与吞吐明细

| 核心模块 | 迭代次数 | P50 | P95 | P99 | Max | 吞吐 / 核心指标 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 纯 C 降噪 + VAD（单 10 ms 帧） | 6,000 帧 × 5 轮 | `0.00055 ms` | — | — | — | `18,193×` 实时速度，`RTF = 0.000055` |
| 中英混排后处理 + 个人词库 | 200 条 | `0.026 ms` | `0.060 ms` | `0.071 ms` | `0.092 ms` | `32,798 条/秒`，词库命中 `100%` |
| SQLite WAL 历史写入 | 500 次 | `0.020 ms` | `0.033 ms` | — | — | `36,165 writes/s` |
| SQLite WAL 历史检索（20 条） | 100 次 | `0.023 ms` | `0.028 ms` | — | — | 索引查询零卡顿 |
| 隐私脱敏滚动诊断日志 | 1,000 条 | `0.088 ms`（均值） | — | — | — | `0 Bytes` 明文泄漏 |
| 本地 `0600` MCP Unix Socket | 100 轮 | `0.066 ms` | `0.123 ms` | `0.156 ms` | `0.253 ms` | `15,775 req/s` |
| 50 轮连续听写 + `.critical` 高压 | 50 轮 | 基线 `47.45 MB` | 峰值 `47.78 MB` | 增量 `+0.33 MB` | 丢包 `0/50` | MLX 自动卸载 `1` 次，无感降级成功 |

---

## 5. 测试口径说明与复现命令

- **口径说明**：本轮基准测量聚焦 VoiceInput 核心自研管线（纯 C 降噪与 VAD、中英混排后处理与词库、SQLite WAL 存储、隐私脱敏日志、本地 `0600` MCP 通信、50 轮会话状态机与内存高压自动降级）；端到端真实语音识别（ASR）首字延迟与词错率（WER）取决于具体挂载的离线模型（macOS 27 原生 `SpeechAnalyzer` 或后续下载的 MLX `Qwen3-ASR` 4-bit 权重），将在 v1.x 真机语音样本集评测中单独补充对照表。
- **一键复现命令**：
```bash
xcodebuild test \
  -project VoiceInput.xcodeproj \
  -scheme VoiceInput \
  -configuration Release \
  -destination 'platform=macOS,arch=arm64' \
  -derivedDataPath DerivedData
```
