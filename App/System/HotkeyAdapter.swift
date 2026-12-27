import AppKit
import Carbon
import Foundation
import VoiceInputCore

public struct HotkeyCombo: Codable, Equatable, Sendable {
    public let keyCode: UInt32
    public let carbonModifiers: UInt32
    public let displayLabel: String

    public static let defaultOptionSpace = HotkeyCombo(
        keyCode: UInt32(kVK_Space),
        carbonModifiers: UInt32(optionKey),
        displayLabel: "⌥ Space"
    )
    public static let presetCmdShiftD = HotkeyCombo(
        keyCode: UInt32(kVK_ANSI_D),
        carbonModifiers: UInt32(cmdKey | shiftKey),
        displayLabel: "⌘ ⇧ D"
    )
    public static let presetCtrlOptSpace = HotkeyCombo(
        keyCode: UInt32(kVK_Space),
        carbonModifiers: UInt32(controlKey | optionKey),
        displayLabel: "⌃ ⌥ Space"
    )

    public static let fallbackPresets: [HotkeyCombo] = [
        .defaultOptionSpace,
        .presetCmdShiftD,
        .presetCtrlOptSpace
    ]

    public var isDangerousOrUnmodified: Bool {
        if carbonModifiers == 0 { return true }
        // Block essential system edit shortcuts (⌘C/V/X/Z/A/Q/W/Tab)
        if carbonModifiers == UInt32(cmdKey) {
            let blocked: Set<UInt32> = [
                UInt32(kVK_ANSI_C), UInt32(kVK_ANSI_V), UInt32(kVK_ANSI_X),
                UInt32(kVK_ANSI_Z), UInt32(kVK_ANSI_A), UInt32(kVK_ANSI_Q),
                UInt32(kVK_ANSI_W), UInt32(kVK_Tab)
            ]
            return blocked.contains(keyCode)
        }
        return false
    }
}

public enum HotkeyTriggerMode: String, Codable, Sendable, CaseIterable {
    case hybrid = "hybrid"       // Hold >= 350ms PTT, tap < 350ms Toggle
    case pushToTalk = "ptt"
    case toggle = "toggle"
}

public enum CancelGestureMode: String, Codable, Sendable, CaseIterable {
    case doubleEsc = "double_esc"
    case singleEsc = "single_esc"
    case disabled = "disabled"
}

public enum HotkeyValidationStatus: Equatable, Sendable {
    case valid
    case dangerousKey(String)
    case systemConflict(String)
    case registrationFailed(String)
}

/// Manages global Carbon hotkeys (zero Input Monitoring permission required),
/// CopySymbolicHotKeys conflict inspection, hybrid 350ms PTT/Toggle state,
/// double-Esc cancellation, and interactive "试按一次验证".
@MainActor
public final class HotkeyAdapter: ObservableObject {
    @Published public private(set) var currentCombo: HotkeyCombo
    @Published public var triggerMode: HotkeyTriggerMode = .hybrid
    @Published public var cancelGesture: CancelGestureMode = .doubleEsc
    @Published public private(set) var isAwaitingVerification: Bool = false

    public var onStartRequested: (() -> Void)?
    public var onStopRequested: (() -> Void)?
    public var onCancelRequested: (() -> Void)?
    public var onVerificationPassed: ((HotkeyCombo) -> Void)?

    nonisolated(unsafe) private var hotKeyRef: EventHotKeyRef?
    nonisolated(unsafe) private var eventHandlerRef: EventHandlerRef?
    private var keyDownTime: Date?
    private var isToggleRecording = false
    private var lastEscTime: Date?
    private var escLocalMonitor: Any?
    private var escGlobalMonitor: Any?
    private let logger: DiagnosticsLogger?

    private static weak var sharedInstance: HotkeyAdapter?
    private static let defaultsKey = "voiceinput.hotkeyCombo"

    public init(logger: DiagnosticsLogger? = nil) {
        self.logger = logger
        if let data = UserDefaults.standard.data(forKey: Self.defaultsKey),
           let saved = try? JSONDecoder().decode(HotkeyCombo.self, from: data) {
            self.currentCombo = saved
        } else {
            self.currentCombo = .defaultOptionSpace
        }
        Self.sharedInstance = self
        installCarbonHandler()
        registerWithAutoFallback()
        installEscCancelMonitor()
    }

