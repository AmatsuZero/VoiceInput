# Personal Local Agent Overrides (Template)

Copy this file to `AGENTS.override.md` in the **main repository root** (`/path/to/VoiceInput/AGENTS.override.md`).
`AGENTS.override.md` is gitignored and will automatically be symlinked into new worktrees created via `make worktree-new`.

> **Safety Boundary**: Personal overrides may customize local paths, hardware, tooling, and communication preferences, but **must never** relax privacy/security red lines, Tier 1 runtime hook blocks, or Git commit/lint gates defined in `AGENTS.md`.

## Local Machine & Toolchain Preferences
- OS / Arch: e.g. macOS 26.x Apple Silicon (M4 Max) or Windows 11 x64
- Optional Rust cache wrapper: `RUSTC_WRAPPER=sccache`
- Local test device / browser profile notes: (optional)

## Personal Workflow Preferences
- Preferred explanation language / verbosity: Simplified Chinese, concise
- Local debugging shortcuts: (optional)
