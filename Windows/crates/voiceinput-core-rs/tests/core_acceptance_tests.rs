use chrono::Utc;
use std::collections::BTreeMap;
use std::fs;
use std::io::Read;
use std::path::PathBuf;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Arc;
use tempfile::tempdir;
use uuid::Uuid;
use voiceinput_core_rs::audio::{AudioPreprocessor, AudioRingBuffer, WavSpillWriter};
use voiceinput_core_rs::contract::{
    AsrEngine, AsrTranscriptionOutput, CoreError, CorePhase, CoreResult, DenoiseMode,
    DictationContext, DictationRecord, DictionaryEntry, InterruptionReason, NoopSyncAdapter,
    PolishMode, SyncState, TextPolisher,
};
use voiceinput_core_rs::coordinator::SessionCoordinator;
use voiceinput_core_rs::diagnostics::{DiagnosticsLogger, LogCategory, LogLevel};
use voiceinput_core_rs::memory::{MemoryBudgetGuard, MemoryPressureLevel, MemoryTier};
use voiceinput_core_rs::pipeline::{
    PersonalDictionaryApplier, PolishPromptCatalog, PostProcessingPipeline, RuleBasedPolisher,
};
use voiceinput_core_rs::storage::SqliteHistoryStore;
use zip::ZipArchive;

struct StubAsrEngine {
    id: String,
    response: String,
    unloads: Arc<AtomicUsize>,
}

impl AsrEngine for StubAsrEngine {
    fn engine_id(&self) -> &str {
        &self.id
    }
    fn transcribe(&self, _pcm: &[i16], _sr: i32) -> CoreResult<AsrTranscriptionOutput> {
        Ok(AsrTranscriptionOutput {
            text: self.response.clone(),
            engine_id: self.id.clone(),
            confidence: Some(0.98),
        })
    }
    fn unload_if_possible(&self) {
        self.unloads.fetch_add(1, Ordering::SeqCst);
    }
}

struct FailingAsrEngine;
impl AsrEngine for FailingAsrEngine {
    fn engine_id(&self) -> &str {
        "failing-asr"
    }
    fn transcribe(&self, _pcm: &[i16], _sr: i32) -> CoreResult<AsrTranscriptionOutput> {
        Err(CoreError::AsrFailed("Simulated OOM during ASR".into()))
    }
    fn unload_if_possible(&self) {}
}

struct HeavyStubPolisher {
    id: String,
    unloads: Arc<AtomicUsize>,
}

impl TextPolisher for HeavyStubPolisher {
    fn polisher_id(&self) -> &str {
        &self.id
    }
    fn polish(&self, raw: &str, _mode: PolishMode, _terms: &[String]) -> CoreResult<String> {
        Ok(format!("[LLM]{}", raw.trim()))
    }
    fn unload_if_possible(&self) {
        self.unloads.fetch_add(1, Ordering::SeqCst);
    }
}

struct RunawayPolisher;
impl TextPolisher for RunawayPolisher {
    fn polisher_id(&self) -> &str {
        "runaway-llm"
    }
    fn polish(&self, raw: &str, _mode: PolishMode, _terms: &[String]) -> CoreResult<String> {
        Ok(raw.repeat(12))
    }
    fn unload_if_possible(&self) {}
}

fn make_synthetic_speech_clip(sample_rate: usize, duration_secs: f32, noise_amp: f32) -> Vec<i16> {
    let total = (sample_rate as f32 * duration_secs) as usize;
    let mut rng: u64 = 0xCAFE_BABE_1234_5678;
    let mut next_noise = || -> f32 {
        rng = rng.wrapping_mul(6364136223846793005).wrapping_add(1442695040888963407);
        let u = ((rng >> 33) & 0x7FFF_FFFF) as f64 / (0x7FFF_FFFFu64 as f64);
        (u * 2.0 - 1.0) as f32
    };
    (0..total)
        .map(|i| {
            let t = i as f32 / sample_rate as f32;
            let noise = next_noise() * noise_amp;
            if t < 0.22 {
                return noise.clamp(-32768.0, 32767.0) as i16;
            }
            let env = 0.55 + 0.45 * (2.0 * std::f32::consts::PI * 3.5 * t).sin();
            let voice = (0.45 * (2.0 * std::f32::consts::PI * 420.0 * t).sin()
                + 0.35 * (2.0 * std::f32::consts::PI * 880.0 * t).sin()
                + 0.20 * (2.0 * std::f32::consts::PI * 1350.0 * t).sin())
                * 9000.0
                * env;
            (voice + noise).clamp(-32768.0, 32767.0) as i16
        })
        .collect()
}