    deinit {
        if let hk = hotKeyRef { UnregisterEventHotKey(hk) }
        if let handler = eventHandlerRef { RemoveEventHandler(handler) }
    }

    public func validate(_ combo: HotkeyCombo) -> HotkeyValidationStatus {
        if combo.isDangerousOrUnmodified {
            return .dangerousKey("属于系统基础编辑键或无修饰单键，禁止绑定")
        }
        if let conflictName = Self.detectSystemSymbolicConflict(combo) {
            return .systemConflict(conflictName)
        }
        return .valid
    }

    @discardableResult
    public func applyCombo(_ combo: HotkeyCombo) -> HotkeyValidationStatus {
        let validation = validate(combo)
        guard validation == .valid else { return validation }

        if let hk = hotKeyRef {
            UnregisterEventHotKey(hk)
            hotKeyRef = nil
        }

        let hotKeyID = EventHotKeyID(signature: OSType(0x5649_484B), id: 1) // 'VIHK'
        var newRef: EventHotKeyRef?
        let status = RegisterEventHotKey(
            combo.keyCode,
            combo.carbonModifiers,
            hotKeyID,
            GetApplicationEventTarget(),
            0,
            &newRef
        )
        guard status == noErr, let ref = newRef else {
            // Re-register previous working combo
            _ = tryRegisterRaw(currentCombo)
            return .registrationFailed("系统注册热键失败 (OSStatus \(status))")
        }

        hotKeyRef = ref
        currentCombo = combo
        if let data = try? JSONEncoder().encode(combo) {
            UserDefaults.standard.set(data, forKey: Self.defaultsKey)
        }
        logger?.log(.info, category: .hotkey, message: "Registered global hotkey", metadata: ["label": combo.displayLabel])
        return .valid
    }

    public func beginVerificationProbe(timeoutSeconds: Double = 4.0, onTimeout: @escaping @MainActor () -> Void) {
        isAwaitingVerification = true
        Task { @MainActor [weak self] in
            try? await Task.sleep(for: .seconds(timeoutSeconds))
            guard let self, self.isAwaitingVerification else { return }
            self.isAwaitingVerification = false
            onTimeout()
        }
    }

    public func resetDictationActiveFlag() {
        isToggleRecording = false
        keyDownTime = nil
    }

    // MARK: - Startup Auto-Fallback & System Conflict Inspection

    private func registerWithAutoFallback() {
        if applyCombo(currentCombo) == .valid {
            return
        }
        for fallback in HotkeyCombo.fallbackPresets where fallback != currentCombo {
            if applyCombo(fallback) == .valid {
                logger?.log(
                    .warning,
                    category: .hotkey,
                    message: "Default hotkey conflicted; auto-fell back",
                    metadata: ["fallback": fallback.displayLabel]
                )
                return
            }
        }
    }

    private func tryRegisterRaw(_ combo: HotkeyCombo) -> Bool {
        let hotKeyID = EventHotKeyID(signature: OSType(0x5649_484B), id: 1)
        var newRef: EventHotKeyRef?
        let status = RegisterEventHotKey(
            combo.keyCode,
            combo.carbonModifiers,
            hotKeyID,
            GetApplicationEventTarget(),
            0,
            &newRef
        )
        if status == noErr, let ref = newRef {
            hotKeyRef = ref
            return true
        }
        return false
    }

    /// Queries macOS `CopySymbolicHotKeys` to detect enabled system hotkeys (Spotlight, Input Source, Screenshot, etc.).
    public static func detectSystemSymbolicConflict(_ combo: HotkeyCombo) -> String? {
        var unmanaged: Unmanaged<CFArray>?
        guard CopySymbolicHotKeys(&unmanaged) == noErr,
              let list = unmanaged?.takeRetainedValue() as? [[String: Any]] else {
            return nil
        }

        let targetCocoaFlags = carbonToCocoaModifierMask(combo.carbonModifiers)
        for item in list {
            guard let enabled = item[kHISymbolicHotKeyEnabled] as? Bool, enabled else { continue }
            guard let code = item[kHISymbolicHotKeyCode] as? Int,
                  let mods = item[kHISymbolicHotKeyModifiers] as? UInt else { continue }
            let relevantMods = mods & (
                NSEvent.ModifierFlags.command.rawValue
                | NSEvent.ModifierFlags.option.rawValue
                | NSEvent.ModifierFlags.control.rawValue
                | NSEvent.ModifierFlags.shift.rawValue
            )
            if UInt32(code) == combo.keyCode && relevantMods == targetCocoaFlags {
                if combo.keyCode == UInt32(kVK_Space) && combo.carbonModifiers == UInt32(cmdKey) {
                    return "聚焦搜索 (Spotlight)"
                }
                if combo.keyCode == UInt32(kVK_Space) && combo.carbonModifiers == UInt32(controlKey) {
                    return "切换系统输入法"
                }
                return "macOS 系统保留快捷键"
            }
        }
        return nil
    }

