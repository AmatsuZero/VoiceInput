use crate::audio::{AudioPreprocessor, AudioRingBuffer, WavSpillWriter};
use crate::contract::{
    AsrEngine, CoreError, CoreEvent, CorePhase, CoreResult, CoreStateSnapshot, DenoiseMode,
    DictationContext, DictationRecord, DictationResult, InterruptionReason, PolishMode,
    SyncAdapter, SyncState,
};
use crate::diagnostics::{DiagnosticsLogger, LogCategory, LogLevel};
use crate::memory::MemoryBudgetGuard;
use crate::pipeline::PostProcessingPipeline;
use crate::storage::SqliteHistoryStore;
use crate::{MAX_DICTATION_DURATION_SECONDS, SAMPLE_RATE_HZ, WARNING_BEFORE_CAP_SECONDS};
use chrono::Utc;
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use uuid::Uuid;

pub type EventListener = Arc<dyn Fn(CoreEvent) + Send + Sync>;

struct CoordState {
    snapshot: CoreStateSnapshot,
    active_context: Option<DictationContext>,
    active_spill_writer: Option<WavSpillWriter>,
    emitted_cap_warning: bool,
    asr_engine: Arc<dyn AsrEngine>,
    post_processing: PostProcessingPipeline,
    listeners: Vec<EventListener>,
    recent_events: Vec<CoreEvent>,
}

/// Pure, zero-UI state machine coordinating dictation sessions, audio preprocessing,
/// VAD hallucination guarding, sequential ASR -> Polish orchestration, interruption recovery,
/// and non-blocking history persistence.
pub struct SessionCoordinator {
    state: Mutex<CoordState>,
    ring_buffer: AudioRingBuffer,
    preprocessor: AudioPreprocessor,
    history_store: Arc<SqliteHistoryStore>,
    memory_guard: Arc<MemoryBudgetGuard>,
    sync_adapter: Arc<dyn SyncAdapter>,
    logger: Arc<DiagnosticsLogger>,
    spill_directory: Option<PathBuf>,
    file_asr_engine: Option<Arc<dyn AsrEngine>>,
    max_duration_ms: usize,
    warning_threshold_ms: usize,
    min_interruption_recovery_speech_ms: usize,
}

impl SessionCoordinator {
    #[allow(clippy::too_many_arguments)]
    pub fn new(
        asr_engine: Arc<dyn AsrEngine>,
        post_processing: PostProcessingPipeline,
        history_store: Arc<SqliteHistoryStore>,
        memory_guard: Arc<MemoryBudgetGuard>,
        sync_adapter: Arc<dyn SyncAdapter>,
        logger: Arc<DiagnosticsLogger>,
        spill_directory: Option<PathBuf>,
        max_duration_seconds: usize,
        warning_before_cap_seconds: usize,
        minimum_clear_speech_ms: usize,
        min_interruption_recovery_speech_ms: usize,
    ) -> Self {
        let max_dur_s = max_duration_seconds.max(1);
        let max_duration_ms = max_dur_s * 1000;
        let warning_threshold_ms = max_dur_s.saturating_sub(warning_before_cap_seconds) * 1000;

        Self {
            state: Mutex::new(CoordState {
                snapshot: CoreStateSnapshot::default(),
                active_context: None,
                active_spill_writer: None,
                emitted_cap_warning: false,
                asr_engine,
                post_processing,
                listeners: Vec::new(),
                recent_events: Vec::new(),
            }),
            ring_buffer: AudioRingBuffer::new(SAMPLE_RATE_HZ, max_dur_s),
            preprocessor: AudioPreprocessor::new(SAMPLE_RATE_HZ, minimum_clear_speech_ms),
            history_store,
            memory_guard,
            sync_adapter,
            logger,
            spill_directory,
            file_asr_engine: None,
            max_duration_ms,
            warning_threshold_ms,
            min_interruption_recovery_speech_ms,
        }
    }

    pub fn with_defaults(
        asr_engine: Arc<dyn AsrEngine>,
        post_processing: PostProcessingPipeline,
        history_store: Arc<SqliteHistoryStore>,
        memory_guard: Arc<MemoryBudgetGuard>,
        sync_adapter: Arc<dyn SyncAdapter>,
        logger: Arc<DiagnosticsLogger>,
        spill_directory: Option<PathBuf>,
    ) -> Self {
        Self::new(
            asr_engine,
            post_processing,
            history_store,
            memory_guard,
            sync_adapter,
            logger,
            spill_directory,
            MAX_DICTATION_DURATION_SECONDS,
            WARNING_BEFORE_CAP_SECONDS,
            300,
            1000,
        )
    }

