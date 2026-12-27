---
trigger: glob
description: Swift 6.0, macOS 26+/Xcode 27.3 multi-worktree DerivedData isolation, C CRNNoise, and privacy rules
globs: "**/*.swift, project.yml, Package.swift, Packages/VoiceInputCore/Sources/CRNNoise/**"
---

# Swift 6.0 / macOS / Xcode 27.3 Rules

1. **Xcode 27 Multi-Worktree Parallel Build Isolation**:
   - Always run `xcodegen generate` (which runs `./scripts/harness/xcode-worktree-setup.sh`) before building in a worktree.
   - Every non-readonly `xcodebuild` command inside `.worktrees/*` MUST pass:
     ```bash
     WORKTREE_ROOT="$(git rev-parse --show-toplevel)"
     xcodebuild ... \
       -derivedDataPath "$WORKTREE_ROOT/DerivedData" \
       -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages"
     ```
   - Never target `~/Library/Developer/Xcode/DerivedData`. Keep `ModuleCache.noindex` and `SDKExplicitPrecompiledModules` local to the worktree; only `CompilationCache.noindex` is symlinked to the Xcode-build-scoped shared CAS directory.
2. **Swift 6 Concurrency & Safety**:
   - Respect Swift 6 strict concurrency (`Sendable`, `@MainActor`, actor isolation). Do not silence concurrency issues with unchecked hacks without an explicit safety justification.
3. **Formatting & Linting**:
   - Run `swiftformat` (config: `.swiftformat`) and `swiftlint lint --strict` (config: `.swiftlint.yml`) on all modified `.swift` files.
   - Run `clang-format` (config: `.clang-format`) on modified C files under `CRNNoise/`.
4. **Privacy Red Line**:
   - Never pass raw `transcript`, `rawText`, `audioBuffer`, `pcmSamples`, or tokens/secrets to `print`, `Logger`, `os_log`, or `NSLog` (annotate safe length/hash logs with `// harness:allow-redacted`).
