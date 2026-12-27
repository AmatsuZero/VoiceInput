use serde_json::{json, Value};
use std::env;
use std::io::{self, BufRead, Write};
use voiceinput_mcp::transport::send_single_request;
use voiceinput_mcp::{DEFAULT_WINDOWS_PIPE_NAME, MCP_OFFLINE_ERROR_CODE};

fn resolve_endpoint() -> String {
    let mut args = env::args().skip(1);
    while let Some(arg) = args.next() {
        if arg == "--pipe" || arg == "--socket" {
            if let Some(val) = args.next() {
                return val;
            }
        }
    }
    env::var("VOICEINPUT_MCP_PIPE").unwrap_or_else(|_| DEFAULT_WINDOWS_PIPE_NAME.to_string())
}

fn main() {
    let endpoint = resolve_endpoint();
    let stdin = io::stdin();
    let mut stdout = io::stdout().lock();

    for line_res in stdin.lock().lines() {
        let Ok(line) = line_res else { break };
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }

        match send_single_request(&endpoint, trimmed) {
            Ok(Some(resp)) => {
                let _ = writeln!(stdout, "{}", resp);
                let _ = stdout.flush();
            }
            Ok(None) => {}
            Err(_) => {
                // Extract request `id` if present; ignore notifications without id
                let req_id = serde_json::from_str::<Value>(trimmed)
                    .ok()
                    .and_then(|v| v.get("id").cloned());
                if let Some(id) = req_id {
                    let offline = json!({
                        "jsonrpc": "2.0",
                        "id": id,
                        "error": {
                            "code": MCP_OFFLINE_ERROR_CODE,
                            "message": "VoiceInput is not running or Local MCP Server is disabled in Settings. Open VoiceInput and enable Local MCP Server."
                        }
                    });
                    let _ = writeln!(stdout, "{}", offline);
                    let _ = stdout.flush();
                }
            }
        }
    }
}
