## 1. CPU reference

- [x] 1.1 Pin the SenseVoice graph, token table and two public WAVs. Run both fixtures locally with the upstream reference and record expected UTF-8 result hashes.
- [x] 1.2 Run the same reference fixtures on `windows-latest` and verify each expected hash. Run `git diff --check` and `make preflight` before publishing the verification branch. Windows run `52100699965` passed the two-fixture reference and full MVP verification.

## 2. Application integration

- [ ] 2.1 Add verified asset lookup, CPU session initialization and unload to `voiceinput-onnx`.
- [ ] 2.2 Implement and validate the pinned SenseVoice feature and CTC contract, then wire it to the existing WAV transcription entry point.
- [ ] 2.3 Run `cargo fmt --all -- --check`, `cargo clippy --workspace --all-targets -- -D warnings`, `cargo test --workspace` from `Windows/` and the x64 Windows release build.

## 3. Acceptance

- [ ] 3.1 Run the real VoiceInput WAV entry point for both fixtures and a missing/corrupt-asset case on Windows x64 CI. Verify result equality, privacy-safe logs and the existing release size limit.
- [ ] 3.2 Update README and record evidence before closing the change.
