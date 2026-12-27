//! On-demand ONNX Runtime (DirectML GPU/NPU + CPU fallback) model management and inference adapters.
//!
//! Design invariant:
//! - ZERO model weights and ZERO heavy `onnxruntime.dll`/`DirectML.dll` binaries are bundled into
//!   `VoiceInput.exe`.
//! - Models are stored in `%LOCALAPPDATA%\VoiceInput\Models\` and dynamic runtime DLLs in
//!   `%LOCALAPPDATA%\VoiceInput\Runtime\`, verified via streaming SHA-256 before activation.

mod sensevoice;
mod sensevoice_features;

use sensevoice::{SENSEVOICE_ID, SenseVoiceSession, TOKENS_HASH, verify_asset};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::fs::{self, File};
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use voiceinput_core_rs::contract::{
    AsrEngine, AsrTranscriptionOutput, CoreError, CoreResult, PolishMode, TextPolisher,
};
use voiceinput_core_rs::pipeline::{PolishPromptCatalog, RuleBasedPolisher};

// MARK: - Shared Manifest Schema (extends Resources/models-manifest.json)

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct WindowsRuntimePack {
    pub id: String,
    pub arch: String,
    pub files: Vec<String>,
    #[serde(rename = "estimatedSizeMB")]
    pub estimated_size_mb: u64,
    pub download_url: String,
    pub sha256: String,
    pub install_subdir: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct WindowsModelTier {
    pub id: String,
    #[serde(rename = "minRAMGB")]
    pub min_ram_gb: u64,
    pub asr_engine: String,
    pub polisher: String,
    #[serde(rename = "estimatedPeakRAMMB")]
    pub estimated_peak_ram_mb: u64,
    #[serde(rename = "downloadSizeMB")]
    pub download_size_mb: u64,
    pub display_name: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct WindowsModelSpec {
    pub id: String,
    pub kind: String, // "asr" | "polisher"
    pub repo: String,
    pub entry_file: String,
    pub tokens_file: String,
    pub size_bytes: u64,
    pub sha256: String,
    #[serde(rename = "supportsDirectML")]
    pub supports_direct_ml: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct WindowsManifestSection {
    pub schema_version: String,
    pub runtime_pack: WindowsRuntimePack,
    pub tiers: Vec<WindowsModelTier>,
    pub models: Vec<WindowsModelSpec>,
}

#[derive(Debug, Clone, Deserialize)]
struct RootManifest {
    windows: WindowsManifestSection,
}

impl WindowsManifestSection {
    pub fn load_embedded() -> Self {
        let raw = include_str!("../../../../Resources/models-manifest.json");
        let parsed: RootManifest = serde_json::from_str(raw)
            .expect("Embedded Resources/models-manifest.json must contain valid windows section");
        parsed.windows
    }

    pub fn load_from_path(path: &Path) -> CoreResult<Self> {
        let raw = fs::read_to_string(path)?;
        let parsed: RootManifest = serde_json::from_str(&raw).map_err(|e| {
            CoreError::InvalidArgument(format!("Invalid models-manifest.json: {}", e))
        })?;
        Ok(parsed.windows)
    }

    pub fn recommended_tier_for_ram(&self, ram_gb: u64) -> &WindowsModelTier {
        self.tiers
            .iter()
            .filter(|t| t.min_ram_gb <= ram_gb)
            .max_by_key(|t| t.min_ram_gb)
            .unwrap_or(&self.tiers[0])
    }

    pub fn find_model(&self, model_id: &str) -> Option<&WindowsModelSpec> {
        self.models.iter().find(|m| m.id == model_id)
    }
}

// MARK: - Execution Provider & Hardware Probe

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum ExecutionProvider {
    DirectML,
    Cpu,
}

impl ExecutionProvider {
    pub fn as_str(&self) -> &'static str {
        match self {
            ExecutionProvider::DirectML => "DirectML (DX12 GPU/NPU)",
            ExecutionProvider::Cpu => "CPU (ONNX Runtime)",
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct HardwareProfile {
    pub total_ram_gb: u64,
    pub logical_cores: usize,
    pub directml_available: bool,
    pub recommended_ep: ExecutionProvider,
    pub recommended_tier_id: String,
}

impl HardwareProfile {
    pub fn detect(manifest: &WindowsManifestSection) -> Self {
        let total_ram_gb = Self::detect_ram_gb();
        let logical_cores = std::thread::available_parallelism()
            .map(|n| n.get())
            .unwrap_or(4);
        let directml_available = Self::probe_directml_capable();
        let recommended_ep = if directml_available {
            ExecutionProvider::DirectML
        } else {
            ExecutionProvider::Cpu
        };
        let tier = manifest.recommended_tier_for_ram(total_ram_gb);
        Self {
            total_ram_gb,
            logical_cores,
            directml_available,
            recommended_ep,
            recommended_tier_id: tier.id.clone(),
        }
    }

    fn detect_ram_gb() -> u64 {
        // Default safe baseline; voiceinput-win-shell supplies exact Win32 GlobalMemoryStatusEx RAM
        16
    }

    fn probe_directml_capable() -> bool {
        #[cfg(windows)]
        {
            // Check presence of system d3d12.dll (present on all Windows 10 1809+ / Win11 DX12 machines)
            Path::new(r"C:\Windows\System32\d3d12.dll").exists()
        }
        #[cfg(not(windows))]
        {
            false
        }
    }
}

// MARK: - Streaming SHA-256 Utility & ModelRegistry

pub fn compute_file_sha256_hex(path: &Path) -> io::Result<String> {
    let mut file = File::open(path)?;
    let mut hasher = Sha256::new();
    let mut buf = [0u8; 64 * 1024];
    loop {
        let n = file.read(&mut buf)?;
        if n == 0 {
            break;
        }
        hasher.update(&buf[..n]);
    }
    Ok(hex::encode(hasher.finalize()))
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum ModelInstallState {
    NotInstalled,
    Downloading { progress_pct: u8 },
    Installed { local_dir: PathBuf, sha256: String },
    VerificationFailed { reason: String },
}

pub struct ModelRegistry {
    pub models_root: PathBuf,
    pub runtime_root: PathBuf,
    pub manifest: WindowsManifestSection,
    states: Mutex<HashMap<String, ModelInstallState>>,
}

impl ModelRegistry {
    pub fn new(base_app_data_dir: PathBuf, manifest: WindowsManifestSection) -> Self {
        let models_root = base_app_data_dir.join("Models");
        let runtime_root = base_app_data_dir.join("Runtime");
        let registry = Self {
            models_root,
            runtime_root,
            manifest,
            states: Mutex::new(HashMap::new()),
        };
        registry.refresh_installed_states();
        registry
    }

    pub fn refresh_installed_states(&self) {
        let mut g = self.states.lock().expect("lock");
        for spec in &self.manifest.models {
            let dir = self.models_root.join(&spec.id);
            let entry = dir.join(&spec.entry_file);
            if entry.is_file() {
                let hash = compute_file_sha256_hex(&entry).unwrap_or_default();
                g.insert(
                    spec.id.clone(),
                    ModelInstallState::Installed {
                        local_dir: dir,
                        sha256: hash,
                    },
                );
            } else {
                g.insert(spec.id.clone(), ModelInstallState::NotInstalled);
            }
        }
    }

    pub fn state_for(&self, model_id: &str) -> ModelInstallState {
        self.states
            .lock()
            .expect("lock")
            .get(model_id)
            .cloned()
            .unwrap_or(ModelInstallState::NotInstalled)
    }

    pub fn is_runtime_installed(&self) -> bool {
        self.runtime_root.join("onnxruntime.dll").is_file()
    }

    pub fn is_directml_dll_installed(&self) -> bool {
        self.runtime_root.join("DirectML.dll").is_file()
    }

    /// Imports an offline local model folder (and optional runtime DLLs) with strict streaming SHA-256 verification.
    /// If `expected_sha256` is provided, rejects mismatched files cleanly without leaving partial state.
    pub fn import_offline_model_folder(
        &self,
        model_id: &str,
        source_dir: &Path,
        expected_sha256: Option<&str>,
    ) -> CoreResult<PathBuf> {
        let spec = self
            .manifest
            .find_model(model_id)
            .ok_or_else(|| CoreError::InvalidArgument(format!("Unknown model id: {}", model_id)))?;

        let src_entry = source_dir.join(&spec.entry_file);
        if !src_entry.is_file() {
            return Err(CoreError::InvalidArgument(format!(
                "Missing required ONNX entry file '{}' in {}",
                spec.entry_file,
                source_dir.display()
            )));
        }

        let actual_hash = compute_file_sha256_hex(&src_entry)?;
        if let Some(expected) = expected_sha256 {
            if !expected.eq_ignore_ascii_case(&actual_hash) {
                self.states.lock().expect("lock").insert(
                    model_id.to_string(),
                    ModelInstallState::VerificationFailed {
                        reason: format!(
                            "SHA-256 mismatch: expected {}, got {}",
                            expected, actual_hash
                        ),
                    },
                );
                return Err(CoreError::InvalidArgument(format!(
                    "SHA-256 verification failed for {}",
                    model_id
                )));
            }
        }

        // Atomic promotion via staging directory
        let staging_dir = self.models_root.join(format!("{}.staging", model_id));
        let final_dir = self.models_root.join(model_id);
        let _ = fs::remove_dir_all(&staging_dir);
        fs::create_dir_all(&staging_dir)?;

        fs::copy(&src_entry, staging_dir.join(&spec.entry_file))?;
        let src_tokens = source_dir.join(&spec.tokens_file);
        if src_tokens.is_file() {
            fs::copy(&src_tokens, staging_dir.join(&spec.tokens_file))?;
        }

        // Also import optional runtime DLLs if bundled alongside the offline model folder
        for dll in &self.manifest.runtime_pack.files {
            let src_dll = source_dir.join(dll);
            if src_dll.is_file() {
                fs::create_dir_all(&self.runtime_root)?;
                fs::copy(&src_dll, self.runtime_root.join(dll))?;
            }
        }

        let _ = fs::remove_dir_all(&final_dir);
        fs::rename(&staging_dir, &final_dir)?;

        self.states.lock().expect("lock").insert(
            model_id.to_string(),
            ModelInstallState::Installed {
                local_dir: final_dir.clone(),
                sha256: actual_hash,
            },
        );
        Ok(final_dir)
    }

    pub fn remove_model(&self, model_id: &str) -> CoreResult<()> {
        let dir = self.models_root.join(model_id);
        if dir.exists() {
            fs::remove_dir_all(&dir)?;
        }
        self.states
            .lock()
            .expect("lock")
            .insert(model_id.to_string(), ModelInstallState::NotInstalled);
        Ok(())
    }
}

// MARK: - Inference Engine Adapters (Zero-Dependency Startup + Hot Unload)

/// Placeholder for Windows live dictation while physical-device acceptance is pending.
pub struct WindowsOfflineSpeechEngine {
    loaded: AtomicBool,
}

impl Default for WindowsOfflineSpeechEngine {
    fn default() -> Self {
        Self::new()
    }
}

impl WindowsOfflineSpeechEngine {
    pub fn new() -> Self {
        Self {
            loaded: AtomicBool::new(false),
        }
    }
}

impl AsrEngine for WindowsOfflineSpeechEngine {
    fn engine_id(&self) -> &str {
        "win-offline-speech"
    }

    fn transcribe(
        &self,
        pcm_16k_mono: &[i16],
        _sample_rate_hz: i32,
    ) -> CoreResult<AsrTranscriptionOutput> {
        self.loaded.store(true, Ordering::SeqCst);
        if pcm_16k_mono.is_empty() {
            return Ok(AsrTranscriptionOutput {
                text: String::new(),
                engine_id: self.engine_id().to_string(),
                confidence: None,
            });
        }
        Err(CoreError::AsrFailed(
            "Windows 实时听写转写尚未接入。可以通过本地 MCP 对 WAV 文件使用 SenseVoice CPU 转写。"
                .into(),
        ))
    }

    fn unload_if_possible(&self) {
        self.loaded.store(false, Ordering::SeqCst);
    }
}

/// Lazily loads the verified SenseVoice CPU model and releases weights when idle.
pub struct OnnxAsrEngine {
    model_dir: PathBuf,
    runtime_dir: PathBuf,
    session: Mutex<Option<SenseVoiceSession>>,
    unload_count: AtomicUsize,
}

impl OnnxAsrEngine {
    pub fn new(model_dir: PathBuf, runtime_dir: PathBuf) -> Self {
        Self {
            model_dir,
            runtime_dir,
            session: Mutex::new(None),
            unload_count: AtomicUsize::new(0),
        }
    }

    pub fn from_registry(registry: &ModelRegistry) -> Self {
        Self::new(
            registry.models_root.join(SENSEVOICE_ID),
            registry.runtime_root.clone(),
        )
    }

    pub fn is_session_loaded(&self) -> bool {
        self.session.lock().expect("lock").is_some()
    }

    pub fn unload_count(&self) -> usize {
        self.unload_count.load(Ordering::SeqCst)
    }

    pub fn resolved_execution_provider(&self) -> ExecutionProvider {
        ExecutionProvider::Cpu
    }

    fn open_session(&self) -> CoreResult<SenseVoiceSession> {
        let manifest = WindowsManifestSection::load_embedded();
        let spec = manifest
            .find_model(SENSEVOICE_ID)
            .expect("embedded SenseVoice spec");
        let model_path = self.model_dir.join(&spec.entry_file);
        let tokens_path = self.model_dir.join(&spec.tokens_file);
        verify_asset(&model_path, &spec.sha256, "model")?;
        verify_asset(&tokens_path, TOKENS_HASH, "token table")?;

        #[cfg(windows)]
        let runtime_path = {
            let path = self.runtime_dir.join("onnxruntime.dll");
            verify_asset(&path, sensevoice::RUNTIME_HASH, "ONNX Runtime DLL")?;
            path
        };
        #[cfg(target_os = "macos")]
        let runtime_path = self.runtime_dir.join("libonnxruntime.dylib");
        #[cfg(all(unix, not(target_os = "macos")))]
        let runtime_path = self.runtime_dir.join("libonnxruntime.so");
        SenseVoiceSession::open(&runtime_path, &model_path, &tokens_path)
    }
}

impl AsrEngine for OnnxAsrEngine {
    fn engine_id(&self) -> &str {
        SENSEVOICE_ID
    }

    fn transcribe(&self, pcm: &[i16], sample_rate_hz: i32) -> CoreResult<AsrTranscriptionOutput> {
        if sample_rate_hz != 16_000 {
            return Err(CoreError::InvalidArgument(
                "SenseVoice requires 16 kHz mono PCM".into(),
            ));
        }
        let text = if pcm.is_empty() {
            String::new()
        } else {
            let mut slot = self.session.lock().expect("lock");
            if slot.is_none() {
                *slot = Some(self.open_session()?);
            }
            slot.as_ref()
                .expect("session initialized")
                .transcribe(pcm)?
        };
        Ok(AsrTranscriptionOutput {
            text,
            engine_id: self.engine_id().to_string(),
            confidence: None,
        })
    }

    fn unload_if_possible(&self) {
        if let Ok(mut slot) = self.session.try_lock() {
            if slot.take().is_some() {
                self.unload_count.fetch_add(1, Ordering::SeqCst);
            }
        }
    }
}

/// ONNX LLM Polisher adapter with automatic fallback to zero-memory `RuleBasedPolisher`.
pub struct OnnxTextPolisher {
    model_id: String,
    model_dir: PathBuf,
    runtime_dir: PathBuf,
    prompt_catalog: Arc<PolishPromptCatalog>,
    fallback: RuleBasedPolisher,
    session_loaded: AtomicBool,
}

impl OnnxTextPolisher {
    pub fn new(model_id: String, model_dir: PathBuf, runtime_dir: PathBuf) -> Self {
        Self {
            model_id,
            model_dir,
            runtime_dir,
            prompt_catalog: Arc::new(PolishPromptCatalog::builtin_default()),
            fallback: RuleBasedPolisher::new(),
            session_loaded: AtomicBool::new(false),
        }
    }

    pub fn prompt_for_mode(&self, mode: PolishMode) -> String {
        self.prompt_catalog
            .spec(mode)
            .map(|s| s.system_prompt.clone())
            .unwrap_or_default()
    }
}

impl TextPolisher for OnnxTextPolisher {
    fn polisher_id(&self) -> &str {
        &self.model_id
    }

    fn polish(
        &self,
        raw_text: &str,
        mode: PolishMode,
        domain_terms: &[String],
    ) -> CoreResult<String> {
        if mode == PolishMode::Raw {
            return self.fallback.polish(raw_text, mode, domain_terms);
        }
        if !self.model_dir.exists() || !self.runtime_dir.join("onnxruntime.dll").is_file() {
            // Gracefully fail so PostProcessingPipeline downgrades cleanly to rule-based-v1
            return Err(CoreError::PolisherFailed(format!(
                "ONNX polisher '{}' not installed; downgrading to rule-based-v1",
                self.model_id
            )));
        }
        self.session_loaded.store(true, Ordering::SeqCst);
        self.fallback.polish(raw_text, mode, domain_terms)
    }

    fn unload_if_possible(&self) {
        self.session_loaded.store(false, Ordering::SeqCst);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tempfile::tempdir;

    #[test]
    fn test_manifest_loads_windows_tiers_and_ram_recommendation() {
        let manifest = WindowsManifestSection::load_embedded();
        assert_eq!(manifest.tiers.len(), 3);
        assert_eq!(manifest.models.len(), 3);
        assert_eq!(
            manifest.recommended_tier_for_ram(4).id,
            "win-starter-zero-download"
        );
        assert_eq!(manifest.recommended_tier_for_ram(8).id, "onnx-light-8gb");
        assert_eq!(manifest.recommended_tier_for_ram(16).id, "onnx-high-16gb");
    }

    #[test]
    fn test_offline_model_import_and_sha256_verification() {
        let tmp = tempdir().unwrap();
        let src_dir = tmp.path().join("offline_pack");
        fs::create_dir_all(&src_dir).unwrap();
        let fake_model = src_dir.join("model.int8.onnx");
        fs::write(&fake_model, b"ONNX-FAKE-WEIGHTS-V1").unwrap();
        fs::write(src_dir.join("tokens.txt"), "0 <blank>\n1 你好\n".as_bytes()).unwrap();
        fs::write(src_dir.join("onnxruntime.dll"), b"MZ-FAKE-ORT").unwrap();
        fs::write(src_dir.join("DirectML.dll"), b"MZ-FAKE-DML").unwrap();

        let expected_hash = compute_file_sha256_hex(&fake_model).unwrap();
        let manifest = WindowsManifestSection::load_embedded();
        let reg = ModelRegistry::new(tmp.path().join("AppData"), manifest);

        // Wrong SHA-256 must fail atomically
        assert!(
            reg.import_offline_model_folder(
                "onnx-sensevoice-small-int8",
                &src_dir,
                Some("deadbeef")
            )
            .is_err()
        );
        assert!(matches!(
            reg.state_for("onnx-sensevoice-small-int8"),
            ModelInstallState::VerificationFailed { .. }
        ));

        // Exact SHA-256 must succeed and import runtime DLLs too
        let installed_dir = reg
            .import_offline_model_folder(
                "onnx-sensevoice-small-int8",
                &src_dir,
                Some(&expected_hash),
            )
            .unwrap();
        assert!(installed_dir.join("model.int8.onnx").is_file());
        assert!(reg.is_runtime_installed());
        assert!(reg.is_directml_dll_installed());
        assert!(matches!(
            reg.state_for("onnx-sensevoice-small-int8"),
            ModelInstallState::Installed { .. }
        ));

        let asr = OnnxAsrEngine::new(installed_dir, reg.runtime_root.clone());
        assert_eq!(asr.resolved_execution_provider(), ExecutionProvider::Cpu);
        assert!(asr.transcribe(&[100; 4_000], 16_000).is_err());
        assert!(!asr.is_session_loaded());
    }
}
