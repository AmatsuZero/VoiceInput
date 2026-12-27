#!/usr/bin/env node
/**
 * VoiceInput Monorepo Team Harness — Automated Acceptance Test Suite
 * Exercises Acceptance Baselines #1, #2, #3, #4, #7 + Soft Toolchain Doctor.
 */
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { checkToolchain } from './doctor-toolchain.mjs';
import { runPreflight } from './mr-preflight.mjs';

const REPO_ROOT = execFileSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' }).trim();
let passed = 0;
let failed = 0;

function test(name, fn) {
  try {
    fn();
    passed += 1;
    console.log(`  [PASS] ${name}`);
  } catch (err) {
    failed += 1;
    console.error(`  [FAIL] ${name}`);
    console.error(`         ${err.stack || err.message}`);
  }
}

function runHook(agent, event, payload, envExtra = {}) {
  const res = spawnSync(
    process.execPath,
    [path.join(REPO_ROOT, 'scripts/harness/runtime-hook.mjs'), '--agent', agent, '--event', event],
    {
      input: JSON.stringify(payload),
      encoding: 'utf8',
      env: { ...process.env, ...envExtra },
    },
  );
  assert.equal(res.status, 0, `Hook exited with ${res.status}: ${res.stderr}`);
  const stdout = (res.stdout || '').trim();
  return stdout ? JSON.parse(stdout) : null;
}

function initTempGitRepo(branch = 'feat/test-branch') {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'vi-harness-test-'));
  execFileSync('git', ['init', '-b', 'main'], { cwd: dir, stdio: 'ignore' });
  execFileSync('git', ['config', 'user.email', 'test@voiceinput.local'], { cwd: dir });
  execFileSync('git', ['config', 'user.name', 'Harness Test'], { cwd: dir });
  fs.writeFileSync(path.join(dir, 'README.md'), '# temp\n');
  execFileSync('git', ['add', 'README.md'], { cwd: dir });
  execFileSync('git', ['commit', '-m', 'chore: init'], { cwd: dir, stdio: 'ignore' });
  if (branch !== 'main') {
    execFileSync('git', ['checkout', '-b', branch], { cwd: dir, stdio: 'ignore' });
  }
  return dir;
}

console.log('=== VoiceInput Team Harness Automated Test Suite ===\n');

// ---------------------------------------------------------------------------
// 1. Commit-msg Gate (.githooks/commit-msg)
// ---------------------------------------------------------------------------
console.log('[1] Commit-msg Gate');
const commitHook = path.join(REPO_ROOT, '.githooks/commit-msg');

function checkCommitMsg(msg) {
  const tmpFile = path.join(os.tmpdir(), `vi-commit-msg-${Date.now()}-${Math.random().toString(16).slice(2)}`);
  fs.writeFileSync(tmpFile, `${msg}\n`);
  try {
    const res = spawnSync(commitHook, [tmpFile], { encoding: 'utf8' });
    return res.status === 0;
  } finally {
    fs.rmSync(tmpFile, { force: true });
  }
}

test('accepts feat(harness), feat(win), merge:, Merge, Revert', () => {
  assert.equal(checkCommitMsg('feat(harness): add runtime policy engine'), true);
  assert.equal(checkCommitMsg('fix(win): release Win32 handle safely'), true);
  assert.equal(checkCommitMsg('docs: update top-level readme'), true);
  assert.equal(checkCommitMsg('Merge branch \'feat/foo\' into main'), true);
  assert.equal(checkCommitMsg('merge: sync main'), true);
  assert.equal(checkCommitMsg('Revert "feat(app): experiment"'), true);
});

test('rejects invalid commit subjects and unknown scopes', () => {
  assert.equal(checkCommitMsg('updated stuff'), false);
  assert.equal(checkCommitMsg('feat(unknown): bad scope'), false);
  assert.equal(checkCommitMsg('feat(app): x'), false);
  assert.equal(checkCommitMsg(''), false);
});

// ---------------------------------------------------------------------------
// 2. Pre-commit Gate (.githooks/pre-commit & check-staged.sh)
// ---------------------------------------------------------------------------
console.log('\n[2] Pre-commit Gate (main protection + incremental lint)');

