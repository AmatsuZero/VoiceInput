use crate::{MCP_PROTOCOL_VERSION, MCP_SERVER_NAME};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::sync::Arc;
use voiceinput_core_rs::contract::{CoreResult, DictationRecord, DictationResult, DictionaryEntry, PolishMode};
use voiceinput_core_rs::CORE_VERSION;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct McpStatusSnapshot {
    pub app_version: String,
    pub phase: String,
    #[serde(rename = "activeASREngine")]
    pub active_asr_engine: String,
    pub active_polisher: String,
    pub active_microphone: String,
    pub polish_mode: String,
    #[serde(rename = "memoryFootprintMB")]
    pub memory_footprint_mb: f64,
    pub memory_tier: String,
    pub memory_pressure: String,
    pub pending_recovery_count: usize,
    pub privacy_guarantee: String,
}

impl McpStatusSnapshot {
    pub fn default_privacy_guarantee() -> String {
        "100% local on-device; visible UI mandatory for mic capture".to_string()
    }
}

/// Platform-agnostic delegate implemented by the running VoiceInput host (or test double).
pub trait McpBackendDelegate: Send + Sync {
    fn capture_dictation(
        &self,
        polish_mode: Option<PolishMode>,
        timeout_seconds: f64,
        prompt_hint: Option<String>,
    ) -> CoreResult<DictationResult>;

    fn transcribe_audio_file(
        &self,
        path: &str,
        polish_mode: Option<PolishMode>,
    ) -> CoreResult<DictationResult>;

    fn polish_text(&self, text: &str, mode: PolishMode) -> CoreResult<(String, String)>;

    fn get_recent_history(
        &self,
        limit: usize,
        app_bundle_id: Option<&str>,
        query: Option<&str>,
    ) -> Vec<DictationRecord>;

    fn get_dictionary(&self) -> Vec<DictionaryEntry>;

    fn upsert_dictionary_term(&self, term: &str, aliases: Vec<String>) -> bool;

    fn delete_dictionary_term(&self, term: &str);

    fn get_status(&self) -> McpStatusSnapshot;

    fn export_diagnostics(&self, output_dir: Option<&str>) -> CoreResult<String>;

    fn latest_diagnostics_summary_json(&self) -> String;
}

#[derive(Debug, Deserialize)]
struct McpRequest {
    #[allow(dead_code)]
    jsonrpc: String,
    id: Option<Value>,
    method: String,
    params: Option<Value>,
}

/// Stateless MCP JSON-RPC 2.0 router implementing `2025-03-26` with 7 Tools + 4 Resources.
pub struct McpProtocolRouter {
    delegate: Arc<dyn McpBackendDelegate>,
}

impl McpProtocolRouter {
    pub fn new(delegate: Arc<dyn McpBackendDelegate>) -> Self {
        Self { delegate }
    }

    /// Processes a single JSON-RPC line and returns a serialized response line,
    /// or `None` for notifications (requests without `id`).
    pub fn handle_line(&self, line: &str) -> Option<String> {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            return None;
        }
        let req: McpRequest = match serde_json::from_str(trimmed) {
            Ok(r) => r,
            Err(err) => {
                return Some(Self::err_json(Value::Null, -32700, &format!("Parse error: {}", err)));
            }
        };

