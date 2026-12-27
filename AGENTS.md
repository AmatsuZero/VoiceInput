# VoiceInput Monorepo Team Harness Constitution (`AGENTS.md`)

> **Single Source of Truth**: This file is the canonical engineering constitution for every AI coding agent (Claude Code, Codex, Gemini CLI, Antigravity, CodeBuddy, etc.) and human developer working in `VoiceInput`.
>
> **Personal Local Overrides**: If `./AGENTS.override.md` exists at the repository/worktree root (gitignored; see `AGENTS.override.example.md`), read it as local developer environment context. `AGENTS.override.md` **must never** weaken privacy/security red lines, Tier 1 runtime hook blocks, or Git commit/lint gates.

---

## 1. Monorepo Architecture & Active Modules

| Module | Path(s) | Language / Stack | Commit Scope |
| :--- | :--- | :--- | :--- |
| macOS Native App | `App/`, `Resources/`, `project.yml` | Swift 6.0 (macOS 26+, Xcode 27.3) | `app` |
| Core Engine & C DSP | `Packages/VoiceInputCore/` (incl. `CRNNoise`) | Swift 6.0 + C | `core` |
| Local MCP Bridge | `MCPBridge/` | Swift 6.0 | `mcp` |
| Browser Automation Extension | `BrowserExtension/` | TypeScript 5.8 + React 19 + MV3 (`pnpm`) | `extension` |
| Cross-Platform Browser Bridge | `BrowserBridge/` | Go 1.26 (`CGO_ENABLED=0`) | `bridge` |
| Windows Native Client & Low-Level | `Windows/` or Cargo/CMake roots (`*.rs`, `*.cpp`, `*.h`) | Rust + C/C++ (Win32) | `win` |
| Team Harness & Tooling | `AGENTS.md`, `.agents/`, `.githooks/`, `scripts/harness/`, `Makefile` | Node.js ESM + Bash | `harness` |
| Living Specs & Changes | `openspec/` | OpenSpec 2.0 | `spec` |
| Benchmarks / Perf Tests | `Tests/VoiceInputPerformanceTests/` | Swift | `benchmark` |

> Modules being developed on parallel feature branches (`BrowserBridge/`, Windows Rust/C++) are dynamically detected by all Harness scripts: skipped gracefully when absent, enforced automatically once present.

---

## 2. Git, Worktree & Commit Conventions (Hard Gate)

1. **Protect `main`**: Never commit feature or fix code directly on `main`. Always develop inside an isolated worktree under `.worktrees/<name>` (created via `make worktree-new NAME=<slug> [PREFIX=feat]`). Emergency hotfixes on `main` require explicit `ALLOW_MAIN_COMMIT=1`.
2. **Branch Naming**: `<type>/<kebab-slug>` where `<type>` is `feat`, `fix`, `refactor`, `chore`, `docs`, `perf`, or `test`.
3. **Conventional Commits** (enforced by `.githooks/commit-msg`):
   ```text
   <type>(<scope>): <concise imperative summary (3-100 chars)>
   ```
   - Allowed types: `feat | fix | refactor | perf | test | docs | chore | build | ci | style | revert`
   - Allowed scopes: `app | core | mcp | extension | bridge | win | harness | spec | benchmark | deps | release`
   - Auto-allowed prefixes: `Merge `, `merge:`, `Revert "`
4. **Never Bypass Gates**: Never run `git commit --no-verify` or `git merge --no-verify`. Fix the underlying lint/format/commit error instead.
5. **Post-Merge Worktree Cleanup**: Merging into `main` automatically invokes `.githooks/post-merge` -> `scripts/harness/worktree-cleanup.sh --from-hook` to safely delete merged, clean `.worktrees/*` and reclaim `DerivedData/`, `Build/`, `target/`, `cmake-build-*/`, and `node_modules/`. Lock long-lived worktrees with `git worktree lock <path>`, or set `HARNESS_AUTO_CLEAN_WORKTREE=0` to downgrade auto-cleanup to dry-run hints.

---

## 3. Parallel Build Isolation (Mandatory)

### 3.1 macOS / Xcode 27.3 Multi-Worktree Isolation

Multiple Swift/Xcode worktrees **must never** share `~/Library/Developer/Xcode/DerivedData` (doing so triggers `build.db` lock errors and full rebuilds).

1. **Before running any `xcodebuild` or opening Xcode in a worktree**, ensure workspace settings are initialized:
   ```bash
   xcodegen generate   # automatically runs ./scripts/harness/xcode-worktree-setup.sh
   # or run directly:
   ./scripts/harness/xcode-worktree-setup.sh
   ```
   This configures `WorkspaceSettings.xcsettings` with workspace-relative `DerivedData`, keeps `ModuleCache.noindex` and `SDKExplicitPrecompiledModules` strictly per-worktree, and symlinks `DerivedData/CompilationCache.noindex` to the Xcode-build-scoped shared CAS cache at:
   `~/Library/Developer/Xcode/VoiceInputSharedCaches/<XcodeBuildVersion>/CompilationCache.noindex`.
