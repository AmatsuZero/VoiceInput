use crate::contract::{AudioLevelMetrics, CoreError, CoreResult, DenoiseMode};
use crate::{MAX_AUDIO_FILE_BYTES, MAX_AUDIO_FILE_SECONDS, MAX_DICTATION_DURATION_SECONDS, SAMPLE_RATE_HZ};
use std::fs::{self, File, OpenOptions};
use std::io::{Read, Seek, SeekFrom, Write};
use std::path::{Path, PathBuf};
use std::sync::Mutex;

// MARK: - Pure-C CRNNoise FFI (Single Source of Truth with macOS)

#[repr(C)]
struct VIDenoiser {
    _private: [u8; 0],
}

#[repr(C)]
#[derive(Debug, Clone, Copy)]
enum VIDenoiseStrength {
    Off = 0,
    Auto = 1,
    Strong = 2,
}

#[repr(C)]
#[derive(Debug, Clone, Copy)]
struct VIFrameMetrics {
    rms_db: f32,
    noise_floor_db: f32,
    snr_db: f32,
    speech_probability: f32,
    is_speech: i32,
    denoiser_engaged: i32,
}

extern "C" {
    fn vi_denoiser_create(sample_rate_hz: i32) -> *mut VIDenoiser;
    fn vi_denoiser_destroy(state: *mut VIDenoiser);
    fn vi_denoiser_reset(state: *mut VIDenoiser);
    fn vi_denoiser_process_i16(
        state: *mut VIDenoiser,
        samples: *mut i16,
        count: usize,
        strength: VIDenoiseStrength,
    ) -> VIFrameMetrics;
}

struct DenoiserInner {
    handle: *mut VIDenoiser,
    voiced_duration_ms: usize,
    total_duration_ms: usize,
    denoiser_engaged_frames: usize,
    last_noise_floor_db: f32,
}

// SAFETY: Access to `handle` is strictly serialized inside `Mutex<DenoiserInner>`.
unsafe impl Send for DenoiserInner {}

impl Drop for DenoiserInner {
    fn drop(&mut self) {
        if !self.handle.is_null() {
            unsafe { vi_denoiser_destroy(self.handle) };
            self.handle = std::ptr::null_mut();
        }
    }
}

/// Adaptive speech denoiser & VAD hallucination guard built over the shared pure-C `CRNNoise` library.
pub struct AudioPreprocessor {
    pub sample_rate_hz: i32,
    pub minimum_clear_speech_ms: usize,
    inner: Mutex<DenoiserInner>,
}

impl AudioPreprocessor {
    pub fn new(sample_rate_hz: i32, minimum_clear_speech_ms: usize) -> Self {
        let handle = unsafe { vi_denoiser_create(sample_rate_hz) };
        Self {
            sample_rate_hz,
            minimum_clear_speech_ms,
            inner: Mutex::new(DenoiserInner {
                handle,
                voiced_duration_ms: 0,
                total_duration_ms: 0,
                denoiser_engaged_frames: 0,
                last_noise_floor_db: -60.0,
            }),
        }
    }

    pub fn reset(&self) {
        let mut g = self.inner.lock().expect("AudioPreprocessor lock poisoned");
        if !g.handle.is_null() {
            unsafe { vi_denoiser_reset(g.handle) };
        }
        g.voiced_duration_ms = 0;
        g.total_duration_ms = 0;
        g.denoiser_engaged_frames = 0;
        g.last_noise_floor_db = -60.0;
    }

    pub fn voiced_duration_ms(&self) -> usize {
        self.inner.lock().expect("lock").voiced_duration_ms
    }

    pub fn total_duration_ms(&self) -> usize {
        self.inner.lock().expect("lock").total_duration_ms
    }

    pub fn has_clear_speech(&self) -> bool {
        self.voiced_duration_ms() >= self.minimum_clear_speech_ms
    }

    pub fn last_noise_floor_db(&self) -> f32 {
        self.inner.lock().expect("lock").last_noise_floor_db
    }

