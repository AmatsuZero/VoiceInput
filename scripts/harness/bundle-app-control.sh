#!/bin/bash
set -euo pipefail

cd "${SRCROOT:?}"
export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin"
for tool in go pnpm; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "error: $tool is required to build VoiceInput's app control bundle" >&2
    exit 1
  fi
done

make -C BrowserBridge build-darwin
pnpm --dir Packages/VoiceControlUI build:hud

helper=BrowserBridge/dist/darwin-arm64/voiceinput-bridge
hud=Packages/VoiceControlUI/dist/hud
if [[ ! -x "$helper" || ! -s "$hud/index.html" || ! -s "$hud/voice-control-hud.js" ]]; then
  echo 'error: missing VoiceInput app control build products' >&2
  exit 1
fi

helpers="${TARGET_BUILD_DIR:?}/${CONTENTS_FOLDER_PATH:?}/Helpers"
resources="${TARGET_BUILD_DIR}/${UNLOCALIZED_RESOURCES_FOLDER_PATH:?}/VoiceControlUI"
mkdir -p "$helpers" "$resources"
install -m 755 "$helper" "$helpers/voiceinput-bridge"
rsync -a --delete "$hud/" "$resources/"

if [[ "${CODE_SIGNING_ALLOWED:-NO}" == YES && -n "${EXPANDED_CODE_SIGN_IDENTITY:-}" ]]; then
  codesign --force --sign "$EXPANDED_CODE_SIGN_IDENTITY" "$helpers/voiceinput-bridge"
fi
