# Claude Code Entrypoint

@AGENTS.md

## Local Developer Override
If `./AGENTS.override.md` exists in the repository or worktree root, read it as local machine and workflow context (subject to the safety boundaries in `AGENTS.md`).

## Claude Code Specific Notes
- Modular team rules are available in `.claude/rules/` (symlinked to `.agents/rules/`).
- Team and OpenSpec skills are available in `.claude/skills/` (symlinked to `.agents/skills/`).
- When running `team-mr-reviewer`, prefer dispatching a fresh independent subagent for unbiased review after running `./scripts/harness/mr-preflight.sh`.
