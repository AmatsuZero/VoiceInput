import AppKit
import AVFoundation
import Foundation
import os
import Speech
import VoiceInputCore

// MARK: - macOS 27.3 Permission Inspector

public struct PermissionSnapshot: Codable, Sendable, Equatable {
    public let microphoneGranted: Bool
    public let speechRecognitionGranted: Bool
    public let appProtectionOverrideGranted: Bool
    public let inputMonitoringGranted: Bool
}

@MainActor
public final class PermissionInspector: ObservableObject {
    @Published public private(set) var snapshot = PermissionSnapshot(
        microphoneGranted: false,
        speechRecognitionGranted: false,
        appProtectionOverrideGranted: false,
        inputMonitoringGranted: false
    )

    public init() {
        refresh()
    }

    public func refresh() {
        let mic = AVCaptureDevice.authorizationStatus(for: .audio) == .authorized
        let speech = SFSpeechRecognizer.authorizationStatus() == .authorized
        let override = AXIsProcessTrusted()
        let inputMon = CGPreflightListenEventAccess()
        snapshot = PermissionSnapshot(
            microphoneGranted: mic,
            speechRecognitionGranted: speech,
            appProtectionOverrideGranted: override,
            inputMonitoringGranted: inputMon
        )
    }

    public func requestMicrophonePermission() async -> Bool {
        let granted = await AVCaptureDevice.requestAccess(for: .audio)
        refresh()
        return granted
    }

    public func requestSpeechPermission() async -> Bool {
        await withCheckedContinuation { continuation in
            SFSpeechRecognizer.requestAuthorization { status in
                Task { @MainActor in
                    self.refresh()
                    continuation.resume(returning: status == .authorized)
                }
            }
        }
    }

    public func openSystemSettings(pane: String) {
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?\(pane)") {
            NSWorkspace.shared.open(url)
        }
    }
}

// MARK: - OSLog Bridge & One-Click Redacted Diagnostics Bundle Exporter

public final class OSLogDiagnosticsSink: DiagnosticsSink {
    private let subsystem = "com.daubert.voiceinput.app"

    public init() {}

    public func write(entry: LogEntry) {
        let logger = os.Logger(subsystem: subsystem, category: entry.category.rawValue)
        let metaSummary = entry.metadata.map { "\($0.key)=\($0.value)" }.sorted().joined(separator: " ")
        let line = metaSummary.isEmpty ? entry.message : "\(entry.message) [\(metaSummary)]"
        switch entry.level {
        case .debug: logger.debug("\(line, privacy: .public)")
        case .info: logger.info("\(line, privacy: .public)")
        case .warning: logger.warning("\(line, privacy: .public)")
        case .error: logger.error("\(line, privacy: .public)")
        }
    }
}

public struct DiagnosticsEnvironmentSummary: Codable, Sendable {
    public let exportedAt: String
    public let appVersion: String
    public let macOSVersion: String
    public let physicalMemoryGB: Double
    public let currentFootprintMB: Double
    public let memoryTier: String
    public let memoryPressure: String
    public let activeEngine: String
    public let activePolisher: String
    public let activeMicrophone: String
    public let hotkey: String
    public let permissions: PermissionSnapshot
    public let logUsedMemoryFallback: Bool
    public let privacyNotice: String
}

/// Packages recent redacted JSONL logs, environment summary, and up to 3 `.ips` crash reports
/// into a single user-friendly `.zip` without asking users to hunt for hidden folders.
public final class DiagnosticsExporter: Sendable {
    public let logDirectory: URL

    public init(logDirectory: URL) {
        self.logDirectory = logDirectory
    }