// 1. Architecture Boundary Gate: voiceinput-core-rs must have ZERO Win32 / UI dependencies
#[test]
fn test_architecture_boundary_zero_win32_or_ui_deps() {
    let manifest_dir = PathBuf::from(env!("CARGO_MANIFEST_DIR"));
    let cargo_toml = fs::read_to_string(manifest_dir.join("Cargo.toml")).unwrap();
    let forbidden_deps = ["windows", "windows-sys", "winapi", "tauri", "webview2", "egui", "winit"];
    for dep in forbidden_deps {
        assert!(
            !cargo_toml.contains(dep),
            "voiceinput-core-rs Cargo.toml must NOT depend on UI/Win32 crate '{}'",
            dep
        );
    }

    let src_dir = manifest_dir.join("src");
    for entry in fs::read_dir(&src_dir).unwrap() {
        let path = entry.unwrap().path();
        if path.extension().and_then(|e| e.to_str()) == Some("rs") {
            let content = fs::read_to_string(&path).unwrap();
            for token in ["windows::", "windows_sys::", "HWND", "Direct2D", "WebView2"] {
                assert!(
                    !content.contains(token),
                    "voiceinput-core-rs source {:?} must NOT reference '{}'",
                    path,
                    token
                );
            }
        }
    }
}

// 2. Audio Pipeline: RingBuffer hard cap + WAVSpillWriter roundtrip & fault-injection fallback
#[test]
fn test_ring_buffer_and_wav_spill_roundtrip_and_fallback() {
    let buffer = AudioRingBuffer::new(16_000, 1);
    let r1 = buffer.append(&vec![1000i16; 6_000]);
    assert_eq!(r1.appended_count, 6_000);
    assert!(!r1.reached_hard_cap);
    assert_eq!(buffer.drain_unread().len(), 6_000);
    assert_eq!(buffer.drain_unread().len(), 0);

    let r2 = buffer.append(&vec![2000i16; 12_000]);
    assert_eq!(r2.appended_count, 10_000);
    assert!(r2.reached_hard_cap);
    assert_eq!(buffer.dropped_samples(), 2_000);
    assert_eq!(buffer.elapsed_ms(), 1000);

    let dir = tempdir().unwrap();
    let wav_path = dir.path().join("ok.wav");
    let writer = WavSpillWriter::new(wav_path.clone(), 16_000);
    let samples: Vec<i16> = (0..1600).map(|i| ((i % 200) * 100) as i16).collect();
    assert!(writer.append(&samples));
    let finalized = writer.finalize();
    assert_eq!(finalized.as_ref(), Some(&wav_path));
    assert!(!writer.did_fallback_to_memory());

    let read_back = WavSpillWriter::read_pcm16_16k_mono(&wav_path).unwrap();
    assert_eq!(read_back.len(), samples.len());
    for (a, b) in read_back.iter().zip(samples.iter()) {
        assert!((*a as i32 - *b as i32).abs() <= 1);
    }

    // Fault injection: regular file blocking parent directory
    let blocker = dir.path().join("blocker");
    fs::write(&blocker, b"x").unwrap();
    let broken = WavSpillWriter::new(blocker.join("sub/fail.wav"), 16_000);
    assert!(broken.did_fallback_to_memory());
    assert!(!broken.append(&samples));
    assert!(broken.finalize().is_none());
}

