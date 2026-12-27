import AppKit
import Combine
import SwiftUI
import VoiceInputCore

/// Non-activating floating panel that renders as a macOS Dynamic Island on notched MacBooks
/// and gracefully falls back to a top-center capsule on non-notched / external displays.
private final class NonActivatingIslandPanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

@MainActor
public final class DynamicIslandController {
    private let controller: AppController
    private var panel: NonActivatingIslandPanel?
    private var hostingView: NSHostingView<DynamicIslandView>?
    private var cancellables: Set<AnyCancellable> = []
    nonisolated(unsafe) private var screenObserver: NSObjectProtocol?

    public init(controller: AppController) {
        self.controller = controller
        createPanel()
        observeState()
        screenObserver = NotificationCenter.default.addObserver(
            forName: NSApplication.didChangeScreenParametersNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in self?.repositionPanel(animated: false) }
        }
    }

    deinit {
        if let obs = screenObserver {
            NotificationCenter.default.removeObserver(obs)
        }
    }

    public func showPreviewIsland() {
        repositionPanel(animated: true)
        panel?.orderFrontRegardless()
    }

    private func createPanel() {
        let content = DynamicIslandView(controller: controller, isNotchedScreen: Self.activeScreenHasNotch())
        let hosting = NSHostingView(rootView: content)
        let panel = NonActivatingIslandPanel(
            contentRect: NSRect(x: 0, y: 0, width: 380, height: 52),
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        panel.isFloatingPanel = true
        panel.level = .statusBar
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        panel.hidesOnDeactivate = false
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        panel.ignoresMouseEvents = false
        panel.contentView = hosting

        self.hostingView = hosting
        self.panel = panel
    }

    private func observeState() {
        controller.$snapshot
            .receive(on: RunLoop.main)
            .sink { [weak self] snap in
                self?.syncVisibility(for: snap)
            }
            .store(in: &cancellables)
    }

    private func syncVisibility(for snapshot: CoreStateSnapshot) {
        guard let panel, let hostingView else { return }
        let hasNotch = Self.activeScreenHasNotch()
        hostingView.rootView = DynamicIslandView(controller: controller, isNotchedScreen: hasNotch)

        if snapshot.phase == .idle {
            NSAnimationContext.runAnimationGroup { ctx in
                ctx.duration = 0.18
                panel.animator().alphaValue = 0
            } completionHandler: {
                Task { @MainActor in
                    if self.controller.snapshot.phase == .idle {
                        panel.orderOut(nil)
                    }
                }
            }
            return
        }

        repositionPanel(animated: panel.isVisible)
        if !panel.isVisible {
            panel.alphaValue = 0
            panel.orderFrontRegardless()
            NSAnimationContext.runAnimationGroup { ctx in
                ctx.duration = 0.22
                panel.animator().alphaValue = 1
            }
        } else {
            panel.alphaValue = 1
            panel.orderFrontRegardless()
        }
    }

    private func repositionPanel(animated: Bool) {
        guard let panel else { return }
        let screen = Self.preferredScreen()
        let hasNotch = Self.screenHasNotch(screen)

        let targetWidth: CGFloat
        let targetHeight: CGFloat
        switch controller.snapshot.phase {
        case .listening:
            targetWidth = hasNotch ? 410 : 390
            targetHeight = hasNotch ? 54 : 48
        case .polishing:
            targetWidth = 310
            targetHeight = hasNotch ? 46 : 44
        case .readyToInsert, .fallbackCopied, .interruptedSaved, .error:
            targetWidth = 440
            targetHeight = hasNotch ? 52 : 48
        case .idle:
            targetWidth = 260
            targetHeight = 40
        }

        let x = screen.frame.midX - targetWidth / 2
        let y: CGFloat
        if hasNotch {
            // Hug the top bezel right around the hardware notch
            y = screen.frame.maxY - targetHeight
        } else {
            // Float neatly below the menu bar on external / non-notched displays
            y = screen.visibleFrame.maxY - targetHeight - 8
        }

        let rect = NSRect(x: round(x), y: round(y), width: targetWidth, height: targetHeight)
        panel.setFrame(rect, display: true, animate: animated)
    }

    private static func preferredScreen() -> NSScreen {
        let mouseLoc = NSEvent.mouseLocation
        if let underMouse = NSScreen.screens.first(where: { NSMouseInRect(mouseLoc, $0.frame, false) }) {
            return underMouse
        }
        return NSScreen.main ?? NSScreen.screens[0]
    }

    private static func activeScreenHasNotch() -> Bool {
        screenHasNotch(preferredScreen())
    }

    private static func screenHasNotch(_ screen: NSScreen) -> Bool {
        screen.safeAreaInsets.top > 0
    }
}
