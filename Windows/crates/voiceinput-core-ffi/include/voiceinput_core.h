#ifndef VOICEINPUT_CORE_H
#define VOICEINPUT_CORE_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct VoiceInputCoreHandle VoiceInputCoreHandle;

/// Creates a new headless VoiceInput core instance backed by SQLite WAL at `db_path_utf8`.
VoiceInputCoreHandle* vi_core_create(const char* db_path_utf8, const char* device_id_utf8);

/// Destroys a previously created core handle.
void vi_core_destroy(VoiceInputCoreHandle* handle);

/// Returns the core version string (static, do not free).
const char* vi_core_version(void);

/// Feeds 16 kHz mono Int16 PCM samples into the active dictation session.
void vi_core_push_pcm16(VoiceInputCoreHandle* handle, const int16_t* samples, size_t count);

/// Dispatches a JSON-encoded `CoreCommand` and returns a heap-allocated JSON snapshot string.
/// Caller must release the returned string via `vi_core_free_string`.
char* vi_core_dispatch_json(VoiceInputCoreHandle* handle, const char* command_json_utf8);

/// Returns the current `CoreStateSnapshot` as a heap-allocated JSON string.
/// Caller must release via `vi_core_free_string`.
char* vi_core_snapshot_json(VoiceInputCoreHandle* handle);

/// Frees a heap-allocated UTF-8 string returned by `vi_core_*`.
void vi_core_free_string(char* ptr);

#ifdef __cplusplus
}
#endif

#endif /* VOICEINPUT_CORE_H */