    private static func carbonToCocoaModifierMask(_ carbon: UInt32) -> UInt {
        var mask: UInt = 0
        if (carbon & UInt32(cmdKey)) != 0 { mask |= NSEvent.ModifierFlags.command.rawValue }
        if (carbon & UInt32(optionKey)) != 0 { mask |= NSEvent.ModifierFlags.option.rawValue }
        if (carbon & UInt32(controlKey)) != 0 { mask |= NSEvent.ModifierFlags.control.rawValue }
        if (carbon & UInt32(shiftKey)) != 0 { mask |= NSEvent.ModifierFlags.shift.rawValue }
        return mask
    }

    // MARK: - Carbon Event Handling

    private func installCarbonHandler() {
        var specs = [
            EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed)),
            EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyReleased))
        ]
        InstallEventHandler(
            GetApplicationEventTarget(),
            { _, eventRef, _ -> OSStatus in
                guard let eventRef else { return noErr }
                let kind = GetEventKind(eventRef)
                Task { @MainActor in
                    if kind == UInt32(kEventHotKeyPressed) {
                        HotkeyAdapter.sharedInstance?.handleKeyDown()
                    } else if kind == UInt32(kEventHotKeyReleased) {
                        HotkeyAdapter.sharedInstance?.handleKeyUp()
                    }
                }
                return noErr
            },
            specs.count,
            &specs,
            nil,
            &eventHandlerRef
        )
    }

    private func handleKeyDown() {
        if isAwaitingVerification {
            isAwaitingVerification = false
            onVerificationPassed?(currentCombo)
            return
        }

        switch triggerMode {
        case .toggle:
            if isToggleRecording {
                isToggleRecording = false
                onStopRequested?()
            } else {
                isToggleRecording = true
                onStartRequested?()
            }
        case .pushToTalk:
            keyDownTime = Date()
            onStartRequested?()
        case .hybrid:
            if isToggleRecording {
                isToggleRecording = false
                keyDownTime = nil
                onStopRequested?()
            } else {
                keyDownTime = Date()
                onStartRequested?()
            }
        }
    }

    private func handleKeyUp() {
        guard let downAt = keyDownTime else { return }
        keyDownTime = nil
        let heldMs = Date().timeIntervalSince(downAt) * 1000.0

        switch triggerMode {
        case .pushToTalk:
            onStopRequested?()
        case .hybrid:
            if heldMs >= 350.0 {
                // Push-to-talk: release ends dictation
                isToggleRecording = false
                onStopRequested?()
            } else {
                // Short tap (< 350ms): stay in toggle recording until next press
                isToggleRecording = true
            }
        case .toggle:
            break
        }
    }

    private func installEscCancelMonitor() {
        escGlobalMonitor = NSEvent.addGlobalMonitorForEvents(matching: .keyDown) { [weak self] event in
            guard event.keyCode == UInt16(kVK_Escape) else { return }
            Task { @MainActor in self?.handleEscPressed() }
        }
        escLocalMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            if event.keyCode == UInt16(kVK_Escape) {
                Task { @MainActor in self?.handleEscPressed() }
            }
            return event
        }
    }

    private func handleEscPressed() {
        switch cancelGesture {
        case .disabled:
            return
        case .singleEsc:
            resetDictationActiveFlag()
            onCancelRequested?()
        case .doubleEsc:
            let now = Date()
            if let prev = lastEscTime, now.timeIntervalSince(prev) <= 0.45 {
                lastEscTime = nil
                resetDictationActiveFlag()
                onCancelRequested?()
            } else {
                lastEscTime = now
            }
        }
    }
}
