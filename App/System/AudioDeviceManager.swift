import AVFoundation
import CoreAudio
import Foundation
import VoiceInputCore

public struct AudioInputDevice: Identifiable, Hashable, Sendable {
    public let id: AudioDeviceID
    public let uid: String
    public let name: String
    public let isBuiltIn: Bool
    public let isBluetooth: Bool
    public let isSystemDefault: Bool

    public var transportLabel: String {
        if isBuiltIn { return "内置麦克风" }
        if isBluetooth { return "蓝牙" }
        return "外接音频"
    }
}

public enum MicrophonePreference: Equatable, Sendable {
    case followSystem
    case specificDeviceUID(String)

    public static let defaultsKey = "voiceinput.preferredMicUID"

    public static func load() -> MicrophonePreference {
        if let uid = UserDefaults.standard.string(forKey: defaultsKey), !uid.isEmpty {
            return .specificDeviceUID(uid)
        }
        return .followSystem
    }

    public func save() {
        switch self {
        case .followSystem:
            UserDefaults.standard.removeObject(forKey: Self.defaultsKey)
        case .specificDeviceUID(let uid):
            UserDefaults.standard.set(uid, forKey: Self.defaultsKey)
        }
    }
}

/// Enumerates CoreAudio input devices, binds stably by `AudioDeviceUID`, and automatically falls back
/// to Built-in Mic / system default whenever a chosen Bluetooth or USB mic disconnects.
@MainActor
public final class AudioDeviceManager: ObservableObject {
    @Published public private(set) var inputDevices: [AudioInputDevice] = []
    @Published public var preference: MicrophonePreference = MicrophonePreference.load() {
        didSet { preference.save() }
    }
    @Published public private(set) var activeDeviceName: String = "跟随系统默认"
    @Published public private(set) var didAutoFallback: Bool = false
    @Published public var autoFallbackToBuiltIn: Bool = true

    public var preferredDeviceUID: String? {
        if case .specificDeviceUID(let uid) = preference { return uid }
        return nil
    }

    public func selectDevice(uid: String?) {
        if let uid, !uid.isEmpty {
            preference = .specificDeviceUID(uid)
        } else {
            preference = .followSystem
        }
        refreshDevices()
    }

    public func setAutoFallback(_ enabled: Bool) {
        autoFallbackToBuiltIn = enabled
        refreshDevices()
    }

    public init() {
        refreshDevices()
    }

    public func refreshDevices() {
        let defaultID = Self.defaultInputDeviceID()
        let devices = Self.enumerateInputDevices(defaultDeviceID: defaultID)
        self.inputDevices = devices
        let resolved = resolveEffectiveDevice(from: devices)
        self.activeDeviceName = resolved.device?.name ?? "系统默认麦克风"
        self.didAutoFallback = resolved.usedFallback
    }

    public func resolveEffectiveDeviceID() -> (deviceID: AudioDeviceID?, device: AudioInputDevice?, usedFallback: Bool) {
        let resolved = resolveEffectiveDevice(from: inputDevices)
        return (resolved.device?.id, resolved.device, resolved.usedFallback)
    }

