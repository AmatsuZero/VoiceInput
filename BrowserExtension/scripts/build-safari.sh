#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
SAFARI_DIST="${ROOT_DIR}/dist/safari-mv3"
OUT_XCODE_DIR="${ROOT_DIR}/safari-xcode"

if [[ ! -f "${SAFARI_DIST}/manifest.json" ]]; then
  echo "[build-safari] dist/safari-mv3 not found, building Safari MV3 bundle first..."
  (cd "${ROOT_DIR}" && pnpm build:safari)
fi

rm -rf "${OUT_XCODE_DIR}"
mkdir -p "${OUT_XCODE_DIR}"

echo "[build-safari] Converting ${SAFARI_DIST} into macOS Safari Web Extension Xcode project..."
xcrun safari-web-extension-converter "${SAFARI_DIST}" \
  --project-location "${OUT_XCODE_DIR}" \
  --app-name "VoiceInputSafariExtension" \
  --bundle-identifier "com.voiceinput.VoiceInputSafariExtension" \
  --macos-only \
  --swift \
  --no-open \
  --no-prompt \
  --force

echo "[build-safari] Xcode project generated at: ${OUT_XCODE_DIR}/VoiceInputSafariExtension"
