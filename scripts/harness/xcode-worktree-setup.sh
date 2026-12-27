#!/usr/bin/env bash
set -euo pipefail

# macOS-only: silently no-op on Windows / Linux so cross-platform workflows never break.
if [[ "$(uname -s)" != "Darwin" ]]; then
  exit 0
fi

TARGET_ROOT="${1:-$(git rev-parse --show-toplevel 2>/dev/null || pwd -P)}"
TARGET_ROOT="$(cd "$TARGET_ROOT" && pwd -P)"

DERIVED_DIR="$TARGET_ROOT/DerivedData"
mkdir -p "$DERIVED_DIR/ModuleCache.noindex" "$DERIVED_DIR/SDKExplicitPrecompiledModules"

# Detect Xcode build version (e.g., 27C47) to scope shared CAS safely per Xcode toolchain.
XCODE_BUILD="default"
if command -v xcodebuild >/dev/null 2>&1; then
  DETECTED_BUILD="$(xcodebuild -version 2>/dev/null | awk '/Build version/ {print $3; exit}')"
  if [[ -n "$DETECTED_BUILD" ]]; then
    XCODE_BUILD="$DETECTED_BUILD"
  fi
fi

SHARED_CAS_BASE="${HARNESS_XCODE_SHARED_CAS_ROOT:-$HOME/Library/Developer/Xcode/VoiceInputSharedCaches}"
SHARED_CAS_DIR="$SHARED_CAS_BASE/$XCODE_BUILD/CompilationCache.noindex"
LOCAL_CAS_LINK="$DERIVED_DIR/CompilationCache.noindex"

if mkdir -p "$SHARED_CAS_DIR" 2>/dev/null; then
  if [[ -L "$LOCAL_CAS_LINK" ]]; then
    CURRENT_TARGET="$(readlink "$LOCAL_CAS_LINK" || true)"
    if [[ "$CURRENT_TARGET" != "$SHARED_CAS_DIR" ]]; then
      ln -sfn "$SHARED_CAS_DIR" "$LOCAL_CAS_LINK"
    fi
  elif [[ -d "$LOCAL_CAS_LINK" ]]; then
    # Replace only if empty; preserve non-empty local cache if already populated.
    if [[ -z "$(ls -A "$LOCAL_CAS_LINK" 2>/dev/null)" ]]; then
      rmdir "$LOCAL_CAS_LINK"
      ln -s "$SHARED_CAS_DIR" "$LOCAL_CAS_LINK"
    fi
  else
    ln -s "$SHARED_CAS_DIR" "$LOCAL_CAS_LINK"
  fi
else
  # Fallback gracefully (e.g., sandboxed runs without write access to ~/Library/Developer).
  mkdir -p "$LOCAL_CAS_LINK"
  echo "[harness] Notice: could not access shared CAS ($SHARED_CAS_DIR); using worktree-local CompilationCache.noindex." >&2
fi

# Configure per-user WorkspaceSettings.xcsettings when VoiceInput.xcodeproj exists.
XCODEPROJ="$TARGET_ROOT/VoiceInput.xcodeproj"
if [[ -d "$XCODEPROJ" ]]; then
  USER_NAME="$(id -un)"
  USERDATA_DIR="$XCODEPROJ/project.xcworkspace/xcuserdata/${USER_NAME}.xcuserdatad"
  SETTINGS_PLIST="$USERDATA_DIR/WorkspaceSettings.xcsettings"
  mkdir -p "$USERDATA_DIR"

  cat > "$SETTINGS_PLIST" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>BuildLocationStyle</key>
	<string>CustomLocation</string>
	<key>CustomBuildIntermediatesPath</key>
	<string>Build/Intermediates.noindex</string>
	<key>CustomBuildLocationType</key>
	<string>RelativeToWorkspace</string>
	<key>CustomBuildProductsPath</key>
	<string>Build/Products</string>
	<key>DerivedDataCustomLocation</key>
	<string>DerivedData</string>
	<key>DerivedDataLocationStyle</key>
	<string>WorkspaceRelativePath</string>
</dict>
</plist>
PLIST

  if command -v plutil >/dev/null 2>&1; then
    plutil -lint "$SETTINGS_PLIST" >/dev/null
  fi
fi

echo "[harness] Xcode 27 worktree isolation ready: $TARGET_ROOT (CAS scope: $XCODE_BUILD)"