    /// Read-only check for macOS Control Center Voice Isolation status.
    public nonisolated static func isSystemVoiceIsolationActive() -> Bool {
        if #available(macOS 14.0, *) {
            return AVCaptureDevice.activeMicrophoneMode == .voiceIsolation
        }
        return false
    }

    private func resolveEffectiveDevice(from devices: [AudioInputDevice]) -> (device: AudioInputDevice?, usedFallback: Bool) {
        switch preference {
        case .followSystem:
            let def = devices.first(where: \.isSystemDefault) ?? devices.first
            return (def, false)
        case .specificDeviceUID(let uid):
            if let exact = devices.first(where: { $0.uid == uid }) {
                return (exact, false)
            }
            // Preferred device is offline: gracefully fall back to Built-in Mic or System Default
            let fallback = devices.first(where: \.isBuiltIn)
                ?? devices.first(where: \.isSystemDefault)
                ?? devices.first
            return (fallback, true)
        }
    }

    // MARK: - CoreAudio Queries

    public nonisolated static func defaultInputDeviceID() -> AudioDeviceID {
        var deviceID = AudioDeviceID(kAudioObjectUnknown)
        var size = UInt32(MemoryLayout<AudioDeviceID>.size)
        var address = AudioObjectPropertyAddress(
            mSelector: kAudioHardwarePropertyDefaultInputDevice,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        AudioObjectGetPropertyData(
            AudioObjectID(kAudioObjectSystemObject),
            &address,
            0,
            nil,
            &size,
            &deviceID
        )
        return deviceID
    }

    private nonisolated static func enumerateInputDevices(defaultDeviceID: AudioDeviceID) -> [AudioInputDevice] {
        var address = AudioObjectPropertyAddress(
            mSelector: kAudioHardwarePropertyDevices,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        var size: UInt32 = 0
        guard AudioObjectGetPropertyDataSize(AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size) == noErr,
              size > 0 else { return [] }

        let count = Int(size) / MemoryLayout<AudioDeviceID>.size
        var ids = Array(repeating: AudioDeviceID(0), count: count)
        guard AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size, &ids) == noErr else {
            return []
        }

        var result: [AudioInputDevice] = []
        for id in ids {
            guard hasInputChannels(deviceID: id) else { continue }
            let name = stringProperty(deviceID: id, selector: kAudioObjectPropertyName) ?? "未知麦克风"
            let uid = stringProperty(deviceID: id, selector: kAudioDevicePropertyDeviceUID) ?? "\(id)"
            let transport = uint32Property(deviceID: id, selector: kAudioDevicePropertyTransportType)
            let isBuiltIn = (transport == kAudioDeviceTransportTypeBuiltIn)
            let isBluetooth = (transport == kAudioDeviceTransportTypeBluetooth || transport == kAudioDeviceTransportTypeBluetoothLE)
            result.append(AudioInputDevice(
                id: id,
                uid: uid,
                name: name,
                isBuiltIn: isBuiltIn,
                isBluetooth: isBluetooth,
                isSystemDefault: id == defaultDeviceID
            ))
        }
        return result.sorted { lhs, rhs in
            if lhs.isBuiltIn != rhs.isBuiltIn { return lhs.isBuiltIn }
            return lhs.name < rhs.name
        }
    }

    private nonisolated static func hasInputChannels(deviceID: AudioDeviceID) -> Bool {
        var address = AudioObjectPropertyAddress(
            mSelector: kAudioDevicePropertyStreamConfiguration,
            mScope: kAudioDevicePropertyScopeInput,
            mElement: kAudioObjectPropertyElementMain
        )
        var size: UInt32 = 0
        guard AudioObjectGetPropertyDataSize(deviceID, &address, 0, nil, &size) == noErr, size > 0 else {
            return false
        }
        let raw = UnsafeMutableRawPointer.allocate(byteCount: Int(size), alignment: MemoryLayout<AudioBufferList>.alignment)
        defer { raw.deallocate() }
        guard AudioObjectGetPropertyData(deviceID, &address, 0, nil, &size, raw) == noErr else {
            return false
        }
        let list = raw.assumingMemoryBound(to: AudioBufferList.self)
        let buffers = UnsafeMutableAudioBufferListPointer(list)
        return buffers.reduce(0) { $0 + Int($1.mNumberChannels) } > 0
    }

    private nonisolated static func stringProperty(deviceID: AudioDeviceID, selector: AudioObjectPropertySelector) -> String? {
        var address = AudioObjectPropertyAddress(
            mSelector: selector,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        var value: Unmanaged<CFString>?
        var size = UInt32(MemoryLayout<Unmanaged<CFString>?>.size)
        guard AudioObjectGetPropertyData(deviceID, &address, 0, nil, &size, &value) == noErr,
              let cfStr = value?.takeRetainedValue() else { return nil }
        return cfStr as String
    }

    private nonisolated static func uint32Property(deviceID: AudioDeviceID, selector: AudioObjectPropertySelector) -> UInt32 {
        var address = AudioObjectPropertyAddress(
            mSelector: selector,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        var value: UInt32 = 0
        var size = UInt32(MemoryLayout<UInt32>.size)
        AudioObjectGetPropertyData(deviceID, &address, 0, nil, &size, &value)
        return value
    }
}

/// Real-time 16 kHz mono Int16 PCM capture engine using AVAudioEngine + CoreAudio device selection.
/// Intentionally does NOT enable macOS VPIO (avoids audio ducking & AirPods HFP distortion).
public final class AudioCaptureEngine: @unchecked Sendable {
    private let lock = NSLock()
    private var engine: AVAudioEngine?
    private var lastNonZeroTimestamp: Date = Date()
    private var isRunning = false
    private let targetFormat = AVAudioFormat(
        commonFormat: .pcmFormatInt16,
        sampleRate: Double(VoiceInputCoreInfo.sampleRateHz),
        channels: 1,
        interleaved: true
    )!

    public init() {}

    public var secondsSinceLastAudioActivity: TimeInterval {
        lock.withLock { Date().timeIntervalSince(lastNonZeroTimestamp) }
    }

    public func start(
        deviceID: AudioDeviceID?,
        onSamples: @escaping @Sendable ([Int16]) -> Void
    ) throws {
        stop()

        let audioEngine = AVAudioEngine()
        let inputNode = audioEngine.inputNode

        // Bind specific CoreAudio input device if requested
        if let devID = deviceID, devID != kAudioObjectUnknown, let au = inputNode.audioUnit {
            var mutableID = devID
            AudioUnitSetProperty(
                au,
                kAudioOutputUnitProperty_CurrentDevice,
                kAudioUnitScope_Global,
                0,
                &mutableID,
                UInt32(MemoryLayout<AudioDeviceID>.size)
            )
        }

        let hwFormat = inputNode.outputFormat(forBus: 0)
        guard hwFormat.sampleRate > 0, hwFormat.channelCount > 0 else {
            throw NSError(
                domain: "VoiceInput.AudioCapture",
                code: 2001,
                userInfo: [NSLocalizedDescriptionKey: "麦克风输入格式无效，请检查设备连接"]
            )
        }

        guard let converter = AVAudioConverter(from: hwFormat, to: targetFormat) else {
            throw NSError(
                domain: "VoiceInput.AudioCapture",
                code: 2002,
                userInfo: [NSLocalizedDescriptionKey: "无法初始化 16 kHz 音频采样转换器"]
            )
        }

        lock.withLock {
            lastNonZeroTimestamp = Date()
            isRunning = true
            engine = audioEngine
        }

        let outFmt = targetFormat
        inputNode.installTap(onBus: 0, bufferSize: 1024, format: hwFormat) { [weak self] buffer, _ in
            guard let self else { return }
            let ratio = outFmt.sampleRate / hwFormat.sampleRate
            let capacity = AVAudioFrameCount(ceil(Double(buffer.frameLength) * ratio)) + 32
            guard let outBuf = AVAudioPCMBuffer(pcmFormat: outFmt, frameCapacity: capacity) else { return }

            final class OneShot: @unchecked Sendable { var used = false }
            let shot = OneShot()
            var error: NSError?
            converter.convert(to: outBuf, error: &error) { _, outStatus in
                if shot.used {
                    outStatus.pointee = .noDataNow
                    return nil
                }
                shot.used = true
                outStatus.pointee = .haveData
                return buffer
            }

            guard error == nil, outBuf.frameLength > 0, let data = outBuf.int16ChannelData else { return }
            let count = Int(outBuf.frameLength)
            let samples = Array(UnsafeBufferPointer(start: data[0], count: count))
            let hasNonZero = samples.contains { $0 != 0 }
            if hasNonZero {
                self.lock.withLock { self.lastNonZeroTimestamp = Date() }
            }
            onSamples(samples)
        }

        audioEngine.prepare()
        try audioEngine.start()
    }

    public func stop() {
        let currentEngine: AVAudioEngine? = lock.withLock {
            isRunning = false
            let e = engine
            engine = nil
            return e
        }
        currentEngine?.inputNode.removeTap(onBus: 0)
        currentEngine?.stop()
    }
}
