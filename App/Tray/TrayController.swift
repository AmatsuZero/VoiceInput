import AppKit
import Combine
import SwiftUI
import VoiceInputCore

/// Manages the menu bar `NSStatusItem` with Style A (`icon-wave`: 极简三道声波),
/// animating at ~15fps while recording or processing, and presenting `TrayPopoverView`.
@MainActor
public final class TrayController: NSObject {
    private let controller: AppController
    private let statusItem: NSStatusItem
    private let popover: NSPopover
    private var cancellables: Set<AnyCancellable> = []
    nonisolated(unsafe) private var animTimer: Timer?
    private var animPhase: Double = 0

    public init(controller: AppController) {
        self.controller = controller
        self.statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        self.popover = NSPopover()
        super.init()

        popover.behavior = .transient
        popover.contentSize = NSSize(width: 348, height: 500)
        popover.contentViewController = NSHostingController(
            rootView: TrayPopoverView(controller: controller, closePopover: { [weak self] in
                self?.popover.performClose(nil)
            })
        )

        if let button = statusItem.button {
            button.target = self
            button.action = #selector(togglePopover(_:))
            button.toolTip = "VoiceInput — 本地隐私语音输入 (\(controller.hotkeyAdapter.currentCombo.displayLabel))"
            button.image = Self.renderWaveIcon(heights: [0.42, 0.85, 0.42], tint: nil, badgeColor: nil)
        }

        observeState()
    }

    deinit {
        animTimer?.invalidate()
    }

    @objc private func togglePopover(_ sender: AnyObject?) {
        guard let button = statusItem.button else { return }
        if popover.isShown {
            popover.performClose(sender)
        } else {
            controller.refreshLocalData()
            popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
            popover.contentViewController?.view.window?.makeKey()
        }
    }

    private func observeState() {
        controller.$snapshot
            .receive(on: RunLoop.main)
            .sink { [weak self] snap in
                self?.updateIconMode(for: snap)
            }
            .store(in: &cancellables)
    }

    private func updateIconMode(for snap: CoreStateSnapshot) {
        let appearance = statusItem.button?.effectiveAppearance
        switch snap.phase {
        case .listening, .polishing:
            startAnimation()
        case .idle:
            stopAnimation()
            let badge: NSColor? = controller.pendingRecoveries.isEmpty ? nil : .systemOrange
            statusItem.button?.image = Self.renderWaveIcon(heights: [0.42, 0.86, 0.42], tint: nil, badgeColor: badge, appearance: appearance)
        case .readyToInsert:
            stopAnimation()
            statusItem.button?.image = Self.renderWaveIcon(heights: [0.50, 0.90, 0.50], tint: .systemGreen, badgeColor: nil, appearance: appearance)
        case .fallbackCopied, .interruptedSaved, .error:
            stopAnimation()
            statusItem.button?.image = Self.renderWaveIcon(heights: [0.42, 0.80, 0.42], tint: nil, badgeColor: .systemOrange, appearance: appearance)
        }
    }

    private func startAnimation() {
        guard animTimer == nil else { return }
        animTimer = Timer.scheduledTimer(withTimeInterval: 1.0 / 15.0, repeats: true) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.animPhase += 0.35
                let snap = self.controller.snapshot
                let lvl = Double(max(0.25, min(1.0, snap.audioLevel * 1.6)))
                let h1 = 0.25 + 0.65 * abs(sin(self.animPhase)) * lvl
                let h2 = 0.35 + 0.65 * abs(sin(self.animPhase + 1.1)) * lvl
                let h3 = 0.25 + 0.65 * abs(sin(self.animPhase + 2.2)) * lvl
                let color: NSColor = snap.phase == .listening ? .systemGreen : .systemIndigo
                self.statusItem.button?.image = Self.renderWaveIcon(
                    heights: [h1, h2, h3],
                    tint: color,
                    badgeColor: nil,
                    appearance: self.statusItem.button?.effectiveAppearance
                )
            }
        }
    }

    private func stopAnimation() {
        animTimer?.invalidate()
        animTimer = nil
    }

    /// Draws Style A (`icon-wave`: 极简三道声波) crisply at 18×18pt.
    private static func renderWaveIcon(heights: [Double], tint: NSColor?, badgeColor: NSColor?, appearance: NSAppearance? = nil) -> NSImage {
        let size = NSSize(width: 18, height: 18)
        var resolvedBarCGColor = (tint ?? NSColor.labelColor).cgColor
        if let appearance {
            appearance.performAsCurrentDrawingAppearance {
                resolvedBarCGColor = (tint ?? NSColor.labelColor).cgColor
            }
        }
        let resolvedBadgeCGColor = badgeColor?.cgColor
        let barColor = NSColor(cgColor: resolvedBarCGColor) ?? (tint ?? NSColor.labelColor)
        let badgeNSColor = resolvedBadgeCGColor.flatMap { NSColor(cgColor: $0) }
        let image = NSImage(size: size, flipped: false) { rect in
            let barWidth: CGFloat = 2.4
            let spacing: CGFloat = 2.8
            let totalWidth = barWidth * 3 + spacing * 2
            let startX = (rect.width - totalWidth) / 2
            let maxH: CGFloat = 13.0

            barColor.setFill()
            for (idx, norm) in heights.prefix(3).enumerated() {
                let h = max(3.5, CGFloat(norm) * maxH)
                let x = startX + CGFloat(idx) * (barWidth + spacing)
                let y = (rect.height - h) / 2
                let barRect = NSRect(x: x, y: y, width: barWidth, height: h)
                NSBezierPath(roundedRect: barRect, xRadius: barWidth / 2, yRadius: barWidth / 2).fill()
            }

            if let badge = badgeNSColor {
                badge.setFill()
                let dot = NSRect(x: rect.width - 5.2, y: rect.height - 5.2, width: 4.5, height: 4.5)
                NSBezierPath(ovalIn: dot).fill()
            }
            return true
        }
        image.isTemplate = (tint == nil && badgeColor == nil)
        return image
    }
}
