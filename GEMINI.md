# Gemini CLI Entrypoint

@./AGENTS.md

## Local Developer Override
If `./AGENTS.override.md` exists in the repository or worktree root, read it as local machine and workflow context (subject to the safety boundaries in `AGENTS.md`).

## Gemini CLI / Antigravity Notes
- Modular rules live in `.agents/rules/*.md`.
- Reusable OpenSpec and team skills live in `.agents/skills/`.
- Runtime hooks are configured in `.gemini/settings.json` (`BeforeTool`, `AfterTool`, `AfterAgent`) backed by `scripts/harness/runtime-hook.mjs`.
