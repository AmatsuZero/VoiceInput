---
name: team-simplify
description: Simplify, deduplicate, and prettify only the files modified in the current branch while preserving exact runtime behavior and verifying tests.
---

# Team Simplify (`team-simplify`)

Use this skill after code passes review fixes (analogous to `/simplify`) to clean up accidental complexity and enforce uniform formatting across all 5 language stacks.

## Scope Boundary (Strict)

Only inspect and modify files touched in the current branch (`git diff --name-only main...HEAD` plus staged/unstaged worktree edits). **Never** refactor unrelated legacy files.

## Step 1: Structural Simplification Pass

Review changed code for strictly behavior-preserving improvements:
- Remove dead code, unused imports, redundant temporary variables, and commented-out debug snippets.
- Flatten unnecessary nesting via early returns / guard clauses.
- Deduplicate repeated logic introduced within the current diff without inventing premature abstractions.
- Preserve all public APIs, error semantics, concurrency boundaries, and security checks.

## Step 2: Language Prettify Pass (Changed Files Only)

Run the repository formatter for each language present in the changed file list:
- **Swift (`*.swift`)**: `swiftformat <changed-swift-files>` then `swiftlint lint --strict <changed-swift-files>`
- **TypeScript (`BrowserExtension/**/*.{ts,tsx,js,mjs,json,css}`)**: `pnpm --dir BrowserExtension exec biome check --write <changed-files>`
- **Go (`BrowserBridge/**/*.go`)**: `gofmt -w <changed-go-files>`
- **Rust (`*.rs`)**: `rustfmt <changed-rs-files>` (when `rustfmt` is installed)
- **C/C++ (`*.c,*.h,*.cpp,*.cc,*.hpp`)**: `clang-format -i <changed-c-cpp-files>` (when `clang-format` is installed)

## Step 3: Verification & Rollback Rule

1. Run `./scripts/harness/mr-preflight.sh --format text`.
2. Re-run the affected module test commands listed by `mr-preflight`.
3. If any test regresses due to a simplification edit, immediately revert that simplification hunk rather than introducing new complexity.
