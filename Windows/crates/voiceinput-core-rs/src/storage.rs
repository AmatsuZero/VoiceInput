use crate::contract::{DictationRecord, DictionaryEntry, PolishMode, SyncState};
use chrono::{DateTime, TimeZone, Utc};
use rusqlite::{params, Connection, OpenFlags};
use std::collections::{HashMap, HashSet};
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::PathBuf;
use std::sync::Mutex;
use uuid::Uuid;

struct StoreInner {
    conn: Option<Connection>,
    is_degraded: bool,
    in_memory_records: Vec<DictationRecord>,
    in_memory_dictionary: Vec<DictionaryEntry>,
    in_memory_app_modes: HashMap<String, PolishMode>,
}

/// Cross-platform SQLite 3 WAL store strictly aligned with macOS `SQLiteHistoryStore.swift`,
/// including `emergency-history.jsonl` fallback and automatic startup replay.
pub struct SqliteHistoryStore {
    pub database_path: PathBuf,
    pub emergency_journal_path: PathBuf,
    pub device_id: String,
    inner: Mutex<StoreInner>,
}

fn dt_to_epoch(dt: DateTime<Utc>) -> f64 {
    dt.timestamp() as f64 + (dt.timestamp_subsec_nanos() as f64 / 1_000_000_000.0)
}

fn epoch_to_dt(secs: f64) -> DateTime<Utc> {
    let whole = secs.floor() as i64;
    let nanos = ((secs - secs.floor()).clamp(0.0, 0.999_999_999) * 1_000_000_000.0) as u32;
    Utc.timestamp_opt(whole, nanos).single().unwrap_or_else(Utc::now)
}

impl SqliteHistoryStore {
    pub fn open(database_path: PathBuf, emergency_journal_path: Option<PathBuf>, device_id: String) -> Self {
        let journal = emergency_journal_path.unwrap_or_else(|| {
            database_path
                .parent()
                .map(|p| p.join("emergency-history.jsonl"))
                .unwrap_or_else(|| PathBuf::from("emergency-history.jsonl"))
        });

        let store = Self {
            database_path,
            emergency_journal_path: journal,
            device_id,
            inner: Mutex::new(StoreInner {
                conn: None,
                is_degraded: false,
                in_memory_records: Vec::new(),
                in_memory_dictionary: Vec::new(),
                in_memory_app_modes: HashMap::new(),
            }),
        };

        store.open_and_migrate();
        store.replay_emergency_journal_if_needed();
        store
    }

    pub fn is_degraded(&self) -> bool {
        self.inner.lock().expect("lock").is_degraded
    }

    // MARK: - Dictation Records

    pub fn save_record(&self, record: &DictationRecord) -> bool {
        let mut g = self.inner.lock().expect("lock");
        if !g.is_degraded {
            if let Some(ref conn) = g.conn {
                if Self::upsert_record_sql(conn, record).is_ok() {
                    return true;
                }
            }
        }

        // Degraded path: keep in memory + append to emergency JSONL journal
        g.is_degraded = true;
        g.in_memory_records.retain(|r| r.id != record.id);
        g.in_memory_records.insert(0, record.clone());
        let _ = self.append_to_emergency_journal(record);
        false
    }

    pub fn fetch_recent(
        &self,
        limit: usize,
        app_bundle_id: Option<&str>,
        query: Option<&str>,
    ) -> Vec<DictationRecord> {
        let g = self.inner.lock().expect("lock");
        let limit = limit.max(1);
        let mut results = Vec::new();
        if !g.is_degraded {
            if let Some(ref conn) = g.conn {
                results = Self::query_records_sql(conn, limit, app_bundle_id, query, &self.device_id);
            }
        }

        if !g.in_memory_records.is_empty() {
            let existing: HashSet<Uuid> = results.iter().map(|r| r.id).collect();
            let q_lower = query.map(|q| q.to_lowercase());
            for rec in &g.in_memory_records {
                if rec.deleted_at.is_some() || existing.contains(&rec.id) {
                    continue;
                }
                if let Some(bundle) = app_bundle_id {
                    if rec.app_bundle_id != bundle {
                        continue;
                    }
                }
                if let Some(ref ql) = q_lower {
                    if !ql.is_empty()
                        && !rec.final_text.to_lowercase().contains(ql)
                        && !rec.raw_text.to_lowercase().contains(ql)
                    {
                        continue;
                    }
                }
                results.push(rec.clone());
            }
            results.sort_by(|a, b| b.created_at.cmp(&a.created_at));
            results.truncate(limit);
        }
        results
    }

