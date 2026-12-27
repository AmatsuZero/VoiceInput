import AppKit
import SwiftUI
import VoiceInputCore

/// Captures authentic native macOS AppKit/SwiftUI Retina screenshots of `VoiceInput.app`'s live views
/// when invoked with `--capture-screenshots <outputDirectory>`.
@MainActor
public enum ScreenshotCaptureRunner {
    public static func run(controller: AppController, outputDirectory: URL) async {
        let fm = FileManager.default
        try? fm.createDirectory(at: outputDirectory, withIntermediateDirectories: true)

        let demoHistory: [DictationRecord] = [
            DictationRecord(
                deviceId: "mac-local",
                appBundleId: "com.apple.Notes",
                polishMode: .written,
                rawText: "嗯，那个明天下午三点我们开个产品评审会吧",
                finalText: "明天下午三点我们召开产品评审会。",
                durationMs: 3200,
                engineId: "apple-speech-analyzer",
                polisherId: "apple-foundation-models"
            ),
            DictationRecord(
                deviceId: "mac-local",
                appBundleId: "com.anthropic.claudecode",
                polishMode: .lightCleanup,
                rawText: "呃帮我看一下可劳德和梅努斯的 MCP 接口定义",
                finalText: "帮我看一下 Claude 和 Manus 的 MCP 接口定义。",
                durationMs: 2800,
                engineId: "apple-speech-analyzer",
                polisherId: "rule-based-v1"
            ),
            DictationRecord(
                deviceId: "mac-local",
                appBundleId: "com.tencent.xinWeChat",
                polishMode: .written,
                rawText: "然后呢这个本地语音包已经下载好了可以直接离线用",
                finalText: "本地语音包已下载完成，可以直接离线使用。",
                durationMs: 2400,
                engineId: "apple-speech-analyzer",
                polisherId: "apple-foundation-models"
            )
        ]

        let demoDict: [DictionaryEntry] = [
            DictionaryEntry(term: "Claude", aliases: ["可劳德", "克劳德"], deviceId: "mac-local"),
            DictionaryEntry(term: "Manus", aliases: ["梅努斯"], deviceId: "mac-local"),
            DictionaryEntry(term: "SpeechAnalyzer", aliases: ["语音分析器"], deviceId: "mac-local")
        ]

        let demoResult = DictationResult(
            sessionId: UUID(),
            recordId: demoHistory[0].id,
            rawText: demoHistory[0].rawText,
            finalText: demoHistory[0].finalText,
            polishMode: .written,
            durationMs: 3200,
            voicedDurationMs: 2600,
            engineId: "apple-speech-analyzer",
            polisherId: "apple-foundation-models",
            targetAppBundleId: "com.apple.Notes",
            targetAppPID: 0,
            storageUsedMemoryFallback: false
        )

        // 1. Dynamic Island Showcase (3 live states rendered side-by-side / stacked on dark desktop strip)
        await captureDynamicIslandShowcase(
            controller: controller,
            demoResult: demoResult,
            outputURL: outputDirectory.appendingPathComponent("01-dynamic-island-states.png")
        )

        // 2. Tray Popover with realistic history & active real microphone
        controller.applyDemoPreviewState(
            snapshot: CoreStateSnapshot(phase: .idle, polishMode: .written),
            targetAppName: "备忘录",
            demoHistory: demoHistory,
            demoDictionary: demoDict
        )
        await captureView(
            TrayPopoverView(controller: controller, closePopover: {})
                .background(Color(nsColor: .windowBackgroundColor))
                .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                .padding(16)
                .background(Color(nsColor: .underPageBackgroundColor)),
            size: NSSize(width: 380, height: 530),
            to: outputDirectory.appendingPathComponent("02-tray-popover.png")
        )

        // 3. Onboarding Step 1
        await captureView(
            OnboardingView(controller: controller, onFinish: {})
                .background(Color(nsColor: .windowBackgroundColor)),
            size: NSSize(width: 620, height: 470),
            to: outputDirectory.appendingPathComponent("03-onboarding.png")
        )

        // 4. Settings Tab 1: Hotkeys & Conflict Detection
        await captureView(
            SettingsView(controller: controller, initialTab: 0),
            size: NSSize(width: 740, height: 620),
            to: outputDirectory.appendingPathComponent("04-settings-hotkeys.png")
        )

        // 5. Settings Tab 2: Audio & Microphone (real Mac devices + live mic meter preview)
        controller.applyDemoPreviewState(
            snapshot: CoreStateSnapshot(phase: .idle, polishMode: .written),
            demoHistory: demoHistory,
            demoDictionary: demoDict,
            micTestLevel: 0.64,
            isMicTesting: true
        )
        await captureView(
            SettingsView(controller: controller, initialTab: 1),
            size: NSSize(width: 740, height: 620),
            to: outputDirectory.appendingPathComponent("05-settings-audio-mic.png")
        )

        // 6. Settings Tab 4: Local Models & Real Memory Footprint
        await captureView(
            SettingsView(controller: controller, initialTab: 3),
            size: NSSize(width: 740, height: 620),
            to: outputDirectory.appendingPathComponent("06-settings-models-memory.png")
        )

        // 7. Settings Tab 5: macOS 27.3 Permissions, Diagnostics Export & Local MCP
        await captureView(
            SettingsView(controller: controller, initialTab: 4),
            size: NSSize(width: 740, height: 620),
            to: outputDirectory.appendingPathComponent("07-settings-permissions-mcp.png")
        )

        print("SCREENSHOTS_CAPTURED_OK: \(outputDirectory.path)")
    }

