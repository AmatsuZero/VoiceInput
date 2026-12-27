# windows-offline-wav-asr Specification

## Purpose

Provide local CPU transcription for supported WAV files on Windows x64 through VoiceInput's file-transcription interface.

## Requirements

### Requirement: Offline WAV transcription on Windows

On Windows x64, the application SHALL transcribe supported WAV input on CPU through its existing file-transcription entry point when a verified local SenseVoice model and compatible runtime are installed.

#### Scenario: Transcribe a supported WAV with installed assets

- **WHEN** a caller submits a supported WAV and the verified model, token table and runtime are available
- **THEN** the application returns recognized text through the existing response contract
- **AND** inference runs locally and the application logs no raw audio or transcript

#### Scenario: Missing or invalid local assets

- **WHEN** a required model, token table or runtime is absent or cannot be verified
- **THEN** the application reports an actionable error without submitting audio to any external service
