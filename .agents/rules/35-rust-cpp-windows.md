---
trigger: glob
description: Windows Rust and C/C++ formatting, clippy, worktree target isolation, RAII safety, and privacy rules
globs: "**/*.rs, Cargo.toml, Cargo.lock, **/*.cpp, **/*.cc, **/*.hpp, **/*.c, **/*.h, CMakeLists.txt"
---

# Windows Native (Rust & C/C++) Rules

1. **Multi-Worktree Build Cache Isolation**:
   - **Rust**: Never point `CARGO_TARGET_DIR` from multiple worktrees to the same mutable directory (causes Cargo lock contention and clobbered artifacts). Keep `target/` per-worktree; optionally configure `RUSTC_WRAPPER=sccache` in local `AGENTS.override.md` for shared content-addressed compilation caching.
   - **C/C++**: Keep CMake build trees inside worktree-local `cmake-build-*` or `build/` directories.
2. **Formatting & Static Analysis**:
   - **Rust**: Format with `rustfmt` (`rustfmt.toml`) and verify with `cargo clippy --all-targets -- -D warnings` and `cargo test`.
   - **C/C++**: Format with `clang-format` (`.clang-format`); verify with `clang-format --dry-run --Werror`.
3. **Memory, Concurrency & Win32 Safety**:
   - Minimize `unsafe` blocks in Rust; every `unsafe` block must include a `// SAFETY:` comment explaining invariants.
   - In C/C++, wrap Win32 handles, COM interfaces, and audio buffers in RAII types; never leak raw handles or ignore error return codes.
4. **Privacy Red Line**:
   - Never log raw `transcript`, `rawText`, `audioBuffer`, `pcmSamples`, or tokens/secrets via `println!`, `dbg!`, `tracing::`, `log::`, `printf`, `std::cout`, or `OutputDebugString` (annotate safe metadata logs with `// harness:allow-redacted`).
