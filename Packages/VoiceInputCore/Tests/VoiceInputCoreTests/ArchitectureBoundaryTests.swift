import Foundation
import XCTest

final class ArchitectureBoundaryTests: XCTestCase {
    func testCorePackagesContainZeroPlatformUIImports() throws {
        let testFileURL = URL(fileURLWithPath: #filePath)
        // Tests/VoiceInputCoreTests/ArchitectureBoundaryTests.swift -> Packages/VoiceInputCore/Sources
        let packageRoot = testFileURL
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let sourcesDir = packageRoot.appendingPathComponent("Sources")

        let forbiddenImports = [
            "import AppKit",
            "import SwiftUI",
            "import Carbon",
            "import Cocoa",
            "import UIKit"
        ]

        let targetDirs = ["VoiceInputCore", "VoiceInputMLX", "VoiceInputMCP"]
        let fm = FileManager.default
        var scannedCount = 0

        for target in targetDirs {
            let dirURL = sourcesDir.appendingPathComponent(target)
            guard let enumerator = fm.enumerator(
                at: dirURL,
                includingPropertiesForKeys: [.isRegularFileKey]
            ) else {
                XCTFail("Expected target directory at \(dirURL.path)")
                continue
            }

            for case let fileURL as URL in enumerator where fileURL.pathExtension == "swift" {
                scannedCount += 1
                let content = try String(contentsOf: fileURL, encoding: .utf8)
                let lines = content.components(separatedBy: .newlines)
                for (index, rawLine) in lines.enumerated() {
                    let trimmed = rawLine.trimmingCharacters(in: .whitespaces)
                    for forbidden in forbiddenImports {
                        XCTAssertFalse(
                            trimmed == forbidden || trimmed.hasPrefix(forbidden + "."),
                            "Architecture violation in \(fileURL.lastPathComponent):\(index + 1): found '\(trimmed)'"
                        )
                    }
                }
            }
        }

        XCTAssertGreaterThanOrEqual(scannedCount, 3, "Boundary guard should scan all core Swift targets")
    }
}
