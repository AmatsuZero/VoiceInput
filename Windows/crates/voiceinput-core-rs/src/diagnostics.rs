use crate::contract::{CoreError, CoreResult};
use chrono::{Duration, SecondsFormat, Utc};
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, VecDeque};
use std::fs::{self, File, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, OnceLock};
use uuid::Uuid;
use zip::write::SimpleFileOptions;
use zip::ZipWriter;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LogLevel {
    Debug,
    Info,
    Warning,
    Error,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LogCategory {
    Audio,
    State,
    Asr,
    Polish,
    Memory,
    Hotkey,
    Insert,
    Interruption,
    Storage,
    Mcp,
    Permissions,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LogEntry {
    pub timestamp: String,
    pub level: LogLevel,
    pub category: LogCategory,
    pub session_id: Option<String>,
    pub message: String,
    pub metadata: BTreeMap<String, String>,
}

pub trait DiagnosticsSink: Send + Sync {
    fn write(&self, entry: &LogEntry);
}

/// Strictly redacts any sensitive user speech/text/clipboard metadata by default,
/// matching macOS `PrivacyRedactor` key list and inline regex 100%.
pub struct PrivacyRedactor;

impl PrivacyRedactor {
    const SENSITIVE_KEY_SUBSTRINGS: &'static [&'static str] = &[
        "rawtext",
        "finaltext",
        "polishedtext",
        "transcript",
        "clipboard",
        "text",
        "content",
        "speech",
        "prompt",
        "term",
        "alias",
        "body",
        "utterance",
    ];

    pub fn sanitize(metadata: &BTreeMap<String, String>, allow_dev_plaintext: bool) -> BTreeMap<String, String> {
        if allow_dev_plaintext {
            return metadata.clone();
        }
        let mut out = BTreeMap::new();
        for (key, value) in metadata {
            let lower = key.to_lowercase();
            let normalized = lower.replace('_', "");
            if Self::SENSITIVE_KEY_SUBSTRINGS
                .iter()
                .any(|needle| lower.contains(needle) || normalized.contains(needle))
            {
                out.insert(key.clone(), format!("<redacted:len={}>", value.chars().count()));
            } else {
                out.insert(key.clone(), Self::sanitize_message(value, false));
            }
        }
        out
    }

    /// Redacts accidental inline sensitive `key=value` / `key: value` fragments inside log messages.
    pub fn sanitize_message(message: &str, allow_dev_plaintext: bool) -> String {
        if allow_dev_plaintext {
            return message.to_string();
        }
        static RE_INLINE: OnceLock<Regex> = OnceLock::new();
        let re = RE_INLINE.get_or_init(|| {
            Regex::new(r"(?i)\b(raw_?text|final_?text|polished_?text|transcript|clipboard|text|prompt|utterance)\s*[:=]\s*[^,;\n]+").unwrap()
        });
        re.replace_all(message, "$1=<redacted>").into_owned()
    }
}

struct LoggerInner {
    memory_ring: VecDeque<LogEntry>,
    extra_sinks: Vec<Arc<dyn DiagnosticsSink>>,
    used_memory_fallback: bool,
    allow_dev_plaintext_for_current_session: bool,
}

/// Thread-safe privacy-first logger with daily rolling JSONL files (5 MB cap, 7-day retention)
/// and automatic 500-entry memory ring-buffer fallback on disk write failures.
pub struct DiagnosticsLogger {
    log_directory: Option<PathBuf>,
    max_file_bytes: u64,
    retention_days: i64,
    memory_ring_limit: usize,
    inner: Mutex<LoggerInner>,
}

impl Default for DiagnosticsLogger {
    fn default() -> Self {
        Self::new(None, 5 * 1024 * 1024, 7, 500)
    }
}

impl DiagnosticsLogger {
    pub fn new(
        log_directory: Option<PathBuf>,
        max_file_bytes: u64,
        retention_days: i64,
        memory_ring_limit: usize,
    ) -> Self {
        let logger = Self {
            log_directory: log_directory.clone(),
            max_file_bytes,
            retention_days,
            memory_ring_limit: memory_ring_limit.max(50),
            inner: Mutex::new(LoggerInner {
                memory_ring: VecDeque::with_capacity(memory_ring_limit.max(50)),
                extra_sinks: Vec::new(),
                used_memory_fallback: false,
                allow_dev_plaintext_for_current_session: false,
            }),
        };
        if let Some(ref dir) = log_directory {
            logger.prune_old_logs(dir);
        }
        logger
    }

    pub fn used_memory_fallback(&self) -> bool {
        self.inner.lock().expect("lock").used_memory_fallback
    }

    pub fn allow_dev_plaintext(&self) -> bool {
        self.inner.lock().expect("lock").allow_dev_plaintext_for_current_session
    }

    pub fn set_allow_dev_plaintext(&self, allow: bool) {
        self.inner.lock().expect("lock").allow_dev_plaintext_for_current_session = allow;
    }

    pub fn add_sink(&self, sink: Arc<dyn DiagnosticsSink>) {
        self.inner.lock().expect("lock").extra_sinks.push(sink);
    }

    pub fn log(
        &self,
        level: LogLevel,
        category: LogCategory,
        message: &str,
        session_id: Option<Uuid>,
        metadata: BTreeMap<String, String>,
    ) {
        let now = Utc::now();
        let ts = now.to_rfc3339_opts(SecondsFormat::Millis, true);
        let day_string = now.format("%Y-%m-%d").to_string();

        let (entry, sinks_snapshot) = {
            let mut g = self.inner.lock().expect("lock");
            let allow_plain = g.allow_dev_plaintext_for_current_session;
            let sanitized_meta = PrivacyRedactor::sanitize(&metadata, allow_plain);
            let sanitized_msg = PrivacyRedactor::sanitize_message(message, allow_plain);
            let entry = LogEntry {
                timestamp: ts,
                level,
                category,
                session_id: session_id.map(|u| u.to_string()),
                message: sanitized_msg,
                metadata: sanitized_meta,
            };

            while g.memory_ring.len() >= self.memory_ring_limit {
                g.memory_ring.pop_front();
            }
            g.memory_ring.push_back(entry.clone());

            if let Some(ref dir) = self.log_directory {
                if !self.append_to_rolling_jsonl(&entry, dir, &day_string) {
                    g.used_memory_fallback = true;
                }
            }
            (entry, g.extra_sinks.clone())
        };

        for sink in sinks_snapshot {
            sink.write(&entry);
        }
    }

    pub fn recent_entries(&self, limit: usize) -> Vec<LogEntry> {
        let g = self.inner.lock().expect("lock");
        if limit == 0 {
            return Vec::new();
        }
        let skip = g.memory_ring.len().saturating_sub(limit);
        g.memory_ring.iter().skip(skip).cloned().collect()
    }

    pub fn export_recent_jsonl(&self, limit: usize) -> String {
        self.recent_entries(limit)
            .into_iter()
            .filter_map(|entry| serde_json::to_string(&entry).ok())
            .collect::<Vec<_>>()
            .join("\n")
    }

    /// Exports a strictly redacted diagnostics `.zip` bundle (summary JSON + recent redacted logs,
    /// NEVER containing audio files, transcripts, dictionary terms, or clipboard plaintext).
    pub fn export_diagnostics_zip(&self, output_dir: &Path, summary_json: &str) -> CoreResult<PathBuf> {
        fs::create_dir_all(output_dir)?;
        let stamp = Utc::now().format("%Y%m%d-%H%M%S");
        let zip_path = output_dir.join(format!("voiceinput-diagnostics-{}.zip", stamp));
        let file = File::create(&zip_path)?;
        let mut zip = ZipWriter::new(file);
        let opts = SimpleFileOptions::default().compression_method(zip::CompressionMethod::Deflated);

        let safe_summary = PrivacyRedactor::sanitize_message(summary_json, false);
        zip.start_file("diagnostics-summary.json", opts)
            .map_err(|e| CoreError::StorageError(e.to_string()))?;
        zip.write_all(safe_summary.as_bytes())?;

        let recent_jsonl = self.export_recent_jsonl(500);
        zip.start_file("logs/recent-memory-ring.jsonl", opts)
            .map_err(|e| CoreError::StorageError(e.to_string()))?;
        zip.write_all(recent_jsonl.as_bytes())?;

        if let Some(ref dir) = self.log_directory {
            if let Ok(entries) = fs::read_dir(dir) {
                for entry in entries.flatten() {
                    let path = entry.path();
                    let Some(name) = path.file_name().and_then(|n| n.to_str()) else {
                        continue;
                    };
                    if name.starts_with("voiceinput-") && name.ends_with(".jsonl") {
                        if let Ok(content) = fs::read_to_string(&path) {
                            let safe = PrivacyRedactor::sanitize_message(&content, false);
                            zip.start_file(format!("logs/{}", name), opts)
                                .map_err(|e| CoreError::StorageError(e.to_string()))?;
                            zip.write_all(safe.as_bytes())?;
                        }
                    }
                }
            }
        }

        zip.finish().map_err(|e| CoreError::StorageError(e.to_string()))?;
        Ok(zip_path)
    }

    fn append_to_rolling_jsonl(&self, entry: &LogEntry, directory: &Path, day_string: &str) -> bool {
        if fs::create_dir_all(directory).is_err() {
            return false;
        }
        let file_path = directory.join(format!("voiceinput-{}.jsonl", day_string));
        if let Ok(meta) = fs::metadata(&file_path) {
            if meta.len() >= self.max_file_bytes {
                let rotated = directory.join(format!("voiceinput-{}.1.jsonl", day_string));
                let _ = fs::remove_file(&rotated);
                if fs::rename(&file_path, &rotated).is_err() {
                    return false;
                }
            }
        }

        let Ok(mut line) = serde_json::to_string(entry) else {
            return false;
        };
        line.push('\n');

        OpenOptions::new()
            .create(true)
            .append(true)
            .open(&file_path)
            .and_then(|mut f| f.write_all(line.as_bytes()))
            .is_ok()
    }

    fn prune_old_logs(&self, directory: &Path) {
        let Ok(entries) = fs::read_dir(directory) else {
            return;
        };
        let cutoff = Utc::now() - Duration::days(self.retention_days);
        for entry in entries.flatten() {
            let path = entry.path();
            let Some(name) = path.file_name().and_then(|n| n.to_str()) else {
                continue;
            };
            if !name.starts_with("voiceinput-") || !name.ends_with(".jsonl") {
                continue;
            }
            if let Ok(meta) = entry.metadata() {
                if let Ok(modified) = meta.modified() {
                    let dt: chrono::DateTime<Utc> = modified.into();
                    if dt < cutoff {
                        let _ = fs::remove_file(&path);
                    }
                }
            }
        }
    }
}
