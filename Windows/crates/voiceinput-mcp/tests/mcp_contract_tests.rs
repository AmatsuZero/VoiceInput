use chrono::Utc;
use serde_json::{json, Value};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use tempfile::tempdir;
use uuid::Uuid;
use voiceinput_core_rs::contract::{
    CoreResult, DictationRecord, DictationResult, DictionaryEntry, PolishMode, SyncState,
};
use voiceinput_core_rs::diagnostics::DiagnosticsLogger;
use voiceinput_core_rs::pipeline::PostProcessingPipeline;
use voiceinput_core_rs::storage::SqliteHistoryStore;
use voiceinput_mcp::router::{McpBackendDelegate, McpProtocolRouter, McpStatusSnapshot};
use voiceinput_mcp::transport::{
    send_single_request, start_local_mcp_server, verify_endpoint_acl_current_user_only,
};
use voiceinput_mcp::MCP_PROTOCOL_VERSION;

struct TestMcpDelegate {
    store: Arc<SqliteHistoryStore>,
    logger: Arc<DiagnosticsLogger>,
    pipeline: PostProcessingPipeline,
    visible_ui_enforced: Arc<AtomicBool>,
    export_dir: Mutex<std::path::PathBuf>,
}

impl McpBackendDelegate for TestMcpDelegate {
    fn capture_dictation(
        &self,
        polish_mode: Option<PolishMode>,
        _timeout_seconds: f64,
        _prompt_hint: Option<String>,
    ) -> CoreResult<DictationResult> {
        // Anti-silent-recording invariant: MCP dictation MUST force visible UI
        self.visible_ui_enforced.store(true, Ordering::SeqCst);
        let mode = polish_mode.unwrap_or(PolishMode::Written);
        Ok(DictationResult {
            session_id: Uuid::new_v4(),
            record_id: Uuid::new_v4(),
            raw_text: "嗯那个，帮我生成 Windows MCP 测试报告".into(),
            final_text: "帮我生成 Windows MCP 测试报告。".into(),
            polish_mode: mode,
            duration_ms: 1800,
            voiced_duration_ms: 1500,
            engine_id: "onnx-sensevoice-small-int8".into(),
            polisher_id: "rule-based-v1".into(),
            target_app_bundle_id: "mcp.client".into(),
            target_app_pid: 0,
            storage_used_memory_fallback: false,
        })
    }

    fn transcribe_audio_file(
        &self,
        _path: &str,
        polish_mode: Option<PolishMode>,
    ) -> CoreResult<DictationResult> {
        Ok(DictationResult {
            session_id: Uuid::new_v4(),
            record_id: Uuid::new_v4(),
            raw_text: "离线音频文件转写".into(),
            final_text: "离线音频文件转写。".into(),
            polish_mode: polish_mode.unwrap_or(PolishMode::Written),
            duration_ms: 3200,
            voiced_duration_ms: 2900,
            engine_id: "onnx-sensevoice-small-int8".into(),
            polisher_id: "rule-based-v1".into(),
            target_app_bundle_id: "mcp.transcribe_audio_file".into(),
            target_app_pid: 0,
            storage_used_memory_fallback: false,
        })
    }

    fn polish_text(&self, text: &str, mode: PolishMode) -> CoreResult<(String, String)> {
        let dict = self.store.fetch_dictionary_entries();
        Ok(self.pipeline.process(text, mode, &dict, false, None, None))
    }

    fn get_recent_history(
        &self,
        limit: usize,
        app_bundle_id: Option<&str>,
        query: Option<&str>,
    ) -> Vec<DictationRecord> {
        self.store.fetch_recent(limit, app_bundle_id, query)
    }

    fn get_dictionary(&self) -> Vec<DictionaryEntry> {
        self.store.fetch_dictionary_entries()
    }

    fn upsert_dictionary_term(&self, term: &str, aliases: Vec<String>) -> bool {
        let now = Utc::now();
        self.store.upsert_dictionary_entry(&DictionaryEntry {
            id: Uuid::new_v4(),
            term: term.to_string(),
            aliases,
            created_at: now,
            updated_at: now,
            deleted_at: None,
            device_id: "win-mcp-test".into(),
            sync_state: SyncState::LocalOnly,
        })
    }

    fn delete_dictionary_term(&self, term: &str) {
        self.store.delete_dictionary_term(term);
    }

    fn get_status(&self) -> McpStatusSnapshot {
        McpStatusSnapshot {
            app_version: "0.2.0-windows-mvp".into(),
            phase: "idle".into(),
            active_asr_engine: "onnx-sensevoice-small-int8".into(),
            active_polisher: "rule-based-v1".into(),
            active_microphone: "USB Studio Mic".into(),
            polish_mode: "written".into(),
            memory_footprint_mb: 24.5,
            memory_tier: "onnx-light-8gb".into(),
            memory_pressure: "normal".into(),
            pending_recovery_count: 0,
            privacy_guarantee: McpStatusSnapshot::default_privacy_guarantee(),
        }
    }

