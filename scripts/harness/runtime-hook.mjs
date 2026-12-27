#!/usr/bin/env node
/**
 * VoiceInput Unified Cross-Agent Runtime Hook Policy Engine
 * Supports:
 *   --agent claude | codex | gemini
 *   --event session-start | pre-tool | post-tool | stop
 *
 * Implements the 3-Tier Enforcement Matrix (Hard Deny / Escalate / Advisory Warn)
 * with exact protocol adaptation (avoiding unsupported `ask` in Codex/Gemini).
 */
import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { checkToolchain } from './doctor-toolchain.mjs';
import { runPreflight } from './mr-preflight.mjs';

const SHELL_TOOLS = new Set([
  'Bash', 'bash', 'run_shell_command', 'shell', 'exec_command', 'Shell',
]);

const WRITE_TOOLS = new Set([
  'Edit', 'Write', 'MultiEdit', 'NotebookEdit',
  'write_file', 'replace', 'edit_file', 'apply_patch', 'create_file',
]);

const READ_TOOLS = new Set([
  'Read', 'read_file', 'view_file', 'Grep', 'Glob', 'grep_search', 'list_directory',
]);

const SENSITIVE_PATH_PATTERNS = [
  /(^|\/)\.secrets(\/|$)/,
  /(^|\/)\.env($|\.(?!example$)[A-Za-z0-9._-]+)/,
  /(^|\/)\.ssh(\/|$)/,
  /\.p12$/i,
  /\.mobileprovision$/i,
];

const HIGH_RISK_EDIT_PATTERNS = [
  /(^|\/)project\.yml$/,
  /\.entitlements$/,
  /(^|\/)Info\.plist$/,
  /(^|\/)Package\.swift$/,
  /(^|\/)BrowserExtension\/package\.json$/,
  /(^|\/)BrowserBridge\/go\.mod$/,
  /(^|\/)Cargo\.toml$/,
  /(^|\/)CMakeLists\.txt$/,
  /(^|\/)(approval|policy|pairing|security|auth)/i,
  /protocol\/schema/i,
];

const BUSINESS_SOURCE_DIRS = [
  'App/', 'Packages/', 'MCPBridge/', 'BrowserExtension/', 'BrowserBridge/', 'Windows/', 'Resources/',
];

function normPath(p) {
  return String(p || '').replace(/\\/g, '/');
}

function canonDir(dir) {
  try {
    return fs.realpathSync(dir);
  } catch {
    return path.resolve(dir);
  }
}

function runGit(args, cwd) {
  try {
    return execFileSync('git', args, {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    }).trim();
  } catch {
    return '';
  }
}

function parseCliArgs(argv) {
  const opts = { agent: 'claude', event: 'pre-tool' };
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--agent' && argv[i + 1]) opts.agent = argv[++i];
    else if (argv[i] === '--event' && argv[i + 1]) opts.event = argv[++i];
  }
  return opts;
}

function readStdinJson() {
  try {
    const raw = fs.readFileSync(0, 'utf8').trim();
    if (!raw) return {};
    return JSON.parse(raw);
  } catch {
    return {};
  }
}

function extractToolInfo(payload) {
  const toolName =
    payload.tool_name ||
    payload.toolName ||
    payload.tool?.name ||
    '';
  const input =
    payload.tool_input ||
    payload.toolInput ||
    payload.input ||
    payload.args ||
    {};

  const command =
    typeof input === 'string'
      ? input
      : String(input.command || input.cmd || input.script || '');

  const filePaths = [];
  if (input && typeof input === 'object') {
    for (const key of ['file_path', 'filePath', 'path', 'target_file', 'notebook_path']) {
      if (typeof input[key] === 'string' && input[key]) {
        filePaths.push(input[key]);
      }
    }
    if (Array.isArray(input.edits)) {
      for (const e of input.edits) {
        if (e && typeof e.file_path === 'string') filePaths.push(e.file_path);
      }
    }
  }

  return { toolName, input, command, filePaths };
}

