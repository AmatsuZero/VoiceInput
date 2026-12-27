use std::path::PathBuf;

fn main() {
    let manifest_dir = PathBuf::from(std::env::var("CARGO_MANIFEST_DIR").expect("CARGO_MANIFEST_DIR"));
    let crnnoise_dir = manifest_dir.join("../../../Packages/VoiceInputCore/Sources/CRNNoise");

    let c_src = crnnoise_dir.join("vi_denoiser.c");
    let include_dir = crnnoise_dir.join("include");
    assert!(
        c_src.exists(),
        "Failed to locate shared CRNNoise source at {}",
        c_src.display()
    );

    println!("cargo:rerun-if-changed={}", c_src.display());
    println!("cargo:rerun-if-changed={}", include_dir.join("vi_denoiser.h").display());

    let mut build = cc::Build::new();
    build.file(&c_src).include(&include_dir);

    if cfg!(target_env = "msvc") {
        build.flag_if_supported("/O2");
    } else {
        build.flag_if_supported("-std=c99").flag_if_supported("-O3");
    }

    build.compile("vi_denoiser");
}