// 3. 5 Pure-Noise Profiles 100% Rejected by Shared Pure-C CRNNoise VAD Guard
#[test]
fn test_five_pure_noise_profiles_are_100_percent_rejected() {
    let sr = 16_000usize;
    let total = sr * 2;
    let mut rng: u64 = 0x1234_5678_9ABC_DEF0;
    let mut next_uniform = || -> f32 {
        rng = rng.wrapping_mul(6364136223846793005).wrapping_add(1442695040888963407);
        let u = ((rng >> 33) & 0x7FFF_FFFF) as f64 / (0x7FFF_FFFFu64 as f64);
        (u * 2.0 - 1.0) as f32
    };

    let white_noise: Vec<i16> = (0..total).map(|_| (next_uniform() * 1800.0) as i16).collect();
    let fan_hum: Vec<i16> = (0..total)
        .map(|i| {
            let t = i as f32 / sr as f32;
            ((2.0 * std::f32::consts::PI * 60.0 * t).sin() * 2600.0) as i16
        })
        .collect();
    let quiet_hiss: Vec<i16> = (0..total).map(|_| (next_uniform() * 35.0) as i16).collect();
    let key_clicks: Vec<i16> = (0..total)
        .map(|i| {
            let pos = i % 6400;
            if pos < 160 {
                (next_uniform() * 7000.0 * (1.0 - pos as f32 / 160.0)) as i16
            } else {
                (next_uniform() * 40.0) as i16
            }
        })
        .collect();
    let low_rumble: Vec<i16> = (0..total)
        .map(|i| {
            let t = i as f32 / sr as f32;
            let v = 0.6 * (2.0 * std::f32::consts::PI * 45.0 * t).sin()
                + 0.4 * (2.0 * std::f32::consts::PI * 70.0 * t).sin();
            (v * 3000.0) as i16
        })
        .collect();

    let profiles = [
        ("white_noise", white_noise),
        ("fan_hum_60hz", fan_hum),
        ("quiet_hiss", quiet_hiss),
        ("keyboard_clicks", key_clicks),
        ("low_rumble", low_rumble),
    ];

    for (name, mut clip) in profiles {
        let prep = AudioPreprocessor::new(16_000, 300);
        let _ = prep.process(&mut clip, DenoiseMode::Auto, false);
        assert!(
            !prep.has_clear_speech(),
            "Pure noise profile '{}' must be rejected (voiced_ms={})",
            name,
            prep.voiced_duration_ms()
        );
    }

    // Speech over noise must pass & respect system voice isolation bypass
    let speech = make_synthetic_speech_clip(16_000, 1.5, 500.0);
    let prep = AudioPreprocessor::new(16_000, 300);
    let mut auto_samples = speech.clone();
    let _ = prep.process(&mut auto_samples, DenoiseMode::Auto, false);
    assert!(prep.has_clear_speech(), "Clear speech must pass VAD");
    assert!(prep.denoiser_engaged_frames() > 0, "Auto denoiser should engage on elevated noise");

    let bypass_prep = AudioPreprocessor::new(16_000, 300);
    let mut bypass_samples = speech;
    let _ = bypass_prep.process(&mut bypass_samples, DenoiseMode::Strong, true);
    assert_eq!(bypass_prep.denoiser_engaged_frames(), 0, "Must bypass when system voice isolation active");
    assert!(bypass_prep.has_clear_speech());
}

// 4. Post-Processing, Dictionary & Runaway Expansion Sanity Guard
#[test]
fn test_post_processing_dictionary_and_runaway_guard() {
    let catalog = PolishPromptCatalog::builtin_default();
    assert!(catalog.spec(PolishMode::Written).unwrap().use_llm);
    assert!(!catalog.spec(PolishMode::Raw).unwrap().use_llm);

    let polisher = RuleBasedPolisher::new();
    let out = polisher
        .polish("嗯那个，我们我们下午三点哦不对改四点开会讨论onnx方案", PolishMode::Written, &[])
        .unwrap();
    assert!(!out.starts_with("嗯"));
    assert!(!out.contains("我们我们"));
    assert!(!out.contains("三点"));
    assert!(out.contains("四点"));
    assert!(out.contains(" onnx "));
    assert!(out.ends_with('。'));

    let dict = vec![DictionaryEntry {
        id: Uuid::new_v4(),
        term: "VoiceInput".into(),
        aliases: vec!["voice input".into(), "语音输入法项目".into()],
        created_at: Utc::now(),
        updated_at: Utc::now(),
        deleted_at: None,
        device_id: "win-test".into(),
        sync_state: SyncState::LocalOnly,
    }];
    let applier = PersonalDictionaryApplier::new();
    let replaced = applier.apply("请打开 voice input 和 语音输入法项目 测试", &dict);
    assert!(replaced.contains("VoiceInput"));
    assert!(!replaced.contains("voice input"));
    assert!(!replaced.contains("语音输入法项目"));

    // Runaway expansion sanity guard must downgrade to rule-based-v1
    let pipeline = PostProcessingPipeline::new(Arc::new(RunawayPolisher));
    let (final_text, used_id) = pipeline.process("嗯那个，今天推进 voice input 开发", PolishMode::Written, &dict, false, None, None);
    assert_eq!(used_id, RuleBasedPolisher::ID);
    assert!(final_text.contains("VoiceInput"));
}

