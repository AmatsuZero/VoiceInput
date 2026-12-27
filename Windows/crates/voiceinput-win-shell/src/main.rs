#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "console")]

mod config;
#[cfg(windows)]
mod audio_wasapi;
#[cfg(windows)]
mod hotkey;
#[cfg(windows)]
mod memory_monitor;
#[cfg(windows)]
mod text_injector;
#[cfg(windows)]
mod ui_d2d;
#[cfg(windows)]
mod win_app;

use std::env;
use std::path::PathBuf;
use voiceinput_core_rs::CORE_VERSION;

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();

    if args.iter().any(|a| a == "--version" || a == "-V") {
        println!("VoiceInput Windows {}", CORE_VERSION);
        return;
    }

    if let Some(pos) = args.iter().position(|a| a == "--render-screenshots") {
        let out_dir = args
            .get(pos + 1)
            .map(PathBuf::from)
            .unwrap_or_else(|| PathBuf::from("artifacts/screenshots"));
        #[cfg(windows)]
        {
            match ui_d2d::render_screenshots_headless(&out_dir) {
                Ok(files) => {
                    for f in &files {
                        println!("Rendered Direct2D screenshot: {}", f);
                    }
                    println!("Total Direct2D screenshots rendered: {}", files.len());
                    return;
                }
                Err(err) => {
                    eprintln!("Screenshot rendering failed: {}", err);
                    std::process::exit(1);
                }
            }
        }
        #[cfg(not(windows))]
        {
            eprintln!(
                "--render-screenshots requires Windows Direct2D/DirectWrite (requested output: {})",
                out_dir.display()
            );
            std::process::exit(1);
        }
    }

    #[cfg(windows)]
    {
        if let Err(err) = win_app::run_native_windows_app() {
            eprintln!("VoiceInput Windows error: {}", err);
            std::process::exit(1);
        }
    }

    #[cfg(not(windows))]
    {
        println!(
            "VoiceInput Windows native shell ({}) compiles cross-platform; run on Windows 10/11 to launch Win32 UI.",
            CORE_VERSION
        );
    }
}
