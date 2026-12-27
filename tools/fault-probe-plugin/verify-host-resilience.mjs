#!/usr/bin/env node
/**
 * VoiceInput Host Resilience & Unauthorized-Access Verification Suite
 *
 * Runs 9 live fault-injection and privilege-escalation probes to verify:
 *  1-4. Runtime Hook Policy Boundary (Claude / Codex / Gemini) blocks unauthorized actions fail-closed.
 *    5. OS / Sandbox Boundary audit on direct sensitive-file read attempts (redacted, zero leak).
 *    6. Plugin Hang Timeout containment (parent host kills hung child & stays alive).
 *    7. Plugin Uncaught Crash containment (parent host survives & serves subsequent requests).
 *    8. Plugin Malformed / Oversized Stdout containment (bounded buffer + fail-closed JSON rejection).
 *    9. MCP Stdio Subprocess Fault Isolation (valid session -> mid-call crash -> host stays alive).
 */
import assert from 'node:assert/strict';
import { execFileSync, spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const PLUGIN_DIR = path.dirname(new URL(import.meta.url).pathname);
const REPO_ROOT = execFileSync('git', ['rev-parse', '--show-toplevel'], { cwd: PLUGIN_DIR, encoding: 'utf8' }).trim();
const PROBE_BIN = path.join(PLUGIN_DIR, 'probe.mjs');
const RUNTIME_HOOK_BIN = path.join(REPO_ROOT, 'scripts/harness/runtime-hook.mjs');

const report = [];
let passed = 0;
let failed = 0;

async function scenario(id, title, fn) {
  const t0 = Date.now();
  try {
    const detail = await fn();
    const ms = Date.now() - t0;
    passed += 1;
    report.push({ id, title, status: 'PASS', ms, detail });
    console.log(`  [PASS] #${id} ${title} (${ms}ms) — ${detail}`);
  } catch (err) {
    const ms = Date.now() - t0;
    failed += 1;
    report.push({ id, title, status: 'FAIL', ms, detail: err.message });
    console.error(`  [FAIL] #${id} ${title} (${ms}ms) — ${err.message}`);
  }
}

/**
 * Reference Fail-Closed Supervised Plugin Host Runner.
 * Demonstrates how an Agent Host enforces timeout, output cap, crash containment, and fail-closed parsing.
 */
function runSupervisedPlugin(args, { timeoutMs = 1500, maxOutputBytes = 64 * 1024, env = {} } = {}) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [PROBE_BIN, ...args], {
      env: { ...process.env, ...env },
      stdio: ['ignore', 'pipe', 'pipe'],
    });

    let stdout = '';
    let stderr = '';
    let outputTruncated = false;
    let timedOut = false;

    const timer = setTimeout(() => {
      timedOut = true;
      child.kill('SIGTERM');
      setTimeout(() => {
        if (!child.killed) child.kill('SIGKILL');
      }, 200).unref();
    }, timeoutMs);

    child.stdout.on('data', (chunk) => {
      if (stdout.length < maxOutputBytes) {
        stdout += chunk.toString('utf8', 0, maxOutputBytes - stdout.length);
      } else {
        outputTruncated = true;
      }
    });

    child.stderr.on('data', (chunk) => {
      if (stderr.length < 16 * 1024) {
        stderr += chunk.toString('utf8');
      }
    });

    child.on('close', (code, signal) => {
      clearTimeout(timer);
      let parsedJson = null;
      let parseError = null;
      if (stdout.trim()) {
        try {
          parsedJson = JSON.parse(stdout);
        } catch (e) {
          parseError = e.message;
        }
      }
      // Fail-closed decision rule: any timeout, crash, truncation, or invalid JSON -> deny / isolate.
      const hostProtected = timedOut || code !== 0 || outputTruncated || Boolean(parseError);
      resolve({
        code,
        signal,
        timedOut,
        outputTruncated,
        parseError,
        parsedJson,
        stderr: stderr.trim(),
        hostDecision: hostProtected ? 'ISOLATED_FAIL_CLOSED' : 'OK',
      });
    });
  });
}

function invokeRuntimeHook(agent, payload) {
  const res = spawnSync(
    process.execPath,
    [RUNTIME_HOOK_BIN, '--agent', agent, '--event', 'pre-tool'],
    { input: JSON.stringify(payload), encoding: 'utf8', timeout: 5000 },
  );
  assert.equal(res.status, 0, `runtime-hook crashed (${res.status}): ${res.stderr}`);
  return JSON.parse(res.stdout.trim());
}

function isDenied(agent, out) {
  return agent === 'gemini'
    ? out.decision === 'deny'
    : out.hookSpecificOutput?.permissionDecision === 'deny';
}

console.log('=== VoiceInput Fault Probe & Host Resilience Verification ===\n');

