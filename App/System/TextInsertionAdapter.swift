import AppKit
import Carbon
import Foundation
import VoiceInputCore

public enum TextInsertionOutcome: Equatable, Sendable {
    case insertedAutomatically
    case fallbackCopiedUnauthorized
    case fallbackCopiedFocusChanged
}

public struct TargetAppBinding: Sendable, Equatable {
    public let bundleId: String
    public let pid: Int32
    public let localizedName: String
}

/// Inserts polished text safely into the original bound target app on macOS 27.3+:
/// - Binds target app at hotkey-down; never blind-pastes if focus changed.
/// - Snapshots all NSPasteboard item types and restores after 400ms (Chromium/Electron safe).
/// - Gracefully falls back to clipboard + ⌘V hint when macOS 27.3 permission is absent or declined.
/// - Guards ⌘Z undo / raw-restore to only fire within 4s while still in the original app with no subsequent typing.
@MainActor
public final class TextInsertionAdapter {
    private var lastInsertedTargetPID: Int32?
    private var lastInsertTimestamp: Date?
    private var userTypedAfterInsert: Bool = false
    private var postInsertKeyMonitor: Any?
    private let clipboardRestoreDelayMs: Int
    private let logger: DiagnosticsLogger?

    public init(clipboardRestoreDelayMs: Int = 400, logger: DiagnosticsLogger? = nil) {
        self.clipboardRestoreDelayMs = clipboardRestoreDelayMs
        self.logger = logger
    }

    public static func captureCurrentTargetApp() -> TargetAppBinding {
        guard let front = NSWorkspace.shared.frontmostApplication else {
            return TargetAppBinding(bundleId: "unknown", pid: 0, localizedName: "当前应用")
        }
        return TargetAppBinding(
            bundleId: front.bundleIdentifier ?? "unknown",
            pid: front.processIdentifier,
            localizedName: front.localizedName ?? "当前应用"
        )
    }

    public var canSafelyTriggerUndoOrRestoreRaw: Bool {
        guard let pid = lastInsertedTargetPID,
              let ts = lastInsertTimestamp,
              Date().timeIntervalSince(ts) <= 4.0,
              !userTypedAfterInsert,
              NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
              AXIsProcessTrusted() else {
            return false
        }
        return true
    }