// 5. SQLite 3 WAL Schema + Emergency JSONL Fallback & Startup Replay
#[test]
fn test_sqlite_wal_crud_and_emergency_journal_replay() {
    let dir = tempdir().unwrap();
    let db_path = dir.path().join("voiceinput.sqlite3");
    let store = SqliteHistoryStore::open(db_path.clone(), None, "win-dev-1".into());
    assert!(!store.is_degraded());

    let rec = DictationRecord {
        id: Uuid::new_v4(),
        created_at: Utc::now(),
        updated_at: Utc::now(),
        deleted_at: None,
        device_id: "win-dev-1".into(),
        sync_state: SyncState::LocalOnly,
        app_bundle_id: "code.exe".into(),
        polish_mode: PolishMode::Written,
        raw_text: "原始口语".into(),
        final_text: "书面整理结果。".into(),
        duration_ms: 2100,
        engine_id: "onnx-asr".into(),
        polisher_id: "rule-based-v1".into(),
        audio_file_path: None,
        needs_recovery: false,
    };
    assert!(store.save_record(&rec));
    let recent = store.fetch_recent(10, Some("code.exe"), Some("书面"));
    assert_eq!(recent.len(), 1);
    assert_eq!(recent[0].id, rec.id);

    store.set_polish_mode(PolishMode::LightCleanup, "wechat.exe");
    assert_eq!(store.polish_mode_for_app("wechat.exe"), Some(PolishMode::LightCleanup));

    // Degraded journal replay test: pre-seed emergency-history.jsonl and reopen
    let journal_path = dir.path().join("emergency-history.jsonl");
    let rec2 = DictationRecord {
        id: Uuid::new_v4(),
        final_text: "来自应急日志的记录。".into(),
        ..rec.clone()
    };
    fs::write(&journal_path, format!("{}\n", serde_json::to_string(&rec2).unwrap())).unwrap();

    let store2 = SqliteHistoryStore::open(db_path, Some(journal_path.clone()), "win-dev-1".into());
    assert!(!journal_path.exists(), "Emergency journal must be removed after clean replay");
    let all = store2.fetch_recent(10, None, None);
    assert_eq!(all.len(), 2);
}

// 6. Diagnostics 0-Byte Plaintext Leakage (1,000 entries + .zip bundle scan)
#[test]
fn test_diagnostics_zero_byte_plaintext_leakage_and_zip_export() {
    let dir = tempdir().unwrap();
    let log_dir = dir.path().join("logs");
    let out_dir = dir.path().join("export");
    let logger = DiagnosticsLogger::new(Some(log_dir.clone()), 5 * 1024 * 1024, 7, 500);

    let secrets = [
        "SECRET_USER_SPEECH_ALPHA_9911",
        "CONFIDENTIAL_CLIPBOARD_BETA_8822",
        "PRIVATE_PROMPT_GAMMA_7733",
    ];

    for i in 0..1000 {
        let mut meta = BTreeMap::new();
        meta.insert("rawText".into(), secrets[0].into());
        meta.insert("clipboard_content".into(), secrets[1].into());
        meta.insert("prompt".into(), secrets[2].into());
        meta.insert("round".into(), i.to_string());
        logger.log(
            LogLevel::Info,
            LogCategory::State,
            &format!("Session processed; transcript={}, clipboard={}", secrets[0], secrets[1]),
            Some(Uuid::new_v4()),
            meta,
        );
    }

    // Verify zero plaintext leakage across all JSONL files on disk
    for entry in fs::read_dir(&log_dir).unwrap() {
        let content = fs::read_to_string(entry.unwrap().path()).unwrap();
        for s in secrets {
            assert!(!content.contains(s), "Plaintext secret '{}' leaked into log file!", s);
        }
        assert!(content.contains("<redacted"));
    }

    // Export .zip diagnostics bundle and scan every entry inside the archive
    let zip_path = logger
        .export_diagnostics_zip(
            &out_dir,
            &format!("{{\"status\":\"ok\",\"note\":\"transcript={}\"}}", secrets[0]),
        )
        .unwrap();
    assert!(zip_path.exists());

    let mut archive = ZipArchive::new(fs::File::open(&zip_path).unwrap()).unwrap();
    assert!(archive.len() >= 2);
    for i in 0..archive.len() {
        let mut f = archive.by_index(i).unwrap();
        let mut buf = String::new();
        f.read_to_string(&mut buf).unwrap();
        for s in secrets {
            assert!(!buf.contains(s), "Plaintext secret '{}' leaked inside diagnostics .zip!", s);
        }
    }
}

