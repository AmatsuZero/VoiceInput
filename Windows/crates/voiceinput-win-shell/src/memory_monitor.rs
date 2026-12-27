#![cfg(windows)]

use chrono::Utc;
use std::mem::size_of;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::thread::{self, JoinHandle};
use std::time::Duration;
use voiceinput_core_rs::memory::{MemoryBudgetGuard, MemoryPressureLevel};
use windows::Win32::Foundation::{CloseHandle, WAIT_OBJECT_0};
use windows::Win32::System::Memory::{
    CreateMemoryResourceNotification, LowMemoryResourceNotification,
};
use windows::Win32::System::ProcessStatus::{K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS};
use windows::Win32::System::SystemInformation::{GlobalMemoryStatusEx, MEMORYSTATUSEX};
use windows::Win32::System::Threading::{GetCurrentProcess, WaitForSingleObject};

pub fn current_working_set_mb() -> f64 {
    unsafe {
        let mut pmc = PROCESS_MEMORY_COUNTERS {
            cb: size_of::<PROCESS_MEMORY_COUNTERS>() as u32,
            ..Default::default()
        };
        if K32GetProcessMemoryInfo(GetCurrentProcess(), &mut pmc, pmc.cb).as_bool() {
            pmc.WorkingSetSize as f64 / 1_048_576.0
        } else {
            0.0
        }
    }
}

pub fn total_physical_memory_bytes() -> u64 {
    unsafe {
        let mut ms = MEMORYSTATUSEX {
            dwLength: size_of::<MEMORYSTATUSEX>() as u32,
            ..Default::default()
        };
        if GlobalMemoryStatusEx(&mut ms).is_ok() {
            ms.ullTotalPhys
        } else {
            8 * 1024 * 1024 * 1024
        }
    }
}

pub fn sample_system_memory_pressure() -> MemoryPressureLevel {
    unsafe {
        let mut ms = MEMORYSTATUSEX {
            dwLength: size_of::<MEMORYSTATUSEX>() as u32,
            ..Default::default()
        };
        if GlobalMemoryStatusEx(&mut ms).is_err() || ms.ullTotalPhys == 0 {
            return MemoryPressureLevel::Normal;
        }
        let avail_mb = ms.ullAvailPhys / (1024 * 1024);
        let avail_pct = (ms.ullAvailPhys as f64 / ms.ullTotalPhys as f64) * 100.0;
        if avail_pct < 8.0 || avail_mb < 768 {
            MemoryPressureLevel::Critical
        } else if avail_pct < 15.0 || avail_mb < 1536 {
            MemoryPressureLevel::Warning
        } else {
            MemoryPressureLevel::Normal
        }
    }
}

pub struct WindowsMemoryMonitor {
    stop_flag: Arc<AtomicBool>,
    thread: Option<JoinHandle<()>>,
}

impl WindowsMemoryMonitor {
    pub fn start(guard: Arc<MemoryBudgetGuard>) -> Self {
        let stop_flag = Arc::new(AtomicBool::new(false));
        let stop_bg = stop_flag.clone();

        let thread = thread::spawn(move || unsafe {
            let notif = CreateMemoryResourceNotification(LowMemoryResourceNotification).ok();
            let mut last_level = MemoryPressureLevel::Normal;

            while !stop_bg.load(Ordering::SeqCst) {
                let low_event = if let Some(h) = notif {
                    WaitForSingleObject(h, 5_000) == WAIT_OBJECT_0
                } else {
                    thread::sleep(Duration::from_secs(5));
                    false
                };

                let polled = if low_event {
                    MemoryPressureLevel::Critical
                } else {
                    sample_system_memory_pressure()
                };

                if polled != last_level {
                    guard.handle_memory_pressure(polled);
                    last_level = polled;
                }

                let _ = guard.unload_if_idle(Utc::now());
            }

            if let Some(h) = notif {
                let _ = CloseHandle(h);
            }
        });

        Self {
            stop_flag,
            thread: Some(thread),
        }
    }
}

impl Drop for WindowsMemoryMonitor {
    fn drop(&mut self) {
        self.stop_flag.store(true, Ordering::SeqCst);
        if let Some(h) = self.thread.take() {
            let _ = h.join();
        }
    }
}