        let req_id = req.id?;
        let resp = self.dispatch(req_id, &req.method, req.params.as_ref());
        serde_json::to_string(&resp).ok()
    }

    fn dispatch(&self, id: Value, method: &str, params: Option<&Value>) -> Value {
        match method {
            "initialize" => Self::ok(
                id,
                json!({
                    "protocolVersion": MCP_PROTOCOL_VERSION,
                    "capabilities": {
                        "tools": { "listChanged": false },
                        "resources": { "subscribe": false, "listChanged": false }
                    },
                    "serverInfo": {
                        "name": MCP_SERVER_NAME,
                        "version": CORE_VERSION
                    }
                }),
            ),
            "ping" => Self::ok(id, json!({})),
            "tools/list" => Self::ok(id, json!({ "tools": Self::tool_definitions() })),
            "tools/call" => self.handle_tool_call(id, params),
            "resources/list" => Self::ok(id, json!({ "resources": Self::resource_definitions() })),
            "resources/read" => self.handle_resource_read(id, params),
            _ => Self::err(id, -32601, &format!("Method not found: {}", method)),
        }
    }

    fn handle_tool_call(&self, id: Value, params: Option<&Value>) -> Value {
        let Some(obj) = params.and_then(|v| v.as_object()) else {
            return Self::err(id, -32602, "Missing tool name");
        };
        let Some(name) = obj.get("name").and_then(|v| v.as_str()) else {
            return Self::err(id, -32602, "Missing tool name");
        };
        let args = obj
            .get("arguments")
            .and_then(|v| v.as_object())
            .cloned()
            .unwrap_or_default();

        match name {
            "capture_dictation" => {
                let mode = args
                    .get("polish_mode")
                    .and_then(|v| v.as_str())
                    .and_then(PolishMode::from_str_opt);
                let timeout = args
                    .get("timeout_seconds")
                    .and_then(|v| v.as_f64())
                    .unwrap_or(60.0)
                    .clamp(3.0, 600.0);
                let hint = args
                    .get("prompt_hint")
                    .and_then(|v| v.as_str())
                    .map(|s| s.to_string());
                match self.delegate.capture_dictation(mode, timeout, hint) {
                    Ok(res) => Self::tool_ok(id, &res),
                    Err(e) => Self::tool_err(id, &e.to_string()),
                }
            }
            "transcribe_audio_file" => {
                let Some(path) = args.get("file_path").and_then(|v| v.as_str()).filter(|s| !s.is_empty()) else {
                    return Self::tool_err(id, "Missing required argument: file_path");
                };
                let mode = args
                    .get("polish_mode")
                    .and_then(|v| v.as_str())
                    .and_then(PolishMode::from_str_opt);
                match self.delegate.transcribe_audio_file(path, mode) {
                    Ok(res) => Self::tool_ok(id, &res),
                    Err(e) => Self::tool_err(id, &e.to_string()),
                }
            }
            "polish_text" => {
                let Some(text) = args.get("text").and_then(|v| v.as_str()) else {
                    return Self::tool_err(id, "Missing required argument: text");
                };
                let mode = args
                    .get("polish_mode")
                    .and_then(|v| v.as_str())
                    .and_then(PolishMode::from_str_opt)
                    .unwrap_or(PolishMode::Written);
                match self.delegate.polish_text(text, mode) {
                    Ok((final_text, polisher_id)) => Self::tool_ok(
                        id,
                        &json!({
                            "raw_text": text,
                            "final_text": final_text,
                            "polish_mode": mode.as_str(),
                            "polisher_id": polisher_id
                        }),
                    ),
                    Err(e) => Self::tool_err(id, &e.to_string()),
                }
            }
            "get_recent_history" => {
                let limit = args
                    .get("limit")
                    .and_then(|v| v.as_u64())
                    .unwrap_or(20)
                    .clamp(1, 100) as usize;
                let bundle = args.get("app_bundle_id").and_then(|v| v.as_str());
                let query = args.get("query").and_then(|v| v.as_str());
                let records = self.delegate.get_recent_history(limit, bundle, query);
                Self::tool_ok(id, &records)
            }
            "manage_dictionary" => {
                let action = args.get("action").and_then(|v| v.as_str()).unwrap_or("list");
                match action {
                    "list" => Self::tool_ok(id, &self.delegate.get_dictionary()),
                    "upsert" => {
                        let Some(term) = args.get("term").and_then(|v| v.as_str()).filter(|s| !s.is_empty()) else {
                            return Self::tool_err(id, "Missing required argument: term");
                        };
                        let aliases: Vec<String> = args
                            .get("aliases")
                            .and_then(|v| v.as_array())
                            .map(|arr| {
                                arr.iter()
                                    .filter_map(|x| x.as_str().map(|s| s.to_string()))
                                    .collect()
                            })
                            .unwrap_or_default();
                        let ok = self.delegate.upsert_dictionary_term(term, aliases);
                        Self::tool_ok(id, &json!({ "ok": if ok { "true" } else { "false" }, "term": term }))
                    }
                    "delete" => {
                        let Some(term) = args.get("term").and_then(|v| v.as_str()).filter(|s| !s.is_empty()) else {
                            return Self::tool_err(id, "Missing required argument: term");
                        };
                        self.delegate.delete_dictionary_term(term);
                        Self::tool_ok(id, &json!({ "ok": "true", "deleted_term": term }))
                    }
                    other => Self::tool_err(
                        id,
                        &format!("Unsupported action: {}. Expected list, upsert, or delete.", other),
                    ),
                }
            }
            "get_status" => Self::tool_ok(id, &self.delegate.get_status()),
            "export_diagnostics" => {
                let dir = args.get("output_dir").and_then(|v| v.as_str());
                match self.delegate.export_diagnostics(dir) {
                    Ok(zip_path) => Self::tool_ok(
                        id,
                        &json!({
                            "bundle_path": zip_path,
                            "privacy_notice": "Redacted diagnostics bundle; contains zero audio, transcripts, or clipboard plaintext."
                        }),
                    ),
                    Err(e) => Self::tool_err(id, &e.to_string()),
                }
            }
            unknown => Self::err(id, -32602, &format!("Unknown tool: {}", unknown)),
        }
    }

    fn handle_resource_read(&self, id: Value, params: Option<&Value>) -> Value {
        let Some(uri) = params.and_then(|v| v.get("uri")).and_then(|v| v.as_str()) else {
            return Self::err(id, -32602, "Missing resource uri");
        };

        let json_text = match uri {
            "voiceinput://status" => serde_json::to_string(&self.delegate.get_status()).unwrap_or_else(|_| "{}".into()),
            "voiceinput://history/recent" => serde_json::to_string(&self.delegate.get_recent_history(20, None, None)).unwrap_or_else(|_| "[]".into()),
            "voiceinput://dictionary" => serde_json::to_string(&self.delegate.get_dictionary()).unwrap_or_else(|_| "[]".into()),
            "voiceinput://diagnostics/latest" => self.delegate.latest_diagnostics_summary_json(),
            _ => return Self::err(id, -32002, &format!("Resource not found: {}", uri)),
        };

        Self::ok(
            id,
            json!({
                "contents": [{
                    "uri": uri,
                    "mimeType": "application/json",
                    "text": json_text
                }]
            }),
        )
    }

    fn ok(id: Value, result: Value) -> Value {
        json!({ "jsonrpc": "2.0", "id": id, "result": result })
    }

    fn err(id: Value, code: i64, message: &str) -> Value {
        json!({ "jsonrpc": "2.0", "id": id, "error": { "code": code, "message": message } })
    }

    fn err_json(id: Value, code: i64, message: &str) -> String {
        serde_json::to_string(&Self::err(id, code, message)).unwrap_or_default()
    }

    fn tool_ok<T: Serialize>(id: Value, payload: &T) -> Value {
        let text = serde_json::to_string(payload).unwrap_or_else(|_| "{}".to_string());
        Self::ok(
            id,
            json!({
                "content": [{ "type": "text", "text": text }],
                "isError": false
            }),
        )
    }

    fn tool_err(id: Value, message: &str) -> Value {
        Self::ok(
            id,
            json!({
                "content": [{ "type": "text", "text": message }],
                "isError": true
            }),
        )
    }

    pub fn tool_definitions() -> Vec<Value> {
        vec![
            json!({
                "name": "capture_dictation",
                "description": "Trigger visible on-device voice dictation (floating MCP capsule & tray wave animation strictly forced visible) and return the transcribed & polished text.",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "polish_mode": { "type": "string", "enum": ["raw", "light_cleanup", "written"] },
                        "timeout_seconds": { "type": "number", "description": "Maximum capture seconds (3-600, default 60)" },
                        "prompt_hint": { "type": "string", "description": "Optional domain hint displayed to user" }
                    },
                    "required": []
                }
            }),
            json!({
                "name": "transcribe_audio_file",
                "description": "Transcribe and optionally polish a local WAV audio file 100% on-device without cloud upload.",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "file_path": { "type": "string", "description": "Absolute local path to WAV audio file" },
                        "polish_mode": { "type": "string", "enum": ["raw", "light_cleanup", "written"] }
                    },
                    "required": ["file_path"]
                }
            }),
            json!({
                "name": "polish_text",
                "description": "Polish raw spoken Chinese/English text into clean written text locally using VoiceInput's post-processing pipeline and personal dictionary.",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "text": { "type": "string" },
                        "polish_mode": { "type": "string", "enum": ["raw", "light_cleanup", "written"] }
                    },
                    "required": ["text"]
                }
            }),
            json!({
                "name": "get_recent_history",
                "description": "Fetch or search recent local voice dictation history stored in SQLite.",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "limit": { "type": "integer", "description": "Max records (1-100, default 20)" },
                        "app_bundle_id": { "type": "string" },
                        "query": { "type": "string" }
                    },
                    "required": []
                }
            }),
            json!({
                "name": "manage_dictionary",
                "description": "List, upsert, or delete personal proper-noun dictionary terms used during local post-processing.",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "action": { "type": "string", "enum": ["list", "upsert", "delete"] },
                        "term": { "type": "string" },
                        "aliases": { "type": "array", "items": { "type": "string" } }
                    },
                    "required": ["action"]
                }
            }),
            json!({
                "name": "get_status",
                "description": "Inspect VoiceInput local status: active ASR/Polisher engine, microphone, memory footprint/tier, and pending recovery count.",
                "inputSchema": { "type": "object", "properties": {}, "required": [] }
            }),
            json!({
                "name": "export_diagnostics",
                "description": "Export a strictly privacy-redacted local diagnostics .zip bundle (contains zero audio, transcripts, or clipboard text).",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "output_dir": { "type": "string", "description": "Optional directory to write the zip bundle" }
                    },
                    "required": []
                }
            }),
        ]
    }

    pub fn resource_definitions() -> Vec<Value> {
        vec![
            json!({
                "uri": "voiceinput://status",
                "name": "VoiceInput Runtime Status",
                "description": "Live engine, microphone, and memory guard status.",
                "mimeType": "application/json"
            }),
            json!({
                "uri": "voiceinput://history/recent",
                "name": "Recent Dictation History",
                "description": "Last 20 local dictation records.",
                "mimeType": "application/json"
            }),
            json!({
                "uri": "voiceinput://dictionary",
                "name": "Personal Dictionary",
                "description": "User's custom canonical terms and aliases.",
                "mimeType": "application/json"
            }),
            json!({
                "uri": "voiceinput://diagnostics/latest",
                "name": "Latest Diagnostics Summary",
                "description": "Redacted environment and permission diagnostics JSON.",
                "mimeType": "application/json"
            }),
        ]
    }
}