    private static func captureDynamicIslandShowcase(
        controller: AppController,
        demoResult: DictationResult,
        outputURL: URL
    ) async {
        // Capture 3 real DynamicIslandView states individually then compose onto a clean presentation canvas
        controller.applyDemoPreviewState(
            snapshot: CoreStateSnapshot(
                phase: .listening,
                polishMode: .written,
                audioLevel: 0.76,
                partialText: "明天下午三点我们开个产品评审会"
            ),
            targetAppName: "备忘录",
            triggeredByMCP: false
        )
        let img1 = await renderNSImage(
            DynamicIslandView(controller: controller, isNotchedScreen: true),
            size: NSSize(width: 440, height: 56)
        )

        controller.applyDemoPreviewState(
            snapshot: CoreStateSnapshot(
                phase: .listening,
                polishMode: .lightCleanup,
                audioLevel: 0.62,
                partialText: "帮我检查一下 Claude 和 Manus 的 MCP 契约"
            ),
            targetAppName: "Claude Code",
            triggeredByMCP: true
        )
        let img2 = await renderNSImage(
            DynamicIslandView(controller: controller, isNotchedScreen: false),
            size: NSSize(width: 440, height: 52)
        )

        controller.applyDemoPreviewState(
            snapshot: CoreStateSnapshot(
                phase: .readyToInsert,
                polishMode: .written,
                lastResult: demoResult
            ),
            targetAppName: "备忘录",
            triggeredByMCP: false
        )
        let img3 = await renderNSImage(
            DynamicIslandView(controller: controller, isNotchedScreen: false),
            size: NSSize(width: 460, height: 52)
        )

        let showcase = VStack(alignment: .leading, spacing: 22) {
            Text("VoiceInput 灵动岛与外接屏胶囊实机渲染态")
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(.white.opacity(0.92))

            VStack(alignment: .leading, spacing: 8) {
                Text("1. 刘海屏贴合录音态（实时声波 · 点选切换润色档位 · 不抢焦点）")
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundStyle(.white.opacity(0.70))
                if let img1 {
                    Image(nsImage: img1)
                        .resizable()
                        .frame(width: 440, height: 56)
                }
            }

            VStack(alignment: .leading, spacing: 8) {
                Text("2. 外接屏顶部胶囊 · MCP 外部调用防暗录态（强制亮岛 + 紫色 MCP 徽标）")
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundStyle(.white.opacity(0.70))
                if let img2 {
                    Image(nsImage: img2)
                        .resizable()
                        .frame(width: 440, height: 52)
                }
            }

            VStack(alignment: .leading, spacing: 8) {
                Text("3. 自动落位确认态（4 秒安全撤销 ⌘Z · 一键还原口语原文）")
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundStyle(.white.opacity(0.70))
                if let img3 {
                    Image(nsImage: img3)
                        .resizable()
                        .frame(width: 460, height: 52)
                }
            }
        }
        .padding(28)
        .frame(width: 540, height: 340, alignment: .topLeading)
        .background(
            LinearGradient(
                colors: [
                    Color(red: 0.12, green: 0.15, blue: 0.22),
                    Color(red: 0.08, green: 0.10, blue: 0.15)
                ],
                startPoint: .topLeading,
                endPoint: .bottomTrailing
            )
        )

        await captureView(showcase, size: NSSize(width: 540, height: 340), to: outputURL)
    }

    private static func captureView<V: View>(_ view: V, size: NSSize, to url: URL) async {
        guard let pngData = await renderPNGData(view, size: size) else { return }
        try? pngData.write(to: url, options: .atomic)
    }

    private static func renderNSImage<V: View>(_ view: V, size: NSSize) async -> NSImage? {
        guard let data = await renderPNGData(view, size: size) else { return nil }
        return NSImage(data: data)
    }

    private static func renderPNGData<V: View>(_ view: V, size: NSSize) async -> Data? {
        let hosting = NSHostingView(rootView: view)
        hosting.frame = NSRect(origin: .zero, size: size)

        let window = NSWindow(
            contentRect: NSRect(origin: NSPoint(x: -4000, y: -4000), size: size),
            styleMask: [.borderless],
            backing: .buffered,
            defer: false
        )
        window.isOpaque = false
        window.backgroundColor = .clear
        window.contentView = hosting
        window.orderFront(nil)
        hosting.layoutSubtreeIfNeeded()

        // Allow SwiftUI + AppKit Form/TabView layout pass to settle completely
        try? await Task.sleep(for: .milliseconds(180))
        hosting.layoutSubtreeIfNeeded()

        let bounds = hosting.bounds
        let scale: CGFloat = 2.0
        guard let rep = NSBitmapImageRep(
            bitmapDataPlanes: nil,
            pixelsWide: Int(bounds.width * scale),
            pixelsHigh: Int(bounds.height * scale),
            bitsPerSample: 8,
            samplesPerPixel: 4,
            hasAlpha: true,
            isPlanar: false,
            colorSpaceName: .deviceRGB,
            bytesPerRow: 0,
            bitsPerPixel: 0
        ) else {
            window.orderOut(nil)
            return nil
        }
        rep.size = bounds.size
        hosting.cacheDisplay(in: bounds, to: rep)
        window.orderOut(nil)
        return rep.representation(using: .png, properties: [:])
    }
}
