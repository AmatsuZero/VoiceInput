import { spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import { createRequire } from 'node:module';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');
const chromeDistDir = path.resolve(
  process.env.CHROME_EXT_DIR || path.join(rootDir, 'dist', 'chrome-mv3'),
);
const bridgeBin = process.env.VOICEINPUT_BRIDGE_BIN
  ? path.resolve(process.env.VOICEINPUT_BRIDGE_BIN)
  : null;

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
      <button id="smoke-action-btn" type="button">Smoke Action Button</button>
      <p id="click-count">0</p>
    </main>
    <script>
      const btn = document.getElementById('smoke-action-btn');
      const countEl = document.getElementById('click-count');
      let count = 0;
      btn.addEventListener('click', () => {
        count += 1;
        countEl.textContent = String(count);
      });
    </script>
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

function isPortFree(port) {
  return new Promise((resolve) => {
    const srv = net.createServer();
    srv.once('error', () => resolve(false));
    srv.listen(port, '127.0.0.1', () => {
      srv.close(() => resolve(true));
    });
  });
}

async function pickDefaultBridgePort() {
  for (const port of [19210, 19211, 19212]) {
    if (await isPortFree(port)) {
      return port;
    }
  }
  throw new Error('No free port available in extension default pool (19210-19212)');
}

function controlRPC(socketPath, method, params = {}) {
  return new Promise((resolve, reject) => {
    const conn = net.createConnection(socketPath);
    let buf = '';
    const timer = setTimeout(() => {
      conn.destroy();
      reject(new Error(`Control RPC timeout: ${method}`));
    }, 5_000);

    conn.on('error', (err) => {
      clearTimeout(timer);
      reject(err);
    });
    conn.on('connect', () => {
      conn.write(`${JSON.stringify({ jsonrpc: '2.0', id: 1, method, params })}\n`);
    });
    conn.on('data', (chunk) => {
      buf += chunk.toString('utf8');
      const nl = buf.indexOf('\n');
      if (nl >= 0) {
        const line = buf.slice(0, nl);
        clearTimeout(timer);
        conn.end();
        try {
          const parsed = JSON.parse(line);
          if (parsed.error) {
            reject(new Error(parsed.error.message || JSON.stringify(parsed.error)));
          } else {
            resolve(parsed.result);
          }
        } catch (err) {
          reject(err);
        }
      }
    });
  });
}

async function waitFor(fn, timeoutMs, label) {
  const deadline = Date.now() + timeoutMs;
  let lastErr = null;
  while (Date.now() < deadline) {
    try {
      const value = await fn();
      if (value) {
        return value;
      }
    } catch (err) {
      lastErr = err;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  const suffix = lastErr ? ` (last error: ${lastErr.message})` : '';
  throw new Error(`Timed out waiting for ${label}${suffix}`);
}

async function runRealBridgeLoop({ bridgeDir, controlSock, panelPage, fixturePage }) {
  // 1. Wait for PanelApp snapshot to finish loading, then accept first-run risk disclaimer
  await panelPage.waitForSelector(
    '[data-testid="disclaimer-gate"], [data-testid="pairing-card"], [data-testid="idle-welcome"]',
    { timeout: 15_000 },
  );
  const disclaimerCheckbox = panelPage.locator('[data-testid="disclaimer-checkbox"]');
  if (await disclaimerCheckbox.isVisible()) {
    await disclaimerCheckbox.check();
    await panelPage.locator('[data-testid="disclaimer-accept-btn"]').click();
  }

  // If extension initialized slightly before daemon became ready, trigger manual reconnect once
  const reconnectBtn = panelPage.locator('[data-testid="manual-reconnect-btn"]');
  if (await reconnectBtn.isVisible()) {
    await reconnectBtn.click();
  }

  // 2. Verify real 6-digit pairing card matches daemon UDS RPC bridge.get_pairing_code
  await panelPage.waitForSelector('[data-testid="pairing-card"]', { timeout: 15_000 });
  const pairResp = await controlRPC(controlSock, 'bridge.get_pairing_code');
  const uiPairCode = (await panelPage.locator('.vi-pair-code').innerText()).trim();
  if (!pairResp?.code || uiPairCode !== pairResp.code) {
    throw new Error(`Pairing code mismatch: UI="${uiPairCode}" vs RPC="${pairResp?.code}"`);
  }
  await panelPage.locator('[data-testid="pair-confirm-btn"]').click();

  // 3. Confirm bridge.health reports real Chrome WebSocket client connected
  const health = await waitFor(
    async () => {
      const h = await controlRPC(controlSock, 'bridge.health');
      return typeof h?.connectedBrowsers === 'number' && h.connectedBrowsers >= 1 ? h : null;
    },
    10_000,
    'bridge.health connectedBrowsers >= 1',
  );

  // 4. Spawn real `voiceinput-bridge mcp-stdio` and run snapshot + click + screenshot + session_end
  const mcpProc = spawn(
    bridgeBin,
    ['mcp-stdio', '--bridge-dir', bridgeDir, '--control-sock', controlSock],
    { stdio: ['pipe', 'pipe', 'pipe'] },
  );
  const rl = readline.createInterface({ input: mcpProc.stdout });
  const pending = new Map();
  rl.on('line', (line) => {
    try {
      const obj = JSON.parse(line);
      if (typeof obj.id === 'number' && pending.has(obj.id)) {
        const resolve = pending.get(obj.id);
        pending.delete(obj.id);
        resolve(obj);
      }
    } catch {
      // ignore non-JSON diagnostic lines
    }
  });

  const rpc = (id, method, params) =>
    new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error(`mcp-stdio timeout for ${method}`));
      }, 15_000);
      pending.set(id, (msg) => {
        clearTimeout(timer);
        resolve(msg);
      });
      mcpProc.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
    });

  try {
    const init = await rpc(1, 'initialize', {
      protocolVersion: '2025-03-26',
      capabilities: {},
      clientInfo: { name: 'CI-Chromium-Smoke', version: '1.0.0' },
    });
    if (!init?.result) {
      throw new Error(`mcp-stdio initialize failed: ${JSON.stringify(init)}`);
    }
    mcpProc.stdin.write(
      `${JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' })}\n`,
    );

    // Keep fixture page as active tab in focused Chromium window before external authorization
    await fixturePage.bringToFront();

    const startPromise = rpc(2, 'tools/call', {
      name: 'browser_session_start',
      arguments: {
        goal: 'CI real Chromium extension <-> voiceinput-bridge smoke test',
        client_name: 'CI-Chromium-Smoke',
        browser: 'chrome',
      },
    });

    await panelPage.waitForSelector('[data-testid="external-mcp-accept-btn"]', {
      timeout: 10_000,
    });
    // Ensure fixturePage stays active tab while triggering React onClick in sidepanel.html
    await fixturePage.bringToFront();
    await panelPage.locator('[data-testid="external-mcp-accept-btn"]').evaluate((el) => {
      el.click();
    });

    const startResp = await startPromise;
    if (startResp?.result?.isError) {
      throw new Error(`browser_session_start failed: ${JSON.stringify(startResp.result)}`);
    }

    // Real browser_snapshot via chrome.scripting + content.js
    const snapResp = await rpc(3, 'tools/call', {
      name: 'browser_snapshot',
      arguments: { mode: 'interactive' },
    });
    if (snapResp?.result?.isError) {
      throw new Error(`browser_snapshot failed: ${JSON.stringify(snapResp.result)}`);
    }
    const snapText = snapResp?.result?.content?.[0]?.text ?? '';
    const snapIdMatch = snapText.match(/snapshot_id=(gen_\d+)/);
    const btnRefMatch = snapText.match(/\[(\d+)\][^\n]*Smoke Action Button/);
    if (!snapIdMatch || !btnRefMatch) {
      throw new Error(`Could not locate Smoke Action Button in snapshot:\n${snapText}`);
    }

    // Real browser_click on #smoke-action-btn and assert real DOM state mutated
    const clickResp = await rpc(4, 'tools/call', {
      name: 'browser_click',
      arguments: {
        snapshot_id: snapIdMatch[1],
        ref: Number(btnRefMatch[1]),
        intent: 'Click smoke action button',
      },
    });
    if (clickResp?.result?.isError) {
      throw new Error(`browser_click failed: ${JSON.stringify(clickResp.result)}`);
    }
    const clickCount = (await fixturePage.locator('#click-count').innerText()).trim();
    if (clickCount !== '1') {
      throw new Error(
        `Expected #click-count to be "1" after real browser_click, got "${clickCount}"`,
      );
    }

    // Real browser_screenshot via chrome.tabs.captureVisibleTab
    await fixturePage.bringToFront();
    const shotResp = await rpc(5, 'tools/call', {
      name: 'browser_screenshot',
      arguments: {},
    });
    if (shotResp?.result?.isError) {
      throw new Error(`browser_screenshot failed: ${JSON.stringify(shotResp.result)}`);
    }
    const imageBlock = (shotResp?.result?.content ?? []).find((c) => c.type === 'image');
    if (!imageBlock || typeof imageBlock.data !== 'string' || imageBlock.data.length < 100) {
      throw new Error(
        `browser_screenshot returned invalid image content: ${JSON.stringify(shotResp)}`,
      );
    }

    // Cleanly end external MCP session
    const endResp = await rpc(6, 'tools/call', {
      name: 'browser_session_end',
      arguments: { summary: 'CI real Chromium smoke complete' },
    });
    if (endResp?.result?.isError) {
      throw new Error(`browser_session_end failed: ${JSON.stringify(endResp.result)}`);
    }

    return {
      pairedCode: pairResp.code,
      connectedBrowsers: health.connectedBrowsers,
      snapshotId: snapIdMatch[1],
      clickedRef: Number(btnRefMatch[1]),
      clickCountAfterClick: clickCount,
      screenshotMimeType: imageBlock.mimeType,
      screenshotBase64Bytes: imageBlock.data.length,
    };
  } finally {
    rl.close();
    mcpProc.kill('SIGTERM');
  }
}

