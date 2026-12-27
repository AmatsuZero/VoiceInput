use crate::diagnostics::{DiagnosticsLogger, LogCategory, LogLevel};
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::sync::{Arc, Mutex};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub enum MemoryTier {
    #[serde(rename = "onnx-light-8gb")]
    Light8GB,
    #[serde(rename = "onnx-high-16gb")]
    High16GBPlus,
}

impl MemoryTier {
    pub fn as_str(&self) -> &'static str {
        match self {
            MemoryTier::Light8GB => "onnx-light-8gb",
            MemoryTier::High16GBPlus => "onnx-high-16gb",
        }
    }

    pub fn max_incremental_budget_mb(&self) -> usize {
        match self {
            MemoryTier::Light8GB => 1024,
            MemoryTier::High16GBPlus => 2560,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum MemoryPressureLevel {
    Normal,
    Warning,
    Critical,
}

impl MemoryPressureLevel {
    pub fn as_str(&self) -> &'static str {
        match self {
            MemoryPressureLevel::Normal => "normal",
            MemoryPressureLevel::Warning => "warning",
            MemoryPressureLevel::Critical => "critical",
        }
    }
}

pub type UnloadHandler = Arc<dyn Fn() + Send + Sync>;
pub type FootprintProbe = Arc<dyn Fn() -> f64 + Send + Sync>;

struct GuardInner {
    pressure_level: MemoryPressureLevel,
    idle_unload_seconds: f64,
    last_activity_at: DateTime<Utc>,
    unload_handlers: Vec<UnloadHandler>,
}

/// Platform-agnostic memory tiering, idle auto-unloader, and pressure downgrader.
/// Platform shells (e.g. Windows `GetProcessMemoryInfo` / `CreateMemoryResourceNotification`)
/// inject their native footprint probe and drive `handle_memory_pressure`.
pub struct MemoryBudgetGuard {
    pub physical_memory_bytes: u64,
    pub recommended_tier: MemoryTier,
    logger: Option<Arc<DiagnosticsLogger>>,
    footprint_probe: FootprintProbe,
    inner: Mutex<GuardInner>,
}

impl MemoryBudgetGuard {
    pub fn new(
        physical_memory_bytes: u64,
        idle_unload_seconds: f64,
        logger: Option<Arc<DiagnosticsLogger>>,
        footprint_probe: Option<FootprintProbe>,
    ) -> Self {
        let gb = physical_memory_bytes as f64 / 1_073_741_824.0;
        let recommended_tier = if gb >= 14.0 {
            MemoryTier::High16GBPlus
        } else {
            MemoryTier::Light8GB
        };
        Self {
            physical_memory_bytes,
            recommended_tier,
            logger,
            footprint_probe: footprint_probe.unwrap_or_else(|| Arc::new(|| 0.0)),
            inner: Mutex::new(GuardInner {
                pressure_level: MemoryPressureLevel::Normal,
                idle_unload_seconds: idle_unload_seconds.max(0.0),
                last_activity_at: Utc::now(),
                unload_handlers: Vec::new(),
            }),
        }
    }

    pub fn pressure_level(&self) -> MemoryPressureLevel {
        self.inner.lock().expect("lock").pressure_level
    }

    pub fn should_downgrade_polisher_to_rule_based(&self) -> bool {
        self.pressure_level() != MemoryPressureLevel::Normal
    }

    pub fn current_process_footprint_mb(&self) -> f64 {
        (self.footprint_probe)()
    }

    pub fn register_unload_handler(&self, handler: UnloadHandler) {
        self.inner.lock().expect("lock").unload_handlers.push(handler);
    }

    pub fn record_activity(&self) {
        self.inner.lock().expect("lock").last_activity_at = Utc::now();
    }

    pub fn set_idle_unload_seconds(&self, seconds: f64) {
        self.inner.lock().expect("lock").idle_unload_seconds = seconds.max(0.0);
    }

    /// Invoked by Windows `LowMemoryResourceNotification` monitor or deterministic unit tests.
    pub fn handle_memory_pressure(&self, level: MemoryPressureLevel) {
        let handlers = {
            let mut g = self.inner.lock().expect("lock");
            g.pressure_level = level;
            g.unload_handlers.clone()
        };

        if let Some(ref logger) = self.logger {
            let mut meta = BTreeMap::new();
            meta.insert("level".to_string(), level.as_str().to_string());
            meta.insert("rss_mb".to_string(), format!("{:.1}", self.current_process_footprint_mb()));
            logger.log(
                if level == MemoryPressureLevel::Normal {
                    LogLevel::Info
                } else {
                    LogLevel::Warning
                },
                LogCategory::Memory,
                "Memory pressure level changed",
                None,
                meta,
            );
        }

        if level != MemoryPressureLevel::Normal {
            for handler in handlers {
                handler();
            }
        }
    }

    /// Checks whether idle timeout has elapsed and unloads models if needed.
    pub fn unload_if_idle(&self, now: DateTime<Utc>) -> bool {
        let (timeout, elapsed_secs, handlers) = {
            let g = self.inner.lock().expect("lock");
            let elapsed = (now - g.last_activity_at).num_milliseconds() as f64 / 1000.0;
            (g.idle_unload_seconds, elapsed, g.unload_handlers.clone())
        };

        if timeout <= 0.0 || elapsed_secs < timeout {
            return false;
        }

        if let Some(ref logger) = self.logger {
            let mut meta = BTreeMap::new();
            meta.insert("idle_sec".to_string(), format!("{}", elapsed_secs as i64));
            meta.insert(
                "rss_mb_before".to_string(),
                format!("{:.1}", self.current_process_footprint_mb()),
            );
            logger.log(
                LogLevel::Info,
                LogCategory::Memory,
                "Idle timeout reached; unloading local models",
                None,
                meta,
            );
        }

        for handler in handlers {
            handler();
        }
        true
    }

    pub fn force_unload_all(&self) {
        let handlers = self.inner.lock().expect("lock").unload_handlers.clone();
        for handler in handlers {
            handler();
        }
    }
}