    pub fn denoiser_engaged_frames(&self) -> usize {
        self.inner.lock().expect("lock").denoiser_engaged_frames
    }

    /// Processes a chunk of 16 kHz mono Int16 PCM in-place (sliced into 20 ms frames).
    /// Automatically bypasses software denoising when system voice isolation is active.
    pub fn process(
        &self,
        samples: &mut [i16],
        mode: DenoiseMode,
        system_voice_isolation_active: bool,
    ) -> AudioLevelMetrics {
        let mut g = self.inner.lock().expect("lock");
        if g.handle.is_null() || samples.is_empty() {
            return AudioLevelMetrics {
                rms_db: -120.0,
                noise_floor_db: g.last_noise_floor_db,
                normalized_level: 0.0,
                is_speech: false,
                denoiser_engaged: false,
                elapsed_ms: g.total_duration_ms,
            };
        }

        let effective_strength = if system_voice_isolation_active || mode == DenoiseMode::Off {
            VIDenoiseStrength::Off
        } else if mode == DenoiseMode::Strong {
            VIDenoiseStrength::Strong
        } else {
            VIDenoiseStrength::Auto
        };

        let frame_samples = ((self.sample_rate_hz.max(1) as usize) / 50).max(160);
        let mut last_metrics = VIFrameMetrics {
            rms_db: -120.0,
            noise_floor_db: g.last_noise_floor_db,
            snr_db: 0.0,
            speech_probability: 0.0,
            is_speech: 0,
            denoiser_engaged: 0,
        };
        let mut any_speech = false;
        let mut any_engaged = false;

        let mut offset = 0usize;
        while offset < samples.len() {
            let count = (samples.len() - offset).min(frame_samples);
            let m = unsafe {
                vi_denoiser_process_i16(
                    g.handle,
                    samples.as_mut_ptr().add(offset),
                    count,
                    effective_strength,
                )
            };
            last_metrics = m;
            let frame_ms = ((count as u64) * 1000 / (self.sample_rate_hz.max(1) as u64)) as usize;
            g.total_duration_ms += frame_ms;
            if m.is_speech != 0 {
                g.voiced_duration_ms += frame_ms;
                any_speech = true;
            }
            if m.denoiser_engaged != 0 {
                g.denoiser_engaged_frames += 1;
                any_engaged = true;
            }
            offset += count;
        }

        g.last_noise_floor_db = last_metrics.noise_floor_db;
        let normalized = ((last_metrics.rms_db + 58.0) / 46.0).clamp(0.0, 1.0);
        AudioLevelMetrics {
            rms_db: last_metrics.rms_db,
            noise_floor_db: last_metrics.noise_floor_db,
            normalized_level: normalized,
            is_speech: any_speech,
            denoiser_engaged: any_engaged,
            elapsed_ms: g.total_duration_ms,
        }
    }
}

// MARK: - AudioRingBuffer (19.2 MB / 10-minute Hard Cap)

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct RingAppendResult {
    pub appended_count: usize,
    pub reached_hard_cap: bool,
    pub elapsed_ms: usize,
}

struct RingInner {
    storage: Vec<i16>,
    read_cursor: usize,
    dropped_samples: usize,
}

pub struct AudioRingBuffer {
    pub sample_rate_hz: i32,
    pub max_samples: usize,
    inner: Mutex<RingInner>,
}

impl AudioRingBuffer {
    pub fn new(sample_rate_hz: i32, max_duration_seconds: usize) -> Self {
        let cap = (sample_rate_hz.max(1) as usize) * max_duration_seconds.max(1);
        Self {
            sample_rate_hz,
            max_samples: cap,
            inner: Mutex::new(RingInner {
                storage: Vec::with_capacity(cap.min(sample_rate_hz.max(1) as usize * 15)),
                read_cursor: 0,
                dropped_samples: 0,
            }),
        }
    }

    pub fn default_10min() -> Self {
        Self::new(SAMPLE_RATE_HZ, MAX_DICTATION_DURATION_SECONDS)
    }

