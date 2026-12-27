# CodeBuddy Entrypoint

`./AGENTS.md` is the single committed source of truth for this repository. Always read and follow `./AGENTS.md` first.

## Local Developer Override
If `./AGENTS.override.md` exists in the repository or worktree root, read it as local machine and workflow context (subject to the safety boundaries in `AGENTS.md`).

## CodeBuddy Notes
- Modular rules live in `.agents/rules/*.md`.
- OpenSpec and team skills are available in `.codebuddy/skills/` (symlinked to `.agents/skills/`).
- Always run `./scripts/harness/mr-preflight.sh --format text` before finalizing code changes.