    pub fn fetch_pending_recoveries(&self) -> Vec<DictationRecord> {
        let g = self.inner.lock().expect("lock");
        let mut results = Vec::new();
        if !g.is_degraded {
            if let Some(ref conn) = g.conn {
                results = Self::query_pending_recoveries_sql(conn, &self.device_id);
            }
        }
        let existing: HashSet<Uuid> = results.iter().map(|r| r.id).collect();
        for rec in &g.in_memory_records {
            if rec.deleted_at.is_none() && rec.needs_recovery && !existing.contains(&rec.id) {
                results.push(rec.clone());
            }
        }
        results.sort_by(|a, b| b.created_at.cmp(&a.created_at));
        results
    }

    pub fn soft_delete(&self, record_id: Uuid) {
        let mut g = self.inner.lock().expect("lock");
        g.in_memory_records.retain(|r| r.id != record_id);
        if g.is_degraded {
            return;
        }
        if let Some(ref conn) = g.conn {
            let now = dt_to_epoch(Utc::now());
            let _ = conn.execute(
                "UPDATE dictation_records SET deleted_at = ?1, updated_at = ?2, sync_state = ?3 WHERE id = ?4",
                params![now, now, SyncState::PendingUpload.as_str(), record_id.to_string()],
            );
        }
    }

    // MARK: - Personal Dictionary

    pub fn upsert_dictionary_entry(&self, entry: &DictionaryEntry) -> bool {
        let mut g = self.inner.lock().expect("lock");
        g.in_memory_dictionary
            .retain(|e| !e.term.eq_ignore_ascii_case(&entry.term) && e.id != entry.id);
        g.in_memory_dictionary.push(entry.clone());

        if g.is_degraded {
            return false;
        }
        let Some(ref conn) = g.conn else { return false };
        let aliases_json = serde_json::to_string(&entry.aliases).unwrap_or_else(|_| "[]".to_string());
        let res = conn.execute(
            "INSERT INTO dictionary_entries (id, term, aliases_json, created_at, updated_at, deleted_at, device_id, sync_state)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
             ON CONFLICT(id) DO UPDATE SET
               term = excluded.term,
               aliases_json = excluded.aliases_json,
               updated_at = excluded.updated_at,
               deleted_at = excluded.deleted_at,
               sync_state = excluded.sync_state",
            params![
                entry.id.to_string(),
                entry.term,
                aliases_json,
                dt_to_epoch(entry.created_at),
                dt_to_epoch(entry.updated_at),
                entry.deleted_at.map(dt_to_epoch),
                entry.device_id,
                entry.sync_state.as_str(),
            ],
        );
        res.is_ok()
    }

    pub fn fetch_dictionary_entries(&self) -> Vec<DictionaryEntry> {
        let g = self.inner.lock().expect("lock");
        if g.is_degraded {
            return g
                .in_memory_dictionary
                .iter()
                .filter(|e| e.deleted_at.is_none())
                .cloned()
                .collect();
        }
        let Some(ref conn) = g.conn else {
            return Vec::new();
        };
        let mut stmt = match conn.prepare(
            "SELECT id, term, aliases_json, created_at, updated_at, deleted_at, device_id, sync_state
             FROM dictionary_entries WHERE deleted_at IS NULL ORDER BY term COLLATE NOCASE ASC",
        ) {
            Ok(s) => s,
            Err(_) => return Vec::new(),
        };

        let device_fallback = self.device_id.clone();
        let rows = stmt
            .query_map([], move |row| {
                let id_str: String = row.get(0)?;
                let term: String = row.get(1)?;
                let aliases_str: String = row.get(2)?;
                let created: f64 = row.get(3)?;
                let updated: f64 = row.get(4)?;
                let dev: String = row.get(6).unwrap_or_else(|_| device_fallback.clone());
                let sync_str: String = row.get(7).unwrap_or_else(|_| "local_only".to_string());
                Ok((id_str, term, aliases_str, created, updated, dev, sync_str))
            })
            .ok();

        let mut out = Vec::new();
        if let Some(iter) = rows {
            for item in iter.flatten() {
                if let Ok(id) = Uuid::parse_str(&item.0) {
                    let aliases: Vec<String> = serde_json::from_str(&item.2).unwrap_or_default();
                    out.push(DictionaryEntry {
                        id,
                        term: item.1,
                        aliases,
                        created_at: epoch_to_dt(item.3),
                        updated_at: epoch_to_dt(item.4),
                        deleted_at: None,
                        device_id: item.5,
                        sync_state: SyncState::from_str_or_default(&item.6),
                    });
                }
            }
        }
        out
    }

