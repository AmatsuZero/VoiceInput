use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use voiceinput_core_rs::contract::{DenoiseMode, PolishMode};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum HotkeyTriggerStyle {
    HoldToTalk,
    Toggle,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum ThemePreference {
    System,
    Dark,
    Light,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct WindowsAppConfig {
    pub hotkey_display: String,
    pub hotkey_style: HotkeyTriggerStyle,
    pub selected_mic_device_id: Option<String>,
    pub selected_mic_friendly_name: String,
    pub default_polish_mode: PolishMode,
    pub denoise_mode: DenoiseMode,
    pub clipboard_restore_delay_ms: u64,
    pub idle_model_unload_seconds: u64,
    pub active_model_tier: String,
    pub local_mcp_enabled: bool,
    pub onboarding_completed: bool,
    pub theme: ThemePreference,
}

impl Default for WindowsAppConfig {
    fn default() -> Self {
        Self {
            hotkey_display: "Ctrl+Alt+Space".to_string(),
            hotkey_style: HotkeyTriggerStyle::HoldToTalk,
            selected_mic_device_id: None,
            selected_mic_friendly_name: "系统默认物理麦克风".to_string(),
            default_polish_mode: PolishMode::Written,
            denoise_mode: DenoiseMode::Auto,
            clipboard_restore_delay_ms: 400,
            idle_model_unload_seconds: 300,
            active_model_tier: "win-starter-zero-download".to_string(),
            local_mcp_enabled: false, // Security invariant: strictly OFF by default
            onboarding_completed: false,
            theme: ThemePreference::System,
        }
    }
}

#[allow(dead_code)]
impl WindowsAppConfig {
    pub fn app_data_root() -> PathBuf {
        if let Ok(local_app_data) = std::env::var("LOCALAPPDATA") {
            return PathBuf::from(local_app_data).join("VoiceInput");
        }
        if let Ok(home) = std::env::var("HOME") {
            return PathBuf::from(home).join(".voiceinput-win");
        }
        PathBuf::from(".voiceinput-data")
    }

    pub fn load_or_default(root: &Path) -> Self {
        let cfg_path = root.join("config.json");
        if let Ok(raw) = fs::read_to_string(&cfg_path) {
            if let Ok(parsed) = serde_json::from_str::<Self>(&raw) {
                return parsed;
            }
        }
        Self::default()
    }

    pub fn save(&self, root: &Path) -> std::io::Result<()> {
        fs::create_dir_all(root)?;
        let cfg_path = root.join("config.json");
        let pretty = serde_json::to_string_pretty(self).unwrap_or_else(|_| "{}".to_string());
        fs::write(cfg_path, pretty)
    }
}

/// Detects whether a microphone friendly name indicates a Bluetooth HFP/Hands-Free endpoint
/// whose activation would force Windows to downgrade A2DP stereo music output.
pub fn is_bluetooth_hfp_endpoint_name(friendly_name: &str) -> bool {
    let lower = friendly_name.to_lowercase();
    let needles = [
        "hands-free",
        "ag audio",
        "bluetooth",
        "airpods",
        "headset",
        "freebuds",
        "buds",
        "wh-1000",
        "wf-1000",
        "bose qc",
    ];
    needles.iter().any(|n| lower.contains(n))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_default_config_security_invariants() {
        let cfg = WindowsAppConfig::default();
        assert!(
            !cfg.local_mcp_enabled,
            "Local MCP Server MUST be disabled by default"
        );
        assert_eq!(cfg.hotkey_display, "Ctrl+Alt+Space");
        assert_eq!(cfg.clipboard_restore_delay_ms, 400);
        assert!(is_bluetooth_hfp_endpoint_name(
            "AirPods Pro Hands-Free AG Audio"
        ));
        assert!(!is_bluetooth_hfp_endpoint_name(
            "Realtek Built-in Microphone Array"
        ));
    }

    #[test]
    fn partial_config_requires_explicit_mcp_opt_in() {
        let enabled: WindowsAppConfig =
            serde_json::from_str(r#"{"localMcpEnabled":true}"#).unwrap();
        assert!(enabled.local_mcp_enabled);
        assert_eq!(enabled.idle_model_unload_seconds, 300);

        let omitted: WindowsAppConfig = serde_json::from_str(r#"{"theme":"dark"}"#).unwrap();
        assert_eq!(omitted.theme, ThemePreference::Dark);
        assert!(!omitted.local_mcp_enabled);
    }
}
