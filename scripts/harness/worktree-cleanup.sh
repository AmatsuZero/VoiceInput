#!/usr/bin/env bash
set -euo pipefail

MODE="dry-run"
FROM_HOOK=0
BASE_BRANCH="${HARNESS_MAIN_BRANCH:-main}"

for arg in "$@"; do
  case "$arg" in
    --dry-run) MODE="dry-run" ;;
    --apply) MODE="apply" ;;
    --from-hook)
      FROM_HOOK=1
      MODE="apply"
      ;;
    -h|--help)
      cat <<'EOF'
Usage: worktree-cleanup.sh [--dry-run | --apply | --from-hook]

Safely removes merged git worktrees under .worktrees/* and reclaims build caches
(DerivedData, Build, .build, target, cmake-build-*, node_modules, dist, *.xcodeproj).

Environment variables:
  HARNESS_AUTO_CLEAN_WORKTREE=0   Downgrade --from-hook to --dry-run preview
  HARNESS_MAIN_BRANCH=main        Base branch to test merge ancestry against
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 1
      ;;
  esac
done

if [[ "$FROM_HOOK" -eq 1 && "${HARNESS_AUTO_CLEAN_WORKTREE:-1}" == "0" ]]; then
  MODE="dry-run"
  echo "[harness] HARNESS_AUTO_CLEAN_WORKTREE=0 set; running post-merge cleanup in --dry-run mode."
fi

MAIN_ROOT="$(git worktree list --porcelain | awk '/^worktree / {print substr($0, 10); exit}')"
if [[ -z "$MAIN_ROOT" ]]; then
  exit 0
fi
MAIN_ROOT="$(cd "$MAIN_ROOT" && pwd -P)"
WORKTREES_DIR="${MAIN_ROOT}/.worktrees"
CURRENT_PWD="$(pwd -P)"

if [[ ! -d "$WORKTREES_DIR" ]]; then
  exit 0
fi

# Verify base branch exists.
if ! git -C "$MAIN_ROOT" rev-parse --verify --quiet "refs/heads/${BASE_BRANCH}" >/dev/null; then
  exit 0
fi

YELLOW=""
GREEN=""
RESET=""
if [[ -t 1 ]]; then
  YELLOW=$'\033[33m'
  GREEN=$'\033[32m'
  RESET=$'\033[0m'
fi

warn() {
  echo "${YELLOW}[harness:cleanup] SKIP $1: $2${RESET}"
}

has_active_build_process() {
  local wt_path="$1"
  if command -v ps >/dev/null 2>&1; then
    if ps -ax -o command= 2>/dev/null | grep -F "$wt_path" | grep -E '(xcodebuild|swift|go |pnpm|cargo|cmake)' >/dev/null 2>&1; then
      return 0
    fi
  fi
  return 1
}

has_real_personal_files() {
  local wt_path="$1"
  local candidate
  # Check real (non-symlink) personal override or secret/env files anywhere at root or top-level subdirs.
  for candidate in \
    "$wt_path/AGENTS.override.md" \
    "$wt_path/.env" \
    "$wt_path/.env.local" \
    "$wt_path/.env.development" \
    "$wt_path/.env.production" \
    "$wt_path/.secrets"; do
    if [[ -e "$candidate" && ! -L "$candidate" ]]; then
      echo "$(basename "$candidate")"
      return 0
    fi
  done

  # Also check any non-example .env.* or certificate files that are real files (not symlinks).
  local found
  found="$(find "$wt_path" -maxdepth 2 \( -name '.env.*' ! -name '.env.example' -o -name '*.p12' -o -name '*.mobileprovision' \) ! -type l 2>/dev/null | head -n 1 || true)"
  if [[ -n "$found" ]]; then
    echo "${found#$wt_path/}"
    return 0
  fi
  return 1
}

reclaim_allowlisted_caches() {
  local wt_path="$1"
  local cache_rel
  # Remove only explicitly allowlisted build cache directories before non-force `git worktree remove`.
  for cache_rel in \
    "DerivedData" \
    "Build" \
    ".build" \
    "target" \
    "VoiceInput.xcodeproj" \
    "BrowserExtension/node_modules" \
    "BrowserExtension/dist" \
    "BrowserExtension/.build-tmp"; do
    if [[ -e "$wt_path/$cache_rel" ]]; then
      rm -rf -- "$wt_path/$cache_rel"
    fi
  done

  # Also remove cmake-build-* and nested Rust target/ directories.
  find "$wt_path" -maxdepth 2 -type d \( -name 'cmake-build-*' -o -name 'target' \) -prune -exec rm -rf -- {} + 2>/dev/null || true

  # Remove symlinked AGENTS.override.md only (real files are already protected by Condition 5b).
  if [[ -L "$wt_path/AGENTS.override.md" ]]; then
    rm -f -- "$wt_path/AGENTS.override.md"
  fi
}

CLEANED_COUNT=0
CANDIDATE_COUNT=0

# Parse `git worktree list --porcelain` blocks cleanly.
WT_PATH=""
WT_BRANCH=""
WT_LOCKED=0

process_worktree() {
  local wt_path="$1"
  local wt_branch_ref="$2"
  local wt_locked="$3"

  [[ -z "$wt_path" ]] && return 0

  # Condition 1: strictly inside MAIN_ROOT/.worktrees/*
  local canon_wt
  if [[ ! -d "$wt_path" ]]; then
    return 0
  fi
  canon_wt="$(cd "$wt_path" && pwd -P)"
  case "$canon_wt" in
    "${WORKTREES_DIR}/"*) ;;
    *) return 0 ;;
  esac

  local rel_name=".worktrees/${canon_wt#${WORKTREES_DIR}/}"

  # Skip detached HEAD or base branch itself.
  if [[ -z "$wt_branch_ref" ]]; then
    return 0
  fi
  local branch_name="${wt_branch_ref#refs/heads/}"
  if [[ "$branch_name" == "$BASE_BRANCH" ]]; then
    return 0
  fi

  # Condition 4: branch must be fully merged into main.
  if ! git -C "$MAIN_ROOT" merge-base --is-ancestor "$wt_branch_ref" "refs/heads/${BASE_BRANCH}" 2>/dev/null; then
    return 0
  fi

  CANDIDATE_COUNT=$((CANDIDATE_COUNT + 1))

  # Condition 2: current shell $PWD must not be inside this worktree.
  if [[ "$CURRENT_PWD" == "$canon_wt" || "$CURRENT_PWD" == "$canon_wt/"* ]]; then
    warn "$rel_name" "current shell PWD is inside this worktree"
    return 0
  fi

  # Condition 3: not locked, no active index.lock, no active build process.
  if [[ "$wt_locked" -eq 1 ]]; then
    warn "$rel_name" "worktree is locked (git worktree lock)"
    return 0
  fi

  local git_dir
  git_dir="$(git -C "$canon_wt" rev-parse --git-dir 2>/dev/null || true)"
  if [[ -n "$git_dir" && -f "$git_dir/index.lock" ]]; then
    warn "$rel_name" "active git index.lock detected"
    return 0
  fi

  if has_active_build_process "$canon_wt"; then
    warn "$rel_name" "active build process detected referencing this worktree"
    return 0
  fi

  # Condition 5a: working tree must be clean (no modified, staged, or untracked files).
  if [[ -n "$(git -C "$canon_wt" status --porcelain 2>/dev/null)" ]]; then
    warn "$rel_name" "contains uncommitted or untracked changes"
    return 0
  fi

  # Condition 5b: must not contain real (non-symlink) personal ignored files.
  local personal_file
  if personal_file="$(has_real_personal_files "$canon_wt")"; then
    warn "$rel_name" "contains real non-symlink personal file '$personal_file'"
    return 0
  fi

  # Estimate disk space to reclaim.
  local kb mb
  kb="$(du -sk "$canon_wt" 2>/dev/null | awk '{print $1}')"
  kb="${kb:-0}"
  mb=$(( (kb + 512) / 1024 ))

  if [[ "$MODE" == "dry-run" ]]; then
    echo "[harness:cleanup] [DRY-RUN] Would clean merged worktree ${rel_name} (branch ${branch_name}, ~${mb} MB)"
    return 0
  fi

  # Remove only allowlisted build caches so non-force `git worktree remove` succeeds safely.
  reclaim_allowlisted_caches "$canon_wt"

  if git -C "$MAIN_ROOT" worktree remove "$canon_wt" 2>/dev/null; then
    git -C "$MAIN_ROOT" branch -d "$branch_name" >/dev/null 2>&1 || true
    CLEANED_COUNT=$((CLEANED_COUNT + 1))
    echo "${GREEN}Cleaned merged worktree ${rel_name} (branch ${branch_name}, reclaimed ${mb} MB)${RESET}"
  else
    warn "$rel_name" "git worktree remove declined (unexpected ignored files remain); inspect manually"
  fi
}

while IFS= read -r line || [[ -n "$line" ]]; do
  if [[ -z "$line" ]]; then
    process_worktree "$WT_PATH" "$WT_BRANCH" "$WT_LOCKED"
    WT_PATH=""
    WT_BRANCH=""
    WT_LOCKED=0
    continue
  fi
  case "$line" in
    "worktree "*) WT_PATH="${line#worktree }" ;;
    "branch "*) WT_BRANCH="${line#branch }" ;;
    "locked"*) WT_LOCKED=1 ;;
  esac
done < <(git -C "$MAIN_ROOT" worktree list --porcelain; echo "")

if [[ "$MODE" == "apply" && "$CLEANED_COUNT" -gt 0 ]]; then
  git -C "$MAIN_ROOT" worktree prune >/dev/null 2>&1 || true
elif [[ "$MODE" == "dry-run" && "$CANDIDATE_COUNT" -eq 0 && "$FROM_HOOK" -eq 0 ]]; then
  echo "[harness:cleanup] No merged worktrees under .worktrees/* eligible for cleanup."
fi
