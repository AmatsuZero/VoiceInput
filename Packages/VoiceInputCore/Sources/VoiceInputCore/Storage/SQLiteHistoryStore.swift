import Foundation
import SQLite3

private let SQLITE_TRANSIENT_DESTRUCTOR = unsafeBitCast(-1, to: sqlite3_destructor_type.self)

/// Cross-platform SQLite 3 WAL store with iCloud-ready schema and emergency JSONL fallback.
public final class SQLiteHistoryStore: @unchecked Sendable {
    public let databaseURL: URL
    public let emergencyJournalURL: URL
    public let deviceId: String

    private let lock = NSLock()
    private var db: OpaquePointer?
    private var inMemoryFallbackRecords: [DictationRecord] = []
    private var inMemoryDictionary: [DictionaryEntry] = []
    private var inMemoryAppModes: [String: PolishMode] = [:]
    private var _isDegraded = false

    public init(
        databaseURL: URL,
        emergencyJournalURL: URL? = nil,
        deviceId: String = Host.current().localizedName ?? "mac-local"
    ) {
        self.databaseURL = databaseURL
        self.emergencyJournalURL = emergencyJournalURL
            ?? databaseURL.deletingLastPathComponent().appendingPathComponent("emergency-history.jsonl")
        self.deviceId = deviceId
        openAndMigrate()
        replayEmergencyJournalIfNeeded()
    }

    deinit {
        if let db = db {
            sqlite3_close(db)
        }
    }

    public var isDegraded: Bool {
        lock.lock()
        defer { lock.unlock() }
        return _isDegraded
    }

    // MARK: - Dictation Records

    @discardableResult
    public func save(record: DictationRecord) -> Bool {
        lock.lock()
        defer { lock.unlock() }

        if !_isDegraded, let db = db, upsertRecordSQL(db: db, record: record) {
            return true
        }

        // Degraded path: append to emergency JSONL journal, and always keep in memory
        _isDegraded = true
        inMemoryFallbackRecords.removeAll { $0.id == record.id }
        inMemoryFallbackRecords.insert(record, at: 0)
        _ = appendToEmergencyJournal(record)
        return false
    }

    public func fetchRecent(limit: Int = 20, appBundleId: String? = nil, query: String? = nil) -> [DictationRecord] {
        lock.lock()
        defer { lock.unlock() }

        var results: [DictationRecord] = []
        if let db = db, !_isDegraded {
            results = queryRecordsSQL(db: db, limit: limit, appBundleId: appBundleId, query: query)
        }
        if !inMemoryFallbackRecords.isEmpty {
            let existingIds = Set(results.map(\.id))
            let extra = inMemoryFallbackRecords.filter { rec in
                rec.deletedAt == nil && !existingIds.contains(rec.id)
                    && (appBundleId == nil || rec.appBundleId == appBundleId)
                    && (query == nil || query!.isEmpty || rec.finalText.localizedCaseInsensitiveContains(query!) || rec.rawText.localizedCaseInsensitiveContains(query!))
            }
            results.append(contentsOf: extra)
            results.sort { $0.createdAt > $1.createdAt }
            if results.count > limit {
                results = Array(results.prefix(limit))
            }
        }
        return results
    }

    public func fetchPendingRecoveries() -> [DictationRecord] {
        lock.lock()
        defer { lock.unlock() }

        var results: [DictationRecord] = []
        if let db = db, !_isDegraded {
            results = queryPendingRecoveriesSQL(db: db)
        }
        let existingIds = Set(results.map(\.id))
        let extra = inMemoryFallbackRecords.filter { $0.deletedAt == nil && $0.needsRecovery && !existingIds.contains($0.id) }
        results.append(contentsOf: extra)
        return results.sorted { $0.createdAt > $1.createdAt }
    }

