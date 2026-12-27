---
trigger: model_decision
description: Post-implementation Team Mode auto-loop protocol, risk triage criteria, and 2-round convergence limit
---

# Team Mode Auto-Loop Review Protocol

When finishing a feature/fix implementation or completing `openspec` `change.apply`, execute the following closed loop:

1. **Deterministic Preflight First**:
   Run `./scripts/harness/mr-preflight.sh --format text` (or `--format json`) to collect machine-verified evidence on privacy/secret scans, incremental multi-language format/lint, high-risk file fingerprints, and affected module test mappings.
2. **Independent Review (`team-mr-reviewer`)**:
   - Where supported (Claude Code / Codex), dispatch an independent fresh subagent for review; otherwise adopt a strict read-only Reviewer pass.
   - Classify findings strictly into:
     - `[HIGH-RISK: PAUSE]` — **Unauthorized** high-risk changes exceeding the approved OpenSpec scope, deviating from the approved design, or introducing newly discovered security/privacy/protocol/architecture risks. **Pause immediately and report to the user** before editing. (High-risk items already explicitly approved in the active OpenSpec `proposal.md`/`design.md` do not require redundant interruption.)
     - `[AUTO-FIX: BLOCKER | MAJOR]` — Low-risk correctness bugs, missing error/nil handling, privacy log violations, lint/format errors, missing unit tests, or unsafe build flags. Fix automatically.
     - `[NIT]` — Optional style polish; log only, do not block delivery.
3. **Scoped Simplification (`team-simplify`)**:
   Run `team-simplify` strictly on files modified in this change (`git diff main...HEAD`), preserving behavior and applying language prettifiers.
4. **Verification & Loop Guard**:
   Re-run affected module test commands reported by `mr-preflight`. Enforce a **hard cap of 2 auto-fix rounds**; if blockers remain after round 2, stop and escalate to the user with full diagnostic evidence.
