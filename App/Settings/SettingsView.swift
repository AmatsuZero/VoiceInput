import AppKit
import Carbon
import SwiftUI
import VoiceInputCore

public struct SettingsView: View {
    @ObservedObject var controller: AppController
    @State var selectedTab: Int

    private let tabs: [(index: Int, title: String, icon: String)] = [
        (0, "快捷键", "command"),
        (1, "音频与麦克风", "mic.fill"),
        (2, "润色与词库", "text.badge.checkmark"),
        (3, "本地模型与内存", "cpu"),
        (4, "权限、诊断与 MCP", "shield.lefthalf.filled")
    ]

    public init(controller: AppController, initialTab: Int = 0) {
        self.controller = controller
        self._selectedTab = State(initialValue: initialTab)
    }

    public var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                ForEach(tabs, id: \.index) { tab in
                    let active = selectedTab == tab.index
                    Button {
                        selectedTab = tab.index
                    } label: {
                        VStack(spacing: 4) {
                            Image(systemName: tab.icon)
                                .font(.system(size: 16, weight: active ? .semibold : .regular))
                            Text(tab.title)
                                .font(.system(size: 11, weight: active ? .semibold : .regular))
                        }
                        .foregroundStyle(active ? Color.accentColor : Color.secondary)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 8)
                        .background(
                            active ? Color.accentColor.opacity(0.12) : Color.clear,
                            in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                        )
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(Color(nsColor: .windowBackgroundColor))

            Divider()

            Group {
                switch selectedTab {
                case 0: HotkeySettingsTab(controller: controller)
                case 1: AudioMicSettingsTab(controller: controller)
                case 2: PolishDictionaryTab(controller: controller)
                case 3: ModelsMemoryTab(controller: controller)
                default: PermissionsDiagnosticsMCPTab(controller: controller)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(Color(nsColor: .windowBackgroundColor))
        .frame(width: 740, height: 620)
    }
}

// MARK: - Tab 1: Hotkeys & 4-Layer Conflict Detection

private struct HotkeySettingsTab: View {
    @ObservedObject var controller: AppController
    @State private var isRecordingHotkey = false
    @State private var statusMessage: String?
    @State private var statusIsError = false
    @State private var probeStatus: String?
    @State private var keyMonitor: Any?

    var body: some View {
        Form {
            Section("全局呼出热键（无需输入监控权限）") {
                HStack(spacing: 14) {
                    Button {
                        toggleRecorder()
                    } label: {
                        HStack {
                            Image(systemName: isRecordingHotkey ? "record.circle" : "keyboard")
                                .foregroundStyle(isRecordingHotkey ? .red : .accentColor)
                            Text(isRecordingHotkey ? "请直接按下新的组合键..." : controller.hotkeyAdapter.currentCombo.displayLabel)
                                .font(.system(size: 14, weight: .semibold, design: .monospaced))
                        }
                        .frame(minWidth: 210)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 8)
                        .background(
                            RoundedRectangle(cornerRadius: 8)
                                .strokeBorder(isRecordingHotkey ? Color.red : Color.accentColor.opacity(0.6), lineWidth: 1.5)
                        )
                    }
                    .buttonStyle(.plain)

                    Button("试按一次验证") {
                        probeStatus = "请在 4 秒内按下 \(controller.hotkeyAdapter.currentCombo.displayLabel)..."
                        controller.hotkeyAdapter.onVerificationPassed = { combo in
                            probeStatus = "验证成功！系统已稳定收到 \(combo.displayLabel)"
                        }
                        controller.hotkeyAdapter.beginVerificationProbe(timeoutSeconds: 4.0) {
                            probeStatus = "4 秒内未收到按键，可能被 Raycast / 输入法等第三方应用拦截，建议一键切换推荐组合键。"
                        }
                    }
                    .buttonStyle(.bordered)
                }

                if let msg = statusMessage {
                    Label(msg, systemImage: statusIsError ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(statusIsError ? .orange : .green)
                }

                if let probe = probeStatus {
                    Text(probe)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                HStack(spacing: 8) {
                    Text("无冲突推荐组合：")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    ForEach(HotkeyCombo.fallbackPresets, id: \.displayLabel) { preset in
                        Button(preset.displayLabel) {
                            applyNewCombo(preset)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
            }

            Section("触发与取消手势") {
                Picker("触发方式", selection: Binding(
                    get: { controller.hotkeyAdapter.triggerMode },
                    set: { controller.hotkeyAdapter.triggerMode = $0 }
                )) {
                    Text("智能混合（短按开关 / 长按 ≥0.35s 松手即插）").tag(HotkeyTriggerMode.hybrid)
                    Text("始终按住说话（Push-to-Talk）").tag(HotkeyTriggerMode.pushToTalk)
                    Text("始终点按开关（Toggle）").tag(HotkeyTriggerMode.toggle)
                }

                Picker("取消录音手势", selection: Binding(
                    get: { controller.hotkeyAdapter.cancelGesture },
                    set: { controller.hotkeyAdapter.cancelGesture = $0 }
                )) {
                    Text("双击 Esc（推荐，防编辑器误触）").tag(CancelGestureMode.doubleEsc)
                    Text("单击 Esc").tag(CancelGestureMode.singleEsc)
                    Text("关闭 Esc 取消").tag(CancelGestureMode.disabled)
                }
            }
        }
        .formStyle(.grouped)
        .onDisappear { stopRecorder() }
    }

    private func toggleRecorder() {
        if isRecordingHotkey {
            stopRecorder()
        } else {
            isRecordingHotkey = true
            statusMessage = nil
            keyMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
                let mods = cocoaToCarbonModifiers(event.modifierFlags)
                let label = formatComboLabel(keyCode: UInt32(event.keyCode), flags: event.modifierFlags, chars: event.charactersIgnoringModifiers)
                let combo = HotkeyCombo(keyCode: UInt32(event.keyCode), carbonModifiers: mods, displayLabel: label)
                stopRecorder()
                applyNewCombo(combo)
                return nil
            }
        }
    }

    private func stopRecorder() {
        isRecordingHotkey = false
        if let m = keyMonitor {
            NSEvent.removeMonitor(m)
            keyMonitor = nil
        }
    }

    private func applyNewCombo(_ combo: HotkeyCombo) {
        let result = controller.hotkeyAdapter.applyCombo(combo)
        switch result {
        case .valid:
            statusIsError = false
            statusMessage = "已绑定 \(combo.displayLabel)，未发现系统保留快捷键冲突。"
        case .dangerousKey(let reason):
            statusIsError = true
            statusMessage = reason
        case .systemConflict(let owner):
            statusIsError = true
            statusMessage = "与 macOS 系统快捷键冲突：\(owner)，请更换或点选下方推荐组合。"
        case .registrationFailed(let reason):
            statusIsError = true
            statusMessage = reason
        }
    }

    private func cocoaToCarbonModifiers(_ flags: NSEvent.ModifierFlags) -> UInt32 {
        var mask: UInt32 = 0
        if flags.contains(.command) { mask |= UInt32(cmdKey) }
        if flags.contains(.option) { mask |= UInt32(optionKey) }
        if flags.contains(.control) { mask |= UInt32(controlKey) }
        if flags.contains(.shift) { mask |= UInt32(shiftKey) }
        return mask
    }

    private func formatComboLabel(keyCode: UInt32, flags: NSEvent.ModifierFlags, chars: String?) -> String {
        var parts: [String] = []
        if flags.contains(.control) { parts.append("⌃") }
        if flags.contains(.option) { parts.append("⌥") }
        if flags.contains(.shift) { parts.append("⇧") }
        if flags.contains(.command) { parts.append("⌘") }
        if keyCode == UInt32(kVK_Space) {
            parts.append("Space")
        } else if let c = chars?.uppercased(), !c.isEmpty {
            parts.append(c)
        } else {
            parts.append("Key(\(keyCode))")
        }
        return parts.joined(separator: " ")
    }
}

// MARK: - Tab 2: Audio & Microphone Selection

private struct AudioMicSettingsTab: View {
    @ObservedObject var controller: AppController

    var body: some View {
        Form {
            Section("指定语音输入设备（按 CoreAudio DeviceUID 精准绑定）") {
                HStack {
                    Text("当前生效设备：\(controller.audioDeviceManager.activeDeviceName)")
                        .font(.callout.weight(.medium))
                    Spacer()
                    Button("刷新设备列表") {
                        controller.audioDeviceManager.refreshDevices()
                    }
                    .controlSize(.small)
                }

                VStack(alignment: .leading, spacing: 6) {
                    deviceRow(
                        uid: nil,
                        name: "跟随系统默认麦克风",
                        badge: "系统默认",
                        tip: "自动跟随 macOS「系统设置 → 声音 → 输入」切换",
                        isBluetooth: false
                    )
                    ForEach(controller.audioDeviceManager.inputDevices) { device in
                        deviceRow(
                            uid: device.uid,
                            name: device.name,
                            badge: device.transportLabel,
                            tip: device.isBuiltIn
                                ? "推荐：戴 AirPods 听音乐时固定 Mac 内置麦，不会触发蓝牙通话低音质"
                                : (device.isBluetooth ? "注意：启用蓝牙麦克风时 macOS 可能将耳机切到 HFP 低音质模式" : "外接专业输入设备"),
                            isBluetooth: device.isBluetooth
                        )
                    }
                }

                Toggle("指定设备断开时自动回退到 Mac 内置麦克风", isOn: Binding(
                    get: { controller.audioDeviceManager.autoFallbackToBuiltIn },
                    set: { controller.audioDeviceManager.setAutoFallback($0) }
                ))
            }
            .id(controller.audioDeviceManager.activeDeviceName)

            Section("实时麦克风试音与环境降噪") {
                HStack(spacing: 12) {
                    Button(controller.isMicTesting ? "停止试音" : "测试当前麦克风") {
                        controller.toggleMicTest()
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(controller.isMicTesting ? .red : .accentColor)

                    GeometryReader { geo in
                        ZStack(alignment: .leading) {
                            Capsule().fill(Color.primary.opacity(0.08))
                            Capsule()
                                .fill(LinearGradient(colors: [.green, .mint, .orange], startPoint: .leading, endPoint: .trailing))
                                .frame(width: max(4, geo.size.width * CGFloat(controller.micTestLevel)))
                                .animation(.linear(duration: 0.06), value: controller.micTestLevel)
                        }
                    }
                    .frame(height: 12)
                }

                Picker("本地环境降噪 (RNNoise / 谱减)", selection: $controller.denoiseMode) {
                    Text("自动（静音/噪底自动净化，系统语音突显开启时自动让路）").tag(DenoiseMode.auto)
                    Text("强力降噪（始终开启本地降噪）").tag(DenoiseMode.strong)
                    Text("关闭（保留原始人声）").tag(DenoiseMode.off)
                }

                HStack {
                    Text("macOS 系统「语音突显」检测")
                    Spacer()
                    Text(AudioDeviceManager.isSystemVoiceIsolationActive() ? "已开启（自动避免双重降噪）" : "未开启")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .formStyle(.grouped)
        .onAppear {
            controller.audioDeviceManager.refreshDevices()
        }
    }

    private func deviceRow(uid: String?, name: String, badge: String, tip: String, isBluetooth: Bool) -> some View {
        let selected = controller.audioDeviceManager.preferredDeviceUID == uid
        return Button {
            controller.audioDeviceManager.selectDevice(uid: uid)
            if controller.isMicTesting {
                controller.stopMicTest()
                controller.startMicTest()
            }
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: selected ? "largecircle.fill.circle" : "circle")
                    .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(name).font(.system(size: 13, weight: selected ? .semibold : .regular))
                        Text(badge)
                            .font(.system(size: 10, weight: .medium))
                            .padding(.horizontal, 6)
                            .padding(.vertical, 1.5)
                            .background((isBluetooth ? Color.orange : Color.accentColor).opacity(0.14), in: Capsule())
                            .foregroundStyle(isBluetooth ? .orange : Color.accentColor)
                    }
                    Text(tip)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
                Spacer()
            }
            .padding(8)
            .background(selected ? Color.accentColor.opacity(0.08) : Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Tab 3: Polish Modes & Personal Dictionary

private struct PolishDictionaryTab: View {
    @ObservedObject var controller: AppController
    @State private var spokenInput = ""
    @State private var canonicalInput = ""

    var body: some View {
        Form {
            Section("书面润色策略") {
                Picker("默认润色档位", selection: Binding(
                    get: { controller.snapshot.polishMode },
                    set: { controller.setPolishMode($0) }
                )) {
                    ForEach(PolishMode.allCases, id: \.self) { mode in
                        Text("\(mode.displayName)（\(mode.shortBadge)）").tag(mode)
                    }
                }
                .pickerStyle(.segmented)

                Toggle("按应用记住上次选择的润色档位（如微信用轻度、Notion 用书面）", isOn: $controller.rememberModePerApp)
            }

            Section("个人专有名词词库（本地纠错）") {
                HStack(spacing: 8) {
                    TextField("常见误识/别名（逗号分隔，如 可劳德,克劳德）", text: $spokenInput)
                    TextField("标准词（如 Claude）", text: $canonicalInput)
                        .frame(width: 160)
                    Button("添加") {
                        controller.addDictionaryEntry(spoken: spokenInput, canonical: canonicalInput)
                        spokenInput = ""
                        canonicalInput = ""
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(canonicalInput.trimmingCharacters(in: .whitespaces).isEmpty)
                }

                if controller.dictionaryEntries.isEmpty {
                    Text("尚未添加个人词条。添加人名、产品名或技术术语后，本地后处理管线会自动纠正同音错字。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(controller.dictionaryEntries) { entry in
                        HStack {
                            Text(entry.term).font(.system(size: 13, weight: .semibold))
                            if !entry.aliases.isEmpty {
                                Text("← \(entry.aliases.joined(separator: " / "))")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button(role: .destructive) {
                                controller.deleteDictionaryEntry(term: entry.term)
                            } label: {
                                Image(systemName: "trash")
                            }
                            .buttonStyle(.borderless)
                        }
                    }
                }
            }

            Section("方言与口音说明（v1.x 路线图）") {
                Text("MVP 优先保证普通话与中英混说的高准确率；带浓重地方口音/方言的识别增强已记入后续本地 MLX Qwen3-ASR / SenseVoice 模型迭代路线，并支持完全离线更新。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
    }
}

// MARK: - Tab 4: Local Models & Memory Budget Guard

private struct ModelsMemoryTab: View {
    @ObservedObject var controller: AppController
    @State private var footprintMB: Double = MemoryBudgetGuard.currentProcessFootprintMB()

    var body: some View {
        Form {
            Section("实时内存守护（杜绝大模型抢占导致录音失败）") {
                HStack {
                    VStack(alignment: .leading, spacing: 3) {
                        Text("本机统一内存：\(String(format: "%.0f", Double(controller.memoryGuard.physicalMemoryBytes) / 1_073_741_824.0)) GB")
                            .font(.callout.weight(.semibold))
                        Text("推荐档位：\(controller.memoryGuard.recommendedTier.rawValue) · 当前压力：\(controller.memoryGuard.pressureLevel.rawValue)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    VStack(alignment: .trailing, spacing: 3) {
                        Text(String(format: "%.1f MB", footprintMB))
                            .font(.system(size: 16, weight: .bold, design: .monospaced))
                            .foregroundStyle(.green)
                        Text("当前进程内存")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                }
                Text("系统内存压力升高时，MemoryBudgetGuard 会优先保住核心录音采集管线，自动将本地 LLM 润色降级至极轻规则引擎并在空闲 5 分钟后自动卸载权重。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Section("离线语音识别引擎 (ASR)") {
                Picker("识别引擎", selection: $controller.selectedASRBackendId) {
                    Text("macOS 27 原生 SpeechAnalyzer（零下载 · 极速推荐）").tag("apple-speech-analyzer")
                    Text("MLX 本地 Qwen3-ASR-0.6B-4bit（未安装权重时自动回退原生）").tag("mlx-qwen3-asr-0.6b-4bit")
                }

                HStack {
                    Text("系统中文语音资产状态")
                    Spacer()
                    if controller.nativeAssetState == .downloadable {
                        Button("下载离线包") { controller.downloadNativeSpeechAsset() }
                            .controlSize(.small)
                    } else {
                        Text(controller.nativeAssetState == .installed ? "已安装就绪" : "\(controller.nativeAssetState)")
                            .font(.caption)
                            .foregroundStyle(.green)
                    }
                }
            }

            Section("离线书面润色引擎 (Polisher)") {
                Picker("润色引擎", selection: $controller.selectedPolisherBackendId) {
                    Text("内置零延迟规则引擎（< 2ms · 极低内存）").tag("rule-based-v1")
                    Text("macOS 原生 Apple FoundationModels（零下载 · \(AppleFoundationModelPolisher.isAvailableOnThisMac ? "本机可用" : "当前不可用，将回退规则")）").tag("apple-foundation-models")
                    Text("MLX 本地 Qwen3-1.7B-4bit（未安装权重时自动回退规则）").tag("mlx-qwen3-1.7b-4bit")
                }

                let ramGB = Int(Double(controller.memoryGuard.physicalMemoryBytes) / 1_073_741_824.0)
                let tier = controller.modelRegistry.recommendedTier(physicalRAMGB: ramGB)
                HStack {
                    Text("本机推荐模型档位")
                    Spacer()
                    Text("\(tier.displayName) · 预计峰值 \(tier.estimatedPeakRAMMB) MB")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .formStyle(.grouped)
        .onAppear {
            footprintMB = MemoryBudgetGuard.currentProcessFootprintMB()
        }
    }
}

// MARK: - Tab 5: macOS 27.3 Permissions, One-Click Diagnostics Export & Local MCP

private struct PermissionsDiagnosticsMCPTab: View {
    @ObservedObject var controller: AppController
    @State private var copiedMCPConfig = false

    private var mcpBinaryPath: String {
        Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/voiceinput-mcp").path
    }

    private var mcpConfigSnippet: String {
        """
        {
          "mcpServers": {
            "voiceinput": {
              "command": "\(mcpBinaryPath)"
            }
          }
        }
        """
    }

    var body: some View {
        Form {
            Section("macOS 27.3 权限矩阵") {
                permLine("麦克风", status: controller.permissionInspector.snapshot.microphoneGranted ? "已授权" : "未授权") {
                    controller.permissionInspector.openSystemSettings(pane: "Privacy_Microphone")
                }
                permLine("系统语音识别", status: controller.permissionInspector.snapshot.speechRecognitionGranted ? "已授权" : "未授权") {
                    controller.permissionInspector.openSystemSettings(pane: "Privacy_SpeechRecognition")
                }
                permLine("辅助功能（自动插入）", status: controller.permissionInspector.snapshot.appProtectionOverrideGranted ? "已授权" : "未授权（走剪贴板降级）") {
                    controller.permissionInspector.openSystemSettings(pane: "Privacy_Accessibility")
                }
                HStack {
                    Text("System & App Protection Override")
                    Spacer()
                    Text("可选（仅向受保护系统应用注入时需要）")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }

            Section("一键导出诊断日志（严格隐私脱敏）") {
                HStack {
                    VStack(alignment: .leading, spacing: 3) {
                        Text("遇到识别异常或崩溃？一键打包发送给开发者")
                            .font(.callout.weight(.medium))
                        Text("自动包含滚动 JSONL 日志、环境快照与最近崩溃 .ips；绝不含语音、转写原文或剪贴板内容。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button {
                        controller.exportDiagnosticsZip()
                    } label: {
                        Label("导出诊断包 (.zip)", systemImage: "doc.zipper")
                    }
                    .buttonStyle(.borderedProminent)
                }

                if let url = controller.lastExportedDiagnosticsURL {
                    HStack {
                        Label("已导出：\(url.lastPathComponent)", systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundStyle(.green)
                        Spacer()
                        Button("在访达中显示") {
                            NSWorkspace.shared.activateFileViewerSelecting([url])
                        }
                        .controlSize(.small)
                    }
                }
            }

            Section("本地 MCP Server（供 Claude Code / Codex / Cursor 调用）") {
                Toggle("启用本机 MCP 服务（仅监听本机 0600 Unix Socket，默认关闭）", isOn: $controller.mcpEnabled)

                Text("安全防暗录红线：任何外部 Agent 调用 capture_dictation 时，顶部灵动岛与菜单栏声波动画将强制可见，绝不支持静默后台录音。")
                    .font(.caption)
                    .foregroundStyle(.orange)

                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("客户端配置片段（stdio Bridge）")
                            .font(.caption.weight(.semibold))
                        Spacer()
                        Button(copiedMCPConfig ? "已复制配置" : "复制 JSON") {
                            controller.copyHistoryText(mcpConfigSnippet)
                            copiedMCPConfig = true
                        }
                        .controlSize(.small)
                    }
                    Text(mcpConfigSnippet)
                        .font(.system(size: 11, design: .monospaced))
                        .textSelection(.enabled)
                        .padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 6))
                }
            }
        }
        .formStyle(.grouped)
        .onAppear {
            controller.permissionInspector.refresh()
        }
    }

    private func permLine(_ title: String, status: String, openAction: @escaping () -> Void) -> some View {
        HStack {
            Text(title)
            Spacer()
            Text(status)
                .font(.caption.weight(.semibold))
                .foregroundStyle(status == "已授权" ? .green : .orange)
            Button("去设置", action: openAction)
                .controlSize(.small)
        }
    }
}