2. **Every CLI `xcodebuild` command inside `.worktrees/*` MUST pass worktree-local paths**:
   ```bash
   WORKTREE_ROOT="$(git rev-parse --show-toplevel)"
   xcodebuild \
     -project "$WORKTREE_ROOT/VoiceInput.xcodeproj" \
     -scheme VoiceInput \
     -configuration Debug \
     -derivedDataPath "$WORKTREE_ROOT/DerivedData" \
     -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages" \
     build
   ```
   Runtime hooks **hard-block** non-readonly `xcodebuild` commands inside `.worktrees/*` that omit `-derivedDataPath` or target the global `~/Library/Developer/Xcode/DerivedData`.

### 3.2 Windows / Rust & C/C++ Multi-Worktree Isolation

- **Rust**: Never point `CARGO_TARGET_DIR` from multiple worktrees to the same mutable directory. Keep `target/` isolated per worktree; for cross-worktree build acceleration, configure `RUSTC_WRAPPER=sccache` locally in `AGENTS.override.md`.
- **C/C++**: Keep CMake output strictly inside worktree-local `cmake-build-*` or `build/` directories.

---

## 4. Privacy & Security Red Lines (Zero Tolerance)

1. **Zero Plaintext Sensitive Logging**: Never log raw speech transcripts (`transcript`, `rawText`), audio buffers (`audioBuffer`, `pcmSamples`), pairing tokens (`pairingToken`), API keys, or secrets in any language (`print`/`Logger`/`os_log`, `console.log`, `log.`/`fmt.Print`/`slog.`, `println!`/`dbg!`/`tracing::`, `printf`/`std::cout`/`OutputDebugString`). If a log line intentionally outputs only length/hash/redacted metadata, annotate with `// harness:allow-redacted`.
2. **Zero Credential Exposure**: Never read, echo, or commit `.secrets/`, `.env` (except `.env.example`), `~/.ssh/`, `*.p12`, or `*.mobileprovision`.
3. **Local-First Processing**: Voice processing, local MCP, and browser bridge authentication must preserve explicit approval and local boundary guarantees.

---

## 5. Multi-Language Format, Lint & Verification Commands

Run unified commands from the repository/worktree root:

- `make harness-setup` — Activate `.githooks`, align multi-agent symlinks, run OS-appropriate cache setup, and print toolchain health.
- `make doctor` — Run soft-constraint toolchain version alignment check against `harness.toolchain.json` (Xcode/Swift, Node/pnpm, Go, Rust, CMake/C++, without requiring Docker).
- `make preflight` — Run `./scripts/harness/mr-preflight.sh --format text` (deterministic privacy, lint, high-risk path, and test-map scan).
- `make format` / `make lint` / `make test` — Dynamically dispatch across all present language stacks:
  - **Swift**: `swiftformat` + `swiftlint lint --strict` + `swift test --package-path Packages/VoiceInputCore` / isolated `xcodebuild`
  - **TypeScript (`BrowserExtension/`)**: `pnpm --dir BrowserExtension exec biome check` + `pnpm --dir BrowserExtension typecheck` + `pnpm --dir BrowserExtension test`
  - **Go (`BrowserBridge/`)**: `gofmt` + `go vet ./...` + `go test -race ./...` (+ optional `golangci-lint`)
  - **Rust**: `rustfmt --check` + `cargo clippy -- -D warnings` + `cargo test`
  - **C/C++**: `clang-format --dry-run --Werror`

---

## 6. Spec-Driven Development (OpenSpec 2.0) & Team Mode Auto-Loop

- **New Features / Significant Changes**: Use `openspec/` (`openspec/changes/<id>/` with `proposal.md`, `design.md`, `specs/`, `tasks.md`). Historical docs under `docs/superpowers/` are read-only archives.
- **Default Post-Implementation Team Mode Auto-Loop** (configured in `openspec/config.yaml` `lifecycle`):
  1. Run `./scripts/harness/mr-preflight.sh --format text` for deterministic evidence.
  2. Invoke `team-mr-reviewer` (prefer an independent subagent where supported) to audit spec compliance, concurrency/memory safety, privacy, and tests.
  3. **Triage**:
     - **Unauthorized `[HIGH-RISK: PAUSE]`** (changes exceeding the approved OpenSpec scope, deviating from design, or newly surfaced security/protocol/architecture risks) -> **Stop and report to the user** before editing.
     - **`[AUTO-FIX: BLOCKER | MAJOR]`** (low-risk bugs, missing error handling, lint/format issues, privacy log violations, missing unit tests) -> Fix automatically.
  4. Invoke `team-simplify` to simplify/deduplicate changed code only and run language prettifiers.
  5. Re-run affected module tests. **Hard cap: 2 auto-fix rounds**; if blockers remain, pause and escalate to the user.

---

## 7. Detailed Modular Rules & Skills

- Modular rules live in `.agents/rules/*.md` (flat directory with YAML frontmatter).
- Reusable skills live in `.agents/skills/` (`openspec-*` managed by OpenSpec CLI; `team-mr-reviewer`, `team-simplify`, `team-worktree-lifecycle` managed by the team).
- Runtime hook policy engine: `scripts/harness/runtime-hook.mjs` (wired into `.claude/settings.json`, `.codex/hooks.json`, and `.gemini/settings.json`).