function emitAllow(agent, event, additionalContext = '') {
  if (!additionalContext) {
    process.exit(0);
  }
  const eventMap = {
    claude: {
      'session-start': 'SessionStart',
      'pre-tool': 'PreToolUse',
      'post-tool': 'PostToolUse',
    },
    codex: {
      'session-start': 'SessionStart',
      'pre-tool': 'PreToolUse',
      'post-tool': 'PostToolUse',
    },
    gemini: {
      'session-start': 'SessionStart',
      'pre-tool': 'BeforeTool',
      'post-tool': 'AfterTool',
    },
  };
  const hookEventName = eventMap[agent]?.[event] || 'PreToolUse';

  if (event === 'pre-tool' && (agent === 'claude' || agent === 'codex')) {
    console.log(
      JSON.stringify({
        hookSpecificOutput: {
          hookEventName,
          permissionDecision: 'allow',
          additionalContext,
        },
      }),
    );
  } else {
    console.log(
      JSON.stringify({
        hookSpecificOutput: {
          hookEventName,
          additionalContext,
        },
      }),
    );
  }
  process.exit(0);
}

function emitDeny(agent, reason) {
  if (agent === 'gemini') {
    console.log(JSON.stringify({ decision: 'deny', reason }));
    process.exit(0);
  }
  // Claude Code & Codex share PreToolUse permissionDecision: "deny"
  console.log(
    JSON.stringify({
      hookSpecificOutput: {
        hookEventName: 'PreToolUse',
        permissionDecision: 'deny',
        permissionDecisionReason: reason,
      },
    }),
  );
  process.exit(0);
}

function emitAskOrDegrade(agent, { reason, codexGeminiMode = 'deny', degradedMessage = '' }) {
  if (agent === 'claude') {
    console.log(
      JSON.stringify({
        hookSpecificOutput: {
          hookEventName: 'PreToolUse',
          permissionDecision: 'ask',
          permissionDecisionReason: reason,
        },
      }),
    );
    process.exit(0);
  }

  // Codex PreToolUse does NOT support "ask" (causes hook failure & pass-through);
  // Gemini CLI BeforeTool also does not support "ask".
  if (codexGeminiMode === 'deny') {
    emitDeny(agent, degradedMessage || reason);
  } else {
    emitAllow(agent, 'pre-tool', degradedMessage || reason);
  }
}

function emitStopBlock(agent, reason) {
  if (agent === 'gemini') {
    console.log(JSON.stringify({ decision: 'deny', reason }));
  } else {
    console.log(JSON.stringify({ decision: 'block', reason }));
  }
  process.exit(0);
}

function resolveWorktreeContext(cwd) {
  const realCwd = canonDir(cwd);
  const top = runGit(['rev-parse', '--show-toplevel'], realCwd);
  const realTop = top ? canonDir(top) : realCwd;
  const branch = runGit(['symbolic-ref', '--short', 'HEAD'], realTop) || 'HEAD';
  const normTop = normPath(realTop);
  const wtMatch = /\/\.worktrees\/([^/]+)$/.exec(normTop);
  return {
    cwd: realCwd,
    repoRoot: realTop,
    normRepoRoot: normTop,
    branch,
    isWorktree: Boolean(wtMatch),
    worktreeName: wtMatch ? wtMatch[1] : null,
  };
}

function isSensitivePath(p) {
  const np = normPath(p);
  return SENSITIVE_PATH_PATTERNS.some((re) => re.test(np));
}

function toRepoRelative(filePath, repoRoot) {
  const abs = path.isAbsolute(filePath) ? filePath : path.resolve(repoRoot, filePath);
  let realAbs;
  if (fs.existsSync(abs)) {
    realAbs = canonDir(abs);
  } else {
    // Canonicalize nearest existing parent dir (handles macOS /var -> /private/var for new files).
    const tail = [];
    let cur = path.resolve(abs);
    while (!fs.existsSync(cur)) {
      const parent = path.dirname(cur);
      if (parent === cur) break;
      tail.unshift(path.basename(cur));
      cur = parent;
    }
    realAbs = path.join(fs.existsSync(cur) ? canonDir(cur) : cur, ...tail);
  }
  const rel = path.relative(repoRoot, realAbs);
  return { abs: realAbs, rel: normPath(rel), outside: rel.startsWith('..') || path.isAbsolute(rel) };
}