    /// Selects a dedicated engine for file transcription while keeping live capture independent.
    pub fn with_file_asr_engine(mut self, engine: Arc<dyn AsrEngine>) -> Self {
        self.file_asr_engine = Some(engine);
        self
    }

    pub fn add_event_listener(&self, listener: EventListener) {
        self.state.lock().expect("lock").listeners.push(listener);
    }

    pub fn drain_recent_events(&self) -> Vec<CoreEvent> {
        let mut g = self.state.lock().expect("lock");
        std::mem::take(&mut g.recent_events)
    }

    pub fn current_snapshot(&self) -> CoreStateSnapshot {
        self.state.lock().expect("lock").snapshot.clone()
    }

    pub fn active_engine_ids(&self) -> (String, String) {
        let g = self.state.lock().expect("lock");
        (
            g.asr_engine.engine_id().to_string(),
            g.post_processing.primary_polisher.polisher_id().to_string(),
        )
    }

    pub fn history_store(&self) -> &Arc<SqliteHistoryStore> {
        &self.history_store
    }

    pub fn memory_guard(&self) -> &Arc<MemoryBudgetGuard> {
        &self.memory_guard
    }

    pub fn logger(&self) -> &Arc<DiagnosticsLogger> {
        &self.logger
    }

    /// Hot-swaps local ASR / Polisher engines only when idle (never interrupts active dictation).
    pub fn swap_engines(
        &self,
        asr_engine: Arc<dyn AsrEngine>,
        post_processing: Option<PostProcessingPipeline>,
    ) -> bool {
        let mut g = self.state.lock().expect("lock");
        if g.snapshot.phase != CorePhase::Idle {
            return false;
        }
        let asr_id = asr_engine.engine_id().to_string();
        g.asr_engine = asr_engine;
        if let Some(pp) = post_processing {
            g.post_processing = pp;
        }
        let mut meta = BTreeMap::new();
        meta.insert("asr".to_string(), asr_id);
        self.logger.log(
            LogLevel::Info,
            LogCategory::State,
            "Swapped active local inference engines",
            None,
            meta,
        );
        true
    }

    pub fn release_models(&self) {
        let (asr, polisher) = {
            let g = self.state.lock().expect("lock");
            (
                g.asr_engine.clone(),
                g.post_processing.primary_polisher.clone(),
            )
        };
        asr.unload_if_possible();
        polisher.unload_if_possible();
    }

    // MARK: - Dictation Lifecycle Commands

    pub fn start_dictation(&self, context: DictationContext) -> bool {
        let mut events_to_fire = Vec::new();
        {
            let mut g = self.state.lock().expect("lock");
            if !matches!(
                g.snapshot.phase,
                CorePhase::Idle
                    | CorePhase::ReadyToInsert
                    | CorePhase::FallbackCopied
                    | CorePhase::InterruptedSaved
                    | CorePhase::Error
            ) {
                return false;
            }

            self.memory_guard.record_activity();
            self.ring_buffer.reset();
            self.preprocessor.reset();
            g.emitted_cap_warning = false;

            let resolved_mode = self
                .history_store
                .polish_mode_for_app(&context.target_app_bundle_id)
                .unwrap_or(context.polish_mode);

            let effective = DictationContext {
                polish_mode: resolved_mode,
                ..context
            };

            if let Some(ref dir) = self.spill_directory {
                let wav_path = dir.join(format!("session-{}.wav", effective.session_id));
                let writer = WavSpillWriter::new(wav_path, SAMPLE_RATE_HZ);
                if writer.did_fallback_to_memory() {
                    events_to_fire.push(CoreEvent::StorageFallbackWarning {
                        message: "临时录音落盘失败，已自动切换纯内存暂存".to_string(),
                    });
                    let mut meta = BTreeMap::new();
                    meta.insert(
                        "error".to_string(),
                        writer
                            .last_error_description()
                            .unwrap_or_else(|| "unknown".to_string()),
                    );
                    self.logger.log(
                        LogLevel::Warning,
                        LogCategory::Storage,
                        "WAV spill failed on open; running in memory-only mode",
                        Some(effective.session_id),
                        meta,
                    );
                }
                g.active_spill_writer = Some(writer);
            } else {
                g.active_spill_writer = None;
            }

            let snap = CoreStateSnapshot {
                phase: CorePhase::Listening,
                active_session_id: Some(effective.session_id),
                polish_mode: effective.polish_mode,
                elapsed_ms: 0,
                audio_level: 0.0,
                partial_text: String::new(),
                last_result: None,
                last_interruption_reason: None,
                cap_warning_seconds_remaining: None,
                error_message: None,
                triggered_by_mcp: effective.triggered_by_mcp,
            };

            let mut meta = BTreeMap::new();
            meta.insert(
                "target_app".to_string(),
                effective.target_app_bundle_id.clone(),
            );
            meta.insert(
                "polish_mode".to_string(),
                effective.polish_mode.as_str().to_string(),
            );
            meta.insert(
                "denoise_mode".to_string(),
                effective.denoise_mode.as_str().to_string(),
            );
            meta.insert(
                "mcp".to_string(),
                if effective.triggered_by_mcp {
                    "true"
                } else {
                    "false"
                }
                .to_string(),
            );
            self.logger.log(
                LogLevel::Info,
                LogCategory::State,
                "Dictation started",
                Some(effective.session_id),
                meta,
            );

            g.active_context = Some(effective);
            g.snapshot = snap.clone();
            events_to_fire.push(CoreEvent::StateChanged { snapshot: snap });
        }

        self.dispatch_events(events_to_fire);
        true
    }