    pub fn delete_dictionary_term(&self, term: &str) {
        let mut g = self.inner.lock().expect("lock");
        g.in_memory_dictionary.retain(|e| !e.term.eq_ignore_ascii_case(term));
        if g.is_degraded {
            return;
        }
        if let Some(ref conn) = g.conn {
            let now = dt_to_epoch(Utc::now());
            let _ = conn.execute(
                "UPDATE dictionary_entries SET deleted_at = ?1, updated_at = ?2 WHERE LOWER(term) = LOWER(?3)",
                params![now, now, term],
            );
        }
    }

    // MARK: - Per-App Polish Mode Preferences

    pub fn set_polish_mode(&self, mode: PolishMode, app_bundle_id: &str) {
        let mut g = self.inner.lock().expect("lock");
        g.in_memory_app_modes.insert(app_bundle_id.to_string(), mode);
        if g.is_degraded {
            return;
        }
        if let Some(ref conn) = g.conn {
            let now = dt_to_epoch(Utc::now());
            let _ = conn.execute(
                "INSERT INTO app_polish_preferences (app_bundle_id, polish_mode, updated_at, device_id, sync_state)
                 VALUES (?1, ?2, ?3, ?4, ?5)
                 ON CONFLICT(app_bundle_id) DO UPDATE SET
                   polish_mode = excluded.polish_mode,
                   updated_at = excluded.updated_at,
                   sync_state = excluded.sync_state",
                params![
                    app_bundle_id,
                    mode.as_str(),
                    now,
                    self.device_id,
                    SyncState::LocalOnly.as_str(),
                ],
            );
        }
    }

    pub fn polish_mode_for_app(&self, app_bundle_id: &str) -> Option<PolishMode> {
        let mut g = self.inner.lock().expect("lock");
        if let Some(&cached) = g.in_memory_app_modes.get(app_bundle_id) {
            return Some(cached);
        }
        if g.is_degraded {
            return None;
        }
        let found = g.conn.as_ref().and_then(|conn| {
            conn.query_row(
                "SELECT polish_mode FROM app_polish_preferences WHERE app_bundle_id = ?1 LIMIT 1",
                params![app_bundle_id],
                |row| row.get::<_, String>(0),
            )
            .ok()
            .and_then(|s| PolishMode::from_str_opt(&s))
        });
        if let Some(m) = found {
            g.in_memory_app_modes.insert(app_bundle_id.to_string(), m);
        }
        found
    }

    // MARK: - SQLite Internals