// 7. 50-Round Continuous Dictation + Critical Memory Pressure 0-Drop + Interruption Recovery + File Transcription
#[test]
fn test_50_round_memory_pressure_zero_drop_and_interruption_recovery() {
    let dir = tempdir().unwrap();
    let store = Arc::new(SqliteHistoryStore::open(
        dir.path().join("soak.sqlite3"),
        None,
        "win-soak".into(),
    ));
    let logger = Arc::new(DiagnosticsLogger::default());
    let guard = Arc::new(MemoryBudgetGuard::new(
        8 * 1024 * 1024 * 1024, // 8 GB tier
        300.0,
        Some(logger.clone()),
        None,
    ));
    assert_eq!(guard.recommended_tier, MemoryTier::Light8GB);

    let asr_unloads = Arc::new(AtomicUsize::new(0));
    let polisher_unloads = Arc::new(AtomicUsize::new(0));
    let asr = Arc::new(StubAsrEngine {
        id: "onnx-sensevoice-int8".into(),
        response: "嗯那个，今天我们继续推进 Windows 版本开发".into(),
        unloads: asr_unloads.clone(),
    });
    let heavy_polisher = Arc::new(HeavyStubPolisher {
        id: "onnx-qwen2.5-1.5b".into(),
        unloads: polisher_unloads.clone(),
    });

    {
        let a = asr.clone();
        let p = heavy_polisher.clone();
        guard.register_unload_handler(Arc::new(move || {
            p.unload_if_possible();
            a.unload_if_possible();
        }));
    }

    let coord = SessionCoordinator::with_defaults(
        asr,
        PostProcessingPipeline::new(heavy_polisher),
        store.clone(),
        guard.clone(),
        Arc::new(NoopSyncAdapter),
        logger.clone(),
        Some(dir.path().join("spill")),
    );

    let speech = make_synthetic_speech_clip(16_000, 0.8, 120.0);

    for round in 0..50 {
        if round == 25 {
            guard.handle_memory_pressure(MemoryPressureLevel::Critical);
        }
        let ctx = DictationContext {
            target_app_bundle_id: "notepad.exe".into(),
            polish_mode: PolishMode::Written,
            ..DictationContext::default()
        };
        assert!(coord.start_dictation(ctx));
        coord.append_audio_frame(&speech);
        let res = coord.stop_dictation().expect("Round must not drop speech");
        if round < 25 {
            assert_eq!(res.polisher_id, "onnx-qwen2.5-1.5b");
        } else {
            assert_eq!(res.polisher_id, RuleBasedPolisher::ID, "Must downgrade under Critical pressure");
        }
    }

    assert!(polisher_unloads.load(Ordering::SeqCst) >= 1);
    assert!(asr_unloads.load(Ordering::SeqCst) >= 1);
    assert_eq!(store.fetch_recent(100, None, None).len(), 50);

    // Interruption recovery: >= 1s speech saved & recoverable without auto-pasting
    let long_speech = make_synthetic_speech_clip(16_000, 1.5, 120.0);
    assert!(coord.start_dictation(DictationContext::default()));
    coord.append_audio_frame(&long_speech);
    coord.handle_interruption(InterruptionReason::AudioRouteLost);
    assert_eq!(coord.current_snapshot().phase, CorePhase::InterruptedSaved);

    let pending = store.fetch_pending_recoveries();
    assert_eq!(pending.len(), 1);
    let recovered = coord.retry_recovery(pending[0].id).expect("Recovery must succeed");
    assert!(!recovered.final_text.is_empty());
    assert!(store.fetch_pending_recoveries().is_empty());

    // ASR OOM failure preserves audio in recovery queue instead of losing speech
    coord.return_to_idle();
    assert!(coord.swap_engines(Arc::new(FailingAsrEngine), None));
    assert!(coord.start_dictation(DictationContext::default()));
    coord.append_audio_frame(&long_speech);
    assert!(coord.stop_dictation().is_none());
    assert_eq!(coord.current_snapshot().phase, CorePhase::Error);
    assert_eq!(store.fetch_pending_recoveries().len(), 1);

    // Test transcribe_audio_file (complete WAV pipeline)
    coord.return_to_idle();
    assert!(coord.swap_engines(
        Arc::new(StubAsrEngine {
            id: "onnx-sensevoice-int8".into(),
            response: "本地音频文件转写成功".into(),
            unloads: Arc::new(AtomicUsize::new(0)),
        }),
        None
    ));
    let wav_path = dir.path().join("sample.wav");
    let writer = WavSpillWriter::new(wav_path.clone(), 16_000);
    assert!(writer.append(&long_speech));
    writer.finalize();
    let file_res = coord.transcribe_audio_file(&wav_path, Some(PolishMode::Written)).unwrap();
    assert_eq!(file_res.final_text, "本地音频文件转写成功。");
}
