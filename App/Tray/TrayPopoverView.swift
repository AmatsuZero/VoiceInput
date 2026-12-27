import SwiftUI
import VoiceInputCore

public struct TrayPopoverView: View {
    @ObservedObject var controller: AppController
    let closePopover: () -> Void

    @State private var showMicPicker = false
    @State private var copiedId: UUID?

    public var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            headerSection
            primaryActionButton
            micQuickSwitcher
            polishModeSection

            if !controller.pendingRecoveries.isEmpty {
                recoverySection
            }

            if let warning = controller.storageWarningBanner {
                HStack(spacing: 6) {
                    Image(systemName: "externaldrive.badge.exclamationmark")
                        .foregroundStyle(.orange)
                    Text(warning)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                .padding(8)
                .background(Color.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: 8))
            }

            recentHistorySection
            Divider()
            footerActions
        }
        .padding(14)
        .frame(width: 348)
    }

    private var headerSection: some View {
        HStack {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text("VoiceInput")
                        .font(.system(size: 14, weight: .bold))
                    Text("100% 本地")
                        .font(.system(size: 10, weight: .semibold))
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Color.green.opacity(0.15), in: Capsule())
                        .foregroundStyle(.green)
                }
                Text(statusSubtitle)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
            Spacer()
            Button {
                closePopover()
                controller.onOpenSettings?(0)
            } label: {
                Image(systemName: "gearshape.fill")
                    .font(.system(size: 13))
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
            .help("打开偏好设置")
        }
    }

    private var statusSubtitle: String {
        switch controller.snapshot.phase {
        case .idle:
            return "热键 \(controller.hotkeyAdapter.currentCombo.displayLabel) · \(controller.nativeASREngine.engineId)"
        case .listening:
            return "正在向 \(controller.activeTargetAppName) 听写..."
        case .polishing:
            return "正在离线润色..."
        case .readyToInsert:
            return "已插入 \(controller.activeTargetAppName)"
        case .fallbackCopied:
            return "已复制到剪贴板，等待 ⌘V 粘贴"
        case .interruptedSaved:
            return "录音中断已保护保存"
        case .error:
            return controller.snapshot.errorMessage ?? "发生异常"
        }
    }

    private var primaryActionButton: some View {
        let isRecording = controller.snapshot.phase == .listening
        return Button {
            if isRecording {
                controller.stopDictation()
            } else {
                closePopover()
                controller.startDictation()
            }
        } label: {
            HStack {
                Image(systemName: isRecording ? "stop.circle.fill" : "mic.circle.fill")
                    .font(.system(size: 16))
                Text(isRecording ? "停止听写并插入" : "开始语音输入")
                    .font(.system(size: 13, weight: .semibold))
                Spacer()
                Text(controller.hotkeyAdapter.currentCombo.displayLabel)
                    .font(.system(size: 11, design: .monospaced))
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(Color.white.opacity(0.18), in: RoundedRectangle(cornerRadius: 4))
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .frame(maxWidth: .infinity)
            .background(isRecording ? Color.red.opacity(0.88) : Color.accentColor, in: RoundedRectangle(cornerRadius: 10))
            .foregroundStyle(.white)
        }
        .buttonStyle(.plain)
    }

    private var micQuickSwitcher: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.easeInOut(duration: 0.16)) {
                    controller.audioDeviceManager.refreshDevices()
                    showMicPicker.toggle()
                }
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "mic.fill")
                        .font(.system(size: 11))
                        .foregroundStyle(.secondary)
                    VStack(alignment: .leading, spacing: 1) {
                        Text("输入麦克风")
                            .font(.system(size: 10))
                            .foregroundStyle(.secondary)
                        Text(controller.audioDeviceManager.activeDeviceName)
                            .font(.system(size: 12, weight: .medium))
                            .lineLimit(1)
                    }
                    Spacer()
                    if controller.audioDeviceManager.inputDevices.first(where: { $0.uid == controller.audioDeviceManager.preferredDeviceUID })?.isBluetooth == true {
                        Text("蓝牙")
                            .font(.system(size: 9.5, weight: .semibold))
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1.5)
                            .background(Color.orange.opacity(0.16), in: Capsule())
                            .foregroundStyle(.orange)
                    }
                    Image(systemName: showMicPicker ? "chevron.up" : "chevron.down")
                        .font(.system(size: 10))
                        .foregroundStyle(.secondary)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 7)
                .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 8))
            }
            .buttonStyle(.plain)

            if showMicPicker {
                VStack(alignment: .leading, spacing: 4) {
                    micOptionRow(
                        title: "跟随系统默认",
                        subtitle: "随 macOS 声音设置自动切换",
                        selected: controller.audioDeviceManager.preferredDeviceUID == nil
                    ) {
                        controller.audioDeviceManager.selectDevice(uid: nil)
                        showMicPicker = false
                    }
                    ForEach(controller.audioDeviceManager.inputDevices) { dev in
                        micOptionRow(
                            title: dev.name,
                            subtitle: dev.isBuiltIn ? "推荐 · 避免蓝牙耳机切通话音质" : dev.transportLabel,
                            selected: controller.audioDeviceManager.preferredDeviceUID == dev.uid
                        ) {
                            controller.audioDeviceManager.selectDevice(uid: dev.uid)
                            showMicPicker = false
                        }
                    }
                }
                .padding(6)
                .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 8))
            }
        }
    }

    private func micOptionRow(title: String, subtitle: String, selected: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                    .font(.system(size: 12))
                    .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                VStack(alignment: .leading, spacing: 1) {
                    Text(title)
                        .font(.system(size: 11.5, weight: selected ? .semibold : .regular))
                    Text(subtitle)
                        .font(.system(size: 9.5))
                        .foregroundStyle(.secondary)
                }
                Spacer()
            }
            .padding(.horizontal, 6)
            .padding(.vertical, 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private var polishModeSection: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text("润色档位")
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(.secondary)
            HStack(spacing: 6) {
                ForEach(PolishMode.allCases, id: \.self) { mode in
                    let active = controller.snapshot.polishMode == mode
                    Button {
                        controller.setPolishMode(mode)
                    } label: {
                        Text(mode.displayName)
                            .font(.system(size: 11, weight: active ? .semibold : .regular))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 6)
                            .background(active ? Color.accentColor.opacity(0.18) : Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 7))
                            .foregroundStyle(active ? Color.accentColor : Color.primary)
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private var recoverySection: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("待恢复录音 (\(controller.pendingRecoveries.count))")
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(.orange)
            ForEach(controller.pendingRecoveries.prefix(2)) { item in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("中断保护片段 · \(item.durationMs / 1000)s")
                            .font(.system(size: 11.5, weight: .medium))
                        Text(item.createdAt.formatted(date: .omitted, time: .shortened))
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button("重试转写") {
                        controller.retryRecovery(recordId: item.id)
                    }
                    .font(.system(size: 11, weight: .semibold))
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                }
                .padding(8)
                .background(Color.orange.opacity(0.10), in: RoundedRectangle(cornerRadius: 8))
            }
        }
    }

    private var recentHistorySection: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("最近本地记录")
                    .font(.system(size: 11, weight: .medium))
                    .foregroundStyle(.secondary)
                Spacer()
                Text("仅存本机")
                    .font(.system(size: 10))
                    .foregroundStyle(.tertiary)
            }

            if controller.recentHistory.isEmpty {
                Text("按下 \(controller.hotkeyAdapter.currentCombo.displayLabel) 开始第一次语音输入")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, 14)
            } else {
                ScrollView {
                    VStack(spacing: 6) {
                        ForEach(controller.recentHistory.prefix(5)) { record in
                            HStack(alignment: .top, spacing: 8) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(record.finalText)
                                        .font(.system(size: 11.5))
                                        .lineLimit(2)
                                    Text("\(record.polishMode.shortBadge) · \(record.createdAt.formatted(date: .omitted, time: .shortened))")
                                        .font(.system(size: 9.5))
                                        .foregroundStyle(.secondary)
                                }
                                Spacer()
                                Button {
                                    controller.copyHistoryText(record.finalText)
                                    copiedId = record.id
                                } label: {
                                    Image(systemName: copiedId == record.id ? "checkmark" : "doc.on.doc")
                                        .font(.system(size: 11))
                                        .foregroundStyle(copiedId == record.id ? .green : .secondary)
                                }
                                .buttonStyle(.plain)
                                .help("复制文本")
                            }
                            .padding(8)
                            .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 7))
                        }
                    }
                }
                .frame(maxHeight: 150)
            }
        }
    }

    private var footerActions: some View {
        HStack(spacing: 8) {
            Button {
                closePopover()
                controller.exportDiagnosticsZip()
            } label: {
                Label("导出诊断日志", systemImage: "doc.zipper")
                    .font(.system(size: 11))
            }
            .buttonStyle(.borderless)
            .help("一键打包已脱敏的本地诊断日志，无需手动找目录")

            Spacer()

            Button("引导") {
                closePopover()
                controller.onOpenOnboarding?()
            }
            .font(.system(size: 11))
            .buttonStyle(.borderless)

            Button("设置") {
                closePopover()
                controller.onOpenSettings?(0)
            }
            .font(.system(size: 11))
            .buttonStyle(.borderless)

            Button("退出") {
                NSApplication.shared.terminate(nil)
            }
            .font(.system(size: 11))
            .foregroundStyle(.red)
            .buttonStyle(.borderless)
        }
    }
}