    fn open_and_migrate(&self) {
        let mut g = self.inner.lock().expect("lock");
        if let Some(parent) = self.database_path.parent() {
            if fs::create_dir_all(parent).is_err() {
                g.is_degraded = true;
                return;
            }
        }

        let flags = OpenFlags::SQLITE_OPEN_READ_WRITE
            | OpenFlags::SQLITE_OPEN_CREATE
            | OpenFlags::SQLITE_OPEN_FULL_MUTEX;

        let conn = match Connection::open_with_flags(&self.database_path, flags) {
            Ok(c) => c,
            Err(_) => {
                g.is_degraded = true;
                return;
            }
        };

        let pragmas = "
            PRAGMA journal_mode = WAL;
            PRAGMA synchronous = NORMAL;
            PRAGMA busy_timeout = 3000;
        ";
        if conn.execute_batch(pragmas).is_err() {
            g.is_degraded = true;
            return;
        }

        let schema = "
            CREATE TABLE IF NOT EXISTS dictation_records (
                id TEXT PRIMARY KEY,
                created_at REAL NOT NULL,
                updated_at REAL NOT NULL,
                deleted_at REAL,
                device_id TEXT NOT NULL,
                sync_state TEXT NOT NULL,
                app_bundle_id TEXT NOT NULL,
                polish_mode TEXT NOT NULL,
                raw_text TEXT NOT NULL,
                final_text TEXT NOT NULL,
                duration_ms INTEGER NOT NULL,
                engine_id TEXT NOT NULL,
                polisher_id TEXT NOT NULL,
                audio_file_path TEXT,
                needs_recovery INTEGER NOT NULL DEFAULT 0
            );
            CREATE INDEX IF NOT EXISTS idx_dictation_created ON dictation_records(created_at DESC);
            CREATE TABLE IF NOT EXISTS dictionary_entries (
                id TEXT PRIMARY KEY,
                term TEXT NOT NULL,
                aliases_json TEXT NOT NULL,
                created_at REAL NOT NULL,
                updated_at REAL NOT NULL,
                deleted_at REAL,
                device_id TEXT NOT NULL,
                sync_state TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS app_polish_preferences (
                app_bundle_id TEXT PRIMARY KEY,
                polish_mode TEXT NOT NULL,
                updated_at REAL NOT NULL,
                device_id TEXT NOT NULL,
                sync_state TEXT NOT NULL
            );
        ";

        if conn.execute_batch(schema).is_err() {
            g.is_degraded = true;
            return;
        }

        g.conn = Some(conn);
    }

    fn upsert_record_sql(conn: &Connection, record: &DictationRecord) -> rusqlite::Result<usize> {
        conn.execute(
            "INSERT INTO dictation_records (
                id, created_at, updated_at, deleted_at, device_id, sync_state,
                app_bundle_id, polish_mode, raw_text, final_text, duration_ms,
                engine_id, polisher_id, audio_file_path, needs_recovery
            ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15)
            ON CONFLICT(id) DO UPDATE SET
                updated_at = excluded.updated_at,
                deleted_at = excluded.deleted_at,
                sync_state = excluded.sync_state,
                raw_text = excluded.raw_text,
                final_text = excluded.final_text,
                audio_file_path = excluded.audio_file_path,
                needs_recovery = excluded.needs_recovery",
            params![
                record.id.to_string(),
                dt_to_epoch(record.created_at),
                dt_to_epoch(record.updated_at),
                record.deleted_at.map(dt_to_epoch),
                record.device_id,
                record.sync_state.as_str(),
                record.app_bundle_id,
                record.polish_mode.as_str(),
                record.raw_text,
                record.final_text,
                record.duration_ms as i64,
                record.engine_id,
                record.polisher_id,
                record.audio_file_path,
                if record.needs_recovery { 1i32 } else { 0i32 },
            ],
        )
    }

    fn decode_row(row: &rusqlite::Row<'_>, default_device_id: &str) -> rusqlite::Result<Option<DictationRecord>> {
        let id_str: String = row.get(0)?;
        let Ok(id) = Uuid::parse_str(&id_str) else {
            return Ok(None);
        };
        let created: f64 = row.get(1)?;
        let updated: f64 = row.get(2)?;
        let deleted: Option<f64> = row.get(3)?;
        let device_id: String = row.get(4).unwrap_or_else(|_| default_device_id.to_string());
        let sync_str: String = row.get(5).unwrap_or_else(|_| "local_only".to_string());
        let app_bundle_id: String = row.get(6).unwrap_or_else(|_| "unknown".to_string());
        let mode_str: String = row.get(7).unwrap_or_else(|_| "written".to_string());
        let raw_text: String = row.get(8).unwrap_or_default();
        let final_text: String = row.get(9).unwrap_or_default();
        let duration_ms: i64 = row.get(10).unwrap_or(0);
        let engine_id: String = row.get(11).unwrap_or_else(|_| "unknown".to_string());
        let polisher_id: String = row.get(12).unwrap_or_else(|_| "unknown".to_string());
        let audio_file_path: Option<String> = row.get(13)?;
        let needs_recovery: i32 = row.get(14).unwrap_or(0);

        Ok(Some(DictationRecord {
            id,
            created_at: epoch_to_dt(created),
            updated_at: epoch_to_dt(updated),
            deleted_at: deleted.map(epoch_to_dt),
            device_id,
            sync_state: SyncState::from_str_or_default(&sync_str),
            app_bundle_id,
            polish_mode: PolishMode::from_str_opt(&mode_str).unwrap_or(PolishMode::Written),
            raw_text,
            final_text,
            duration_ms: duration_ms.max(0) as usize,
            engine_id,
            polisher_id,
            audio_file_path,
            needs_recovery: needs_recovery != 0,
        }))
    }

