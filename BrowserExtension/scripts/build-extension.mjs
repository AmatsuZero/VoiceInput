import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build as viteBuild } from 'vite';
import react from '@vitejs/plugin-react';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');

const args = process.argv.slice(2);
const targetArgIndex = args.indexOf('--target');
const target = targetArgIndex >= 0 ? args[targetArgIndex + 1] : 'chrome';

if (target !== 'chrome' && target !== 'safari' && target !== 'firefox') {
  console.error(`Unknown target "${target}". Expected "chrome", "safari", or "firefox".`);
  process.exit(1);
}

const outDir = path.join(rootDir, 'dist', `${target}-mv3`);
fs.rmSync(outDir, { recursive: true, force: true });
fs.mkdirSync(outDir, { recursive: true });

function copyDir(src, dst) {
  if (!fs.existsSync(src)) return;
  fs.mkdirSync(dst, { recursive: true });
  for (const entry of fs.readdirSync(src, { withFileTypes: true })) {
    const s = path.join(src, entry.name);
    const d = path.join(dst, entry.name);
    if (entry.isDirectory()) copyDir(s, d);
    else fs.copyFileSync(s, d);
  }
}

async function bundleScript(entryRel, outFileName, format = 'iife') {
  const entry = path.join(rootDir, entryRel);
  if (!fs.existsSync(entry)) {
    throw new Error(`Missing build entry: ${entryRel}`);
  }
  await viteBuild({
    root: rootDir,
    configFile: false,
    plugins: [react()],
    define: {
      'process.env.NODE_ENV': JSON.stringify('production'),
      __EXT_TARGET__: JSON.stringify(target),
    },
    build: {
      outDir,
      emptyOutDir: false,
      sourcemap: false,
      minify: 'esbuild',
      lib: {
        entry,
        name: outFileName.replace(/[^a-zA-Z0-9_]/g, '_'),
        formats: [format],
        fileName: () => outFileName,
      },
      rollupOptions: {
        output: {
          inlineDynamicImports: true,
        },
      },
    },
    logLevel: 'warn',
  });
}

async function bundleHtmlPage(htmlEntryRel, outHtmlName) {
  const entryHtml = path.join(rootDir, htmlEntryRel);
  if (!fs.existsSync(entryHtml)) {
    throw new Error(`Missing HTML entry: ${htmlEntryRel}`);
  }
  const tmpDir = path.join(rootDir, '.build-tmp', `${target}-${outHtmlName}`);
  fs.rmSync(tmpDir, { recursive: true, force: true });
  await viteBuild({
    root: path.dirname(entryHtml),
    base: './',
    configFile: false,
    plugins: [react()],
    define: {
      'process.env.NODE_ENV': JSON.stringify('production'),
      __EXT_TARGET__: JSON.stringify(target),
    },
    build: {
      outDir: tmpDir,
      emptyOutDir: true,
      sourcemap: false,
      minify: 'esbuild',
      rollupOptions: {
        input: entryHtml,
      },
    },
    logLevel: 'warn',
  });

  // Copy built HTML and assets into outDir
  for (const entry of fs.readdirSync(tmpDir, { withFileTypes: true })) {
    const s = path.join(tmpDir, entry.name);
    if (entry.isDirectory()) {
      copyDir(s, path.join(outDir, entry.name));
    } else if (entry.name.endsWith('.html')) {
      fs.copyFileSync(s, path.join(outDir, outHtmlName));
    } else {
      fs.copyFileSync(s, path.join(outDir, entry.name));
    }
  }
  fs.rmSync(tmpDir, { recursive: true, force: true });
}

async function run() {
  console.log(`[build-extension] Building target="${target}" -> ${outDir}`);

  // 1. Copy target manifest.json and icons
  const manifestSrc = path.join(rootDir, 'src', 'targets', target, 'manifest.json');
  if (!fs.existsSync(manifestSrc)) {
    throw new Error(`Missing manifest: ${manifestSrc}`);
  }
  fs.copyFileSync(manifestSrc, path.join(outDir, 'manifest.json'));
  copyDir(path.join(rootDir, 'assets', 'icons'), path.join(outDir, 'icons'));

  // 2. Background entry (Chrome/Safari use ES module service worker; Firefox MV3 uses classic event-page script)
  const bgFormat = target === 'firefox' ? 'iife' : 'es';
  await bundleScript(`src/targets/${target}/background.ts`, 'background.js', bgFormat);

  // 3. Content script (IIFE so Chrome & Safari content_scripts execute cleanly without ESM issues)
  const contentEntry = fs.existsSync(path.join(rootDir, `src/targets/${target}/content.tsx`))
    ? `src/targets/${target}/content.tsx`
    : `src/targets/${target}/content.ts`;
  await bundleScript(contentEntry, 'content.js', 'iife');

  // 4. Target UI surfaces
  if (target === 'chrome') {
    await bundleHtmlPage('src/targets/chrome/sidepanel.html', 'sidepanel.html');
  } else if (target === 'firefox') {
    await bundleHtmlPage('src/targets/firefox/sidebar.html', 'sidebar.html');
  } else {
    await bundleHtmlPage('src/targets/safari/popup.html', 'popup.html');
  }

  fs.rmSync(path.join(rootDir, '.build-tmp'), { recursive: true, force: true });
  console.log(`[build-extension] Done: ${outDir}`);
}

run().catch((err) => {
  console.error('[build-extension] Failed:', err);
  process.exit(1);
});
