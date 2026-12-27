import AppKit
import AVFoundation
import Speech
import SwiftUI
import VoiceInputCore

public struct OnboardingView: View {
    @ObservedObject var controller: AppController
    let onFinish: () -> Void

    @State private var step: Int = 0
    @State private var sandboxText: String = ""

    public var body: some View {
        VStack(spacing: 0) {
            // Top step indicator
            HStack(spacing: 12) {
                stepPill(index: 0, title: "1. 本地隐私与语音")
                stepPill(index: 1, title: "2. 自动插入与热键")
                stepPill(index: 2, title: "3. 现场试说一句")
            }
            .padding(.top, 22)
            .padding(.horizontal, 28)

            Divider().padding(.top, 16)

            Group {
                switch step {
                case 0: step1PrivacyAndSpeech
                case 1: step2InsertionAndHotkey
                default: step3LiveSandbox
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .padding(28)

            Divider()

            HStack {
                if step > 0 {
                    Button("上一步") { step -= 1 }
                }
                Spacer()
                if step < 2 {
                    Button("下一步") {
                        controller.refreshLocalData()
                        step += 1
                    }
                    .buttonStyle(.borderedProminent)
                } else {
                    Button("开始使用 VoiceInput") {
                        UserDefaults.standard.set(true, forKey: "voiceinput.hasCompletedOnboarding")
                        onFinish()
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
            .padding(.horizontal, 28)
            .padding(.vertical, 16)
        }
        .frame(width: 620, height: 470)
    }

    private func stepPill(index: Int, title: String) -> some View {
        let active = step == index
        let done = step > index
        return HStack(spacing: 6) {
            Image(systemName: done ? "checkmark.circle.fill" : (active ? "circle.inset.filled" : "circle"))
                .foregroundStyle(done ? .green : (active ? Color.accentColor : Color.secondary))
            Text(title)
                .font(.system(size: 12, weight: active ? .semibold : .regular))
                .foregroundStyle(active ? .primary : .secondary)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 5)
        .background(active ? Color.accentColor.opacity(0.12) : Color.clear, in: Capsule())
    }

    private var step1PrivacyAndSpeech: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("100% 本地语音输入，声音与文字永不上传云端")
                .font(.title3.bold())
            Text("VoiceInput 默认使用 macOS 27 原生离线 SpeechAnalyzer，开箱即用；所有历史记录、词库与诊断日志都保存在你的本机。")
                .font(.callout)
                .foregroundStyle(.secondary)

            VStack(spacing: 10) {
                permissionRow(
                    icon: "mic.fill",
                    title: "麦克风权限",
                    subtitle: "用于采集你的语音，不会在非听写期间后台录音",
                    status: controller.permissionInspector.snapshot.microphoneGranted ? "已授权" : "未授权",
                    actionLabel: "授予权限"
                ) {
                    AVCaptureDevice.requestAccess(for: .audio) { _ in
                        Task { @MainActor in controller.permissionInspector.refresh() }
                    }
                }

                permissionRow(
                    icon: "waveform.and.mic",
                    title: "系统离线语音识别",
                    subtitle: "用于启用系统原生 SpeechAnalyzer 极速转写",
                    status: controller.permissionInspector.snapshot.speechRecognitionGranted ? "已授权" : "未授权",
                    actionLabel: "授予权限"
                ) {
                    SFSpeechRecognizer.requestAuthorization { _ in
                        Task { @MainActor in controller.permissionInspector.refresh() }
                    }
                }

                HStack {
                    Image(systemName: "arrow.down.circle.fill")
                        .font(.title3)
                        .foregroundStyle(.blue)
                        .frame(width: 28)
                    VStack(alignment: .leading, spacing: 2) {
                        Text("中文离线语音识别资产")
                            .font(.system(size: 13, weight: .semibold))
                        Text(nativeAssetDescription)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    if controller.nativeAssetState == .downloadable {
                        Button("下载离线包") {
                            controller.downloadNativeSpeechAsset()
                        }
                        .buttonStyle(.borderedProminent)
                        .controlSize(.small)
                    } else if controller.nativeAssetState == .downloading {
                        ProgressView().controlSize(.small)
                    } else {
                        Text("已就绪")
                            .font(.caption.bold())
                            .foregroundStyle(.green)
                    }
                }
                .padding(12)
                .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 10))
            }
            Spacer()
        }
    }

    private var step2InsertionAndHotkey: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("自动插入到任何输入框，也可选择仅复制粘贴")
                .font(.title3.bold())
            Text("授予「辅助功能」权限后，你说完话文字会自动落位到当前光标位置；如果暂不授权，我们会自动复制到剪贴板并提示你按 ⌘V，同样零障碍可用。")
                .font(.callout)
                .foregroundStyle(.secondary)

            permissionRow(
                icon: "hand.raised.fingers.spread.fill",
                title: "辅助功能（自动插入文本，可选）",
                subtitle: "不会申请危险的「输入监控」权限；如焦点切走绝不盲贴",
                status: controller.permissionInspector.snapshot.appProtectionOverrideGranted ? "已授权" : "未授权（可跳过）",
                actionLabel: "打开系统设置"
            ) {
                controller.permissionInspector.openSystemSettings(pane: "Privacy_Accessibility")
            }

            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    Text("全局呼出热键")
                        .font(.system(size: 13, weight: .semibold))
                    Text("短按开始 / 再按结束，或按住说话 ≥ 0.35 秒松手即插")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Text(controller.hotkeyAdapter.currentCombo.displayLabel)
                    .font(.system(size: 14, weight: .bold, design: .monospaced))
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
                    .background(Color.accentColor.opacity(0.15), in: RoundedRectangle(cornerRadius: 8))
            }
            .padding(12)
            .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 10))

            HStack(spacing: 8) {
                Image(systemName: "mic.badge.plus")
                    .foregroundStyle(.secondary)
                Text("当前默认输入设备：\(controller.audioDeviceManager.activeDeviceName)（可随时在托盘或设置中切换）")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer()
        }
    }

    private var step3LiveSandbox: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("现在就试说一句吧")
                .font(.title3.bold())
            Text("点击下方文本框，按下 \(controller.hotkeyAdapter.currentCombo.displayLabel)（或点击右侧按钮）开始说话。顶部灵动岛会出现声波，说完后将自动去口癖并插入文字。")
                .font(.callout)
                .foregroundStyle(.secondary)

            HStack {
                Text("试说示例：「嗯，那个明天下午三点我们开个产品评审会吧」")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Spacer()
                Button(controller.snapshot.phase == .listening ? "停止录音" : "点击试说") {
                    if controller.snapshot.phase == .listening {
                        controller.stopDictation()
                    } else {
                        controller.startDictation()
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
            }

            TextEditor(text: $sandboxText)
                .font(.system(size: 14))
                .padding(8)
                .frame(minHeight: 150)
                .overlay(
                    RoundedRectangle(cornerRadius: 10)
                        .strokeBorder(Color.secondary.opacity(0.25), lineWidth: 1)
                )

            HStack {
                Image(systemName: "sparkles")
                    .foregroundStyle(.indigo)
                Text("当前润色档位：\(controller.snapshot.polishMode.displayName) · 可随时点击灵动岛右侧胶囊切换")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer()
        }
    }

    private var nativeAssetDescription: String {
        switch controller.nativeAssetState {
        case .installed: return "系统已安装简体中文离线模型，可零等待立即识别"
        case .downloadable: return "需要从 Apple 本地资产服务下载中文离线语音包（一次性）"
        case .downloading: return "正在下载离线语音资产..."
        case .unsupported: return "当前环境暂不支持该 Locale，可在设置中升级 MLX 本地模型"
        }
    }

    private func permissionRow(
        icon: String,
        title: String,
        subtitle: String,
        status: String,
        actionLabel: String,
        action: @escaping () -> Void
    ) -> some View {
        let granted = status == "已授权"
        return HStack {
            Image(systemName: icon)
                .font(.title3)
                .foregroundStyle(granted ? .green : Color.accentColor)
                .frame(width: 28)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.system(size: 13, weight: .semibold))
                Text(subtitle).font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            if granted {
                Label("已授权", systemImage: "checkmark.circle.fill")
                    .font(.caption.bold())
                    .foregroundStyle(.green)
            } else {
                Button(actionLabel, action: action)
                    .buttonStyle(.bordered)
                    .controlSize(.small)
            }
        }
        .padding(12)
        .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 10))
    }
}
