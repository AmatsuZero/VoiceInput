#![cfg(windows)]

use crate::audio_wasapi::{
    WasapiCaptureSession, choose_safe_default_mic, enumerate_capture_devices,
};
use crate::config::WindowsAppConfig;
use crate::hotkey::{
    HOTKEY_ID_CANCEL_ESC, HOTKEY_ID_DICTATE, register_dictation_hotkey_with_fallback,
    register_escape_cancel, unregister_all, unregister_escape_cancel,
};
use crate::memory_monitor::{
    WindowsMemoryMonitor, current_working_set_mb, total_physical_memory_bytes,
};
use crate::text_injector::{
    ForegroundTarget, InjectionOutcome, capture_foreground_target, inject_text_safely,
};
use crate::ui_d2d::{CapsuleVisualState, D2DRenderer, dark_palette};
use chrono::Utc;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, OnceLock};
use uuid::Uuid;
use voiceinput_core_rs::CORE_VERSION;
use voiceinput_core_rs::contract::{
    AsrEngine, CorePhase, CoreResult, DictationContext, DictationRecord, DictationResult,
    DictionaryEntry, InterruptionReason, NoopSyncAdapter, PolishMode, SyncState,
};
use voiceinput_core_rs::coordinator::SessionCoordinator;
use voiceinput_core_rs::diagnostics::DiagnosticsLogger;
use voiceinput_core_rs::memory::MemoryBudgetGuard;
use voiceinput_core_rs::pipeline::PostProcessingPipeline;
use voiceinput_core_rs::storage::SqliteHistoryStore;
use voiceinput_mcp::DEFAULT_WINDOWS_PIPE_NAME;
use voiceinput_mcp::router::{McpBackendDelegate, McpProtocolRouter, McpStatusSnapshot};
use voiceinput_mcp::transport::{LocalMcpServerHandle, start_local_mcp_server};
use voiceinput_onnx::{
    ModelRegistry, OnnxAsrEngine, WindowsManifestSection, WindowsOfflineSpeechEngine,
};
use windows::Win32::Foundation::{HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows::Win32::Graphics::Direct2D::Common::D2D_SIZE_U;
use windows::Win32::Graphics::Direct2D::{
    D2D1_HWND_RENDER_TARGET_PROPERTIES, D2D1_RENDER_TARGET_PROPERTIES,
};
use windows::Win32::Graphics::Dwm::{DWMWINDOWATTRIBUTE, DwmSetWindowAttribute};
use windows::Win32::Graphics::Gdi::{BeginPaint, EndPaint, InvalidateRect, PAINTSTRUCT};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::HiDpi::{
    DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, SetProcessDpiAwarenessContext,
};
use windows::Win32::UI::Shell::{
    NIF_ICON, NIF_MESSAGE, NIF_TIP, NIM_ADD, NIM_DELETE, NOTIFYICONDATAW, Shell_NotifyIconW,
};
use windows::Win32::UI::WindowsAndMessaging::{
    CS_HREDRAW, CS_VREDRAW, CreateWindowExW, DefWindowProcW, DestroyWindow, DispatchMessageW,
    GetMessageW, GetSystemMetrics, IDC_ARROW, IDI_APPLICATION, LWA_ALPHA, LoadCursorW, LoadIconW,
    MSG, PostQuitMessage, RegisterClassW, SM_CXSCREEN, SW_HIDE, SW_SHOWNOACTIVATE,
    SetLayeredWindowAttributes, ShowWindow, TranslateMessage, WM_APP, WM_DESTROY, WM_HOTKEY,
    WM_PAINT, WM_POWERBROADCAST, WNDCLASSW, WS_EX_LAYERED, WS_EX_NOACTIVATE, WS_EX_TOOLWINDOW,
    WS_EX_TOPMOST, WS_POPUP,
};
use windows::core::w;

const WM_TRAY_CALLBACK: u32 = WM_APP + 1;

struct AppRuntime {
    root_dir: PathBuf,
    config: Mutex<WindowsAppConfig>,
    coordinator: Arc<SessionCoordinator>,
    #[allow(dead_code)]
    model_registry: Arc<ModelRegistry>,
    #[allow(dead_code)]
    memory_monitor: WindowsMemoryMonitor,
    active_capture: Mutex<Option<WasapiCaptureSession>>,
    active_target: Mutex<Option<ForegroundTarget>>,
    capsule_hwnd: Mutex<isize>,
    mcp_server: Mutex<Option<LocalMcpServerHandle>>,
}

static APP_RUNTIME: OnceLock<Arc<AppRuntime>> = OnceLock::new();

struct WinMcpDelegate {
    runtime: Arc<AppRuntime>,
}

impl McpBackendDelegate for WinMcpDelegate {
    fn capture_dictation(
        &self,
        polish_mode: Option<PolishMode>,
        _timeout_seconds: f64,
        prompt_hint: Option<String>,
    ) -> CoreResult<DictationResult> {
        let cfg = self.runtime.config.lock().unwrap().clone();
        let ctx = DictationContext {
            target_app_bundle_id: "mcp.local_agent".to_string(),
            polish_mode: polish_mode.unwrap_or(cfg.default_polish_mode),
            denoise_mode: cfg.denoise_mode,
            prompt_hint,
            triggered_by_mcp: true, // Strictly forces visible MCP floating capsule
            ..DictationContext::default()
        };
        // Force visible MCP floating capsule immediately (anti-silent-recording invariant)
        let hwnd = HWND(*self.runtime.capsule_hwnd.lock().unwrap() as *mut _);
        if !hwnd.0.is_null() {
            unsafe {
                let _ = ShowWindow(hwnd, SW_SHOWNOACTIVATE);
                let _ = InvalidateRect(hwnd, None, false);
            }
        }
        self.runtime.coordinator.start_dictation(ctx);
        Err(voiceinput_core_rs::contract::CoreError::AudioError(
            "MCP dictation started with mandatory visible MCP capsule; speak and press hotkey to finish".into(),
        ))
    }

    fn transcribe_audio_file(
        &self,
        path: &str,
        polish_mode: Option<PolishMode>,
    ) -> CoreResult<DictationResult> {
        self.runtime
            .coordinator
            .transcribe_audio_file(Path::new(path), polish_mode)
    }

    fn polish_text(&self, text: &str, mode: PolishMode) -> CoreResult<(String, String)> {
        let dict = self
            .runtime
            .coordinator
            .history_store()
            .fetch_dictionary_entries();
        let pp = PostProcessingPipeline::default();
        Ok(pp.process(
            text,
            mode,
            &dict,
            false,
            Some(self.runtime.coordinator.logger()),
            None,
        ))
    }

    fn get_recent_history(
        &self,
        limit: usize,
        app_bundle_id: Option<&str>,
        query: Option<&str>,
    ) -> Vec<DictationRecord> {
        self.runtime
            .coordinator
            .history_store()
            .fetch_recent(limit, app_bundle_id, query)
    }

    fn get_dictionary(&self) -> Vec<DictionaryEntry> {
        self.runtime
            .coordinator
            .history_store()
            .fetch_dictionary_entries()
    }

    fn upsert_dictionary_term(&self, term: &str, aliases: Vec<String>) -> bool {
        let now = Utc::now();
        self.runtime
            .coordinator
            .history_store()
            .upsert_dictionary_entry(&DictionaryEntry {
                id: Uuid::new_v4(),
                term: term.to_string(),
                aliases,
                created_at: now,
                updated_at: now,
                deleted_at: None,
                device_id: self.runtime.coordinator.history_store().device_id.clone(),
                sync_state: SyncState::LocalOnly,
            })
    }

    fn delete_dictionary_term(&self, term: &str) {
        self.runtime
            .coordinator
            .history_store()
            .delete_dictionary_term(term);
    }

    fn get_status(&self) -> McpStatusSnapshot {
        let snap = self.runtime.coordinator.current_snapshot();
        let (asr, polisher) = self.runtime.coordinator.active_engine_ids();
        let cfg = self.runtime.config.lock().unwrap().clone();
        let mg = self.runtime.coordinator.memory_guard();
        McpStatusSnapshot {
            app_version: CORE_VERSION.to_string(),
            phase: snap.phase.as_str().to_string(),
            active_asr_engine: asr,
            active_polisher: polisher,
            active_microphone: cfg.selected_mic_friendly_name,
            polish_mode: snap.polish_mode.as_str().to_string(),
            memory_footprint_mb: mg.current_process_footprint_mb(),
            memory_tier: mg.recommended_tier.as_str().to_string(),
            memory_pressure: mg.pressure_level().as_str().to_string(),
            pending_recovery_count: self
                .runtime
                .coordinator
                .history_store()
                .fetch_pending_recoveries()
                .len(),
            privacy_guarantee: McpStatusSnapshot::default_privacy_guarantee(),
        }
    }

    fn export_diagnostics(&self, output_dir: Option<&str>) -> CoreResult<String> {
        let dir = output_dir
            .map(PathBuf::from)
            .unwrap_or_else(|| self.runtime.root_dir.join("Diagnostics"));
        let path = self
            .runtime
            .coordinator
            .logger()
            .export_diagnostics_zip(&dir, &self.latest_diagnostics_summary_json())?;
        Ok(path.to_string_lossy().to_string())
    }

    fn latest_diagnostics_summary_json(&self) -> String {
        serde_json::to_string(&self.get_status()).unwrap_or_else(|_| "{}".to_string())
    }
}

/// Applies Windows 10 21H2+ / Windows 11 dark titlebar (attr 20) with Win10 1809 fallback (attr 19).
unsafe fn apply_immersive_dark_mode(hwnd: HWND, dark: bool) {
    let val: i32 = if dark { 1 } else { 0 };
    let res = DwmSetWindowAttribute(
        hwnd,
        DWMWINDOWATTRIBUTE(20),
        &val as *const _ as *const _,
        std::mem::size_of::<i32>() as u32,
    );
    if res.is_err() {
        let _ = DwmSetWindowAttribute(
            hwnd,
            DWMWINDOWATTRIBUTE(19),
            &val as *const _ as *const _,
            std::mem::size_of::<i32>() as u32,
        );
    }
}

unsafe extern "system" fn capsule_wnd_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    match msg {
        WM_HOTKEY => {
            if let Some(rt) = APP_RUNTIME.get() {
                let id = wparam.0 as i32;
                if id == HOTKEY_ID_DICTATE {
                    let phase = rt.coordinator.current_snapshot().phase;
                    if phase == CorePhase::Listening {
                        unregister_escape_cancel(hwnd);
                        if let Some(mut cap) = rt.active_capture.lock().unwrap().take() {
                            cap.stop();
                        }
                        if let Some(result) = rt.coordinator.stop_dictation() {
                            let delay = rt.config.lock().unwrap().clipboard_restore_delay_ms;
                            if let Some(target) = rt.active_target.lock().unwrap().clone() {
                                if let InjectionOutcome::FallbackCopied { .. } =
                                    inject_text_safely(&target, &result.final_text, delay)
                                {
                                    rt.coordinator.mark_fallback_copied();
                                }
                            }
                        }
                    } else {
                        let target = capture_foreground_target();
                        let cfg = rt.config.lock().unwrap().clone();
                        let ctx = DictationContext {
                            target_app_bundle_id: target.exe_name.clone(),
                            target_app_pid: target.pid as i32,
                            polish_mode: cfg.default_polish_mode,
                            denoise_mode: cfg.denoise_mode,
                            ..DictationContext::default()
                        };
                        *rt.active_target.lock().unwrap() = Some(target);
                        if rt.coordinator.start_dictation(ctx) {
                            register_escape_cancel(hwnd);
                            let _ = ShowWindow(hwnd, SW_SHOWNOACTIVATE);
                            let _ = InvalidateRect(hwnd, None, false);
                            if let Ok(cap) = WasapiCaptureSession::start(
                                cfg.selected_mic_device_id,
                                rt.coordinator.clone(),
                            ) {
                                *rt.active_capture.lock().unwrap() = Some(cap);
                            }
                        }
                    }
                    let _ = InvalidateRect(hwnd, None, false);
                } else if id == HOTKEY_ID_CANCEL_ESC {
                    unregister_escape_cancel(hwnd);
                    if let Some(mut cap) = rt.active_capture.lock().unwrap().take() {
                        cap.stop();
                    }
                    rt.coordinator.cancel_dictation();
                    let _ = ShowWindow(hwnd, SW_HIDE);
                }
            }
            LRESULT(0)
        }
        WM_POWERBROADCAST => {
            if let Some(rt) = APP_RUNTIME.get() {
                if let Some(mut cap) = rt.active_capture.lock().unwrap().take() {
                    cap.stop();
                }
                rt.coordinator
                    .handle_interruption(InterruptionReason::SystemSleep);
            }
            LRESULT(1)
        }
        WM_PAINT => {
            let mut ps = PAINTSTRUCT::default();
            let _hdc = BeginPaint(hwnd, &mut ps);
            if let Ok(renderer) = D2DRenderer::new() {
                let mut rc = RECT::default();
                let _ = windows::Win32::UI::WindowsAndMessaging::GetClientRect(hwnd, &mut rc);
                let w = (rc.right - rc.left).max(1) as u32;
                let h = (rc.bottom - rc.top).max(1) as u32;
                let hwnd_props = D2D1_HWND_RENDER_TARGET_PROPERTIES {
                    hwnd,
                    pixelSize: D2D_SIZE_U {
                        width: w,
                        height: h,
                    },
                    ..Default::default()
                };
                if let Ok(rt) = renderer
                    .d2d_factory()
                    .CreateHwndRenderTarget(&D2D1_RENDER_TARGET_PROPERTIES::default(), &hwnd_props)
                {
                    let pal = dark_palette();
                    let state = APP_RUNTIME
                        .get()
                        .map(|r| {
                            let snap = r.coordinator.current_snapshot();
                            match snap.phase {
                                CorePhase::Listening if snap.triggered_by_mcp => {
                                    CapsuleVisualState::McpForcedListening
                                }
                                CorePhase::Listening => CapsuleVisualState::Listening,
                                CorePhase::Polishing => CapsuleVisualState::Polishing,
                                CorePhase::FallbackCopied => {
                                    CapsuleVisualState::FallbackCopiedAmber
                                }
                                CorePhase::InterruptedSaved => {
                                    CapsuleVisualState::InterruptedRecovery
                                }
                                _ => CapsuleVisualState::InsertedWithUndo,
                            }
                        })
                        .unwrap_or(CapsuleVisualState::Listening);

                    rt.BeginDraw();
                    rt.Clear(Some(&pal.canvas));
                    let _ = renderer.draw_floating_capsule(
                        &rt,
                        4.0,
                        4.0,
                        w as f32 - 8.0,
                        h as f32 - 8.0,
                        state,
                        &pal,
                    );
                    let _ = rt.EndDraw(None, None);
                }
            }
            let _ = EndPaint(hwnd, &ps);
            LRESULT(0)
        }
        WM_DESTROY => {
            unregister_all(hwnd);
            PostQuitMessage(0);
            LRESULT(0)
        }
        _ => DefWindowProcW(hwnd, msg, wparam, lparam),
    }
}

