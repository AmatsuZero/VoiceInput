# Capability Spec: Universal App Control Hub & Policy Engine

## ADDED Requirements

### Requirement: Dual-Entry Option-1 MCP Separation
The system MUST evolve `voiceinput-bridge` into the unified external-application control MCP (`voiceinput-control`, backward-compatible with `voiceinput-browser`) while keeping `MCPBridge` (`voiceinput-mcp`) completely independent and unmodified for VoiceInput's own dictation, glossary, and history capabilities.

#### Scenario: Existing browser client upgrades seamlessly
- **GIVEN** an AI client configured with `"voiceinput-browser"` pointing to `/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge mcp-stdio`
- **WHEN** the client connects after upgrading `VoiceInput.app`
- **THEN** all 15 `browser_*` tools plus `browser_session_start` / `browser_session_end` MUST remain registered with identical names and input schemas
- **AND** the 6 `app_*` control-plane tools MUST also be available on the same MCP session.

### Requirement: Unified App Control-Plane & Static Client Fallback
The Hub MUST expose `app_list`, `app_session_start`, `app_get_context`, `app_call_tool`, `app_session_end`, and `app_rollback` on every MCP session, plus namespaced allowlisted tools `<app_id>__<tool_name>` capped at a soft limit of 40 static tools.

#### Scenario: Desktop AI client does not refresh tools on `notifications/tools/list_changed`
- **GIVEN** a desktop AI client that caches `tools/list` at startup and ignores `notifications/tools/list_changed`
- **WHEN** it calls `app_session_start({ app_id: "blender", goal: "...", client_name: "DoubaoWork" })` and then invokes `app_call_tool({ session_id, app_id: "blender", tool_name: "get_scene_info", arguments: {}, intent: "..." })`
- **THEN** Hub MUST route the call through the exact same Per-App allowlist, safety gate, and audit pipeline as `<app_id>__<tool_name>` and return the structured tool result.

### Requirement: Strict Single-App Scope Lock in v1
A single active task lease MUST lock onto exactly one `targetAppId` for its entire lifetime.

#### Scenario: Agent attempts cross-app tool call during an active Blender session
- **GIVEN** an active task lease locked to `targetAppId = "blender"`
- **WHEN** the agent invokes `browser_click` or `app_call_tool({ app_id: "photoshop", ... })`
- **THEN** Hub MUST reject the call without dispatching it to any driver and return coded error `APP_OUT_OF_SCOPE`.

### Requirement: Per-App Allowlist, Forced Env Injection & Independent Destructive Script Pre-Check
External MCP drivers MUST apply Deny-by-Default tool allowlists, force-inject policy `envOverrides`, and independently pre-check destructive script operations even when downstream safe mode is active.

#### Scenario: Non-allowlisted tool blocked at both `tools/list` and `tools/call`
- **GIVEN** Blender policy `allowedTools` excludes cloud generation tools (e.g., `generate_hyper3d_model_via_text`)
- **WHEN** a client requests `tools/list` or attempts to invoke that tool via `app_call_tool`
- **THEN** the tool MUST NOT appear in `tools/list` and direct invocation MUST return `TOOL_BLOCKED_BY_POLICY`.

#### Scenario: Destructive Blender script requires Way-A confirmation despite safe mode
- **GIVEN** `BLENDER_MCP_SAFE_MODE=1` is active on the downstream Blender MCP
- **WHEN** the agent submits `execute_blender_code` containing `bpy.ops.wm.save_mainfile()` or `bpy.ops.wm.read_factory_settings()`
- **THEN** Hub's independent pre-check MUST pause execution and display a Way-A approval card in the floating HUD before forwarding the script.

#### Scenario: Downstream MCP lacks safe mode support (Fail-Closed)
- **GIVEN** a downstream Blender MCP version where safe-mode enforcement cannot be verified
- **WHEN** `execute_blender_code` is called
- **THEN** Hub MUST treat every `execute_blender_code` invocation as high-risk and require explicit Way-A approval.

### Requirement: Lazy Downstream MCP Spawning & Idle Process Reaping
Hub MUST NOT spawn downstream stdio MCP servers at daemon startup; it MUST spawn them lazily on demand and terminate idle downstream process groups after 5 minutes of inactivity.

#### Scenario: Idle daemon maintains standby memory budget
- **GIVEN** 3 desktop apps are enabled in settings with no active tasks for > 5 minutes
- **WHEN** the idle reaper runs
- **THEN** all spawned downstream stdio MCP process groups MUST be terminated cleanly and `voiceinput-bridge daemon` RSS MUST remain ≤ 30 MB.

### Requirement: Deterministic ≤ 500 ms Stop & In-Flight Host Operation Guard
Clicking Stop in the HUD MUST terminate Hub orchestration and Agent execution within ≤ 500 ms and block any new tool dispatches, while safely awaiting any already-dispatched synchronous host operation.

#### Scenario: User clicks Stop while a Blender EEVEE render is mid-flight
- **GIVEN** an active task where 1 synchronous host tool call is currently executing on Blender's main thread
- **WHEN** the user clicks Stop
- **THEN** within ≤ 500 ms Hub MUST cancel the root task context, kill the local Agent process group (or return `STOPPED` to an external client), reject any subsequent tool calls, and transition the HUD to `stopping_host_op` (locking new tasks and rollback until the in-flight call returns or a 10 s timeout elapses)
- **AND** once the host settles, Hub MUST unlock the HUD and present the One-Click Rollback action without force-killing Blender.

### Requirement: Codex 0.180+ Sandboxed Config Inheritance & Approval Routing
When launching local Codex CLI in Entry-A sandbox mode, Hub MUST generate an isolated `CODEX_HOME/config.toml` inheriting the user's `model`, `model_provider`, and `model_providers` while stripping unrelated MCP servers and setting `approval_mode = "approve"` per Hub MCP tool.

#### Scenario: User runs custom Codex model provider under proxy
- **GIVEN** `~/.codex/config.toml` configures a custom `model_provider` and `model`
- **WHEN** Entry-A launches a Blender voice task via `CodexAdapter`
- **THEN** the isolated `CODEX_HOME/config.toml` MUST preserve `model` / `model_provider` / `model_providers`, expose only the Hub task MCP server, mark each Hub tool with `approval_mode = "approve"`, and never mutate `~/.codex/config.toml`.