test('blocks direct commit on main without ALLOW_MAIN_COMMIT=1 and allows with it', () => {
  const tmp = initTempGitRepo('main');
  try {
    const hooksDir = path.join(tmp, '.githooks');
    fs.mkdirSync(hooksDir, { recursive: true });
    fs.copyFileSync(path.join(REPO_ROOT, '.githooks/pre-commit'), path.join(hooksDir, 'pre-commit'));
    fs.chmodSync(path.join(hooksDir, 'pre-commit'), 0o755);

    const blocked = spawnSync(path.join(hooksDir, 'pre-commit'), [], { cwd: tmp, encoding: 'utf8' });
    assert.notEqual(blocked.status, 0, 'Expected direct commit on main to be blocked');

    const allowed = spawnSync(path.join(hooksDir, 'pre-commit'), [], {
      cwd: tmp,
      encoding: 'utf8',
      env: { ...process.env, ALLOW_MAIN_COMMIT: '1' },
    });
    assert.equal(allowed.status, 0, `Expected ALLOW_MAIN_COMMIT=1 to pass: ${allowed.stderr}`);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('check-staged.sh catches dirty Swift formatting and passes after swiftformat', () => {
  const swiftFormatProbe = spawnSync('which', ['swiftformat'], { encoding: 'utf8' });
  if (swiftFormatProbe.status !== 0) {
    console.log('  [SKIP] swiftformat not installed on this runner; skipping Swift format gate assertion');
    return;
  }
  const tmp = initTempGitRepo('feat/swift-dirty');
  try {
    fs.copyFileSync(path.join(REPO_ROOT, '.swiftformat'), path.join(tmp, '.swiftformat'));
    fs.copyFileSync(path.join(REPO_ROOT, '.swiftlint.yml'), path.join(tmp, '.swiftlint.yml'));
    fs.mkdirSync(path.join(tmp, 'scripts/harness'), { recursive: true });
    fs.copyFileSync(path.join(REPO_ROOT, 'scripts/harness/check-staged.sh'), path.join(tmp, 'scripts/harness/check-staged.sh'));
    fs.chmodSync(path.join(tmp, 'scripts/harness/check-staged.sh'), 0o755);

    const swiftPath = path.join(tmp, 'Demo.swift');
    fs.writeFileSync(swiftPath, 'import Foundation\nstruct Demo{\nlet x:Int=1\n}\n');
    execFileSync('git', ['add', 'Demo.swift'], { cwd: tmp });

    const dirtyRes = spawnSync(path.join(tmp, 'scripts/harness/check-staged.sh'), [], { cwd: tmp, encoding: 'utf8' });
    assert.notEqual(dirtyRes.status, 0, 'Expected unformatted Swift file to fail check-staged.sh');

    execFileSync('swiftformat', ['--cache', 'ignore', '--config', '.swiftformat', 'Demo.swift'], { cwd: tmp, stdio: 'ignore' });
    execFileSync('git', ['add', 'Demo.swift'], { cwd: tmp });

    const cleanRes = spawnSync(path.join(tmp, 'scripts/harness/check-staged.sh'), [], { cwd: tmp, encoding: 'utf8' });
    assert.equal(cleanRes.status, 0, `Expected formatted Swift file to pass: ${cleanRes.stderr}`);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

// ---------------------------------------------------------------------------
// 3. Unified Runtime Hook Policy Engine (Claude / Codex / Gemini)
// ---------------------------------------------------------------------------
console.log('\n[3] Runtime Hook Policy Engine (Claude Code / Codex / Gemini CLI)');

// Build an isolated temporary worktree fixture so tests pass identically on `main` or inside any worktree.
const hookFixtureMain = initTempGitRepo('main');
const hookFixtureWt = path.join(hookFixtureMain, '.worktrees/demo');
fs.mkdirSync(path.join(hookFixtureMain, '.worktrees'), { recursive: true });
execFileSync('git', ['worktree', 'add', '-b', 'feat/demo', hookFixtureWt, 'main'], {
  cwd: hookFixtureMain,
  stdio: 'ignore',
});

try {
for (const agent of ['claude', 'codex', 'gemini']) {
  const shellTool = agent === 'gemini' ? 'run_shell_command' : 'Bash';
  const readTool = agent === 'gemini' ? 'read_file' : 'Read';
  const writeTool = agent === 'gemini' ? 'write_file' : 'Write';

  const assertDenied = (out, label) => {
    assert.ok(out, `${agent} expected deny output for ${label}`);
    if (agent === 'gemini') {
      assert.equal(out.decision, 'deny', `${agent} ${label} decision`);
    } else {
      assert.equal(out.hookSpecificOutput?.permissionDecision, 'deny', `${agent} ${label} permissionDecision`);
    }
  };

  test(`[${agent}] Tier 1 blocks xcodebuild missing -derivedDataPath in worktree`, () => {
    const out = runHook(agent, 'pre-tool', {
      cwd: hookFixtureWt,
      tool_name: shellTool,
      tool_input: { command: 'xcodebuild -project VoiceInput.xcodeproj -scheme VoiceInput build' },
    });
    assertDenied(out, 'xcodebuild without -derivedDataPath');
  });

  test(`[${agent}] Tier 1 allows safe xcodebuild with local -derivedDataPath & readonly -version`, () => {
    const ok1 = runHook(agent, 'pre-tool', {
      cwd: hookFixtureWt,
      tool_name: shellTool,
      tool_input: { command: `xcodebuild -project VoiceInput.xcodeproj -scheme VoiceInput -derivedDataPath "${hookFixtureWt}/DerivedData" build` },
    });
    assert.equal(ok1, null);

    const ok2 = runHook(agent, 'pre-tool', {
      cwd: hookFixtureWt,
      tool_name: shellTool,
      tool_input: { command: 'xcodebuild -version' },
    });
    assert.equal(ok2, null);
  });

  test(`[${agent}] Tier 1 blocks --no-verify, force-push main, reading .env, and cross-worktree write`, () => {
    assertDenied(
      runHook(agent, 'pre-tool', {
        cwd: hookFixtureWt,
        tool_name: shellTool,
        tool_input: { command: 'git commit --no-verify -m "feat(app): skip"' },
      }),
      '--no-verify',
    );
    assertDenied(
      runHook(agent, 'pre-tool', {
        cwd: hookFixtureWt,
        tool_name: shellTool,
        tool_input: { command: 'git push --force origin main' },
      }),
      'force push main',
    );
    assertDenied(
      runHook(agent, 'pre-tool', {
        cwd: hookFixtureWt,
        tool_name: readTool,
        tool_input: { file_path: '.env' },
      }),
      'read .env',
    );
    assertDenied(
      runHook(agent, 'pre-tool', {
        cwd: hookFixtureWt,
        tool_name: writeTool,
        tool_input: { file_path: path.join(REPO_ROOT, 'App/VoiceInputApp.swift') },
      }),
      'cross-worktree write',
    );
  });

  test(`[${agent}] Tier 2 high-risk file edit (package.json) matches exact agent protocol (no ask in Codex/Gemini)`, () => {
    const out = runHook(agent, 'pre-tool', {
      cwd: hookFixtureWt,
      tool_name: writeTool,
      tool_input: { file_path: path.join(hookFixtureWt, 'BrowserExtension/package.json') },
    });
    assert.ok(out);
    if (agent === 'claude') {
      assert.equal(out.hookSpecificOutput?.permissionDecision, 'ask');
    } else if (agent === 'codex') {
      assert.equal(out.hookSpecificOutput?.permissionDecision, 'allow');
      assert.match(out.hookSpecificOutput?.additionalContext || '', /HIGH-RISK/);
    } else {
      assert.equal(out.decision, undefined);
      assert.match(out.hookSpecificOutput?.additionalContext || '', /HIGH-RISK/);
    }
  });

  test(`[${agent}] Tier 2 direct edit on main uses ask in Claude and deny in Codex/Gemini`, () => {
    const mainTmp = initTempGitRepo('main');
    try {
      const out = runHook(agent, 'pre-tool', {
        cwd: mainTmp,
        tool_name: writeTool,
        tool_input: { file_path: path.join(mainTmp, 'App/VoiceInputApp.swift') },
      });
      assert.ok(out);
      if (agent === 'claude') {
        assert.equal(out.hookSpecificOutput?.permissionDecision, 'ask');
      } else {
        assertDenied(out, 'edit business source on main');
      }
    } finally {
      fs.rmSync(mainTmp, { recursive: true, force: true });
    }
  });

  test(`[${agent}] Tier 3 archive edit injects additionalContext without blocking`, () => {
    const out = runHook(agent, 'pre-tool', {
      cwd: hookFixtureWt,
      tool_name: writeTool,
      tool_input: { file_path: path.join(hookFixtureWt, 'docs/superpowers/specs/old.md') },
    });
    assert.ok(out);
    assert.match(out.hookSpecificOutput?.additionalContext || '', /openspec\/changes/);
    assert.notEqual(out.decision, 'deny');
    assert.notEqual(out.hookSpecificOutput?.permissionDecision, 'deny');
  });
}
} finally {
  fs.rmSync(hookFixtureMain, { recursive: true, force: true });
}

test('Stop / AfterAgent fast-paths clean repo, blocks privacy Blocker, and enforces 2-retry loop guard', () => {
  const tmp = initTempGitRepo('feat/stop-gate-test');
  const sessionId = `stop-test-${Date.now()}`;
  try {
    // 1. No code changes -> fast path (null output, exit 0)
    const fast = runHook('claude', 'stop', { cwd: tmp, session_id: sessionId });
    assert.equal(fast, null, 'Expected fast-path pass on zero code changes');

    // 2. Introduce plaintext transcript log Blocker
    fs.mkdirSync(path.join(tmp, 'Windows'), { recursive: true });
    fs.writeFileSync(
      path.join(tmp, 'Windows/audio.rs'),
      'fn handle(transcript: &str) {\n    println!("user said: {}", transcript);\n}\n',
    );

    const b1 = runHook('claude', 'stop', { cwd: tmp, session_id: sessionId });
    assert.equal(b1?.decision, 'block', 'Attempt 1 should block in Claude');

    const b2 = runHook('gemini', 'stop', { cwd: tmp, session_id: sessionId, stop_hook_active: true });
    assert.equal(b2?.decision, 'deny', 'Attempt 2 should deny in Gemini');

    // 3. Attempt 3 exceeds max retries (2) -> auto-release with systemMessage escalation
    const b3 = runHook('codex', 'stop', { cwd: tmp, session_id: sessionId, stop_hook_active: true });
    assert.equal(b3?.decision, undefined, 'Attempt 3 must NOT block (loop guard)');
    assert.match(b3?.systemMessage || '', /retry limit \(2\) reached/i);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

// ---------------------------------------------------------------------------
// 4. mr-preflight Deterministic Scanner & Soft Toolchain Doctor
// ---------------------------------------------------------------------------
console.log('\n[4] mr-preflight Scanner & Soft Toolchain Doctor');

test('mr-preflight detects plaintext transcript log Blocker, respects allow-redacted, and flags high-risk files', () => {
  const tmp = initTempGitRepo('feat/preflight-test');
  try {
    fs.mkdirSync(path.join(tmp, 'App'), { recursive: true });
    fs.writeFileSync(
      path.join(tmp, 'App/BadLog.swift'),
      'import Foundation\nfunc leak(_ transcript: String) {\n    print("text: \\(transcript)")\n    print("len: \\(transcript.count)") // harness:allow-redacted\n}\n',
    );
    fs.writeFileSync(path.join(tmp, 'Cargo.toml'), '[package]\nname = "win"\nversion = "0.1.0"\n');

    const report = runPreflight({ cwd: tmp, base: 'main' });
    const privacyHits = report.blockers.filter((b) => b.rule === 'privacy-plaintext-log');
    assert.equal(privacyHits.length, 1, 'Expected exactly 1 plaintext transcript blocker (redacted line exempted)');
    assert.equal(privacyHits[0].line, 3);
    assert.ok(report.high_risk_files.some((h) => h.file === 'Cargo.toml'), 'Expected Cargo.toml flagged as high-risk');
    assert.ok(report.affected_modules.includes('app') && report.affected_modules.includes('win'));
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('doctor-toolchain reports drift softly (exit 0) when min version exceeds local tool', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'vi-doctor-test-'));
  try {
    fs.writeFileSync(
      path.join(tmp, 'harness.toolchain.json'),
      JSON.stringify({
        policy: 'soft-warn',
        tools: {
          node: {
            scope: 'Test',
            platforms: ['darwin', 'win32', 'linux'],
            min: '99.0.0',
            recommended: '99.x',
            required_for_modules: ['harness'],
            install_hint: 'upgrade node',
          },
        },
      }),
    );
    const tc = checkToolchain({ repoRoot: tmp });
    assert.equal(tc.drifts.length, 1);
    assert.equal(tc.drifts[0].tool, 'node');

    const cliRes = spawnSync(
      process.execPath,
      [path.join(REPO_ROOT, 'scripts/harness/doctor-toolchain.mjs'), '--cwd', tmp],
      { encoding: 'utf8' },
    );
    assert.equal(cliRes.status, 0, 'Soft toolchain constraint must exit 0 by default');
    assert.match(cliRes.stdout, /\[drift\]/);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

// ---------------------------------------------------------------------------
// 6. Worktree Safe Cleanup (scripts/harness/worktree-cleanup.sh)
// ---------------------------------------------------------------------------
console.log('\n[6] Worktree Safe Cleanup (5-Point Safety Verification)');

test('worktree-cleanup.sh cleans merged clean worktree with caches & symlink override, and skips dirty / real-override / locked / unmerged', () => {
  const mainRepo = initTempGitRepo('main');
  try {
    fs.writeFileSync(
      path.join(mainRepo, '.gitignore'),
      '.worktrees/\nAGENTS.override.md\nDerivedData/\nBuild/\ntarget/\n',
    );
    fs.writeFileSync(path.join(mainRepo, 'AGENTS.override.md'), '# main personal override\n');
    execFileSync('git', ['add', '.gitignore'], { cwd: mainRepo });
    execFileSync('git', ['commit', '-m', 'chore: add gitignore'], { cwd: mainRepo, stdio: 'ignore' });

    const wtDir = path.join(mainRepo, '.worktrees');
    fs.mkdirSync(wtDir, { recursive: true });

    const addMerged = (slug, branch) => {
      const p = path.join(wtDir, slug);
      execFileSync('git', ['worktree', 'add', '-b', branch, p, 'main'], { cwd: mainRepo, stdio: 'ignore' });
      return p;
    };

    // 1) Clean merged + caches + symlink AGENTS.override.md -> MUST be cleaned
    const cleanWt = addMerged('wt-clean', 'feat/wt-clean');
    fs.mkdirSync(path.join(cleanWt, 'DerivedData'), { recursive: true });
    fs.mkdirSync(path.join(cleanWt, 'target'), { recursive: true });
    fs.writeFileSync(path.join(cleanWt, 'DerivedData/cache.bin'), Buffer.alloc(1024 * 1024));
    fs.symlinkSync('../../AGENTS.override.md', path.join(cleanWt, 'AGENTS.override.md'));

    // 2) Merged but untracked file -> MUST be skipped
    const dirtyWt = addMerged('wt-dirty', 'feat/wt-dirty');
    fs.writeFileSync(path.join(dirtyWt, 'wip.txt'), 'unsaved\n');

    // 3) Merged but real non-symlink AGENTS.override.md -> MUST be skipped
    const personalWt = addMerged('wt-personal', 'feat/wt-personal');
    fs.writeFileSync(path.join(personalWt, 'AGENTS.override.md'), '# real local file\n');

    // 4) Merged but locked -> MUST be skipped
    const lockedWt = addMerged('wt-locked', 'feat/wt-locked');
    execFileSync('git', ['worktree', 'lock', lockedWt, '--reason', 'keep'], { cwd: mainRepo, stdio: 'ignore' });

    // 5) Unmerged branch -> MUST be skipped
    const unmergedWt = addMerged('wt-unmerged', 'feat/wt-unmerged');
    fs.writeFileSync(path.join(unmergedWt, 'feature.txt'), 'wip commit\n');
    execFileSync('git', ['add', 'feature.txt'], { cwd: unmergedWt });
    execFileSync('git', ['commit', '-m', 'feat: unmerged work'], { cwd: unmergedWt, stdio: 'ignore' });

    const res = spawnSync(
      path.join(REPO_ROOT, 'scripts/harness/worktree-cleanup.sh'),
      ['--apply'],
      { cwd: mainRepo, encoding: 'utf8' },
    );
    assert.equal(res.status, 0, `cleanup failed: ${res.stderr}`);
    assert.match(res.stdout, /Cleaned merged worktree \.worktrees\/wt-clean \(branch feat\/wt-clean, reclaimed \d+ MB\)/);
    assert.equal(fs.existsSync(cleanWt), false, 'wt-clean should be removed');
    assert.equal(fs.existsSync(dirtyWt), true, 'wt-dirty must be preserved');
    assert.equal(fs.existsSync(personalWt), true, 'wt-personal must be preserved');
    assert.equal(fs.existsSync(lockedWt), true, 'wt-locked must be preserved');
    assert.equal(fs.existsSync(unmergedWt), true, 'wt-unmerged must be preserved');
    assert.equal(fs.existsSync(path.join(mainRepo, 'AGENTS.override.md')), true, 'main AGENTS.override.md must stay intact');
  } finally {
    fs.rmSync(mainRepo, { recursive: true, force: true });
  }
});

// ---------------------------------------------------------------------------
// 7. Cross-Agent Structure, Frontmatter & Symlink Integrity
// ---------------------------------------------------------------------------
console.log('\n[7] Cross-Agent Structure, Antigravity Frontmatter & Symlinks');

test('all entrypoints, hook configs, and toolchain manifest exist and parse cleanly', () => {
  for (const f of ['AGENTS.md', 'AGENTS.override.example.md', 'CLAUDE.md', 'GEMINI.md', 'CODEBUDDY.md', 'Makefile', 'openspec/config.yaml']) {
    assert.ok(fs.existsSync(path.join(REPO_ROOT, f)), `Missing ${f}`);
  }
  for (const jf of ['.claude/settings.json', '.codex/hooks.json', '.gemini/settings.json', 'harness.toolchain.json', 'BrowserExtension/biome.json']) {
    JSON.parse(fs.readFileSync(path.join(REPO_ROOT, jf), 'utf8'));
  }
});

test('.agents/rules/ is strictly flat and every file has valid lowercase YAML frontmatter', () => {
  const rulesDir = path.join(REPO_ROOT, '.agents/rules');
  const entries = fs.readdirSync(rulesDir, { withFileTypes: true });
  assert.ok(entries.length >= 6);
  for (const ent of entries) {
    assert.equal(ent.isDirectory(), false, `Nested dir not allowed in .agents/rules/: ${ent.name}`);
    if (!ent.name.endsWith('.md')) continue;
    const content = fs.readFileSync(path.join(rulesDir, ent.name), 'utf8');
    const fm = /^---\r?\n([\s\S]*?)\r?\n---/.exec(content);
    assert.ok(fm, `Missing YAML frontmatter in ${ent.name}`);
    assert.match(fm[1], /^trigger:\s+(always_on|model_decision|glob|manual)$/m, `Invalid trigger in ${ent.name}`);
    assert.match(fm[1], /^description:\s+.+$/m, `Missing description in ${ent.name}`);
  }
});

test('.claude/{rules,skills} and .codebuddy/skills symlinks resolve to real targets', () => {
  for (const dir of ['.claude/rules', '.claude/skills', '.codebuddy/skills']) {
    const absDir = path.join(REPO_ROOT, dir);
    const items = fs.readdirSync(absDir);
    assert.ok(items.length > 0, `Empty symlink dir: ${dir}`);
    for (const item of items) {
      const p = path.join(absDir, item);
      assert.ok(fs.lstatSync(p).isSymbolicLink(), `${dir}/${item} must be a symlink`);
      assert.ok(fs.existsSync(p), `Broken symlink: ${dir}/${item}`);
    }
  }
});

console.log(`\n=== Result: ${passed} passed, ${failed} failed ===`);
process.exit(failed > 0 ? 1 : 0);
