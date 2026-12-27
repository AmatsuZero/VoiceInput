#![cfg(windows)]

use std::mem::size_of;
use std::ptr;
use std::thread;
use std::time::{Duration, Instant};
use windows::core::PWSTR;
use windows::Win32::Foundation::{CloseHandle, GlobalFree, HANDLE, HGLOBAL, HWND};
use windows::Win32::Security::{GetTokenInformation, TokenElevation, TOKEN_ELEVATION, TOKEN_QUERY};
use windows::Win32::System::DataExchange::{
    CloseClipboard, EmptyClipboard, EnumClipboardFormats, GetClipboardData,
    GetClipboardSequenceNumber, OpenClipboard, SetClipboardData,
};
use windows::Win32::System::Memory::{GlobalAlloc, GlobalLock, GlobalSize, GlobalUnlock, GMEM_MOVEABLE};
use windows::Win32::System::Threading::{
    OpenProcess, OpenProcessToken, QueryFullProcessImageNameW, PROCESS_NAME_WIN32,
    PROCESS_QUERY_LIMITED_INFORMATION,
};
use windows::Win32::UI::Input::KeyboardAndMouse::{
    GetLastInputInfo, SendInput, INPUT, INPUT_0, INPUT_KEYBOARD, KEYBDINPUT, KEYEVENTF_KEYUP,
    LASTINPUTINFO, VIRTUAL_KEY, VK_CONTROL, VK_SHIFT, VK_V, VK_Z,
};
use windows::Win32::UI::WindowsAndMessaging::{
    GetForegroundWindow, GetGUIThreadInfo, GetWindowThreadProcessId, GUITHREADINFO,
};

const CF_UNICODETEXT: u32 = 13;
const MAX_CLIPBOARD_SNAPSHOT_BYTES: usize = 32 * 1024 * 1024; // 32 MB cap

#[derive(Debug, Clone)]
pub struct ForegroundTarget {
    pub hwnd: isize,
    pub focus_hwnd: isize,
    pub pid: u32,
    pub exe_name: String,
    pub is_elevated_uipi: bool,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum InjectionOutcome {
    Inserted { inserted_at: Instant },
    FallbackCopied { reason: String },
}

pub fn capture_foreground_target() -> ForegroundTarget {
    unsafe {
        let hwnd = GetForegroundWindow();
        let mut pid: u32 = 0;
        let tid = GetWindowThreadProcessId(hwnd, Some(&mut pid));

        let mut gui_info = GUITHREADINFO {
            cbSize: size_of::<GUITHREADINFO>() as u32,
            ..Default::default()
        };
        let focus_hwnd = if tid != 0 && GetGUIThreadInfo(tid, &mut gui_info).is_ok() {
            gui_info.hwndFocus.0 as isize
        } else {
            0
        };

        let (exe_name, is_elevated_uipi) = inspect_process(pid);

        ForegroundTarget {
            hwnd: hwnd.0 as isize,
            focus_hwnd,
            pid,
            exe_name,
            is_elevated_uipi,
        }
    }
}

unsafe fn inspect_process(pid: u32) -> (String, bool) {
    if pid == 0 {
        return ("unknown".to_string(), false);
    }
    let Ok(proc_handle) = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, pid) else {
        // Access denied on PROCESS_QUERY_LIMITED_INFORMATION strongly indicates High/System IL (UIPI)
        return ("elevated.exe".to_string(), true);
    };

    let mut name_buf = vec![0u16; 512];
    let mut len = name_buf.len() as u32;
    let exe_name = if QueryFullProcessImageNameW(
        proc_handle,
        PROCESS_NAME_WIN32,
        PWSTR(name_buf.as_mut_ptr()),
        &mut len,
    )
    .is_ok()
    {
        let full = String::from_utf16_lossy(&name_buf[..len as usize]);
        std::path::Path::new(&full)
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("unknown")
            .to_lowercase()
    } else {
        "unknown".to_string()
    };

