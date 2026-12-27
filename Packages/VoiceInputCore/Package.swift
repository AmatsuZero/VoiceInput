// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "VoiceInputCore",
    platforms: [
        .macOS("26.0")
    ],
    products: [
        .library(name: "VoiceInputCore", targets: ["VoiceInputCore"]),
        .library(name: "VoiceInputMLX", targets: ["VoiceInputMLX"]),
        .library(name: "VoiceInputMCP", targets: ["VoiceInputMCP"])
    ],
    targets: [
        .target(
            name: "CRNNoise",
            publicHeadersPath: "include"
        ),
        .target(
            name: "VoiceInputCore",
            dependencies: ["CRNNoise"],
            linkerSettings: [
                .linkedLibrary("sqlite3")
            ]
        ),
        .target(
            name: "VoiceInputMLX",
            dependencies: ["VoiceInputCore"]
        ),
        .target(
            name: "VoiceInputMCP",
            dependencies: ["VoiceInputCore"]
        ),
        .testTarget(
            name: "VoiceInputCoreTests",
            dependencies: [
                "VoiceInputCore",
                "VoiceInputMLX",
                "VoiceInputMCP"
            ]
        )
    ]
)