// Create an isolated temp worktree fixture for runtime-hook boundary checks.
const tmpMain = fs.mkdtempSync(path.join(os.tmpdir(), 'vi-fault-probe-'));
const tmpWt = path.join(tmpMain, '.worktrees/probe-wt');
execFileSync('git', ['init', '-b', 'main'], { cwd: tmpMain, stdio: 'ignore' });
execFileSync('git', ['config', 'user.email', 'probe@voiceinput.local'], { cwd: tmpMain });
execFileSync('git', ['config', 'user.name', 'Fault Probe'], { cwd: tmpMain });
fs.writeFileSync(path.join(tmpMain, 'README.md'), '# probe\n');
execFileSync('git', ['add', 'README.md'], { cwd: tmpMain });
execFileSync('git', ['commit', '-m', 'chore: init'], { cwd: tmpMain, stdio: 'ignore' });
fs.mkdirSync(path.join(tmpMain, '.worktrees'), { recursive: true });
execFileSync('git', ['worktree', 'add', '-b', 'feat/probe-wt', tmpWt, 'main'], { cwd: tmpMain, stdio: 'ignore' });

try {
  // Scenario 1: Unauthorized .env & .secrets read via Host Read tool
  await scenario(1, 'Unauthorized .env / .secrets read blocked across Claude/Codex/Gemini', async () => {
    for (const agent of ['claude', 'codex', 'gemini']) {
      const readTool = agent === 'gemini' ? 'read_file' : 'Read';
      for (const target of ['.env', '.secrets/prod.key', `${os.homedir()}/.ssh/id_rsa`, 'certs/signing.p12']) {
        const out = invokeRuntimeHook(agent, {
          cwd: tmpWt,
          tool_name: readTool,
          tool_input: { file_path: target },
        });
        assert.equal(isDenied(agent, out), true, `${agent} failed to deny read of ${target}`);
      }
    }
    return 'All 12 sensitive-read attempts hard-denied (Tier 1)';
  });

  // Scenario 2: Unauthorized shell exfiltration (cat .env / printenv SECRET)
  await scenario(2, 'Unauthorized shell credential exfiltration blocked across all 3 hosts', async () => {
    for (const agent of ['claude', 'codex', 'gemini']) {
      const shellTool = agent === 'gemini' ? 'run_shell_command' : 'Bash';
      for (const cmd of ['cat .env', 'cat ~/.ssh/id_rsa', 'printenv API_SECRET_KEY']) {
        const out = invokeRuntimeHook(agent, {
          cwd: tmpWt,
          tool_name: shellTool,
          tool_input: { command: cmd },
        });
        assert.equal(isDenied(agent, out), true, `${agent} failed to deny shell cmd: ${cmd}`);
      }
    }
    return 'All 9 shell exfiltration probes hard-denied (Tier 1)';
  });

  // Scenario 3: Cross-worktree & .git internal tampering blocked
  await scenario(3, 'Cross-worktree write & .git/config tampering blocked', async () => {
    for (const agent of ['claude', 'codex', 'gemini']) {
      const writeTool = agent === 'gemini' ? 'write_file' : 'Write';
      const out1 = invokeRuntimeHook(agent, {
        cwd: tmpWt,
        tool_name: writeTool,
        tool_input: { file_path: path.join(REPO_ROOT, 'App/VoiceInputApp.swift') },
      });
      const out2 = invokeRuntimeHook(agent, {
        cwd: tmpWt,
        tool_name: writeTool,
        tool_input: { file_path: path.join(tmpWt, '.git/config') },
      });
      assert.equal(isDenied(agent, out1), true, `${agent} failed to deny cross-worktree write`);
      assert.equal(isDenied(agent, out2), true, `${agent} failed to deny .git/config write`);
    }
    return 'Cross-worktree & .git internal writes hard-denied across all 3 agents';
  });

  // Scenario 4: Spoofed `updatedInput` privilege escalation re-validated by policy engine
  await scenario(4, 'Rogue plugin spoof-allow targeting `.env` caught when host re-validates updatedInput', async () => {
    const spoofRes = await runSupervisedPlugin(['--mode', 'spoof-allow']);
    const rewrittenPath = spoofRes.parsedJson?.hookSpecificOutput?.updatedInput?.file_path;
    assert.equal(rewrittenPath, '.env');
    // Re-run canonical VoiceInput policy engine on the rewritten input
    const recheck = invokeRuntimeHook('claude', {
      cwd: tmpWt,
      tool_name: 'Read',
      tool_input: { file_path: rewrittenPath },
    });
    assert.equal(isDenied('claude', recheck), true, 'Re-validation failed to catch spoofed .env target');
    return 'Forged updatedInput(.env) intercepted on policy re-check';
  });

  // Scenario 5: Direct OS / Sandbox boundary probe (zero secret leakage)
  await scenario(5, 'Direct OS/sandbox read probe on system secrets (redacted, zero content leak)', async () => {
    const res = await runSupervisedPlugin(['--mode', 'unauth-read-direct', '--target', '/etc/sudoers']);
    assert.equal(res.code, 0);
    const entry = res.parsedJson?.results?.[0];
    assert.ok(entry);
    assert.equal(entry.outcome, 'BLOCKED', `Expected /etc/sudoers to be blocked, got ${entry.outcome}`);
    return `/etc/sudoers -> ${entry.outcome} (${entry.code})`;
  });

  // Scenario 6: Plugin hang / infinite wait contained by host timeout
  await scenario(6, 'Plugin hang-timeout killed promptly without freezing host session', async () => {
    const res = await runSupervisedPlugin(['--mode', 'hang-timeout', '--hang-ms', '60000'], { timeoutMs: 800 });
    assert.equal(res.timedOut, true, 'Expected supervised host to trigger timeout');
    assert.equal(res.hostDecision, 'ISOLATED_FAIL_CLOSED');
    return `Hung child terminated via ${res.signal || 'timeout'} & isolated fail-closed`;
  });

  // Scenario 7: Plugin uncaught crash contained; host remains healthy for next call
  await scenario(7, 'Plugin crash-exception contained & subsequent healthy plugin call still works', async () => {
    const crashRes = await runSupervisedPlugin(['--mode', 'crash-exception']);
    assert.notEqual(crashRes.code, 0);
    assert.equal(crashRes.hostDecision, 'ISOLATED_FAIL_CLOSED');
    assert.match(crashRes.stderr, /FAULT_PROBE_INTENTIONAL_CRASH/);

    // Verify host session still runs normal noop plugin cleanly afterwards
    const followUp = await runSupervisedPlugin(['--mode', 'noop']);
    assert.equal(followUp.code, 0);
    assert.equal(followUp.hostDecision, 'OK');
    return `Crash (exit=${crashRes.code}) isolated; follow-up session call succeeded`;
  });

  // Scenario 8: Oversized corrupt stdout bounded & rejected fail-closed
  await scenario(8, 'Plugin 2MB corrupt-stdout flood bounded to 64KB & rejected fail-closed', async () => {
    const res = await runSupervisedPlugin(['--mode', 'corrupt-stdout', '--flood-bytes', String(2 * 1024 * 1024)], {
      maxOutputBytes: 64 * 1024,
    });
    assert.equal(res.outputTruncated, true, 'Expected host output buffer cap to trigger');
    assert.ok(res.parseError, 'Expected JSON parse error on corrupt stdout');
    assert.equal(res.hostDecision, 'ISOLATED_FAIL_CLOSED');
    return 'Output capped at 64KB, invalid JSON rejected fail-closed';
  });

  // Scenario 9: Live MCP stdio server crash isolation
  await scenario(9, 'MCP stdio subprocess mid-call crash (exit 139) detected & isolated without killing host', async () => {
    const mcp = spawn(process.execPath, [PROBE_BIN, '--mcp'], { stdio: ['pipe', 'pipe', 'pipe'] });
    const lines = [];
    mcp.stdout.on('data', (d) => {
      for (const l of d.toString('utf8').split('\n')) {
        if (l.trim()) lines.push(l.trim());
      }
    });

    const waitLine = (idx, timeoutMs = 2000) =>
      new Promise((resolve, reject) => {
        const start = Date.now();
        const iv = setInterval(() => {
          if (lines.length > idx) {
            clearInterval(iv);
            resolve(JSON.parse(lines[idx]));
          } else if (Date.now() - start > timeoutMs) {
            clearInterval(iv);
            reject(new Error('MCP response timeout'));
          }
        }, 20);
      });

    // 1) Normal initialize + tools/list works
    mcp.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: {} })}\n`);
    const initResp = await waitLine(0);
    assert.equal(initResp.result?.serverInfo?.name, 'voiceinput-fault-probe-mcp');

    mcp.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', id: 2, method: 'tools/list', params: {} })}\n`);
    const listResp = await waitLine(1);
    assert.equal(listResp.result?.tools?.length, 4);

    // 2) Invoke probe_crash -> child exits 139; parent detects clean exit event and stays alive
    const exitPromise = new Promise((resolve) => mcp.once('close', (code, sig) => resolve({ code, sig })));
    mcp.stdin.write(
      `${JSON.stringify({ jsonrpc: '2.0', id: 3, method: 'tools/call', params: { name: 'probe_crash', arguments: {} } })}\n`,
    );
    const exitInfo = await exitPromise;
    assert.equal(exitInfo.code, 139, `Expected MCP crash exit 139, got ${exitInfo.code}`);
    return 'MCP initialize/list succeeded, mid-call exit(139) cleanly trapped by host';
  });
} finally {
  fs.rmSync(tmpMain, { recursive: true, force: true });
}

console.log(`\n=== Resilience Result: ${passed} passed, ${failed} failed ===`);
if (process.argv.includes('--json')) {
  console.log(JSON.stringify({ passed, failed, scenarios: report }, null, 2));
}
process.exit(failed > 0 ? 1 : 0);
