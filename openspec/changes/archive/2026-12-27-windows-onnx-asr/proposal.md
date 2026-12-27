## Why

The Windows prototype parses WAV files and reaches the ASR engine contract, but the configured adapter returns an unavailable-model error. An x64 runner can verify the inference path using public speech fixtures while physical hardware is unavailable.

## What Changes

- Establish a repeatable Windows CPU reference for the pinned SenseVoice Small int8 model using public Mandarin and English WAV fixtures.
- Connect the installed SenseVoice model and ONNX Runtime to the existing Windows WAV transcription path, using the existing validation and post-processing contracts.
- Verify the real application path in Windows CI with known fixtures, redacted output and a failure case for unavailable or invalid assets.

## Capabilities

### New Capabilities

- `windows-offline-wav-asr`: Offline CPU transcription of supported WAV files using an installed and verified Windows SenseVoice model.

### Modified Capabilities

## Impact

- `win`: Windows ASR adapter and app configuration of its existing coordinator.
- `harness`: Windows runner reference and application smoke checks. The upstream recognizer is only a reference tool on the runner.
- `spec`: Acceptance criteria for local WAV transcription.
- Physical capture, Bluetooth, cross-app insertion, DirectML, additional models, and model download UX remain outside this change.
- Use the approved runtime and model families. Dependency, signing, permission and wire-protocol changes remain outside scope.