    let mut elevated = false;
    let mut token: HANDLE = HANDLE::default();
    if OpenProcessToken(proc_handle, TOKEN_QUERY, &mut token).is_ok() {
        let mut te = TOKEN_ELEVATION::default();
        let mut ret_len = 0u32;
        if GetTokenInformation(
            token,
            TokenElevation,
            Some(&mut te as *mut _ as *mut _),
            size_of::<TOKEN_ELEVATION>() as u32,
            &mut ret_len,
        )
        .is_ok()
        {
            elevated = te.TokenIsElevated != 0;
        }
        let _ = CloseHandle(token);
    } else {
        // Cannot query token -> treat conservatively as elevated UIPI target
        elevated = true;
    }

    let _ = CloseHandle(proc_handle);
    (exe_name, elevated)
}

fn target_still_focused(expected: &ForegroundTarget) -> bool {
    let current = capture_foreground_target();
    if current.hwnd == 0 || current.hwnd != expected.hwnd || current.pid != expected.pid {
        return false;
    }
    if expected.focus_hwnd != 0 && current.focus_hwnd != 0 && current.focus_hwnd != expected.focus_hwnd {
        return false;
    }
    true
}

struct ClipboardSnapshot {
    entries: Vec<(u32, Vec<u8>)>,
}

unsafe fn snapshot_clipboard() -> Option<ClipboardSnapshot> {
    if OpenClipboard(HWND::default()).is_err() {
        return None;
    }
    let mut entries = Vec::new();
    let mut total_bytes = 0usize;
    let mut fmt = EnumClipboardFormats(0);
    while fmt != 0 {
        if let Ok(h) = GetClipboardData(fmt) {
            let hg = HGLOBAL(h.0);
            let sz = GlobalSize(hg);
            if sz > 0 && total_bytes.saturating_add(sz) <= MAX_CLIPBOARD_SNAPSHOT_BYTES {
                let ptr = GlobalLock(hg);
                if !ptr.is_null() {
                    let bytes = std::slice::from_raw_parts(ptr as *const u8, sz).to_vec();
                    let _ = GlobalUnlock(hg);
                    total_bytes += sz;
                    entries.push((fmt, bytes));
                }
            }
        }
        fmt = EnumClipboardFormats(fmt);
    }
    let _ = CloseClipboard();
    Some(ClipboardSnapshot { entries })
}

unsafe fn write_unicode_clipboard(text: &str) -> bool {
    if OpenClipboard(HWND::default()).is_err() {
        return false;
    }
    let _ = EmptyClipboard();
    let utf16: Vec<u16> = text.encode_utf16().chain(std::iter::once(0)).collect();
    let bytes = utf16.len() * 2;
    let Ok(hmem) = GlobalAlloc(GMEM_MOVEABLE, bytes) else {
        let _ = CloseClipboard();
        return false;
    };
    let ptr = GlobalLock(hmem);
    if ptr.is_null() {
        let _ = GlobalFree(hmem);
        let _ = CloseClipboard();
        return false;
    }
    ptr::copy_nonoverlapping(utf16.as_ptr() as *const u8, ptr as *mut u8, bytes);
    let _ = GlobalUnlock(hmem);
    let ok = SetClipboardData(CF_UNICODETEXT, HANDLE(hmem.0)).is_ok();
    if !ok {
        let _ = GlobalFree(hmem);
    }
    let _ = CloseClipboard();
    ok
}

unsafe fn restore_clipboard(snap: ClipboardSnapshot) {
    if snap.entries.is_empty() {
        return;
    }
    if OpenClipboard(HWND::default()).is_err() {
        return;
    }
    let _ = EmptyClipboard();
    for (fmt, bytes) in snap.entries {
        if let Ok(hmem) = GlobalAlloc(GMEM_MOVEABLE, bytes.len()) {
            let ptr = GlobalLock(hmem);
            if !ptr.is_null() {
                ptr::copy_nonoverlapping(bytes.as_ptr(), ptr as *mut u8, bytes.len());
                let _ = GlobalUnlock(hmem);
                if SetClipboardData(fmt, HANDLE(hmem.0)).is_err() {
                    let _ = GlobalFree(hmem);
                }
            } else {
                let _ = GlobalFree(hmem);
            }
        }
    }
    let _ = CloseClipboard();
}

