#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

STRICT="${HARNESS_STRICT:-0}"
FAILED=0

SWIFT_FILES=()
TS_FILES=()
GO_FILES=()
RS_FILES=()
CPP_FILES=()

while IFS= read -r file; do
  [[ -z "$file" || ! -f "$file" ]] && continue
  case "$file" in
    Packages/VoiceInputCore/Sources/CRNNoise/*.c|Packages/VoiceInputCore/Sources/CRNNoise/*.h)
      CPP_FILES+=("$file")
      ;;
    *.swift)
      SWIFT_FILES+=("$file")
      ;;
    BrowserExtension/*.ts|BrowserExtension/*.tsx|BrowserExtension/*.js|BrowserExtension/*.mjs|BrowserExtension/*.json|BrowserExtension/*.css|BrowserExtension/*/*.ts|BrowserExtension/*/*.tsx|BrowserExtension/*/*.js|BrowserExtension/*/*.mjs|BrowserExtension/*/*.json|BrowserExtension/*/*.css|BrowserExtension/*/*/*.ts|BrowserExtension/*/*/*.tsx|BrowserExtension/*/*/*/*.ts|BrowserExtension/*/*/*/*.tsx|BrowserExtension/*/*/*/*/*.ts|BrowserExtension/*/*/*/*/*.tsx)
      if [[ "$file" != *"/dist/"* && "$file" != *"/node_modules/"* && "$file" != "BrowserExtension/pnpm-lock.yaml" ]]; then
        TS_FILES+=("${file#BrowserExtension/}")
      fi
      ;;
    BrowserBridge/*.go|BrowserBridge/*/*.go|BrowserBridge/*/*/*.go)
      GO_FILES+=("$file")
      ;;
    *.rs)
      RS_FILES+=("$file")
      ;;
    *.c|*.h|*.cpp|*.cc|*.hpp)
      CPP_FILES+=("$file")
      ;;
  esac
done < <(git diff --cached --name-only --diff-filter=ACMR)

missing_tool() {
  local tool="$1"
  local hint="$2"
  if [[ "$STRICT" == "1" ]]; then
    echo "[harness:pre-commit] ERROR: required tool '$tool' not found ($hint)." >&2
    FAILED=1
  else
    echo "[harness:pre-commit] WARN: optional tool '$tool' not found ($hint); skipping check." >&2
  fi
}

# 1. Swift (SwiftFormat + SwiftLint)
if [[ ${#SWIFT_FILES[@]} -gt 0 ]]; then
  if command -v swiftformat >/dev/null 2>&1; then
    if ! swiftformat --cache ignore --config .swiftformat --lint "${SWIFT_FILES[@]}"; then
      echo "[harness:pre-commit] Swift formatting failed. Run: swiftformat --config .swiftformat ${SWIFT_FILES[*]}" >&2
      FAILED=1
    fi
  else
    missing_tool "swiftformat" "brew install swiftformat"
  fi

  if command -v swiftlint >/dev/null 2>&1; then
    if ! swiftlint lint --no-cache --config .swiftlint.yml --strict --quiet "${SWIFT_FILES[@]}"; then
      echo "[harness:pre-commit] SwiftLint strict check failed." >&2
      FAILED=1
    fi
  else
    missing_tool "swiftlint" "brew install swiftlint"
  fi
fi

# 2. TypeScript / React (BrowserExtension + Biome)
if [[ ${#TS_FILES[@]} -gt 0 && -f "BrowserExtension/package.json" ]]; then
  if [[ -x "BrowserExtension/node_modules/.bin/biome" ]]; then
    if ! (cd BrowserExtension && ./node_modules/.bin/biome check "${TS_FILES[@]}"); then
      echo "[harness:pre-commit] Biome check failed. Run: pnpm --dir BrowserExtension format" >&2
      FAILED=1
    fi
  elif command -v pnpm >/dev/null 2>&1; then
    if ! pnpm --dir BrowserExtension exec biome check "${TS_FILES[@]}"; then
      echo "[harness:pre-commit] Biome check failed. Run: pnpm --dir BrowserExtension format" >&2
      FAILED=1
    fi
  else
    missing_tool "biome" "pnpm --dir BrowserExtension install"
  fi
fi

# 3. Go (BrowserBridge)
if [[ ${#GO_FILES[@]} -gt 0 && -f "BrowserBridge/go.mod" ]]; then
  if command -v gofmt >/dev/null 2>&1; then
    UNFMT="$(gofmt -l "${GO_FILES[@]}")"
    if [[ -n "$UNFMT" ]]; then
      echo "[harness:pre-commit] Unformatted Go files:" >&2
      echo "$UNFMT" >&2
      echo "Run: gofmt -w ${GO_FILES[*]}" >&2
      FAILED=1
    fi
  else
    missing_tool "gofmt" "Install Go toolchain"
  fi

  if command -v go >/dev/null 2>&1; then
    if ! (cd BrowserBridge && go vet ./...); then
      echo "[harness:pre-commit] go vet ./... failed in BrowserBridge/." >&2
      FAILED=1
    fi
  fi

  if command -v golangci-lint >/dev/null 2>&1; then
    if ! (cd BrowserBridge && golangci-lint run --new-from-rev=HEAD); then
      echo "[harness:pre-commit] golangci-lint failed in BrowserBridge/." >&2
      FAILED=1
    fi
  fi
fi

# 4. Rust (Windows native)
if [[ ${#RS_FILES[@]} -gt 0 ]]; then
  if command -v rustfmt >/dev/null 2>&1; then
    if ! rustfmt --check "${RS_FILES[@]}"; then
      echo "[harness:pre-commit] rustfmt check failed. Run: rustfmt ${RS_FILES[*]}" >&2
      FAILED=1
    fi
  else
    missing_tool "rustfmt" "rustup component add rustfmt"
  fi
fi

# 5. C / C++ (CRNNoise & Windows native)
if [[ ${#CPP_FILES[@]} -gt 0 ]]; then
  if command -v clang-format >/dev/null 2>&1; then
    if ! clang-format --dry-run --Werror "${CPP_FILES[@]}"; then
      echo "[harness:pre-commit] clang-format check failed. Run: clang-format -i ${CPP_FILES[*]}" >&2
      FAILED=1
    fi
  else
    missing_tool "clang-format" "brew install clang-format / winget install LLVM.LLVM"
  fi
fi

exit "$FAILED"