    pub fn set_polish_mode(&self, mode: PolishMode, remember_for_current_app: bool) {
        let snap = {
            let mut g = self.state.lock().expect("lock");
            if let Some(ref mut ctx) = g.active_context {
                ctx.polish_mode = mode;
                if remember_for_current_app && ctx.target_app_bundle_id != "unknown" {
                    self.history_store
                        .set_polish_mode(mode, &ctx.target_app_bundle_id);
                }
            }
            g.snapshot.polish_mode = mode;
            g.snapshot.clone()
        };
        self.dispatch_events(vec![CoreEvent::StateChanged { snapshot: snap }]);
    }

    pub fn update_partial_transcript(&self, text: String) {
        let evs = {
            let mut g = self.state.lock().expect("lock");
            if g.snapshot.phase != CorePhase::Listening {
                return;
            }
            let Some(sid) = g.active_context.as_ref().map(|c| c.session_id) else {
                return;
            };
            g.snapshot.partial_text = text.clone();
            vec![
                CoreEvent::StateChanged {
                    snapshot: g.snapshot.clone(),
                },
                CoreEvent::PartialTranscript {
                    session_id: sid,
                    text,
                },
            ]
        };
        self.dispatch_events(evs);
    }

    /// Feeds incoming 16 kHz mono Int16 PCM frames into denoiser, VAD, RingBuffer & WAV spill.
    /// Automatically finalizes cleanly when the 10-minute hard cap is reached.
    pub fn append_audio_frame(&self, raw_samples: &[i16]) {
        if raw_samples.is_empty() {
            return;
        }
        let mut samples = raw_samples.to_vec();
        let (events_to_fire, hit_hard_cap) = {
            let mut g = self.state.lock().expect("lock");
            if g.snapshot.phase != CorePhase::Listening {
                return;
            }
            let Some(ctx) = g.active_context.clone() else {
                return;
            };

            let metrics = self.preprocessor.process(
                &mut samples,
                ctx.denoise_mode,
                ctx.system_voice_isolation_active,
            );
            let append_res = self.ring_buffer.append(&samples);

            let mut evs = Vec::new();
            if let Some(ref writer) = g.active_spill_writer {
                let was_fallback = writer.did_fallback_to_memory();
                let ok = writer.append(&samples);
                if !ok && !was_fallback {
                    evs.push(CoreEvent::StorageFallbackWarning {
                        message: "磁盘写入失败，已自动改用内存暂存".to_string(),
                    });
                    let mut meta = BTreeMap::new();
                    meta.insert(
                        "error".to_string(),
                        writer
                            .last_error_description()
                            .unwrap_or_else(|| "unknown".to_string()),
                    );
                    self.logger.log(
                        LogLevel::Warning,
                        LogCategory::Storage,
                        "WAV spill failed mid-recording; continuing in memory",
                        Some(ctx.session_id),
                        meta,
                    );
                }
            }

            let remaining_sec = if append_res.elapsed_ms >= self.warning_threshold_ms {
                Some(self.max_duration_ms.saturating_sub(append_res.elapsed_ms) / 1000)
            } else {
                None
            };

            if let Some(rem) = remaining_sec {
                if !g.emitted_cap_warning {
                    g.emitted_cap_warning = true;
                    evs.push(CoreEvent::CapCountdownWarning {
                        seconds_remaining: rem,
                    });
                }
            }

            g.snapshot.elapsed_ms = append_res.elapsed_ms;
            g.snapshot.audio_level = metrics.normalized_level;
            g.snapshot.cap_warning_seconds_remaining = remaining_sec;
            evs.push(CoreEvent::StateChanged {
                snapshot: g.snapshot.clone(),
            });
            evs.push(CoreEvent::AudioMetrics { metrics });

            let hit_cap =
                append_res.reached_hard_cap || append_res.elapsed_ms >= self.max_duration_ms;
            if hit_cap {
                let mut meta = BTreeMap::new();
                meta.insert("elapsed_ms".to_string(), append_res.elapsed_ms.to_string());
                self.logger.log(
                    LogLevel::Info,
                    LogCategory::Audio,
                    "Reached 10-minute hard dictation cap; auto-finalizing",
                    Some(ctx.session_id),
                    meta,
                );
            }
            (evs, hit_cap)
        };

        self.dispatch_events(events_to_fire);
        if hit_hard_cap {
            let _ = self.stop_dictation();
        }
    }

