#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

echo "=== VoiceInput Monorepo Team Harness Setup ==="

# 1. Activate repo-managed git hooks (shared across all worktrees).
git config core.hooksPath .githooks
chmod +x .githooks/* scripts/harness/*.sh scripts/harness/*.mjs 2>/dev/null || true
echo "[ok] git config core.hooksPath = .githooks"

# 2. Ensure multi-agent symlinks point to .agents/{rules,skills}.
mkdir -p .claude/rules .claude/skills .codebuddy/skills
SYMLINK_WARN=0
for skill_dir in .agents/skills/*/; do
  [[ -d "$skill_dir" ]] || continue
  skill_name="$(basename "$skill_dir")"
  ln -sfn "../../.agents/skills/${skill_name}" ".claude/skills/${skill_name}" 2>/dev/null || SYMLINK_WARN=1
  ln -sfn "../../.agents/skills/${skill_name}" ".codebuddy/skills/${skill_name}" 2>/dev/null || SYMLINK_WARN=1
done
for rule_file in .agents/rules/*.md; do
  [[ -f "$rule_file" ]] || continue
  rule_name="$(basename "$rule_file")"
  ln -sfn "../../.agents/rules/${rule_name}" ".claude/rules/${rule_name}" 2>/dev/null || SYMLINK_WARN=1
done
if [[ "$SYMLINK_WARN" -eq 0 ]]; then
  echo "[ok] Multi-agent symlinks aligned (.claude/rules, .claude/skills, .codebuddy/skills)"
else
  echo "[warn] Could not create some symlinks (on Windows, enable Developer Mode + git config core.symlinks true)."
fi

# 3. macOS Xcode 27 multi-worktree isolation (silent no-op on Windows/Linux).
if [[ "$(uname -s)" == "Darwin" && -x "scripts/harness/xcode-worktree-setup.sh" ]]; then
  ./scripts/harness/xcode-worktree-setup.sh "$REPO_ROOT"
fi

# 4. Toolchain health check across all 5 language stacks.
echo ""
if command -v node >/dev/null 2>&1 && [[ -f "scripts/harness/doctor-toolchain.mjs" ]]; then
  node scripts/harness/doctor-toolchain.mjs --cwd "$REPO_ROOT"
else
  echo "[warn] node not found; unable to run doctor-toolchain.mjs"
fi

if [[ -f "BrowserExtension/node_modules/.bin/biome" ]]; then
  printf "  [ok]      %-14s %-10s %s\n" "biome" "local" "BrowserExtension"
else
  printf "  [missing] %-14s %-10s %s -> %s\n" "biome" "missing" "BrowserExtension" "pnpm --dir BrowserExtension install"
fi

echo ""
echo "Setup complete. Copy AGENTS.override.example.md to AGENTS.override.md in the main repo root for personal local overrides."
