use crate::contract::{CoreResult, DictionaryEntry, PolishMode, TextPolisher};
use crate::diagnostics::{DiagnosticsLogger, LogCategory, LogLevel};
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::fs;
use std::path::Path;
use std::sync::{Arc, OnceLock};
use uuid::Uuid;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PolishPromptSpec {
    pub display_name: String,
    pub description: String,
    #[serde(rename = "useLLM")]
    pub use_llm: bool,
    pub temperature: Option<f64>,
    pub max_tokens_ratio: Option<f64>,
    pub system_prompt: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct PolishPromptCatalog {
    pub version: String,
    pub modes: HashMap<String, PolishPromptSpec>,
}

impl PolishPromptCatalog {
    pub fn load_from_path(path: &Path) -> CoreResult<Self> {
        let data = fs::read_to_string(path)?;
        let parsed: Self = serde_json::from_str(&data)
            .map_err(|e| crate::contract::CoreError::InvalidArgument(e.to_string()))?;
        Ok(parsed)
    }

    pub fn spec(&self, mode: PolishMode) -> Option<&PolishPromptSpec> {
        self.modes.get(mode.as_str())
    }

    pub fn builtin_default() -> Self {
        let json = include_str!("../../../../Resources/Prompts/polish-modes.json");
        serde_json::from_str(json).expect("Embedded Resources/Prompts/polish-modes.json must be valid JSON")
    }
}

/// Applies canonical personal-dictionary term normalization (e.g. aliases -> "VoiceInput", "ONNX").
#[derive(Debug, Default, Clone)]
pub struct PersonalDictionaryApplier;

impl PersonalDictionaryApplier {
    pub fn new() -> Self {
        Self
    }

    pub fn apply(&self, text: &str, entries: &[DictionaryEntry]) -> String {
        if text.is_empty() || entries.is_empty() {
            return text.to_string();
        }
        let mut result = text.to_string();
        for entry in entries.iter().filter(|e| e.deleted_at.is_none()) {
            let canonical = entry.term.trim();
            if canonical.is_empty() {
                continue;
            }
            for raw_alias in &entry.aliases {
                let alias = raw_alias.trim();
                if alias.is_empty() || alias == canonical {
                    continue;
                }
                if alias.is_ascii() {
                    let pattern = format!(r"(?i)\b{}\b", regex::escape(alias));
                    if let Ok(re) = Regex::new(&pattern) {
                        result = re.replace_all(&result, regex::NoExpand(canonical)).into_owned();
                    }
                } else {
                    result = result.replace(alias, canonical);
                }
            }
        }
        result
    }
}

fn is_han(c: char) -> bool {
    matches!(c as u32,
        0x4E00..=0x9FFF |
        0x3400..=0x4DBF |
        0x20000..=0x2A6DF |
        0x2A700..=0x2B73F |
        0x2B740..=0x2B81F |
        0x2B820..=0x2CEAF |
        0xF900..=0xFAFF
    )
}

/// Zero-memory, sub-millisecond deterministic fallback polisher matching macOS `rule-based-v1`.
#[derive(Debug, Default, Clone)]
pub struct RuleBasedPolisher;

impl RuleBasedPolisher {
    pub const ID: &'static str = "rule-based-v1";

    pub fn new() -> Self {
        Self
    }

    fn normalize_whitespace_and_mixed_spacing(input: &str) -> String {
        static RE_WS: OnceLock<Regex> = OnceLock::new();
        static RE_HAN_ASCII: OnceLock<Regex> = OnceLock::new();
        static RE_ASCII_HAN: OnceLock<Regex> = OnceLock::new();

        let ws = RE_WS.get_or_init(|| Regex::new(r"\s+").unwrap());
        let han_ascii = RE_HAN_ASCII.get_or_init(|| Regex::new(r"(\p{Han})([A-Za-z0-9])").unwrap());
        let ascii_han = RE_ASCII_HAN.get_or_init(|| Regex::new(r"([A-Za-z0-9])(\p{Han})").unwrap());

        let s = ws.replace_all(input, " ");
        let s = han_ascii.replace_all(&s, "$1 $2");
        let s = ascii_han.replace_all(&s, "$1 $2");
        s.trim().to_string()
    }

    fn strip_leading_and_pause_fillers(input: &str) -> String {
        static RE_LEADING: OnceLock<Regex> = OnceLock::new();
        static RE_MID: OnceLock<Regex> = OnceLock::new();

        let leading = RE_LEADING.get_or_init(|| {
            Regex::new(r"^(?:(?:嗯+|呃+|啊+|那个|就是说|然后呢|其实吧)[，,、。\s]*)+").unwrap()
        });
        let mid = RE_MID.get_or_init(|| {
            Regex::new(r"([，,。！？])(?:嗯+|呃+|啊+|那个|就是说)[，,、。\s]*").unwrap()
        });

        let s = leading.replace_all(input, "");
        let s = mid.replace_all(&s, "$1");
        s.trim().to_string()
    }

    fn resolve_simple_self_corrections(input: &str) -> String {
        static RE_SELF_CORRECT: OnceLock<Regex> = OnceLock::new();
        let re = RE_SELF_CORRECT.get_or_init(|| {
            Regex::new(r"[^，,。！？；]{1,8}[，,\s]*(?:哦|啊)?(?:不对|不是|说错了)[，,\s]*(?:改|是|换成)?")
                .unwrap()
        });
        re.replace_all(input, "").into_owned()
    }

    fn collapse_immediate_chinese_stutters(input: &str) -> String {
        let chars: Vec<char> = input.chars().collect();
        let mut out = String::with_capacity(input.len());
        let mut i = 0usize;
        while i < chars.len() {
            if i + 3 < chars.len()
                && is_han(chars[i])
                && is_han(chars[i + 1])
                && chars[i] == chars[i + 2]
                && chars[i + 1] == chars[i + 3]
            {
                let a = chars[i];
                let b = chars[i + 1];
                out.push(a);
                out.push(b);
                i += 2;
                while i + 1 < chars.len() && chars[i] == a && chars[i + 1] == b {
                    i += 2;
                }
            } else {
                out.push(chars[i]);
                i += 1;
            }
        }
        out
    }

    fn tidy_chinese_punctuation(input: &str) -> String {
        static RE_COMMA: OnceLock<Regex> = OnceLock::new();
        static RE_DUP_COMMA: OnceLock<Regex> = OnceLock::new();
        static RE_LEAD_PUNCT: OnceLock<Regex> = OnceLock::new();

        let comma = RE_COMMA.get_or_init(|| Regex::new(r"(\p{Han}),").unwrap());
        let dup = RE_DUP_COMMA.get_or_init(|| Regex::new(r"[，,]{2,}").unwrap());
        let lead = RE_LEAD_PUNCT.get_or_init(|| Regex::new(r"^[，,、；;\s]+").unwrap());

        let s = comma.replace_all(input, "$1，");
        let s = dup.replace_all(&s, "，");
        let s = lead.replace_all(&s, "");
        s.trim().to_string()
    }

    fn ensure_terminal_punctuation_if_sentence(input: &str) -> String {
        if input.chars().count() < 8 {
            return input.to_string();
        }
        if let Some(last) = input.chars().last() {
            if matches!(last, '。' | '！' | '？' | '.' | '!' | '?') {
                return input.to_string();
            }
        }
        if input.chars().any(is_han) {
            format!("{}。", input)
        } else {
            input.to_string()
        }
    }
}

impl TextPolisher for RuleBasedPolisher {
    fn polisher_id(&self) -> &str {
        Self::ID
    }

    fn polish(&self, raw_text: &str, mode: PolishMode, _domain_terms: &[String]) -> CoreResult<String> {
        let trimmed = raw_text.trim();
        if trimmed.is_empty() {
            return Ok(String::new());
        }

        let mut text = Self::normalize_whitespace_and_mixed_spacing(trimmed);
        match mode {
            PolishMode::Raw => Ok(text),
            PolishMode::LightCleanup => {
                text = Self::strip_leading_and_pause_fillers(&text);
                text = Self::collapse_immediate_chinese_stutters(&text);
                text = Self::tidy_chinese_punctuation(&text);
                Ok(text)
            }
            PolishMode::Written => {
                text = Self::strip_leading_and_pause_fillers(&text);
                text = Self::resolve_simple_self_corrections(&text);
                text = Self::collapse_immediate_chinese_stutters(&text);
                text = Self::tidy_chinese_punctuation(&text);
                text = Self::ensure_terminal_punctuation_if_sentence(&text);
                Ok(text)
            }
        }
    }

    fn unload_if_possible(&self) {}
}

/// Orchestrates polishing with automatic pressure/error fallback to `RuleBasedPolisher`
/// plus personal dictionary enforcement.
#[derive(Clone)]
pub struct PostProcessingPipeline {
    pub primary_polisher: Arc<dyn TextPolisher>,
    pub fallback_polisher: RuleBasedPolisher,
    pub dictionary_applier: PersonalDictionaryApplier,
}

impl Default for PostProcessingPipeline {
    fn default() -> Self {
        Self::new(Arc::new(RuleBasedPolisher::new()))
    }
}

impl PostProcessingPipeline {
    pub fn new(primary_polisher: Arc<dyn TextPolisher>) -> Self {
        Self {
            primary_polisher,
            fallback_polisher: RuleBasedPolisher::new(),
            dictionary_applier: PersonalDictionaryApplier::new(),
        }
    }

    pub fn process(
        &self,
        raw_text: &str,
        mode: PolishMode,
        dictionary: &[DictionaryEntry],
        force_fallback: bool,
        logger: Option<&DiagnosticsLogger>,
        session_id: Option<Uuid>,
    ) -> (String, String) {
        let domain_terms: Vec<String> = dictionary
            .iter()
            .filter(|e| e.deleted_at.is_none())
            .map(|e| e.term.clone())
            .collect();

        let use_fallback = force_fallback || mode == PolishMode::Raw;
        let active_id = if use_fallback {
            self.fallback_polisher.polisher_id().to_string()
        } else {
            self.primary_polisher.polisher_id().to_string()
        };

        let attempt = if use_fallback {
            self.fallback_polisher.polish(raw_text, mode, &domain_terms)
        } else {
            self.primary_polisher.polish(raw_text, mode, &domain_terms)
        };

        let raw_chars = raw_text.chars().count();
        let max_allowed_chars = (40usize).max(((raw_chars as f64) * 2.2) as usize + 20);

        let (polished, used_polisher_id) = match attempt {
            Ok(candidate) => {
                let trimmed = candidate.trim().to_string();
                if trimmed.is_empty() || trimmed.chars().count() > max_allowed_chars {
                    if let Some(log) = logger {
                        log.log(
                            LogLevel::Warning,
                            LogCategory::Polish,
                            "Primary polisher output failed sanity guard; downgrading to rule-based",
                            session_id,
                            [("polisher".to_string(), active_id.clone())].into_iter().collect(),
                        );
                    }
                    let fb = self
                        .fallback_polisher
                        .polish(raw_text, mode, &domain_terms)
                        .unwrap_or_else(|_| raw_text.to_string());
                    (fb, self.fallback_polisher.polisher_id().to_string())
                } else {
                    (trimmed, active_id)
                }
            }
            Err(err) => {
                if let Some(log) = logger {
                    log.log(
                        LogLevel::Warning,
                        LogCategory::Polish,
                        "Primary polisher failed; downgraded to rule-based",
                        session_id,
                        [
                            ("polisher".to_string(), active_id.clone()),
                            ("error".to_string(), err.to_string()),
                        ]
                        .into_iter()
                        .collect(),
                    );
                }
                let fb = self
                    .fallback_polisher
                    .polish(raw_text, mode, &domain_terms)
                    .unwrap_or_else(|_| raw_text.to_string());
                (fb, self.fallback_polisher.polisher_id().to_string())
            }
        };

        let normalized = self.dictionary_applier.apply(&polished, dictionary);
        (normalized, used_polisher_id)
    }
}