    /// Stops recording, runs VAD anti-hallucination guard, then executes sequential ASR -> Polish.
    pub fn stop_dictation(&self) -> Option<DictationResult> {
        let (ctx, used_mem_fallback, finalized_wav, asr_engine, post_processing) = {
            let mut g = self.state.lock().expect("lock");
            if g.snapshot.phase != CorePhase::Listening {
                return None;
            }
            let ctx = g.active_context.clone()?;
            let writer = g.active_spill_writer.take();
            let used_fallback = writer
                .as_ref()
                .map(|w| w.did_fallback_to_memory())
                .unwrap_or(false);
            let wav_path = writer.and_then(|w| w.finalize());
            (
                ctx,
                used_fallback,
                wav_path,
                g.asr_engine.clone(),
                g.post_processing.clone(),
            )
        };

        let pcm = self.ring_buffer.snapshot_all();
        let duration_ms = self.ring_buffer.elapsed_ms();
        let voiced_ms = self.preprocessor.voiced_duration_ms();

        // VAD anti-hallucination guard: reject pure background noise / < 0.3s speech
        if !self.preprocessor.has_clear_speech() {
            if let Some(ref p) = finalized_wav {
                let _ = fs::remove_file(p);
            }
            let snap = {
                let mut g = self.state.lock().expect("lock");
                g.active_context = None;
                g.snapshot = CoreStateSnapshot {
                    phase: CorePhase::Idle,
                    polish_mode: ctx.polish_mode,
                    ..CoreStateSnapshot::default()
                };
                g.snapshot.clone()
            };
            let mut meta = BTreeMap::new();
            meta.insert("duration_ms".to_string(), duration_ms.to_string());
            meta.insert("voiced_ms".to_string(), voiced_ms.to_string());
            self.logger.log(
                LogLevel::Info,
                LogCategory::Audio,
                "Rejected recording due to insufficient voiced speech (VAD guard)",
                Some(ctx.session_id),
                meta,
            );
            self.dispatch_events(vec![
                CoreEvent::StateChanged { snapshot: snap },
                CoreEvent::NoClearSpeechDetected {
                    session_id: ctx.session_id,
                    voiced_duration_ms: voiced_ms,
                },
            ]);
            return None;
        }

        let polishing_snap = {
            let mut g = self.state.lock().expect("lock");
            g.snapshot.phase = CorePhase::Polishing;
            g.snapshot.elapsed_ms = duration_ms;
            g.snapshot.audio_level = 0.0;
            g.snapshot.clone()
        };
        self.dispatch_events(vec![CoreEvent::StateChanged {
            snapshot: polishing_snap,
        }]);

        // Sequential Step 1: ASR
        match asr_engine.transcribe(&pcm, SAMPLE_RATE_HZ) {
            Ok(asr_output) => {
                let raw_text = asr_output.text.trim().to_string();
                if raw_text.is_empty() {
                    let snap = {
                        let mut g = self.state.lock().expect("lock");
                        g.active_context = None;
                        g.snapshot = CoreStateSnapshot {
                            phase: CorePhase::Idle,
                            polish_mode: ctx.polish_mode,
                            ..CoreStateSnapshot::default()
                        };
                        g.snapshot.clone()
                    };
                    self.dispatch_events(vec![
                        CoreEvent::StateChanged { snapshot: snap },
                        CoreEvent::NoClearSpeechDetected {
                            session_id: ctx.session_id,
                            voiced_duration_ms: voiced_ms,
                        },
                    ]);
                    return None;
                }

                // Sequential Step 2: Polish (auto-downgrades to RuleBasedPolisher under memory pressure)
                let dictionary = self.history_store.fetch_dictionary_entries();
                let (final_text, polisher_id) = post_processing.process(
                    &raw_text,
                    ctx.polish_mode,
                    &dictionary,
                    self.memory_guard.should_downgrade_polisher_to_rule_based(),
                    Some(&self.logger),
                    Some(ctx.session_id),
                );

                let now = Utc::now();
                let record_id = Uuid::new_v4();
                let record = DictationRecord {
                    id: record_id,
                    created_at: now,
                    updated_at: now,
                    deleted_at: None,
                    device_id: self.history_store.device_id.clone(),
                    sync_state: SyncState::LocalOnly,
                    app_bundle_id: ctx.target_app_bundle_id.clone(),
                    polish_mode: ctx.polish_mode,
                    raw_text: raw_text.clone(),
                    final_text: final_text.clone(),
                    duration_ms,
                    engine_id: asr_output.engine_id.clone(),
                    polisher_id: polisher_id.clone(),
                    audio_file_path: finalized_wav
                        .as_ref()
                        .map(|p| p.to_string_lossy().to_string()),
                    needs_recovery: false,
                };

                let persisted_ok = self.history_store.save_record(&record);
                self.sync_adapter.enqueue_change(record_id);

                let result = DictationResult {
                    session_id: ctx.session_id,
                    record_id,
                    raw_text,
                    final_text,
                    polish_mode: ctx.polish_mode,
                    duration_ms,
                    voiced_duration_ms: voiced_ms,
                    engine_id: asr_output.engine_id.clone(),
                    polisher_id: polisher_id.clone(),
                    target_app_bundle_id: ctx.target_app_bundle_id.clone(),
                    target_app_pid: ctx.target_app_pid,
                    storage_used_memory_fallback: used_mem_fallback || !persisted_ok,
                };

                self.memory_guard.record_activity();
                let ready_snap = {
                    let mut g = self.state.lock().expect("lock");
                    g.active_context = None;
                    g.snapshot = CoreStateSnapshot {
                        phase: CorePhase::ReadyToInsert,
                        active_session_id: None,
                        polish_mode: ctx.polish_mode,
                        elapsed_ms: duration_ms,
                        audio_level: 0.0,
                        partial_text: String::new(),
                        last_result: Some(result.clone()),
                        last_interruption_reason: None,
                        cap_warning_seconds_remaining: None,
                        error_message: None,
                        triggered_by_mcp: ctx.triggered_by_mcp,
                    };
                    g.snapshot.clone()
                };

                let mut evs = Vec::new();
                if !persisted_ok {
                    evs.push(CoreEvent::StorageFallbackWarning {
                        message: "历史记录写入受限，已改用应急日志暂存".to_string(),
                    });
                }
                evs.push(CoreEvent::StateChanged {
                    snapshot: ready_snap,
                });
                evs.push(CoreEvent::DictationCompleted {
                    result: result.clone(),
                });
                self.dispatch_events(evs);

                let mut meta = BTreeMap::new();
                meta.insert("duration_ms".to_string(), duration_ms.to_string());
                meta.insert("voiced_ms".to_string(), voiced_ms.to_string());
                meta.insert("asr".to_string(), asr_output.engine_id);
                meta.insert("polisher".to_string(), polisher_id);
                meta.insert(
                    "mem_fallback".to_string(),
                    if result.storage_used_memory_fallback {
                        "true"
                    } else {
                        "false"
                    }
                    .to_string(),
                );
                self.logger.log(
                    LogLevel::Info,
                    LogCategory::State,
                    "Dictation completed",
                    Some(ctx.session_id),
                    meta,
                );

                Some(result)
            }
            Err(err) => {
                // Preserve audio in recovery queue so user speech is NEVER lost on ASR failure or OOM!
                let now = Utc::now();
                let recovery_id = Uuid::new_v4();
                let recovery_record = DictationRecord {
                    id: recovery_id,
                    created_at: now,
                    updated_at: now,
                    deleted_at: None,
                    device_id: self.history_store.device_id.clone(),
                    sync_state: SyncState::LocalOnly,
                    app_bundle_id: ctx.target_app_bundle_id.clone(),
                    polish_mode: ctx.polish_mode,
                    raw_text: String::new(),
                    final_text: String::new(),
                    duration_ms,
                    engine_id: asr_engine.engine_id().to_string(),
                    polisher_id: "pending".to_string(),
                    audio_file_path: finalized_wav
                        .as_ref()
                        .map(|p| p.to_string_lossy().to_string()),
                    needs_recovery: true,
                };
                let _ = self.history_store.save_record(&recovery_record);

                let err_msg = err.to_string();
                let err_snap = {
                    let mut g = self.state.lock().expect("lock");
                    g.active_context = None;
                    g.snapshot = CoreStateSnapshot {
                        phase: CorePhase::Error,
                        polish_mode: ctx.polish_mode,
                        error_message: Some(err_msg.clone()),
                        ..CoreStateSnapshot::default()
                    };
                    g.snapshot.clone()
                };

                let mut meta = BTreeMap::new();
                meta.insert("error".to_string(), err_msg.clone());
                meta.insert("recovery_id".to_string(), recovery_id.to_string());
                self.logger.log(
                    LogLevel::Error,
                    LogCategory::Asr,
                    "ASR transcription failed; saved to recovery",
                    Some(ctx.session_id),
                    meta,
                );

                self.dispatch_events(vec![
                    CoreEvent::StateChanged { snapshot: err_snap },
                    CoreEvent::Error {
                        code: "asr_failed".to_string(),
                        message: err_msg,
                        recoverable: true,
                    },
                ]);
                None
            }
        }
    }

