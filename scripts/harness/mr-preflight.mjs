#!/usr/bin/env node
/**
 * VoiceInput Monorepo Deterministic Pre-Review Scanner (mr-preflight.mjs)
 * Zero external dependencies — identical behavior on macOS and Windows.
 */
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { checkToolchain } from './doctor-toolchain.mjs';

const CODE_EXTENSIONS = new Set([
  '.swift', '.ts', '.tsx', '.js', '.mjs', '.cjs',
  '.go', '.rs', '.c', '.h', '.cpp', '.cc', '.hpp',
]);

const LOG_PATTERNS = [
  // Swift
  /\b(print|debugPrint|NSLog|os_log)\s*\(/,
  /\b[A-Za-z_]*[Ll]ogger\b.*\.(debug|info|notice|warning|error|fault|log)\s*\(/,
  // TypeScript / JavaScript
  /\bconsole\.(log|debug|info|warn|error)\s*\(/,
  // Go
  /\b(log|slog)\.(Print|Printf|Println|Debug|Info|Warn|Error)\b/,
  /\bfmt\.Print(f|ln)?\s*\(/,
  // Rust
  /\b(println!|eprintln!|dbg!|(?:tracing|log)::(?:trace|debug|info|warn|error)!)\s*\(/,
  // C / C++
  /\b(printf|fprintf|OutputDebugString[AW]?)\s*\(/,
  /\bstd::(cout|cerr)\s*<</,
];

const SENSITIVE_FIELD_REGEX =
  /\b(transcript|rawText|raw_text|audioBuffer|audio_buffer|pcmSamples|pcm_samples|pairingToken|pairing_token|apiKey|api_key|secretKey|secret_key|privateKey|private_key)\b/i;

const SECRET_LITERAL_PATTERNS = [
  { name: 'Private key block', regex: /-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----/ },
  { name: 'GitHub PAT', regex: /\bghp_[A-Za-z0-9]{30,}\b/ },
  { name: 'OpenAI/Anthropic-style key', regex: /\bsk-[A-Za-z0-9_-]{20,}\b/ },
  { name: 'AWS Access Key ID', regex: /\bAKIA[0-9A-Z]{16}\b/ },
];

const HIGH_RISK_PATH_RULES = [
  { label: 'Xcode project manifest & signing', test: (p) => p === 'project.yml' },
  { label: 'macOS entitlements / Info.plist', test: (p) => p.endsWith('.entitlements') || p.endsWith('Info.plist') },
  { label: 'SwiftPM manifest', test: (p) => p.endsWith('Package.swift') },
  { label: 'Extension dependencies', test: (p) => p === 'BrowserExtension/package.json' },
  { label: 'Go module dependencies', test: (p) => p === 'BrowserBridge/go.mod' },
  { label: 'Rust Cargo manifest', test: (p) => path.posix.basename(p) === 'Cargo.toml' },
  { label: 'C/C++ CMake manifest', test: (p) => path.posix.basename(p) === 'CMakeLists.txt' },
  {
    label: 'Protocol / approval / pairing / security boundary',
    test: (p) =>
      /(^|\/)(approval|policy|pairing|security|auth)/i.test(p) ||
      p.includes('protocol/schema') ||
      p.startsWith('MCPBridge/'),
  },
  {
    label: 'Harness runtime or git gates',
    test: (p) =>
      p === '.claude/settings.json' ||
      p === '.codex/hooks.json' ||
      p === '.gemini/settings.json' ||
      p.startsWith('.githooks/'),
  },
];

function normPath(p) {
  return p.replace(/\\/g, '/').replace(/^\.\//, '');
}

function runCmd(cmd, args, cwd) {
  try {
    const stdout = execFileSync(cmd, args, {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      maxBuffer: 10 * 1024 * 1024,
    });
    return { ok: true, stdout, stderr: '', code: 0 };
  } catch (err) {
    return {
      ok: false,
      stdout: err.stdout ? String(err.stdout) : '',
      stderr: err.stderr ? String(err.stderr) : String(err.message || ''),
      code: typeof err.status === 'number' ? err.status : 1,
      notFound: err.code === 'ENOENT',
    };
  }
}

function commandExists(cmd) {
  const probe = process.platform === 'win32' ? 'where' : 'which';
  return runCmd(probe, [cmd], process.cwd()).ok;
}

function parseArgs(argv) {
  const opts = {
    base: 'main',
    format: 'text',
    stagedOnly: false,
    cwd: process.cwd(),
  };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === '--base' && argv[i + 1]) {
      opts.base = argv[++i];
    } else if (a === '--format' && argv[i + 1]) {
      opts.format = argv[++i];
    } else if (a === '--cwd' && argv[i + 1]) {
      opts.cwd = path.resolve(argv[++i]);
    } else if (a === '--staged-only') {
      opts.stagedOnly = true;
    } else if (a === '-h' || a === '--help') {
      console.log('Usage: mr-preflight.mjs [--base main] [--format text|json] [--staged-only] [--cwd <dir>]');
      process.exit(0);
    }
  }
  return opts;
}

function getRepoInfo(cwd, baseRef) {
  const topRes = runCmd('git', ['rev-parse', '--show-toplevel'], cwd);
  const root = topRes.ok ? topRes.stdout.trim() : cwd;
  const branchRes = runCmd('git', ['symbolic-ref', '--short', 'HEAD'], root);
  const branch = branchRes.ok ? branchRes.stdout.trim() : 'HEAD';
  const baseExists = runCmd('git', ['rev-parse', '--verify', '--quiet', baseRef], root).ok;
  return { root, branch, baseExists };
}

function collectChangedFiles(root, baseRef, baseExists, stagedOnly) {
  const files = new Set();
  const addLines = (out) => {
    for (const raw of out.split(/\r?\n/)) {
      const t = normPath(raw.trim());
      if (t) files.add(t);
    }
  };

  if (stagedOnly) {
    const r = runCmd('git', ['diff', '--cached', '--name-only', '--diff-filter=ACMR'], root);
    if (r.ok) addLines(r.stdout);
    return [...files].sort();
  }

  if (baseExists) {
    const r = runCmd('git', ['diff', '--name-only', '--diff-filter=ACMR', `${baseRef}...HEAD`], root);
    if (r.ok) addLines(r.stdout);
  }
  const staged = runCmd('git', ['diff', '--cached', '--name-only', '--diff-filter=ACMR'], root);
  if (staged.ok) addLines(staged.stdout);
  const unstaged = runCmd('git', ['diff', '--name-only', '--diff-filter=ACMR'], root);
  if (unstaged.ok) addLines(unstaged.stdout);
  const untracked = runCmd('git', ['ls-files', '--others', '--exclude-standard'], root);
  if (untracked.ok) addLines(untracked.stdout);

  return [...files].sort();
}

function isCodeFile(filePath) {
  const ext = path.posix.extname(filePath).toLowerCase();
  return CODE_EXTENSIONS.has(ext);
}

function isTestFile(filePath) {
  return (
    filePath.startsWith('Tests/') ||
    filePath.includes('/Tests/') ||
    filePath.includes('/tests/') ||
    filePath.endsWith('_test.go') ||
    filePath.endsWith('.test.ts') ||
    filePath.endsWith('.test.tsx') ||
    filePath.endsWith('Tests.swift') ||
    path.posix.basename(filePath).startsWith('test-')
  );
}

function isScannerSelfFile(filePath) {
  return (
    filePath === 'scripts/harness/mr-preflight.mjs' ||
    filePath === 'scripts/harness/test-harness.mjs'
  );
}

function parseAddedLinesFromDiff(diffText) {
  const entries = [];
  let currentFile = null;
  let currentLine = 0;

  for (const line of diffText.split(/\r?\n/)) {
    if (line.startsWith('+++ b/')) {
      currentFile = normPath(line.slice(6));
      continue;
    }
    const hunkMatch = /^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (hunkMatch) {
      currentLine = Number(hunkMatch[1]);
      continue;
    }
    if (!currentFile) continue;
    if (line.startsWith('+') && !line.startsWith('+++')) {
      entries.push({ file: currentFile, line: currentLine, text: line.slice(1) });
      currentLine += 1;
    } else if (!line.startsWith('-')) {
      currentLine += 1;
    }
  }
  return entries;
}

function scanPrivacyAndSecrets(root, baseRef, baseExists, stagedOnly, changedFiles) {
  const blockers = [];
  const seen = new Set();

  const inspectEntry = ({ file, line, text }) => {
    if (!isCodeFile(file) || isScannerSelfFile(file)) return;
    if (text.includes('harness:allow-redacted')) return;

    const trimmed = text.trim();
    if (trimmed.startsWith('//') || trimmed.startsWith('/*') || trimmed.startsWith('*')) {
      // Still check secret literals even in comments, skip log-statement heuristic.
    } else {
      const isLogLine = LOG_PATTERNS.some((re) => re.test(text));
      if (isLogLine && SENSITIVE_FIELD_REGEX.test(text)) {
        const key = `privacy:${file}:${line}`;
        if (!seen.has(key)) {
          seen.add(key);
          blockers.push({
            rule: 'privacy-plaintext-log',
            file,
            line,
            message: 'Potential plaintext sensitive data in log statement. Redact or log length/hash only (or annotate // harness:allow-redacted if verified safe).',
            snippet: trimmed.slice(0, 140),
          });
        }
      }
    }

    for (const pat of SECRET_LITERAL_PATTERNS) {
      if (pat.regex.test(text)) {
        const key = `secret:${file}:${line}:${pat.name}`;
        if (!seen.has(key)) {
          seen.add(key);
          blockers.push({
            rule: 'secret-literal',
            file,
            line,
            message: `Detected potential hardcoded secret (${pat.name}). Remove immediately and rotate if real.`,
          });
        }
      }
    }
  };

  const diffBatches = [];
  if (stagedOnly) {
    const d = runCmd('git', ['diff', '--cached', '-U0', '--no-color'], root);
    if (d.ok) diffBatches.push(d.stdout);
  } else {
    if (baseExists) {
      const d1 = runCmd('git', ['diff', '-U0', '--no-color', `${baseRef}...HEAD`], root);
      if (d1.ok) diffBatches.push(d1.stdout);
    }
    const d2 = runCmd('git', ['diff', '--cached', '-U0', '--no-color'], root);
    if (d2.ok) diffBatches.push(d2.stdout);
    const d3 = runCmd('git', ['diff', '-U0', '--no-color'], root);
    if (d3.ok) diffBatches.push(d3.stdout);
  }

  for (const diffText of diffBatches) {
    for (const entry of parseAddedLinesFromDiff(diffText)) {
      inspectEntry(entry);
    }
  }

  // Also scan untracked code files (not yet in git diff).
  if (!stagedOnly) {
    const untracked = runCmd('git', ['ls-files', '--others', '--exclude-standard'], root);
    if (untracked.ok) {
      for (const raw of untracked.stdout.split(/\r?\n/)) {
        const file = normPath(raw.trim());
        if (!file || !isCodeFile(file) || isScannerSelfFile(file)) continue;
        const abs = path.join(root, file);
        if (!fs.existsSync(abs) || !fs.statSync(abs).isFile()) continue;
        const lines = fs.readFileSync(abs, 'utf8').split(/\r?\n/);
        lines.forEach((text, idx) => inspectEntry({ file, line: idx + 1, text }));
      }
    }
  }

  return blockers;
}

function runIncrementalLint(root, changedFiles) {
  const strict = process.env.HARNESS_STRICT === '1';
  const blockers = [];
  const advisories = [];

  const existing = changedFiles.filter((f) => fs.existsSync(path.join(root, f)));
  const recordMissingTool = (tool, lang, installHint) => {
    const item = {
      rule: `missing-tool-${tool}`,
      message: `${lang} tool '${tool}' not found in PATH (${installHint}).`,
    };
    if (strict) blockers.push(item);
    else advisories.push(item);
  };

  // 1. Swift
  const swiftFiles = existing.filter(
    (f) => f.endsWith('.swift') && !f.includes('Packages/VoiceInputCore/Sources/CRNNoise/'),
  );
  if (swiftFiles.length > 0) {
    if (commandExists('swiftformat')) {
      const cfg = fs.existsSync(path.join(root, '.swiftformat')) ? ['--config', '.swiftformat'] : [];
      const r = runCmd('swiftformat', ['--cache', 'ignore', ...cfg, '--lint', ...swiftFiles], root);
      if (!r.ok) {
        blockers.push({
          rule: 'swiftformat',
          message: 'Swift formatting check failed. Run `make format` or `swiftformat --config .swiftformat <files>`.',
          detail: (r.stderr || r.stdout).trim().slice(0, 600),
        });
      }
    } else {
      recordMissingTool('swiftformat', 'Swift', 'brew install swiftformat');
    }

    if (commandExists('swiftlint')) {
      const cfg = fs.existsSync(path.join(root, '.swiftlint.yml')) ? ['--config', '.swiftlint.yml'] : [];
      const r = runCmd('swiftlint', ['lint', '--no-cache', '--strict', '--quiet', ...cfg, ...swiftFiles], root);
      if (!r.ok) {
        blockers.push({
          rule: 'swiftlint',
          message: 'SwiftLint strict check failed.',
          detail: (r.stdout || r.stderr).trim().slice(0, 600),
        });
      }
    } else {
      recordMissingTool('swiftlint', 'Swift', 'brew install swiftlint');
    }
  }

  // 2. TypeScript / React (BrowserExtension)
  const tsFiles = existing.filter(
    (f) =>
      f.startsWith('BrowserExtension/') &&
      /\.(ts|tsx|js|mjs|json|css)$/i.test(f) &&
      !f.includes('/dist/') &&
      !f.includes('/node_modules/') &&
      f !== 'BrowserExtension/pnpm-lock.yaml',
  );
  if (tsFiles.length > 0 && fs.existsSync(path.join(root, 'BrowserExtension/package.json'))) {
    const biomeBin = path.join(root, 'BrowserExtension/node_modules/.bin/biome');
    const relTs = tsFiles.map((f) => f.slice('BrowserExtension/'.length));
    if (fs.existsSync(biomeBin) || commandExists('pnpm')) {
      const r = fs.existsSync(biomeBin)
        ? runCmd(biomeBin, ['check', ...relTs], path.join(root, 'BrowserExtension'))
        : runCmd('pnpm', ['--dir', 'BrowserExtension', 'exec', 'biome', 'check', ...relTs], root);
      if (!r.ok) {
        if (r.notFound || /Command "biome" not found/i.test(r.stderr + r.stdout)) {
          recordMissingTool('biome', 'TypeScript', 'pnpm --dir BrowserExtension install');
        } else {
          blockers.push({
            rule: 'biome',
            message: 'BrowserExtension Biome check failed. Run `pnpm --dir BrowserExtension format`.',
            detail: (r.stdout || r.stderr).trim().slice(0, 600),
          });
        }
      }
    } else {
      recordMissingTool('pnpm/biome', 'TypeScript', 'Install pnpm and run pnpm --dir BrowserExtension install');
    }
  }

  // 3. Go (BrowserBridge)
  const goFiles = existing.filter((f) => f.startsWith('BrowserBridge/') && f.endsWith('.go'));
  if (goFiles.length > 0 && fs.existsSync(path.join(root, 'BrowserBridge/go.mod'))) {
    if (commandExists('gofmt')) {
      const r = runCmd('gofmt', ['-l', ...goFiles], root);
      if (r.ok && r.stdout.trim()) {
        blockers.push({
          rule: 'gofmt',
          message: `Unformatted Go files: ${r.stdout.trim().split(/\r?\n/).join(', ')}. Run \`gofmt -w\`.`,
        });
      }
    } else {
      recordMissingTool('gofmt', 'Go', 'Install Go toolchain');
    }
    if (commandExists('go')) {
      const r = runCmd('go', ['vet', './...'], path.join(root, 'BrowserBridge'));
      if (!r.ok) {
        blockers.push({
          rule: 'go-vet',
          message: 'Go `go vet ./...` failed in BrowserBridge/.',
          detail: (r.stderr || r.stdout).trim().slice(0, 600),
        });
      }
    }
  }

  // 4. Rust (Windows native)
  const rsFiles = existing.filter((f) => f.endsWith('.rs'));
  if (rsFiles.length > 0) {
    if (commandExists('rustfmt')) {
      const r = runCmd('rustfmt', ['--check', ...rsFiles], root);
      if (!r.ok) {
        blockers.push({
          rule: 'rustfmt',
          message: 'Rust formatting check failed. Run `rustfmt` or `cargo fmt`.',
          detail: (r.stdout || r.stderr).trim().slice(0, 600),
        });
      }
    } else {
      recordMissingTool('rustfmt', 'Rust', 'rustup component add rustfmt');
    }
  }

  // 5. C / C++ (CRNNoise & Windows C/C++)
  const cppFiles = existing.filter((f) => /\.(c|h|cpp|cc|hpp)$/i.test(f));
  if (cppFiles.length > 0) {
    if (commandExists('clang-format')) {
      const r = runCmd('clang-format', ['--dry-run', '--Werror', ...cppFiles], root);
      if (!r.ok) {
        blockers.push({
          rule: 'clang-format',
          message: 'C/C++ formatting check failed. Run `clang-format -i <files>`.',
          detail: (r.stderr || r.stdout).trim().slice(0, 600),
        });
      }
    } else {
      recordMissingTool('clang-format', 'C/C++', 'brew install clang-format / winget install LLVM.LLVM');
    }
  }

  return { blockers, advisories };
}

function detectHighRiskFiles(changedFiles) {
  const hits = [];
  for (const file of changedFiles) {
    const reasons = HIGH_RISK_PATH_RULES.filter((r) => r.test(file)).map((r) => r.label);
    if (reasons.length > 0) {
      hits.push({ file, reasons });
    }
  }
  return hits;
}

function detectAffectedModules(root, changedFiles) {
  const mods = new Set();
  for (const f of changedFiles) {
    if (f.startsWith('App/') || f.startsWith('Resources/') || f === 'project.yml') mods.add('app');
    else if (f.startsWith('Packages/VoiceInputCore/')) mods.add('core');
    else if (f.startsWith('MCPBridge/')) mods.add('mcp');
    else if (f.startsWith('BrowserExtension/')) mods.add('extension');
    else if (f.startsWith('BrowserBridge/')) mods.add('bridge');
    else if (
      f.startsWith('Windows/') ||
      /\.(rs|cpp|cc|hpp)$/.test(f) ||
      path.posix.basename(f) === 'Cargo.toml' ||
      path.posix.basename(f) === 'CMakeLists.txt'
    ) {
      mods.add('win');
    } else if (
      f.startsWith('Tests/VoiceInputPerformanceTests/')
    ) {
      mods.add('benchmark');
    } else if (f.startsWith('openspec/')) {
      mods.add('spec');
    } else if (
      f.startsWith('.agents/') ||
      f.startsWith('.claude/') ||
      f.startsWith('.codex/') ||
      f.startsWith('.gemini/') ||
      f.startsWith('.codebuddy/') ||
      f.startsWith('.githooks/') ||
      f.startsWith('scripts/harness/') ||
      ['AGENTS.md', 'CLAUDE.md', 'GEMINI.md', 'CODEBUDDY.md', 'Makefile'].includes(f)
    ) {
      mods.add('harness');
    }
  }

  const tests = [];
  if (mods.has('core')) {
    tests.push('swift test --package-path Packages/VoiceInputCore');
  }
  if (mods.has('app') || mods.has('mcp') || mods.has('benchmark')) {
    tests.push(
      'WORKTREE_ROOT="$(git rev-parse --show-toplevel)" && xcodebuild -project "$WORKTREE_ROOT/VoiceInput.xcodeproj" -scheme VoiceInput -configuration Debug -derivedDataPath "$WORKTREE_ROOT/DerivedData" -clonedSourcePackagesDirPath "$WORKTREE_ROOT/DerivedData/SourcePackages" build',
    );
  }
  if (mods.has('extension') && fs.existsSync(path.join(root, 'BrowserExtension/package.json'))) {
    tests.push('pnpm --dir BrowserExtension typecheck && pnpm --dir BrowserExtension test');
  }
  if (mods.has('bridge') && fs.existsSync(path.join(root, 'BrowserBridge/go.mod'))) {
    tests.push('cd BrowserBridge && go test -race ./...');
  }
  if (mods.has('win')) {
    tests.push('cargo clippy --all-targets -- -D warnings && cargo test');
  }
  if (mods.has('harness') && fs.existsSync(path.join(root, 'scripts/harness/test-harness.mjs'))) {
    tests.push('node scripts/harness/test-harness.mjs');
  }

  return { modules: [...mods].sort(), recommendedTests: tests };
}

function checkHygiene(root, branch, changedFiles) {
  const majors = [];
  const advisories = [];

  const codeFiles = changedFiles.filter((f) => isCodeFile(f));
  const nonTestBusinessCode = codeFiles.filter(
    (f) => !isTestFile(f) && !f.startsWith('scripts/harness/'),
  );
  const touchedTests = changedFiles.filter((f) => isTestFile(f));

  if (nonTestBusinessCode.length > 0 && touchedTests.length === 0) {
    majors.push({
      rule: 'missing-tests',
      message: `${nonTestBusinessCode.length} business source file(s) modified without any test file updates.`,
    });
  }

  if (branch === 'main' && nonTestBusinessCode.length > 0) {
    advisories.push({
      rule: 'editing-on-main',
      message: 'Business source changes detected directly on branch `main`. Consider moving work to `.worktrees/<slug>` via `make worktree-new`.',
    });
  }

  if (nonTestBusinessCode.length > 5) {
    const changesDir = path.join(root, 'openspec/changes');
    let activeChanges = [];
    if (fs.existsSync(changesDir)) {
      activeChanges = fs
        .readdirSync(changesDir, { withFileTypes: true })
        .filter((d) => d.isDirectory() && d.name !== 'archive')
        .map((d) => d.name);
    }
    if (activeChanges.length === 0) {
      advisories.push({
        rule: 'openspec-change-missing',
        message: `${nonTestBusinessCode.length} source files changed with no active OpenSpec change under openspec/changes/.`,
      });
    }
  }

  return { majors, advisories };
}

function formatText(report) {
  const lines = [];
  lines.push(`=== VoiceInput MR Preflight (${report.branch} vs ${report.base}) ===`);
  lines.push(
    `Changed files: ${report.changed_files.length} (code files: ${report.code_files.length}) | Modules: ${report.affected_modules.join(', ') || 'none'}`,
  );

  if (report.blockers.length > 0) {
    lines.push(`\n[BLOCKERS: ${report.blockers.length}]`);
    for (const b of report.blockers) {
      const loc = b.file ? `${b.file}${b.line ? `:${b.line}` : ''} — ` : '';
      lines.push(`  - [${b.rule}] ${loc}${b.message}`);
      if (b.detail) lines.push(`      ${b.detail.replace(/\n/g, '\n      ')}`);
    }
  } else {
    lines.push('\n[BLOCKERS: 0] Clean');
  }

  if (report.high_risk_files.length > 0) {
    lines.push(`\n[HIGH-RISK FILES: ${report.high_risk_files.length}] (verify against approved OpenSpec)`);
    for (const hr of report.high_risk_files) {
      lines.push(`  - ${hr.file} (${hr.reasons.join('; ')})`);
    }
  }

  if (report.majors.length > 0) {
    lines.push(`\n[MAJORS: ${report.majors.length}]`);
    for (const m of report.majors) {
      lines.push(`  - [${m.rule}] ${m.message}`);
    }
  }

  if (report.advisories.length > 0) {
    lines.push(`\n[ADVISORIES: ${report.advisories.length}]`);
    for (const a of report.advisories) {
      lines.push(`  - [${a.rule}] ${a.message}`);
    }
  }

  if (report.recommended_tests.length > 0) {
    lines.push('\n[RECOMMENDED VERIFICATION COMMANDS]');
    for (const t of report.recommended_tests) {
      lines.push(`  $ ${t}`);
    }
  }

  return lines.join('\n');
}

export function runPreflight(options = {}) {
  const opts = {
    base: options.base || 'main',
    stagedOnly: Boolean(options.stagedOnly),
    cwd: options.cwd || process.cwd(),
  };

  const { root, branch, baseExists } = getRepoInfo(opts.cwd, opts.base);
  const changedFiles = collectChangedFiles(root, opts.base, baseExists, opts.stagedOnly);
  const codeFiles = changedFiles.filter(isCodeFile);

  const privacyBlockers = scanPrivacyAndSecrets(root, opts.base, baseExists, opts.stagedOnly, changedFiles);
  const lintRes = runIncrementalLint(root, changedFiles);
  const highRiskFiles = detectHighRiskFiles(changedFiles);
  const { modules, recommendedTests } = detectAffectedModules(root, changedFiles);
  const hygiene = checkHygiene(root, branch, changedFiles);
  const tc = checkToolchain({ repoRoot: root, modules });
  const toolchainAdvisories = tc.drifts
    .filter((d) => d.relevant)
    .map((d) => ({
      rule: `toolchain-drift-${d.tool}`,
      message: `Soft toolchain constraint: ${d.tool} ${d.detected} is below team baseline >= ${d.min} (recommended ${d.recommended}). ${d.install_hint}`,
    }));

  const blockers = [...privacyBlockers, ...lintRes.blockers];
  const advisories = [...lintRes.advisories, ...hygiene.advisories, ...toolchainAdvisories];

  return {
    root,
    branch,
    base: opts.base,
    has_code_changes: codeFiles.length > 0,
    changed_files: changedFiles,
    code_files: codeFiles,
    affected_modules: modules,
    blockers,
    high_risk_files: highRiskFiles,
    majors: hygiene.majors,
    advisories,
    recommended_tests: recommendedTests,
  };
}

// Run as CLI when executed directly.
const isDirectRun =
  process.argv[1] &&
  path.resolve(process.argv[1]) === path.resolve(new URL(import.meta.url).pathname);

if (isDirectRun) {
  const opts = parseArgs(process.argv.slice(2));
  const report = runPreflight(opts);
  if (opts.format === 'json') {
    console.log(JSON.stringify(report, null, 2));
  } else {
    console.log(formatText(report));
  }
  process.exit(report.blockers.length > 0 ? 1 : 0);
}
