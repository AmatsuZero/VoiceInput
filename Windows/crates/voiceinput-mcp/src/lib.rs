//! Local Agent MCP Server (JSON-RPC 2.0, protocol `2025-03-26`) for VoiceInput Windows.
//!
//! Security & privacy invariants:
//! - Default OFF; ZERO TCP/HTTP ports opened.
//! - Transport is a local Windows Named Pipe (`\\.\pipe\voiceinput-mcp`) with protected DACL
//!   `D:P(A;;GA;;;<CURRENT_USER_SID>)`, `FILE_FLAG_FIRST_PIPE_INSTANCE`, and `PIPE_REJECT_REMOTE_CLIENTS`.
//! - `capture_dictation` strictly enforces visible floating `MCP` capsule + tray animation (no silent recording).

pub mod router;
pub mod transport;

pub const MCP_PROTOCOL_VERSION: &str = "2025-03-26";
pub const MCP_SERVER_NAME: &str = "voiceinput-local-mcp";
pub const DEFAULT_WINDOWS_PIPE_NAME: &str = r"\\.\pipe\voiceinput-mcp";
pub const MCP_OFFLINE_ERROR_CODE: i64 = -32001;
