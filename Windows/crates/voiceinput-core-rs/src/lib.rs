//! Pure, zero-UI, zero-Win32 shared Rust core for VoiceInput.
//!
//! Aligns 100% with the macOS `VoiceInputCore` contract:
//! - Pure-C `CRNNoise` denoiser & VAD hallucination guard (single source of truth)
//! - 19.2 MB / 10-minute bounded `AudioRingBuffer` + `WavSpillWriter`
//! - `RuleBasedPolisher` + `PersonalDictionaryApplier` + `PostProcessingPipeline`
//! - SQLite 3 WAL 3-table schema + `emergency-history.jsonl` fallback & replay
//! - Strictly privacy-redacted rolling JSONL `DiagnosticsLogger` + `.zip` export
//! - `MemoryBudgetGuard` + `SessionCoordinator` pure state machine

pub mod audio;
pub mod contract;
pub mod coordinator;
pub mod diagnostics;
pub mod memory;
pub mod pipeline;
pub mod storage;

pub const CORE_VERSION: &str = "0.2.0-windows-mvp";
pub const SAMPLE_RATE_HZ: i32 = 16_000;
pub const MAX_DICTATION_DURATION_SECONDS: usize = 600;
pub const WARNING_BEFORE_CAP_SECONDS: usize = 30;
pub const MAX_AUDIO_FILE_SECONDS: usize = 600;
pub const MAX_AUDIO_FILE_BYTES: u64 = 100 * 1024 * 1024;