    pub fn cancel_dictation(&self) {
        let (sid, snap) = {
            let mut g = self.state.lock().expect("lock");
            if let Some(writer) = g.active_spill_writer.take() {
                if let Some(p) = writer.finalize() {
                    let _ = fs::remove_file(p);
                }
            }
            let sid = g.active_context.as_ref().map(|c| c.session_id);
            let mode = g
                .active_context
                .as_ref()
                .map(|c| c.polish_mode)
                .unwrap_or(g.snapshot.polish_mode);
            g.active_context = None;
            self.ring_buffer.reset();
            self.preprocessor.reset();
            g.snapshot = CoreStateSnapshot {
                phase: CorePhase::Idle,
                polish_mode: mode,
                ..CoreStateSnapshot::default()
            };
            (sid, g.snapshot.clone())
        };
        self.logger.log(
            LogLevel::Info,
            LogCategory::State,
            "Dictation cancelled by user",
            sid,
            BTreeMap::new(),
        );
        self.dispatch_events(vec![CoreEvent::StateChanged { snapshot: snap }]);
    }

    /// Handles incoming calls, meeting mic preemption, audio route loss, sleep/lock.
    /// Immediately stops capture, preserves >= 1.0s speech to recovery, and NEVER auto-pastes.
    pub fn handle_interruption(&self, reason: InterruptionReason) {
        let (ctx, finalized_wav, asr_id) = {
            let mut g = self.state.lock().expect("lock");
            if g.snapshot.phase != CorePhase::Listening {
                return;
            }
            let Some(ctx) = g.active_context.take() else {
                return;
            };
            let wav = g.active_spill_writer.take().and_then(|w| w.finalize());
            (ctx, wav, g.asr_engine.engine_id().to_string())
        };

        let duration_ms = self.ring_buffer.elapsed_ms();
        let voiced_ms = self.preprocessor.voiced_duration_ms();

        if voiced_ms >= self.min_interruption_recovery_speech_ms {
            let now = Utc::now();
            let record_id = Uuid::new_v4();
            let recovery = DictationRecord {
                id: record_id,
                created_at: now,
                updated_at: now,
                deleted_at: None,
                device_id: self.history_store.device_id.clone(),
                sync_state: SyncState::LocalOnly,
                app_bundle_id: ctx.target_app_bundle_id.clone(),
                polish_mode: ctx.polish_mode,
                raw_text: String::new(),
                final_text: String::new(),
                duration_ms,
                engine_id: asr_id,
                polisher_id: "pending".to_string(),
                audio_file_path: finalized_wav
                    .as_ref()
                    .map(|p| p.to_string_lossy().to_string()),
                needs_recovery: true,
            };
            let _ = self.history_store.save_record(&recovery);

            let snap = {
                let mut g = self.state.lock().expect("lock");
                g.snapshot = CoreStateSnapshot {
                    phase: CorePhase::InterruptedSaved,
                    polish_mode: ctx.polish_mode,
                    elapsed_ms: duration_ms,
                    last_interruption_reason: Some(reason),
                    ..CoreStateSnapshot::default()
                };
                g.snapshot.clone()
            };

            let mut meta = BTreeMap::new();
            meta.insert("reason".to_string(), reason.as_str().to_string());
            meta.insert("voiced_ms".to_string(), voiced_ms.to_string());
            self.logger.log(
                LogLevel::Warning,
                LogCategory::Interruption,
                "Dictation interrupted; speech saved to recovery without pasting",
                Some(ctx.session_id),
                meta,
            );

            self.dispatch_events(vec![
                CoreEvent::StateChanged { snapshot: snap },
                CoreEvent::InterruptedAndSaved {
                    record_id,
                    reason,
                    voiced_duration_ms: voiced_ms,
                },
            ]);
        } else {
            if let Some(ref p) = finalized_wav {
                let _ = fs::remove_file(p);
            }
            let snap = {
                let mut g = self.state.lock().expect("lock");
                g.snapshot = CoreStateSnapshot {
                    phase: CorePhase::Idle,
                    polish_mode: ctx.polish_mode,
                    last_interruption_reason: Some(reason),
                    ..CoreStateSnapshot::default()
                };
                g.snapshot.clone()
            };

            let mut meta = BTreeMap::new();
            meta.insert("reason".to_string(), reason.as_str().to_string());
            meta.insert("voiced_ms".to_string(), voiced_ms.to_string());
            self.logger.log(
                LogLevel::Info,
                LogCategory::Interruption,
                "Dictation interrupted before 1s speech; discarded safely",
                Some(ctx.session_id),
                meta,
            );
            self.dispatch_events(vec![CoreEvent::StateChanged { snapshot: snap }]);
        }
    }

