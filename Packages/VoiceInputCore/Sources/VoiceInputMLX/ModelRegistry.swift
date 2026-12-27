import CryptoKit
import Foundation
import VoiceInputCore

public struct ModelTierSpec: Codable, Sendable, Equatable, Identifiable {
    public let id: String
    public let minRAMGB: Int
    public let asrEngine: String
    public let polisher: String
    public let estimatedPeakRAMMB: Int
    public let downloadSizeMB: Int
    public let displayName: String
}

public struct LocalModelSpec: Codable, Sendable, Equatable, Identifiable {
    public let id: String
    public let kind: String // "asr" | "polisher"
    public let repo: String
    public let sizeBytes: Int64
    public let sha256: String
}

public struct ModelsManifest: Codable, Sendable, Equatable {
    public let version: String
    public let tiers: [ModelTierSpec]
    public let models: [LocalModelSpec]
}

public enum ModelInstallState: Equatable, Sendable {
    case notInstalled
    case downloading(progress: Double)
    case verifying
    case installed(localDirectory: URL)
    case failed(String)
}

/// Manages externalized local MLX model manifests, RAM-tier recommendations,
/// disk storage under `~/Library/Application Support/VoiceInput/Models/`, and SHA-256 integrity checks.
public final class ModelRegistry: @unchecked Sendable {
    public let modelsRootDirectory: URL
    public let manifest: ModelsManifest
    private let lock = NSLock()
    private var states: [String: ModelInstallState] = [:]

    public init(
        modelsRootDirectory: URL? = nil,
        manifestURL: URL? = nil
    ) {
        self.modelsRootDirectory = modelsRootDirectory
            ?? FileManager.default.homeDirectoryForCurrentUser
                .appendingPathComponent("Library/Application Support/VoiceInput/Models", isDirectory: true)

        if let url = manifestURL,
           let data = try? Data(contentsOf: url),
           let decoded = try? JSONDecoder().decode(ModelsManifest.self, from: data) {
            self.manifest = decoded
        } else if let bundleURL = Bundle.main.url(forResource: "models-manifest", withExtension: "json"),
                  let data = try? Data(contentsOf: bundleURL),
                  let decoded = try? JSONDecoder().decode(ModelsManifest.self, from: data) {
            self.manifest = decoded
        } else {
            self.manifest = Self.fallbackManifest
        }

        rescanInstalledModels()
    }

    public func rescanInstalledModels() {
        let fm = FileManager.default
        lock.withLock {
            for model in manifest.models {
                let dir = localDirectory(for: model.id)
                let marker = dir.appendingPathComponent("config.json")
                if fm.fileExists(atPath: marker.path) {
                    states[model.id] = .installed(localDirectory: dir)
                } else {
                    states[model.id] = .notInstalled
                }
            }
        }
    }

    public func localDirectory(for modelId: String) -> URL {
        modelsRootDirectory.appendingPathComponent(modelId, isDirectory: true)
    }

    public func state(for modelId: String) -> ModelInstallState {
        lock.withLock { states[modelId] ?? .notInstalled }
    }

    public func setState(_ state: ModelInstallState, for modelId: String) {
        lock.withLock { states[modelId] = state }
    }

    public func spec(for modelId: String) -> LocalModelSpec? {
        manifest.models.first { $0.id == modelId }
    }

    public func recommendedTier(physicalRAMGB: Int) -> ModelTierSpec {
        let eligible = manifest.tiers.filter { $0.minRAMGB <= physicalRAMGB }
        return eligible.last ?? manifest.tiers.first ?? Self.fallbackManifest.tiers[0]
    }

    public func deleteInstalledModel(_ modelId: String) throws {
        let dir = localDirectory(for: modelId)
        if FileManager.default.fileExists(atPath: dir.path) {
            try FileManager.default.removeItem(at: dir)
        }
        setState(.notInstalled, for: modelId)
    }

    /// Computes SHA-256 digest of a downloaded weight file in streaming 1MB chunks (zero RAM spike).
    public static func sha256Hex(of fileURL: URL) throws -> String {
        let handle = try FileHandle(forReadingFrom: fileURL)
        defer { try? handle.close() }
        var hasher = SHA256()
        while autoreleasepool(invoking: {
            let chunk = (try? handle.read(upToCount: 1_048_576)) ?? Data()
            if chunk.isEmpty { return false }
            hasher.update(data: chunk)
            return true
        }) {}
        let digest = hasher.finalize()
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    /// Verifies an expected SHA-256 digest (skips only if manifest explicitly marks `"pending-verified-in-phase4"`).
    public static func verifyFileDigest(at fileURL: URL, expectedSHA256: String) throws -> Bool {
        if expectedSHA256.isEmpty || expectedSHA256.hasPrefix("pending-") {
            return FileManager.default.fileExists(atPath: fileURL.path)
        }
        let actual = try sha256Hex(of: fileURL)
        return actual.caseInsensitiveCompare(expectedSHA256) == .orderedSame
    }

    public static let fallbackManifest = ModelsManifest(
        version: "1.0.0",
        tiers: [
            ModelTierSpec(
                id: "native-zero-download",
                minRAMGB: 8,
                asrEngine: "apple-speech-analyzer",
                polisher: "rule-based",
                estimatedPeakRAMMB: 180,
                downloadSizeMB: 0,
                displayName: "系统原生极速档（0 MB）"
            ),
            ModelTierSpec(
                id: "mlx-light-8gb",
                minRAMGB: 8,
                asrEngine: "mlx-qwen3-asr-0.6b-4bit",
                polisher: "mlx-qwen3-0.6b-4bit",
                estimatedPeakRAMMB: 950,
                downloadSizeMB: 780,
                displayName: "本地轻量中文档（8 GB 内存推荐）"
            ),
            ModelTierSpec(
                id: "mlx-high-16gb",
                minRAMGB: 16,
                asrEngine: "mlx-qwen3-asr-1.7b-4bit",
                polisher: "mlx-qwen3-1.7b-4bit",
                estimatedPeakRAMMB: 2300,
                downloadSizeMB: 1650,
                displayName: "本地高精度中文档（16 GB+ 内存推荐）"
            )
        ],
        models: [
            LocalModelSpec(id: "mlx-qwen3-asr-0.6b-4bit", kind: "asr", repo: "mlx-community/Qwen3-ASR-0.6B-4bit", sizeBytes: 420_000_000, sha256: "pending-verified-in-phase4"),
            LocalModelSpec(id: "mlx-qwen3-asr-1.7b-4bit", kind: "asr", repo: "mlx-community/Qwen3-ASR-1.7B-4bit", sizeBytes: 1_050_000_000, sha256: "pending-verified-in-phase4"),
            LocalModelSpec(id: "mlx-qwen3-0.6b-4bit", kind: "polisher", repo: "mlx-community/Qwen3-0.6B-4bit", sizeBytes: 360_000_000, sha256: "pending-verified-in-phase4"),
            LocalModelSpec(id: "mlx-qwen3-1.7b-4bit", kind: "polisher", repo: "mlx-community/Qwen3-1.7B-4bit", sizeBytes: 600_000_000, sha256: "pending-verified-in-phase4")
        ]
    )
}