pub fn run_native_windows_app() -> Result<(), String> {
    unsafe {
        let _ = SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    }

    let root = WindowsAppConfig::app_data_root();
    let mut cfg = WindowsAppConfig::load_or_default(&root);

    // Safe default mic selection protecting Bluetooth A2DP stereo output
    if cfg.selected_mic_device_id.is_none() {
        let mics = enumerate_capture_devices();
        if let Some(safe) = choose_safe_default_mic(&mics) {
            cfg.selected_mic_device_id = Some(safe.device_id);
            cfg.selected_mic_friendly_name = safe.friendly_name;
        }
    }

    let logger = Arc::new(DiagnosticsLogger::new(
        Some(root.join("Logs")),
        5 * 1024 * 1024,
        7,
        500,
    ));
    let store = Arc::new(SqliteHistoryStore::open(
        root.join("voiceinput.sqlite3"),
        None,
        std::env::var("COMPUTERNAME").unwrap_or_else(|_| "win-local".to_string()),
    ));
    let guard = Arc::new(MemoryBudgetGuard::new(
        total_physical_memory_bytes(),
        cfg.idle_model_unload_seconds as f64,
        Some(logger.clone()),
        Some(Arc::new(current_working_set_mb)),
    ));

    let manifest = WindowsManifestSection::load_embedded();
    let model_registry = Arc::new(ModelRegistry::new(root.clone(), manifest));
    let file_asr = Arc::new(OnnxAsrEngine::from_registry(&model_registry));
    let file_asr_to_unload = file_asr.clone();
    guard.register_unload_handler(Arc::new(move || file_asr_to_unload.unload_if_possible()));
    let coordinator = Arc::new(
        SessionCoordinator::with_defaults(
            Arc::new(WindowsOfflineSpeechEngine::new()),
            PostProcessingPipeline::default(),
            store,
            guard.clone(),
            Arc::new(NoopSyncAdapter),
            logger,
            Some(root.join("Spill")),
        )
        .with_file_asr_engine(file_asr),
    );
    let memory_monitor = WindowsMemoryMonitor::start(guard);

    let mcp_enabled = cfg.local_mcp_enabled;
    let runtime = Arc::new(AppRuntime {
        root_dir: root,
        config: Mutex::new(cfg),
        coordinator,
        model_registry,
        memory_monitor,
        active_capture: Mutex::new(None),
        active_target: Mutex::new(None),
        capsule_hwnd: Mutex::new(0),
        mcp_server: Mutex::new(None),
    });
    let _ = APP_RUNTIME.set(runtime.clone());

    if mcp_enabled {
        let delegate = Arc::new(WinMcpDelegate {
            runtime: runtime.clone(),
        });
        let router = Arc::new(McpProtocolRouter::new(delegate));
        if let Ok(handle) = start_local_mcp_server(DEFAULT_WINDOWS_PIPE_NAME.to_string(), router) {
            *runtime.mcp_server.lock().unwrap() = Some(handle);
        }
    }

    unsafe {
        let hinstance = GetModuleHandleW(None).map_err(|e| format!("{:?}", e))?;
        let class_name = w!("VoiceInputFloatingCapsuleClass");
        let wc = WNDCLASSW {
            style: CS_HREDRAW | CS_VREDRAW,
            lpfnWndProc: Some(capsule_wnd_proc),
            hInstance: hinstance.into(),
            hCursor: LoadCursorW(None, IDC_ARROW).unwrap_or_default(),
            hIcon: LoadIconW(None, IDI_APPLICATION).unwrap_or_default(),
            lpszClassName: class_name,
            ..Default::default()
        };
        RegisterClassW(&wc);

        let screen_w = GetSystemMetrics(SM_CXSCREEN);
        let cap_w = 420;
        let cap_h = 56;
        let hwnd = CreateWindowExW(
            WS_EX_LAYERED | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE,
            class_name,
            w!("VoiceInput"),
            WS_POPUP,
            (screen_w - cap_w) / 2,
            24,
            cap_w,
            cap_h,
            None,
            None,
            hinstance,
            None,
        )
        .map_err(|e| format!("CreateWindowExW failed: {:?}", e))?;

        let _ = SetLayeredWindowAttributes(
            hwnd,
            windows::Win32::Foundation::COLORREF(0),
            245,
            LWA_ALPHA,
        );
        apply_immersive_dark_mode(hwnd, true);
        *runtime.capsule_hwnd.lock().unwrap() = hwnd.0 as isize;

        if let Some(bound) = register_dictation_hotkey_with_fallback(hwnd) {
            runtime.config.lock().unwrap().hotkey_display = bound.label.to_string();
        }

        // Register Windows System Tray Icon
        let mut nid = NOTIFYICONDATAW {
            cbSize: std::mem::size_of::<NOTIFYICONDATAW>() as u32,
            hWnd: hwnd,
            uID: 1,
            uFlags: NIF_ICON | NIF_MESSAGE | NIF_TIP,
            uCallbackMessage: WM_TRAY_CALLBACK,
            hIcon: LoadIconW(None, IDI_APPLICATION).unwrap_or_default(),
            ..Default::default()
        };
        let tip: Vec<u16> = "VoiceInput — 100% 本地离线语音输入"
            .encode_utf16()
            .collect();
        for (dst, src) in nid.szTip.iter_mut().zip(tip.iter()) {
            *dst = *src;
        }
        let _ = Shell_NotifyIconW(NIM_ADD, &nid);

        let mut msg = MSG::default();
        while GetMessageW(&mut msg, None, 0, 0).into() {
            let _ = TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }

        let _ = Shell_NotifyIconW(NIM_DELETE, &nid);
        let _ = DestroyWindow(hwnd);
    }

    Ok(())
}
