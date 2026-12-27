import Foundation

public enum VoiceInputCoreInfo {
    public static let version = "0.1.0-mvp"
    public static let sampleRateHz: Int32 = 16_000
    public static let maxDictationDurationSeconds: Int = 600 // 10 minutes hard cap
    public static let warningBeforeCapSeconds: Int = 30
}
