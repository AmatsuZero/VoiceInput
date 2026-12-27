use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use thiserror::Error;
use uuid::Uuid;

#[derive(Debug, Error)]
pub enum CoreError {
    #[error("ASR failed: {0}")]
    AsrFailed(String),
    #[error("Polisher failed: {0}")]
    PolisherFailed(String),
    #[error("Audio error: {0}")]
    AudioError(String),
    #[error("Storage error: {0}")]
    StorageError(String),
    #[error("IO error: {0}")]
    Io(#[from] std::io::Error),
    #[error("Invalid argument: {0}")]
    InvalidArgument(String),
}

pub type CoreResult<T> = Result<T, CoreError>;

// MARK: - Core Enums

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum PolishMode {
    #[serde(rename = "raw")]
    Raw,
    #[serde(rename = "light_cleanup")]
    LightCleanup,
    #[serde(rename = "written")]
    Written,
}

impl PolishMode {
    pub fn as_str(&self) -> &'static str {
        match self {
            PolishMode::Raw => "raw",
            PolishMode::LightCleanup => "light_cleanup",
            PolishMode::Written => "written",
        }
    }

    pub fn from_str_opt(s: &str) -> Option<Self> {
        match s {
            "raw" => Some(PolishMode::Raw),
            "light_cleanup" => Some(PolishMode::LightCleanup),
            "written" => Some(PolishMode::Written),
            _ => None,
        }
    }

