---
trigger: glob
description: BrowserExtension TypeScript 5.8, React 19, Chrome/Safari MV3, Biome lint/format, and Vitest rules
globs: "BrowserExtension/**/*.ts, BrowserExtension/**/*.tsx, BrowserExtension/**/*.json, BrowserExtension/**/*.mjs"
---

# BrowserExtension (TypeScript 5.8 / React 19 / MV3) Rules

1. **Cross-Browser MV3 Discipline**:
   - Keep Chrome and Safari MV3 compatibility intact under `BrowserExtension/src/shared/` and `BrowserExtension/src/targets/{chrome,safari}/`.
   - Design background/service-worker logic assuming MV3 suspension/restart at any time; do not rely on unpersisted in-memory state across service worker wakeups.
2. **Formatting, Linting & Type Safety**:
   - Use `pnpm --dir BrowserExtension` exclusively (never mix `npm`/`yarn` lockfiles).
   - Required checks before finishing:
     - `pnpm --dir BrowserExtension exec biome check` (auto-fix with `biome check --write`)
     - `pnpm --dir BrowserExtension typecheck`
     - `pnpm --dir BrowserExtension test`
3. **Privacy & Security**:
   - Never log raw page text, form secrets, `transcript`, `rawText`, or `pairingToken` via `console.log`/`console.debug`/`console.info` (annotate redacted metadata logs with `// harness:allow-redacted`).
   - Treat approval policy and RPC schema changes as high-risk; verify they match the approved OpenSpec proposal.
