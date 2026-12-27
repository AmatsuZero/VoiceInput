---
trigger: always_on
description: Cross-platform soft-constraint toolchain and architecture baseline (macOS Xcode/Swift, Windows Rust/C++, Go, Node/pnpm) without Docker lock-in
---

# Unified Toolchain Baseline (Soft Constraint, No Docker Lock-In)

The repository records canonical minimum and recommended local toolchain versions in `harness.toolchain.json` to keep macOS and Windows developer machines aligned without requiring Docker containers.

1. **Baseline Matrix** (see `harness.toolchain.json`):
   - **Shared / Harness / Extension**: Node.js `>= 22.0` (recommended `24.x`), pnpm `>= 10.0` (recommended `12.x`), Biome `2.6.x` (pinned in `BrowserExtension/package.json`).
   - **macOS Native (`app` / `core` / `mcp`)**: macOS `26.0+` (Apple Silicon `arm64`), Xcode `>= 27.0` (recommended `27.3`), Swift `>= 6.0`, XcodeGen `>= 2.42` (recommended `2.49.x`), `swiftformat`, `swiftlint`.
   - **Cross-Platform Bridge (`bridge`)**: Go `>= 1.26` (`CGO_ENABLED=0`, targeting `darwin/arm64`, `windows/amd64`, `windows/arm64`).
   - **Windows Native (`win`)**: Windows 11 (`x64` / `arm64`), Rust `>= 1.85` (Edition 2024 stable), Cargo `>= 1.85`, CMake `>= 3.28` (C++20 / MSVC 2022 or Clang), `clang-format >= 18`.
2. **Soft Enforcement**:
   - Run `make doctor` (or `node scripts/harness/doctor-toolchain.mjs`) to verify local toolchain alignment.
   - `SessionStart` and `mr-preflight` emit non-blocking drift warnings when an installed tool is older than the baseline in `harness.toolchain.json`.
   - Do not upgrade language editions, deployment targets, or toolchain minimums casually; update `harness.toolchain.json` in the same PR when an intentional baseline upgrade is approved.
   - Developer-specific toolchain paths (e.g., custom MSVC/Xcode path, `RUSTC_WRAPPER=sccache`) belong in gitignored `AGENTS.override.md`.