    pub fn reset(&self) {
        let mut g = self.inner.lock().expect("lock");
        g.storage.clear();
        g.read_cursor = 0;
        g.dropped_samples = 0;
    }

    pub fn append(&self, samples: &[i16]) -> RingAppendResult {
        let mut g = self.inner.lock().expect("lock");
        let remaining = self.max_samples.saturating_sub(g.storage.len());
        let to_copy = samples.len().min(remaining);
        if to_copy > 0 {
            g.storage.extend_from_slice(&samples[..to_copy]);
        }
        let dropped = samples.len().saturating_sub(to_copy);
        g.dropped_samples += dropped;
        let reached_cap = g.storage.len() >= self.max_samples;
        let elapsed_ms = ((g.storage.len() as u64) * 1000 / (self.sample_rate_hz.max(1) as u64)) as usize;
        RingAppendResult {
            appended_count: to_copy,
            reached_hard_cap: reached_cap,
            elapsed_ms,
        }
    }

    pub fn drain_unread(&self) -> Vec<i16> {
        let mut g = self.inner.lock().expect("lock");
        if g.read_cursor >= g.storage.len() {
            return Vec::new();
        }
        let out = g.storage[g.read_cursor..].to_vec();
        g.read_cursor = g.storage.len();
        out
    }

    pub fn snapshot_all(&self) -> Vec<i16> {
        self.inner.lock().expect("lock").storage.clone()
    }

    pub fn dropped_samples(&self) -> usize {
        self.inner.lock().expect("lock").dropped_samples
    }

    pub fn elapsed_ms(&self) -> usize {
        let len = self.inner.lock().expect("lock").storage.len();
        ((len as u64) * 1000 / (self.sample_rate_hz.max(1) as u64)) as usize
    }
}

// MARK: - WavSpillWriter (Zero-Crash Streaming WAV with Memory Fallback)

struct SpillInner {
    file: Option<File>,
    data_bytes_written: u32,
    did_fallback_to_memory: bool,
    last_error: Option<String>,
    finalized: bool,
}

pub struct WavSpillWriter {
    pub file_path: PathBuf,
    pub sample_rate_hz: i32,
    inner: Mutex<SpillInner>,
}

impl WavSpillWriter {
    pub fn new(file_path: PathBuf, sample_rate_hz: i32) -> Self {
        let mut state = SpillInner {
            file: None,
            data_bytes_written: 0,
            did_fallback_to_memory: false,
            last_error: None,
            finalized: false,
        };

        let init_result: std::io::Result<File> = (|| {
            if let Some(parent) = file_path.parent() {
                fs::create_dir_all(parent)?;
            }
            let mut f = OpenOptions::new()
                .create(true)
                .truncate(true)
                .read(true)
                .write(true)
                .open(&file_path)?;
            let header = Self::make_wav_header(sample_rate_hz as u32, 1, 16, 0);
            f.write_all(&header)?;
            Ok(f)
        })();

        match init_result {
            Ok(f) => state.file = Some(f),
            Err(e) => {
                state.did_fallback_to_memory = true;
                state.last_error = Some(e.to_string());
            }
        }

        Self {
            file_path,
            sample_rate_hz,
            inner: Mutex::new(state),
        }
    }

    pub fn did_fallback_to_memory(&self) -> bool {
        self.inner.lock().expect("lock").did_fallback_to_memory
    }

    pub fn last_error_description(&self) -> Option<String> {
        self.inner.lock().expect("lock").last_error.clone()
    }

    pub fn append(&self, samples: &[i16]) -> bool {
        let mut g = self.inner.lock().expect("lock");
        if g.did_fallback_to_memory || g.finalized {
            return false;
        }
        let Some(ref mut file) = g.file else {
            g.did_fallback_to_memory = true;
            return false;
        };

        let mut bytes = Vec::with_capacity(samples.len() * 2);
        for &s in samples {
            bytes.extend_from_slice(&s.to_le_bytes());
        }

        match file.write_all(&bytes) {
            Ok(()) => {
                g.data_bytes_written = g.data_bytes_written.saturating_add(bytes.len() as u32);
                true
            }
            Err(e) => {
                g.did_fallback_to_memory = true;
                g.last_error = Some(e.to_string());
                g.file = None;
                false
            }
        }
    }

