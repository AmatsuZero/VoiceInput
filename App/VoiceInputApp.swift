import AppKit
import SwiftUI
import VoiceInputCore

@main
struct VoiceInputApp: App {
    @NSApplicationDelegateAdaptor(VoiceInputAppDelegate.self) private var appDelegate

    var body: some Scene {
        Settings {
            EmptyView()
        }
    }
}

@MainActor
final class VoiceInputAppDelegate: NSObject, NSApplicationDelegate {
    private var controller: AppController!
    private var islandController: DynamicIslandController!
    private var trayController: TrayController!
    private var mcpHost: LocalMCPHost!
    private let bridgeDaemonManager = BridgeDaemonManager()
    private var settingsWindow: NSWindow?
    private var onboardingWindow: NSWindow?

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)

        let controller = AppController()
        self.controller = controller

        let args = ProcessInfo.processInfo.arguments
        if let idx = args.firstIndex(of: "--capture-screenshots"), idx + 1 < args.count {
            let outDir = URL(fileURLWithPath: args[idx + 1], isDirectory: true)
            Task { @MainActor in
                await ScreenshotCaptureRunner.run(controller: controller, outputDirectory: outDir)
                NSApplication.shared.terminate(nil)
            }
            return
        }
        if let idx = args.firstIndex(of: "--render-benchmark-charts"), idx + 2 < args.count {
            let jsonURL = URL(fileURLWithPath: args[idx + 1])
            let outDir = URL(fileURLWithPath: args[idx + 2], isDirectory: true)
            Task { @MainActor in
                await BenchmarkChartRenderer.renderAll(jsonURL: jsonURL, outputDirectory: outDir)
                NSApplication.shared.terminate(nil)
            }
            return
        }

        self.islandController = DynamicIslandController(controller: controller)
        self.trayController = TrayController(controller: controller)
        self.mcpHost = LocalMCPHost(controller: controller)
        bridgeDaemonManager.start()

        controller.onMCPToggleChanged = { [weak self] enabled in
            self?.mcpHost.setEnabled(enabled)
        }
        if controller.mcpEnabled {
            self.mcpHost.setEnabled(true)
        }

        controller.onOpenSettings = { [weak self] tab in
            self?.showSettingsWindow(initialTab: tab)
        }
        controller.onOpenOnboarding = { [weak self] in
            self?.showOnboardingWindow()
        }

        if !UserDefaults.standard.bool(forKey: "voiceinput.hasCompletedOnboarding") {
            showOnboardingWindow()
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        bridgeDaemonManager.stop()
    }

    func showSettingsWindow(initialTab: Int = 0) {
        if let win = settingsWindow {
            win.contentViewController = NSHostingController(rootView: SettingsView(controller: controller, initialTab: initialTab))
            win.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
            return
        }

        let hosting = NSHostingController(rootView: SettingsView(controller: controller, initialTab: initialTab))
        let win = NSWindow(contentViewController: hosting)
        win.title = "VoiceInput 偏好设置"
        win.styleMask = [.titled, .closable, .miniaturizable]
        win.setContentSize(NSSize(width: 740, height: 620))
        win.center()
        win.isReleasedWhenClosed = false
        self.settingsWindow = win
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func showOnboardingWindow() {
        if let win = onboardingWindow {
            win.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
            return
        }

        let hosting = NSHostingController(
            rootView: OnboardingView(controller: controller, onFinish: { [weak self] in
                self?.onboardingWindow?.close()
            })
        )
        let win = NSWindow(contentViewController: hosting)
        win.title = "欢迎使用 VoiceInput"
        win.styleMask = [.titled, .closable]
        win.setContentSize(NSSize(width: 620, height: 470))
        win.center()
        win.isReleasedWhenClosed = false
        self.onboardingWindow = win
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }
}
