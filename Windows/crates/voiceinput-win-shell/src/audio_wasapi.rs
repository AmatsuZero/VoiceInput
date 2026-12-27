#![cfg(windows)]

use crate::config::is_bluetooth_hfp_endpoint_name;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::thread::{self, JoinHandle};
use voiceinput_core_rs::audio::resample_linear_to_16k_i16;
use voiceinput_core_rs::contract::InterruptionReason;
use voiceinput_core_rs::coordinator::SessionCoordinator;
use windows::core::{PCWSTR, PWSTR};
use windows::Win32::Media::Audio::{
    eCapture, eConsole, IAudioCaptureClient, IAudioClient, IMMDevice, IMMDeviceEnumerator,
    MMDeviceEnumerator, AUDCLNT_BUFFERFLAGS_SILENT, AUDCLNT_SHAREMODE_SHARED, DEVICE_STATE_ACTIVE,
    WAVEFORMATEX, WAVE_FORMAT_PCM,
};
use windows::Win32::System::Com::StructuredStorage::PropVariantToStringAlloc;
use windows::Win32::System::Com::{
    CoCreateInstance, CoInitializeEx, CoTaskMemFree, CoUninitialize, CLSCTX_ALL,
    COINIT_MULTITHREADED, STGM_READ,
};
use windows::Win32::UI::Shell::PropertiesSystem::PROPERTYKEY;

const PKEY_DEVICE_FRIENDLYNAME: PROPERTYKEY = PROPERTYKEY {
    fmtid: windows::core::GUID::from_u128(0xa45c254e_df1c_4efd_8020_67d146a850e0),
    pid: 14,
};

const WAVE_FORMAT_IEEE_FLOAT: u16 = 3;
const WAVE_FORMAT_EXTENSIBLE: u16 = 0xFFFE;

#[derive(Debug, Clone)]
pub struct CaptureDeviceInfo {
    pub device_id: String,
    pub friendly_name: String,
    pub is_bluetooth_hfp_risk: bool,
}

unsafe fn pwstr_to_string_and_free(ptr: PWSTR) -> String {
    if ptr.is_null() {
        return String::new();
    }
    let s = ptr.to_string().unwrap_or_default();
    CoTaskMemFree(Some(ptr.0 as *const _));
    s
}

unsafe fn read_friendly_name(device: &IMMDevice) -> String {
    let Ok(store) = device.OpenPropertyStore(STGM_READ) else {
        return "Windows Capture Device".to_string();
    };
    let Ok(pv) = store.GetValue(&PKEY_DEVICE_FRIENDLYNAME) else {
        return "Windows Capture Device".to_string();
    };
    if let Ok(pw) = PropVariantToStringAlloc(&pv) {
        let name = pwstr_to_string_and_free(pw);
        if !name.is_empty() {
            return name;
        }
    }
    "Windows Capture Device".to_string()
}

/// Enumerates all active WASAPI capture microphones with exact MMDevice IDs and Bluetooth HFP risk flags.
pub fn enumerate_capture_devices() -> Vec<CaptureDeviceInfo> {
    let mut out = Vec::new();
    unsafe {
        let hr = CoInitializeEx(None, COINIT_MULTITHREADED);
        let should_uninit = hr.is_ok();

        if let Ok(enumerator) = CoCreateInstance::<_, IMMDeviceEnumerator>(&MMDeviceEnumerator, None, CLSCTX_ALL) {
            if let Ok(collection) = enumerator.EnumAudioEndpoints(eCapture, DEVICE_STATE_ACTIVE) {
                let count = collection.GetCount().unwrap_or(0);
                for idx in 0..count {
                    if let Ok(dev) = collection.Item(idx) {
                        let id = dev.GetId().map(|p| pwstr_to_string_and_free(p)).unwrap_or_default();
                        let name = read_friendly_name(&dev);
                        let bt_risk = is_bluetooth_hfp_endpoint_name(&name);
                        out.push(CaptureDeviceInfo {
                            device_id: id,
                            friendly_name: name,
                            is_bluetooth_hfp_risk: bt_risk,
                        });
                    }
                }
            }
        }

        if should_uninit {
            CoUninitialize();
        }
    }
    out
}

/// Selects the safest default microphone: prefers a non-Bluetooth physical microphone when available
/// so opening the mic never silently degrades Bluetooth A2DP stereo music quality.
pub fn choose_safe_default_mic(devices: &[CaptureDeviceInfo]) -> Option<CaptureDeviceInfo> {
    devices
        .iter()
        .find(|d| !d.is_bluetooth_hfp_risk)
        .or_else(|| devices.first())
        .cloned()
}

pub struct WasapiCaptureSession {
    stop_flag: Arc<AtomicBool>,
    thread: Option<JoinHandle<()>>,
}