async function run() {
  const manifestPath = path.join(chromeDistDir, 'manifest.json');
  if (!fs.existsSync(manifestPath)) {
    throw new Error(
      `Chrome MV3 bundle not found at ${chromeDistDir}. Run "pnpm --dir BrowserExtension build:chrome" first.`,
    );
  }
  if (bridgeBin && !fs.existsSync(bridgeBin)) {
    throw new Error(`VOICEINPUT_BRIDGE_BIN does not exist: ${bridgeBin}`);
  }

  const pw = await loadPlaywright();
  const chromium = pw.chromium ?? pw.default?.chromium;
  if (!chromium) {
    throw new Error('Playwright chromium launcher not found');
  }

  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'vi-chrome-smoke-'));
  const bridgeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'vi-bridge-smoke-'));
  const { server, url: fixtureUrl } = await startFixtureServer();
  let daemonProc = null;
  let context = null;

  try {
    let controlSock = null;
    let bridgeWsPort = null;

    if (bridgeBin) {
      bridgeWsPort = await pickDefaultBridgePort();
      controlSock = path.join(bridgeDir, 'control.sock');
      const logDir = path.join(bridgeDir, 'logs');
      const appGroupDir = path.join(bridgeDir, 'appgroup');
      fs.mkdirSync(logDir, { recursive: true });
      fs.mkdirSync(appGroupDir, { recursive: true });

      daemonProc = spawn(
        bridgeBin,
        [
          'daemon',
          '--bridge-dir',
          bridgeDir,
          '--log-dir',
          logDir,
          '--app-group-dir',
          appGroupDir,
          '--control-sock',
          controlSock,
          '--ws-port',
          String(bridgeWsPort),
          '--mock-voice',
        ],
        { stdio: ['ignore', 'pipe', 'pipe'] },
      );

      await waitFor(
        () => controlRPC(controlSock, 'bridge.health'),
        10_000,
        'voiceinput-bridge daemon ready',
      );
    }

    context = await chromium.launchPersistentContext(userDataDir, {
      headless: false,
      ...(process.env.CHROME_EXECUTABLE_PATH
        ? { executablePath: process.env.CHROME_EXECUTABLE_PATH }
        : {}),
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

    // 2. Open local HTTP fixture page first to verify content.js attaches cleanly
    const fixturePage = await context.newPage();
    const fixtureErrors = [];
    fixturePage.on('pageerror', (err) => fixtureErrors.push(err.message));

    await fixturePage.goto(fixtureUrl, { waitUntil: 'networkidle' });
    await fixturePage.waitForSelector('#smoke-action-btn', { timeout: 5_000 });
    if (fixtureErrors.length > 0) {
      throw new Error(
        `Fixture page error(s) after content script injection: ${fixtureErrors.join('; ')}`,
      );
    }

    // 3. Load real sidepanel.html and verify React PanelApp renders without runtime errors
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

    // 4. Optional full end-to-end verification against real voiceinput-bridge daemon + mcp-stdio
    let bridgeLoop = null;
    if (bridgeBin && controlSock) {
      bridgeLoop = await runRealBridgeLoop({
        bridgeDir,
        controlSock,
        panelPage,
        fixturePage,
      });
    }

    if (panelErrors.length > 0) {
      throw new Error(`Side panel pageerror(s): ${panelErrors.join('; ')}`);
    }
    if (fixtureErrors.length > 0) {
      throw new Error(`Fixture page error(s): ${fixtureErrors.join('; ')}`);
    }

    console.log(
      JSON.stringify(
        {
          ok: true,
          extensionId,
          serviceWorkerUrl: swUrl,
          panelTextLength: panelText.length,
          fixtureUrl,
          bridgeWsPort,
          bridgeLoop,
        },
        null,
        2,
      ),
    );
  } finally {
    if (context) {
      await context.close().catch(() => {});
    }
    if (daemonProc) {
      await new Promise((resolve) => {
        const timer = setTimeout(() => {
          daemonProc.kill('SIGKILL');
          resolve();
        }, 3_000);
        daemonProc.once('exit', () => {
          clearTimeout(timer);
          resolve();
        });
        daemonProc.kill('SIGTERM');
      });
    }
    if (typeof server.closeAllConnections === 'function') {
      server.closeAllConnections();
    }
    await new Promise((resolve) => server.close(resolve));
    fs.rmSync(userDataDir, { recursive: true, force: true });
    fs.rmSync(bridgeDir, { recursive: true, force: true });
  }
}

run()
  .then(() => {
    process.exit(0);
  })
  .catch((err) => {
    console.error('[smoke-browser-ext] Failed:', err instanceof Error ? err.message : String(err));
    process.exit(1);
  });
