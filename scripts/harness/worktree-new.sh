#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <kebab-slug> [prefix=feat] [base-ref=main]" >&2
  exit 1
fi

SLUG="$1"
PREFIX="${2:-feat}"
BASE_REF="${3:-main}"

if ! [[ "$SLUG" =~ ^[a-z0-9][a-z0-9-]*$ ]]; then
  echo "Error: worktree slug must be kebab-case (lowercase alphanumeric and hyphens): '$SLUG'" >&2
  exit 1
fi

case "$PREFIX" in
  feat|fix|refactor|chore|docs|perf|test) ;;
  *)
    echo "Error: branch prefix must be one of feat|fix|refactor|chore|docs|perf|test (got '$PREFIX')" >&2
    exit 1
    ;;
esac

MAIN_ROOT="$(git worktree list --porcelain | awk '/^worktree / {print substr($0, 10); exit}')"
if [[ -z "$MAIN_ROOT" ]]; then
  echo "Error: could not resolve main repository root." >&2
  exit 1
fi

BRANCH="${PREFIX}/${SLUG}"
TARGET_DIR="${MAIN_ROOT}/.worktrees/${SLUG}"

if [[ -e "$TARGET_DIR" ]]; then
  echo "Error: worktree path already exists: $TARGET_DIR" >&2
  exit 1
fi

mkdir -p "${MAIN_ROOT}/.worktrees"

if git -C "$MAIN_ROOT" show-ref --verify --quiet "refs/heads/${BRANCH}"; then
  git -C "$MAIN_ROOT" worktree add "$TARGET_DIR" "$BRANCH"
else
  git -C "$MAIN_ROOT" worktree add -b "$BRANCH" "$TARGET_DIR" "$BASE_REF"
fi

# Symlink main repository's personal AGENTS.override.md if present.
if [[ -f "${MAIN_ROOT}/AGENTS.override.md" && ! -e "${TARGET_DIR}/AGENTS.override.md" ]]; then
  if ln -s "../../AGENTS.override.md" "${TARGET_DIR}/AGENTS.override.md" 2>/dev/null; then
    echo "[harness] Linked AGENTS.override.md -> ../../AGENTS.override.md"
  else
    echo "[harness] Notice: could not create symlink for AGENTS.override.md (enable symlinks on Windows if desired)." >&2
  fi
fi

# OS-aware build isolation setup.
if [[ "$(uname -s)" == "Darwin" ]]; then
  if [[ -f "${TARGET_DIR}/project.yml" && -x "${TARGET_DIR}/scripts/harness/xcode-worktree-setup.sh" ]]; then
    if command -v xcodegen >/dev/null 2>&1; then
      (cd "$TARGET_DIR" && xcodegen generate)
    else
      "${TARGET_DIR}/scripts/harness/xcode-worktree-setup.sh" "$TARGET_DIR"
    fi
  fi
fi

echo "[harness] Worktree created: $TARGET_DIR (branch: $BRANCH)"
