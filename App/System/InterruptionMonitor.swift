import AppKit
import AVFoundation
import CoreAudio
import Foundation
import VoiceInputCore

/// Monitors all native macOS dictation interruption signals (note: `CXCallObserver` is iOS-only in Apple SDKs):
/// 1. CoreAudio default input device / hardware device list / hog-mode changes (Bluetooth HFP, FaceTime, Continuity calls)
/// 2. `AVAudioEngineConfigurationChange` (audio graph/sample-rate preemption by calls & meetings)
/// 3. Active call-app frontmost transitions (FaceTime / TelephonyUtilities coming to front mid-dictation)
/// 4. 2-second dead/zero-frame audio stream watchdog (WeChat / Tencent Meeting / Zoom mic preemption)
/// 5. System sleep, display sleep, and screen lock / fast-user-switch
@MainActor
public final class InterruptionMonitor {
    public var onInterruption: ((InterruptionReason) -> Void)?
    public var onAudioDevicesChanged: (() -> Void)?

    private var watchdogTask: Task<Void, Never>?
    nonisolated(unsafe) private var audioConfigObserver: NSObjectProtocol?
    nonisolated(unsafe) private var workspaceObservers: [NSObjectProtocol] = []
    private let logger: DiagnosticsLogger?

    nonisolated private static let callAppBundleIDs: Set<String> = [
        "com.apple.FaceTime",
        "com.apple.mobilephone",
        "com.apple.TelephonyUtilities"
    ]

    public init(logger: DiagnosticsLogger? = nil) {
        self.logger = logger
        installWorkspaceObservers()
        installAudioObservers()
    }

    deinit {
        watchdogTask?.cancel()
        if let obs = audioConfigObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        for obs in workspaceObservers {
            NSWorkspace.shared.notificationCenter.removeObserver(obs)
        }
    }

    /// Checks whether a system call app (FaceTime) is currently frontmost or active input device is hogged.
    public var hasActiveCall: Bool {
        if let frontBundle = NSWorkspace.shared.frontmostApplication?.bundleIdentifier,
           Self.callAppBundleIDs.contains(frontBundle) {
            return true
        }
        return isDefaultInputDeviceHogged()
    }

    public func startDeadStreamWatchdog(captureEngine: AudioCaptureEngine) {
        stopDeadStreamWatchdog()
        watchdogTask = Task { @MainActor [weak self] in
            // Grace period of 2.5s after mic start before enforcing 2.0s dead-stream guard
            try? await Task.sleep(for: .seconds(2.5))
            while !Task.isCancelled {
                if captureEngine.secondsSinceLastAudioActivity >= 2.0 {
                    self?.logger?.log(
                        .warning,
                        category: .interruption,
                        message: "Audio stream zero-frame watchdog triggered (>2s silence/preemption)"
                    )
                    self?.onInterruption?(.audioStreamDead)
                    break
                }
                if self?.isDefaultInputDeviceHogged() == true {
                    self?.logger?.log(
                        .warning,
                        category: .interruption,
                        message: "Input audio device hogged by another process"
                    )
                    self?.onInterruption?(.incomingCall)
                    break
                }
                try? await Task.sleep(for: .milliseconds(500))
            }
        }
    }

    public func stopDeadStreamWatchdog() {
        watchdogTask?.cancel()
        watchdogTask = nil
    }

    // MARK: - CoreAudio Hog Detection

    private func isDefaultInputDeviceHogged() -> Bool {
        let devID = AudioDeviceManager.defaultInputDeviceID()
        guard devID != kAudioObjectUnknown else { return false }
        var hogPID: pid_t = -1
        var size = UInt32(MemoryLayout<pid_t>.size)
        var addr = AudioObjectPropertyAddress(
            mSelector: kAudioDevicePropertyHogMode,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        let status = AudioObjectGetPropertyData(devID, &addr, 0, nil, &size, &hogPID)
        guard status == noErr else { return false }
        return hogPID != -1 && hogPID != ProcessInfo.processInfo.processIdentifier
    }

    // MARK: - System & Audio Observers

    private func installWorkspaceObservers() {
        let nc = NSWorkspace.shared.notificationCenter
        let sleepObs = nc.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.onInterruption?(.systemSleep) }
        }
        let screenObs = nc.addObserver(forName: NSWorkspace.screensDidSleepNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.onInterruption?(.screenLocked) }
        }
        let resignObs = nc.addObserver(forName: NSWorkspace.sessionDidResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.onInterruption?(.screenLocked) }
        }
        let activateObs = nc.addObserver(forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main) { [weak self] note in
            let app = note.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication
            guard let bundleId = app?.bundleIdentifier, Self.callAppBundleIDs.contains(bundleId) else { return }
            Task { @MainActor in
                self?.logger?.log(.warning, category: .interruption, message: "System call app activated; releasing mic", metadata: ["app": bundleId])
                self?.onInterruption?(.incomingCall)
            }
        }
        workspaceObservers = [sleepObs, screenObs, resignObs, activateObs]
    }

    private func installAudioObservers() {
        audioConfigObserver = NotificationCenter.default.addObserver(
            forName: .AVAudioEngineConfigurationChange,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                self?.onAudioDevicesChanged?()
                self?.onInterruption?(.audioRouteLost)
            }
        }

        var devicesAddr = AudioObjectPropertyAddress(
            mSelector: kAudioHardwarePropertyDevices,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        AudioObjectAddPropertyListenerBlock(
            AudioObjectID(kAudioObjectSystemObject),
            &devicesAddr,
            DispatchQueue.main
        ) { [weak self] _, _ in
            Task { @MainActor in
                self?.onAudioDevicesChanged?()
            }
        }

        var defaultInputAddr = AudioObjectPropertyAddress(
            mSelector: kAudioHardwarePropertyDefaultInputDevice,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        AudioObjectAddPropertyListenerBlock(
            AudioObjectID(kAudioObjectSystemObject),
            &defaultInputAddr,
            DispatchQueue.main
        ) { [weak self] _, _ in
            Task { @MainActor in
                self?.onAudioDevicesChanged?()
            }
        }
    }
}