unsafe fn send_key_chord(ctrl: bool, shift: bool, key: VIRTUAL_KEY) -> bool {
    let mut inputs: Vec<INPUT> = Vec::with_capacity(6);
    let make_key = |vk: VIRTUAL_KEY, key_up: bool| INPUT {
        r#type: INPUT_KEYBOARD,
        Anonymous: INPUT_0 {
            ki: KEYBDINPUT {
                wVk: vk,
                wScan: 0,
                dwFlags: if key_up { KEYEVENTF_KEYUP } else { Default::default() },
                time: 0,
                dwExtraInfo: 0,
            },
        },
    };

    if ctrl {
        inputs.push(make_key(VK_CONTROL, false));
    }
    if shift {
        inputs.push(make_key(VK_SHIFT, false));
    }
    inputs.push(make_key(key, false));
    inputs.push(make_key(key, true));
    if shift {
        inputs.push(make_key(VK_SHIFT, true));
    }
    if ctrl {
        inputs.push(make_key(VK_CONTROL, true));
    }

    let sent = SendInput(&inputs, size_of::<INPUT>() as i32);
    sent as usize == inputs.len()
}

/// Inserts text into the original foreground window safely with strict UIPI / focus-drift protection
/// and lossless clipboard snapshot + sequence-number-guarded restore.
pub fn inject_text_safely(
    target: &ForegroundTarget,
    text: &str,
    restore_delay_ms: u64,
) -> InjectionOutcome {
    if target.is_elevated_uipi {
        unsafe {
            let _ = write_unicode_clipboard(text);
        }
        return InjectionOutcome::FallbackCopied {
            reason: "目标窗口为管理员权限（UIPI），已安全复制到剪贴板，请按 Ctrl+V 粘贴".to_string(),
        };
    }

    if !target_still_focused(target) {
        unsafe {
            let _ = write_unicode_clipboard(text);
        }
        return InjectionOutcome::FallbackCopied {
            reason: "检测到已切换窗口或焦点变化，已复制到剪贴板，请按 Ctrl+V 粘贴".to_string(),
        };
    }

    unsafe {
        let saved = snapshot_clipboard();
        if !write_unicode_clipboard(text) {
            return InjectionOutcome::FallbackCopied {
                reason: "剪贴板暂时被其他应用占用".to_string(),
            };
        }
        let seq_after_ours = GetClipboardSequenceNumber();

        let use_ctrl_shift_v = target.exe_name == "windowsterminal.exe";
        let sent_ok = send_key_chord(true, use_ctrl_shift_v, VK_V);
        if !sent_ok {
            return InjectionOutcome::FallbackCopied {
                reason: "自动发送粘贴快捷键受限，已保留在剪贴板，请按 Ctrl+V 粘贴".to_string(),
            };
        }

        let delay = restore_delay_ms.clamp(250, 1200);
        if let Some(snap) = saved {
            thread::spawn(move || {
                thread::sleep(Duration::from_millis(delay));
                // Only restore if user hasn't copied something newer in the meantime
                if GetClipboardSequenceNumber() == seq_after_ours {
                    restore_clipboard(snap);
                }
            });
        }
    }

    InjectionOutcome::Inserted {
        inserted_at: Instant::now(),
    }
}

/// Guarded 4-second undo: only sends `Ctrl+Z` if still within 4s, target HWND/PID/focus unchanged,
/// and no user keyboard/mouse activity occurred since insertion.
#[allow(dead_code)]
pub fn guarded_undo(target: &ForegroundTarget, inserted_at: Instant, tick_at_insert: u32) -> bool {
    if inserted_at.elapsed() > Duration::from_secs(4) {
        return false;
    }
    if !target_still_focused(target) || target.is_elevated_uipi {
        return false;
    }
    unsafe {
        let mut lii = LASTINPUTINFO {
            cbSize: size_of::<LASTINPUTINFO>() as u32,
            dwTime: 0,
        };
        if GetLastInputInfo(&mut lii).as_bool() && lii.dwTime > tick_at_insert.saturating_add(150) {
            return false;
        }
        send_key_chord(true, false, VK_Z)
    }
}
