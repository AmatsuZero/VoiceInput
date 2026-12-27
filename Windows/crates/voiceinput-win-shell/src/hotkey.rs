#![cfg(windows)]

use windows::Win32::Foundation::HWND;
use windows::Win32::UI::Input::KeyboardAndMouse::{
    RegisterHotKey, UnregisterHotKey, HOT_KEY_MODIFIERS, MOD_ALT, MOD_CONTROL, MOD_NOREPEAT,
    MOD_SHIFT, VK_D, VK_ESCAPE, VK_SPACE,
};

pub const HOTKEY_ID_DICTATE: i32 = 0x5649; // 'VI'
pub const HOTKEY_ID_CANCEL_ESC: i32 = 0x564A;

#[derive(Debug, Clone, Copy)]
pub struct HotkeySpec {
    pub label: &'static str,
    pub modifiers: HOT_KEY_MODIFIERS,
    pub vk: u32,
}

/// Default Windows hotkey fallback chain (explicitly avoids Win32 native `Alt+Space` system menu).
pub fn fallback_chain() -> [HotkeySpec; 3] {
    [
        HotkeySpec {
            label: "Ctrl+Alt+Space",
            modifiers: MOD_CONTROL | MOD_ALT | MOD_NOREPEAT,
            vk: VK_SPACE.0 as u32,
        },
        HotkeySpec {
            label: "Alt+Shift+Space",
            modifiers: MOD_ALT | MOD_SHIFT | MOD_NOREPEAT,
            vk: VK_SPACE.0 as u32,
        },
        HotkeySpec {
            label: "Ctrl+Shift+D",
            modifiers: MOD_CONTROL | MOD_SHIFT | MOD_NOREPEAT,
            vk: VK_D.0 as u32,
        },
    ]
}

/// Registers the primary global dictation hotkey, automatically stepping through the fallback chain
/// if another desktop app (e.g. PowerToys / IM) already owns the default chord.
pub fn register_dictation_hotkey_with_fallback(hwnd: HWND) -> Option<HotkeySpec> {
    for spec in fallback_chain() {
        unsafe {
            if RegisterHotKey(hwnd, HOTKEY_ID_DICTATE, spec.modifiers, spec.vk).is_ok() {
                return Some(spec);
            }
        }
    }
    None
}

pub fn register_escape_cancel(hwnd: HWND) {
    unsafe {
        let _ = RegisterHotKey(hwnd, HOTKEY_ID_CANCEL_ESC, MOD_NOREPEAT, VK_ESCAPE.0 as u32);
    }
}

pub fn unregister_escape_cancel(hwnd: HWND) {
    unsafe {
        let _ = UnregisterHotKey(hwnd, HOTKEY_ID_CANCEL_ESC);
    }
}

pub fn unregister_all(hwnd: HWND) {
    unsafe {
        let _ = UnregisterHotKey(hwnd, HOTKEY_ID_DICTATE);
        let _ = UnregisterHotKey(hwnd, HOTKEY_ID_CANCEL_ESC);
    }
}