impl WasapiCaptureSession {
    /// Starts WASAPI Shared-Mode capture bound strictly to `preferred_device_id` (when provided)
    /// and streams 16 kHz mono Int16 PCM directly into `SessionCoordinator`.
    pub fn start(
        preferred_device_id: Option<String>,
        coordinator: Arc<SessionCoordinator>,
    ) -> Result<Self, String> {
        let stop_flag = Arc::new(AtomicBool::new(false));
        let stop_bg = stop_flag.clone();

        let thread = thread::spawn(move || {
            unsafe {
                let hr = CoInitializeEx(None, COINIT_MULTITHREADED);
                let should_uninit = hr.is_ok();

                let run_res = Self::capture_loop(preferred_device_id.as_deref(), &coordinator, &stop_bg);
                if run_res.is_err() && !stop_bg.load(Ordering::SeqCst) {
                    coordinator.handle_interruption(InterruptionReason::AudioRouteLost);
                }

                if should_uninit {
                    CoUninitialize();
                }
            }
        });

        Ok(Self {
            stop_flag,
            thread: Some(thread),
        })
    }

    pub fn stop(&mut self) {
        self.stop_flag.store(true, Ordering::SeqCst);
        if let Some(h) = self.thread.take() {
            let _ = h.join();
        }
    }

    unsafe fn capture_loop(
        preferred_device_id: Option<&str>,
        coordinator: &Arc<SessionCoordinator>,
        stop_flag: &Arc<AtomicBool>,
    ) -> windows::core::Result<()> {
        let enumerator: IMMDeviceEnumerator =
            CoCreateInstance(&MMDeviceEnumerator, None, CLSCTX_ALL)?;

        let device: IMMDevice = if let Some(id) = preferred_device_id {
            let wide: Vec<u16> = id.encode_utf16().chain(std::iter::once(0)).collect();
            enumerator
                .GetDevice(PCWSTR(wide.as_ptr()))
                .or_else(|_| enumerator.GetDefaultAudioEndpoint(eCapture, eConsole))?
        } else {
            enumerator.GetDefaultAudioEndpoint(eCapture, eConsole)?
        };

        let audio_client: IAudioClient = device.Activate(CLSCTX_ALL, None)?;
        let mix_fmt_ptr: *mut WAVEFORMATEX = audio_client.GetMixFormat()?;
        let mix_fmt = *mix_fmt_ptr;
        let sample_rate = mix_fmt.nSamplesPerSec.max(1);
        let channels = mix_fmt.nChannels.max(1) as usize;
        let bits = mix_fmt.wBitsPerSample;
        let tag = mix_fmt.wFormatTag;

        // 100 ms buffer in 100-nanosecond units
        let hns_buffer_duration: i64 = 1_000_000;
        audio_client.Initialize(
            AUDCLNT_SHAREMODE_SHARED,
            0,
            hns_buffer_duration,
            0,
            mix_fmt_ptr,
            None,
        )?;
        CoTaskMemFree(Some(mix_fmt_ptr as *const _));

        let capture_client: IAudioCaptureClient = audio_client.GetService()?;
        audio_client.Start()?;

        while !stop_flag.load(Ordering::SeqCst) {
            thread::sleep(std::time::Duration::from_millis(10));
            loop {
                let packet_len = capture_client.GetNextPacketSize()?;
                if packet_len == 0 {
                    break;
                }
                let mut data_ptr: *mut u8 = std::ptr::null_mut();
                let mut frames_avail: u32 = 0;
                let mut flags: u32 = 0;
                capture_client.GetBuffer(&mut data_ptr, &mut frames_avail, &mut flags, None, None)?;

                let n_frames = frames_avail as usize;
                let mut mono_f32 = Vec::with_capacity(n_frames);
                if (flags & (AUDCLNT_BUFFERFLAGS_SILENT.0 as u32)) != 0 || data_ptr.is_null() {
                    mono_f32.resize(n_frames, 0.0f32);
                } else if (tag == WAVE_FORMAT_IEEE_FLOAT || tag == WAVE_FORMAT_EXTENSIBLE) && bits == 32 {
                    let slice = std::slice::from_raw_parts(data_ptr as *const f32, n_frames * channels);
                    for f in 0..n_frames {
                        let mut sum = 0.0f32;
                        for c in 0..channels {
                            sum += slice[f * channels + c];
                        }
                        mono_f32.push(sum / channels as f32);
                    }
                } else if tag == WAVE_FORMAT_PCM as u16 && bits == 16 {
                    let slice = std::slice::from_raw_parts(data_ptr as *const i16, n_frames * channels);
                    for f in 0..n_frames {
                        let mut sum = 0.0f32;
                        for c in 0..channels {
                            sum += slice[f * channels + c] as f32 / 32768.0;
                        }
                        mono_f32.push(sum / channels as f32);
                    }
                }

                capture_client.ReleaseBuffer(frames_avail)?;

                if !mono_f32.is_empty() {
                    let pcm16k = resample_linear_to_16k_i16(&mono_f32, sample_rate);
                    if !pcm16k.is_empty() {
                        coordinator.append_audio_frame(&pcm16k);
                    }
                }
            }
        }

        let _ = audio_client.Stop();
        Ok(())
    }
}

impl Drop for WasapiCaptureSession {
    fn drop(&mut self) {
        self.stop();
    }
}