    /// Re-runs ASR + Polish on a saved interruption/failure recovery record.
    pub fn retry_recovery(&self, record_id: Uuid) -> Option<DictationResult> {
        let pending = self
            .history_store
            .fetch_pending_recoveries()
            .into_iter()
            .find(|r| r.id == record_id)?;
        let path_str = pending.audio_file_path.as_deref()?;
        let pcm = WavSpillWriter::read_pcm16_16k_mono(Path::new(path_str)).ok()?;
        if pcm.is_empty() {
            return None;
        }

        let (asr_engine, post_processing) = {
            let g = self.state.lock().expect("lock");
            (g.asr_engine.clone(), g.post_processing.clone())
        };

        match asr_engine.transcribe(&pcm, SAMPLE_RATE_HZ) {
            Ok(asr_output) => {
                let dictionary = self.history_store.fetch_dictionary_entries();
                let (final_text, polisher_id) = post_processing.process(
                    &asr_output.text,
                    pending.polish_mode,
                    &dictionary,
                    self.memory_guard.should_downgrade_polisher_to_rule_based(),
                    Some(&self.logger),
                    None,
                );

                let mut updated = pending;
                updated.raw_text = asr_output.text.clone();
                updated.final_text = final_text.clone();
                updated.polisher_id = polisher_id.clone();
                updated.needs_recovery = false;
                updated.updated_at = Utc::now();
                let _ = self.history_store.save_record(&updated);

                let result = DictationResult {
                    session_id: Uuid::new_v4(),
                    record_id: updated.id,
                    raw_text: asr_output.text,
                    final_text,
                    polish_mode: updated.polish_mode,
                    duration_ms: updated.duration_ms,
                    voiced_duration_ms: updated.duration_ms,
                    engine_id: asr_output.engine_id,
                    polisher_id,
                    target_app_bundle_id: updated.app_bundle_id,
                    target_app_pid: 0,
                    storage_used_memory_fallback: self.history_store.is_degraded(),
                };
                self.dispatch_events(vec![CoreEvent::DictationCompleted {
                    result: result.clone(),
                }]);
                Some(result)
            }
            Err(err) => {
                self.dispatch_events(vec![CoreEvent::Error {
                    code: "recovery_failed".to_string(),
                    message: err.to_string(),
                    recoverable: true,
                }]);
                None
            }
        }
    }

