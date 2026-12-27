## Context

The Windows MCP file handler calls the session coordinator, which already handles WAV decoding, resampling, size limits and rule-based polishing. The application constructs a placeholder ASR adapter. The model registry has example manifest entries but lacks published hash values for the intended artifacts.

## Goals / Non-Goals

- Establish the expected result for one Mandarin and one English fixture on a Windows x64 CPU.
- Use the existing on-demand ONNX Runtime family and SenseVoice Small int8 graph in the app.
- Keep hardware acceptance, download UI and additional providers outside the first CPU integration.

## Decisions

- Use one pinned model revision and verify the model, token table and WAV fixtures before use. Run the upstream executable only as a reference on the Windows runner and compare UTF-8 output hashes in memory. Report fixture identity and pass status.
- Keep the app adapter in `voiceinput-onnx`. Load the validated runtime from its absolute install path, create a CPU session lazily, release sessions under the existing unload hook and propagate actionable errors on missing or invalid assets.
- Follow the pinned graph contract. Build 80-bin log mel features, apply low-frame-rate stacking and model CMVN, and pass the resulting float tensor with the int32 length, language and text-normalization tensors. Decode CTC scores with the pinned token table. Require fixture parity before enabling the app path.
- Use the verified model for the existing coordinator’s file-transcription path. Live capture keeps its existing ASR engine. Return results through the existing file-transcription response. Build and validate the Windows app entry path without changes to the macOS or MCP wire contracts.

## Risks / Trade-offs

- Reference execution validates artifacts and the runner. The app still needs its own CI check for feature parity, ORT session lifetime, WAV decoding and error handling.
- The 239 MB graph is fetched and verified on demand. Keep it outside source control and distributable binaries.
- Long input needs a bounded inference strategy. Apply the existing WAV input limits and infer in 30-second chunks to bound intermediate tensors. Continuous speech at a chunk boundary may reduce recognition quality.
