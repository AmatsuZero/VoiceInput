fn main() {
    println!("cargo:rerun-if-changed=native/ort_bridge.c");
    println!("cargo:rerun-if-changed=native/ort/onnxruntime_c_api.h");
    cc::Build::new()
        .file("native/ort_bridge.c")
        .include("native/ort")
        .compile("voiceinput_ort_bridge");
}
