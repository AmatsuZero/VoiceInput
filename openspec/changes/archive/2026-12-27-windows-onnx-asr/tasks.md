## 1. CPU reference

- [x] 1.1 Pin the SenseVoice graph, token table and two public WAVs. Run both fixtures locally with the upstream reference and record expected UTF-8 result hashes.
- [x] 1.2 Run the same reference fixtures on `windows-latest` and verify each expected hash. Run `git diff --check` and `make preflight` before publishing the verification branch. Windows run `52100699965` passed the two-fixture reference and full MVP verification.

## 2. Application integration

- [x] 2.1 Add verified asset lookup, CPU session initialization and unload to `voiceinput-onnx`. Windows tests verified read sharing and blocked file replacement during verification.
- [x] 2.2 Implement and validate the pinned SenseVoice feature and CTC contract, then wire it to the existing WAV transcription entry point. Both fixture hashes matched the reference.
- [x] 2.3 Run `cargo fmt --all -- --check`, `cargo clippy --workspace --all-targets -- -D warnings`, `cargo test --workspace` from `Windows/` and the x64 Windows release build. Workspace tests, Windows release build and incremental Rust/C formatting passed. Whole-workspace formatting and strict Clippy reported existing main-branch Rust findings. Clippy completed with baseline warnings in advisory mode.

## 3. Acceptance

- [x] 3.1 Run the real VoiceInput WAV entry point for both fixtures and a missing/corrupt-asset case on Windows x64 CI. [Run 52102816301](https://github.com/AmatsuZero/VoiceInput/actions/runs/52102816301) verified both result hashes through the release app's MCP pipe, a missing model through MCP, corrupt-model rejection and session unload in the native test, no fixture transcript in app output or diagnostics, and a combined size of 2.87 MiB.
- [x] 3.2 Document the installation and explicit MCP opt-in in the README and link the release-app validation from the Windows MVP verification report.