    pub fn display_name(&self) -> &'static str {
        match self {
            PolishMode::Raw => "原样转写",
            PolishMode::LightCleanup => "轻度去口癖",
            PolishMode::Written => "书面整理",
        }
    }

    pub fn short_badge(&self) -> &'static str {
        match self {
            PolishMode::Raw => "原样",
            PolishMode::LightCleanup => "轻度",
            PolishMode::Written => "书面",
        }
    }

    pub fn next(&self) -> Self {
        match self {
            PolishMode::LightCleanup => PolishMode::Written,
            PolishMode::Written => PolishMode::Raw,
            PolishMode::Raw => PolishMode::LightCleanup,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum DenoiseMode {
    #[serde(rename = "off")]
    Off,
    #[serde(rename = "auto")]
    Auto,
    #[serde(rename = "strong")]
    Strong,
}

impl DenoiseMode {
    pub fn as_str(&self) -> &'static str {
        match self {
            DenoiseMode::Off => "off",
            DenoiseMode::Auto => "auto",
            DenoiseMode::Strong => "strong",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum InterruptionReason {
    #[serde(rename = "incoming_call")]
    IncomingCall,
    #[serde(rename = "audio_route_lost")]
    AudioRouteLost,
    #[serde(rename = "audio_stream_dead")]
    AudioStreamDead,
    #[serde(rename = "system_sleep")]
    SystemSleep,
    #[serde(rename = "screen_locked")]
    ScreenLocked,
    #[serde(rename = "user_cancelled")]
    UserCancelled,
}

impl InterruptionReason {
    pub fn as_str(&self) -> &'static str {
        match self {
            InterruptionReason::IncomingCall => "incoming_call",
            InterruptionReason::AudioRouteLost => "audio_route_lost",
            InterruptionReason::AudioStreamDead => "audio_stream_dead",
            InterruptionReason::SystemSleep => "system_sleep",
            InterruptionReason::ScreenLocked => "screen_locked",
            InterruptionReason::UserCancelled => "user_cancelled",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum SyncState {
    #[serde(rename = "local_only")]
    LocalOnly,
    #[serde(rename = "pending_upload")]
    PendingUpload,
    #[serde(rename = "synced")]
    Synced,
}

impl SyncState {
    pub fn as_str(&self) -> &'static str {
        match self {
            SyncState::LocalOnly => "local_only",
            SyncState::PendingUpload => "pending_upload",
            SyncState::Synced => "synced",
        }
    }

    pub fn from_str_or_default(s: &str) -> Self {
        match s {
            "pending_upload" => SyncState::PendingUpload,
            "synced" => SyncState::Synced,
            _ => SyncState::LocalOnly,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum CorePhase {
    Idle,
    Listening,
    Polishing,
    ReadyToInsert,
    FallbackCopied,
    InterruptedSaved,
    Error,
}

impl CorePhase {
    pub fn as_str(&self) -> &'static str {
        match self {
            CorePhase::Idle => "idle",
            CorePhase::Listening => "listening",
            CorePhase::Polishing => "polishing",
            CorePhase::ReadyToInsert => "readyToInsert",
            CorePhase::FallbackCopied => "fallbackCopied",
            CorePhase::InterruptedSaved => "interruptedSaved",
            CorePhase::Error => "error",
        }
    }
}

// MARK: - Context, Commands & Events

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DictationContext {
    pub session_id: Uuid,
    pub target_app_bundle_id: String,
    pub target_app_pid: i32,
    pub polish_mode: PolishMode,
    pub denoise_mode: DenoiseMode,
    pub prompt_hint: Option<String>,
    pub triggered_by_mcp: bool,
    pub system_voice_isolation_active: bool,
}

impl Default for DictationContext {
    fn default() -> Self {
        Self {
            session_id: Uuid::new_v4(),
            target_app_bundle_id: "unknown".to_string(),
            target_app_pid: 0,
            polish_mode: PolishMode::Written,
            denoise_mode: DenoiseMode::Auto,
            prompt_hint: None,
            triggered_by_mcp: false,
            system_voice_isolation_active: false,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "camelCase")]
pub enum CoreCommand {
    StartDictation { context: DictationContext },
    StopDictation,
    CancelDictation,
    SetPolishMode { mode: PolishMode, app_bundle_id: Option<String> },
    HandleInterruption { reason: InterruptionReason },
    RetryRecovery { record_id: Uuid },
    ReleaseModels,
}

#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AudioLevelMetrics {
    pub rms_db: f32,
    pub noise_floor_db: f32,
    pub normalized_level: f32,
    pub is_speech: bool,
    pub denoiser_engaged: bool,
    pub elapsed_ms: usize,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DictationResult {
    pub session_id: Uuid,
    pub record_id: Uuid,
    pub raw_text: String,
    pub final_text: String,
    pub polish_mode: PolishMode,
    pub duration_ms: usize,
    pub voiced_duration_ms: usize,
    pub engine_id: String,
    pub polisher_id: String,
    pub target_app_bundle_id: String,
    pub target_app_pid: i32,
    pub storage_used_memory_fallback: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct CoreStateSnapshot {
    pub phase: CorePhase,
    pub active_session_id: Option<Uuid>,
    pub polish_mode: PolishMode,
    pub elapsed_ms: usize,
    pub audio_level: f32,
    pub partial_text: String,
    pub last_result: Option<DictationResult>,
    pub last_interruption_reason: Option<InterruptionReason>,
    pub cap_warning_seconds_remaining: Option<usize>,
    pub error_message: Option<String>,
    pub triggered_by_mcp: bool,
}

impl Default for CoreStateSnapshot {
    fn default() -> Self {
        Self {
            phase: CorePhase::Idle,
            active_session_id: None,
            polish_mode: PolishMode::Written,
            elapsed_ms: 0,
            audio_level: 0.0,
            partial_text: String::new(),
            last_result: None,
            last_interruption_reason: None,
            cap_warning_seconds_remaining: None,
            error_message: None,
            triggered_by_mcp: false,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(tag = "event", rename_all = "camelCase")]
pub enum CoreEvent {
    StateChanged {
        snapshot: CoreStateSnapshot,
    },
    AudioMetrics {
        metrics: AudioLevelMetrics,
    },
    PartialTranscript {
        session_id: Uuid,
        text: String,
    },
    DictationCompleted {
        result: DictationResult,
    },
    InterruptedAndSaved {
        record_id: Uuid,
        reason: InterruptionReason,
        voiced_duration_ms: usize,
    },
    NoClearSpeechDetected {
        session_id: Uuid,
        voiced_duration_ms: usize,
    },
    StorageFallbackWarning {
        message: String,
    },
    CapCountdownWarning {
        seconds_remaining: usize,
    },
    Error {
        code: String,
        message: String,
        recoverable: bool,
    },
}

// MARK: - Persistence Records (Cross-Platform SQLite Schema Compatible with macOS)

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DictationRecord {
    pub id: Uuid,
    pub created_at: DateTime<Utc>,
    pub updated_at: DateTime<Utc>,
    pub deleted_at: Option<DateTime<Utc>>,
    pub device_id: String,
    pub sync_state: SyncState,
    pub app_bundle_id: String,
    pub polish_mode: PolishMode,
    pub raw_text: String,
    pub final_text: String,
    pub duration_ms: usize,
    pub engine_id: String,
    pub polisher_id: String,
    pub audio_file_path: Option<String>,
    pub needs_recovery: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DictionaryEntry {
    pub id: Uuid,
    pub term: String,
    pub aliases: Vec<String>,
    pub created_at: DateTime<Utc>,
    pub updated_at: DateTime<Utc>,
    pub deleted_at: Option<DateTime<Utc>>,
    pub device_id: String,
    pub sync_state: SyncState,
}

// MARK: - Pluggable Engine & Sync Traits

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct AsrTranscriptionOutput {
    pub text: String,
    pub engine_id: String,
    pub confidence: Option<f32>,
}

pub trait AsrEngine: Send + Sync {
    fn engine_id(&self) -> &str;
    fn supports_streaming_partial(&self) -> bool {
        false
    }
    fn transcribe(&self, pcm_16k_mono: &[i16], sample_rate_hz: i32) -> CoreResult<AsrTranscriptionOutput>;
    fn unload_if_possible(&self);
}

pub trait TextPolisher: Send + Sync {
    fn polisher_id(&self) -> &str;
    fn polish(&self, raw_text: &str, mode: PolishMode, domain_terms: &[String]) -> CoreResult<String>;
    fn unload_if_possible(&self);
}

pub trait SyncAdapter: Send + Sync {
    fn adapter_id(&self) -> &str;
    fn enqueue_change(&self, record_id: Uuid);
    fn sync_now(&self) -> CoreResult<()>;
}

#[derive(Debug, Default)]
pub struct NoopSyncAdapter;

impl SyncAdapter for NoopSyncAdapter {
    fn adapter_id(&self) -> &str {
        "noop-offline"
    }

    fn enqueue_change(&self, _record_id: Uuid) {}

    fn sync_now(&self) -> CoreResult<()> {
        Ok(())
    }
}
