use chrono::Utc;
use serde::Serialize;
use std::collections::BTreeMap;
use std::env;
use std::fs;
use std::path::PathBuf;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Arc;
use std::time::Instant;
use tempfile::tempdir;
use uuid::Uuid;
use voiceinput_core_rs::audio::AudioPreprocessor;
use voiceinput_core_rs::contract::{
    AsrEngine, AsrTranscriptionOutput, CoreResult, DenoiseMode, DictationContext, DictationRecord,
    DictationResult, DictionaryEntry, NoopSyncAdapter, PolishMode, SyncState, TextPolisher,
};
use voiceinput_core_rs::coordinator::SessionCoordinator;
use voiceinput_core_rs::diagnostics::{DiagnosticsLogger, LogCategory, LogLevel};
use voiceinput_core_rs::memory::{MemoryBudgetGuard, MemoryPressureLevel};
use voiceinput_core_rs::pipeline::{PostProcessingPipeline, RuleBasedPolisher};
use voiceinput_core_rs::storage::SqliteHistoryStore;
use voiceinput_core_rs::CORE_VERSION;
use voiceinput_mcp::router::{McpBackendDelegate, McpProtocolRouter, McpStatusSnapshot};
use voiceinput_mcp::transport::{
    send_single_request, start_local_mcp_server, verify_endpoint_acl_current_user_only,
};

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct BenchmarkReport {
    version: String,
    platform: String,
    arch: String,
    timestamp_utc: String,
    gates_all_passed: bool,
    working_set_mb: f64,
    audio_denoise_60s_ms: f64,
    audio_denoise_rtf: f64,
    pure_noise_profiles_rejected: usize,
    pure_noise_profiles_total: usize,
    post_process_200_p50_ms: f64,
    post_process_200_p95_ms: f64,
    dictionary_hit_rate_pct: f64,
    sqlite_500_writes_p50_ms: f64,
    sqlite_100_queries_p50_ms: f64,
    diagnostics_1000_entries_ms: f64,
    diagnostics_plaintext_leak_bytes: usize,
    mcp_100_roundtrips_p50_ms: f64,
    mcp_acl_verified: String,
    soak_50_rounds_completed: usize,
    soak_50_rounds_dropped: usize,
    soak_critical_downgraded_to_rules: bool,
    soak_working_set_delta_mb: f64,
}

fn current_rss_mb() -> f64 {
    #[cfg(windows)]
    unsafe {
        use windows_sys::Win32::System::ProcessStatus::{
            K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS,
        };
        use windows_sys::Win32::System::Threading::GetCurrentProcess;
        let mut pmc: PROCESS_MEMORY_COUNTERS = std::mem::zeroed();
        pmc.cb = std::mem::size_of::<PROCESS_MEMORY_COUNTERS>() as u32;
        if K32GetProcessMemoryInfo(GetCurrentProcess(), &mut pmc, pmc.cb) != 0 {
            return pmc.WorkingSetSize as f64 / 1_048_576.0;
        }
        0.0
    }
    #[cfg(not(windows))]
    {
        0.0
    }
}

fn percentile_ms(samples: &mut [f64], p: f64) -> f64 {
    if samples.is_empty() {
        return 0.0;
    }
    samples.sort_by(|a, b| a.partial_cmp(b).unwrap_or(std::cmp::Ordering::Equal));
    let idx = ((samples.len() as f64 * p).floor() as usize).min(samples.len() - 1);
    samples[idx]
}

fn make_speech(sr: usize, secs: f32) -> Vec<i16> {
    let total = (sr as f32 * secs) as usize;
    (0..total)
        .map(|i| {
            let t = i as f32 / sr as f32;
            if t < 0.22 {
                return 80i16;
            }
            let env = 0.55 + 0.45 * (2.0 * std::f32::consts::PI * 3.5 * t).sin();
            let v = (0.45 * (2.0 * std::f32::consts::PI * 420.0 * t).sin()
                + 0.35 * (2.0 * std::f32::consts::PI * 880.0 * t).sin()
                + 0.20 * (2.0 * std::f32::consts::PI * 1350.0 * t).sin())
                * 9000.0
                * env;
            v.clamp(-32768.0, 32767.0) as i16
        })
        .collect()
}

struct BenchAsr;
impl AsrEngine for BenchAsr {
    fn engine_id(&self) -> &str {
        "onnx-bench-asr"
    }
    fn transcribe(&self, _pcm: &[i16], _sr: i32) -> CoreResult<AsrTranscriptionOutput> {
        Ok(AsrTranscriptionOutput {
            text: "嗯那个，我们我们下午三点哦不对改四点验证 voice input 的 direct ml 性能".into(),
            engine_id: self.engine_id().to_string(),
            confidence: Some(0.99),
        })
    }
    fn unload_if_possible(&self) {}
}

