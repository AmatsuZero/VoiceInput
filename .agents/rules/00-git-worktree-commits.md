---
trigger: always_on
description: Git branch protection, worktree isolation, Conventional Commits, and post-merge cleanup rules
---

# Git, Worktree & Commit Governance

1. **Main Branch Protection**: Never develop features or fixes directly on `main`. Create an isolated worktree under `.worktrees/<slug>` via `make worktree-new NAME=<slug> [PREFIX=feat]`. Direct commits on `main` are blocked by `.githooks/pre-commit` unless `ALLOW_MAIN_COMMIT=1` is explicitly set for an emergency hotfix.
2. **Branch Naming**: `<type>/<kebab-slug>` where `<type>` is one of `feat`, `fix`, `refactor`, `chore`, `docs`, `perf`, `test`.
3. **Conventional Commits**: Every commit subject must match:
   ```regex
   ^(feat|fix|refactor|perf|test|docs|chore|build|ci|style|revert)(\((app|core|mcp|extension|bridge|win|harness|spec|benchmark|deps|release)\))?(!)?: .{3,100}$
   ```
   (Merge commits starting with `Merge ` / `merge:` and reverts starting with `Revert "` are exempt.)
4. **No Gate Bypass**: Never pass `--no-verify` to `git commit` or `git merge`.
5. **No Cross-Worktree Writes**: Inside `.worktrees/<A>`, never edit source files belonging to another worktree or `.git/` internals.
6. **Worktree Cleanup**: After merging a branch into `main`, `.githooks/post-merge` invokes `scripts/harness/worktree-cleanup.sh --from-hook` to safely delete merged, clean `.worktrees/*` and reclaim build caches. Use `git worktree lock <path>` to pin long-lived worktrees.
