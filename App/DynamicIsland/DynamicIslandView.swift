import SwiftUI
import VoiceInputCore

public struct DynamicIslandView: View {
    @ObservedObject var controller: AppController
    let isNotchedScreen: Bool

    public var body: some View {
        let snap = controller.snapshot
        ZStack {
            islandBackground
            HStack(spacing: 10) {
                leadingIndicator(for: snap)
                centerContent(for: snap)
                Spacer(minLength: 4)
                trailingActions(for: snap)
            }
            .padding(.horizontal, 16)
            .padding(.top, isNotchedScreen ? 6 : 0)
            .padding(.bottom, 2)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .foregroundStyle(.white)
    }

    @ViewBuilder
    private var islandBackground: some View {
        if isNotchedScreen {
            UnevenRoundedRectangle(
                topLeadingRadius: 4,
                bottomLeadingRadius: 22,
                bottomTrailingRadius: 22,
                topTrailingRadius: 4,
                style: .continuous
            )
            .fill(Color.black.opacity(0.95))
            .overlay(
                UnevenRoundedRectangle(
                    topLeadingRadius: 4,
                    bottomLeadingRadius: 22,
                    bottomTrailingRadius: 22,
                    topTrailingRadius: 4,
                    style: .continuous
                )
                .strokeBorder(borderColor, lineWidth: 1)
            )
        } else {
            Capsule(style: .continuous)
                .fill(Color(red: 0.08, green: 0.09, blue: 0.11).opacity(0.96))
                .overlay(
                    Capsule(style: .continuous)
                        .strokeBorder(borderColor, lineWidth: 1)
                )
        }
    }

    private var borderColor: Color {
        switch controller.snapshot.phase {
        case .listening: return Color.green.opacity(0.45)
        case .polishing: return Color.indigo.opacity(0.55)
        case .readyToInsert: return Color.green.opacity(0.45)
        case .fallbackCopied, .interruptedSaved, .error: return Color.orange.opacity(0.55)
        case .idle: return Color.white.opacity(0.12)
        }
    }

    @ViewBuilder
    private func leadingIndicator(for snap: CoreStateSnapshot) -> some View {
        switch snap.phase {
        case .listening:
            LiveWaveBars(level: snap.audioLevel)
                .frame(width: 24, height: 18)
        case .polishing:
            ProgressView()
                .controlSize(.small)
                .tint(.indigo)
        case .readyToInsert:
            Image(systemName: "checkmark.circle.fill")
                .foregroundStyle(.green)
                .font(.system(size: 15, weight: .semibold))
        case .fallbackCopied:
            Image(systemName: "doc.on.clipboard.fill")
                .foregroundStyle(.orange)
                .font(.system(size: 14, weight: .semibold))
        case .interruptedSaved, .error:
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.orange)
                .font(.system(size: 14, weight: .semibold))
        case .idle:
            EmptyView()
        }
    }

