.PHONY: harness-setup doctor preflight preflight-json format lint test test-harness worktree-new worktree-clean worktree-clean-dry

PREFIX ?= feat
BASE ?= main

harness-setup:
	./scripts/harness/setup.sh

doctor:
	node scripts/harness/doctor-toolchain.mjs

preflight:
	./scripts/harness/mr-preflight.sh --base $(BASE) --format text

preflight-json:
	./scripts/harness/mr-preflight.sh --base $(BASE) --format json

test-harness:
	node scripts/harness/test-harness.mjs

format:
	@if command -v swiftformat >/dev/null 2>&1; then \
		echo "[format] Swift..."; \
		swiftformat --cache ignore --config .swiftformat App MCPBridge Packages/VoiceInputCore/Sources Packages/VoiceInputCore/Tests Tests; \
	fi
	@if [ -f BrowserExtension/package.json ] && [ -x BrowserExtension/node_modules/.bin/biome ]; then \
		echo "[format] BrowserExtension (Biome)..."; \
		pnpm --dir BrowserExtension format; \
	fi
	@if [ -f Packages/VoiceControlUI/package.json ] && [ -x Packages/VoiceControlUI/node_modules/.bin/biome ]; then \
		echo "[format] VoiceControlUI (Biome)..."; \
		pnpm --dir Packages/VoiceControlUI format; \
	fi
	@if [ -f BrowserBridge/go.mod ] && command -v gofmt >/dev/null 2>&1; then \
		echo "[format] BrowserBridge (gofmt)..."; \
		gofmt -w BrowserBridge; \
	fi
	@if command -v cargo >/dev/null 2>&1 && find . -maxdepth 3 -name Cargo.toml -not -path './.worktrees/*' | grep -q .; then \
		echo "[format] Rust (cargo fmt)..."; \
		find . -maxdepth 3 -name Cargo.toml -not -path './.worktrees/*' -execdir cargo fmt \; ; \
	fi
	@if command -v clang-format >/dev/null 2>&1; then \
		CPP_LIST="$$(find . -maxdepth 4 \( -name '*.c' -o -name '*.h' -o -name '*.cpp' -o -name '*.cc' -o -name '*.hpp' \) -not -path './.worktrees/*' -not -path './DerivedData/*' -not -path './.build/*' -not -path './target/*')"; \
		if [ -n "$$CPP_LIST" ]; then \
			echo "[format] C/C++ (clang-format)..."; \
			echo "$$CPP_LIST" | xargs clang-format -i; \
		fi; \
	fi

lint:
	@if command -v swiftformat >/dev/null 2>&1; then \
		echo "[lint] SwiftFormat..."; \
		swiftformat --cache ignore --config .swiftformat --lint App MCPBridge Packages/VoiceInputCore/Sources Packages/VoiceInputCore/Tests Tests; \
	fi
	@if command -v swiftlint >/dev/null 2>&1; then \
		echo "[lint] SwiftLint..."; \
		swiftlint lint --no-cache --config .swiftlint.yml --strict --quiet; \
	fi
	@if [ -f BrowserExtension/package.json ] && [ -x BrowserExtension/node_modules/.bin/biome ]; then \
		echo "[lint] BrowserExtension (Biome + TypeScript)..."; \
		pnpm --dir BrowserExtension lint && pnpm --dir BrowserExtension typecheck; \
	fi
	@if [ -f Packages/VoiceControlUI/package.json ] && [ -x Packages/VoiceControlUI/node_modules/.bin/biome ]; then \
		echo "[lint] VoiceControlUI (Biome + TypeScript)..."; \
		pnpm --dir Packages/VoiceControlUI lint && pnpm --dir Packages/VoiceControlUI typecheck; \
	fi
	@if [ -f BrowserBridge/go.mod ] && command -v go >/dev/null 2>&1; then \
		echo "[lint] BrowserBridge (go vet)..."; \
		(cd BrowserBridge && go vet ./...); \
	fi
	@if command -v cargo >/dev/null 2>&1 && find . -maxdepth 3 -name Cargo.toml -not -path './.worktrees/*' | grep -q .; then \
		echo "[lint] Rust (cargo clippy)..."; \
		find . -maxdepth 3 -name Cargo.toml -not -path './.worktrees/*' -execdir cargo clippy --all-targets -- -D warnings \; ; \
	fi

test:
	@if [ "$$(uname -s)" = "Darwin" ] && [ -d Packages/VoiceInputCore ]; then \
		echo "[test] VoiceInputCore (SwiftPM)..."; \
		swift test --package-path Packages/VoiceInputCore; \
	fi
	@if [ -f BrowserExtension/package.json ]; then \
		echo "[test] BrowserExtension (Vitest)..."; \
		pnpm --dir BrowserExtension test; \
	fi
	@if [ -f Packages/VoiceControlUI/package.json ]; then \
		echo "[test] VoiceControlUI (Vitest)..."; \
		pnpm --dir Packages/VoiceControlUI test; \
	fi
	@if [ -f BrowserBridge/go.mod ] && command -v go >/dev/null 2>&1; then \
		echo "[test] BrowserBridge (go test -race)..."; \
		(cd BrowserBridge && go test -race ./...); \
	fi
	@if command -v cargo >/dev/null 2>&1 && find . -maxdepth 3 -name Cargo.toml -not -path './.worktrees/*' | grep -q .; then \
		echo "[test] Rust (cargo test)..."; \
		find . -maxdepth 3 -name Cargo.toml -not -path './.worktrees/*' -execdir cargo test \; ; \
	fi

worktree-new:
	@if [ -z "$(NAME)" ]; then \
		echo "Usage: make worktree-new NAME=<kebab-slug> [PREFIX=feat] [BASE=main]" >&2; \
		exit 1; \
	fi
	./scripts/harness/worktree-new.sh "$(NAME)" "$(PREFIX)" "$(BASE)"

worktree-clean-dry:
	./scripts/harness/worktree-cleanup.sh --dry-run

worktree-clean:
	./scripts/harness/worktree-cleanup.sh --apply