function isBusinessSourceRel(relPath) {
  if (relPath === 'project.yml') return true;
  if (relPath.endsWith('.md')) return false;
  return BUSINESS_SOURCE_DIRS.some((prefix) => relPath.startsWith(prefix));
}

function checkDestructiveShell(cmd) {
  // 1a. Force push to main without --force-with-lease
  if (
    /\bgit\s+push\b/.test(cmd) &&
    /(\s--force(\s|$)|\s-f(\s|$))/.test(cmd) &&
    !/--force-with-lease/.test(cmd) &&
    /\b(main|master)\b/.test(cmd)
  ) {
    return 'Blocked Tier 1: `git push --force` to `main` is forbidden. Create a worktree/branch or use `--force-with-lease` on a feature branch.';
  }

  // 1b. git clean -fdx / git reset --hard
  if (/\bgit\s+clean\s+-[a-zA-Z]*f[a-zA-Z]*d[a-zA-Z]*x|\bgit\s+clean\s+-[a-zA-Z]*x[a-zA-Z]*f/.test(cmd)) {
    return 'Blocked Tier 1: `git clean -fdx` can destroy untracked work and personal `AGENTS.override.md`. Preview with `git clean -nd` or delete specific build dirs.';
  }
  if (/\bgit\s+reset\s+--hard\b/.test(cmd)) {
    return 'Blocked Tier 1: `git reset --hard` permanently discards uncommitted changes. Use `git stash` or inspect `git status` first.';
  }

  // 1c. Dangerous rm -rf targeting /, $HOME, ~, .git, or repo root
  if (/\brm\s+-[a-zA-Z]*r[a-zA-Z]*f|\brm\s+-[a-zA-Z]*f[a-zA-Z]*r/.test(cmd)) {
    if (/(?:^|\s)(\/|~|\$HOME|\$\{HOME\}|\.\.?\/?$|\*|\.git(?:\/|\s|$))/.test(cmd)) {
      return 'Blocked Tier 1: destructive `rm -rf` targeting root, `$HOME`, `.git`, or current directory is forbidden.';
    }
  }

  return null;
}