    public func softDelete(recordId: UUID) {
        lock.lock()
        defer { lock.unlock() }

        let now = Date()
        inMemoryFallbackRecords.removeAll { $0.id == recordId }
        guard let db = db, !_isDegraded else { return }
        let sql = "UPDATE dictation_records SET deleted_at = ?, updated_at = ?, sync_state = ? WHERE id = ?;"
        var stmt: OpaquePointer?
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            sqlite3_bind_double(stmt, 1, now.timeIntervalSince1970)
            sqlite3_bind_double(stmt, 2, now.timeIntervalSince1970)
            sqlite3_bind_text(stmt, 3, SyncState.pendingUpload.rawValue, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_bind_text(stmt, 4, recordId.uuidString, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_step(stmt)
        }
        sqlite3_finalize(stmt)
    }

    // MARK: - Personal Dictionary

    @discardableResult
    public func upsertDictionaryEntry(_ entry: DictionaryEntry) -> Bool {
        lock.lock()
        defer { lock.unlock() }

        inMemoryDictionary.removeAll { $0.term.caseInsensitiveCompare(entry.term) == .orderedSame || $0.id == entry.id }
        inMemoryDictionary.append(entry)

        guard let db = db, !_isDegraded else { return false }
        let aliasesJSON = (try? String(data: JSONEncoder().encode(entry.aliases), encoding: .utf8)) ?? "[]"
        let sql = """
        INSERT INTO dictionary_entries (id, term, aliases_json, created_at, updated_at, deleted_at, device_id, sync_state)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(id) DO UPDATE SET
          term = excluded.term,
          aliases_json = excluded.aliases_json,
          updated_at = excluded.updated_at,
          deleted_at = excluded.deleted_at,
          sync_state = excluded.sync_state;
        """
        var stmt: OpaquePointer?
        guard sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK else {
            sqlite3_finalize(stmt)
            return false
        }
        defer { sqlite3_finalize(stmt) }
        sqlite3_bind_text(stmt, 1, entry.id.uuidString, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 2, entry.term, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 3, aliasesJSON, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_double(stmt, 4, entry.createdAt.timeIntervalSince1970)
        sqlite3_bind_double(stmt, 5, entry.updatedAt.timeIntervalSince1970)
        if let deleted = entry.deletedAt {
            sqlite3_bind_double(stmt, 6, deleted.timeIntervalSince1970)
        } else {
            sqlite3_bind_null(stmt, 6)
        }
        sqlite3_bind_text(stmt, 7, entry.deviceId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 8, entry.syncState.rawValue, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        return sqlite3_step(stmt) == SQLITE_DONE
    }

    public func fetchDictionaryEntries() -> [DictionaryEntry] {
        lock.lock()
        defer { lock.unlock() }

        guard let db = db, !_isDegraded else {
            return inMemoryDictionary.filter { $0.deletedAt == nil }
        }
        let sql = "SELECT id, term, aliases_json, created_at, updated_at, deleted_at, device_id, sync_state FROM dictionary_entries WHERE deleted_at IS NULL ORDER BY term COLLATE NOCASE ASC;"
        var stmt: OpaquePointer?
        var out: [DictionaryEntry] = []
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            while sqlite3_step(stmt) == SQLITE_ROW {
                guard let idStr = columnString(stmt, 0), let id = UUID(uuidString: idStr),
                      let term = columnString(stmt, 1) else { continue }
                let aliasesStr = columnString(stmt, 2) ?? "[]"
                let aliases = (try? JSONDecoder().decode([String].self, from: Data(aliasesStr.utf8))) ?? []
                let created = Date(timeIntervalSince1970: sqlite3_column_double(stmt, 3))
                let updated = Date(timeIntervalSince1970: sqlite3_column_double(stmt, 4))
                let dev = columnString(stmt, 6) ?? deviceId
                let sync = SyncState(rawValue: columnString(stmt, 7) ?? "") ?? .localOnly
                out.append(DictionaryEntry(
                    id: id,
                    term: term,
                    aliases: aliases,
                    createdAt: created,
                    updatedAt: updated,
                    deletedAt: nil,
                    deviceId: dev,
                    syncState: sync
                ))
            }
        }
        sqlite3_finalize(stmt)
        return out
    }

    public func deleteDictionaryTerm(_ term: String) {
        lock.lock()
        defer { lock.unlock() }

        let now = Date()
        inMemoryDictionary.removeAll { $0.term.caseInsensitiveCompare(term) == .orderedSame }
        guard let db = db, !_isDegraded else { return }
        let sql = "UPDATE dictionary_entries SET deleted_at = ?, updated_at = ? WHERE LOWER(term) = LOWER(?);"
        var stmt: OpaquePointer?
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            sqlite3_bind_double(stmt, 1, now.timeIntervalSince1970)
            sqlite3_bind_double(stmt, 2, now.timeIntervalSince1970)
            sqlite3_bind_text(stmt, 3, term, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_step(stmt)
        }
        sqlite3_finalize(stmt)
    }

    // MARK: - Per-App Polish Mode Preferences

    public func setPolishMode(_ mode: PolishMode, forApp bundleId: String) {
        lock.lock()
        defer { lock.unlock() }

        inMemoryAppModes[bundleId] = mode
        guard let db = db, !_isDegraded else { return }
        let now = Date().timeIntervalSince1970
        let sql = """
        INSERT INTO app_polish_preferences (app_bundle_id, polish_mode, updated_at, device_id, sync_state)
        VALUES (?, ?, ?, ?, ?)
        ON CONFLICT(app_bundle_id) DO UPDATE SET
          polish_mode = excluded.polish_mode,
          updated_at = excluded.updated_at,
          sync_state = excluded.sync_state;
        """
        var stmt: OpaquePointer?
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            sqlite3_bind_text(stmt, 1, bundleId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_bind_text(stmt, 2, mode.rawValue, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_bind_double(stmt, 3, now)
            sqlite3_bind_text(stmt, 4, deviceId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_bind_text(stmt, 5, SyncState.localOnly.rawValue, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            sqlite3_step(stmt)
        }
        sqlite3_finalize(stmt)
    }

    public func polishMode(forApp bundleId: String) -> PolishMode? {
        lock.lock()
        defer { lock.unlock() }

        if let cached = inMemoryAppModes[bundleId] {
            return cached
        }
        guard let db = db, !_isDegraded else { return nil }
        let sql = "SELECT polish_mode FROM app_polish_preferences WHERE app_bundle_id = ? LIMIT 1;"
        var stmt: OpaquePointer?
        var found: PolishMode?
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            sqlite3_bind_text(stmt, 1, bundleId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
            if sqlite3_step(stmt) == SQLITE_ROW, let str = columnString(stmt, 0) {
                found = PolishMode(rawValue: str)
                if let f = found { inMemoryAppModes[bundleId] = f }
            }
        }
        sqlite3_finalize(stmt)
        return found
    }

    // MARK: - SQLite Internals

    private func openAndMigrate() {
        lock.lock()
        defer { lock.unlock() }

        let fm = FileManager.default
        do {
            try fm.createDirectory(at: databaseURL.deletingLastPathComponent(), withIntermediateDirectories: true)
        } catch {
            _isDegraded = true
            return
        }

        var handle: OpaquePointer?
        let flags = SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_FULLMUTEX
        guard sqlite3_open_v2(databaseURL.path, &handle, flags, nil) == SQLITE_OK, let opened = handle else {
            if let handle = handle { sqlite3_close(handle) }
            _isDegraded = true
            return
        }

        self.db = opened
        let pragmas = """
        PRAGMA journal_mode = WAL;
        PRAGMA synchronous = NORMAL;
        PRAGMA busy_timeout = 3000;
        """
        if sqlite3_exec(opened, pragmas, nil, nil, nil) != SQLITE_OK {
            _isDegraded = true
            return
        }

        let schema = """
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
        """
        if sqlite3_exec(opened, schema, nil, nil, nil) != SQLITE_OK {
            _isDegraded = true
        }
    }

    private func upsertRecordSQL(db: OpaquePointer, record: DictationRecord) -> Bool {
        let sql = """
        INSERT INTO dictation_records (
            id, created_at, updated_at, deleted_at, device_id, sync_state,
            app_bundle_id, polish_mode, raw_text, final_text, duration_ms,
            engine_id, polisher_id, audio_file_path, needs_recovery
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(id) DO UPDATE SET
            updated_at = excluded.updated_at,
            deleted_at = excluded.deleted_at,
            sync_state = excluded.sync_state,
            raw_text = excluded.raw_text,
            final_text = excluded.final_text,
            audio_file_path = excluded.audio_file_path,
            needs_recovery = excluded.needs_recovery;
        """
        var stmt: OpaquePointer?
        guard sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK else {
            sqlite3_finalize(stmt)
            return false
        }
        defer { sqlite3_finalize(stmt) }
        sqlite3_bind_text(stmt, 1, record.id.uuidString, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_double(stmt, 2, record.createdAt.timeIntervalSince1970)
        sqlite3_bind_double(stmt, 3, record.updatedAt.timeIntervalSince1970)
        if let deleted = record.deletedAt {
            sqlite3_bind_double(stmt, 4, deleted.timeIntervalSince1970)
        } else {
            sqlite3_bind_null(stmt, 4)
        }
        sqlite3_bind_text(stmt, 5, record.deviceId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 6, record.syncState.rawValue, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 7, record.appBundleId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 8, record.polishMode.rawValue, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 9, record.rawText, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 10, record.finalText, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_int(stmt, 11, Int32(record.durationMs))
        sqlite3_bind_text(stmt, 12, record.engineId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        sqlite3_bind_text(stmt, 13, record.polisherId, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        if let path = record.audioFilePath {
            sqlite3_bind_text(stmt, 14, path, -1, SQLITE_TRANSIENT_DESTRUCTOR)
        } else {
            sqlite3_bind_null(stmt, 14)
        }
        sqlite3_bind_int(stmt, 15, record.needsRecovery ? 1 : 0)
        return sqlite3_step(stmt) == SQLITE_DONE
    }

    private func queryRecordsSQL(db: OpaquePointer, limit: Int, appBundleId: String?, query: String?) -> [DictationRecord] {
        var clauses = ["deleted_at IS NULL"]
        if appBundleId != nil { clauses.append("app_bundle_id = ?") }
        if let q = query, !q.isEmpty { clauses.append("(final_text LIKE ? OR raw_text LIKE ?)") }
        let sql = """
        SELECT id, created_at, updated_at, deleted_at, device_id, sync_state,
               app_bundle_id, polish_mode, raw_text, final_text, duration_ms,
               engine_id, polisher_id, audio_file_path, needs_recovery
        FROM dictation_records
        WHERE \(clauses.joined(separator: " AND "))
        ORDER BY created_at DESC
        LIMIT ?;
        """
        var stmt: OpaquePointer?
        var out: [DictationRecord] = []
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            var bindIdx: Int32 = 1
            if let bundle = appBundleId {
                sqlite3_bind_text(stmt, bindIdx, bundle, -1, SQLITE_TRANSIENT_DESTRUCTOR)
                bindIdx += 1
            }
            if let q = query, !q.isEmpty {
                let pattern = "%\(q)%"
                sqlite3_bind_text(stmt, bindIdx, pattern, -1, SQLITE_TRANSIENT_DESTRUCTOR)
                bindIdx += 1
                sqlite3_bind_text(stmt, bindIdx, pattern, -1, SQLITE_TRANSIENT_DESTRUCTOR)
                bindIdx += 1
            }
            sqlite3_bind_int(stmt, bindIdx, Int32(max(1, limit)))
            while sqlite3_step(stmt) == SQLITE_ROW {
                if let rec = decodeRecordRow(stmt) { out.append(rec) }
            }
        }
        sqlite3_finalize(stmt)
        return out
    }

    private func queryPendingRecoveriesSQL(db: OpaquePointer) -> [DictationRecord] {
        let sql = """
        SELECT id, created_at, updated_at, deleted_at, device_id, sync_state,
               app_bundle_id, polish_mode, raw_text, final_text, duration_ms,
               engine_id, polisher_id, audio_file_path, needs_recovery
        FROM dictation_records
        WHERE deleted_at IS NULL AND needs_recovery = 1
        ORDER BY created_at DESC;
        """
        var stmt: OpaquePointer?
        var out: [DictationRecord] = []
        if sqlite3_prepare_v2(db, sql, -1, &stmt, nil) == SQLITE_OK {
            while sqlite3_step(stmt) == SQLITE_ROW {
                if let rec = decodeRecordRow(stmt) { out.append(rec) }
            }
        }
        sqlite3_finalize(stmt)
        return out
    }

    private func decodeRecordRow(_ stmt: OpaquePointer?) -> DictationRecord? {
        guard let idStr = columnString(stmt, 0), let id = UUID(uuidString: idStr) else { return nil }
        let created = Date(timeIntervalSince1970: sqlite3_column_double(stmt, 1))
        let updated = Date(timeIntervalSince1970: sqlite3_column_double(stmt, 2))
        let deleted: Date? = sqlite3_column_type(stmt, 3) == SQLITE_NULL ? nil : Date(timeIntervalSince1970: sqlite3_column_double(stmt, 3))
        let dev = columnString(stmt, 4) ?? deviceId
        let sync = SyncState(rawValue: columnString(stmt, 5) ?? "") ?? .localOnly
        let app = columnString(stmt, 6) ?? "unknown"
        let mode = PolishMode(rawValue: columnString(stmt, 7) ?? "") ?? .written
        let raw = columnString(stmt, 8) ?? ""
        let final = columnString(stmt, 9) ?? ""
        let dur = Int(sqlite3_column_int(stmt, 10))
        let eng = columnString(stmt, 11) ?? "unknown"
        let pol = columnString(stmt, 12) ?? "unknown"
        let audioPath = columnString(stmt, 13)
        let recovery = sqlite3_column_int(stmt, 14) != 0
        return DictationRecord(
            id: id,
            createdAt: created,
            updatedAt: updated,
            deletedAt: deleted,
            deviceId: dev,
            syncState: sync,
            appBundleId: app,
            polishMode: mode,
            rawText: raw,
            finalText: final,
            durationMs: dur,
            engineId: eng,
            polisherId: pol,
            audioFilePath: audioPath,
            needsRecovery: recovery
        )
    }

    private func columnString(_ stmt: OpaquePointer?, _ index: Int32) -> String? {
        guard sqlite3_column_type(stmt, index) != SQLITE_NULL,
              let ptr = sqlite3_column_text(stmt, index) else { return nil }
        return String(cString: ptr)
    }

    private func appendToEmergencyJournal(_ record: DictationRecord) -> Bool {
        do {
            let encoder = JSONEncoder()
            encoder.dateEncodingStrategy = .iso8601
            var data = try encoder.encode(record)
            data.append(0x0A)
            let fm = FileManager.default
            if !fm.fileExists(atPath: emergencyJournalURL.path) {
                try data.write(to: emergencyJournalURL, options: .atomic)
            } else {
                let handle = try FileHandle(forWritingTo: emergencyJournalURL)
                defer { try? handle.close() }
                try handle.seekToEnd()
                try handle.write(contentsOf: data)
            }
            return true
        } catch {
            return false
        }
    }

    private func replayEmergencyJournalIfNeeded() {
        lock.lock()
        defer { lock.unlock() }

        guard !_isDegraded, let db = db else { return }
        let fm = FileManager.default
        guard fm.fileExists(atPath: emergencyJournalURL.path),
              let content = try? String(contentsOf: emergencyJournalURL, encoding: .utf8) else { return }

        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        var allReplayed = true
        for line in content.split(separator: "\n") {
            guard let data = line.data(using: .utf8),
                  let record = try? decoder.decode(DictationRecord.self, from: data) else { continue }
            if !upsertRecordSQL(db: db, record: record) {
                allReplayed = false
            }
        }
        if allReplayed {
            try? fm.removeItem(at: emergencyJournalURL)
        }
    }
}
