#!/usr/bin/env node
/**
 * VoiceInput Soft-Constraint Toolchain Doctor (macOS + Windows)
 * Reads `harness.toolchain.json`, detects installed versions, and reports drift
 * without forcing Docker or blocking ordinary local work.
 */
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

function execVersion(cmd, args) {
  try {
    return execFileSync(cmd, args, {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      timeout: 5000,
    }).trim();
  } catch (err) {
    if (err.stdout) return String(err.stdout).trim();
    if (err.stderr) return String(err.stderr).trim();
    return null;
  }
}

function parseSemver(text) {
  if (!text) return null;
  const m = /(\d+)\.(\d+)(?:\.(\d+))?/.exec(text);
  if (!m) return null;
  return [Number(m[1]), Number(m[2]), Number(m[3] || 0)];
}

function compareSemver(a, b) {
  for (let i = 0; i < 3; i += 1) {
    if ((a[i] || 0) !== (b[i] || 0)) return (a[i] || 0) - (b[i] || 0);
  }
  return 0;
}

function probeTool(name) {
  switch (name) {
    case 'node':
      return parseSemver(process.version);
    case 'pnpm':
      return parseSemver(execVersion('pnpm', ['--version']));
    case 'xcode': {
      const out = execVersion('xcodebuild', ['-version']);
      const m = out && /Xcode\s+(\d+\.\d+(?:\.\d+)?)/.exec(out);
      return m ? parseSemver(m[1]) : null;
    }
    case 'swift': {
      const out = execVersion('swift', ['--version']);
      const m = out && /Swift version\s+(\d+\.\d+(?:\.\d+)?)/.exec(out);
      return m ? parseSemver(m[1]) : null;
    }
    case 'xcodegen':
      return parseSemver(execVersion('xcodegen', ['--version']));
    case 'swiftformat':
      return parseSemver(execVersion('swiftformat', ['--version']));
    case 'swiftlint':
      return parseSemver(execVersion('swiftlint', ['version']));
    case 'go': {
      const out = execVersion('go', ['version']);
      const m = out && /go(\d+\.\d+(?:\.\d+)?)/.exec(out);
      return m ? parseSemver(m[1]) : null;
    }
    case 'rustc':
      return parseSemver(execVersion('rustc', ['--version']));
    case 'cargo':
      return parseSemver(execVersion('cargo', ['--version']));
    case 'cmake':
      return parseSemver(execVersion('cmake', ['--version']));
    case 'clang-format':
      return parseSemver(execVersion('clang-format', ['--version']));
    default:
      return null;
  }
}

function formatVer(v) {
  return v ? v.join('.') : 'missing';
}

export function checkToolchain({ repoRoot, modules = null } = {}) {
  const root = repoRoot || process.cwd();
  const manifestPath = path.join(root, 'harness.toolchain.json');
  if (!fs.existsSync(manifestPath)) {
    return { platform: process.platform, arch: os.arch(), results: [], drifts: [], missingForModules: [] };
  }
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  const platform = process.platform;
  const moduleSet = modules ? new Set(modules) : null;

  const results = [];
  const drifts = [];
  const missingForModules = [];

  for (const [name, spec] of Object.entries(manifest.tools || {})) {
    if (Array.isArray(spec.platforms) && !spec.platforms.includes(platform)) {
      continue;
    }
    const minVer = parseSemver(spec.min);
    const detected = probeTool(name);
    const relevantToModules =
      !moduleSet || (spec.required_for_modules || []).some((m) => moduleSet.has(m));

    let status = 'ok';
    if (!detected) {
      status = 'missing';
      if (moduleSet && relevantToModules) {
        missingForModules.push({ tool: name, min: spec.min, recommended: spec.recommended, install_hint: spec.install_hint });
      }
    } else if (minVer && compareSemver(detected, minVer) < 0) {
      status = 'drift';
      drifts.push({
        tool: name,
        detected: formatVer(detected),
        min: spec.min,
        recommended: spec.recommended,
        scope: spec.scope,
        install_hint: spec.install_hint,
        relevant: relevantToModules,
      });
    }

    results.push({
      tool: name,
      scope: spec.scope,
      detected: formatVer(detected),
      min: spec.min,
      recommended: spec.recommended,
      status,
      install_hint: spec.install_hint,
    });
  }

  return {
    platform,
    arch: os.arch(),
    policy: manifest.policy || 'soft-warn',
    results,
    drifts,
    missingForModules,
  };
}

const isDirectRun =
  process.argv[1] &&
  path.resolve(process.argv[1]) === path.resolve(new URL(import.meta.url).pathname);

if (isDirectRun) {
  const args = process.argv.slice(2);
  const format = args.includes('--json') ? 'json' : 'text';
  const strict = args.includes('--strict');
  let repoRoot = process.cwd();
  const cwdIdx = args.indexOf('--cwd');
  if (cwdIdx !== -1 && args[cwdIdx + 1]) repoRoot = path.resolve(args[cwdIdx + 1]);

  const report = checkToolchain({ repoRoot });
  if (format === 'json') {
    console.log(JSON.stringify(report, null, 2));
  } else {
    console.log(`=== VoiceInput Toolchain Doctor (${report.platform}/${report.arch}, policy: ${report.policy}) ===`);
    for (const r of report.results) {
      const tag = r.status === 'ok' ? '[ok]     ' : r.status === 'drift' ? '[drift]  ' : '[missing]';
      const extra =
        r.status === 'ok'
          ? ''
          : r.status === 'drift'
            ? ` (min >= ${r.min}, rec ${r.recommended} -> ${r.install_hint})`
            : ` (min >= ${r.min}, rec ${r.recommended} -> ${r.install_hint})`;
      console.log(`  ${tag} ${r.tool.padEnd(14)} ${r.detected.padEnd(10)} ${r.scope}${extra}`);
    }
    if (report.drifts.length > 0) {
      console.log(`\n[Soft Warning] ${report.drifts.length} installed tool(s) are below the team baseline in harness.toolchain.json.`);
    }
  }
  process.exit(strict && report.drifts.length > 0 ? 1 : 0);
}
