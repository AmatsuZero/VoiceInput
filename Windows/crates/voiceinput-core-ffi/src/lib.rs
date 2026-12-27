use std::ffi::{CStr, CString};
use std::os::raw::c_char;
use std::path::PathBuf;
use std::sync::Arc;
use voiceinput_core_rs::contract::{
    AsrEngine, AsrTranscriptionOutput, CoreCommand, CoreResult, NoopSyncAdapter,
};
use voiceinput_core_rs::coordinator::SessionCoordinator;
use voiceinput_core_rs::diagnostics::DiagnosticsLogger;
use voiceinput_core_rs::memory::MemoryBudgetGuard;
use voiceinput_core_rs::pipeline::PostProcessingPipeline;
use voiceinput_core_rs::storage::SqliteHistoryStore;

struct PlaceholderFfiAsr;
impl AsrEngine for PlaceholderFfiAsr {
    fn engine_id(&self) -> &str {
        "ffi-noop-asr"
    }
    fn transcribe(&self, _pcm: &[i16], _sr: i32) -> CoreResult<AsrTranscriptionOutput> {
        Ok(AsrTranscriptionOutput {
            text: String::new(),
            engine_id: self.engine_id().to_string(),
            confidence: None,
        })
    }
    fn unload_if_possible(&self) {}
}

pub struct VoiceInputCoreHandle {
    coordinator: SessionCoordinator,
}

static VERSION_CSTR: &[u8] = b"0.2.0-windows-mvp\0";

#[no_mangle]
pub extern "C" fn vi_core_version() -> *const c_char {
    VERSION_CSTR.as_ptr() as *const c_char
}

#[no_mangle]
pub unsafe extern "C" fn vi_core_create(
    db_path_utf8: *const c_char,
    device_id_utf8: *const c_char,
) -> *mut VoiceInputCoreHandle {
    let db_path = if db_path_utf8.is_null() {
        PathBuf::from("voiceinput.sqlite3")
    } else {
        PathBuf::from(CStr::from_ptr(db_path_utf8).to_string_lossy().into_owned())
    };
    let device_id = if device_id_utf8.is_null() {
        "ffi-device".to_string()
    } else {
        CStr::from_ptr(device_id_utf8).to_string_lossy().into_owned()
    };

    let store = Arc::new(SqliteHistoryStore::open(db_path, None, device_id));
    let logger = Arc::new(DiagnosticsLogger::default());
    let guard = Arc::new(MemoryBudgetGuard::new(
        8 * 1024 * 1024 * 1024,
        300.0,
        Some(logger.clone()),
        None,
    ));
    let coordinator = SessionCoordinator::with_defaults(
        Arc::new(PlaceholderFfiAsr),
        PostProcessingPipeline::default(),
        store,
        guard,
        Arc::new(NoopSyncAdapter),
        logger,
        None,
    );
    Box::into_raw(Box::new(VoiceInputCoreHandle { coordinator }))
}

#[no_mangle]
pub unsafe extern "C" fn vi_core_destroy(handle: *mut VoiceInputCoreHandle) {
    if !handle.is_null() {
        drop(Box::from_raw(handle));
    }
}

#[no_mangle]
pub unsafe extern "C" fn vi_core_push_pcm16(
    handle: *mut VoiceInputCoreHandle,
    samples: *const i16,
    count: usize,
) {
    if handle.is_null() || samples.is_null() || count == 0 {
        return;
    }
    let slice = std::slice::from_raw_parts(samples, count);
    (*handle).coordinator.append_audio_frame(slice);
}

#[no_mangle]
pub unsafe extern "C" fn vi_core_dispatch_json(
    handle: *mut VoiceInputCoreHandle,
    command_json_utf8: *const c_char,
) -> *mut c_char {
    if handle.is_null() || command_json_utf8.is_null() {
        return std::ptr::null_mut();
    }
    let raw = CStr::from_ptr(command_json_utf8).to_string_lossy();
    if let Ok(cmd) = serde_json::from_str::<CoreCommand>(&raw) {
        let c = &(*handle).coordinator;
        match cmd {
            CoreCommand::StartDictation { context } => {
                c.start_dictation(context);
            }
            CoreCommand::StopDictation => {
                let _ = c.stop_dictation();
            }
            CoreCommand::CancelDictation => {
                c.cancel_dictation();
            }
            CoreCommand::SetPolishMode { mode, app_bundle_id } => {
                c.set_polish_mode(mode, app_bundle_id.is_some());
            }
            CoreCommand::HandleInterruption { reason } => {
                c.handle_interruption(reason);
            }
            CoreCommand::RetryRecovery { record_id } => {
                let _ = c.retry_recovery(record_id);
            }
            CoreCommand::ReleaseModels => {
                c.release_models();
            }
        }
    }
    vi_core_snapshot_json(handle)
}

#[no_mangle]
pub unsafe extern "C" fn vi_core_snapshot_json(handle: *mut VoiceInputCoreHandle) -> *mut c_char {
    if handle.is_null() {
        return std::ptr::null_mut();
    }
    let snap = (*handle).coordinator.current_snapshot();
    let json = serde_json::to_string(&snap).unwrap_or_else(|_| "{}".to_string());
    CString::new(json)
        .map(CString::into_raw)
        .unwrap_or(std::ptr::null_mut())
}

#[no_mangle]
pub unsafe extern "C" fn vi_core_free_string(ptr: *mut c_char) {
    if !ptr.is_null() {
        drop(CString::from_raw(ptr));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_c_abi_lifecycle_and_snapshot() {
        unsafe {
            let ver = CStr::from_ptr(vi_core_version()).to_str().unwrap();
            assert!(ver.contains("0.2.0"));
            let dir = std::env::temp_dir().join(format!("vi-ffi-{}.sqlite3", uuid::Uuid::new_v4()));
            let db_c = CString::new(dir.to_string_lossy().as_ref()).unwrap();
            let dev_c = CString::new("ffi-test").unwrap();
            let handle = vi_core_create(db_c.as_ptr(), dev_c.as_ptr());
            assert!(!handle.is_null());

            let snap_ptr = vi_core_snapshot_json(handle);
            assert!(!snap_ptr.is_null());
            let snap_str = CStr::from_ptr(snap_ptr).to_str().unwrap().to_string();
            assert!(snap_str.contains("\"phase\":\"idle\""));
            vi_core_free_string(snap_ptr);

            vi_core_destroy(handle);
            let _ = std::fs::remove_file(dir);
        }
    }
}