    fn query_records_sql(
        conn: &Connection,
        limit: usize,
        app_bundle_id: Option<&str>,
        query: Option<&str>,
        default_device_id: &str,
    ) -> Vec<DictationRecord> {
        let mut clauses = vec!["deleted_at IS NULL".to_string()];
        let mut values: Vec<rusqlite::types::Value> = Vec::new();
        if let Some(bundle) = app_bundle_id {
            clauses.push("app_bundle_id = ?".to_string());
            values.push(rusqlite::types::Value::Text(bundle.to_string()));
        }
        if let Some(q) = query {
            if !q.is_empty() {
                let pat = format!("%{}%", q);
                clauses.push("(final_text LIKE ? OR raw_text LIKE ?)".to_string());
                values.push(rusqlite::types::Value::Text(pat.clone()));
                values.push(rusqlite::types::Value::Text(pat));
            }
        }
        values.push(rusqlite::types::Value::Integer(limit.max(1) as i64));

        let sql = format!(
            "SELECT id, created_at, updated_at, deleted_at, device_id, sync_state,
                    app_bundle_id, polish_mode, raw_text, final_text, duration_ms,
                    engine_id, polisher_id, audio_file_path, needs_recovery
             FROM dictation_records
             WHERE {}
             ORDER BY created_at DESC
             LIMIT ?",
            clauses.join(" AND ")
        );

        let Ok(mut stmt) = conn.prepare(&sql) else {
            return Vec::new();
        };
        let params_iter = rusqlite::params_from_iter(values.iter());
        let Ok(rows) = stmt.query_map(params_iter, |row| Self::decode_row(row, default_device_id)) else {
            return Vec::new();
        };
        rows.flatten().flatten().collect()
    }

    fn query_pending_recoveries_sql(conn: &Connection, default_device_id: &str) -> Vec<DictationRecord> {
        let sql = "
            SELECT id, created_at, updated_at, deleted_at, device_id, sync_state,
                   app_bundle_id, polish_mode, raw_text, final_text, duration_ms,
                   engine_id, polisher_id, audio_file_path, needs_recovery
            FROM dictation_records
            WHERE deleted_at IS NULL AND needs_recovery = 1
            ORDER BY created_at DESC
        ";
        let Ok(mut stmt) = conn.prepare(sql) else {
            return Vec::new();
        };
        let Ok(rows) = stmt.query_map([], |row| Self::decode_row(row, default_device_id)) else {
            return Vec::new();
        };
        rows.flatten().flatten().collect()
    }

    fn append_to_emergency_journal(&self, record: &DictationRecord) -> bool {
        let Ok(mut line) = serde_json::to_string(record) else {
            return false;
        };
        line.push('\n');
        if let Some(parent) = self.emergency_journal_path.parent() {
            let _ = fs::create_dir_all(parent);
        }
        OpenOptions::new()
            .create(true)
            .append(true)
            .open(&self.emergency_journal_path)
            .and_then(|mut f| f.write_all(line.as_bytes()))
            .is_ok()
    }

    fn replay_emergency_journal_if_needed(&self) {
        let g = self.inner.lock().expect("lock");
        if g.is_degraded {
            return;
        }
        let Some(ref conn) = g.conn else { return };
        let Ok(content) = fs::read_to_string(&self.emergency_journal_path) else {
            return;
        };
        let mut all_replayed = true;
        for line in content.lines() {
            let trimmed = line.trim();
            if trimmed.is_empty() {
                continue;
            }
            if let Ok(record) = serde_json::from_str::<DictationRecord>(trimmed) {
                if Self::upsert_record_sql(conn, &record).is_err() {
                    all_replayed = false;
                }
            }
        }
        if all_replayed {
            let _ = fs::remove_file(&self.emergency_journal_path);
        }
    }
}