    public func insert(
        text: String,
        expectedTargetPID: Int32,
        expectedBundleId: String
    ) async -> TextInsertionOutcome {
        guard !text.isEmpty else { return .fallbackCopiedFocusChanged }

        let currentFront = NSWorkspace.shared.frontmostApplication
        let stillInOriginalApp = (expectedTargetPID == 0) || (currentFront?.processIdentifier == expectedTargetPID)

        // Never blind-paste if user switched windows mid-dictation
        if !stillInOriginalApp {
            writePlaintextToPasteboard(text)
            clearUndoWindow()
            logger?.log(
                .info,
                category: .insert,
                message: "Focus changed before insertion; fell back to clipboard",
                metadata: ["expected_app": expectedBundleId, "current_app": currentFront?.bundleIdentifier ?? "unknown"]
            )
            return .fallbackCopiedFocusChanged
        }

        // macOS 27.3 optional System & App Protection Override / Accessibility check
        guard AXIsProcessTrusted() else {
            writePlaintextToPasteboard(text)
            clearUndoWindow()
            logger?.log(
                .info,
                category: .insert,
                message: "App override permission not granted; fell back to clipboard",
                metadata: ["target_app": expectedBundleId]
            )
            return .fallbackCopiedUnauthorized
        }

        let snapshot = snapshotPasteboard()
        writePlaintextToPasteboard(text)

        guard postCommandKey(keyCode: CGKeyCode(kVK_ANSI_V)) else {
            clearUndoWindow()
            return .fallbackCopiedUnauthorized
        }

        armSafeUndoWindow(targetPID: expectedTargetPID)

        // Delayed restore for Chromium / Electron / VS Code async pasteboard readers
        let delayMs = clipboardRestoreDelayMs
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(delayMs))
            self.restorePasteboard(snapshot)
        }

        logger?.log(
            .info,
            category: .insert,
            message: "Auto-inserted text via pasteboard snapshot + delayed restore",
            metadata: ["target_app": expectedBundleId, "delay_ms": "\(delayMs)"]
        )
        return .insertedAutomatically
    }

    /// Safely undoes last insertion via ⌘Z only when still within the guarded 4s window.
    @discardableResult
    public func safeUndoLastInsertion() -> Bool {
        guard canSafelyTriggerUndoOrRestoreRaw else { return false }
        let ok = postCommandKey(keyCode: CGKeyCode(kVK_ANSI_Z))
        clearUndoWindow()
        return ok
    }

    /// Safely replaces polished insertion with raw unpolished text (⌘Z -> paste raw), or copies raw to clipboard if unsafe.
    public func safeRestoreRawText(_ rawText: String, targetPID: Int32, bundleId: String) async -> Bool {
        if canSafelyTriggerUndoOrRestoreRaw, postCommandKey(keyCode: CGKeyCode(kVK_ANSI_Z)) {
            clearUndoWindow()
            try? await Task.sleep(for: .milliseconds(80))
            _ = await insert(text: rawText, expectedTargetPID: targetPID, expectedBundleId: bundleId)
            return true
        } else {
            writePlaintextToPasteboard(rawText)
            return false
        }
    }

    public func copyToClipboard(_ text: String) {
        writePlaintextToPasteboard(text)
    }

    // MARK: - Pasteboard & CGEvent Helpers

    private func writePlaintextToPasteboard(_ text: String) {
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.setString(text, forType: .string)
    }

    private func snapshotPasteboard() -> [[NSPasteboard.PasteboardType: Data]] {
        let pb = NSPasteboard.general
        guard let items = pb.pasteboardItems else { return [] }
        return items.map { item in
            var dict: [NSPasteboard.PasteboardType: Data] = [:]
            for type in item.types {
                if let data = item.data(forType: type) {
                    dict[type] = data
                }
            }
            return dict
        }
    }

    private func restorePasteboard(_ snapshot: [[NSPasteboard.PasteboardType: Data]]) {
        guard !snapshot.isEmpty else { return }
        let pb = NSPasteboard.general
        pb.clearContents()
        let restoredItems: [NSPasteboardItem] = snapshot.map { dict in
            let item = NSPasteboardItem()
            for (type, data) in dict {
                item.setData(data, forType: type)
            }
            return item
        }
        pb.writeObjects(restoredItems)
    }

    private func postCommandKey(keyCode: CGKeyCode) -> Bool {
        guard let source = CGEventSource(stateID: .hidSystemState),
              let keyDown = CGEvent(keyboardEventSource: source, virtualKey: keyCode, keyDown: true),
              let keyUp = CGEvent(keyboardEventSource: source, virtualKey: keyCode, keyDown: false) else {
            return false
        }
        keyDown.flags = .maskCommand
        keyUp.flags = .maskCommand
        keyDown.post(tap: .cghidEventTap)
        keyUp.post(tap: .cghidEventTap)
        return true
    }

    private func armSafeUndoWindow(targetPID: Int32) {
        clearUndoWindow()
        lastInsertedTargetPID = targetPID
        lastInsertTimestamp = Date()
        userTypedAfterInsert = false
        postInsertKeyMonitor = NSEvent.addGlobalMonitorForEvents(matching: .keyDown) { [weak self] _ in
            Task { @MainActor in self?.userTypedAfterInsert = true }
        }
    }

    private func clearUndoWindow() {
        lastInsertedTargetPID = nil
        lastInsertTimestamp = nil
        userTypedAfterInsert = false
        if let monitor = postInsertKeyMonitor {
            NSEvent.removeMonitor(monitor)
            postInsertKeyMonitor = nil
        }
    }
}
