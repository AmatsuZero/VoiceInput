import fs from 'node:fs';
import http from 'node:http';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');
const chromeDistDir = path.resolve(
  process.env.CHROME_EXT_DIR || path.join(rootDir, 'dist', 'chrome-mv3'),
);

async function loadPlaywright() {
  if (process.env.CI_TOOLS_DIR) {
    const req = createRequire(path.join(process.env.CI_TOOLS_DIR, 'package.json'));
    return req('playwright');
  }
  try {
    return await import('playwright');
  } catch (err) {
    const detail = err instanceof Error ? err.message : String(err);
    throw new Error(
      `Playwright is not installed (${detail}). Install ephemerally outside the repo or set CI_TOOLS_DIR pointing to a directory with playwright + chromium installed.`,
    );
  }
}

function startFixtureServer() {
  const html = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <title>VoiceInput Extension Smoke Fixture</title>
  </head>
  <body>
    <main>
      <h1>VoiceInput Smoke Fixture</h1>
      <input id="search-input" type="text" placeholder="Search videos" />
      <button id="search-btn" type="button">Search</button>
    </main>
  </body>
</html>`;

  return new Promise((resolve, reject) => {
    const server = http.createServer((_req, res) => {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
      res.end(html);
    });
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      if (!addr || typeof addr === 'string') {
        reject(new Error('Failed to bind local fixture HTTP server'));
        return;
      }
      resolve({ server, url: `http://127.0.0.1:${addr.port}/` });
    });
  });
}

async function run() {
  const manifestPath = path.join(chromeDistDir, 'manifest.json');
  if (!fs.existsSync(manifestPath)) {
    throw new Error(
      `Chrome MV3 bundle not found at ${chromeDistDir}. Run "pnpm --dir BrowserExtension build:chrome" first.`,
    );
  }

  const pw = await loadPlaywright();
  const chromium = pw.chromium ?? pw.default?.chromium;
  if (!chromium) {
    throw new Error('Playwright chromium launcher not found');
  }

  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'vi-chrome-smoke-'));
  const { server, url: fixtureUrl } = await startFixtureServer();
  let context = null;

  try {
    context = await chromium.launchPersistentContext(userDataDir, {
      headless: false,
      args: [
        '--headless=new',
        '--no-sandbox',
        '--disable-dev-shm-usage',
        `--disable-extensions-except=${chromeDistDir}`,
        `--load-extension=${chromeDistDir}`,
      ],
    });

    // 1. Verify MV3 Service Worker boots cleanly and resolve extension ID
    let [serviceWorker] = context.serviceWorkers();
    if (!serviceWorker) {
      serviceWorker = await context.waitForEvent('serviceworker', { timeout: 15_000 });
    }
    const swUrl = serviceWorker.url();
    const match = swUrl.match(/^chrome-extension:\/\/([a-z]+)\//);
    if (!match) {
      throw new Error(`Unexpected service worker URL: ${swUrl}`);
    }
    const extensionId = match[1];

    // 2. Load real sidepanel.html and verify React PanelApp renders without runtime errors
    const panelPage = await context.newPage();
    const panelErrors = [];
    panelPage.on('pageerror', (err) => panelErrors.push(err.message));

    await panelPage.goto(`chrome-extension://${extensionId}/sidepanel.html`, {
      waitUntil: 'domcontentloaded',
    });
    await panelPage.waitForSelector('#root > *', { timeout: 10_000 });
    const panelText = (await panelPage.locator('#root').innerText()).trim();
    if (!panelText) {
      throw new Error('Side panel #root rendered empty text');
    }
    if (panelErrors.length > 0) {
      throw new Error(`Side panel pageerror(s): ${panelErrors.join('; ')}`);
    }

    // 3. Visit local HTTP fixture page to verify content.js attaches cleanly with zero page errors
    const fixturePage = await context.newPage();
    const fixtureErrors = [];
    fixturePage.on('pageerror', (err) => fixtureErrors.push(err.message));

    await fixturePage.goto(fixtureUrl, { waitUntil: 'networkidle' });
    await fixturePage.waitForSelector('#search-input', { timeout: 5_000 });
    if (fixtureErrors.length > 0) {
      throw new Error(
        `Fixture page error(s) after content script injection: ${fixtureErrors.join('; ')}`,
      );
    }

    const summary = {
      ok: true,
      extensionId,
      serviceWorkerUrl: swUrl,
      panelTextLength: panelText.length,
      fixtureUrl,
    };
    console.log(JSON.stringify(summary, null, 2));
  } finally {
    if (context) {
      await context.close().catch(() => {});
    }
    await new Promise((resolve) => server.close(resolve));
    fs.rmSync(userDataDir, { recursive: true, force: true });
  }
}

run().catch((err) => {
  console.error('[smoke-browser-ext] Failed:', err instanceof Error ? err.message : String(err));
  process.exit(1);
});
