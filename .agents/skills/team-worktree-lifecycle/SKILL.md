---
name: team-worktree-lifecycle
description: Create isolated VoiceInput git worktrees with Xcode 27 / OS-aware cache setup and AGENTS.override.md symlink, and safely clean merged worktrees to reclaim disk space.
---

# Team Worktree Lifecycle (`team-worktree-lifecycle`)

Use this skill whenever starting a new feature/fix task in an isolated worktree or cleaning up merged worktrees and build caches (`DerivedData/`, `Build/`, `target/`, `cmake-build-*`, `node_modules/`).

## Creating a New Worktree

Prefer the repository script (or `make worktree-new`):

```bash
./scripts/harness/worktree-new.sh <kebab-slug> [branch-prefix=feat] [base-ref=main]
# or:
make worktree-new NAME=<kebab-slug> PREFIX=feat
```

What this automatically handles:
1. Creates `.worktrees/<kebab-slug>` on branch `<prefix>/<kebab-slug>` from `<base-ref>`.
2. On **macOS**, initializes Xcode 27 workspace-relative `DerivedData` and symlinks `CompilationCache.noindex` to the Xcode-build-scoped shared CAS cache (no-op on Windows/Linux).
3. If the main repository root has a personal `AGENTS.override.md`, symlinks `.worktrees/<kebab-slug>/AGENTS.override.md -> ../../AGENTS.override.md` so personal machine overrides work seamlessly across worktrees.

## Cleaning Merged Worktrees

Always preview first when running manually, then apply:

```bash
./scripts/harness/worktree-cleanup.sh --dry-run
./scripts/harness/worktree-cleanup.sh --apply
# or:
make worktree-clean-dry
make worktree-clean
```

### Five-Point Safety Guarantee

`worktree-cleanup.sh` ONLY removes a worktree when ALL five conditions hold:
1. Path is strictly inside `.worktrees/*`.
2. Current shell `$PWD` is NOT inside that worktree.
3. Worktree is NOT locked (`git worktree lock`) and has no active `.git/index.lock` or running build process (`xcodebuild`, `swift`, `go`, `pnpm`, `cargo`, `cmake`) targeting it.
4. Branch is fully merged into `main`.
5. Working tree is clean (`git status --porcelain` empty) AND contains no non-symlink personal ignored files (such as a real `AGENTS.override.md` or `.env*`).

## Pinning / Disabling Auto-Cleanup

- Pin a long-lived worktree: `git worktree lock .worktrees/<name> --reason "keep"`
- Downgrade `post-merge` auto-cleanup to dry-run hints: `export HARNESS_AUTO_CLEAN_WORKTREE=0`
