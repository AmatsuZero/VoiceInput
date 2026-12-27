use sha2::{Digest, Sha256};
use std::path::PathBuf;
use std::sync::Arc;
use tempfile::tempdir;
use voiceinput_core_rs::audio::WavSpillWriter;
use voiceinput_core_rs::contract::{AsrEngine, NoopSyncAdapter, PolishMode};
use voiceinput_core_rs::coordinator::SessionCoordinator;
use voiceinput_core_rs::diagnostics::DiagnosticsLogger;
use voiceinput_core_rs::memory::MemoryBudgetGuard;
use voiceinput_core_rs::pipeline::PostProcessingPipeline;
use voiceinput_core_rs::storage::SqliteHistoryStore;
use voiceinput_onnx::{
    ModelRegistry, OnnxAsrEngine, WindowsManifestSection, WindowsOfflineSpeechEngine,
};

#[test]
#[ignore = "requires the verified SenseVoice CPU pack and public WAV fixtures"]
fn sensevoice_wav_transcription() {
    let root = PathBuf::from(std::env::var_os("VOICEINPUT_ASR_TEST_ROOT").expect("test pack root"));
    let registry = ModelRegistry::new(root.clone(), WindowsManifestSection::load_embedded());
    let engine = Arc::new(OnnxAsrEngine::from_registry(&registry));
    let temp = tempdir().expect("local test storage");
    let logger = Arc::new(DiagnosticsLogger::new(None, 1024, 1, 32));
    let coordinator = SessionCoordinator::with_defaults(
        Arc::new(WindowsOfflineSpeechEngine::new()),
        PostProcessingPipeline::default(),
        Arc::new(SqliteHistoryStore::open(
            temp.path().join("history.sqlite3"),
            None,
            "sensevoice-ci".to_string(),
        )),
        Arc::new(MemoryBudgetGuard::new(
            8 * 1024 * 1024 * 1024,
            300.0,
            None,
            None,
        )),
        Arc::new(NoopSyncAdapter),
        logger,
        None,
    )
    .with_file_asr_engine(engine.clone());
    let fixtures = [
        (
            "zh.wav",
            "b24d17ea592c7155b1192985145f764d86693784f3b20983a2d3eb271a2e8e3f",
        ),
        (
            "en.wav",
            "c54bb5348f3f36afd84475955f195ef31754eec713a196181a945ee710abd038",
        ),
    ];
    for (file, expected) in fixtures {
        let wav = root.join(file);
        let pcm = WavSpillWriter::read_pcm16_16k_mono(&wav).expect("read WAV fixture");
        let direct = engine
            .transcribe(&pcm, 16_000)
            .expect("native SenseVoice inference");
        assert_eq!(
            hex::encode(Sha256::digest(direct.text.as_bytes())),
            expected,
            "{file} native result"
        );
        let result = coordinator
            .transcribe_audio_file(&wav, Some(PolishMode::Raw))
            .expect("VoiceInput WAV transcription");
        assert_eq!(result.engine_id, engine.engine_id());
        assert!(
            !result.raw_text.trim().is_empty(),
            "{file} coordinator returned empty text"
        );
        assert_eq!(
            hex::encode(Sha256::digest(result.raw_text.as_bytes())),
            expected,
            "{file} coordinator result"
        );
    }
    assert!(engine.is_session_loaded());
    engine.unload_if_possible();
    assert!(!engine.is_session_loaded());
    assert_eq!(engine.unload_count(), 1);

    let unavailable = OnnxAsrEngine::new(temp.path().join("missing"), temp.path().to_owned());
    assert!(unavailable.transcribe(&[100; 4_000], 16_000).is_err());
    assert!(!unavailable.is_session_loaded());

    let corrupt_dir = temp.path().join("corrupt");
    std::fs::create_dir(&corrupt_dir).expect("create corrupt fixture directory");
    std::fs::write(corrupt_dir.join("model.int8.onnx"), b"invalid ONNX model")
        .expect("create corrupt model");
    let corrupt = OnnxAsrEngine::new(corrupt_dir, temp.path().to_owned());
    let Err(error) = corrupt.transcribe(&[100; 4_000], 16_000) else {
        panic!("corrupt asset unexpectedly accepted");
    };
    assert!(error.to_string().contains("failed verification"));
    assert!(!corrupt.is_session_loaded());
}