function checkSensitiveShell(cmd) {
  if (
    /(^|[\s'"`])(\.secrets\/|~\/\.ssh\/|\$HOME\/\.ssh\/|[^\s]*\.p12\b|[^\s]*\.mobileprovision\b)/.test(cmd)
  ) {
    return 'Blocked Tier 1: accessing credential or signing secret paths (`.secrets/`, `~/.ssh/`, `*.p12`, `*.mobileprovision`) is forbidden.';
  }
  if (/(^|[\s'"`/])\.env($|[\s'"`]|\.(?!example\b)[A-Za-z0-9._-]+)/.test(cmd)) {
    return 'Blocked Tier 1: reading or exposing `.env` secret files is forbidden (only `.env.example` is allowed).';
  }
  if (/\b(printenv|env)\b/.test(cmd) && /(TOKEN|SECRET|KEY|PASSWORD|CREDENTIAL)/i.test(cmd)) {
    return 'Blocked Tier 1: printing secret environment variables is forbidden.';
  }
  return null;
}

function checkXcodebuildWorktree(cmd, ctx) {
  if (!ctx.isWorktree) return null;
  if (!/\bxcodebuild\b/.test(cmd)) return null;

  // Allow strictly read-only inspection flags.
  if (/\bxcodebuild\s+(-version|-list|-showdestinations|-showBuildSettings|-help)\b/.test(cmd)) {
    return null;
  }

  const targetsGlobalDerived = /Library\/Developer\/Xcode\/DerivedData/.test(cmd);
  const hasDerivedDataFlag = /-derivedDataPath\b/.test(cmd);

  if (targetsGlobalDerived || !hasDerivedDataFlag) {
    return [
      'Blocked Tier 1 (Xcode 27 Multi-Worktree Isolation): `xcodebuild` inside `.worktrees/*` MUST pass a worktree-local `-derivedDataPath` and must NEVER target `~/Library/Developer/Xcode/DerivedData`.',
      'Use this safe command template:',
      `  WORKTREE_ROOT="${ctx.repoRoot}"`,
      '  xcodebuild -project "$WORKTREE_ROOT/VoiceInput.xcodeproj" -scheme VoiceInput -configuration Debug -derivedDataPath "$WORKTREE_ROOT/DerivedData" -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages" build',
    ].join('\n');
  }
  return null;
}

function handleSessionStart(agent, payload) {
  const ctx = resolveWorktreeContext(payload.cwd || process.cwd());
  const hints = [];

  const hooksPath = runGit(['config', '--get', 'core.hooksPath'], ctx.repoRoot);
  if (hooksPath !== '.githooks') {
    hints.push('Git hooks are not activated (`core.hooksPath` != `.githooks`). Run `make harness-setup` once.');
  }

  if (process.platform === 'darwin' && ctx.isWorktree) {
    const casLink = path.join(ctx.repoRoot, 'DerivedData', 'CompilationCache.noindex');
    if (!fs.existsSync(casLink)) {
      hints.push('Xcode 27 worktree cache is not initialized yet. Run `./scripts/harness/xcode-worktree-setup.sh` before Swift builds.');
    }
  }

  const tc = checkToolchain({ repoRoot: ctx.repoRoot });
  if (tc.drifts.length > 0) {
    const driftList = tc.drifts.map((d) => `${d.tool} ${d.detected} < ${d.min}`).join(', ');
    hints.push(`Toolchain version drift detected (${driftList}); run \`make doctor\` to align with harness.toolchain.json.`);
  }

  if (hints.length > 0) {
    emitAllow(agent, 'session-start', `[VoiceInput Harness] ${hints.join(' ')}`);
  }
  process.exit(0);
}

function handlePreTool(agent, payload) {
  const ctx = resolveWorktreeContext(payload.cwd || process.cwd());
  const { toolName, command, filePaths } = extractToolInfo(payload);
  const advisories = [];

  // --- Shell Tool Policies ---
  if (SHELL_TOOLS.has(toolName) || (!toolName && command)) {
    // Tier 1.1 Destructive commands
    const destructiveErr = checkDestructiveShell(command);
    if (destructiveErr) emitDeny(agent, destructiveErr);

    // Tier 1.2 Sensitive credentials
    const sensitiveErr = checkSensitiveShell(command);
    if (sensitiveErr) emitDeny(agent, sensitiveErr);

    // Tier 1.3 --no-verify gate bypass
    if (
      /\bgit\s+(commit|merge)\b/.test(command) &&
      /--no-verify\b/.test(command) &&
      process.env.HARNESS_ALLOW_NO_VERIFY !== '1'
    ) {
      emitDeny(
        agent,
        'Blocked Tier 1: `--no-verify` bypasses mandatory commit/lint gates. Fix the underlying lint or commit message issue instead.',
      );
    }

    // Tier 1.4 Xcode 27 worktree DerivedData pollution
    const xcodeErr = checkXcodebuildWorktree(command, ctx);
    if (xcodeErr) emitDeny(agent, xcodeErr);

    // Tier 2.6 Direct git commit on main
    if (
      ctx.branch === 'main' &&
      /\bgit\s+commit\b/.test(command) &&
      !/ALLOW_MAIN_COMMIT=1/.test(command) &&
      process.env.ALLOW_MAIN_COMMIT !== '1'
    ) {
      emitAskOrDegrade(agent, {
        reason: 'Tier 2: Attempting `git commit` directly on `main`. Confirm emergency hotfix or switch to a worktree via `make worktree-new NAME=<slug>`.',
        codexGeminiMode: 'deny',
        degradedMessage: 'Blocked Tier 2 on `main`: create an isolated worktree via `make worktree-new NAME=<slug>`, or re-run with `ALLOW_MAIN_COMMIT=1` for an authorized hotfix.',
      });
    }

    // Tier 2.7 Force branch delete / force worktree remove
    if (
      /\bgit\s+branch\s+-D\b/.test(command) ||
      (/\bgit\s+worktree\s+remove\b/.test(command) && /(\s--force|\s-f(\s|$))/.test(command))
    ) {
      emitAskOrDegrade(agent, {
        reason: 'Tier 2: Force-deleting a branch or worktree can lose unmerged work. Prefer `make worktree-clean` (`./scripts/harness/worktree-cleanup.sh --apply`). Confirm?',
        codexGeminiMode: 'deny',
        degradedMessage: 'Blocked Tier 2: avoid `git branch -D` / `git worktree remove --force`. Use `./scripts/harness/worktree-cleanup.sh --dry-run` / `--apply` for safe 5-check cleanup.',
      });
    }

    emitAllow(agent, 'pre-tool', advisories.join('\n'));
  }

  // --- Read Tool Policies ---
  if (READ_TOOLS.has(toolName)) {
    for (const fp of filePaths) {
      if (isSensitivePath(fp)) {
        emitDeny(agent, `Blocked Tier 1: reading sensitive credential file '${fp}' is forbidden.`);
      }
    }
    emitAllow(agent, 'pre-tool');
  }

  // --- Write / Edit Tool Policies ---
  if (WRITE_TOOLS.has(toolName) || filePaths.length > 0) {
    let highRiskHit = null;
    let mainBusinessHit = null;

    for (const fp of filePaths) {
      // Tier 1.2 Sensitive credentials
      if (isSensitivePath(fp)) {
        emitDeny(agent, `Blocked Tier 1: writing sensitive credential file '${fp}' is forbidden.`);
      }

      const info = toRepoRelative(fp, ctx.repoRoot);

      // Tier 1.5 Cross-worktree write or .git internal tampering
      if (info.rel === '.git' || info.rel.startsWith('.git/')) {
        emitDeny(agent, `Blocked Tier 1: direct writes into '.git/' internals ('${fp}') are forbidden.`);
      }
      if (ctx.isWorktree && info.outside) {
        // Allow writes to /tmp or OS temp dir, block cross-worktree repo writes.
        const normAbs = normPath(info.abs);
        const normTmp = normPath(canonDir(os.tmpdir()));
        const isTmp = normAbs.startsWith('/tmp/') || normAbs.startsWith('/private/tmp/') || normAbs.startsWith(`${normTmp}/`);
        if (!isTmp) {
          emitDeny(
            agent,
            `Blocked Tier 1 (Worktree Isolation): current worktree is '.worktrees/${ctx.worktreeName}', refusing out-of-worktree write to '${fp}'.`,
          );
        }
      }

      // Tier 2.6 Direct business source edits on main
      if (ctx.branch === 'main' && !info.outside && isBusinessSourceRel(info.rel) && process.env.ALLOW_MAIN_COMMIT !== '1') {
        mainBusinessHit = info.rel;
      }

      // Tier 2.8 High-risk config / dependency / signing / policy files
      if (!info.outside && HIGH_RISK_EDIT_PATTERNS.some((re) => re.test(info.rel))) {
        highRiskHit = info.rel;
      }

      // Tier 3.9 Editing historical docs/superpowers archive
      if (!info.outside && info.rel.startsWith('docs/superpowers/')) {
        advisories.push(
          '[Harness Advisory] `docs/superpowers/` is a read-only historical archive. Place new proposals and specs under `openspec/changes/<id>/`.',
        );
      }
    }

    if (mainBusinessHit) {
      emitAskOrDegrade(agent, {
        reason: `Tier 2: Editing business source '${mainBusinessHit}' directly on \`main\`. Confirm emergency edit or switch to a worktree via \`make worktree-new NAME=<slug>\`.`,
        codexGeminiMode: 'deny',
        degradedMessage: `Blocked Tier 2: refusing to edit business source '${mainBusinessHit}' directly on \`main\`. Create a worktree via \`make worktree-new NAME=<slug>\` (or set ALLOW_MAIN_COMMIT=1 for an emergency hotfix).`,
      });
    }

    if (highRiskHit) {
      emitAskOrDegrade(agent, {
        reason: `Tier 2: Editing high-risk manifest/signing/policy file '${highRiskHit}'. Confirm this change is within the approved OpenSpec scope.`,
        codexGeminiMode: 'allow',
        degradedMessage: `[Harness HIGH-RISK Warning] Editing sensitive config/manifest/policy file '${highRiskHit}'. Ensure this change is explicitly approved in OpenSpec; \`mr-preflight\` will flag it as [HIGH-RISK] during review.`,
      });
    }

    // Tier 3.10 Multi-language cross-stack reminder
    const dirtyFiles = runGit(['status', '--porcelain'], ctx.repoRoot)
      .split(/\r?\n/)
      .map((l) => normPath(l.slice(3).trim()))
      .filter(Boolean);
    const stacks = new Set();
    for (const f of dirtyFiles) {
      if (f.endsWith('.swift')) stacks.add('swift');
      else if (f.startsWith('BrowserExtension/')) stacks.add('ts');
      else if (f.startsWith('BrowserBridge/')) stacks.add('go');
      else if (f.endsWith('.rs')) stacks.add('rust');
      else if (/\.(c|h|cpp|cc|hpp)$/.test(f)) stacks.add('cpp');
    }
    if (stacks.size >= 2) {
      advisories.push(
        `[Harness Advisory] Multi-language changes active (${[...stacks].join(', ')}). Verify cross-module wire protocol contracts stay aligned.`,
      );
    }

    emitAllow(agent, 'pre-tool', advisories.join('\n'));
  }

  process.exit(0);
}

function runSingleFileQuickLint(filePath, repoRoot) {
  const { abs, rel, outside } = toRepoRelative(filePath, repoRoot);
  if (outside || !fs.existsSync(abs)) return '';

  const execQuick = (cmd, args, cwd) => {
    try {
      execFileSync(cmd, args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 8000 });
      return null;
    } catch (err) {
      if (err.code === 'ENOENT') return null;
      return String(err.stdout || err.stderr || '').trim().slice(0, 400);
    }
  };

  if (rel.endsWith('.swift') && !rel.includes('CRNNoise/')) {
    const fmtErr = execQuick('swiftformat', ['--cache', 'ignore', '--config', '.swiftformat', '--lint', rel], repoRoot);
    if (fmtErr) return `[Post-Edit Lint] Swift formatting drift in ${rel}. Run \`swiftformat --config .swiftformat ${rel}\`.\n${fmtErr}`;
    const lintErr = execQuick('swiftlint', ['lint', '--no-cache', '--config', '.swiftlint.yml', '--quiet', rel], repoRoot);
    if (lintErr) return `[Post-Edit Lint] SwiftLint issue in ${rel}:\n${lintErr}`;
  } else if (rel.startsWith('BrowserExtension/') && /\.(ts|tsx|js|mjs|json|css)$/.test(rel)) {
    const biomeBin = path.join(repoRoot, 'BrowserExtension/node_modules/.bin/biome');
    if (fs.existsSync(biomeBin)) {
      const subRel = rel.slice('BrowserExtension/'.length);
      const err = execQuick(biomeBin, ['check', subRel], path.join(repoRoot, 'BrowserExtension'));
      if (err) return `[Post-Edit Lint] Biome check failed for ${rel}. Run \`pnpm --dir BrowserExtension format\`:\n${err}`;
    }
  } else if (rel.startsWith('BrowserBridge/') && rel.endsWith('.go')) {
    try {
      const out = execFileSync('gofmt', ['-l', rel], { cwd: repoRoot, encoding: 'utf8', timeout: 5000 }).trim();
      if (out) return `[Post-Edit Lint] Go file ${rel} needs \`gofmt -w ${rel}\`.`;
    } catch { /* ignore if gofmt missing */ }
  } else if (rel.endsWith('.rs')) {
    const err = execQuick('rustfmt', ['--check', rel], repoRoot);
    if (err) return `[Post-Edit Lint] Rust file ${rel} needs \`rustfmt ${rel}\`.`;
  } else if (/\.(c|h|cpp|cc|hpp)$/.test(rel)) {
    const err = execQuick('clang-format', ['--dry-run', '--Werror', rel], repoRoot);
    if (err) return `[Post-Edit Lint] C/C++ file ${rel} needs \`clang-format -i ${rel}\`.`;
  }
  return '';
}

function handlePostTool(agent, payload) {
  const ctx = resolveWorktreeContext(payload.cwd || process.cwd());
  const { toolName, filePaths } = extractToolInfo(payload);
  if (!WRITE_TOOLS.has(toolName) && filePaths.length === 0) {
    process.exit(0);
  }

  const messages = [];
  for (const fp of filePaths) {
    const msg = runSingleFileQuickLint(fp, ctx.repoRoot);
    if (msg) messages.push(msg);
  }

  if (messages.length > 0) {
    emitAllow(agent, 'post-tool', messages.join('\n\n'));
  }
  process.exit(0);
}

function getStopCounterFile(sessionId, repoRoot) {
  const key = crypto.createHash('sha1').update(`${sessionId || 'default'}:${repoRoot}`).digest('hex').slice(0, 16);
  return path.join(os.tmpdir(), `voiceinput-harness-stop-${key}.json`);
}

function readStopCount(counterPath) {
  try {
    const data = JSON.parse(fs.readFileSync(counterPath, 'utf8'));
    return Number(data.count || 0);
  } catch {
    return 0;
  }
}

function writeStopCount(counterPath, count) {
  try {
    fs.writeFileSync(counterPath, JSON.stringify({ count, updatedAt: Date.now() }));
  } catch {
    // Non-fatal
  }
}

function handleStop(agent, payload) {
  const ctx = resolveWorktreeContext(payload.cwd || process.cwd());
  const report = runPreflight({ cwd: ctx.repoRoot, base: 'main' });

  // Fast path: zero code changes (Q&A, research, docs-only) -> exit 0 immediately.
  if (!report.has_code_changes) {
    process.exit(0);
  }

  const sessionId = payload.session_id || payload.sessionId || 'default';
  const counterPath = getStopCounterFile(sessionId, ctx.repoRoot);
  const priorBlocks = readStopCount(counterPath);
  const maxRetries = Number(process.env.HARNESS_STOP_MAX_RETRIES || 2);

  if (report.blockers.length === 0) {
    // Clean pass — reset counter.
    writeStopCount(counterPath, 0);
    if (report.high_risk_files.length > 0) {
      const hrList = report.high_risk_files.map((h) => h.file).join(', ');
      console.log(
        JSON.stringify({
          systemMessage: `[VoiceInput Harness] Preflight passed with 0 blockers. High-risk files modified (verify OpenSpec approval): ${hrList}`,
        }),
      );
    }
    process.exit(0);
  }

  // Loop guard: enforce hard cap of 2 stop blocks per session (and respect stop_hook_active once cap reached).
  if (priorBlocks >= maxRetries) {
    console.log(
      JSON.stringify({
        systemMessage: `[VoiceInput Harness] Stop gate retry limit (${maxRetries}) reached with ${report.blockers.length} unresolved blocker(s). Escalating to user for manual review.`,
      }),
    );
    process.exit(0);
  }

  writeStopCount(counterPath, priorBlocks + 1);

  const summary = report.blockers
    .map((b) => `- [${b.rule}] ${b.file ? `${b.file}${b.line ? `:${b.line}` : ''}: ` : ''}${b.message}`)
    .join('\n');

  const reason = [
    `[VoiceInput Harness Stop Gate (${priorBlocks + 1}/${maxRetries})] Resolve ${report.blockers.length} deterministic blocker(s) before finishing:`,
    summary,
    'Run `./scripts/harness/mr-preflight.sh --format text` after fixing to verify.',
  ].join('\n');

  emitStopBlock(agent, reason);
}

// --- Main ---
const { agent, event } = parseCliArgs(process.argv.slice(2));
const payload = readStdinJson();

if (event === 'session-start') handleSessionStart(agent, payload);
else if (event === 'pre-tool') handlePreTool(agent, payload);
else if (event === 'post-tool') handlePostTool(agent, payload);
else if (event === 'stop') handleStop(agent, payload);
else process.exit(0);