struct BenchHeavyPolisher(Arc<AtomicUsize>);
impl TextPolisher for BenchHeavyPolisher {
    fn polisher_id(&self) -> &str {
        "onnx-bench-llm"
    }
    fn polish(&self, raw: &str, mode: PolishMode, terms: &[String]) -> CoreResult<String> {
        RuleBasedPolisher::new().polish(raw, mode, terms)
    }
    fn unload_if_possible(&self) {
        self.0.fetch_add(1, Ordering::SeqCst);
    }
}

struct BenchMcpDelegate;
impl McpBackendDelegate for BenchMcpDelegate {
    fn capture_dictation(&self, _: Option<PolishMode>, _: f64, _: Option<String>) -> CoreResult<DictationResult> {
        unreachable!()
    }
    fn transcribe_audio_file(&self, _: &str, _: Option<PolishMode>) -> CoreResult<DictationResult> {
        unreachable!()
    }
    fn polish_text(&self, text: &str, mode: PolishMode) -> CoreResult<(String, String)> {
        Ok(PostProcessingPipeline::default().process(text, mode, &[], false, None, None))
    }
    fn get_recent_history(&self, _: usize, _: Option<&str>, _: Option<&str>) -> Vec<DictationRecord> {
        Vec::new()
    }
    fn get_dictionary(&self) -> Vec<DictionaryEntry> {
        Vec::new()
    }
    fn upsert_dictionary_term(&self, _: &str, _: Vec<String>) -> bool {
        true
    }
    fn delete_dictionary_term(&self, _: &str) {}
    fn get_status(&self) -> McpStatusSnapshot {
        McpStatusSnapshot {
            app_version: CORE_VERSION.to_string(),
            phase: "idle".into(),
            active_asr_engine: "onnx-sensevoice-small-int8".into(),
            active_polisher: "rule-based-v1".into(),
            active_microphone: "Default Physical Mic".into(),
            polish_mode: "written".into(),
            memory_footprint_mb: current_rss_mb(),
            memory_tier: "onnx-light-8gb".into(),
            memory_pressure: "normal".into(),
            pending_recovery_count: 0,
            privacy_guarantee: McpStatusSnapshot::default_privacy_guarantee(),
        }
    }
    fn export_diagnostics(&self, _: Option<&str>) -> CoreResult<String> {
        Ok("diagnostics.zip".into())
    }
    fn latest_diagnostics_summary_json(&self) -> String {
        "{}".into()
    }
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    let out_json = args
        .iter()
        .position(|a| a == "--output")
        .and_then(|i| args.get(i + 1))
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("benchmark-results-windows.json"));

    let tmp = tempdir().unwrap();

    // Gate 1: Pure C CRNNoise + VAD (60s @ 16 kHz = 960,000 samples) + 5 pure-noise rejection
    let mut audio_60s = make_speech(16_000, 60.0);
    let prep = AudioPreprocessor::new(16_000, 300);
    let t0 = Instant::now();
    let _ = prep.process(&mut audio_60s, DenoiseMode::Auto, false);
    let audio_denoise_60s_ms = t0.elapsed().as_secs_f64() * 1000.0;
    let audio_denoise_rtf = audio_denoise_60s_ms / 60_000.0;

    let mut rng: u64 = 0x1234_5678_9ABC_DEF0;
    let mut next_u = || -> f32 {
        rng = rng.wrapping_mul(6364136223846793005).wrapping_add(1442695040888963407);
        (((rng >> 33) & 0x7FFF_FFFF) as f64 / (0x7FFF_FFFFu64 as f64) * 2.0 - 1.0) as f32
    };
    let n2s = 32_000usize;
    let noises: Vec<Vec<i16>> = vec![
        (0..n2s).map(|_| (next_u() * 1800.0) as i16).collect(),
        (0..n2s).map(|i| ((2.0 * std::f32::consts::PI * 60.0 * (i as f32 / 16000.0)).sin() * 2600.0) as i16).collect(),
        (0..n2s).map(|_| (next_u() * 35.0) as i16).collect(),
        (0..n2s).map(|i| if i % 6400 < 160 { (next_u() * 7000.0) as i16 } else { (next_u() * 40.0) as i16 }).collect(),
        (0..n2s).map(|i| { let t = i as f32 / 16000.0; ((0.6 * (2.0 * std::f32::consts::PI * 45.0 * t).sin() + 0.4 * (2.0 * std::f32::consts::PI * 70.0 * t).sin()) * 3000.0) as i16 }).collect(),
    ];
    let mut rejected = 0usize;
    for mut clip in noises {
        let p = AudioPreprocessor::new(16_000, 300);
        let _ = p.process(&mut clip, DenoiseMode::Auto, false);
        if !p.has_clear_speech() {
            rejected += 1;
        }
    }

    // Gate 2: 200-utterance PostProcessing + Personal Dictionary
    let dict = vec![
        DictionaryEntry {
            id: Uuid::new_v4(),
            term: "VoiceInput".into(),
            aliases: vec!["voice input".into()],
            created_at: Utc::now(),
            updated_at: Utc::now(),
            deleted_at: None,
            device_id: "bench".into(),
            sync_state: SyncState::LocalOnly,
        },
        DictionaryEntry {
            id: Uuid::new_v4(),
            term: "DirectML".into(),
            aliases: vec!["direct ml".into()],
            created_at: Utc::now(),
            updated_at: Utc::now(),
            deleted_at: None,
            device_id: "bench".into(),
            sync_state: SyncState::LocalOnly,
        },
    ];
    let pp = PostProcessingPipeline::default();
    let mut pp_latencies = Vec::with_capacity(200);
    let mut dict_hits = 0usize;
    for _ in 0..200 {
        let s = Instant::now();
        let (out, _) = pp.process(
            "嗯那个，我们我们下午三点哦不对改四点测试 voice input 的 direct ml 引擎",
            PolishMode::Written,
            &dict,
            false,
            None,
            None,
        );
        pp_latencies.push(s.elapsed().as_secs_f64() * 1000.0);
        if out.contains("VoiceInput") && out.contains("DirectML") {
            dict_hits += 1;
        }
    }
    let post_process_200_p50_ms = percentile_ms(&mut pp_latencies, 0.50);
    let post_process_200_p95_ms = percentile_ms(&mut pp_latencies, 0.95);
    let dictionary_hit_rate_pct = (dict_hits as f64 / 200.0) * 100.0;

    // Gate 3: SQLite WAL 500 writes + 100 queries
    let store = Arc::new(SqliteHistoryStore::open(
        tmp.path().join("bench.sqlite3"),
        None,
        "win-bench".into(),
    ));
    let mut write_lat = Vec::with_capacity(500);
    for i in 0..500 {
        let rec = DictationRecord {
            id: Uuid::new_v4(),
            created_at: Utc::now(),
            updated_at: Utc::now(),
            deleted_at: None,
            device_id: "win-bench".into(),
            sync_state: SyncState::LocalOnly,
            app_bundle_id: "code.exe".into(),
            polish_mode: PolishMode::Written,
            raw_text: format!("测试原文 {}", i),
            final_text: format!("测试书面整理结果 {}。", i),
            duration_ms: 1500,
            engine_id: "onnx-sensevoice-small-int8".into(),
            polisher_id: "rule-based-v1".into(),
            audio_file_path: None,
            needs_recovery: false,
        };
        let s = Instant::now();
        store.save_record(&rec);
        write_lat.push(s.elapsed().as_secs_f64() * 1000.0);
    }
    let mut query_lat = Vec::with_capacity(100);
    for _ in 0..100 {
        let s = Instant::now();
        let _ = store.fetch_recent(20, Some("code.exe"), Some("整理"));
        query_lat.push(s.elapsed().as_secs_f64() * 1000.0);
    }
    let sqlite_500_writes_p50_ms = percentile_ms(&mut write_lat, 0.50);
    let sqlite_100_queries_p50_ms = percentile_ms(&mut query_lat, 0.50);

    // Gate 4: 1,000 redacted diagnostic logs -> 0 bytes plaintext leakage
    let log_dir = tmp.path().join("logs");
    let logger = Arc::new(DiagnosticsLogger::new(
        Some(log_dir.clone()),
        5 * 1024 * 1024,
        7,
        500,
    ));
    let sentinel = "WIN_BENCH_SECRET_PLAINTEXT_90210";
    let t_log = Instant::now();
    for i in 0..1000 {
        let mut m = BTreeMap::new();
        m.insert("rawText".into(), sentinel.into());
        m.insert("clipboard".into(), sentinel.into());
        m.insert("seq".into(), i.to_string());
        logger.log(
            LogLevel::Info,
            LogCategory::State,
            &format!("Bench entry transcript={}", sentinel),
            None,
            m,
        );
    }
    let diagnostics_1000_entries_ms = t_log.elapsed().as_secs_f64() * 1000.0;
    let mut leak_bytes = 0usize;
    for entry in fs::read_dir(&log_dir).unwrap() {
        let txt = fs::read_to_string(entry.unwrap().path()).unwrap();
        leak_bytes += txt.matches(sentinel).count() * sentinel.len();
    }

    // Gate 5: 100 Local MCP Named Pipe / Socket JSON-RPC roundtrips + ACL check
    #[cfg(windows)]
    let endpoint = format!(r"\\.\pipe\voiceinput-bench-{}", Uuid::new_v4());
    #[cfg(not(windows))]
    let endpoint = tmp.path().join("bench-mcp.sock").to_string_lossy().to_string();

    let router = Arc::new(McpProtocolRouter::new(Arc::new(BenchMcpDelegate)));
    let mut server = start_local_mcp_server(endpoint.clone(), router).unwrap();
    let mcp_acl_verified = verify_endpoint_acl_current_user_only(&endpoint).unwrap();
    let mut mcp_lat = Vec::with_capacity(100);
    for i in 0..100 {
        let req = format!(
            r#"{{"jsonrpc":"2.0","id":{},"method":"tools/call","params":{{"name":"get_status","arguments":{{}}}}}}"#,
            i + 1
        );
        let s = Instant::now();
        let resp = send_single_request(&endpoint, &req).unwrap();
        assert!(resp.is_some());
        mcp_lat.push(s.elapsed().as_secs_f64() * 1000.0);
    }
    server.stop();
    let mcp_100_roundtrips_p50_ms = percentile_ms(&mut mcp_lat, 0.50);

    // Gate 6: 50-round continuous dictation + Critical memory pressure 0-drop soak
    let guard = Arc::new(MemoryBudgetGuard::new(
        8 * 1024 * 1024 * 1024,
        300.0,
        Some(logger.clone()),
        Some(Arc::new(current_rss_mb)),
    ));
    let unload_counter = Arc::new(AtomicUsize::new(0));
    let heavy = Arc::new(BenchHeavyPolisher(unload_counter.clone()));
    {
        let h = heavy.clone();
        guard.register_unload_handler(Arc::new(move || h.unload_if_possible()));
    }
    let soak_store = Arc::new(SqliteHistoryStore::open(
        tmp.path().join("soak.sqlite3"),
        None,
        "win-bench".into(),
    ));
    let coord = SessionCoordinator::with_defaults(
        Arc::new(BenchAsr),
        PostProcessingPipeline::new(heavy),
        soak_store,
        guard.clone(),
        Arc::new(NoopSyncAdapter),
        logger,
        Some(tmp.path().join("spill")),
    );
    let clip = make_speech(16_000, 0.8);
    let rss_before = current_rss_mb();
    let mut completed = 0usize;
    let mut downgraded_ok = true;
    for r in 0..50 {
        if r == 25 {
            guard.handle_memory_pressure(MemoryPressureLevel::Critical);
        }
        coord.start_dictation(DictationContext::default());
        coord.append_audio_frame(&clip);
        if let Some(res) = coord.stop_dictation() {
            completed += 1;
            if r >= 25 && res.polisher_id != RuleBasedPolisher::ID {
                downgraded_ok = false;
            }
        }
    }
    let rss_after = current_rss_mb();
    let delta_mb = (rss_after - rss_before).max(0.0);

    let all_ok = audio_denoise_rtf < 0.01
        && rejected == 5
        && post_process_200_p50_ms < 1.0
        && post_process_200_p95_ms < 5.0
        && dictionary_hit_rate_pct == 100.0
        && sqlite_500_writes_p50_ms < 1.0
        && leak_bytes == 0
        && completed == 50
        && downgraded_ok
        && unload_counter.load(Ordering::SeqCst) >= 1;

    let report = BenchmarkReport {
        version: CORE_VERSION.to_string(),
        platform: std::env::consts::OS.to_string(),
        arch: std::env::consts::ARCH.to_string(),
        timestamp_utc: Utc::now().to_rfc3339(),
        gates_all_passed: all_ok,
        working_set_mb: rss_after,
        audio_denoise_60s_ms,
        audio_denoise_rtf,
        pure_noise_profiles_rejected: rejected,
        pure_noise_profiles_total: 5,
        post_process_200_p50_ms,
        post_process_200_p95_ms,
        dictionary_hit_rate_pct,
        sqlite_500_writes_p50_ms,
        sqlite_100_queries_p50_ms,
        diagnostics_1000_entries_ms,
        diagnostics_plaintext_leak_bytes: leak_bytes,
        mcp_100_roundtrips_p50_ms,
        mcp_acl_verified,
        soak_50_rounds_completed: completed,
        soak_50_rounds_dropped: 50 - completed,
        soak_critical_downgraded_to_rules: downgraded_ok,
        soak_working_set_delta_mb: delta_mb,
    };

    let json = serde_json::to_string_pretty(&report).unwrap();
    if let Some(parent) = out_json.parent() {
        if !parent.as_os_str().is_empty() {
            let _ = fs::create_dir_all(parent);
        }
    }
    fs::write(&out_json, &json).unwrap();
    println!("{}", json);

    if !all_ok {
        eprintln!("One or more Release benchmark acceptance gates FAILED!");
        std::process::exit(1);
    }
}
