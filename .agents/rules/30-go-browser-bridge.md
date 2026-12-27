---
trigger: glob
description: BrowserBridge Go 1.26 zero-CGO cross-platform, race testing, and security boundary rules
globs: "BrowserBridge/**/*.go, BrowserBridge/go.mod, BrowserBridge/Makefile"
---

# BrowserBridge (Go 1.26, Zero-CGO) Rules

1. **Zero-CGO Cross-Platform Portability**:
   - Keep `CGO_ENABLED=0` build compatibility for `darwin/arm64`, `windows/amd64`, and `windows/arm64`. Avoid CGO dependencies.
2. **Formatting, Vet & Race Tests**:
   - Run `gofmt -w` on modified `.go` files.
   - Run `go vet ./...` and `go test -race ./...` inside `BrowserBridge/`.
   - When `golangci-lint` is installed locally, run `golangci-lint run --new-from-rev=main`.
3. **Concurrency & Context Hygiene**:
   - Propagate `context.Context` for cancellation and deadlines across WebSocket/RPC/HTTP handlers; ensure goroutines exit cleanly on shutdown.
4. **Privacy & Pairing Security**:
   - Never print `pairingToken`, `apiKey`, `secret`, or raw `transcript`/`rawText` via `log.`, `fmt.Print`, or `slog.` (annotate redacted metadata logs with `// harness:allow-redacted`).