    pub fn finalize(&self) -> Option<PathBuf> {
        let mut g = self.inner.lock().expect("lock");
        if g.finalized {
            return if g.did_fallback_to_memory {
                None
            } else {
                Some(self.file_path.clone())
            };
        }
        g.finalized = true;

        if g.did_fallback_to_memory {
            g.file = None;
            return None;
        }
        let Some(mut file) = g.file.take() else {
            return None;
        };

        let header = Self::make_wav_header(self.sample_rate_hz as u32, 1, 16, g.data_bytes_written);
        if let Err(e) = (|| -> std::io::Result<()> {
            file.seek(SeekFrom::Start(0))?;
            file.write_all(&header)?;
            file.flush()?;
            Ok(())
        })() {
            g.did_fallback_to_memory = true;
            g.last_error = Some(e.to_string());
            return None;
        }

        Some(self.file_path.clone())
    }

    fn make_wav_header(sample_rate: u32, channels: u16, bits_per_sample: u16, data_size: u32) -> [u8; 44] {
        let byte_rate = sample_rate * (channels as u32) * ((bits_per_sample as u32) / 8);
        let block_align = channels * (bits_per_sample / 8);
        let riff_size = 36u32.saturating_add(data_size);
        let mut h = [0u8; 44];
        h[0..4].copy_from_slice(b"RIFF");
        h[4..8].copy_from_slice(&riff_size.to_le_bytes());
        h[8..12].copy_from_slice(b"WAVE");
        h[12..16].copy_from_slice(b"fmt ");
        h[16..20].copy_from_slice(&16u32.to_le_bytes());
        h[20..22].copy_from_slice(&1u16.to_le_bytes()); // PCM
        h[22..24].copy_from_slice(&channels.to_le_bytes());
        h[24..28].copy_from_slice(&sample_rate.to_le_bytes());
        h[28..32].copy_from_slice(&byte_rate.to_le_bytes());
        h[32..34].copy_from_slice(&block_align.to_le_bytes());
        h[34..36].copy_from_slice(&bits_per_sample.to_le_bytes());
        h[36..40].copy_from_slice(b"data");
        h[40..44].copy_from_slice(&data_size.to_le_bytes());
        h
    }

