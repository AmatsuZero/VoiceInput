# Capability Spec: Shared VoiceControlUI, Non-Activating HUD & Zero-Config Setup

## ADDED Requirements

### Requirement: Single-Source Shared `Packages/VoiceControlUI/`
`BrowserExtension/src/shared/ui/` MUST be extracted into `@voiceinput/voice-control-ui` (`Packages/VoiceControlUI/`) with a host-agnostic `ControlPanelBridge` and host settings slot so `BrowserExtension`, `VoiceInput.app` `WKWebView` HUD, and Photoshop UXP `<webview>` consume the same UI source without drift.

#### Scenario: Browser extension builds and tests pass with zero regression
- **GIVEN** `BrowserExtension` consumes `@voiceinput/voice-control-ui` via `pnpm` workspace
- **WHEN** `pnpm --dir BrowserExtension test` and `pnpm --dir BrowserExtension run build:all` execute
- **THEN** all unit, DOM, and UI tests and Chrome/Safari/Firefox builds MUST pass with zero regressions.

### Requirement: Non-Activating Global Floating HUD (`AppControlHUDController`)
`VoiceInput.app` MUST host the offline `VoiceControlUI` bundle inside a floating non-activating `NSPanel` (`level: .floating`, `collectionBehavior: [.canJoinAllSpaces, .fullScreenAuxiliary, .ignoresCycle]`) with strict offline CSP (`default-src 'self' data: 'unsafe-inline'`).

#### Scenario: Clicking Stop, Approve, Preview, or Rollback preserves host focus
- **GIVEN** Blender or DaVinci Resolve is the active frontmost application and the HUD is visible
- **WHEN** the user clicks Stop, Approve, Before/After toggle, or One-Click Rollback
- **THEN** the HUD MUST keep `canBecomeKey = false` and MUST NOT steal keyboard focus from the host application.

#### Scenario: Focusing text input or pressing `⌥⇧Space` grants temporary key focus
- **GIVEN** the user presses the HUD shortcut (`⌥⇧Space`, distinct from dictation hotkey `⌥ Space`) or clicks the prompt input field
- **WHEN** the HUD enters input mode
- **THEN** it MUST temporarily enable `canBecomeKey = true`, and upon prompt submission or `Esc` MUST reset `canBecomeKey = false` and restore focus to the previously active host application.

#### Scenario: External desktop AI session automatically wakes HUD
- **GIVEN** Manus Studio, WorkBuddy, or DoubaoWork invokes `app_session_start`
- **WHEN** Hub acquires the task lease
- **THEN** Hub MUST notify `VoiceInput.app` via local UDS to show the compact monitoring HUD (340×64 px) and gently expand to drawer mode (360×560 px) when Way-A approval or Before/After preview arrives.

### Requirement: Bundled Distribution & Verified On-Demand Third-Party Runtime Install
`VoiceInput.app` MUST bundle `Contents/Helpers/voiceinput-bridge`, `Contents/Resources/VoiceControlUI/`, and (in Phase 3) `Contents/Resources/Plugins/photoshop-uxp/` directly inside the application package. For third-party community MCPs (such as Blender's `uv` + pinned `blender-mcp`), clicking "Install & Enable" inside Settings MUST download pinned artifacts verified by SHA-256 into `~/Library/Application Support/VoiceInput/runtimes/` without requiring terminal commands or modifying global PATH.

#### Scenario: Checksum mismatch aborts runtime installation safely
- **GIVEN** a downloaded runtime archive whose SHA-256 digest does not match the pinned manifest
- **WHEN** `RuntimeInstaller` verifies the artifact
- **THEN** installation MUST abort immediately, delete the partial/corrupt file, and display a non-technical retry message.

### Requirement: Atomic One-Click AI Client Configurator With Backup & Restore
`BrowserBridge/internal/configurator` MUST detect installed AI clients and support atomic insertion/removal of `mcpServers.voiceinput-control` without altering any unrelated user MCP entries.

#### Scenario: Apply and restore preserve unrelated MCP servers
- **GIVEN** a Claude Desktop or Cursor config JSON containing existing user MCP entries `foo` and `bar`
- **WHEN** the user clicks "一键接入"
- **THEN** Hub MUST preserve an initial backup `<file>.voiceinput.bak` (without overwriting an existing initial backup), atomically write only `mcpServers.voiceinput-control` pointing to `/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge mcp-stdio`, and execute an `initialize` + `tools/list` smoke probe
- **AND** clicking "断开并恢复原配置" MUST remove only `voiceinput-control` (or restore from backup) leaving `foo` and `bar` untouched.
