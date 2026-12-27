use crate::{
    compute_file_sha256_hex,
    sensevoice_features::{MEL_BINS, extract_features},
};
use std::ffi::{CStr, c_char, c_int, c_void};
use std::path::Path;
use std::ptr::NonNull;
use voiceinput_core_rs::contract::{CoreError, CoreResult};

pub(crate) const SENSEVOICE_ID: &str = "onnx-sensevoice-small-int8";
#[cfg(windows)]
pub(crate) const RUNTIME_HASH: &str =
    "4cb41e89b8bf30578e1dd95e9c40292d61974a4bfcd666409302c4f0c5aa8ce0";
pub(crate) const TOKENS_HASH: &str =
    "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc";

const SAMPLE_RATE: usize = 16_000;
const CHUNK_SAMPLES: usize = SAMPLE_RATE * 30;

#[cfg(windows)]
type PathChar = u16;
#[cfg(not(windows))]
type PathChar = c_char;

extern "C" {
    fn vi_ort_open(runtime: *const PathChar, model: *const PathChar) -> *mut c_void;
    fn vi_ort_close(session: *mut c_void);
    fn vi_ort_metadata(
        session: *mut c_void,
        key: *const c_char,
        output: *mut c_char,
        capacity: usize,
    ) -> c_int;
    fn vi_ort_run(
        session: *mut c_void,
        features: *mut f32,
        frames: i32,
        dimension: i32,
        language: i32,
        text_norm: i32,
        vocab: i32,
        ids: *mut i32,
        ids_capacity: usize,
    ) -> i32;
}

fn behavior_error(message: &str) -> CoreError {
    CoreError::AsrFailed(message.into())
}

pub(crate) fn verify_asset(path: &Path, expected: &str, name: &str) -> CoreResult<()> {
    let actual = compute_file_sha256_hex(path).map_err(|_| {
        behavior_error(&format!(
            "Unable to read the local SenseVoice {name}; reinstall the CPU pack"
        ))
    })?;
    if actual != expected {
        return Err(behavior_error(&format!(
            "SenseVoice {name} failed verification; reinstall the CPU pack"
        )));
    }
    Ok(())
}

fn native_path(path: &Path) -> CoreResult<Vec<PathChar>> {
    let path = path
        .canonicalize()
        .map_err(|_| behavior_error("Local ONNX asset path is unavailable"))?;
    #[cfg(windows)]
    let mut encoded: Vec<_> = {
        use std::os::windows::ffi::OsStrExt;
        path.as_os_str().encode_wide().collect()
    };
    #[cfg(not(windows))]
    let mut encoded: Vec<_> = {
        use std::os::unix::ffi::OsStrExt;
        path.as_os_str()
            .as_bytes()
            .iter()
            .map(|byte| *byte as c_char)
            .collect()
    };
    if encoded.contains(&0) {
        return Err(behavior_error("Local ONNX asset path contains a NUL"));
    }
    encoded.push(0);
    Ok(encoded)
}

struct Runtime(NonNull<c_void>);

// SAFETY: The bridge owns native resources and all Rust calls to a session are
// serialized by the engine mutex. ONNX Runtime sessions have no thread affinity.
unsafe impl Send for Runtime {}

impl Drop for Runtime {
    fn drop(&mut self) {
        // SAFETY: This is the unique owning handle from vi_ort_open.
        unsafe { vi_ort_close(self.0.as_ptr()) };
    }
}

impl Runtime {
    fn open(runtime: &Path, model: &Path) -> CoreResult<Self> {
        let runtime_path = native_path(runtime)?;
        let model_path = native_path(model)?;
        // SAFETY: Both NUL-terminated paths are in the native platform encoding.
        let handle = unsafe { vi_ort_open(runtime_path.as_ptr(), model_path.as_ptr()) };
        NonNull::new(handle)
            .map(Self)
            .ok_or_else(|| behavior_error("Unable to initialize the SenseVoice ONNX CPU session"))
    }

    fn metadata(&self, key: &CStr) -> CoreResult<String> {
        let mut output = vec![0u8; 16_384];
        // SAFETY: The runtime is alive and output is writable for its given length.
        let found = unsafe {
            vi_ort_metadata(
                self.0.as_ptr(),
                key.as_ptr(),
                output.as_mut_ptr().cast(),
                output.len(),
            )
        };
        if found != 1 {
            return Err(behavior_error("SenseVoice model metadata is incomplete"));
        }
        CStr::from_bytes_until_nul(&output)
            .ok()
            .and_then(|value| value.to_str().ok())
            .map(str::to_owned)
            .ok_or_else(|| behavior_error("SenseVoice model metadata is invalid"))
    }