    /// Reads a standard PCM WAV file (16-bit integer or 32-bit float, mono/stereo, any sample rate)
    /// and resamples it to 16 kHz mono Int16 PCM, enforcing MVP 10-minute / 100 MB safety bounds.
    pub fn read_pcm16_16k_mono(path: &Path) -> CoreResult<Vec<i16>> {
        let meta = fs::metadata(path)?;
        if meta.len() > MAX_AUDIO_FILE_BYTES {
            return Err(CoreError::AudioError(format!(
                "Audio file exceeds 100 MB safety limit ({} bytes)",
                meta.len()
            )));
        }

        let mut data = Vec::new();
        File::open(path)?.read_to_end(&mut data)?;
        if data.len() < 44 || &data[0..4] != b"RIFF" || &data[8..12] != b"WAVE" {
            return Err(CoreError::AudioError("Unsupported audio format: expected RIFF WAVE file".into()));
        }

        let mut audio_format = 1u16;
        let mut channels = 1u16;
        let mut sample_rate = 16_000u32;
        let mut bits_per_sample = 16u16;
        let mut pcm_bytes: Option<&[u8]> = None;

        let mut pos = 12usize;
        while pos + 8 <= data.len() {
            let chunk_id = &data[pos..pos + 4];
            let chunk_size = u32::from_le_bytes([data[pos + 4], data[pos + 5], data[pos + 6], data[pos + 7]]) as usize;
            let body_start = pos + 8;
            let body_end = body_start.saturating_add(chunk_size).min(data.len());
            if chunk_id == b"fmt " && body_end - body_start >= 16 {
                audio_format = u16::from_le_bytes([data[body_start], data[body_start + 1]]);
                channels = u16::from_le_bytes([data[body_start + 2], data[body_start + 3]]).max(1);
                sample_rate = u32::from_le_bytes([
                    data[body_start + 4],
                    data[body_start + 5],
                    data[body_start + 6],
                    data[body_start + 7],
                ])
                .max(1);
                bits_per_sample = u16::from_le_bytes([data[body_start + 14], data[body_start + 15]]);
            } else if chunk_id == b"data" {
                pcm_bytes = Some(&data[body_start..body_end]);
                break;
            }
            pos = body_start.saturating_add(chunk_size + (chunk_size % 2));
        }

        let raw = pcm_bytes.ok_or_else(|| CoreError::AudioError("WAV missing data chunk".into()))?;
        let mono_f32: Vec<f32> = match (audio_format, bits_per_sample) {
            (1, 16) => {
                let frame_bytes = (channels as usize) * 2;
                let frames = raw.len() / frame_bytes;
                let mut out = Vec::with_capacity(frames);
                for f in 0..frames {
                    let mut sum = 0.0f32;
                    for c in 0..(channels as usize) {
                        let off = f * frame_bytes + c * 2;
                        let s = i16::from_le_bytes([raw[off], raw[off + 1]]) as f32 / 32768.0;
                        sum += s;
                    }
                    out.push(sum / channels as f32);
                }
                out
            }
            (3, 32) => {
                let frame_bytes = (channels as usize) * 4;
                let frames = raw.len() / frame_bytes;
                let mut out = Vec::with_capacity(frames);
                for f in 0..frames {
                    let mut sum = 0.0f32;
                    for c in 0..(channels as usize) {
                        let off = f * frame_bytes + c * 4;
                        let s = f32::from_le_bytes([raw[off], raw[off + 1], raw[off + 2], raw[off + 3]]);
                        sum += s;
                    }
                    out.push(sum / channels as f32);
                }
                out
            }
            _ => {
                return Err(CoreError::AudioError(format!(
                    "Unsupported WAV encoding: format={}, bits={}",
                    audio_format, bits_per_sample
                )));
            }
        };

        let duration_secs = mono_f32.len() as f64 / sample_rate as f64;
        if duration_secs > MAX_AUDIO_FILE_SECONDS as f64 + 1.0 {
            return Err(CoreError::AudioError(format!(
                "Audio duration {:.1}s exceeds 10-minute MVP safety limit",
                duration_secs
            )));
        }

        if sample_rate == SAMPLE_RATE_HZ as u32 {
            Ok(mono_f32
                .into_iter()
                .map(|v| (v.clamp(-1.0, 1.0) * 32767.0).round() as i16)
                .collect())
        } else {
            Ok(resample_linear_to_16k_i16(&mono_f32, sample_rate))
        }
    }
}

/// Fast deterministic linear resampler from arbitrary capture sample rate (e.g. 48 kHz WASAPI) to 16 kHz mono Int16.
pub fn resample_linear_to_16k_i16(mono_input: &[f32], src_rate_hz: u32) -> Vec<i16> {
    if mono_input.is_empty() || src_rate_hz == 0 {
        return Vec::new();
    }
    let dst_rate = SAMPLE_RATE_HZ as f64;
    let ratio = src_rate_hz as f64 / dst_rate;
    let dst_len = ((mono_input.len() as f64) / ratio).floor() as usize;
    let mut out = Vec::with_capacity(dst_len);
    for i in 0..dst_len {
        let src_pos = i as f64 * ratio;
        let idx = src_pos.floor() as usize;
        let frac = (src_pos - idx as f64) as f32;
        let s0 = mono_input[idx.min(mono_input.len() - 1)];
        let s1 = mono_input[(idx + 1).min(mono_input.len() - 1)];
        let interp = s0 + (s1 - s0) * frac;
        out.push((interp.clamp(-1.0, 1.0) * 32767.0).round() as i16);
    }
    out
}