    public static func defaultLogDirectory() -> URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Logs/VoiceInput", isDirectory: true)
    }

    @MainActor
    public func exportInteractiveZip(
        logger: DiagnosticsLogger,
        summary: DiagnosticsEnvironmentSummary
    ) -> URL? {
        let formatter = DateFormatter()
        formatter.dateFormat = "yyyyMMdd-HHmm"
        let defaultFilename = "VoiceInput-Diagnostics-\(formatter.string(from: Date())).zip"

        let panel = NSSavePanel()
        panel.title = "导出脱敏诊断包"
        panel.message = "仅包含运行状态、权限、内存与报错日志，绝不包含任何语音录音、转写文本或剪贴板内容。"
        panel.nameFieldStringValue = defaultFilename
        panel.directoryURL = FileManager.default.urls(for: .desktopDirectory, in: .userDomainMask).first
        panel.canCreateDirectories = true

        guard panel.runModal() == .OK, let destURL = panel.url else {
            return nil
        }

        do {
            try createZip(at: destURL, logger: logger, summary: summary)
            NSWorkspace.shared.activateFileViewerSelecting([destURL])
            return destURL
        } catch {
            logger.log(.error, category: .storage, message: "Failed to export diagnostics zip", metadata: ["error": error.localizedDescription])
            return nil
        }
    }

    public func createZip(
        at destinationZipURL: URL,
        logger: DiagnosticsLogger,
        summary: DiagnosticsEnvironmentSummary
    ) throws {
        let fm = FileManager.default
        let stagingDir = fm.temporaryDirectory.appendingPathComponent("VoiceInput-Diag-\(UUID().uuidString)", isDirectory: true)
        try fm.createDirectory(at: stagingDir, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: stagingDir) }

        // 1. Write environment summary JSON
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        let summaryData = try encoder.encode(summary)
        try summaryData.write(to: stagingDir.appendingPathComponent("diagnostics-summary.json"), options: .atomic)

        // 2. Copy last 48h rolling JSONL files (already strictly redacted)
        let cutoff = Date().addingTimeInterval(-48 * 3600)
        if let files = try? fm.contentsOfDirectory(at: logDirectory, includingPropertiesForKeys: [.contentModificationDateKey]) {
            for file in files where file.pathExtension == "jsonl" {
                if let mtime = (try? file.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate,
                   mtime >= cutoff {
                    try? fm.copyItem(at: file, to: stagingDir.appendingPathComponent(file.lastPathComponent))
                }
            }
        }

        // 3. Always include latest in-memory ring snapshot (covers disk-full fallback too)
        let memJSONL = logger.exportRecentJSONL(limit: 500)
        try Data(memJSONL.utf8).write(to: stagingDir.appendingPathComponent("recent-memory-ring.jsonl"), options: .atomic)

        // 4. Include up to 3 recent macOS crash reports for VoiceInput (if any)
        let crashDir = fm.homeDirectoryForCurrentUser.appendingPathComponent("Library/Logs/DiagnosticReports", isDirectory: true)
        if let reports = try? fm.contentsOfDirectory(at: crashDir, includingPropertiesForKeys: [.contentModificationDateKey]) {
            let matching = reports
                .filter { $0.lastPathComponent.hasPrefix("VoiceInput") && $0.pathExtension == "ips" }
                .sorted { lhs, rhs in
                    let lDate = (try? lhs.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate ?? .distantPast
                    let rDate = (try? rhs.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate ?? .distantPast
                    return lDate > rDate
                }
                .prefix(3)
            for report in matching {
                try? fm.copyItem(at: report, to: stagingDir.appendingPathComponent(report.lastPathComponent))
            }
        }

        // 5. Compress staging folder with macOS built-in `ditto`
        if fm.fileExists(atPath: destinationZipURL.path) {
            try fm.removeItem(at: destinationZipURL)
        }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/ditto")
        process.arguments = ["-c", "-k", "--sequesterRsrc", "--keepParent", stagingDir.path, destinationZipURL.path]
        try process.run()
        process.waitUntilExit()
        guard process.terminationStatus == 0 else {
            throw NSError(domain: "VoiceInput.Diagnostics", code: Int(process.terminationStatus), userInfo: nil)
        }
    }
}