    fn export_diagnostics(&self, output_dir: Option<&str>) -> CoreResult<String> {
        let target = output_dir
            .map(std::path::PathBuf::from)
            .unwrap_or_else(|| self.export_dir.lock().unwrap().clone());
        let p = self
            .logger
            .export_diagnostics_zip(&target, &self.latest_diagnostics_summary_json())?;
        Ok(p.to_string_lossy().to_string())
    }

    fn latest_diagnostics_summary_json(&self) -> String {
        json!({ "platform": "windows", "privacy": "strict-redacted" }).to_string()
    }
}

#[test]
fn test_mcp_7_tools_4_resources_and_acl_transport_roundtrip() {
    let dir = tempdir().unwrap();
    let store = Arc::new(SqliteHistoryStore::open(
        dir.path().join("mcp.sqlite3"),
        None,
        "win-mcp-test".into(),
    ));
    let logger = Arc::new(DiagnosticsLogger::default());
    let visible_flag = Arc::new(AtomicBool::new(false));
    let delegate = Arc::new(TestMcpDelegate {
        store,
        logger,
        pipeline: PostProcessingPipeline::default(),
        visible_ui_enforced: visible_flag.clone(),
        export_dir: Mutex::new(dir.path().join("diag")),
    });
    let router = Arc::new(McpProtocolRouter::new(delegate));

    #[cfg(windows)]
    let endpoint = format!(r"\\.\pipe\voiceinput-mcp-test-{}", Uuid::new_v4());
    #[cfg(not(windows))]
    let endpoint = dir.path().join("voiceinput-mcp.sock").to_string_lossy().to_string();

    let mut server = start_local_mcp_server(endpoint.clone(), router).unwrap();

    // 1. Verify kernel ACL is strictly current-user-only!
    let acl_desc = verify_endpoint_acl_current_user_only(&endpoint).unwrap();
    assert!(!acl_desc.is_empty());

    // 2. initialize
    let init_resp: Value = serde_json::from_str(
        &send_single_request(
            &endpoint,
            r#"{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}"#,
        )
        .unwrap()
        .unwrap(),
    )
    .unwrap();
    assert_eq!(init_resp["result"]["protocolVersion"], MCP_PROTOCOL_VERSION);

    // 3. tools/list -> exactly 7 tools
    let tools_resp: Value = serde_json::from_str(
        &send_single_request(
            &endpoint,
            r#"{"jsonrpc":"2.0","id":2,"method":"tools/list"}"#,
        )
        .unwrap()
        .unwrap(),
    )
    .unwrap();
    assert_eq!(tools_resp["result"]["tools"].as_array().unwrap().len(), 7);

    // 4. resources/list -> exactly 4 resources
    let res_resp: Value = serde_json::from_str(
        &send_single_request(
            &endpoint,
            r#"{"jsonrpc":"2.0","id":3,"method":"resources/list"}"#,
        )
        .unwrap()
        .unwrap(),
    )
    .unwrap();
    assert_eq!(res_resp["result"]["resources"].as_array().unwrap().len(), 4);

    // 5. manage_dictionary upsert -> polish_text applies canonical term
    let _ = send_single_request(
        &endpoint,
        r#"{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"manage_dictionary","arguments":{"action":"upsert","term":"DirectML","aliases":["direct ml"]}}}"#,
    )
    .unwrap();
    let polish_resp: Value = serde_json::from_str(
        &send_single_request(
            &endpoint,
            r#"{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"polish_text","arguments":{"text":"嗯那个，开启 direct ml 推理加速","polish_mode":"written"}}}"#,
        )
        .unwrap()
        .unwrap(),
    )
    .unwrap();
    let polished_text = polish_resp["result"]["content"][0]["text"].as_str().unwrap();
    assert!(polished_text.contains("DirectML"));

    // 6. capture_dictation enforces mandatory visible UI
    let _ = send_single_request(
        &endpoint,
        r#"{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"capture_dictation","arguments":{"polish_mode":"written","timeout_seconds":30}}}"#,
    )
    .unwrap();
    assert!(visible_flag.load(Ordering::SeqCst), "MCP capture_dictation must force visible UI!");

    // 7. export_diagnostics & resources/read voiceinput://status
    let diag_resp: Value = serde_json::from_str(
        &send_single_request(
            &endpoint,
            r#"{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"export_diagnostics","arguments":{}}}"#,
        )
        .unwrap()
        .unwrap(),
    )
    .unwrap();
    assert_eq!(diag_resp["result"]["isError"], false);

    let status_res: Value = serde_json::from_str(
        &send_single_request(
            &endpoint,
            r#"{"jsonrpc":"2.0","id":8,"method":"resources/read","params":{"uri":"voiceinput://status"}}"#,
        )
        .unwrap()
        .unwrap(),
    )
    .unwrap();
    assert!(status_res["result"]["contents"][0]["text"]
        .as_str()
        .unwrap()
        .contains("100% local on-device"));

    server.stop();
}
