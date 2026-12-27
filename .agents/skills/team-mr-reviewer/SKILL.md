---
name: team-mr-reviewer
description: Run deterministic mr-preflight static analysis and perform structured, unbiased local MR review with low-risk auto-fix vs unauthorized high-risk pause triage.
---

# Team MR Reviewer (`team-mr-reviewer`)

Use this skill after finishing an implementation pass (or automatically at OpenSpec `change.apply.completed`) to review the current branch against `main`.

## Step 1: Mandatory Deterministic Evidence (`mr-preflight`)

Before reading diffs manually, run:

```bash
./scripts/harness/mr-preflight.sh --format json
```

Inspect the JSON output for:
- `blockers[]` (privacy/plaintext log red lines, secret leaks, incremental format/lint failures)
- `high_risk_files[]` (signing, entitlements, manifests, dependencies, protocol/approval policy files)
- `affected_modules[]` and `recommended_tests[]`
- `advisories[]` (missing tests for source edits, branch/OpenSpec hygiene)

## Step 2: Unbiased Diff Audit

- **Independent Context**: On agents supporting subagents (e.g., Claude Code, Codex), dispatch a fresh read-only subagent with the `mr-preflight` JSON + `git diff main...HEAD` + active `openspec/changes/<id>/{proposal,design,tasks}.md` (if any). Otherwise switch strictly into a read-only Reviewer persona.
- Audit across **4 dimensions**:
  1. **Spec & Scope Compliance**: Does the diff satisfy the approved OpenSpec/requirements without unrelated drift?
  2. **Correctness, Concurrency & Memory Safety**:
     - Swift 6: `Sendable`, `@MainActor`, actor isolation, error propagation
     - TypeScript/MV3: service worker suspension/restart resilience, Chrome/Safari parity
     - Go: `CGO_ENABLED=0`, context cancellation, goroutine lifecycle, `-race` safety
     - Rust: `unsafe` `// SAFETY:` invariants, borrow/thread safety, error handling
     - C/C++: pointer bounds, Win32/COM RAII handle cleanup, unchecked return values
  3. **Privacy & Security Red Lines**: Zero plaintext logging of transcripts, raw audio, pairing tokens, API keys, or secrets; intact approval boundaries.
  4. **Verification Evidence**: Are new/changed behaviors covered by unit/integration tests from `recommended_tests[]`?

## Step 3: Risk Triage & Output Format

Categorize every finding with file path, line number, concrete defect, and action:

- **`[HIGH-RISK: PAUSE]`** — **Do NOT auto-edit.** Use ONLY for **unauthorized** high-risk changes: changes outside the approved OpenSpec proposal/design, deviations from approved architecture/contracts, or newly discovered security/privacy/protocol risks. Pause the auto-loop and present a concise decision brief to the user. *(High-risk edits already explicitly approved in the active OpenSpec `proposal.md`/`design.md` should be verified for correctness, not paused again.)*
- **`[AUTO-FIX: BLOCKER]`** — Must be fixed automatically (privacy log leak, secret leak, format/lint blocker, crash/race bug, missing `xcodebuild -derivedDataPath`).
- **`[AUTO-FIX: MAJOR]`** — Should be fixed automatically in the auto-loop (missing edge-case check, missing unit test for new logic, unhandled error).
- **`[NIT]`** — Optional style note; record only, never block.

## Step 4: Convergence Guard

Inside the Team Mode auto-loop, allow **at most 2 auto-fix rounds** (fix -> `team-simplify` -> re-run `mr-preflight` + affected tests). If any `[AUTO-FIX: BLOCKER]` remains after round 2, stop and escalate to the user with the full `mr-preflight` output.