    /// Transcribes a local WAV audio file 100% on-device through denoiser + active ASR + polisher
    /// (used by MCP `transcribe_audio_file` tool). Enforces 10-minute / 100 MB safety cap.
    pub fn transcribe_audio_file(
        &self,
        path: &Path,
        polish_mode: Option<PolishMode>,
    ) -> CoreResult<DictationResult> {
        let (asr_engine, post_processing, default_mode) = {
            let g = self.state.lock().expect("lock");
            if g.snapshot.phase == CorePhase::Listening || g.snapshot.phase == CorePhase::Polishing
            {
                return Err(CoreError::AudioError(
                    "Live dictation is currently active; try again once idle".into(),
                ));
            }
            (
                self.file_asr_engine
                    .as_ref()
                    .unwrap_or(&g.asr_engine)
                    .clone(),
                g.post_processing.clone(),
                g.snapshot.polish_mode,
            )
        };

        let mut pcm = WavSpillWriter::read_pcm16_16k_mono(path)?;
        if pcm.is_empty() {
            return Err(CoreError::AudioError(
                "Audio file contains zero PCM samples".into(),
            ));
        }

        let prep = AudioPreprocessor::new(SAMPLE_RATE_HZ, 300);
        let _ = prep.process(&mut pcm, DenoiseMode::Auto, false);
        let duration_ms = ((pcm.len() as u64) * 1000 / SAMPLE_RATE_HZ as u64) as usize;
        let voiced_ms = prep.voiced_duration_ms();
        if !prep.has_clear_speech() {
            return Err(CoreError::AudioError(format!(
                "No clear human speech detected in audio file (voiced={}ms < 300ms)",
                voiced_ms
            )));
        }

        let mode = polish_mode.unwrap_or(default_mode);
        let asr_output = asr_engine.transcribe(&pcm, SAMPLE_RATE_HZ)?;
        let dictionary = self.history_store.fetch_dictionary_entries();
        let (final_text, polisher_id) = post_processing.process(
            &asr_output.text,
            mode,
            &dictionary,
            self.memory_guard.should_downgrade_polisher_to_rule_based(),
            Some(&self.logger),
            None,
        );

        let now = Utc::now();
        let record_id = Uuid::new_v4();
        let record = DictationRecord {
            id: record_id,
            created_at: now,
            updated_at: now,
            deleted_at: None,
            device_id: self.history_store.device_id.clone(),
            sync_state: SyncState::LocalOnly,
            app_bundle_id: "mcp.transcribe_audio_file".to_string(),
            polish_mode: mode,
            raw_text: asr_output.text.clone(),
            final_text: final_text.clone(),
            duration_ms,
            engine_id: asr_output.engine_id.clone(),
            polisher_id: polisher_id.clone(),
            audio_file_path: Some(path.to_string_lossy().to_string()),
            needs_recovery: false,
        };
        let persisted_ok = self.history_store.save_record(&record);
        self.memory_guard.record_activity();

        Ok(DictationResult {
            session_id: Uuid::new_v4(),
            record_id,
            raw_text: asr_output.text,
            final_text,
            polish_mode: mode,
            duration_ms,
            voiced_duration_ms: voiced_ms,
            engine_id: asr_output.engine_id,
            polisher_id,
            target_app_bundle_id: "mcp.transcribe_audio_file".to_string(),
            target_app_pid: 0,
            storage_used_memory_fallback: !persisted_ok,
        })
    }

    pub fn mark_fallback_copied(&self) {
        let snap = {
            let mut g = self.state.lock().expect("lock");
            g.snapshot.phase = CorePhase::FallbackCopied;
            g.snapshot.clone()
        };
        self.dispatch_events(vec![CoreEvent::StateChanged { snapshot: snap }]);
    }

    pub fn return_to_idle(&self) {
        let snap = {
            let mut g = self.state.lock().expect("lock");
            g.snapshot.phase = CorePhase::Idle;
            g.snapshot.active_session_id = None;
            g.snapshot.triggered_by_mcp = false;
            g.snapshot.clone()
        };
        self.dispatch_events(vec![CoreEvent::StateChanged { snapshot: snap }]);
    }

    fn dispatch_events(&self, events: Vec<CoreEvent>) {
        if events.is_empty() {
            return;
        }
        let listeners = {
            let mut g = self.state.lock().expect("lock");
            g.recent_events.extend(events.iter().cloned());
            if g.recent_events.len() > 256 {
                let overflow = g.recent_events.len() - 256;
                g.recent_events.drain(0..overflow);
            }
            g.listeners.clone()
        };
        for ev in events {
            for listener in &listeners {
                listener(ev.clone());
            }
        }
    }
}