    fn number<T: std::str::FromStr>(&self, key: &CStr) -> CoreResult<T> {
        self.metadata(key)?
            .parse()
            .map_err(|_| behavior_error("SenseVoice model metadata contains an invalid number"))
    }

    fn floats(&self, key: &CStr) -> CoreResult<Vec<f32>> {
        self.metadata(key)?
            .split(',')
            .map(|value| {
                value
                    .parse::<f32>()
                    .ok()
                    .filter(|number| number.is_finite())
                    .ok_or_else(|| {
                        behavior_error("SenseVoice model feature normalization is invalid")
                    })
            })
            .collect()
    }
}

pub(crate) struct SenseVoiceSession {
    runtime: Runtime,
    window_size: usize,
    window_shift: usize,
    neg_mean: Vec<f32>,
    inv_stddev: Vec<f32>,
    blank_id: i32,
    language: i32,
    text_norm: i32,
    tokens: Vec<String>,
}

impl SenseVoiceSession {
    pub(crate) fn open(runtime_path: &Path, model: &Path, tokens: &Path) -> CoreResult<Self> {
        let runtime = Runtime::open(runtime_path, model)?;
        let window_size = runtime.number(c"lfr_window_size")?;
        let window_shift = runtime.number(c"lfr_window_shift")?;
        let neg_mean = runtime.floats(c"neg_mean")?;
        let inv_stddev = runtime.floats(c"inv_stddev")?;
        let vocab: usize = runtime.number(c"vocab_size")?;
        let tokens = std::fs::read_to_string(tokens)
            .map_err(|_| behavior_error("Unable to read the SenseVoice token table"))?;
        let tokens = read_tokens(&tokens)?;
        if runtime.metadata(c"model_type")? != "sense_voice_ctc"
            || runtime.number::<u8>(c"normalize_samples")? != 0
            || window_size != 7
            || window_shift != 6
            || neg_mean.len() != MEL_BINS * window_size
            || inv_stddev.len() != neg_mean.len()
            || vocab != tokens.len()
            || vocab == 0
            || vocab > i32::MAX as usize
        {
            return Err(behavior_error("Unsupported SenseVoice model configuration"));
        }
        Ok(Self {
            blank_id: 0,
            language: runtime.number(c"lang_auto")?,
            text_norm: runtime.number(c"without_itn")?,
            runtime,
            window_size,
            window_shift,
            neg_mean,
            inv_stddev,
            tokens,
        })
    }

    pub(crate) fn transcribe(&self, pcm: &[i16]) -> CoreResult<String> {
        let mut result = String::new();
        for chunk in pcm.chunks(CHUNK_SAMPLES) {
            let mut features = extract_features(
                chunk,
                self.window_size,
                self.window_shift,
                &self.neg_mean,
                &self.inv_stddev,
            );
            if features.is_empty() {
                continue;
            }
            let dimension = MEL_BINS * self.window_size;
            let frames = features.len() / dimension;
            let mut ids = vec![0i32; frames + 4];
            // SAFETY: The model shape and token count were verified at initialization.
            // Both buffers are owned for the entire synchronous inference call.
            let count = unsafe {
                vi_ort_run(
                    self.runtime.0.as_ptr(),
                    features.as_mut_ptr(),
                    frames as i32,
                    dimension as i32,
                    self.language,
                    self.text_norm,
                    self.tokens.len() as i32,
                    ids.as_mut_ptr(),
                    ids.len(),
                )
            };
            if count != ids.len() as i32 {
                return Err(behavior_error("SenseVoice CPU inference failed"));
            }
            let chunk_result = decode_ctc(&ids, self.blank_id, &self.tokens);
            if !chunk_result.is_empty() {
                if !result.is_empty() {
                    result.push(' ');
                }
                result.push_str(&chunk_result);
            }
        }
        Ok(result)
    }
}

fn read_tokens(contents: &str) -> CoreResult<Vec<String>> {
    let mut tokens = Vec::new();
    for line in contents.lines() {
        let (piece, id) = line
            .rsplit_once(' ')
            .ok_or_else(|| behavior_error("Invalid SenseVoice token table"))?;
        if id.parse::<usize>() != Ok(tokens.len()) {
            return Err(behavior_error("Invalid SenseVoice token order"));
        }
        tokens.push(piece.replace('▁', " "));
    }
    Ok(tokens)
}

fn decode_ctc(ids: &[i32], blank_id: i32, tokens: &[String]) -> String {
    let mut previous = blank_id;
    let mut emitted = 0;
    let mut text = String::new();
    for &id in ids {
        if id != previous && id != blank_id {
            // SenseVoice puts language, emotion, event and ITN in the first four emissions.
            if emitted >= 4 {
                text.push_str(&tokens[id as usize]);
            }
            emitted += 1;
        }
        previous = id;
    }
    text.trim().to_owned()
}