    @ViewBuilder
    private func centerContent(for snap: CoreStateSnapshot) -> some View {
        switch snap.phase {
        case .listening:
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(snap.partialText.isEmpty ? "正在聆听..." : snap.partialText)
                        .font(.system(size: 12.5, weight: .medium))
                        .lineLimit(1)
                        .truncationMode(.head)
                    if controller.activeSessionTriggeredByMCP {
                        Text("MCP")
                            .font(.system(size: 9.5, weight: .bold))
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.purple.opacity(0.45), in: Capsule())
                    }
                }
                Text("目标：\(controller.activeTargetAppName) · 麦克风：\(controller.audioDeviceManager.activeDeviceName)")
                    .font(.system(size: 10))
                    .foregroundStyle(.white.opacity(0.58))
                    .lineLimit(1)
            }
        case .polishing:
            VStack(alignment: .leading, spacing: 1) {
                Text("本地润色整理中...")
                    .font(.system(size: 12.5, weight: .medium))
                Text("\(snap.polishMode.displayName) · 100% 离线")
                    .font(.system(size: 10))
                    .foregroundStyle(.white.opacity(0.6))
            }
        case .readyToInsert:
            VStack(alignment: .leading, spacing: 1) {
                Text("已插入 · \(controller.activeTargetAppName)")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.green)
                if let text = snap.lastResult?.finalText {
                    Text(text)
                        .font(.system(size: 10.5))
                        .foregroundStyle(.white.opacity(0.75))
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }
        case .fallbackCopied:
            VStack(alignment: .leading, spacing: 1) {
                Text("已复制到剪贴板，按 ⌘V 粘贴")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.orange)
                Text("焦点已离开原应用或未授予辅助功能权限，已防误粘贴")
                    .font(.system(size: 10))
                    .foregroundStyle(.white.opacity(0.65))
                    .lineLimit(1)
            }
        case .interruptedSaved:
            VStack(alignment: .leading, spacing: 1) {
                Text("检测到通话/设备中断，录音已安全保存")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.orange)
                Text("请在菜单栏托盘中一键恢复转写")
                    .font(.system(size: 10))
                    .foregroundStyle(.white.opacity(0.65))
            }
        case .error:
            VStack(alignment: .leading, spacing: 1) {
                Text(snap.errorMessage ?? "语音输入遇到异常")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.orange)
                Text("可在菜单栏托盘一键导出诊断日志")
                    .font(.system(size: 10))
                    .foregroundStyle(.white.opacity(0.65))
            }
        case .idle:
            EmptyView()
        }
    }

    @ViewBuilder
    private func trailingActions(for snap: CoreStateSnapshot) -> some View {
        switch snap.phase {
        case .listening:
            HStack(spacing: 6) {
                Button(action: { controller.cyclePolishMode() }) {
                    Text(snap.polishMode.shortBadge)
                        .font(.system(size: 10.5, weight: .semibold))
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(Color.white.opacity(0.16), in: Capsule())
                }
                .buttonStyle(.plain)
                .help("点击循环切换润色档位")

                Button(action: { controller.stopDictation() }) {
                    Image(systemName: "stop.fill")
                        .font(.system(size: 10))
                        .frame(width: 22, height: 22)
                        .background(Color.red.opacity(0.85), in: Circle())
                }
                .buttonStyle(.plain)
                .help("结束录音并插入")
            }
        case .readyToInsert:
            HStack(spacing: 6) {
                Button("撤销") {
                    controller.triggerSafeUndo()
                }
                .font(.system(size: 10.5, weight: .semibold))
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
                .background(Color.white.opacity(0.16), in: Capsule())
                .buttonStyle(.plain)

                if let res = snap.lastResult, res.rawText != res.finalText {
                    Button("还原口语") {
                        controller.triggerRestoreRaw()
                    }
                    .font(.system(size: 10.5, weight: .semibold))
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(Color.indigo.opacity(0.55), in: Capsule())
                    .buttonStyle(.plain)
                }
            }
        case .fallbackCopied:
            if let text = snap.lastResult?.finalText {
                Button("再复制") {
                    controller.copyHistoryText(text)
                }
                .font(.system(size: 10.5, weight: .semibold))
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
                .background(Color.orange.opacity(0.35), in: Capsule())
                .buttonStyle(.plain)
            }
        default:
            EmptyView()
        }
    }
}

private struct LiveWaveBars: View {
    let level: Float

    var body: some View {
        TimelineView(.animation(minimumInterval: 1.0 / 20.0)) { timeline in
            let t = timeline.date.timeIntervalSinceReferenceDate
            HStack(alignment: .center, spacing: 2.5) {
                ForEach(0..<5, id: \.self) { idx in
                    let wave = abs(sin(t * 7.5 + Double(idx) * 0.9))
                    let boost = Double(max(0.18, min(1.0, level * 1.4)))
                    let h = max(4.0, min(18.0, 4.0 + wave * 14.0 * boost))
                    Capsule()
                        .fill(
                            LinearGradient(
                                colors: [Color.green, Color.mint],
                                startPoint: .bottom,
                                endPoint: .top
                            )
                        )
                        .frame(width: 2.8, height: h)
                }
            }
        }
    }
}
